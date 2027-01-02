package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"
)

var binPath string

// TestMain builds the stampy CLI binary once into a temporary directory with a
// test version injected, runs all tests against it and cleans up on exit.
func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

// runTests builds and runs the CLI as a real subprocess rather than calling
// main() in-process so tests verify actual exit codes, flags, stdout / stderr
// and binary version injection. Because `go test -race` and `-cover` only
// instrument the test runner by default, this helper mirrors those build flags
// onto the compiled binary so they continue to work.
func runTests(m *testing.M) int {
	tmpDir, err := os.MkdirTemp("", "stampy-bin-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "creating temp dir: %v\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	binName := "stampy"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath = filepath.Join(tmpDir, binName)

	buildArgs := []string{"build", "-ldflags", "-X main.version=v1.2.3", "-o", binPath}
	var covDir string

	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "-race":
				if s.Value == "true" {
					buildArgs = append(buildArgs, "-race")
				}
			case "-cover":
				if s.Value == "true" {
					covDir = filepath.Join(tmpDir, "cov")
					if err := os.MkdirAll(covDir, 0o755); err != nil {
						fmt.Fprintf(os.Stderr, "creating cov dir: %v\n", err)
						return 1
					}
					_ = os.Setenv("GOCOVERDIR", covDir)
					buildArgs = append(buildArgs, "-cover")
				}
			}
		}
	}
	buildArgs = append(buildArgs, ".")

	if out, err := exec.Command("go", buildArgs...).CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building binary: %v\n%s\n", err, out)
		return 1
	}

	code := m.Run()

	if covDir != "" {
		if out, err := exec.Command("go", "tool", "covdata", "percent", "-i="+covDir).CombinedOutput(); err == nil {
			fmt.Fprint(os.Stderr, string(out))
		}
		for i, arg := range os.Args {
			if p, ok := strings.CutPrefix(arg, "-test.coverprofile="); ok {
				_ = exec.Command("go", "tool", "covdata", "textfmt", "-i="+covDir, "-o="+p).Run()
			} else if arg == "-test.coverprofile" && i+1 < len(os.Args) {
				_ = exec.Command("go", "tool", "covdata", "textfmt", "-i="+covDir, "-o="+os.Args[i+1]).Run()
			}
		}
	}

	return code
}

// runCLI runs stampy with args and returns its captured stdout / stderr and
// exit code.
func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()

	return runCLIWithEnv(t, nil, args...)
}

// runCLIWithEnv runs stampy with extra STAMPY_* environment overrides,
// stripping any pre-existing STAMPY_* variables from the host environment so
// tests remain deterministic.
func runCLIWithEnv(t *testing.T, env map[string]string, args ...string) (string, string, int) {
	t.Helper()

	cmd := exec.Command(binPath, args...)

	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "STAMPY_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}

	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	exitCode := 0
	if err := cmd.Run(); err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			exitCode = exitErr.ExitCode()
		} else {
			t.Fatalf("running %v: %v", args, err)
		}
	}

	return outBuf.String(), errBuf.String(), exitCode
}

// mustRunCLI runs stampy with args, failing the test if the exit code is
// non-zero and returns captured stdout.
func mustRunCLI(t *testing.T, args ...string) string {
	t.Helper()

	return mustRunCLIWithEnv(t, nil, args...)
}

// mustRunCLIWithEnv runs stampy with env overrides and args, failing the test
// if the exit code is non-zero and returns captured stdout.
func mustRunCLIWithEnv(t *testing.T, env map[string]string, args ...string) string {
	t.Helper()

	stdout, stderr, code := runCLIWithEnv(t, env, args...)
	if code != 0 {
		t.Fatalf("stampy %v failed (code %d):\n%s", args, code, stderr)
	}

	return stdout
}

// seedFiles creates fixture files inside root from a map of slash-separated
// relative paths to contents, creating any missing parent directories.
func seedFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()

	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}

		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
}

// listRelFiles returns all file paths under root as sorted, forward-slash
// relative paths for deterministic cross-platform tests.
func listRelFiles(t *testing.T, root string) []string {
	t.Helper()

	var files []string

	err := fs.WalkDir(os.DirFS(root), ".", func(relPath string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		files = append(files, relPath)

		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}

	slices.Sort(files)

	return files
}

// assertFiles verifies that the files under root match want exactly, printing
// missing and unexpected files on separate lines for readable test failures.
func assertFiles(t *testing.T, root string, want []string) {
	t.Helper()

	assertStringSet(t, "directory file", listRelFiles(t, root), want)
}

// assertManifestKeys verifies that manifest contains exact keys matching want,
// printing missing and unexpected keys on separate lines for readable failures.
func assertManifestKeys(t *testing.T, manifest map[string]string, want []string) {
	t.Helper()

	assertStringSet(t, "manifest key", slices.Sorted(maps.Keys(manifest)), want)
}

// assertStringSet compares two string slices as sets and fails with a clean
// line-by-line diff of missing and unexpected entries.
func assertStringSet(t *testing.T, label string, got, want []string) {
	t.Helper()

	gotSorted := slices.Clone(got)
	slices.Sort(gotSorted)

	wantSorted := slices.Clone(want)
	slices.Sort(wantSorted)

	if slices.Equal(gotSorted, wantSorted) {
		return
	}

	var missing, extra []string

	for _, v := range wantSorted {
		if !slices.Contains(gotSorted, v) {
			missing = append(missing, v)
		}
	}

	for _, v := range gotSorted {
		if !slices.Contains(wantSorted, v) {
			extra = append(extra, v)
		}
	}

	var msg strings.Builder
	msg.WriteString(label)
	msg.WriteString(" mismatch:\n")

	if len(missing) > 0 {
		msg.WriteString("  missing:\n")
		for _, v := range missing {
			msg.WriteString("    - ")
			msg.WriteString(v)
			msg.WriteString("\n")
		}
	}

	if len(extra) > 0 {
		msg.WriteString("  unexpected:\n")
		for _, v := range extra {
			msg.WriteString("    + ")
			msg.WriteString(v)
			msg.WriteString("\n")
		}
	}

	t.Fatal(msg.String())
}

// assertContainsAll verifies that got contains every expected substring.
func assertContainsAll(t *testing.T, label, got string, wants []string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("%s missing %q\ngot:\n%s", label, want, got)
		}
	}
}

