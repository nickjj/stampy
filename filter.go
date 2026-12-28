package main

import (
	"path"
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
// Matching follows fd / rg conventions:
//  1. Patterns without "/" ("*.js") match against the filename only, they
//     match recursively in a directory acting the same as "**/*.js".
//  2. Patterns with "/" ("vendor/*.js") match against files only within
//     that directory level. You can use "**" to match recursively in a
//     directory (--exclude "vendor/**/*.ico").
//  3. Plain directory names without glob characters ("css" or "admin/css")
//     match everything recursively in that directory.
func matchesAny(relPath string, patterns []string) bool {
	filename := path.Base(relPath)

	for _, pattern := range patterns {
		// Conventions #1 and #2: patterns without "/" match against the
		// filename only; patterns with "/" match against the full relPath.
		target := filename
		if strings.Contains(pattern, "/") {
			target = relPath
		}

		if matched, _ := doublestar.Match(pattern, target); matched {
			return true
		}

		// Convention #3: plain directory names without glob syntax ("css" or
		// "admin/css") match all files inside that directory recursively.
		if !strings.ContainsAny(pattern, globChars) {
			if strings.Contains(pattern, "/") {
				// Anchored path ("assets/vendor" matches "assets/vendor/app.js").
				if strings.HasPrefix(relPath, pattern+"/") {
					return true
				}
			} else if dir := path.Dir(relPath); dir != "." {
				// Unanchored directory name ("vendor" matches "vendor/app.js"
				// as well as "assets/vendor/app.js").
				for segment := range strings.SplitSeq(dir, "/") {
					if segment == pattern {
						return true
					}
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
