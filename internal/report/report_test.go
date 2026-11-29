package report

import (
	"encoding/json"
	"slices"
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
	if strings.Contains(b.String(), "go_test_flags") {
		t.Errorf("go_test_flags without pass-through flags:\n%s", b.String())
	}

	for _, flags := range [][]string{{"-tags", "unit", "-race"}, {}} {
		b.Reset()
		if err := WriteJSON(&b, entries, flags); err != nil {
			t.Fatal(err)
		}
		var withFlags jsonReport
		if err := json.Unmarshal([]byte(b.String()), &withFlags); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(withFlags.GoTestFlags, flags) || (len(flags) == 0) == strings.Contains(b.String(), "go_test_flags") {
			t.Errorf("go_test_flags for %q:\n%s", flags, b.String())
		}
	}
}

func TestWriteText(t *testing.T) {
	entries := []Entry{entry(runner.Killed, "x < y"), entry(runner.Survived, "a < b"), entry(runner.CompileError, "p < q"), entry(runner.NoTests, "n < m")}

	var b strings.Builder
	if err := WriteText(&b, entries, false); err != nil {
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
	if err := WriteText(&b, entries, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "KILLED") {
		t.Errorf("verbose output lacks killed mutants:\n%s", b.String())
	}
}
