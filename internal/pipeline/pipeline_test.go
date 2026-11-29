package pipeline

import (
	"context"
	"crypto/sha256"
	"fmt"
	"go/version"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mutatest/internal/coverage"
	"mutatest/internal/gotest"
	"mutatest/internal/report"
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
		if got := auto.limit(tt.pkgs, nil); got.Test != tt.test || got.Kill != tt.kill {
			t.Errorf("auto limit(%v) = %+v, want test %v kill %v", tt.pkgs, got, tt.test, tt.kill)
		}
	}

	fixed := newTimeoutPolicy(Config{Timeout: 2 * time.Second}, base)
	if got := fixed.limit([]string{"a"}, []string{"TestA1"}); got.Test != 2*time.Second || got.Kill != 18*time.Second {
		t.Errorf("fixed limit = %+v", got)
	}

	fast := newTimeoutPolicy(Config{}, &coverage.Baseline{Duration: time.Second, PackageTimes: map[string]time.Duration{"a": time.Second}})
	if got := fast.limit([]string{"a"}, nil); got.Kill-got.Test != minBuildAllowance {
		t.Errorf("build allowance = %v, want minimum %v", got.Kill-got.Test, minBuildAllowance)
	}
}

// B27: with per-test selection the automatic limit is based on the
// selected tests only, not on the whole package.
func TestTimeoutPolicyPerTest(t *testing.T) {
	ev := func(pkg, test string, sec float64) gotest.Event {
		return gotest.Event{Action: "pass", Package: pkg, Test: test, Elapsed: sec}
	}
	base := &coverage.Baseline{
		Duration:     500 * time.Second,
		PackageTimes: map[string]time.Duration{"slow": 430 * time.Second, "par": 10 * time.Second},
		Events: []gotest.Event{
			ev("slow", "TestFast", 2), ev("slow", "TestSlow", 420), ev("slow", "TestSlow/sub", 400),
			ev("par", "TestP1", 9), ev("par", "TestP2", 9), // parallel: sum > package time
		},
	}
	p := newTimeoutPolicy(Config{TimeoutFactor: 5}, base)
	tests := []struct {
		name  string
		pkgs  []string
		tests []string
		want  time.Duration
	}{
		{"all tests", []string{"slow"}, nil, 5 * 430 * time.Second},
		{"fast test plus overhead", []string{"slow"}, []string{"TestFast"}, 5 * (8 + 2) * time.Second}, // overhead 430-422
		{"slow test", []string{"slow"}, []string{"TestSlow"}, 5 * (8 + 420) * time.Second},
		{"both", []string{"slow"}, []string{"TestFast", "TestSlow"}, 5 * 430 * time.Second},
		{"unknown test", []string{"slow"}, []string{"TestNope"}, 5 * 8 * time.Second},
		{"parallel capped at package", []string{"par"}, []string{"TestP1", "TestP2"}, 5 * 10 * time.Second},
		{"parallel one", []string{"par"}, []string{"TestP1"}, 5 * 9 * time.Second},
		{"package without test times", []string{"other"}, []string{"TestX"}, minTestTimeout},
		{"minimum", []string{"par"}, []string{"TestNope"}, minTestTimeout},
	}
	for _, tt := range tests {
		if got := p.limit(tt.pkgs, tt.tests).Test; got != tt.want {
			t.Errorf("%s: limit = %v, want %v", tt.name, got, tt.want)
		}
	}
	if got := p.slowest([][]string{{"par"}, {"slow"}}); got != 5*430*time.Second {
		t.Errorf("slowest = %v", got)
	}
	if got := newTimeoutPolicy(Config{Timeout: time.Minute}, base).slowest([][]string{{"slow"}}); got != 0 {
		t.Errorf("slowest with fixed timeout = %v", got)
	}
}

