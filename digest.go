package main

import (
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"runtime"
	"slices"
	"sync"
)

// digest scans the input path and concurrently processes files that match the
// filter options. It also writes out the manifest JSON file.
func digest(inRoot, outRoot *os.Root, opts options) ([]string, error) {
	var err error
	if opts, err = opts.normalize(); err != nil {
		return nil, err
	}

	sameRoot := inRoot == outRoot

	// We're doing all of this extra work because input and output roots can be
	// passed in like: ./public vs public/ vs ./public/ and these are all the same.
	// Doing inRoot == outRoot won't handle the variations but os.SameFile does.
	if !sameRoot {
		inInfo, err := inRoot.Stat(".")
		if err != nil {
			return nil, fmt.Errorf("stat %q: %w", inRoot.Name(), err)
		}

		outInfo, err := outRoot.Stat(".")
		if err != nil {
			return nil, fmt.Errorf("stat %q: %w", outRoot.Name(), err)
		}

		sameRoot = os.SameFile(inInfo, outInfo)
	}

	var (
		// We want to limit processing / the number of goroutines to something that
		// won't overload file descriptors (ulimit), so it caps out at 64.
		sem = make(chan struct{}, min(runtime.GOMAXPROCS(0)*4, 64))
		wg  sync.WaitGroup

		// Maps and slices are not thread safe, so we'll lock them in a goroutine.
		mu       sync.Mutex
		manifest = make(map[string]string)
		errs     []error
	)

	walkErr := fs.WalkDir(inRoot.FS(), ".", func(relPath string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			// Certain directories are always skipped such as .git/.
			if slices.Contains(skipDirs, d.Name()) {
				return fs.SkipDir
			}

			return nil
		}

		if shouldSkip(relPath, opts) {
			return nil
		}

		// An empty struct is sent to the channel as a signal to say we're using
		// the channel for synchronization purposes, not data transfer. It uses 0
		// bytes.
		//
		// It's important this is outside of the goroutine to avoid a barrage of
		// files from WalkDir trying to acquire a semaphore slot.
		sem <- struct{}{}

		wg.Go(func() {
			// This is the reverse of the above. When the goroutine is done, this
			// frees up one of our semaphore slots. It doesn't matter if the code
			// below runs successfully or errors out, it'll always run.
			defer func() { <-sem }()

			// Given this happens before locking, it allows N number of files to be
			// processed based on available CPU cores thanks to the semaphore.
			digestedPath, err := digestFile(inRoot, outRoot, relPath, opts, sameRoot)

			// This protects against race conditions where 2 goroutines might modify
			// these values at the exact same time. This forces a lock to avoid
			// issues and then releases it after the goroutine.
			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				errs = append(errs, fmt.Errorf("processing %q: %w", relPath, err))
				return
			}

			// Build up a map to eventually become our manifest JSON file.
			manifest[relPath] = digestedPath
		})

		return nil
	})

	wg.Wait()

	if walkErr != nil {
		errs = slices.Insert(errs, 0, fmt.Errorf("scanning %q: %w", inRoot.Name(), walkErr))
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	if !opts.dryRun {
		rawManifest, err := json.Marshal(manifest, json.Deterministic(true))
		if err != nil {
			return nil, fmt.Errorf("encoding manifest: %w", err)
		}

		if err := outRoot.WriteFile(opts.manifest, append(rawManifest, '\n'), 0o644); err != nil {
			return nil, fmt.Errorf("writing manifest %q: %w", opts.manifest, err)
		}
	}

	// Everything below this point is only used to output files to stdout in a
	// deterministic way since maps aren't guaranteed to be sorted. We can save
	// doing all of that work if quiet is enabled.
	if opts.quiet {
		return nil, nil
	}

	// This is a complete micro optimization so Go doesn't have to expand the
	// capacity of the slice in the loop below. With thousands of files it may
	// only save tens of microseconds, but I'm doing it because we can!
	filesPerAsset := 1 + (2 * len(opts.compressors))

	// Account for the original file when outputting to a different directory.
	if !sameRoot {
		filesPerAsset++
	}

	// That extra +1 accounts for adding the manifest file itself after the loop.
	created := make([]string, 0, (len(manifest)*filesPerAsset)+1)
	outDir := outRoot.Name()

	for _, relPath := range slices.Sorted(maps.Keys(manifest)) {
		digestedPath := manifest[relPath]

		// Original files are only newly created when outputting to a different dir.
		if !sameRoot {
			created = append(created, path.Join(outDir, relPath))
		}

		created = append(created, path.Join(outDir, digestedPath))

		for _, c := range opts.compressors {
			created = append(created,
				path.Join(outDir, relPath+c.ext),
				path.Join(outDir, digestedPath+c.ext),
			)
		}
	}

	created = append(created, path.Join(outDir, opts.manifest))

	return created, nil
}

// shouldSkip determines if a path should be ignored during digesting.
func shouldSkip(relPath string, opts options) bool {
	filename := path.Base(relPath)
	_, ext := splitExt(filename)

	// More expensive options like file globbing go last due to short circuiting.
	return filename == opts.manifest ||
		isCompressedExt(ext) ||
		digestedFileRegex.MatchString(filename) ||
		!matchesFilter(relPath, opts.include, opts.exclude)
}

// digestFile reads the input path, computes its MD5-digested path and writes
// the digested file along with compressed copies to their output path.
func digestFile(inRoot, outRoot *os.Root, relPath string, opts options, sameRoot bool) (string, error) {
	info, err := inRoot.Stat(relPath)
	if err != nil {
		return "", err
	}

	data, err := inRoot.ReadFile(relPath)
	if err != nil {
		return "", err
	}

	dir := path.Dir(relPath)
	name, ext := splitExt(path.Base(relPath))
	digestedPath := path.Join(dir, fmt.Sprintf("%s-%x%s", name, md5.Sum(data), ext))

	if opts.dryRun {
		return digestedPath, nil
	}

	if dir != "." {
		if err := outRoot.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}

	perm := info.Mode().Perm()

	// Only write the original file when outputting to a different directory.
	// Overwriting it in-place would fail on read-only source files and bump
	// mtimes which would affect HTTP headers (Last-Modified / ETag).
	if !sameRoot {
		if err := outRoot.WriteFile(relPath, data, perm); err != nil {
			return "", err
		}
	}

	if err := outRoot.WriteFile(digestedPath, data, perm); err != nil {
		return "", err
	}

	for _, c := range opts.compressors {
		compressed, err := c.compress(data)
		if err != nil {
			return "", err
		}

		if err := outRoot.WriteFile(relPath+c.ext, compressed, perm); err != nil {
			return "", err
		}

		if err := outRoot.WriteFile(digestedPath+c.ext, compressed, perm); err != nil {
			return "", err
		}
	}

	return digestedPath, nil
}

// compressGzip compresses data using maximum gzip compression.
func compressGzip(data []byte) ([]byte, error) {
	var buf bytes.Buffer

	gw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}

	if _, err := gw.Write(data); err != nil {
		return nil, err
	}

	// Close explicitly instead of deferring so the gzip footer and CRC32
	// checksum are flushed into buf before reading buf.Bytes().
	if err := gw.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}
