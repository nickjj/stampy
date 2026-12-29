package main

import (
	"path"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// globChars are the metacharacters recognized by doublestar.
const globChars = "*?[{\\"

// matchesFilter determines if the path matches user supplied filters.
func matchesFilter(relPath string, include, exclude []string) bool {
	if len(include) > 0 && !matchesAny(relPath, include) {
		return false
	}

	return !matchesAny(relPath, exclude)
}

// matchesAny reports whether relPath matches any of the glob patterns.
//
// Matching follows similar glob conventions to rg and fd:
//  1. Patterns without "/" ("*.js") match only the filename, so they
//     apply at any depth (acting the same as "**/*.js").
//  2. Patterns with "/" match against the full relative path, where "*"
//     matches one level ("vendor/*.js") and "**" is recursive ("vendor/**").
//  3. Plain directory names without glob syntax match recursively at any
//     depth without "/" ("vendor") or from the root with "/" ("admin/css").
func matchesAny(relPath string, patterns []string) bool {
	filename := path.Base(relPath)
	dir := path.Dir(relPath)

	for _, pattern := range patterns {
		hasSlash := strings.Contains(pattern, "/")

		// Conventions #1 and #2: patterns without "/" match against the
		// filename only, patterns with "/" match against the full relPath.
		target := filename
		if hasSlash {
			target = relPath
		}

		if matched, _ := doublestar.Match(pattern, target); matched {
			return true
		}

		// Convention #3: plain directory names without glob syntax ("css" or
		// "admin/css") match all files inside that directory recursively.
		if strings.ContainsAny(pattern, globChars) {
			continue
		}

		if hasSlash {
			if strings.HasPrefix(relPath, pattern+"/") {
				return true
			}
		} else if dir != "." {
			for segment := range strings.SplitSeq(dir, "/") {
				if segment == pattern {
					return true
				}
			}
		}
	}

	return false
}

// splitExt splits filename into its base name and extension. For example
// "app.css" becomes "app" and ".css". For dotfiles without an extension (like
// ".htaccess") it returns the full filename with an empty extension.
func splitExt(filename string) (name, ext string) {
	ext = path.Ext(filename)
	if ext == filename {
		return filename, ""
	}

	return strings.TrimSuffix(filename, ext), ext
}

// isCompressedExt reports whether an ext matches any compressor extension.
func isCompressedExt(ext string) bool {
	return slices.ContainsFunc(supportedCompressors, func(c compressor) bool {
		return c.ext == ext
	})
}
