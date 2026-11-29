package cli

import (
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mutatest/internal/coverage"
	"mutatest/internal/gotest"
	"mutatest/internal/mutator"
)

func TestParseFlags(t *testing.T) {
	o, err := parseFlags([]string{"-run", "TestX", "-mutators", "arith, logical", "./pkg/..."}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if o.run != "TestX" || !slices.Equal(o.patterns, []string{"./pkg/..."}) || o.timeoutFactor != 5 {
		t.Errorf("parseFlags = %+v", o)
	}
	cfg, err := o.config(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Mutators, []string{"arith", "logical"}) {
		t.Errorf("mutators = %q", cfg.Mutators)
	}
	if cfg.SkipCalls == nil || *cfg.SkipCalls != mutator.DefaultSkipCalls {
		t.Errorf("default skip-calls = %v", cfg.SkipCalls)
	}
	if o, err := parseFlags([]string{"-skip-calls", ""}, io.Discard); err != nil || o.skipCalls != "" {
		t.Errorf("-skip-calls \"\" = %q, %v", o.skipCalls, err)
	}

	if o, _ := parseFlags(nil, io.Discard); !slices.Equal(o.patterns, []string{"./..."}) {
		t.Errorf("default patterns = %v", o.patterns)
	}
	if _, err := parseFlags([]string{"./...", "-run", "X"}, io.Discard); err == nil {
		t.Error("flags after packages accepted")
	}
	for _, bad := range [][]string{
		{"-timeout-factor", "0"},
		{"-workers", "0"},
		{"-threshold", "101"},
		{"-threshold", "-1"},
		{"-skip-calls", "("},
	} {
		if _, err := parseFlags(bad, io.Discard); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if o, err := parseFlags([]string{"-workers", "3", "-threshold", "80", "-json", "out.json"}, io.Discard); err != nil ||
		o.workers != 3 || o.threshold != 80 || o.jsonPath != "out.json" {
		t.Errorf("parseFlags = %+v, %v", o, err)
	}
}

func TestParseFlagsV03(t *testing.T) {
	o, err := parseFlags([]string{"-timeout", "30s", "-baseline-timeout", "2m", "-test-output", "-log-out", "logs"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if o.timeout != 30*time.Second || o.baselineTimeout != 2*time.Minute || !o.testOutput || o.logOut != "logs" || o.uncovered {
		t.Errorf("parseFlags = %+v", o)
	}
	cfg, err := o.config(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Timeout != 30*time.Second || cfg.BaseTimeout != 2*time.Minute || cfg.LogDir != "logs" {
		t.Errorf("config = %+v", cfg)
	}

	if o, _ := parseFlags(nil, io.Discard); o.timeout != 0 || o.baselineTimeout != coverage.DefaultBaselineTimeout {
		t.Errorf("defaults: timeout %v, baseline timeout %v", o.timeout, o.baselineTimeout)
	}
	for _, bad := range [][]string{
		{"-timeout", "10s", "-timeout-factor", "3"},
		{"-timeout", "-1s"},
		{"-baseline-timeout", "0"},
	} {
		if _, err := parseFlags(bad, io.Discard); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestDiffFlag(t *testing.T) {
	tests := []struct {
		args    []string
		want    string // Config.Diff
		wantErr string
	}{
		{nil, "", ""},
		{[]string{"-diff", "HEAD"}, "HEAD", ""},
		{[]string{"-diff", "origin/master...HEAD"}, "origin/master...HEAD", ""},
		{[]string{"-diff=v1.2.0", "./..."}, "v1.2.0", ""},
		{[]string{"-diff", ""}, "", "-diff needs a git ref"},
		{[]string{"-diff", "  "}, "", "-diff needs a git ref"},
		{[]string{"-diff", "--output=/tmp/x"}, "", "must not start with '-'"},
		{[]string{"-diff"}, "", "flag needs an argument"},
	}
	for _, tt := range tests {
		var stderr strings.Builder
		o, err := parseFlags(tt.args, &stderr)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("%q: err %v, stderr %q; want %q", tt.args, err, stderr.String(), tt.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q: %v", tt.args, err)
		}
		if cfg, err := o.config(io.Discard); err != nil || cfg.Diff != tt.want {
			t.Errorf("%q: Config.Diff = %q, err %v; want %q", tt.args, cfg.Diff, err, tt.want)
		}
	}
}

func TestPerTestFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"-per-test=false"}, false},
		{[]string{"-per-test"}, true},
	} {
		o, err := parseFlags(tc.args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if cfg, err := o.config(io.Discard); err != nil || cfg.PerTest != tc.want {
			t.Errorf("%v: Config.PerTest = %v, err %v; want %v", tc.args, cfg.PerTest, err, tc.want)
		}
	}
}

func TestSchemataFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{nil, false}, // opt-in
		{[]string{"-schemata"}, true},
		{[]string{"-schemata=false"}, false},
		{[]string{"-dry-run", "-schemata"}, true},
	} {
		o, err := parseFlags(tc.args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if cfg, err := o.config(io.Discard); err != nil || cfg.Schemata != tc.want {
			t.Errorf("%v: Config.Schemata = %v, err %v; want %v", tc.args, cfg.Schemata, err, tc.want)
		}
	}
}

func TestUncoveredFlag(t *testing.T) {
	o, err := parseFlags([]string{"-uncovered"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := o.config(io.Discard); err != nil || !cfg.Uncovered {
		t.Errorf("-uncovered: Config.Uncovered = %v, err %v", cfg.Uncovered, err)
	}
}

func TestWriteRunError(t *testing.T) {
	baseErr := &coverage.BaselineError{
		Events: gotest.Parse([]byte(`{"Action":"output","Package":"p","Test":"TestX","Output":"--- FAIL: TestX\n"}`)),
		Err:    errors.New("exit status 1"),
	}
	tests := []struct {
		name       string
		err        error
		testOutput bool
		logDir     string
		want, not  []string
	}{
		{"output hidden by default", baseErr, false, "", []string{"baseline tests failed", "add -test-output", "-log-out"}, []string{"--- FAIL"}},
		{"hidden with logs", baseErr, false, "/tmp/logs/baseline", []string{"test logs: /tmp/logs/baseline"}, []string{"--- FAIL", "add -test-output"}},
		{"-test-output shows output", baseErr, true, "", []string{"baseline tests failed", "--- FAIL: TestX"}, []string{"add -test-output"}},
		{"other error", errors.New("boom"), false, "", []string{"mutatest: boom"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseErr.LogDir = tt.logDir
			var b strings.Builder
			writeRunError(&b, tt.err, tt.testOutput)
			for _, s := range tt.want {
				if !strings.Contains(b.String(), s) {
					t.Errorf("output lacks %q:\n%s", s, b.String())
				}
			}
			for _, s := range tt.not {
				if strings.Contains(b.String(), s) {
					t.Errorf("output contains %q:\n%s", s, b.String())
				}
			}
		})
	}
}

func TestVerboseSetsProgressCallback(t *testing.T) {
	quiet, _ := parseFlags(nil, io.Discard)
	verbose, _ := parseFlags([]string{"-v"}, io.Discard)
	if cfg, err := quiet.config(io.Discard); err != nil || cfg.OnResult != nil {
		t.Errorf("without -v: OnResult set or error %v", err)
	}
	if cfg, err := verbose.config(io.Discard); err != nil || cfg.OnResult == nil {
		t.Errorf("with -v: OnResult not set or error %v", err)
	}
}

func TestParseFlagsTests(t *testing.T) {
	o, err := parseFlags([]string{"-tests", " a , b_test.go,"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if o.tests != " a , b_test.go," || len(o.patterns) != 0 {
		t.Errorf("tests = %q, patterns = %q; want the list and no default ./...", o.tests, o.patterns)
	}
	if o, _ := parseFlags(nil, io.Discard); o.tests != "" || !slices.Equal(o.patterns, []string{"./..."}) {
		t.Errorf("default: tests = %q, patterns = %q", o.tests, o.patterns)
	}

	errs := []struct {
		args []string
		want string
	}{
		{[]string{"-tests", "a", "./..."}, "exclusive"},
		{[]string{"-tests", "a", "pkg/x_test.go"}, "exclusive"},
		{[]string{"-tests", ""}, "at least one"},
		{[]string{"-tests", " , "}, "at least one"},
		{[]string{"-files", "x.go"}, "not defined"}, // -files was removed
	}
	for _, tt := range errs {
		var stderr strings.Builder
		if _, err := parseFlags(tt.args, &stderr); err == nil || !strings.Contains(stderr.String(), tt.want) {
			t.Errorf("parseFlags(%q): err = %v, stderr = %q; want an error containing %q", tt.args, err, stderr.String(), tt.want)
		}
	}
}

// TestConfigTests checks -tests through parseFlags and config (B23): -C as
// base for relative paths, spaces and duplicates in the list, the log lines
// for a directory and for a test file, and that a positional directory
// selects only its own package while -tests with the same directory is
// recursive.
func TestConfigTests(t *testing.T) {
	root := newTestsModule(t)
	tests := []struct {
		name     string
		args     []string
		patterns []string
		run      string
		logs     []string
	}{
		{"-C with a directory, spaces and duplicates", []string{"-C", root, "-tests", " suite , suite ,"}, []string{"./suite/..."}, "",
			[]string{"test packages: ./suite/... (module " + root + ")"}},
		{"-C below the root with a test file", []string{"-C", filepath.Join(root, "suite"), "-tests", "../a/a_test.go"}, []string{"./a"}, "^(TestOne|TestTwo)$",
			[]string{"test packages: ./a (module " + root + ")", "selected tests: TestOne, TestTwo"}},
		{"-tests directory is recursive", []string{"-C", root, "-tests", "suite/deep"}, []string{"./suite/deep/..."}, "",
			[]string{"test packages: ./suite/deep/..."}},
		{"positional directory is not", []string{"-C", root, "suite/deep"}, []string{"./suite/deep"}, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, err := parseFlags(tt.args, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			var log strings.Builder
			cfg, err := o.config(&log)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Dir != root || !slices.Equal(cfg.Patterns, tt.patterns) || cfg.Run != tt.run {
				t.Errorf("dir=%s patterns=%v run=%q; want dir=%s patterns=%v run=%q", cfg.Dir, cfg.Patterns, cfg.Run, root, tt.patterns, tt.run)
			}
			for _, l := range tt.logs {
				if !strings.Contains(log.String(), l) {
					t.Errorf("log does not contain %q:\n%s", l, log.String())
				}
			}
			if tt.logs == nil && strings.Contains(log.String(), "test packages:") {
				t.Errorf("positional arguments log test packages:\n%s", log.String())
			}
		})
	}
}

func TestCacheConfig(t *testing.T) {
	want := filepath.Join(t.TempDir(), "c")
	t.Setenv(cacheEnv, want)
	for _, tc := range []struct {
		args    []string
		dir     string
		outputs []string
	}{
		{nil, want, nil},
		{[]string{"-no-cache"}, "", nil},
		{[]string{"-dry-run"}, "", nil}, // lists only, nothing to cache
		{[]string{"-json", "out.json"}, want, []string{"out.json"}},
		{[]string{"-json", "-"}, want, nil},
	} {
		o, err := parseFlags(tc.args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := o.config(io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.CacheDir != tc.dir || !slices.Equal(cfg.Outputs, tc.outputs) {
			t.Errorf("%v: CacheDir %q, Outputs %q; want %q, %q", tc.args, cfg.CacheDir, cfg.Outputs, tc.dir, tc.outputs)
		}
	}
}

func TestCacheDir(t *testing.T) {
	user := func() (string, error) { return "/home/u/.cache", nil }
	noUser := func() (string, error) { return "", errors.New("no home") }
	for _, tc := range []struct {
		env     string
		user    func() (string, error)
		want    string
		wantErr bool
	}{
		{"", user, filepath.Join("/home/u/.cache", "mutatest"), false},
		{"/tmp/mc", user, "/tmp/mc", false},
		{"/tmp/mc", noUser, "/tmp/mc", false},
		{"off", user, "", false},
		{"", noUser, "", true},
	} {
		got, err := cacheDir(tc.env, tc.user)
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("cacheDir(%q) = %q, %v; want %q, error %v", tc.env, got, err, tc.want, tc.wantErr)
		}
	}
}
