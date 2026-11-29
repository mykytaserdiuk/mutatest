package cli

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"mutatest/internal/coverage"
	"mutatest/internal/gotest"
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

func TestParseFlagsFiles(t *testing.T) {
	o, err := parseFlags([]string{"-files", "energymanagement.go, internal/*/*.go", "./..."}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := o.config(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"energymanagement.go", "internal/*/*.go"}; !slices.Equal(cfg.Files, want) {
		t.Errorf("files = %q, want %q", cfg.Files, want)
	}
	if o, _ := parseFlags(nil, io.Discard); o.files != "" {
		t.Errorf("default files = %q", o.files)
	}
	if _, err := parseFlags([]string{"-files", "a[.go"}, io.Discard); err == nil {
		t.Error("malformed -files pattern accepted")
	}
}
