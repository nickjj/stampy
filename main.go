// Stampy digests and compresses files then writes a manifest to track them.
// It is a standalone CLI tool that works with any language or web framework.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	flag "github.com/spf13/pflag"
)

var version = "dev"

// main runs a specific command and handles outputting errors individually.
func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	if err := run(os.Args[1:]); err != nil {
		printErrors(err)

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
	fs.StringVarP(&outputPath, "output", "o", "", "Destination `directory` of digested files (defaults to input dir)")
	fs.StringSliceVarP(&compressors, "compress", "c", nil, compressionUsage())

	setSubcommandUsage(fs, cmd)

	opts, err := parseOptions(fs, args)
	if err != nil {
		return err
	}

	if opts.compressors, err = normalize(compressors, normalizeCompressor); err != nil {
		return fmt.Errorf("invalid --compress: %w", err)
	}

	inputPaths := fs.Args()
	if len(inputPaths) == 0 {
		return errors.New("missing required input path")
	}

	if outputPath != "" && len(inputPaths) > 1 {
		return errors.New("--output cannot be used with multiple input paths")
	}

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

	return processRoots(inputPaths, "input path", "created", opts, func(inRoot *os.Root) ([]string, error) {
		targetRoot := inRoot

		if outRoot != nil {
			targetRoot = outRoot
		}

		return digest(inRoot, targetRoot, opts)
	})
}

// runClean parses options and cleans files.
func runClean(cmd command, args []string) error {
	fs := flag.NewFlagSet(cmd.name, flag.ExitOnError)

	var all bool
	var keep int
	var olderThan time.Duration
	fs.BoolVarP(&all, "all", "a", false, "Delete all digested and compressed files (including the manifest)")
	fs.IntVarP(&keep, "keep", "k", 2, "Number of inactive (old) versions to keep")
	fs.DurationVarP(&olderThan, "older-than", "t", time.Hour, "Delete inactive versions older than `duration` (e.g. 15m, 1h)")

	setSubcommandUsage(fs, cmd)

	opts, err := parseOptions(fs, args)
	if err != nil {
		return err
	}

	if all && fs.Changed("keep") {
		return errors.New("--keep cannot be used with --all")
	}

	if all && fs.Changed("older-than") {
		return errors.New("--older-than cannot be used with --all")
	}

	opts.all = all
	opts.keep = keep
	opts.olderThan = olderThan

	targetPaths := fs.Args()
	if len(targetPaths) == 0 {
		return errors.New("missing required target path")
	}

	return processRoots(targetPaths, "target path", "deleted", opts, func(root *os.Root) ([]string, error) {
		return clean(root, opts)
	})
}

// processRoots opens each directory path in a scoped *os.Root and runs fn on
// each root. It prints affected paths and dry-run totals unless opts.quiet is
// enabled.
func processRoots(
	dirs []string,
	label string,
	dryRunVerb string,
	opts options,
	fn func(root *os.Root) ([]string, error),
) error {
	roots, err := openRoots(dirs, label)
	if err != nil {
		return err
	}
	defer closeRoots(roots)

	var files []string
	var errs []error

	for _, root := range roots {
		rootFiles, err := fn(root)
		files = append(files, rootFiles...)

		if err != nil {
			errs = append(errs, err)
		}
	}

	if err := errors.Join(errs...); err != nil {
		return err
	}

	if opts.quiet {
		return nil
	}

	for _, f := range files {
		fmt.Println(f)
	}

	if opts.dryRun {
		fmt.Printf("\nDry run: %d files would be %s (no files were modified).\n", len(files), dryRunVerb)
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

// parseOptions registers shared subcommand flags and populates options from
// CLI flags or environment variables with flags taking precedence.
func parseOptions(fs *flag.FlagSet, args []string) (options, error) {
	var opts options

	fs.StringVarP(&opts.manifest, "manifest", "m", defaultManifestFilename, "Manifest `filename` inside the output dir")
	fs.StringSliceVarP(&opts.include, "include", "i", nil, "Glob `pattern` to include (comma-separated or repeated)")
	fs.StringSliceVarP(&opts.exclude, "exclude", "e", nil, "Glob `pattern` to ignore (comma-separated or repeated)")
	fs.BoolVarP(&opts.dryRun, "dry-run", "d", false, "Preview changes without modifying any files")
	fs.BoolVarP(&opts.quiet, "quiet", "q", false, "Suppress non-error output")

	if err := fs.Parse(args); err != nil {
		return options{}, err
	}

	if err := applyEnv(fs); err != nil {
		return options{}, err
	}

	return opts, nil
}

// applyEnv sets any flag not explicitly provided on the CLI from a matching
// STAMPY_<FLAG_NAME> environment variable.
func applyEnv(fs *flag.FlagSet) error {
	var errs []error

	// Loop through all flags.
	fs.VisitAll(func(f *flag.Flag) {
		// Make sure flags always beat environment variables and skip --all since
		// it has no matching environment variable.
		if f.Changed || f.Name == "all" {
			return
		}

		envVar := "STAMPY_" + strings.ToUpper(strings.ReplaceAll(f.Name, "-", "_"))
		val := strings.TrimSpace(os.Getenv(envVar))

		// Use the flag's default if the env var is empty.
		if val == "" {
			return
		}

		// pflag will parse values into their Go type when fs.Set is run.
		if err := fs.Set(f.Name, val); err != nil {

			// Strip pflag's flag-specific prefix (e.g. `invalid argument "x" for
			// "--dry-run" flag: `) so the error points directly to the env var.
			msg := err.Error()
			if _, after, ok := strings.Cut(msg, ": "); ok {
				msg = after
			}

			errs = append(errs, fmt.Errorf("invalid %s %q: %s", envVar, val, msg))
		}
	})

	return errors.Join(errs...)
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

// printErrors writes each error in err to stderr, recursively unwrapping any
// joined errors so every error gets its own "error: " prefix.
func printErrors(err error) {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range joined.Unwrap() {
			printErrors(e)
		}

		return
	}

	fmt.Fprintf(os.Stderr, "error: %v\n", err)
}
