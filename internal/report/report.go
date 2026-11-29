// Package report summarizes mutant outcomes.
package report

import (
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"mutatest/internal/mutant"
	"mutatest/internal/runner"
)

// Entry is the outcome for one mutant.
type Entry struct {
	Mutant   mutant.Mutant
	Status   runner.Status
	Duration time.Duration
	LogDir   string // directory with the test logs of this mutant (-log-out)
	// Cached: the result comes from the incremental result cache; the
	// mutant did not run in this run and Duration is that of the run that
	// stored it.
	Cached bool
}

// Summary counts entries per status.
type Summary struct {
	Total, Killed, Survived, Timeout, CompileError, NotCovered, Skipped, NoTests int
	// Cached counts the results taken from the result cache (any status).
	Cached int
}

// Summarize counts the entries per status.
func Summarize(entries []Entry) Summary {
	s := Summary{Total: len(entries)}
	for _, e := range entries {
		if e.Cached {
			s.Cached++
		}
		switch e.Status {
		case runner.Killed:
			s.Killed++
		case runner.Survived:
			s.Survived++
		case runner.Timeout:
			s.Timeout++
		case runner.CompileError:
			s.CompileError++
		case runner.NotCovered:
			s.NotCovered++
		case runner.Skipped:
			s.Skipped++
		case runner.NoTests:
			s.NoTests++
		}
	}
	return s
}

// Score returns the mutation score in percent: detected (killed or timed
// out) mutants over all mutants that ran and built. ok is false if no
// mutant counts towards the score.
func (s Summary) Score() (score float64, ok bool) {
	detected := s.Killed + s.Timeout
	total := detected + s.Survived
	if total == 0 {
		return 0, false
	}
	return 100 * float64(detected) / float64(total), true
}

// Diff describes a run restricted to the lines changed relative to a git
// ref (-diff). Outside counts the mutants on unchanged lines: they were
// dropped before running and are in neither the entries nor the score.
type Diff struct {
	Ref     string
	Outside int
}

// WriteText writes a human-readable report. Surviving mutants, compile
// errors and mutants no test ran against are always listed; all other
// mutants only when verbose is set. diff is nil without -diff.
func WriteText(w io.Writer, entries []Entry, verbose bool, diff *Diff) error {
	tw := newTable(w)
	for _, e := range entries {
		// Survivors are test gaps; a compile error is a mutatest bug (every
		// mutant should build), so it must not go unnoticed either.
		// NO_TESTS points to a -run/-skip that selects no test.
		if !verbose && e.Status != runner.Survived && e.Status != runner.CompileError && e.Status != runner.NoTests {
			continue
		}
		m := e.Mutant
		fmt.Fprintf(tw, "%s\t%s:%d:%d\t%s\t%s  →  %s\n",
			e.Status, m.RelFile, m.Line, m.Col, m.Mutator, m.Before, m.After)
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	s := Summarize(entries)
	if _, err := fmt.Fprintf(w, "\nMutants: %d  killed: %d  survived: %d  timeout: %d  compile error: %d  not covered: %d  skipped: %d  no tests: %d\n",
		s.Total, s.Killed, s.Survived, s.Timeout, s.CompileError, s.NotCovered, s.Skipped, s.NoTests); err != nil {
		return err
	}
	if s.Cached > 0 {
		if _, err := fmt.Fprintf(w, "From the result cache: %d (not run again; -no-cache runs every mutant)\n", s.Cached); err != nil {
			return err
		}
	}
	if diff != nil {
		if _, err := fmt.Fprintf(w, "Outside the diff to %s: %d (not run, not in the score)\n", diff.Ref, diff.Outside); err != nil {
			return err
		}
	}
	if score, ok := s.Score(); ok {
		_, err := fmt.Fprintf(w, "Mutation score: %.1f %%\n", score)
		return err
	}
	_, err := fmt.Fprintln(w, "Mutation score: n/a (no mutant was tested)")
	return err
}

// WriteMutants lists mutants without results (used by -dry-run).
func WriteMutants(w io.Writer, mutants []mutant.Mutant) error {
	tw := newTable(w)
	for _, m := range mutants {
		cov := "covered"
		if !m.Covered {
			cov = "not covered"
		}
		fmt.Fprintf(tw, "%s\t%s:%d:%d\t%s\t%s  →  %s\t(%s)\n",
			m.ID, m.RelFile, m.Line, m.Col, m.Mutator, m.Before, m.After, cov)
	}
	return tw.Flush()
}

func newTable(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
}
