package pipeline

import (
	"context"
	"crypto/sha256"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mutatest/internal/coverage"
	"mutatest/internal/runner"
	"mutatest/internal/testlog"
)

func TestTimeoutPolicy(t *testing.T) {
	base := &coverage.Baseline{
		Duration:     20 * time.Second,
		PackageTimes: map[string]time.Duration{"a": 4 * time.Second, "b": 1 * time.Second, "c": 0},
	}

	auto := newTimeoutPolicy(Config{TimeoutFactor: 3}, base)
	tests := []struct {
		pkgs       []string
		test, kill time.Duration
	}{
		{[]string{"a"}, 12 * time.Second, 28 * time.Second},      // 3 × 4s; build = 20s - 4s
		{[]string{"a", "b"}, 15 * time.Second, 31 * time.Second}, // 3 × (4s + 1s)
		{[]string{"c"}, 5 * time.Second, 21 * time.Second},       // minimum test timeout
		{[]string{"unknown"}, 5 * time.Second, 21 * time.Second},
	}
	for _, tt := range tests {
		if got := auto.limit(tt.pkgs); got.Test != tt.test || got.Kill != tt.kill {
			t.Errorf("auto limit(%v) = %+v, want test %v kill %v", tt.pkgs, got, tt.test, tt.kill)
		}
	}

	fixed := newTimeoutPolicy(Config{Timeout: 2 * time.Second}, base)
	if got := fixed.limit([]string{"a"}); got.Test != 2*time.Second || got.Kill != 18*time.Second {
		t.Errorf("fixed limit = %+v", got)
	}

	fast := newTimeoutPolicy(Config{}, &coverage.Baseline{Duration: time.Second, PackageTimes: map[string]time.Duration{"a": time.Second}})
	if got := fast.limit([]string{"a"}); got.Kill-got.Test != minBuildAllowance {
		t.Errorf("build allowance = %v, want minimum %v", got.Kill-got.Test, minBuildAllowance)
	}
}

func TestToolchainWarning(t *testing.T) {
	tests := []struct {
		module, built string
		warn          bool
	}{
		{"1.27.4", "go1.26.5", true},
		{"1.27", "go1.26.5", true},
		{"1.26", "go1.26.5", false},
		{"1.26.5", "go1.26.5", false},
		{"1.21", "go1.26.5", false},
		{"", "go1.26.5", false},
		{"1.27.4", "devel go1.27-abc", false}, // unknown build version: no guess
	}
	for _, tt := range tests {
		got := toolchainWarning(tt.module, tt.built)
		if (got != "") != tt.warn {
			t.Errorf("toolchainWarning(%q, %q) = %q, want warning %v", tt.module, tt.built, got, tt.warn)
		}
		if tt.warn && !strings.Contains(got, "GOTOOLCHAIN=go"+tt.module) {
			t.Errorf("warning lacks rebuild hint: %q", got)
		}
	}
}

