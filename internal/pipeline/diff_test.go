package pipeline

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mutatest/internal/gitdiff"
	"mutatest/internal/mutant"
	"mutatest/internal/runner"
)

// calcRepo copies testdata/calc into a new git repository with one commit.
func calcRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := filepath.Join(t.TempDir(), "calc")
	if err := os.CopyFS(dir, os.DirFS(calcDir(t))); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// editLine replaces old with new in the given 1-based line of file.
func editLine(t *testing.T, file string, line int, old, new string) {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(src), "\n")
	if !strings.Contains(lines[line-1], old) {
		t.Fatalf("%s:%d = %q, lacks %q", file, line, lines[line-1], old)
	}
	lines[line-1] = strings.Replace(lines[line-1], old, new, 1)
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDiff checks -diff: only mutants on changed lines are generated, the
// others are counted.
func TestDiff(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list and go test")
	}
	dir := calcRepo(t)
	ctx := context.Background()
	list := func(diff string) ([]mutant.Mutant, int) {
		t.Helper()
		outside := -1
		ms, err := List(ctx, Config{Dir: dir, Diff: diff, OnDiff: func(n int) { outside = n }})
		if err != nil {
			t.Fatal(err)
		}
		return ms, outside
	}
	all, outside := list("")
	if outside != -1 || len(all) == 0 {
		t.Fatalf("without -diff: %d mutants, OnDiff(%d)", len(all), outside)
	}

	// Clean tree: nothing changed, every mutant is outside the diff.
	if ms, outside := list("HEAD"); len(ms) != 0 || outside != len(all) {
		t.Errorf("clean tree: %d mutants, %d outside; want 0, %d", len(ms), outside, len(all))
	}

	// Changing line 7 (return a + b) and line 31 (for i := 1; i <= n; i++)
	// keeps exactly the mutants of these lines (IDs hash the offsets, which
	// the edit shifts, so they are compared by position and change).
	editLine(t, filepath.Join(dir, "calc.go"), 7, "return a + b", "return a + b // changed")
	editLine(t, filepath.Join(dir, "calc.go"), 31, "i++ {", "i++ { // changed")
	want := make(map[string]bool)
	for _, m := range all {
		if m.Line == 7 || m.Line == 31 {
			want[diffKey(m)] = true
		}
	}
	ms, outside := list("HEAD")
	got := make(map[string]bool)
	for _, m := range ms {
		got[diffKey(m)] = true
	}
	if len(want) < 3 || !maps.Equal(got, want) || outside != len(all)-len(want) {
		t.Errorf("changed lines 7 and 31: got %v (%d outside), want %v (%d outside)", got, outside, want, len(all)-len(want))
	}

	// An unknown ref fails before the baseline.
	if _, err := List(ctx, Config{Dir: dir, Diff: "no-such-ref"}); err == nil || !strings.Contains(err.Error(), "no-such-ref") {
		t.Errorf("unknown ref: err = %v", err)
	}

	// Run tests only the changed lines and leaves the sources alone.
	before := hashTree(t, dir)
	entries, err := Run(ctx, Config{Dir: dir, Diff: "HEAD", Mutators: []string{"arith"}, PerTest: true, OnDiff: func(n int) { outside = n }})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Mutant.Line != 7 || entries[0].Status != runner.Killed {
		t.Errorf("Run -diff HEAD: entries = %+v", entries)
	}
	if after := hashTree(t, dir); !maps.Equal(before, after) {
		t.Error("source files were modified")
	}
}

// TestInDiff checks the line range of a mutant: raw source lines (a
// //line directive must not shift them) and every line of a multi-line
// replaced range.
func TestInDiff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	old := "package a\n//line other.go:100\nfunc F() {\n\tg(1,\n\t\t2)\n}\n"
	if err := os.WriteFile(file, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	src := strings.Replace(old, "\t\t2)", "\t\t3)", 1) // line 5 changed
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	changes, err := gitdiff.Load(context.Background(), dir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) mutant.Mutant {
		off := strings.Index(src, s)
		// Line is what a //line-adjusted position would report.
		return mutant.Mutant{ID: s, File: file, Offset: off, End: off + len(s), Original: s, Line: 100}
	}
	ms := []mutant.Mutant{at("g(1,\n\t\t3)"), at("g"), at("3"), at("func F")}
	kept, outside := inDiff(ms, map[string][]byte{file: []byte(src)}, changes)
	var ids []string
	for _, m := range kept {
		ids = append(ids, m.ID)
	}
	if want := []string{"g(1,\n\t\t3)", "3"}; !slices.Equal(ids, want) || outside != 2 {
		t.Errorf("kept %q, %d outside; want %q, 2", ids, outside, want)
	}
}

func diffKey(m mutant.Mutant) string {
	return fmt.Sprintf("%s:%d:%d %s %q", m.RelFile, m.Line, m.Col, m.Mutator, m.Replacement)
}

// TestDiffUntracked:a new file that is not committed yet counts as
// changed completely; it is mutated like any other file.
func TestDiffUntracked(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list and go test")
	}
	dir := calcRepo(t)
	files := map[string]string{
		"sub.go":      "package calc\n\n// Sub returns a - b.\nfunc Sub(a, b int) int {\n\treturn a - b\n}\n",
		"sub_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestSub(t *testing.T) { _ = Sub(3, 1) }\n",
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ms, err := List(context.Background(), Config{Dir: dir, Diff: "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 {
		t.Fatal("no mutants in the untracked file")
	}
	for _, m := range ms {
		if m.RelFile != "sub.go" {
			t.Errorf("mutant outside the untracked file: %s:%d %s", m.RelFile, m.Line, m.Mutator)
		}
	}
}