// readManifest loads and decodes the default manifest file (.manifest.json)
// from dir and fails if it's missing or invalid JSON.
func readManifest(t *testing.T, dir string) map[string]string {
	t.Helper()

	return readManifestFile(t, dir, defaultManifestFilename)
}

// readManifestFile loads and decodes a custom-named JSON manifest file from
// dir and fails if it's missing or invalid JSON.
func readManifestFile(t *testing.T, dir, name string) map[string]string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("reading manifest %s: %v", name, err)
	}

	var manifest map[string]string
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("unmarshaling manifest %s: %v", name, err)
	}

	return manifest
}

// readGzipFile decompresses a .gz file on disk and verifies its gzip header
// and trailing CRC32 checksum, failing the test on any error.
func readGzipFile(t *testing.T, path string) string {
	t.Helper()

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("opening gz file %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()

	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip reader for %s: %v", path, err)
	}
	defer func() { _ = zr.Close() }()

	data, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("reading gzip %s: %v", path, err)
	}

	return string(data)
}

func TestCLI_Version(t *testing.T) {
	t.Parallel()

	const want = "stampy v1.2.3"

	for _, arg := range []string{"-v", "--version", "version"} {
		t.Run(arg, func(t *testing.T) {
			t.Parallel()

			stdout := mustRunCLI(t, arg)
			if got := strings.TrimSpace(stdout); got != want {
				t.Errorf("stdout = %q, want %q", got, want)
			}
		})
	}
}

func TestCLI_HelpAndUnknownCommands(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantErr  []string
	}{
		{
			name:     "no arguments prints root usage and exits 1",
			args:     nil,
			wantCode: 1,
			wantErr:  []string{"Usage: stampy <command> <dirs...> [options]", "digest", "clean", "version"},
		},
		{
			name:     "root -h exits 0",
			args:     []string{"-h"},
			wantCode: 0,
			wantErr:  []string{"Usage: stampy <command> <dirs...> [options]", "digest", "clean", "version"},
		},
		{
			name:     "root --help exits 0",
			args:     []string{"--help"},
			wantCode: 0,
			wantErr:  []string{"Usage: stampy <command> <dirs...> [options]", "digest", "clean", "version"},
		},
		{
			name:     "root help subcommand exits 0",
			args:     []string{"help"},
			wantCode: 0,
			wantErr:  []string{"Usage: stampy <command> <dirs...> [options]", "digest", "clean", "version"},
		},
		{
			name:     "digest --help exits 0",
			args:     []string{"digest", "--help"},
			wantCode: 0,
			wantErr:  []string{"Usage:", "stampy digest <dirs...> [options]", "--output", "--manifest", "--include", "--exclude", "--compress", "--dry-run", "--quiet"},
		},
		{
			name:     "clean --help exits 0",
			args:     []string{"clean", "--help"},
			wantCode: 0,
			wantErr:  []string{"Usage:", "stampy clean <dirs...> [options]", "--all", "--manifest", "--include", "--exclude", "--older-than", "--dry-run", "--quiet"},
		},
		{
			name:     "unknown command points to root help",
			args:     []string{"compile"},
			wantCode: 1,
			wantErr:  []string{`error: unknown command "compile"`, "Run 'stampy --help' for more information."},
		},
		{
			name:     "unknown subcommand flag exits 2 with subcommand usage",
			args:     []string{"digest", "--unknown-flag"},
			wantCode: 2,
			wantErr:  []string{"unknown flag: --unknown-flag", "stampy digest <dirs...> [options]"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stdout, stderr, code := runCLI(t, tt.args...)
			if code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d\nstderr:\n%s", code, tt.wantCode, stderr)
			}
			if stdout != "" {
				t.Errorf("expected empty stdout, got %q", stdout)
			}

			assertContainsAll(t, "stderr", stderr, tt.wantErr)
		})
	}
}

func TestCLI_DigestAndCleanInPlace(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	gitFiles := []string{
		".git/HEAD",
		".git/objects/pack-5d41402abc4b2a76b9719d911017c592.idx",
	}

	seedFiles(t, dir, map[string]string{
		"app.css":         "body { color: red; }",
		"js/main.js":      "console.log('hi');",
		".htaccess":       "Deny from all",
		"sub/.well-known": "token=123",
		gitFiles[0]:       "ref: refs/heads/main",
		gitFiles[1]:       "git-pack",
	})

	// Digest in-place.
	stdout := mustRunCLI(t, "digest", dir)
	if !strings.Contains(stdout, defaultManifestFilename) {
		t.Errorf("stdout %q does not list %q", stdout, defaultManifestFilename)
	}

	manifest := readManifest(t, dir)
	wantKeys := []string{".htaccess", "app.css", "js/main.js", "sub/.well-known"}
	assertManifestKeys(t, manifest, wantKeys)

	// Verify exact MD5 hash format on app.css ("body { color: red; }").
	if got := manifest["app.css"]; got != "app-f2b804d3e3bd61d76922a667f90e66d8.css" {
		t.Errorf("manifest[app.css] = %q, want %q", got, "app-f2b804d3e3bd61d76922a667f90e66d8.css")
	}

	// Dotfile digest should be appended at the end (e.g. ".htaccess-<md5>").
	if !strings.HasPrefix(manifest[".htaccess"], ".htaccess-") {
		t.Errorf("dotfile digest = %q, want prefix .htaccess-", manifest[".htaccess"])
	}

	var wantAfterDigest []string
	wantAfterDigest = append(wantAfterDigest, gitFiles...)
	wantAfterDigest = append(wantAfterDigest, defaultManifestFilename)

	for _, orig := range wantKeys {
		digested := manifest[orig]
		if digested == orig {
			t.Errorf("digested path %q was not fingerprinted", digested)
		}
		wantAfterDigest = append(wantAfterDigest, orig, digested)
	}

	// Expect 4 originals + 4 digested + 2 .git files + 1 manifest = 11 files on disk.
	assertFiles(t, dir, wantAfterDigest)

	// Re-running digest should be idempotent.
	mustRunCLI(t, "digest", dir)

	assertManifestKeys(t, readManifest(t, dir), wantKeys)

	// Clean --all should delete all digested files / .manifest.json while leaving originals.
	mustRunCLI(t, "clean", "--all", dir)

	assertFiles(t, dir, slices.Concat(gitFiles, wantKeys))
}

