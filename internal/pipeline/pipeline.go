// Package pipeline wires discovery, the baseline run, mutant generation and
// mutant execution together. It does no flag parsing and no report printing.
package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"mutatest/internal/coverage"
	"mutatest/internal/discover"
	"mutatest/internal/mutant"
	"mutatest/internal/mutator"
	"mutatest/internal/overlay"
	"mutatest/internal/report"
	"mutatest/internal/runner"
)

const (
	defaultTimeoutFactor = 5
	minTimeout           = 10 * time.Second
)

// Config describes one mutation testing run.
type Config struct {
	Dir           string   // directory inside the module to test
	Patterns      []string // package patterns (default ./...)
	Run, Skip     string   // like go test -run / -skip
	Tags          string   // build tags
	Mutators      []string // mutator IDs (empty: all)
	TimeoutFactor float64  // per-mutant timeout = baseline duration × factor
	Keep          bool     // keep temporary files

	Logf     func(format string, args ...any)   // progress messages; may be nil
	OnResult func(i, total int, e report.Entry) // called after each mutant; may be nil
}

func (c Config) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}

// List prepares everything (discovery, baseline, generation) and returns
// the mutants without testing them.
func List(ctx context.Context, cfg Config) ([]mutant.Mutant, error) {
	s, err := open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer s.close()
	return s.mutants, nil
}

// Run tests every mutant and returns one entry per mutant. If ctx is
// cancelled, the entries collected so far are returned with the error.
func Run(ctx context.Context, cfg Config) ([]report.Entry, error) {
	s, err := open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer s.close()

	factor := cfg.TimeoutFactor
	if factor <= 0 {
		factor = defaultTimeoutFactor
	}
	timeout := max(time.Duration(float64(s.base.Duration)*factor), minTimeout)
	rc := runner.Config{Dir: s.dir, Tags: cfg.Tags, Run: cfg.Run, Skip: cfg.Skip, Timeout: timeout}
	cfg.logf("testing %d mutants (timeout %s each)…", len(s.mutants), timeout.Round(time.Second))

	entries := make([]report.Entry, 0, len(s.mutants))
	for i, m := range s.mutants {
		e, err := s.test(ctx, rc, m)
		if err != nil {
			return entries, err
		}
		entries = append(entries, e)
		if cfg.OnResult != nil {
			cfg.OnResult(i+1, len(s.mutants), e)
		}
	}
	return entries, nil
}

// session is the state prepared before any mutant runs.
type session struct {
	cfg     Config
	dir     string
	res     *discover.Result
	ws      *overlay.Workspace
	base    *coverage.Baseline
	mutants []mutant.Mutant
	sources map[string][]byte // original file contents, read once
}

func open(ctx context.Context, cfg Config) (_ *session, err error) {
	dir, err := filepath.Abs(cfg.Dir)
	if err != nil {
		return nil, err
	}
	patterns := cfg.Patterns
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	mutators, err := mutator.Select(cfg.Mutators)
	if err != nil {
		return nil, err
	}

	cfg.logf("discovering packages…")
	res, err := discover.Load(ctx, dir, cfg.Tags, patterns)
	if err != nil {
		return nil, err
	}

	ws, err := overlay.NewWorkspace(cfg.Keep)
	if err != nil {
		return nil, err
	}
	s := &session{cfg: cfg, dir: dir, res: res, ws: ws, sources: make(map[string][]byte)}
	defer func() {
		if err != nil {
			s.close()
		}
	}()

	cfg.logf("running baseline tests…")
	s.base, err = coverage.RunBaseline(ctx, coverage.BaselineConfig{
		Dir:      dir,
		Tags:     cfg.Tags,
		Run:      cfg.Run,
		Skip:     cfg.Skip,
		CoverPkg: res.ModulePath + "/...",
		Patterns: patterns,
		TmpDir:   ws.Dir(),
	})
	if err != nil {
		return nil, err
	}

	s.mutants, err = mutant.Generate(res, mutant.Options{
		Mutators: mutators,
		Coverage: s.base.Profile,
		Warnf:    func(format string, args ...any) { cfg.logf("warning: "+format, args...) },
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *session) close() {
	if s.cfg.Keep {
		s.cfg.logf("kept temporary files in %s", s.ws.Dir())
		return
	}
	if err := s.ws.Close(); err != nil {
		s.cfg.logf("warning: %v", err)
	}
}

func (s *session) test(ctx context.Context, rc runner.Config, m mutant.Mutant) (report.Entry, error) {
	e := report.Entry{Mutant: m}
	if !m.Covered {
		e.Status = runner.NotCovered
		return e, nil
	}
	pkgs := s.res.Affected(m.Pkg)
	if len(pkgs) == 0 {
		e.Status = runner.Skipped
		return e, nil
	}

	src, ok := s.sources[m.File]
	if !ok {
		var err error
		if src, err = os.ReadFile(m.File); err != nil {
			return e, fmt.Errorf("pipeline: %w", err)
		}
		s.sources[m.File] = src
	}
	mutated, err := m.Apply(src)
	if err != nil {
		return e, err
	}
	overlayPath, err := s.ws.Prepare(m.ID, m.File, mutated)
	if err != nil {
		return e, err
	}
	defer func() { _ = s.ws.Remove(m.ID) }()

	out, err := runner.Run(ctx, rc, overlayPath, pkgs)
	if err != nil {
		return e, err
	}
	e.Status, e.Duration = out.Status, out.Duration
	return e, nil
}
