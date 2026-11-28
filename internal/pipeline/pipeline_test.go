package pipeline

import (
	"context"
	"crypto/sha256"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"mutatest/internal/runner"
)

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
		"equality x == 0":      runner.NotCovered,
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
		"return-zero return nil, err → return nil, nil":              runner.NotCovered,
		"return-zero return s.items >= Limit → return false":         runner.Skipped, // //mutatest:ignore
		"negate-cond qty > 10 → !(qty > 10)":                         runner.Killed,
		"const-num qty > 10 → qty > 0":                               runner.Survived, // boundary untested
		"const-num qty > 10 → qty > 11":                              runner.Survived,
		"const-num return 5 → return 0":                              runner.Killed,
		"const-num return 5 → return 6":                              runner.Killed,
		"return-zero return 5 → return 0":                            runner.Killed,
		"const-num return 0 → return 1":                              runner.NotCovered,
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