func TestCLI_CleanInactiveAndOlderThan(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	seedFiles(t, dir, map[string]string{
		"css/app.css": "body { color: red; }",
		"js/app.js":   "console.log(1);",
	})

	// Initial digest with gzip (simulating a first deploy).
	mustRunCLI(t, "digest", "--compress", "gzip", dir)
	firstManifest := readManifest(t, dir)
	staleCSS := firstManifest["css/app.css"]
	staleJS := firstManifest["js/app.js"]

	// Modify both source files and re-digest (simulating a second deploy).
	seedFiles(t, dir, map[string]string{
		"css/app.css": "body { color: blue; }",
		"js/app.js":   "console.log(2);",
	})
	mustRunCLI(t, "digest", "--compress", "gzip", dir)
	secondManifest := readManifest(t, dir)
	activeCSS := secondManifest["css/app.css"]
	activeJS := secondManifest["js/app.js"]

	// Backdate only staleCSS (and its .gz) to 30 minutes ago so it exceeds the
	// 15-minute threshold, while leaving staleJS fresh.
	past := time.Now().Add(-30 * time.Minute)
	for _, rel := range []string{staleCSS, staleCSS + ".gz"} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.Chtimes(full, past, past); err != nil {
			t.Fatalf("chtimes %s: %v", full, err)
		}
	}

	// Clean with --keep 0 --older-than 15m deletes only staleCSS (+ .gz) while
	// keeping staleJS (+ .gz), active files, originals (+ .gz) and the manifest.
	mustRunCLI(t, "clean", "--keep", "0", "--older-than", "15m", dir)

	assertFiles(t, dir, []string{
		defaultManifestFilename,
		"css/app.css",
		"css/app.css.gz",
		"js/app.js",
		"js/app.js.gz",
		activeCSS,
		activeCSS + ".gz",
		activeJS,
		activeJS + ".gz",
		staleJS,
		staleJS + ".gz",
	})

	// Clean with --keep 0 --older-than 0 deletes the remaining inactive files
	// (staleJS + .gz) while keeping active files, originals (+ .gz) and the manifest.
	mustRunCLI(t, "clean", "--keep", "0", "--older-than", "0", dir)

	assertFiles(t, dir, []string{
		defaultManifestFilename,
		"css/app.css",
		"css/app.css.gz",
		"js/app.js",
		"js/app.js.gz",
		activeCSS,
		activeCSS + ".gz",
		activeJS,
		activeJS + ".gz",
	})

	// Clean without --all aborts safely if the manifest is missing, malformed, or empty.
	manifestErrTests := []struct {
		name    string
		files   map[string]string
		wantErr string
	}{
		{
			name:    "missing manifest aborts",
			files:   map[string]string{"app-11111111111111111111111111111111.css": "body{}"},
			wantErr: "error: reading manifest",
		},
		{
			name: "malformed manifest aborts",
			files: map[string]string{
				defaultManifestFilename:                    "{not-json",
				"app-11111111111111111111111111111111.css": "body{}",
			},
			wantErr: "error: decoding manifest",
		},
		{
			name: "empty manifest aborts",
			files: map[string]string{
				defaultManifestFilename:                    "{}\n",
				"app-11111111111111111111111111111111.css": "body{}",
			},
			wantErr: "has no entries",
		},
	}

	for _, tt := range manifestErrTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			d := t.TempDir()
			seedFiles(t, d, tt.files)

			_, stderr, code := runCLI(t, "clean", d)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}

			if !strings.Contains(stderr, tt.wantErr) {
				t.Errorf("stderr missing %q\ngot:\n%s", tt.wantErr, stderr)
			}

			assertFiles(t, d, slices.Sorted(maps.Keys(tt.files)))
		})
	}
}

