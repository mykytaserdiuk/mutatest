package report

import (
	"encoding/json"
	"strings"
	"testing"

	"mutatest/internal/mutant"
	"mutatest/internal/runner"
)

func entry(status runner.Status, before string) Entry {
	return Entry{
		Status: status,
		Mutant: mutant.Mutant{RelFile: "calc.go", Line: 3, Col: 9, Mutator: "relational", Before: before, After: before + "="},
	}
}

func TestSummaryAndScore(t *testing.T) {
	entries := []Entry{
		entry(runner.Killed, "a"),
		entry(runner.Timeout, "b"),
		entry(runner.Survived, "c"),
		entry(runner.Survived, "d"),
		entry(runner.CompileError, "e"),
		entry(runner.NotCovered, "f"),
		entry(runner.Skipped, "g"),
		entry(runner.NoTests, "h"),
	}
	s := Summarize(entries)
	want := Summary{Total: 8, Killed: 1, Survived: 2, Timeout: 1, CompileError: 1, NotCovered: 1, Skipped: 1, NoTests: 1}
	if s != want {
		t.Errorf("Summarize = %+v, want %+v", s, want)
	}
	if score, ok := s.Score(); !ok || score != 50 {
		t.Errorf("Score = %v, %v; want 50, true", score, ok)
	}
	if _, ok := (Summary{NotCovered: 3}).Score(); ok {
		t.Error("Score of nothing tested should not be ok")
	}
	if _, ok := (Summary{NoTests: 3}).Score(); ok {
		t.Error("NO_TESTS mutants must not count towards the score")
	}
}

func TestWriteJSON(t *testing.T) {
	entries := []Entry{entry(runner.Killed, "a"), entry(runner.Survived, "a && b"), entry(runner.NoTests, "c")}
	var b strings.Builder
	if err := WriteJSON(&b, entries, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), `"diff"`) {
		t.Errorf("report without -diff has a diff field:\n%s", b.String())
	}
	var got jsonReport
	if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, b.String())
	}
	if got.Summary.Total != 3 || got.Summary.NoTests != 1 || got.Summary.Score == nil || *got.Summary.Score != 50 {
		t.Errorf("summary = %+v", got.Summary)
	}
	if len(got.Mutants) != 3 || got.Mutants[1].Status != "SURVIVED" || got.Mutants[1].Before != "a && b" || got.Mutants[2].Status != "NO_TESTS" {
		t.Errorf("mutants = %+v", got.Mutants)
	}

	b.Reset()
	if err := WriteJSON(&b, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"score": null`) || !strings.Contains(b.String(), `"no_tests": 0`) {
		t.Errorf("empty report should have a null score:\n%s", b.String())
	}
}

// -diff: the mutants outside the diff are counted in summary.diff, but are
// neither listed nor part of total or score.
func TestWriteJSONDiff(t *testing.T) {
	tests := []struct {
		name    string
		entries []Entry
		diff    Diff
		total   int
		score   *float64
	}{
		{"nothing changed", nil, Diff{Ref: "HEAD", Outside: 17}, 0, nil},
		{"some changed", []Entry{entry(runner.Killed, "a"), entry(runner.Survived, "b")}, Diff{Ref: "origin/master", Outside: 5}, 2, ptr(50.0)},
		{"all changed", []Entry{entry(runner.Killed, "a")}, Diff{Ref: "v1.0", Outside: 0}, 1, ptr(100.0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b strings.Builder
			if err := WriteJSON(&b, tt.entries, &tt.diff); err != nil {
				t.Fatal(err)
			}
			var got jsonReport
			if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
				t.Fatal(err)
			}
			s := got.Summary
			if s.Diff == nil || s.Diff.Ref != tt.diff.Ref || s.Diff.Outside != tt.diff.Outside {
				t.Errorf("diff = %+v, want %+v", s.Diff, tt.diff)
			}
			if s.Total != tt.total || len(got.Mutants) != tt.total {
				t.Errorf("total = %d, mutants = %d, want %d", s.Total, len(got.Mutants), tt.total)
			}
			if (s.Score == nil) != (tt.score == nil) || (s.Score != nil && *s.Score != *tt.score) {
				t.Errorf("score = %v, want %v", s.Score, tt.score)
			}
			if tt.diff.Outside == 0 && !strings.Contains(b.String(), `"outside": 0`) {
				t.Errorf("outside 0 must be written:\n%s", b.String())
			}
		})
	}
}

func ptr(f float64) *float64 { return &f }

func TestWriteTextDiff(t *testing.T) {
	var b strings.Builder
	if err := WriteText(&b, nil, false, &Diff{Ref: "HEAD", Outside: 12}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"Mutants: 0 ", "Outside the diff to HEAD: 12 (not run, not in the score)", "Mutation score: n/a"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	b.Reset()
	if err := WriteText(&b, []Entry{entry(runner.Killed, "a")}, false, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "Outside the diff") {
		t.Errorf("output without -diff mentions the diff:\n%s", b.String())
	}
}

func TestWriteText(t *testing.T) {
	entries := []Entry{entry(runner.Killed, "x < y"), entry(runner.Survived, "a < b"), entry(runner.CompileError, "p < q"), entry(runner.NoTests, "n < m")}

	var b strings.Builder
	if err := WriteText(&b, entries, false, nil); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"SURVIVED", "calc.go:3:9", "a < b  →  a < b=", "COMPILE_ERROR", "p < q  →  p < q=", "compile error: 1", "NO_TESTS", "n < m  →  n < m=", "no tests: 1", "Mutation score: 50.0 %"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "KILLED") {
		t.Errorf("non-verbose output lists killed mutants:\n%s", out)
	}

	b.Reset()
	if err := WriteText(&b, entries, true, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "KILLED") {
		t.Errorf("verbose output lacks killed mutants:\n%s", b.String())
	}
}

func TestCachedEntries(t *testing.T) {
	hit := entry(runner.Survived, "a < b")
	hit.Cached = true
	entries := []Entry{entry(runner.Killed, "x < y"), hit}

	if got := Summarize(entries).Cached; got != 1 {
		t.Errorf("Summary.Cached = %d, want 1", got)
	}
	var b strings.Builder
	if err := WriteText(&b, entries, false, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "From the result cache: 1 ") {
		t.Errorf("text report lacks the cache line:\n%s", b.String())
	}
	b.Reset()
	if err := WriteText(&b, entries[:1], false, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "result cache") {
		t.Errorf("report without cached results mentions the cache:\n%s", b.String())
	}

	b.Reset()
	if err := WriteJSON(&b, entries, nil); err != nil {
		t.Fatal(err)
	}
	var r struct {
		Summary struct {
			Cached *int `json:"cached"`
		} `json:"summary"`
		Mutants []struct {
			Cached *bool `json:"cached"`
		} `json:"mutants"`
	}
	if err := json.Unmarshal([]byte(b.String()), &r); err != nil {
		t.Fatal(err)
	}
	if r.Summary.Cached == nil || *r.Summary.Cached != 1 {
		t.Errorf("summary.cached = %v, want 1", r.Summary.Cached)
	}
	if r.Mutants[0].Cached != nil || r.Mutants[1].Cached == nil || !*r.Mutants[1].Cached {
		t.Errorf("mutants[].cached = %v, %v; want absent, true", r.Mutants[0].Cached, r.Mutants[1].Cached)
	}
	b.Reset()
	if err := WriteJSON(&b, entries[:1], nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "cached") {
		t.Errorf("JSON without cached results has a cached field:\n%s", b.String())
	}
}
