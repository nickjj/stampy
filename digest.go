package main

import (
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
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
			digestedPath, err := digestFile(inRoot, outRoot, relPath, opts)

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
	//
	// That extra +1 in created accounts for adding the manifest file itself
	// after the loop below.
	filesPerAsset := 1 + (2 * len(opts.compressors))
	created := make([]string, 0, (len(manifest)*filesPerAsset)+1)

	outDir := outRoot.Name()

	for _, relPath := range slices.Sorted(maps.Keys(manifest)) {
		digestedPath := manifest[relPath]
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

	// supportedCompressors is used because we always want to skip digesting
	// files that are already compressed regardless of the --compress flag.
	isCompressed := slices.ContainsFunc(supportedCompressors, func(c compressor) bool {
		return c.ext == ext
	})

	// More expensive options like file globbing go last due to short circuiting.
	return filename == opts.manifest ||
		isCompressed ||
		digestedFileRegex.MatchString(filename) ||
		!matchesFilter(relPath, opts.include, opts.exclude)
}

// digestFile reads the input path, computes its MD5-digested path and writes
// the digested file along with compressed copies to their output path.
func digestFile(inRoot, outRoot *os.Root, relPath string, opts options) (string, error) {
	f, err := inRoot.Open(relPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return "", err
	}

	data, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}

	dir, filename := path.Split(relPath)
	name, ext := splitExt(filename)
	digestedPath := fmt.Sprintf("%s%s-%x%s", dir, name, md5.Sum(data), ext)

	if opts.dryRun {
		return digestedPath, nil
	}

	if dir != "" {
		if err := outRoot.MkdirAll(path.Clean(dir), 0o755); err != nil {
			return "", err
		}
	}

	perm := info.Mode().Perm()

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
