package report

import (
	"encoding/json"
	"io"
)

// JSON report format (stable, for CI and other tools).
type jsonReport struct {
	Summary jsonSummary  `json:"summary"`
	Mutants []jsonMutant `json:"mutants"`
}

type jsonSummary struct {
	Total        int `json:"total"`
	Killed       int `json:"killed"`
	Survived     int `json:"survived"`
	Timeout      int `json:"timeout"`
	CompileError int `json:"compile_error"`
	NotCovered   int `json:"not_covered"`
	Skipped      int `json:"skipped"`
	NoTests      int `json:"no_tests"`
	// Cached counts the results taken from the result cache (absent: none).
	Cached int      `json:"cached,omitempty"`
	Score  *float64 `json:"score"` // percent; null if no mutant was tested
	// Diff is present only with -diff: the ref and the number of mutants
	// on unchanged lines (not in "mutants", not in the score).
	Diff *jsonDiff `json:"diff,omitempty"`
}

type jsonDiff struct {
	Ref     string `json:"ref"`
	Outside int    `json:"outside"`
}

type jsonMutant struct {
	ID          string `json:"id"`
	File        string `json:"file"`
	Line        int    `json:"line"`
	Col         int    `json:"col"`
	Mutator     string `json:"mutator"`
	Original    string `json:"original"`
	Replacement string `json:"replacement"`
	Before      string `json:"before"`
	After       string `json:"after"`
	Status      string `json:"status"`
	DurationMS  int64  `json:"duration_ms"`
	LogDir      string `json:"log_dir,omitempty"`
	// Cached: the result comes from the result cache; the mutant did not
	// run and duration_ms is that of the run that stored it.
	Cached bool `json:"cached,omitempty"`
}

// WriteJSON writes all entries and the summary as indented JSON. diff is
// nil without -diff.
func WriteJSON(w io.Writer, entries []Entry, diff *Diff) error {
	s := Summarize(entries)
	r := jsonReport{
		Summary: jsonSummary{
			Total:        s.Total,
			Killed:       s.Killed,
			Survived:     s.Survived,
			Timeout:      s.Timeout,
			CompileError: s.CompileError,
			NotCovered:   s.NotCovered,
			Skipped:      s.Skipped,
			NoTests:      s.NoTests,
			Cached:       s.Cached,
		},
		Mutants: make([]jsonMutant, len(entries)),
	}
	if score, ok := s.Score(); ok {
		r.Summary.Score = &score
	}
	if diff != nil {
		r.Summary.Diff = &jsonDiff{Ref: diff.Ref, Outside: diff.Outside}
	}
	for i, e := range entries {
		m := e.Mutant
		r.Mutants[i] = jsonMutant{
			ID:          m.ID,
			File:        m.RelFile,
			Line:        m.Line,
			Col:         m.Col,
			Mutator:     m.Mutator,
			Original:    m.Original,
			Replacement: m.Replacement,
			Before:      m.Before,
			After:       m.After,
			Status:      e.Status.String(),
			DurationMS:  e.Duration.Milliseconds(),
			LogDir:      e.LogDir,
			Cached:      e.Cached,
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}
