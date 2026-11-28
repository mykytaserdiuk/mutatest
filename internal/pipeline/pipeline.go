// Package pipeline wires discovery, the baseline run, mutant generation and
// mutant execution together. It does no flag parsing and no report printing.
package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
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

// DefaultWorkers is the number of mutants tested in parallel by default.
func DefaultWorkers() int {
	return max(1, runtime.GOMAXPROCS(0)/2)
}

// Config describes one mutation testing run.
type Config struct {
	Dir           string   // directory inside the module to test
	Patterns      []string // package patterns (default ./...)
	Run, Skip     string   // like go test -run / -skip
	Tags          string   // build tags
	Mutators      []string // mutator IDs (empty: all)
	TimeoutFactor float64  // per-mutant timeout = baseline duration × factor
	Workers       int      // mutants tested in parallel (<= 0: DefaultWorkers)
	Keep          bool     // keep temporary files

	Logf func(format string, args ...any) // progress messages; may be nil
	// OnResult is called after each mutant, in completion order, never
	// concurrently; done counts the finished mutants. May be nil.
	OnResult func(done, total int, e report.Entry)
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

// Run tests every mutant and returns one entry per mutant, in mutant order.
// If a mutant cannot be run or ctx is cancelled, the entries finished so far
// are returned together with the error.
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
	workers := cfg.Workers
	if workers <= 0 {
		workers = DefaultWorkers()
	}
	timeout := max(time.Duration(float64(s.base.Duration)*factor), minTimeout)
	rc := runner.Config{Dir: s.dir, Tags: cfg.Tags, Run: cfg.Run, Skip: cfg.Skip, Timeout: timeout}
	cfg.logf("testing %d mutants with %d workers (timeout %s each)…", len(s.mutants), workers, timeout.Round(time.Second))

	return s.runAll(ctx, rc, workers)
}

// session is the state prepared before any mutant runs.
type session struct {
	cfg     Config
	dir     string
	res     *discover.Result
	ws      *overlay.Workspace
	base    *coverage.Baseline
	mutants []mutant.Mutant
	sources map[string][]byte // original file contents; read-only after open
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

	// Read every file once up front so workers only read the map.
	for _, m := range s.mutants {
		if _, ok := s.sources[m.File]; ok {
			continue
		}
		src, err := os.ReadFile(m.File)
		if err != nil {
			return nil, fmt.Errorf("pipeline: %w", err)
		}
		s.sources[m.File] = src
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

// runAll tests the mutants with a pool of workers. The first error cancels
// the remaining work.
func (s *session) runAll(parent context.Context, rc runner.Config, workers int) ([]report.Entry, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	total := len(s.mutants)
	results := make([]report.Entry, total)
	finished := make([]bool, total)
	var (
		mu       sync.Mutex
		firstErr error
		done     int
	)

	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(workers, max(total, 1)) {
		wg.Go(func() {
			for i := range jobs {
				e, err := s.test(ctx, rc, s.mutants[i])
				mu.Lock()
				if err != nil {
					if firstErr == nil {
						firstErr = err
						cancel()
					}
				} else {
					results[i], finished[i] = e, true
					done++
					if s.cfg.OnResult != nil {
						s.cfg.OnResult(done, total, e)
					}
				}
				mu.Unlock()
			}
		})
	}

feed:
	for i := range total {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	entries := make([]report.Entry, 0, total)
	for i, ok := range finished {
		if ok {
			entries = append(entries, results[i])
		}
	}
	if firstErr != nil {
		return entries, firstErr
	}
	return entries, parent.Err()
}

func (s *session) test(ctx context.Context, rc runner.Config, m mutant.Mutant) (report.Entry, error) {
	e := report.Entry{Mutant: m}
	switch {
	case m.Ignored:
		e.Status = runner.Skipped
		return e, nil
	case !m.Covered:
		e.Status = runner.NotCovered
		return e, nil
	}
	pkgs := s.res.Affected(m.Pkg)
	if len(pkgs) == 0 {
		e.Status = runner.Skipped
		return e, nil
	}

	mutated, err := m.Apply(s.sources[m.File])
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