func TestCLI_CleanRetention(t *testing.T) {
	t.Parallel()

	deploy := func(t *testing.T, dir, rel, content string) string {
		t.Helper()
		seedFiles(t, dir, map[string]string{rel: content})
		mustRunCLI(t, "digest", "--compress", "gzip", dir)
		return readManifest(t, dir)[rel]
	}

	setAge := func(t *testing.T, dir, rel string, age time.Duration) {
		t.Helper()
		ts := time.Now().Add(-age)
		for _, target := range []string{rel, rel + ".gz"} {
			full := filepath.Join(dir, filepath.FromSlash(target))
			if err := os.Chtimes(full, ts, ts); err != nil {
				t.Fatalf("chtimes %s: %v", full, err)
			}
		}
	}

	t.Run("stale_inactive_version", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		v1 := deploy(t, dir, "css/app.css", "body{color:red}")
		setAge(t, dir, v1, 14*24*time.Hour)

		v2 := deploy(t, dir, "css/app.css", "body{color:green}")
		setAge(t, dir, v2, 7*24*time.Hour)

		// Active deploy replaces v2 just before clean runs
		v3 := deploy(t, dir, "css/app.css", "body{color:blue}")

		mustRunCLI(t, "clean", "--keep", "1", "--older-than", "15m", dir)

		assertFiles(t, dir, []string{
			defaultManifestFilename,
			"css/app.css",
			"css/app.css.gz",
			v3,
			v3 + ".gz",
			v2,
			v2 + ".gz",
		})
	})

	t.Run("burst_deploys", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		v1 := deploy(t, dir, "css/app.css", "body{color:red}")
		setAge(t, dir, v1, 2*time.Hour)

		// Three rapid deploys within the 15m window
		v2 := deploy(t, dir, "css/app.css", "body{color:green}")
		v3 := deploy(t, dir, "css/app.css", "body{color:blue}")
		v4 := deploy(t, dir, "css/app.css", "body{color:black}")

		mustRunCLI(t, "clean", "--keep", "1", "--older-than", "15m", dir)

		// v4 is active, v3 is kept by --keep 1, v2 is kept by --older-than 15m
		assertFiles(t, dir, []string{
			defaultManifestFilename,
			"css/app.css",
			"css/app.css.gz",
			v4,
			v4 + ".gz",
			v3,
			v3 + ".gz",
			v2,
			v2 + ".gz",
		})
	})

	t.Run("per_file_keep_and_unchanged_active_asset", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		logo := deploy(t, dir, "img/logo.png", "png-data")
		setAge(t, dir, logo, 14*24*time.Hour)

		cssV1 := deploy(t, dir, "css/app.css", "body{color:red}")
		setAge(t, dir, cssV1, 14*24*time.Hour)
		cssV2 := deploy(t, dir, "css/app.css", "body{color:green}")
		setAge(t, dir, cssV2, 7*24*time.Hour)
		cssV3 := deploy(t, dir, "css/app.css", "body{color:blue}")

		jsV1 := deploy(t, dir, "js/app.js", "console.log(1)")
		setAge(t, dir, jsV1, 14*24*time.Hour)
		jsV2 := deploy(t, dir, "js/app.js", "console.log(2)")
		setAge(t, dir, jsV2, 7*24*time.Hour)
		jsV3 := deploy(t, dir, "js/app.js", "console.log(3)")

		// Standalone --keep 1 (without --older-than) keeps 1 inactive version per file
		mustRunCLI(t, "clean", "--keep", "1", dir)

		assertFiles(t, dir, []string{
			defaultManifestFilename,
			"img/logo.png",
			"img/logo.png.gz",
			logo,
			logo + ".gz",
			"css/app.css",
			"css/app.css.gz",
			cssV3,
			cssV3 + ".gz",
			cssV2,
			cssV2 + ".gz",
			"js/app.js",
			"js/app.js.gz",
			jsV3,
			jsV3 + ".gz",
			jsV2,
			jsV2 + ".gz",
		})
	})

	t.Run("defaults_keep_2_and_older_than_1h", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()

		// Stale inactive version older than 1h and beyond the default keep 2.
		v1 := deploy(t, dir, "css/app.css", "body{color:red}")
		setAge(t, dir, v1, 4*time.Hour)

		// Two inactive versions older than 1h, both spared by default --keep 2.
		v2 := deploy(t, dir, "css/app.css", "body{color:green}")
		setAge(t, dir, v2, 3*time.Hour)

		v3 := deploy(t, dir, "css/app.css", "body{color:yellow}")
		setAge(t, dir, v3, 2*time.Hour)

		// Active version.
		v4 := deploy(t, dir, "css/app.css", "body{color:blue}")

		// Zero flags should delete only v1 while keeping active v4 plus v3 and v2.
		mustRunCLI(t, "clean", dir)

		assertFiles(t, dir, []string{
			defaultManifestFilename,
			"css/app.css",
			"css/app.css.gz",
			v4,
			v4 + ".gz",
			v3,
			v3 + ".gz",
			v2,
			v2 + ".gz",
		})
	})
}

func TestCLI_DigestCustomOutputAndGzip(t *testing.T) {
	t.Parallel()

	inDir := t.TempDir()
	outDir := t.TempDir()

	const cssBody = "body { background: #fff; }"
	seedFiles(t, inDir, map[string]string{
		"css/app.css": cssBody,
	})

	srcPath := filepath.Join(inDir, "css", "app.css")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(srcPath, 0o600); err != nil {
			t.Fatalf("chmod %s: %v", srcPath, err)
		}
	}

	mustRunCLI(t, "digest", inDir, "--output", outDir, "--compress", "gzip")

	// Input directory should remain untouched.
	assertFiles(t, inDir, []string{"css/app.css"})

	manifest := readManifest(t, outDir)
	digested := manifest["css/app.css"]
	if digested == "" {
		t.Fatalf("manifest missing css/app.css: %v", manifest)
	}

	// Expect these files (including the original).
	assertFiles(t, outDir, []string{
		defaultManifestFilename,
		digested,
		digested + ".gz",
		"css/app.css",
		"css/app.css.gz",
	})

	// Verify digested file content and preserved permissions.
	digestedFull := filepath.Join(outDir, filepath.FromSlash(digested))
	gotBody, err := os.ReadFile(digestedFull)
	if err != nil {
		t.Fatalf("reading digested file: %v", err)
	}

	if string(gotBody) != cssBody {
		t.Errorf("digested content = %q, want %q", string(gotBody), cssBody)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(digestedFull)
		if err != nil {
			t.Fatalf("stat digested file: %v", err)
		}
		if gotPerm := info.Mode().Perm(); gotPerm != 0o600 {
			t.Errorf("digested perm = %o, want 0600", gotPerm)
		}
	}

	// Verify gzip payload decompresses cleanly to the original content.
	decompressed := readGzipFile(t, filepath.Join(outDir, filepath.FromSlash(digested+".gz")))
	if decompressed != cssBody {
		t.Errorf("decompressed = %q, want %q", decompressed, cssBody)
	}

	// Clean --all deletes digested, .gz and manifest files while leaving the
	// copied original source file intact.
	mustRunCLI(t, "clean", "--all", outDir)

	assertFiles(t, outDir, []string{"css/app.css"})

	// Dry run with a separate --output directory counts the copied original file
	// alongside the digested file and manifest.
	dryOutDir := t.TempDir()
	dryStdout := mustRunCLI(t, "digest", inDir, "--output", dryOutDir, "--dry-run")
	if !strings.Contains(dryStdout, "Dry run: 3 files would be created (no files were modified).") {
		t.Errorf("unexpected --output dry-run stdout:\n%s", dryStdout)
	}

	// Passing --output pointing to the same directory via a different path
	// representation should behave like an in-place digest without rewriting
	// the original file.
	beforeInfo, err := os.Stat(srcPath)
	if err != nil {
		t.Fatalf("stat %s: %v", srcPath, err)
	}

	altSameDir := filepath.Join(inDir, "..", filepath.Base(inDir)) + "/"
	stdout := mustRunCLI(t, "digest", inDir, "--output", altSameDir)
	if strings.Contains(stdout, filepath.ToSlash(srcPath)+"\n") {
		t.Errorf("expected in-place --output not to list original file in stdout:\n%s", stdout)
	}

	afterInfo, err := os.Stat(srcPath)
	if err != nil {
		t.Fatalf("stat %s after digest: %v", srcPath, err)
	}

	if !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
		t.Errorf("expected original file mtime %v to remain unchanged, got %v", beforeInfo.ModTime(), afterInfo.ModTime())
	}
}