func TestToolchainWarning(t *testing.T) {
	tests := []struct {
		toolchain, module, built string
		hint                     string // expected GOTOOLCHAIN value; "" = no warning
	}{
		{"go1.27.4", "1.27.4", "go1.26.5", "go1.27.4"},
		{"go1.27.4", "1.26.0", "go1.26.5", "go1.27.4"}, // toolchain line / GOTOOLCHAIN newer than the go directive
		{"", "1.27.4", "go1.26.5", "go1.27.4"},         // go env failed: fall back to the go directive
		{"", "1.27", "go1.26.5", "go1.27.0"},           // a language version is not a valid GOTOOLCHAIN
		{"go1.26.9", "1.26.9", "go1.26.5", ""},         // patch releases do not matter
		{"go1.26.5", "1.26", "go1.26.5", ""},
		{"go1.21.0", "1.21", "go1.26.5", ""},
		{"", "", "go1.26.5", ""},
		{"go1.27.4", "1.27.4", "devel go1.27-abc", ""}, // unknown build version: no guess
		{"devel go1.28-abc", "1.27.4", "go1.26.5", "go1.27.4"},
	}
	for _, tt := range tests {
		got := toolchainWarning(tt.toolchain, tt.module, tt.built)
		if (got != "") != (tt.hint != "") {
			t.Errorf("toolchainWarning(%q, %q, %q) = %q, want warning %v", tt.toolchain, tt.module, tt.built, got, tt.hint != "")
		}
		if tt.hint != "" && !strings.Contains(got, "GOTOOLCHAIN="+tt.hint+" ") {
			t.Errorf("toolchainWarning(%q, %q, %q): rebuild hint is not GOTOOLCHAIN=%s: %q", tt.toolchain, tt.module, tt.built, tt.hint, got)
		}
	}
}

// goToolchain must report the toolchain the go command really uses.
func TestGoToolchain(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go env")
	}
	got := goToolchain(context.Background(), calcDir(t))
	if !version.IsValid(got) && !strings.HasPrefix(got, "devel") {
		t.Errorf("goToolchain = %q, want a Go version", got)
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

// TestNoTests checks B5 and B16: code executed only from init() gets no
// mutant at all (B16), whether -run selects no test, a test that skips, or
// a test that does not execute the code itself — even one that checks what
// init() computed. Code that init() and a test both execute is mutated and
// SURVIVED.
func TestNoTests(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test runs go test once per mutant")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module initonly\n\ngo 1.22\n",
		"lib.go": `package initonly

var Result int

func compute(a, b int) int { return a - b }

func init() { Result = compute(3, 2) }
`,
		"lib_test.go": `package initonly

import "testing"

func TestNothing(t *testing.T) {}

func TestCompute(t *testing.T) { _ = compute(5, 1) }

func TestResult(t *testing.T) {
	if Result != 1 {
		t.Fatal(Result)
	}
}

func TestIntegration(t *testing.T) { t.Skip("needs a database") }
`,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	const none = runner.Status(-1) // no mutant generated
	tests := []struct {
		run         string
		want        runner.Status
		wantWarning bool
	}{
		{run: "TestNone$", want: none, wantWarning: true},
		// A test that skips itself did not test anything.
		{run: "TestIntegration$", want: none, wantWarning: true},
		// TestNothing runs, but only init() executes the code (B16).
		{run: "TestNothing$", want: none},
		// TestResult checks what init() computed; init-only code is still
		// not mutated (owner's decision for B16).
		{run: "TestResult$", want: none},
		// TestCompute executes the code itself (on top of init()): a real gap.
		{run: "TestCompute$", want: runner.Survived},
		{run: "TestNothing$|TestCompute$", want: runner.Survived},
	}
	for _, tt := range tests {
		for _, perTest := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/per-test=%v", tt.run, perTest), func(t *testing.T) {
				var logs []string
				entries, err := Run(context.Background(), Config{
					Dir:      dir,
					Run:      tt.run,
					Mutators: []string{"arith"},
					PerTest:  perTest,
					Logf:     func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
				})
				if err != nil {
					t.Fatal(err)
				}
				if tt.want == none {
					if len(entries) != 0 {
						t.Fatalf("entries = %+v, want none", entries)
					}
				} else if len(entries) != 1 || entries[0].Status != tt.want {
					t.Fatalf("entries = %+v, want one %v", entries, tt.want)
				}
				warned := strings.Contains(strings.Join(logs, "\n"), "baseline ran no test")
				if warned != tt.wantWarning {
					t.Errorf("baseline warning = %v, want %v; logs:\n%s", warned, tt.wantWarning, strings.Join(logs, "\n"))
				}
			})
		}
	}
	// With -uncovered the init-only mutant is listed as NOT_COVERED, never run.
	t.Run("uncovered", func(t *testing.T) {
		entries, err := Run(context.Background(), Config{Dir: dir, Run: "TestNothing$", Mutators: []string{"arith"}, PerTest: true, Uncovered: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Status != runner.NotCovered {
			t.Fatalf("entries = %+v, want one NOT_COVERED", entries)
		}
	})
}

// TestNoTestsPerPackage covers a mutated package linked into two test
// binaries of which only one runs a test: code executed only by the other
// (from init) is NO_TESTS, code the running test reaches stays SURVIVED.
// Code that only init() of a linked package runs gets no mutant, even when
// that binary runs a test (B16).
func TestNoTestsPerPackage(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test runs go test once per mutant")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module multi\n\ngo 1.22\n",
		"lib/lib.go": `package lib

func Compute(x int) int {
	if x > 2 {
		return x * 3
	}
	return x + 1
}
`,
		"a/a_test.go": `package a

import (
	"testing"

	"multi/lib"
)

func TestA(t *testing.T) { _ = lib.Compute(5) }
`,
		"c/c.go": `package c

import "multi/lib"

var V int

func init() { V = lib.Compute(1) }
`,
		"c/c_test.go": `package c

import "testing"

func TestC(t *testing.T) { _ = V }
`,
	}
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		run         string
		want        map[string]runner.Status // keyed by the mutant's Before
		wantWarning bool
	}{
		// Only TestA runs: x + 1 is executed only in c's binary.
		// x + 1 runs only from c's init(): no mutant (B16).
		{run: "TestA$", want: map[string]runner.Status{"x * 3": runner.Survived}, wantWarning: true},
		// Both binaries run a test, but x + 1 still runs only from c's init()
		// (B16): no mutant.
		{run: "", want: map[string]runner.Status{"x * 3": runner.Survived}},
	}
	for _, tt := range tests {
		for _, perTest := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/per-test=%v", "run="+tt.run, perTest), func(t *testing.T) {
				var logs []string
				entries, err := Run(context.Background(), Config{
					Dir:      dir,
					Run:      tt.run,
					Mutators: []string{"arith"},
					PerTest:  perTest,
					Logf:     func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
				})
				if err != nil {
					t.Fatal(err)
				}
				got := make(map[string]runner.Status)
				for _, e := range entries {
					got[e.Mutant.Before] = e.Status
				}
				if !maps.Equal(got, tt.want) {
					t.Errorf("statuses = %v, want %v", got, tt.want)
				}
				warned := strings.Contains(strings.Join(logs, "\n"), "no test ran in multi/c")
				if warned != tt.wantWarning {
					t.Errorf("package warning = %v, want %v; logs:\n%s", warned, tt.wantWarning, strings.Join(logs, "\n"))
				}
			})
		}
	}
}

