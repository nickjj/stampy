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

// digestedFile groups a digested file with its compressed variants so they are
// evaluated and deleted together as a single unit.
type digestedFile struct {
	uncompressedPath string
	latestModTime    time.Time
	paths            []string
}

// clean scans the root directory and deletes inactive digested files (and
// matching compressed files) that match the filter options. When opts.all is
// true, all digested files, compressed files, and the manifest itself are
// deleted. Original files are never deleted.
func clean(root *os.Root, opts options) ([]string, error) {
	var err error
	if opts, err = opts.normalize(); err != nil {
		return nil, err
	}

	if err := opts.validateClean(); err != nil {
		return nil, err
	}

	var files map[string]struct{}

	if !opts.all {
		var err error

		files, err = loadManifest(root, opts.manifest)
		if err != nil {
			return nil, err
		}
	}

	var errs []error
	digestedFiles := make(map[string]*digestedFile)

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

		uncompressedPath, ok := isCleanable(relPath, opts, files)
		if !ok {
			return nil
		}

		var modTime time.Time

		// Only get the file's modified time if we need to.
		if !opts.all && (opts.keep > 0 || opts.olderThan > 0) {
			info, err := d.Info()
			if err != nil {
				errs = append(errs, fmt.Errorf("stat %q: %w", relPath, err))
				return nil
			}

			modTime = info.ModTime()
		}

		// Pair a digested file with its compressed variants (app-1234.css and
		// app-1234.css.gz) so --keep counts them as one version rather than
		// separate files. Both share the latest timestamp when checking --older-than.
		df := digestedFiles[uncompressedPath]
		if df == nil {
			df = &digestedFile{
				uncompressedPath: uncompressedPath,
				latestModTime:    modTime,
			}

			digestedFiles[uncompressedPath] = df
		} else if modTime.After(df.latestModTime) {
			df.latestModTime = modTime
		}

		df.paths = append(df.paths, relPath)

		return nil
	})

	if walkErr != nil {
		errs = slices.Insert(errs, 0, fmt.Errorf("scanning %q: %w", root.Name(), walkErr))
	}

	// Group digested versions by their original source path so --keep counts
	// versions per file (e.g., keeping 2 versions of app.css and 2 of app.js)
	// rather than keeping 2 files total across the entire directory.
	fileVersions := make(map[string][]*digestedFile)
	for _, df := range digestedFiles {
		originalPath := undigestRelPath(df.uncompressedPath)
		fileVersions[originalPath] = append(fileVersions[originalPath], df)
	}

	var deleted []string
	now := time.Now()

	for _, versions := range fileVersions {
		if !opts.all {
			// Sort newest versions first, breaking timestamp ties alphabetically.
			slices.SortFunc(versions, func(a, b *digestedFile) int {
				if cmp := b.latestModTime.Compare(a.latestModTime); cmp != 0 {
					return cmp
				}

				return strings.Compare(a.uncompressedPath, b.uncompressedPath)
			})

			versions = versions[min(opts.keep, len(versions)):]
		}

		// Delete the digested file and its compressed variants unless --older-than
		// is enabled (and --all is not) and the version isn't old enough yet.
		for _, df := range versions {
			if !opts.all && opts.olderThan > 0 && now.Sub(df.latestModTime) < opts.olderThan {
				continue
			}

			for _, relPath := range df.paths {
				if err := deleteFile(root, relPath, opts.dryRun); err != nil {
					errs = append(errs, fmt.Errorf("removing %q: %w", relPath, err))
				} else {
					deleted = append(deleted, path.Join(root.Name(), relPath))
				}
			}
		}
	}

	if opts.all {
		if _, err := root.Stat(opts.manifest); err == nil {
			if err := deleteFile(root, opts.manifest, opts.dryRun); err != nil {
				errs = append(errs, fmt.Errorf("removing manifest %q: %w", opts.manifest, err))
			} else {
				deleted = append(deleted, path.Join(root.Name(), opts.manifest))
			}
		}
	}

	slices.Sort(deleted)

	return deleted, errors.Join(errs...)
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

// isCleanable determines if relPath is an inactive digested file (or any
// supported compressed file when opts.all is set) and also returns its
// uncompressed path.
func isCleanable(relPath string, opts options, files map[string]struct{}) (string, bool) {
	filename := path.Base(relPath)
	_, ext := splitExt(filename)

	// Strip the compressor extension so checks use the underlying file, for example
	// "app.css.gz" gets turned into "app.css".
	isCompressed := isCompressedExt(ext)
	if isCompressed {
		relPath = strings.TrimSuffix(relPath, ext)
		filename = path.Base(relPath)
	}

	isDigested := digestedFileRegex.MatchString(filename)

	_, inManifest := files[relPath]
	if (isDigested && !inManifest) || (opts.all && isCompressed) {
		return relPath, matchesFilter(undigestRelPath(relPath), opts.include, opts.exclude)
	}

	return "", false
}

// deleteFile deletes the relative path to root, ignoring os.ErrNotExist so
// missing files are treated as already deleted.
func deleteFile(root *os.Root, relPath string, dryRun bool) error {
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