func TestCLI_CustomManifestAndEnvVars(t *testing.T) {
	t.Parallel()

	inDir := t.TempDir()
	outDir := t.TempDir()

	seedFiles(t, inDir, map[string]string{
		"app.css":    "body{}",
		"app.js":     "console.log(1);",
		"ignore.css": "skip{}",
	})

	env := map[string]string{
		"STAMPY_OUTPUT":   outDir,
		"STAMPY_MANIFEST": "files-manifest.json",
		"STAMPY_INCLUDE":  "*.css",
		"STAMPY_EXCLUDE":  "ignore.css",
		"STAMPY_COMPRESS": "gzip",
		"STAMPY_QUIET":    "true",
	}

	// Digest picks up all options from STAMPY_* env vars with zero flags.
	stdout := mustRunCLIWithEnv(t, env, "digest", inDir)
	if stdout != "" {
		t.Errorf("expected empty stdout with STAMPY_QUIET=true, got %q", stdout)
	}

	manifest := readManifestFile(t, outDir, "files-manifest.json")
	assertManifestKeys(t, manifest, []string{"app.css"})

	// CLI flag overrides env var (--manifest flag overrides STAMPY_MANIFEST).
	overrideDir := t.TempDir()
	mustRunCLIWithEnv(t, map[string]string{"STAMPY_MANIFEST": "env.json"}, "digest", "--manifest", "flag.json", overrideDir)
	if _, err := os.Stat(filepath.Join(overrideDir, "flag.json")); err != nil {
		t.Fatalf("expected flag.json to override STAMPY_MANIFEST: %v", err)
	}

	// Clean --all picks up STAMPY_MANIFEST and STAMPY_QUIET from env and cleans
	// generated files while leaving the copied original source file intact.
	stdout = mustRunCLIWithEnv(t, env, "clean", "--all", outDir)
	if stdout != "" {
		t.Errorf("expected empty stdout on env clean, got %q", stdout)
	}
	assertFiles(t, outDir, []string{"app.css"})

	// Valid STAMPY_DRY_RUN=true previews changes without modifying disk.
	dryDir := t.TempDir()
	seedFiles(t, dryDir, map[string]string{"app.css": "body{}"})

	stdout = mustRunCLIWithEnv(t, map[string]string{"STAMPY_DRY_RUN": "true"}, "digest", dryDir)
	if !strings.Contains(stdout, "Dry run: 2 files would be created (no files were modified).") {
		t.Errorf("unexpected dry-run stdout:\n%s", stdout)
	}
	assertFiles(t, dryDir, []string{"app.css"})

	// Invalid boolean env var fails with a clear error.
	_, stderr, code := runCLIWithEnv(t, map[string]string{"STAMPY_DRY_RUN": "notabool"}, "digest", outDir)
	if code != 1 {
		t.Fatalf("expected exit code 1 for invalid STAMPY_DRY_RUN, got %d", code)
	}
	if !strings.Contains(stderr, `error: invalid STAMPY_DRY_RUN "notabool": must be true or false`) {
		t.Errorf("unexpected stderr:\n%s", stderr)
	}

	// Invalid boolean env var fails with a clear error.
	_, stderr, code = runCLIWithEnv(t, map[string]string{"STAMPY_QUIET": "invalid"}, "digest", outDir)
	if code != 1 {
		t.Fatalf("expected exit code 1 for invalid STAMPY_QUIET, got %d", code)
	}
	if !strings.Contains(stderr, `error: invalid STAMPY_QUIET "invalid": must be true or false`) {
		t.Errorf("unexpected stderr:\n%s", stderr)
	}

	// Valid STAMPY_KEEP keeps the requested number of inactive versions.
	keepDir := t.TempDir()
	seedFiles(t, keepDir, map[string]string{"app.css": "body{color:red}"})
	mustRunCLI(t, "digest", keepDir)
	v1CSS := readManifest(t, keepDir)["app.css"]
	v1Time := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(filepath.Join(keepDir, filepath.FromSlash(v1CSS)), v1Time, v1Time); err != nil {
		t.Fatalf("chtimes %s: %v", v1CSS, err)
	}

	seedFiles(t, keepDir, map[string]string{"app.css": "body{color:green}"})
	mustRunCLI(t, "digest", keepDir)
	v2CSS := readManifest(t, keepDir)["app.css"]
	v2Time := time.Now().Add(-1 * time.Minute)
	if err := os.Chtimes(filepath.Join(keepDir, filepath.FromSlash(v2CSS)), v2Time, v2Time); err != nil {
		t.Fatalf("chtimes %s: %v", v2CSS, err)
	}

	seedFiles(t, keepDir, map[string]string{"app.css": "body{color:blue}"})
	mustRunCLI(t, "digest", keepDir)
	v3CSS := readManifest(t, keepDir)["app.css"]

	mustRunCLIWithEnv(t, map[string]string{"STAMPY_KEEP": "1", "STAMPY_OLDER_THAN": "0"}, "clean", keepDir)
	assertFiles(t, keepDir, []string{defaultManifestFilename, "app.css", v3CSS, v2CSS})

	// Invalid integer env var fails with a clear error.
	_, stderr, code = runCLIWithEnv(t, map[string]string{"STAMPY_KEEP": "notanint"}, "clean", outDir)
	if code != 1 {
		t.Fatalf("expected exit code 1 for invalid STAMPY_KEEP, got %d", code)
	}
	if !strings.Contains(stderr, `error: invalid STAMPY_KEEP "notanint":`) {
		t.Errorf("unexpected stderr:\n%s", stderr)
	}

	// Valid STAMPY_OLDER_THAN keeps inactive files newer than the duration.
	olderDir := t.TempDir()
	seedFiles(t, olderDir, map[string]string{"app.css": "body{color:red}"})
	mustRunCLI(t, "digest", olderDir)
	staleCSS := readManifest(t, olderDir)["app.css"]

	seedFiles(t, olderDir, map[string]string{"app.css": "body{color:blue}"})
	mustRunCLI(t, "digest", olderDir)
	activeCSS := readManifest(t, olderDir)["app.css"]

	mustRunCLIWithEnv(t, map[string]string{"STAMPY_OLDER_THAN": "15m"}, "clean", olderDir)
	assertFiles(t, olderDir, []string{defaultManifestFilename, "app.css", activeCSS, staleCSS})

	// Invalid duration env var fails with a clear error.
	_, stderr, code = runCLIWithEnv(t, map[string]string{"STAMPY_OLDER_THAN": "1"}, "clean", outDir)
	if code != 1 {
		t.Fatalf("expected exit code 1 for invalid STAMPY_OLDER_THAN, got %d", code)
	}
	if !strings.Contains(stderr, `error: invalid STAMPY_OLDER_THAN "1":`) {
		t.Errorf("unexpected stderr:\n%s", stderr)
	}
}