// TestPerTest checks the per-test selection: each mutant runs only with the
// tests whose own coverage reaches it, a package whose test fails when run
// alone falls back to all its tests, and the statuses are the same as
// without the selection.
func TestPerTest(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test runs go test once per mutant")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module pt\n\ngo 1.22\n",
		"lib/lib.go": `package lib

func Double(x int) int { return x * 2 }

func Inc(x int) int { return x + 1 }
`,
		"lib/lib_test.go": `package lib

import "testing"

func TestDouble(t *testing.T) {
	if Double(2) != 4 {
		t.Fatal("Double")
	}
}

func TestInc(t *testing.T) { _ = Inc(1) }

func TestTable(t *testing.T) {
	t.Run("one", func(t *testing.T) {
		if Double(3) != 6 {
			t.Fatal("Double")
		}
	})
}
`,
		"dep/dep.go": `package dep

var n int

func Next() int { n++; return n }
`,
		"dep/dep_test.go": `package dep

import "testing"

func TestFirst(t *testing.T) {
	if Next() != 1 {
		t.Fatal("first")
	}
}

// TestSecond depends on TestFirst: it fails when run alone.
func TestSecond(t *testing.T) {
	if Next() != 2 {
		t.Fatal("second")
	}
}
`,
	}
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before := hashTree(t, dir)

	tests := []struct {
		run       string
		wantTests map[string]string // mutant Before -> tests: line of _mutant.txt
	}{
		{run: "", wantTests: map[string]string{
			"x * 2": "TestDouble TestTable",
			"x + 1": "TestInc",
			"n++":   "all (no per-test selection)", // dep falls back
		}},
		// A subtest pattern: only TestTable runs at all.
		{run: "TestTable/one", wantTests: map[string]string{"x * 2": "TestTable"}},
		{run: "TestDouble|TestInc", wantTests: map[string]string{"x * 2": "TestDouble", "x + 1": "TestInc"}},
	}
	for _, tt := range tests {
		t.Run("run="+tt.run, func(t *testing.T) {
			statuses := make(map[bool]map[string]runner.Status)
			for _, perTest := range []bool{false, true} {
				var logs []string
				logDir := filepath.Join(t.TempDir(), "logs")
				entries, err := Run(context.Background(), Config{
					Dir:      dir,
					Run:      tt.run,
					Mutators: []string{"arith", "incdec"},
					PerTest:  perTest,
					LogDir:   logDir,
					Logf:     func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
				})
				if err != nil {
					t.Fatal(err)
				}
				got := make(map[string]runner.Status)
				for _, e := range entries {
					got[e.Mutant.Before] = e.Status
					info, err := os.ReadFile(filepath.Join(e.LogDir, "_mutant.txt"))
					if err != nil {
						t.Fatal(err)
					}
					want := "all (no per-test selection)"
					if perTest {
						want = tt.wantTests[e.Mutant.Before]
					}
					if line := "tests:    " + want + "\n"; !strings.Contains(string(info), line) {
						t.Errorf("per-test %v, mutant %q: _mutant.txt lacks %q:\n%s", perTest, e.Mutant.Before, line, info)
					}
				}
				statuses[perTest] = got
				joined := strings.Join(logs, "\n")
				warned := strings.Contains(joined, "no per-test coverage for pt/dep")
				if wantWarn := perTest && tt.run == ""; warned != wantWarn {
					t.Errorf("per-test %v: dep warning = %v, want %v; logs:\n%s", perTest, warned, wantWarn, joined)
				}
			}
			if len(statuses[true]) != len(tt.wantTests) {
				t.Errorf("mutants = %v, want %d", statuses[true], len(tt.wantTests))
			}
			if !maps.Equal(statuses[false], statuses[true]) {
				t.Errorf("statuses with per-test selection %v, without %v", statuses[true], statuses[false])
			}
		})
	}
	if after := hashTree(t, dir); !maps.Equal(before, after) {
		t.Error("source files were modified")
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
		PerTest:  true, // the expected statuses are the same with and without the selection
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

	assertNoDuplicates(t, entries)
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
	// Not generated (B1): negate-cond on == / != conditions (covered by
	// equality) and return-zero `return 5 → return 0` (same file as
	// const-num).
	want := map[string]runner.Status{
		"assign-op s.items += n → s.items -= n":                      runner.Killed,
		`remove-call s.record("add") → if false { s.record("add") }`: runner.Survived, // the log is never checked
		"const-num s.items == 0 → s.items == 1":                      runner.Killed,
		"return-zero return 0, ErrEmpty → return 0, nil":             runner.Killed,
		"const-num return 0, ErrEmpty → return 1, ErrEmpty":          runner.Survived, // value ignored on error
		"incdec s.items-- → s.items++":                               runner.Killed,
		"return-zero return s.items, nil → return 0, nil":            runner.Killed,
		"if-err err != nil → false && (err != nil)":                  runner.Survived, // error path untested
		"return-zero return s.items >= Limit → return false":         runner.Skipped,  // //mutatest:ignore
		"negate-cond qty > 10 → !(qty > 10)":                         runner.Killed,
		"const-num qty > 10 → qty > 0":                               runner.Survived, // boundary untested
		"const-num qty > 10 → qty > 11":                              runner.Survived,
		"const-num return 5 → return 0":                              runner.Killed,
		"const-num return 5 → return 6":                              runner.Killed,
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

	assertNoDuplicates(t, entries)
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

// assertNoDuplicates fails if two mutants produce the same mutated file
// (B1 in TODO.md): one behaviour change must count only once.
func assertNoDuplicates(t *testing.T, entries []report.Entry) {
	t.Helper()
	seen := make(map[[32]byte]string)
	for _, e := range entries {
		m := e.Mutant
		src, err := os.ReadFile(m.File)
		if err != nil {
			t.Fatal(err)
		}
		out, err := m.Apply(src)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(append([]byte(m.File+"\x00"), out...))
		if prev, ok := seen[sum]; ok {
			t.Errorf("mutants %s and %s produce the same file", prev, m.ID)
		}
		seen[sum] = m.ID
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

// TestRunSeparateTests runs the pipeline the way -tests testdata/split/tests
// does (pattern ./tests/...): the tests live in their own packages, so the
// mutants are in the package they call (calc), never in the test packages
// and never in a package no test imports (unused), and each mutant runs
// only the test packages that link calc and execute it.
func TestRunSeparateTests(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test runs go test once per mutant")
	}
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "split"))
	if err != nil {
		t.Fatal(err)
	}
	before := hashTree(t, dir)
	logDir := filepath.Join(t.TempDir(), "logs")

	entries, err := Run(context.Background(), Config{
		Dir:       dir,
		Patterns:  []string{"./tests/..."},
		Mutators:  []string{"arith", "relational"},
		Uncovered: true,
		PerTest:   true,
		LogDir:    logDir,
	})
	if err != nil {
		t.Fatal(err)
	}

	got := make(map[string]runner.Status)
	for _, e := range entries {
		got[fmt.Sprintf("%s:%d %s", e.Mutant.RelFile, e.Mutant.Line, e.Mutant.Before)] = e.Status
	}
	want := map[string]runner.Status{
		"calc/calc.go:6 a + b":  runner.Killed,   // TestAdd in tests/add
		"calc/calc.go:11 n > 0": runner.Survived, // Sign(0) is never tested
		"calc/calc.go:14 n < 0": runner.Survived,
		// unused/unused.go (a - b) is linked into no test binary: no mutant,
		// not even NOT_COVERED.
	}
	if !maps.Equal(got, want) {
		t.Errorf("outcomes:\n got  %v\n want %v", got, want)
	}

	// Per mutant only the affected tests run: the Add mutant only TestAdd.
	for _, e := range entries {
		if e.Mutant.Before != "a + b" {
			continue
		}
		info, err := os.ReadFile(filepath.Join(e.LogDir, "_mutant.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(info), "packages: split/tests/add\n") || !strings.Contains(string(info), "tests:    TestAdd\n") {
			t.Errorf("Add mutant did not run only TestAdd of split/tests/add:\n%s", info)
		}
	}
	if after := hashTree(t, dir); !maps.Equal(before, after) {
		t.Errorf("source tree was modified during the run")
	}
}

// TestRunGoTestFlags runs testdata/buildtags with go test flags passed
// through after "--": unit.go only builds with -tags unit (go list must get
// it too), and every run of the test binary (baseline, test listing,
// per-test coverage, mutant runs, schema builds) fails without -mode=e2e.
func TestRunGoTestFlags(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test runs go test once per mutant")
	}
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "buildtags"))
	if err != nil {
		t.Fatal(err)
	}
	before := hashTree(t, dir)
	flags := func(args ...string) gotest.Flags {
		f, err := gotest.ParseFlags(args)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	run := func(t *testing.T, f gotest.Flags, schemata bool) (map[string]runner.Status, string, error) {
		var logs strings.Builder
		entries, err := Run(context.Background(), Config{
			Dir:         dir,
			Mutators:    []string{"arith", "relational"},
			Workers:     2,
			PerTest:     true,
			Schemata:    schemata,
			GoTestFlags: f,
			Logf:        func(format string, args ...any) { fmt.Fprintf(&logs, format+"\n", args...) },
		})
		got := make(map[string]runner.Status)
		for _, e := range entries {
			got[e.Mutant.RelFile+" "+e.Mutant.Mutator+" "+e.Mutant.Before] = e.Status
		}
		return got, logs.String(), err
	}

	t.Run("without flags the baseline fails", func(t *testing.T) {
		if _, _, err := run(t, gotest.Flags{}, false); err == nil {
			t.Fatal("baseline passed without -mode=e2e")
		}
	})
	t.Run("without -tags unit", func(t *testing.T) {
		got, _, err := run(t, flags("-mode=e2e"), false)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]runner.Status{"plain.go arith a - b": runner.Killed}
		if !maps.Equal(got, want) {
			t.Errorf("outcomes:\n got  %v\n want %v", got, want)
		}
	})
	want := map[string]runner.Status{
		"plain.go arith a - b":      runner.Killed,
		"unit.go relational x > 10": runner.Survived, // boundary 10 is never tested
	}
	for _, schemata := range []bool{false, true} {
		t.Run(fmt.Sprintf("-tags unit schemata=%v", schemata), func(t *testing.T) {
			got, logs, err := run(t, flags("-tags", "unit", "-mode", "e2e"), schemata)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(got, want) {
				t.Errorf("outcomes:\n got  %v\n want %v", got, want)
			}
			// The test binary runs of the per-test coverage got -mode=e2e:
			// otherwise the package falls back to running all tests.
			if strings.Contains(logs, "warning") || !strings.Contains(logs, "per-test coverage: 2 tests in 1 packages") {
				t.Errorf("logs:\n%s", logs)
			}
			if schemata && !strings.Contains(logs, "running baseline tests with the schema build") {
				t.Errorf("schema build not used:\n%s", logs)
			}
		})
	}
	if after := hashTree(t, dir); !maps.Equal(before, after) {
		t.Error("source files were modified")
	}
}
