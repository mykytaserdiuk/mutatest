package cli

import (
	"bufio"
	"context"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"mutatest/internal/mutant"
	"mutatest/internal/pipeline"
)

// Wrong -tests paths fail before discovery and the baseline run.
func TestMainTestsEarlyErrors(t *testing.T) {
	split := "../../testdata/split"
	tests := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"missing path", []string{"-tests", split + "/nope"}, exitError, "no such file or directory"},
		{"directory without tests", []string{"-tests", split + "/unused"}, exitError, "no *_test.go file"},
		{"file and directory", []string{"-tests", split + "/tests/add/add_test.go," + split + "/tests/sign"}, exitError, "cannot mix"},
		{"production file", []string{"-tests", split + "/calc/calc.go"}, exitError, "expected a *_test.go file or a directory"},
		{"with positional arguments", []string{"-tests", split + "/tests", "./..."}, exitUsage, "exclusive"},
		{"empty list", []string{"-tests", ","}, exitUsage, "at least one"},
		// positional *_test.go files get the same checks (owner decision 2026-11-29)
		{"positional missing test file", []string{split + "/tests/add/nope_test.go"}, exitError, "no such file or directory"},
		{"positional test file and directory", []string{split + "/tests/add/add_test.go", split + "/calc"}, exitError, "cannot mix"},
		{"positional test file and pattern", []string{split + "/tests/add/add_test.go", "./..."}, exitError, "cannot mix"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			code := Main(tt.args, &stdout, &stderr)
			if code != tt.code || !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("exit %d, stderr %q; want exit %d and %q", code, stderr.String(), tt.code, tt.want)
			}
			if strings.Contains(stderr.String(), "discovering packages") {
				t.Errorf("the error came after discovery started:\n%s", stderr.String())
			}
		})
	}
}

// -tests with a test folder mutates the code its tests call in another
// package of the module, and nothing else.
func TestMainTestsDryRun(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list and the baseline")
	}
	var stdout, stderr strings.Builder
	if code := Main([]string{"-dry-run", "-mutators", "arith", "-tests", "../../testdata/split/tests"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("exit %d\n%s", code, stderr.String())
	}
	if out := stdout.String(); !strings.Contains(out, "calc/calc.go:6:11") || strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Errorf("dry-run output = %q, want exactly the arith mutant in calc/calc.go", out)
	}
	if !strings.Contains(stderr.String(), "test packages: ./tests/...") {
		t.Errorf("stderr does not name the selected test packages:\n%s", stderr.String())
	}
}

// A positional *_test.go file works like -tests with that file: the code
// its tests call in another package (calc) is mutated.
func TestMainPositionalTestFile(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list and the baseline")
	}
	var stdout, stderr strings.Builder
	if code := Main([]string{"-dry-run", "-mutators", "arith", "../../testdata/split/tests/add/add_test.go"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("exit %d\n%s", code, stderr.String())
	}
	if out := stdout.String(); !strings.Contains(out, "calc/calc.go:6:11") || strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Errorf("dry-run output = %q, want exactly the arith mutant in calc/calc.go", out)
	}
	if !strings.Contains(stderr.String(), "selected tests: TestAdd") {
		t.Errorf("stderr does not name the selected test:\n%s", stderr.String())
	}
}

// TestBrokenPipeCleanup runs mutatest in a child process whose output goes
// to a pipe that is closed after the first line (like `mutatest | head -1`):
// the temp directory must still be removed (B24).
func TestBrokenPipeCleanup(t *testing.T) {
	if os.Getenv("MUTATEST_CLI_HELPER") == "1" {
		os.Exit(Main(flag.Args(), os.Stdout, os.Stderr))
	}
	if testing.Short() {
		t.Skip("runs go list in a child process")
	}
	if runtime.GOOS == "windows" {
		t.Skip("no SIGPIPE on Windows")
	}
	tmp := t.TempDir()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestBrokenPipeCleanup$", "--", "-dry-run", "../../testdata/calc")
	cmd.Env = append(os.Environ(), "MUTATEST_CLI_HELPER=1", "TMPDIR="+tmp)
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatalf("no output: %v", err)
	}
	r.Close() // the reader goes away
	err = cmd.Wait()
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		t.Errorf("mutatest was killed by %v after printing %q", ws.Signal(), line)
	}
	_ = err // exit code 1 (write error) is fine
	left, _ := filepath.Glob(filepath.Join(tmp, "mutatest-*"))
	if len(left) > 0 {
		t.Errorf("temp directories left behind: %v", left)
	}
}

// listMutants runs -dry-run's mutant listing for args (flags included).
func listMutants(t *testing.T, args ...string) []mutant.Mutant {
	t.Helper()
	o, err := parseFlags(args, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := o.config(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := pipeline.List(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

// A positional test directory and -tests with the same directory (no
// subdirectories) select the same tests and therefore the same mutants,
// and both mutate code outside that directory's package (B20, B23).
func TestPositionalDirectoryLikeTests(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list and the baseline")
	}
	dir := "../../testdata/split/tests/add"
	pos := listMutants(t, dir)
	tst := listMutants(t, "-tests", dir)
	ids := func(ms []mutant.Mutant) (out []string) {
		for _, m := range ms {
			out = append(out, m.ID+" "+m.RelFile)
		}
		return out
	}
	if !slices.Equal(ids(pos), ids(tst)) {
		t.Errorf("positional %v\n-tests     %v", ids(pos), ids(tst))
	}
	if len(pos) == 0 || !slices.ContainsFunc(pos, func(m mutant.Mutant) bool { return m.RelFile == "calc/calc.go" }) {
		t.Errorf("no mutant in calc/calc.go, the code the tests of %s call: %v", dir, ids(pos))
	}
}

// In a go.work workspace, -tests mutates only the module that contains the
// selected tests, even when they execute code of another workspace module
// (B22, DECISIONS.md).
func TestTestsInWorkspace(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list and the baseline")
	}
	ws := filepath.Clean(t.TempDir())
	addFiles(t, ws, map[string]string{
		"go.work":               "go 1.22\n\nuse (\n\t./app\n\t./lib\n)\n",
		"lib/go.mod":            "module example.com/lib\n\ngo 1.22\n",
		"lib/lib.go":            "package lib\n\nfunc Add(a, b int) int { return a + b }\n",
		"app/go.mod":            "module example.com/app\n\ngo 1.22\n\nrequire example.com/lib v0.0.0\n",
		"app/app.go":            "package app\n\nimport \"example.com/lib\"\n\nfunc Sum(a, b int) int { return lib.Add(a, b) * 1 + a - a }\n",
		"app/tests/sum_test.go": "package tests\n\nimport (\n\t\"testing\"\n\n\t\"example.com/app\"\n)\n\nfunc TestSum(t *testing.T) {\n\tif app.Sum(2, 3) != 5 {\n\t\tt.Error(\"Sum\")\n\t}\n}\n",
	})
	for _, base := range []string{ws, filepath.Join(ws, "lib")} {
		ms := listMutants(t, "-C", base, "-tests", filepath.Join(ws, "app", "tests"))
		if len(ms) == 0 {
			t.Fatalf("-C %s: no mutants", base)
		}
		for _, m := range ms {
			if m.Pkg != "example.com/app" {
				t.Errorf("-C %s: mutant %s in %s (%s), want only module example.com/app", base, m.ID, m.RelFile, m.Pkg)
			}
		}
	}
}