func TestCLI_ExcludeGlobsAndFilenames(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	seedFiles(t, dir, map[string]string{
		"app.css":               "body{}",
		"app.css.map":           "{}",
		"favicon.ico":           "icon",
		"other.ico":             "other-icon",
		"LICENSE":               "MIT",
		"vendor/lib.js":         "var x=1;",
		"vendor/nested/deep.js": "var z=3;",
		"admin/panel.js":        "var y=2;",
	})

	// Exclude by a few different patterns.
	mustRunCLI(t, "digest", dir, "--exclude", "*.map,favicon.ico,LICENSE", "-e", "vendor/**/*")

	assertManifestKeys(t, readManifest(t, dir), []string{"app.css", "other.ico", "admin/panel.js"})

	// Simulate pre-existing digested files matching excluded rules, clean --all should preserve them.
	seedFiles(t, dir, map[string]string{
		"favicon-5d41402abc4b2a76b9719d911017c592.ico":           "protected",
		"vendor/lib-5d41402abc4b2a76b9719d911017c592.js":         "protected",
		"vendor/nested/deep-5d41402abc4b2a76b9719d911017c592.js": "protected",
	})

	mustRunCLI(t, "clean", "--all", dir, "--exclude", "*.map,favicon.ico,LICENSE,vendor/**/*")

	assertFiles(t, dir, []string{
		"LICENSE",
		"admin/panel.js",
		"app.css",
		"app.css.map",
		"favicon-5d41402abc4b2a76b9719d911017c592.ico",
		"favicon.ico",
		"other.ico",
		"vendor/lib-5d41402abc4b2a76b9719d911017c592.js",
		"vendor/lib.js",
		"vendor/nested/deep-5d41402abc4b2a76b9719d911017c592.js",
		"vendor/nested/deep.js",
	})
}

func TestCLI_DirectoryGlobs(t *testing.T) {
	t.Parallel()

	t.Run("exclude unanchored directory name", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		seedFiles(t, dir, map[string]string{
			"app.css":                     "body{}",
			"vendor/lib.js":               "var x=1;",
			"vendor/nested/deep.js":       "var y=2;",
			"assets/vendor/plugin.js":     "var z=3;",
			"assets/vendor/sub/helper.js": "var w=4;",
		})

		mustRunCLI(t, "digest", dir, "--exclude", "vendor")

		assertManifestKeys(t, readManifest(t, dir), []string{"app.css"})
	})

	t.Run("exclude trailing slash directory does not match plain file", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		seedFiles(t, dir, map[string]string{
			"sub/vendor":            "plain-file",
			"vendor/lib.js":         "var x=1;",
			"vendor/nested/deep.js": "var y=2;",
			"assets/vendor/keep.js": "var z=3;",
		})

		mustRunCLI(t, "digest", dir, "--exclude", "vendor/")

		assertManifestKeys(t, readManifest(t, dir), []string{"sub/vendor", "assets/vendor/keep.js"})
	})

	t.Run("exclude anchored directory path", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		seedFiles(t, dir, map[string]string{
			"css/app.css":             "body{}",
			"admin/css/panel.css":     "admin{}",
			"admin/css/sub/theme.css": "theme{}",
		})

		mustRunCLI(t, "digest", dir, "--exclude", "admin/css")

		assertManifestKeys(t, readManifest(t, dir), []string{"css/app.css"})
	})

	t.Run("include directory recursively", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		seedFiles(t, dir, map[string]string{
			"app.js":              "var a=1;",
			"css/app.css":         "body{}",
			"css/sub/buttons.css": "btn{}",
		})

		mustRunCLI(t, "digest", dir, "--include", "css")

		assertManifestKeys(t, readManifest(t, dir), []string{"css/app.css", "css/sub/buttons.css"})
	})
}

