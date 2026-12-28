// Command stampy digests and compresses files.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	flag "github.com/spf13/pflag"
)

const defaultManifestFilename = ".manifest.json"

var (
	version              = "dev"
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
	olderThan time.Duration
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

// main runs a specific command and handles outputting errors individually.
func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	if err := run(os.Args[1:]); err != nil {
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			for _, e := range joined.Unwrap() {
				fmt.Fprintf(os.Stderr, "error: %v\n", e)
			}
		} else {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
		}

		helpCmd := "stampy --help"

		if slices.ContainsFunc(commands, func(c command) bool { return c.name == os.Args[1] }) {
			helpCmd = fmt.Sprintf("stampy %s --help", os.Args[1])
		}

		fmt.Fprintf(os.Stderr, "\nRun '%s' for more information.\n", helpCmd)
		os.Exit(1)
	}
}

// run dispatches the top-level CLI command or global flag.
func run(args []string) error {
	cmd, cmdArgs := args[0], args[1:]

	switch cmd {
	case "-h", "--help", "help":
		printUsage()
		return nil
	case "-v", "--version", "version":
		printVersion()
		return nil
	}

	for _, c := range commands {
		if c.name == cmd {
			return c.action(c, cmdArgs)
		}
	}

	return fmt.Errorf("unknown command %q", cmd)
}

// runDigest parses options and digests files.
func runDigest(cmd command, args []string) error {
	fs := flag.NewFlagSet(cmd.name, flag.ExitOnError)

	var outputPath string
	var compressors []string
	fs.StringVarP(&outputPath, "output", "o", envString("STAMPY_OUTPUT", ""), "Destination `directory` of digested files (defaults to input dir)")
	fs.StringSliceVarP(&compressors, "compress", "c", envSlice("STAMPY_COMPRESS"), compressionUsage())

	setSubcommandUsage(fs, cmd)

	opts, err := parseOptions(fs, args)
	if err != nil {
		return err
	}

	if opts.compressors, err = normalize(compressors, normalizeCompressor); err != nil {
		return fmt.Errorf("invalid --compress: %w", err)
	}

	inputPaths, err := requireArgs(fs.Args(), "input path")
	if err != nil {
		return err
	}

	if outputPath != "" && len(inputPaths) > 1 {
		return errors.New("--output cannot be used with multiple input paths")
	}

	// Multiple input paths are supported.
	inRoots, err := openRoots(inputPaths, "input path")
	if err != nil {
		return err
	}
	defer closeRoots(inRoots)

	// Only 1 output path is supported.
	var outRoot *os.Root

	if outputPath != "" {
		roots, err := openRoots([]string{outputPath}, "output path")
		if err != nil {
			return err
		}

		outRoot = roots[0]
		defer func() { _ = outRoot.Close() }()
	}

	var digested []string
	var errs []error

	for _, inRoot := range inRoots {
		targetRoot := inRoot

		if outRoot != nil {
			targetRoot = outRoot
		}

		paths, err := digest(inRoot, targetRoot, opts)
		digested = append(digested, paths...)
		if err != nil {
			errs = append(errs, err)
		}
	}

	if err := errors.Join(errs...); err != nil {
		return err
	}

	if !opts.quiet {
		for _, p := range digested {
			fmt.Println(p)
		}

		if opts.dryRun {
			fmt.Printf("\nDry run: %d files would be created (no files were modified).\n", len(digested))
		}
	}

	return nil
}

// runClean parses options and cleans files.
func runClean(cmd command, args []string) error {
	fs := flag.NewFlagSet(cmd.name, flag.ExitOnError)

	var defaultOlderThan time.Duration
	if raw := strings.TrimSpace(os.Getenv("STAMPY_OLDER_THAN")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return fmt.Errorf("invalid STAMPY_OLDER_THAN %q: %w", raw, err)
		}

		defaultOlderThan = d
	}

	var all bool
	var olderThan time.Duration
	fs.BoolVarP(&all, "all", "a", false, "Delete all digested files (even if referenced) and the manifest")
	fs.DurationVarP(&olderThan, "older-than", "t", defaultOlderThan, "Delete unreferenced files older than `duration` (e.g. 15m, 1h)")

	setSubcommandUsage(fs, cmd)

	opts, err := parseOptions(fs, args)
	if err != nil {
		return err
	}

	if olderThan < 0 {
		return fmt.Errorf("invalid --older-than %q: cannot be negative", olderThan)
	}

	if all && olderThan > 0 {
		return errors.New("--older-than cannot be used with --all")
	}

	opts.all = all
	opts.olderThan = olderThan

	targetPaths, err := requireArgs(fs.Args(), "target path")
	if err != nil {
		return err
	}

	roots, err := openRoots(targetPaths, "target path")
	if err != nil {
		return err
	}
	defer closeRoots(roots)

	var removed []string
	var errs []error

	for _, root := range roots {
		paths, err := clean(root, opts)
		removed = append(removed, paths...)
		if err != nil {
			errs = append(errs, err)
		}
	}

	if err := errors.Join(errs...); err != nil {
		return err
	}

	if !opts.quiet {
		for _, p := range removed {
			fmt.Println(p)
		}

		if opts.dryRun {
			fmt.Printf("\nDry run: %d files would be removed (no files were modified).\n", len(removed))
		}
	}

	return nil
}

