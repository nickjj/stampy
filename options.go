package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
)

const defaultManifestFilename = ".manifest.json"

var (
	skipDirs             = []string{".git", ".well-known"}
	digestedFileRegex    = regexp.MustCompile(`-[a-f0-9]{32}(?:\.[^.]+)?$`)
	supportedCompressors = []compressor{
		{name: "gzip", ext: ".gz"},
	}
)

type options struct {
	// Shared between digest and clean.
	manifest string
	include  []string
	exclude  []string
	dryRun   bool
	quiet    bool

	// Specific to digest.
	compressors []compressor

	// Specific to clean.
	all       bool
	keep      int
	olderThan time.Duration
}

// normalize trims, validates and deduplicates shared option values.
func (opts options) normalize() (options, error) {
	var err error

	if opts.manifest, err = normalizeManifest(opts.manifest); err != nil {
		return options{}, fmt.Errorf("invalid manifest: %w", err)
	}

	if opts.include, err = normalize(opts.include, normalizePattern); err != nil {
		return options{}, fmt.Errorf("invalid include: %w", err)
	}

	if opts.exclude, err = normalize(opts.exclude, normalizePattern); err != nil {
		return options{}, fmt.Errorf("invalid exclude: %w", err)
	}

	return opts, nil
}

// validateClean ensures clean-specific options have valid values.
func (opts options) validateClean() error {
	if opts.keep < 0 {
		return fmt.Errorf("invalid keep %d: cannot be negative", opts.keep)
	}

	if opts.olderThan < 0 {
		return fmt.Errorf("invalid older-than %q: cannot be negative", opts.olderThan)
	}

	return nil
}

type compressor struct {
	name string
	ext  string
}

// compress encodes data using the configured compression algorithm.
func (c compressor) compress(data []byte) ([]byte, error) {
	switch c.name {
	case "gzip":
		return compressGzip(data)
	default:
		return nil, fmt.Errorf("unknown compressor: %s", c.name)
	}
}

// normalize trims, validates, and deduplicates a slice of raw flag values.
func normalize[T comparable](items []string, fn func(string) (T, error)) ([]T, error) {
	var result []T

	for _, item := range items {
		normalized, err := fn(item)
		if err != nil {
			return nil, err
		}

		if !slices.Contains(result, normalized) {
			result = append(result, normalized)
		}
	}

	return result, nil
}

// normalizeManifest ensures the manifest is a filename and not a path.
func normalizeManifest(value string) (string, error) {
	name := strings.TrimSpace(value)

	if name == "" {
		return "", errors.New("cannot be empty")
	}

	// The VolumeName check is mainly for Windows to prevent C:.manifest.json
	// which is technically a valid "drive-relative" path.
	if name == "." ||
		name == ".." ||
		strings.ContainsAny(name, `/\`) ||
		filepath.VolumeName(name) != "" {
		return "", fmt.Errorf("%q must be a filename without path separators", value)
	}

	return name, nil
}

// normalizePattern trims and validates a glob pattern using doublestar syntax.
func normalizePattern(value string) (string, error) {
	// Normalizes \ to / for Windows compatibility. This only happens on Windows.
	pattern := filepath.ToSlash(strings.TrimSpace(value))

	if pattern == "" {
		return "", errors.New("cannot be empty")
	}

	// Trailing slashes (like "vendor/") mean the user passed a directory path.
	// Expanding it to "vendor/**" makes it match everything inside that directory
	// recursively without matching a plain file named "vendor".
	if strings.HasSuffix(pattern, "/") {
		trimmed := strings.TrimRight(pattern, "/")
		if trimmed != "" {
			pattern = trimmed + "/**"
		}
	}

	// Validating it to catch malformed glob syntax. This is important because
	// the digester expects valid syntax and silently ignores errors. We want
	// to fail here and provide useful feedback early to users.
	if !doublestar.ValidatePattern(pattern) {
		return "", fmt.Errorf("%q: invalid glob pattern", value)
	}

	return pattern, nil
}

// normalizeCompressor matches a compressor name in a case insensitive way.
func normalizeCompressor(value string) (compressor, error) {
	format := strings.ToLower(strings.TrimSpace(value))

	if format == "" {
		return compressor{}, errors.New("cannot be empty")
	}

	for _, c := range supportedCompressors {
		if c.name == format {
			return c, nil
		}
	}

	supported := strings.Join(supportedCompressorNames(), ", ")

	return compressor{}, fmt.Errorf("%q is unsupported (supported: %s)", format, supported)
}

// supportedCompressorNames returns the list of valid compressor names.
func supportedCompressorNames() []string {
	names := make([]string, len(supportedCompressors))

	for i, c := range supportedCompressors {
		names[i] = c.name
	}

	return names
}
