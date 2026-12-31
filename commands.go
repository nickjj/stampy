package main

import (
	"strings"
)

type command struct {
	name     string
	summary  string
	examples string
	action   func(cmd command, args []string) error
}

var commands = []command{
	{
		name:     "digest",
		summary:  "Generate digested files and manifest",
		examples: indent(digestExamples, "  "),
		action:   runDigest,
	},
	{
		name:     "clean",
		summary:  "Delete inactive digested files",
		examples: indent(cleanExamples, "  "),
		action:   runClean,
	},
}

const (
	digestExamples = `
# Digest all files in public/ and write digested files to the same directory.
stampy digest ./public

# Same as above but pick a custom output directory.
stampy digest ./public --output ./dist

# Same as above and additionally gzip the files.
stampy digest ./public --compress gzip --output ./dist

# Preview digesting multiple directories at once without creating any files.
stampy digest ./public ./admin/public --dry-run

# Include only CSS and JS files (recursively) but also skip special.css.
stampy digest ./public --include '*.css,*.js' --exclude 'special.css'

# Ignore source maps, favicon.ico and everything inside all vendor/ directories.
stampy digest ./public --exclude '*.map,favicon.ico,vendor/'

# Skip JSON data files nested under data/ while digesting everything else.
stampy digest ./public --exclude 'data/**/*.json'

# Digest all files recursively except root files (good for ignoring robots.txt, favicon.ico, etc.)
stampy digest ./public --include '*/**/*'
`

	cleanExamples = `
# Delete inactive digested files (and their compressed files) from public/ that
# are no longer in .manifest.json. Original source files and the manifest file
# are left untouched.
#
# Out of the box this is safe to run in cron jobs or after deployments because
# it keeps 2 inactive (old) copies and files newer than 1 hour so it avoids
# race conditions or timing issues related to deploying and cleaning.
stampy clean ./public

# Only retain assets newer than 15 minutes instead of the 1 hour default.
stampy clean ./public --older-than 15m

# Delete all inactive digested files immediately without keeping old versions.
stampy clean ./public --keep 0 --older-than 0

# Delete everything including active files in the manifest file, all supported
# compressed files and the manifest file itself.
stampy clean ./public --all

# Clean multiple directories at once and suppress non-error output.
stampy clean ./public ./admin/public --quiet

# Clean only CSS and JS digested files while leaving all vendor/ dirs untouched.
stampy clean ./public --include '*.css,*.js' --exclude 'vendor/'

# Clean a directory that used a custom manifest filename.
stampy clean ./public --manifest cache_manifest.json

# Preview what files would be deleted without deleting anything.
stampy clean ./public --dry-run
`
)

// indent trims outer newlines and prefixes each non-empty line with prefix.
func indent(text, prefix string) string {
	trimmed := strings.Trim(text, "\n")
	if trimmed == "" {
		return ""
	}

	lines := strings.Split(trimmed, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = prefix + line
		}
	}

	return strings.Join(lines, "\n")
}