func TestCLI_SkipDirs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	seedFiles(t, dir, map[string]string{
		"app.css":                          "body{}",
		".github/workflows/ci.yml":         "name: CI",
		".git/HEAD":                        "ref: refs/heads/main",
		"sub/.git/config":                  "[core]",
		".well-known/security.txt":         "Contact: security@example.com",
		".well-known/acme-challenge/token": "acme-token",
		".well-known/security-5d41402abc4b2a76b9719d911017c592.txt": "protected",
		".git/HEAD-5d41402abc4b2a76b9719d911017c592":                "protected",
	})

	mustRunCLI(t, "digest", dir)

	assertManifestKeys(t, readManifest(t, dir), []string{"app.css", ".github/workflows/ci.yml"})

	mustRunCLI(t, "clean", "--all", dir)

	assertFiles(t, dir, []string{
		"app.css",
		".github/workflows/ci.yml",
		".git/HEAD",
		".git/HEAD-5d41402abc4b2a76b9719d911017c592",
		"sub/.git/config",
		".well-known/security.txt",
		".well-known/security-5d41402abc4b2a76b9719d911017c592.txt",
		".well-known/acme-challenge/token",
	})
}

func TestCLI_IncludeAndExcludePrecedence(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	seedFiles(t, dir, map[string]string{
		"app.css":       "body{}",
		"app.js":        "console.log(1);",
		"vendor.min.js": "var a=1;",
		"logo.png":      "pngdata",
	})

	// Include *.css and *.js, while exclude still overrides include for *.min.js.
	mustRunCLI(t, "digest", dir, "--include", "*.css,*.js", "--exclude", "*.min.js", "--compress", "gzip")

	manifest := readManifest(t, dir)
	assertManifestKeys(t, manifest, []string{"app.css", "app.js"})

	// Clean --all only *.css files via --include '*.css'. digested app.js and its .gz should remain.
	mustRunCLI(t, "clean", "--all", dir, "-i", "*.css")

	digestedJS := manifest["app.js"]
	assertFiles(t, dir, []string{
		"app.css",
		"app.js",
		"app.js.gz",
		digestedJS,
		digestedJS + ".gz",
		"logo.png",
		"vendor.min.js",
	})
}

func TestCLI_DryRun(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	seedFiles(t, dir, map[string]string{
		"app.css": "body{}",
	})

	// Dry-run digest prints planned writes and footer without modifying disk.
	stdout := mustRunCLI(t, "digest", "--dry-run", "--compress", "gzip", dir)
	assertContainsAll(t, "stdout", stdout, []string{
		"app-",
		"app.css.gz",
		".css.gz",
		defaultManifestFilename,
		"Dry run: 4 files would be created (no files were modified).",
	})

	// Real digest creates files, then dry-run clean --all previews removals without deleting anything.
	mustRunCLI(t, "digest", "--compress", "gzip", dir)
	beforeClean := listRelFiles(t, dir)

	stdout = mustRunCLI(t, "clean", "-d", "--all", dir)
	assertContainsAll(t, "stdout", stdout, []string{
		"app-",
		".css.gz",
		defaultManifestFilename,
		"Dry run: 4 files would be deleted (no files were modified).",
	})
	assertFiles(t, dir, beforeClean)
}

func TestCLI_Quiet(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	seedFiles(t, dir, map[string]string{
		"app.css": "body{}",
	})

	// Dry-run combined with --quiet suppresses the summary footer.
	stdout := mustRunCLI(t, "digest", "--quiet", "--dry-run", dir)
	if stdout != "" {
		t.Errorf("expected empty stdout with --quiet --dry-run, got %q", stdout)
	}

	// Digest with --quiet produces no stdout while still creating files.
	stdout = mustRunCLI(t, "digest", "--quiet", dir)
	if stdout != "" {
		t.Errorf("expected empty stdout with --quiet, got %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(dir, defaultManifestFilename)); err != nil {
		t.Fatalf("manifest missing after digest --quiet: %v", err)
	}

	// Clean --all with -q produces no stdout while still removing files.
	stdout = mustRunCLI(t, "clean", "--all", "-q", dir)
	if stdout != "" {
		t.Errorf("expected empty stdout with -q, got %q", stdout)
	}
	assertFiles(t, dir, []string{"app.css"})

	// Errors still print to stderr even when --quiet is passed.
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	stdout, stderr, code := runCLI(t, "digest", "-q", missingDir)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if stdout != "" {
		t.Errorf("expected empty stdout on error, got %q", stdout)
	}
	if !strings.Contains(stderr, "error: opening input path") {
		t.Errorf("expected error on stderr even with -q, got:\n%s", stderr)
	}
}

func TestCLI_MultiPathAndPreflightErrors(t *testing.T) {
	t.Parallel()

	dirA := t.TempDir()
	dirB := t.TempDir()

	seedFiles(t, dirA, map[string]string{"a.css": "a{}"})
	seedFiles(t, dirB, map[string]string{"b.js": "b()"})

	// Pre-flight check: valid dir + missing dir must fail without modifying valid dir.
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	_, stderr, code := runCLI(t, "digest", dirA, missingDir)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, `error: opening input path`) {
		t.Errorf("unexpected stderr:\n%s", stderr)
	}
	assertFiles(t, dirA, []string{"a.css"})

	// Multi-path digest succeeds across both directories.
	mustRunCLI(t, "digest", dirA, dirB)
	assertManifestKeys(t, readManifest(t, dirA), []string{"a.css"})
	assertManifestKeys(t, readManifest(t, dirB), []string{"b.js"})

	// Multi-path clean pre-flight check: valid dir + missing dir must not clean valid dir.
	_, stderr, code = runCLI(t, "clean", "--all", dirA, missingDir)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, `error: opening target path`) {
		t.Errorf("unexpected stderr:\n%s", stderr)
	}
	if _, err := os.Stat(filepath.Join(dirA, defaultManifestFilename)); err != nil {
		t.Fatalf("pre-flight failed: dirA manifest was deleted despite invalid second path")
	}

	// Multi-path clean --all cleans both directories.
	mustRunCLI(t, "clean", "--all", dirA, dirB)
	assertFiles(t, dirA, []string{"a.css"})
	assertFiles(t, dirB, []string{"b.js"})

	// Duplicate paths are deduplicated and processed only once.
	stdout := mustRunCLI(t, "digest", dirA, dirA+string(os.PathSeparator))
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d output lines, want 2 (1 file + 1 manifest):\n%s", len(lines), stdout)
	}
}