// openRoots opens every unique directory in paths as a scoped *os.Root. If any
// path fails to open, previously opened roots are closed and errors are joined.
func openRoots(paths []string, label string) ([]*os.Root, error) {
	roots := make([]*os.Root, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	var errs []error

	for _, p := range paths {
		// Prevent duplicates. This also helps if you pass a specific directory
		// name while also using a star pattern.
		cleaned := filepath.Clean(p)
		if _, exists := seen[cleaned]; exists {
			continue
		}
		seen[cleaned] = struct{}{}

		r, err := os.OpenRoot(p)
		if err != nil {
			if pathErr, ok := errors.AsType[*os.PathError](err); ok {
				err = pathErr.Err
			}

			// Collect all open errors before processing any files so we never
			// leave directories in a partially processed state.
			errs = append(errs, fmt.Errorf("opening %s %q: %w", label, p, err))
			continue
		}

		roots = append(roots, r)
	}

	// Avoid leaking OS file descriptors in case any directories did open.
	if len(errs) > 0 {
		closeRoots(roots)
		return nil, errors.Join(errs...)
	}

	return roots, nil
}

// closeRoots closes all open directory roots, ignoring close errors. That's
// safe since all files have already been accessed and closed.
func closeRoots(roots []*os.Root) {
	for _, r := range roots {
		_ = r.Close()
	}
}

// parseOptions handles shared subcommand options along with parsing and
// normalizing input. Input can come from env vars or flags where flags win.
func parseOptions(fs *flag.FlagSet, args []string) (options, error) {
	var opts options

	defaultDryRun, err := envBool("STAMPY_DRY_RUN", false)
	if err != nil {
		return options{}, err
	}

	defaultQuiet, err := envBool("STAMPY_QUIET", false)
	if err != nil {
		return options{}, err
	}

	fs.StringVarP(&opts.manifest, "manifest", "m", envString("STAMPY_MANIFEST", defaultManifestFilename), "Manifest `filename` inside the output dir")
	fs.StringSliceVarP(&opts.include, "include", "i", envSlice("STAMPY_INCLUDE"), "Glob `pattern` to include (comma-separated or repeated)")
	fs.StringSliceVarP(&opts.exclude, "exclude", "e", envSlice("STAMPY_EXCLUDE"), "Glob `pattern` to ignore (comma-separated or repeated)")
	fs.BoolVarP(&opts.dryRun, "dry-run", "d", defaultDryRun, "Preview changes without modifying any files")
	fs.BoolVarP(&opts.quiet, "quiet", "q", defaultQuiet, "Suppress non-error output")

	if err := fs.Parse(args); err != nil {
		return options{}, err
	}

	if opts.manifest, err = normalizeManifest(opts.manifest); err != nil {
		return options{}, fmt.Errorf("invalid --manifest: %w", err)
	}

	if opts.include, err = normalize(opts.include, normalizePattern); err != nil {
		return options{}, fmt.Errorf("invalid --include: %w", err)
	}

	if opts.exclude, err = normalize(opts.exclude, normalizePattern); err != nil {
		return options{}, fmt.Errorf("invalid --exclude: %w", err)
	}

	return opts, nil
}

// envString returns the trimmed value for key or fallback if unset.
func envString(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}

	return fallback
}

// envSlice splits a comma-separated value into a string slice or returns nil
// if unset or empty.
func envSlice(key string) []string {
	value := strings.TrimSpace(os.Getenv(key))

	if value == "" {
		return nil
	}

	return strings.Split(value, ",")
}

// envBool parses a value into a boolean, returning fallback if unset or empty.
func envBool(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))

	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("invalid %s %q: must be a boolean", key, value)
	}

	return parsed, nil
}

// setSubcommandUsage configures help output with usage, options and examples.
func setSubcommandUsage(fs *flag.FlagSet, cmd command) {
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "%s.\n\nUsage:\n  stampy %s <dirs...> [options]\n\nOptions:\n", cmd.summary, fs.Name())

		fs.PrintDefaults()

		if cmd.examples != "" {
			fmt.Fprintf(os.Stderr, "\nExamples:\n%s\n", cmd.examples)
		}
	}
}

// compressionUsage builds the help text for the --compress flag.
func compressionUsage() string {
	supported := strings.Join(supportedCompressorNames(), ", ")
	return fmt.Sprintf("Compression `format` to generate (supported: %s; comma-separated or repeated)", supported)
}

// requireArgs requires at least 1 positional directory is provided.
func requireArgs(args []string, label string) ([]string, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("missing required %s", label)
	}

	return args, nil
}

// supportedCompressorNames returns the list of valid compressor names.
func supportedCompressorNames() []string {
	names := make([]string, len(supportedCompressors))

	for i, c := range supportedCompressors {
		names[i] = c.name
	}

	return names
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

// printVersion prints the CLI version to stdout in 1 of 3 different ways:
//   - Release builds (-ldflags "-X main.version=v1.0.0") -> "stampy v1.0.0"
//   - Module installs ("go install ...@v1.0.0")          -> "stampy v1.0.0"
//   - Local builds ("go build" / "go run .")             -> "stampy dev"
func printVersion() {
	v := version

	// Fallback for "go install ...@vX.Y.Z", where -ldflags isn't used but Go
	// embeds the module version into the binary's build info.
	if v == "dev" {
		if info, ok := debug.ReadBuildInfo(); ok {
			switch info.Main.Version {
			case "", "(devel)":
				// Ignore empty or local development metadata, keep "dev".
			default:
				v = info.Main.Version
			}
		}
	}

	fmt.Printf("stampy %s\n", v)
}

// printUsage prints the top-level CLI help text to stderr.
func printUsage() {
	fmt.Fprintln(os.Stderr, `Digest and compress files along with creating a manifest file to track them.

Usage: stampy <command> <dirs...> [options]

Commands:`)

	for _, c := range commands {
		fmt.Fprintf(os.Stderr, "  %-8s %s\n", c.name, c.summary)
	}

	fmt.Fprintln(os.Stderr, `  version  Print version information

Run 'stampy <command> --help' for command-specific options and examples.`)
}
