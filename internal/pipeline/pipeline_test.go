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

	entries, err := Run(context.Background(), Config{Dir: dir})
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