// TestTimeoutAndLogs runs a mutant that loops forever (i++ → i-- in SumTo)
// with -timeout 2s and -log-out, and checks that Go's timeout is detected
// quickly and that the logs are written per test.
func TestTimeoutAndLogs(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test runs go test")
	}
	logDir := filepath.Join(t.TempDir(), "logs")
	start := time.Now()
	entries, err := Run(context.Background(), Config{
		Dir:      calcDir(t),
		Mutators: []string{"incdec"},
		Timeout:  2 * time.Second,
		LogDir:   logDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Status != runner.Timeout {
		t.Fatalf("entries = %+v, want one TIMEOUT", entries)
	}
	if elapsed := time.Since(start); elapsed > 60*time.Second {
		t.Errorf("run took %v; the 2s timeout was not applied", elapsed)
	}

	for _, name := range []string{testlog.Marker, "baseline/TestSumTo.log", "baseline/TestAdd.log"} {
		if _, err := os.Stat(filepath.Join(logDir, name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
	e := entries[0]
	if !strings.HasPrefix(filepath.Base(e.LogDir), "calc.go_31_") || filepath.Dir(e.LogDir) != logDir {
		t.Errorf("mutant log dir = %s", e.LogDir)
	}
	info, err := os.ReadFile(filepath.Join(e.LogDir, "_mutant.txt"))
	if err != nil || !strings.Contains(string(info), "status:   TIMEOUT") {
		t.Errorf("_mutant.txt = %q, %v", info, err)
	}
	var found bool
	files, _ := os.ReadDir(e.LogDir)
	for _, f := range files {
		data, _ := os.ReadFile(filepath.Join(e.LogDir, f.Name()))
		found = found || strings.Contains(string(data), "test timed out after 2s")
	}
	if !found {
		t.Errorf("no log in %s contains Go's timeout panic", e.LogDir)
	}
}

func calcDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "calc"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestRun runs the full pipeline on testdata/calc, whose tests are
// deliberately weak, and checks the outcome of every mutant.
func TestRun(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test runs go test once per mutant")
	}
	dir := calcDir(t)
	before := hashTree(t, dir)

	entries, err := Run(context.Background(), Config{
		Dir:      dir,
		Mutators: []string{"arith", "relational", "equality", "logical", "const-bool"},
		Workers:  1,
	})
	if err != nil {
		t.Fatal(err)
	}

	got := make(map[string]runner.Status)
	for _, e := range entries {
		got[e.Mutant.Mutator+" "+e.Mutant.Before] = e.Status
	}
	want := map[string]runner.Status{
		"arith a + b":          runner.Killed,
		"relational a > b":     runner.Survived, // Max(a, a) is never tested
		"relational age >= 18": runner.Survived, // boundary 18 is never tested
		"logical a && b":       runner.Survived, // only Both(true, true) is tested
		"relational i <= n":    runner.Killed,
		"const-bool true":      runner.Killed,
		// "equality x == 0" is in code no test executes: not generated
	}
	if !maps.Equal(got, want) {
		t.Errorf("outcomes:\n got  %v\n want %v", got, want)
	}

	if after := hashTree(t, dir); !maps.Equal(before, after) {
		t.Errorf("source tree was modified during the run")
	}
}

// TestRunV02 covers the v0.2 mutators, ignore directives and parallel
// workers on testdata/inventory.
func TestRunV02(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test runs go test once per mutant")
	}
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "inventory"))
	if err != nil {
		t.Fatal(err)
	}
	before := hashTree(t, dir)

	entries, err := Run(context.Background(), Config{
		Dir:      dir,
		Mutators: []string{"const-num", "negate-cond", "if-err", "incdec", "assign-op", "return-zero", "remove-call"},
		Workers:  4,
	})
	if err != nil {
		t.Fatal(err)
	}

	got := make(map[string]runner.Status)
	for _, e := range entries {
		got[e.Mutant.Mutator+" "+e.Mutant.Before+" → "+e.Mutant.After] = e.Status
	}
	want := map[string]runner.Status{
		"assign-op s.items += n → s.items -= n":                      runner.Killed,
		`remove-call s.record("add") → if false { s.record("add") }`: runner.Survived, // the log is never checked
		"negate-cond s.items == 0 → !(s.items == 0)":                 runner.Killed,
		"const-num s.items == 0 → s.items == 1":                      runner.Killed,
		"return-zero return 0, ErrEmpty → return 0, nil":             runner.Killed,
		"const-num return 0, ErrEmpty → return 1, ErrEmpty":          runner.Survived, // value ignored on error
		"incdec s.items-- → s.items++":                               runner.Killed,
		"return-zero return s.items, nil → return 0, nil":            runner.Killed,
		"negate-cond err != nil → !(err != nil)":                     runner.Killed,
		"if-err err != nil → false && (err != nil)":                  runner.Survived, // error path untested
		"return-zero return s.items >= Limit → return false":         runner.Skipped,  // //mutatest:ignore
		"negate-cond qty > 10 → !(qty > 10)":                         runner.Killed,
		"const-num qty > 10 → qty > 0":                               runner.Survived, // boundary untested
		"const-num qty > 10 → qty > 11":                              runner.Survived,
		"const-num return 5 → return 0":                              runner.Killed,
		"const-num return 5 → return 6":                              runner.Killed,
		"return-zero return 5 → return 0":                            runner.Killed,
	}
	if !maps.Equal(got, want) {
		for k, v := range got {
			if want[k] != v {
				t.Errorf("got  %-70s %v (want %v)", k, v, want[k])
			}
		}
		for k, v := range want {
			if _, ok := got[k]; !ok {
				t.Errorf("missing %-67s %v", k, v)
			}
		}
	}
	if len(entries) != len(want) {
		t.Errorf("got %d entries, want %d (duplicate keys?)", len(entries), len(want))
	}

	if after := hashTree(t, dir); !maps.Equal(before, after) {
		t.Errorf("source tree was modified during the run")
	}
}

func TestList(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list and go test")
	}
	mutants, err := List(context.Background(), Config{Dir: calcDir(t), Mutators: []string{"logical"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(mutants) != 1 {
		t.Fatalf("got %d mutants, want 1: %+v", len(mutants), mutants)
	}
	if m := mutants[0]; m.Before != "a && b" || m.After != "a || b" || !m.Covered {
		t.Errorf("mutant = %+v", m)
	}

	// IsZero (x == 0) is never executed by the calc tests.
	for _, uncovered := range []bool{false, true} {
		ms, err := List(context.Background(), Config{Dir: calcDir(t), Mutators: []string{"equality"}, Uncovered: uncovered})
		if err != nil {
			t.Fatal(err)
		}
		if want := map[bool]int{false: 0, true: 1}[uncovered]; len(ms) != want || (want == 1 && ms[0].Covered) {
			t.Errorf("Uncovered=%v: mutants = %+v, want %d not covered", uncovered, ms, want)
		}
	}
}

func hashTree(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	sums := make(map[string][32]byte)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sums[path] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return sums
}
