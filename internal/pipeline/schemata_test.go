package pipeline

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mutatest/internal/gotest"
	"mutatest/internal/runner"
	"mutatest/internal/schema"
)

// TestSchemata runs testdata/calc, testdata/inventory and testdata/schemata
// once with one build per mutant and once with mutant schemata: every
// mutant must get the same status. testdata/schemata covers the fallback
// (constant expression, guard that does not type-check), single
// evaluation of f() < g() and panic line numbers after a guarded
// statement over two lines.
func TestSchemata(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test runs go test once per mutant")
	}
	for _, name := range []string{"calc", "inventory", "schemata"} {
		t.Run(name, func(t *testing.T) {
			dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			before := hashTree(t, dir)
			statuses := make([]map[string]runner.Status, 2)
			var logs []string
			logDir := filepath.Join(t.TempDir(), "logs")
			for i, on := range []bool{false, true} {
				cfg := Config{Dir: dir, PerTest: true, Schemata: on}
				if on {
					cfg.LogDir = logDir
					cfg.Logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
				}
				entries, err := Run(context.Background(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				statuses[i] = make(map[string]runner.Status)
				for _, e := range entries {
					statuses[i][e.Mutant.ID] = e.Status
				}
			}
			if !maps.Equal(statuses[0], statuses[1]) {
				t.Errorf("statuses differ:\n overlay  %v\n schemata %v", statuses[0], statuses[1])
			}
			if after := hashTree(t, dir); !maps.Equal(before, after) {
				t.Errorf("source tree was modified during the run")
			}
			var summary string
			for _, l := range logs {
				if strings.HasPrefix(l, "schemata: ") {
					summary = l
				}
			}
			if summary == "" {
				t.Fatalf("no schemata summary in log:\n%s", strings.Join(logs, "\n"))
			}
			if name != "schemata" {
				return
			}
			// 14 mutants: NewPoint's Y (2) does not type-check as a guard,
			// Count's n := 0 (2) is a constant in a := statement.
			want := "schemata: 10 of 14 mutants switched at run time in 1 packages; 4 with per-mutant overlays (" +
				schema.ReasonConstant + ": 2, " + schema.ReasonTypeCheck + ": 2)"
			if summary != want {
				t.Errorf("summary\n got  %s\n want %s", summary, want)
			}
			// Both arith mutants of Pick panic in line 35, after the guard
			// of the statement in lines 33-34.
			for _, sub := range []string{"schemata.go_33_14_arith_", "schemata.go_35_19_arith_"} {
				matches, _ := filepath.Glob(filepath.Join(logDir, sub+"*", "TestPick.log"))
				if len(matches) != 1 {
					t.Errorf("no TestPick log for %s", sub)
					continue
				}
				data, _ := os.ReadFile(matches[0])
				if !strings.Contains(string(data), "testdata/schemata/schemata.go:35") || !strings.Contains(string(data), "index out of range") {
					t.Errorf("%s: panic does not name schemata.go:35:\n%s", sub, data)
				}
				info, _ := os.ReadFile(filepath.Join(filepath.Dir(matches[0]), "_mutant.txt"))
				if !strings.Contains(string(info), "build:    schema ("+schema.EnvVar+"=") {
					t.Errorf("%s: _mutant.txt does not name the schema build:\n%s", sub, info)
				}
			}
			if _, err := os.Stat(filepath.Join(logDir, "baseline-schemata")); err != nil {
				t.Errorf("no baseline log of the schema build: %v", err)
			}
		})
	}
}

func TestFailedSchemaPackages(t *testing.T) {
	plans := map[string]*schema.Plan{"m/a": {}, "m/b": {}, "m/c": {}}
	affected := func(p string) []string {
		return map[string][]string{"m/a": {"m/a"}, "m/b": {"m/b", "m/t"}, "m/c": {"m/c"}}[p]
	}
	tests := []struct {
		name string
		evs  []gotest.Event
		want []string
	}{
		{"build failure names the package", []gotest.Event{
			{Action: "build-output", ImportPath: "m/b [m/t.test]", Output: "b.go:3:1: syntax error\n"},
			{Action: "build-fail", ImportPath: "m/b [m/t.test]"},
			{Action: "fail", Package: "m/t"},
		}, []string{"m/b"}},
		{"failing test package", []gotest.Event{
			{Action: "fail", Package: "m/t", Test: "TestX"},
			{Action: "fail", Package: "m/t"},
		}, []string{"m/b"}},
		{"unknown cause drops all", []gotest.Event{
			{Action: "stderr", Output: "go: something went wrong\n"},
		}, []string{"m/a", "m/b", "m/c"}},
	}
	for _, tt := range tests {
		got := failedSchemaPackages(tt.evs, plans, affected)
		if fmt.Sprint(got) != fmt.Sprint(tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestMaxTimes(t *testing.T) {
	a := map[string]time.Duration{"x": 2 * time.Second, "y": time.Second}
	b := map[string]time.Duration{"y": 3 * time.Second, "z": time.Second}
	got := maxTimes(a, b)
	want := map[string]time.Duration{"x": 2 * time.Second, "y": 3 * time.Second, "z": time.Second}
	if !maps.Equal(got, want) {
		t.Errorf("maxTimes = %v, want %v", got, want)
	}
	if a["y"] != time.Second {
		t.Errorf("maxTimes modified its input")
	}
	tt := maxTestTimes(map[string]map[string]time.Duration{"p": a}, map[string]map[string]time.Duration{"p": b, "q": b})
	if !maps.Equal(tt["p"], want) || !maps.Equal(tt["q"], b) {
		t.Errorf("maxTestTimes = %v", tt)
	}
}
