package report

import (
	"encoding/json"
	"io"
)

// JSON report format (stable, for CI and other tools).
type jsonReport struct {
	// GoTestFlags are the pass-through go test flags (after "--") as
	// given, so the run can be reproduced; omitted if there were none.
	GoTestFlags []string     `json:"go_test_flags,omitempty"`
	Summary     jsonSummary  `json:"summary"`
	Mutants     []jsonMutant `json:"mutants"`
}

type jsonSummary struct {
	Total        int      `json:"total"`
	Killed       int      `json:"killed"`
	Survived     int      `json:"survived"`
	Timeout      int      `json:"timeout"`
	CompileError int      `json:"compile_error"`
	NotCovered   int      `json:"not_covered"`
	Skipped      int      `json:"skipped"`
	NoTests      int      `json:"no_tests"`
	Score        *float64 `json:"score"` // percent; null if no mutant was tested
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
}

// WriteJSON writes all entries and the summary as indented JSON.
// goTestFlags are the pass-through go test flags of the run (may be nil).
func WriteJSON(w io.Writer, entries []Entry, goTestFlags []string) error {
	s := Summarize(entries)
	r := jsonReport{
		GoTestFlags: goTestFlags,
		Summary: jsonSummary{
			Total:        s.Total,
			Killed:       s.Killed,
			Survived:     s.Survived,
			Timeout:      s.Timeout,
			CompileError: s.CompileError,
			NotCovered:   s.NotCovered,
			Skipped:      s.Skipped,
			NoTests:      s.NoTests,
		},
		Mutants: make([]jsonMutant, len(entries)),
	}
	if score, ok := s.Score(); ok {
		r.Summary.Score = &score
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
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}
