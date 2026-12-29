package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

// clean scans the root directory and removes unreferenced digested files (and
// matching compressed files) that match the filter options. When opts.all is
// true, all digested files, compressed files, and the manifest itself are
// deleted. Original files are never deleted.
func clean(root *os.Root, opts options) ([]string, error) {
	var files map[string]struct{}

	if !opts.all {
		var err error

		files, err = loadManifest(root, opts.manifest)
		if err != nil {
			return nil, err
		}
	}

	var removed []string
	var errs []error

	now := time.Now()

	walkErr := fs.WalkDir(root.FS(), ".", func(relPath string, d fs.DirEntry, err error) error {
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

		if !isCleanable(relPath, opts, files) {
			return nil
		}

		if opts.olderThan > 0 {
			info, err := d.Info()
			if err != nil {
				errs = append(errs, fmt.Errorf("stat %q: %w", relPath, err))
				return nil
			}

			if now.Sub(info.ModTime()) < opts.olderThan {
				return nil
			}
		}

		if err := removeFile(root, relPath, opts.dryRun); err != nil {
			errs = append(errs, fmt.Errorf("removing %q: %w", relPath, err))
		} else {
			removed = append(removed, path.Join(root.Name(), relPath))
		}

		return nil
	})

	if walkErr != nil {
		errs = append(errs, fmt.Errorf("scanning %q: %w", root.Name(), walkErr))
	}

	if opts.all {
		if _, err := root.Stat(opts.manifest); err == nil {
			if err := removeFile(root, opts.manifest, opts.dryRun); err != nil {
				errs = append(errs, fmt.Errorf("removing manifest %q: %w", opts.manifest, err))
			} else {
				removed = append(removed, path.Join(root.Name(), opts.manifest))
			}
		}
	}

	return removed, errors.Join(errs...)
}

// loadManifest reads the manifest file from root and returns the set of
// digested relative paths that should not be deleted.
func loadManifest(root *os.Root, manifestPath string) (map[string]struct{}, error) {
	data, err := root.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("reading manifest %q: %w", path.Join(root.Name(), manifestPath), err)
	}

	var manifest map[string]string
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("decoding manifest %q: %w", path.Join(root.Name(), manifestPath), err)
	}

	if len(manifest) == 0 {
		return nil, fmt.Errorf("manifest %q has no entries", path.Join(root.Name(), manifestPath))
	}

	// Collect the referenced digested paths into a set for O(1) lookups.
	files := make(map[string]struct{}, len(manifest))
	for _, digested := range manifest {
		files[digested] = struct{}{}
	}

	return files, nil
}

// isCleanable determines if a path is a digested file (or a supported compressed
// file when opts.all is set). It skips files still referenced in the manifest
// unless opts.all is enabled and accounts for filter options.
func isCleanable(relPath string, opts options, files map[string]struct{}) bool {
	filename := path.Base(relPath)
	_, ext := splitExt(filename)

	// Strip the compressor extension so checks use the underlying file, for example
	// "app.css.gz" gets turned into "app.css".
	isCompressed := slices.ContainsFunc(supportedCompressors, func(c compressor) bool {
		return c.ext == ext
	})
	if isCompressed {
		relPath = strings.TrimSuffix(relPath, ext)
		filename = path.Base(relPath)
	}

	isDigested := digestedFileRegex.MatchString(filename)

	if opts.all {
		if !isDigested && !isCompressed {
			return false
		}
	} else {
		_, inManifest := files[relPath]
		if !isDigested || inManifest {
			return false
		}
	}

	return matchesFilter(undigestRelPath(relPath), opts.include, opts.exclude)
}

// removeFile deletes the relative path to root, ignoring os.ErrNotExist so
// missing files are treated as already removed.
func removeFile(root *os.Root, relPath string, dryRun bool) error {
	if !dryRun {
		if err := root.Remove(relPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	return nil
}

// undigestRelPath strips the 32-character digest from a relative path so
// generated files can be matched against include/exclude filters using their
// original filenames.
func undigestRelPath(relPath string) string {
	filename := path.Base(relPath)

	loc := digestedFileRegex.FindStringIndex(filename)
	if loc == nil {
		return relPath
	}

	_, ext := splitExt(filename)
	filename = filename[:loc[0]] + ext

	return path.Join(path.Dir(relPath), filename)
}
