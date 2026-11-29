package cli

import (
	"strings"
	"testing"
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