func TestCLI_ValidationErrors(t *testing.T) {
	t.Parallel()

	dirA := t.TempDir()
	dirB := t.TempDir()
	outDir := t.TempDir()

	type testCase struct {
		name    string
		args    []string
		wantErr []string
	}

	tests := []testCase{
		{
			name:    "digest missing input path",
			args:    []string{"digest"},
			wantErr: []string{"error: missing required input path", "Run 'stampy digest --help' for more information."},
		},
		{
			name:    "clean missing target path",
			args:    []string{"clean"},
			wantErr: []string{"error: missing required target path", "Run 'stampy clean --help' for more information."},
		},
		{
			name:    "digest --output with multiple input paths",
			args:    []string{"digest", dirA, dirB, "--output", outDir},
			wantErr: []string{"error: --output cannot be used with multiple input paths"},
		},
		{
			name:    "clean negative --keep",
			args:    []string{"clean", "--keep", "-1", dirA},
			wantErr: []string{"error: invalid keep -1: cannot be negative"},
		},
		{
			name:    "clean --keep with --all",
			args:    []string{"clean", "--all", "--keep", "1", dirA},
			wantErr: []string{"error: --keep cannot be used with --all"},
		},
		{
			name:    "clean negative --older-than",
			args:    []string{"clean", "--older-than", "-5m", dirA},
			wantErr: []string{`error: invalid older-than "-5m0s": cannot be negative`},
		},
		{
			name:    "clean --older-than with --all",
			args:    []string{"clean", "--all", "--older-than", "15m", dirA},
			wantErr: []string{"error: --older-than cannot be used with --all"},
		},
		{
			name:    "invalid manifest path separator",
			args:    []string{"digest", "--manifest", "sub/manifest.json", dirA},
			wantErr: []string{`error: invalid manifest: "sub/manifest.json" must be a filename without path separators`},
		},
		{
			name:    "empty manifest filename",
			args:    []string{"digest", "--manifest", " ", dirA},
			wantErr: []string{"error: invalid manifest: cannot be empty"},
		},
		{
			name:    "invalid include glob pattern",
			args:    []string{"digest", "--include", "[bad", dirA},
			wantErr: []string{`error: invalid include: "[bad": invalid glob pattern`},
		},
		{
			name:    "invalid exclude glob pattern",
			args:    []string{"clean", "--exclude", "[bad", dirA},
			wantErr: []string{`error: invalid exclude: "[bad": invalid glob pattern`},
		},
		{
			name:    "empty exclude item",
			args:    []string{"clean", "--exclude", "*.ico,", dirA},
			wantErr: []string{"error: invalid exclude: cannot be empty"},
		},
		{
			name:    "unsupported compressor",
			args:    []string{"digest", "--compress", "gzip,brotli", dirA},
			wantErr: []string{`error: invalid --compress: "brotli" is unsupported (supported: gzip)`},
		},
		{
			name:    "multiple missing paths each get error prefix",
			args:    []string{"clean", filepath.Join(dirA, "missing-1"), filepath.Join(dirA, "missing-2")},
			wantErr: []string{`error: opening target path`, "missing-1", "missing-2"},
		},
	}

	if runtime.GOOS == "windows" {
		tests = append(tests, testCase{
			name:    "manifest with windows drive volume",
			args:    []string{"digest", "--manifest", "C:.manifest.json", dirA},
			wantErr: []string{`error: invalid manifest: "C:.manifest.json" must be a filename without path separators`},
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stdout, stderr, code := runCLI(t, tt.args...)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1\nstderr:\n%s", code, stderr)
			}
			if stdout != "" {
				t.Errorf("expected empty stdout, got %q", stdout)
			}

			assertContainsAll(t, "stderr", stderr, tt.wantErr)
		})
	}
}

func TestCLI_NestedJoinedErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod 0000 does not prevent file reads on Windows")
	}

	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permission checks")
	}

	t.Parallel()

	dirA := t.TempDir()
	dirB := t.TempDir()

	seedFiles(t, dirA, map[string]string{
		"a1.css": "a1{}",
		"a2.css": "a2{}",
	})
	seedFiles(t, dirB, map[string]string{
		"b1.css": "b1{}",
		"b2.css": "b2{}",
	})

	for _, path := range []string{
		filepath.Join(dirA, "a1.css"),
		filepath.Join(dirA, "a2.css"),
		filepath.Join(dirB, "b1.css"),
		filepath.Join(dirB, "b2.css"),
	} {
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatalf("chmod %s: %v", path, err)
		}

		// Restore permissions so t.TempDir() cleanup can remove the files cleanly.
		t.Cleanup(func() {
			_ = os.Chmod(path, 0o644)
		})
	}

	stdout, stderr, code := runCLI(t, "digest", dirA, dirB)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\nstderr:\n%s", code, stderr)
	}
	if stdout != "" {
		t.Errorf("expected empty stdout, got %q", stdout)
	}

	assertContainsAll(t, "stderr", stderr, []string{
		`error: processing "a1.css":`,
		`error: processing "a2.css":`,
		`error: processing "b1.css":`,
		`error: processing "b2.css":`,
	})
}
