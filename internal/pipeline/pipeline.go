// Package pipeline wires discovery, the baseline run, mutant generation and
// mutant execution together. It does no flag parsing and no report printing.
package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"mutatest/internal/coverage"
	"mutatest/internal/discover"
	"mutatest/internal/gitdiff"
	"mutatest/internal/gotest"
	"mutatest/internal/mutant"
	"mutatest/internal/mutator"
	"mutatest/internal/overlay"
	"mutatest/internal/report"
	"mutatest/internal/runner"
	"mutatest/internal/schema"
	"mutatest/internal/testlog"
)

const (
	defaultTimeoutFactor = 5
	minTestTimeout       = 5 * time.Second  // lower bound of the automatic test timeout
	minBuildAllowance    = 10 * time.Second // extra time for building a mutant
)

// DefaultWorkers is the number of mutants tested in parallel by default.
func DefaultWorkers() int {
	return max(1, runtime.GOMAXPROCS(0)/2)
}

// Config describes one mutation testing run.
type Config struct {
	Dir           string        // directory inside the module to test
	Patterns      []string      // package patterns (default ./...)
	Run, Skip     string        // like go test -run / -skip
	Tags          string        // build tags
	Mutators      []string      // mutator IDs (empty: all)
	TimeoutFactor float64       // automatic test timeout = factor × test time of the affected packages
	Timeout       time.Duration // fixed per-mutant test timeout; overrides TimeoutFactor
	BaseTimeout   time.Duration // go test -timeout for the baseline (0: 10m)
	Workers       int           // mutants tested in parallel (<= 0: DefaultWorkers)
	Keep          bool          // keep temporary files
	LogDir        string        // if set, write every test log there (see package testlog)
	Uncovered     bool          // also generate mutants in code the tests never execute (NOT_COVERED)
	// PerTest records the coverage of every single test before the mutants
	// run and runs each mutant only with the tests that execute it.
	PerTest bool
	// SkipCalls is the regexp of calls remove-call leaves alone (see
	// mutator.RemoveCall.Skip). nil: mutator.DefaultSkipCalls; "": none.
	SkipCalls *string
	// Schemata compiles one schema per package with all its switchable
	// mutants and activates one mutant per run through an environment
	// variable instead of building every mutant (see package schema).
	Schemata bool
	// Diff keeps only the mutants on lines changed relative to this git
	// ref (`git diff <ref>` of the working tree, plus untracked files);
	// "" mutates everything. The others are dropped before any mutant
	// runs and only counted (OnDiff).
	Diff string
	// OnDiff is called once with the number of mutants Diff dropped,
	// before List/Run return them. May be nil.
	OnDiff func(outside int)
	// CacheDir is the root of the incremental result cache (see package
	// cache and DECISIONS.md): mutants whose inputs did not change since a
	// previous run reuse its result instead of running. "": no cache.
	CacheDir string
	// Outputs are files and directories the run itself writes (reports),
	// left out of the cache key like LogDir.
	Outputs []string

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
	var rc0 *resultCache
	if cfg.CacheDir != "" {
		dir, err := filepath.Abs(cfg.Dir)
		if err != nil {
			return nil, err
		}
		// The inputs are hashed before the baseline builds anything.
		rc0 = openCache(ctx, cfg, dir)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	s, err := open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer s.close()
	if rc0 != nil {
		s.cache = rc0
		s.lookupCache()
	}

	workers := cfg.Workers
	if workers <= 0 {
		workers = DefaultWorkers()
	}
	if cfg.PerTest {
		if err := s.perTestCoverage(ctx, workers); err != nil {
			return nil, err
		}
	}
	rc := runner.Config{Dir: s.dir, Tags: cfg.Tags, Run: cfg.Run, Skip: cfg.Skip, Env: s.ws.Env()}
	if cfg.Schemata {
		if err := s.prepareSchemata(ctx, rc); err != nil {
			return nil, err
		}
	}
	cfg.logf("testing %d mutants with %d workers (%s)…", len(s.mutants), workers, s.timeouts)
	var pkgSets [][]string
	for _, m := range s.mutants {
		if _, hit := s.cached(m); !hit {
			pkgSets = append(pkgSets, s.res.Affected(m.Pkg))
		}
	}
	if worst := s.timeouts.slowest(pkgSets); worst > slowSuiteHint {
		cfg.logf("note: slow suite, a mutant that hangs may run up to %s before it times out; consider a fixed -timeout", worst.Round(time.Second))
	}

	start := time.Now()
	entries, err := s.runAll(ctx, rc, workers)
	if err == nil {
		end := time.Now()
		var sum time.Duration
		n := 0
		for _, e := range entries {
			if !e.Cached {
				sum += e.Duration
				n++
			}
		}
		// Sub of two time.Now values uses the monotonic clock, which (like
		// every duration_ms) does not advance while the computer sleeps;
		// Round(0) strips it and compares wall-clock times (B28).
		msg := runSummary(n, workers, end.Sub(start), end.Round(0).Sub(start.Round(0)), sum)
		if hits := len(entries) - n; hits > 0 {
			msg += fmt.Sprintf("; %d results from the cache", hits)
		}
		cfg.logf("%s", msg)
	}
	// Also after an interrupted run: the finished results stay valid.
	s.storeCache(entries)
	return entries, err
}

// runSummary describes the mutant phase: its run time, the sum of the
// mutant run times and, if the wall clock advanced much more than the run's
// monotonic clock, that the computer was probably asleep (B28).
func runSummary(n, workers int, mono, wall, sum time.Duration) string {
	msg := fmt.Sprintf("tested %d mutants in %s (sum of mutant run times %s, %d workers)",
		n, mono.Round(time.Second), sum.Round(time.Second), workers)
	if gap := wall - mono; gap > max(time.Minute, mono/10) {
		msg += fmt.Sprintf("; the wall clock advanced %s: the computer was probably asleep for about %s, which no run time counts",
			wall.Round(time.Second), gap.Round(time.Second))
	}
	return msg
}

// timeoutPolicy computes the limits of each mutant run.
type timeoutPolicy struct {
	fixed    time.Duration                       // -timeout; 0 means automatic
	factor   float64                             // automatic: factor × test time
	pkgTime  map[string]time.Duration            // test time per package from the baseline
	testTime map[string]map[string]time.Duration // time of each top-level test per package from the baseline
	build    time.Duration                       // allowance for building a mutant
}

// slowSuiteHint is the automatic per-mutant test timeout above which the
// run suggests a fixed -timeout (B27).
const slowSuiteHint = 5 * time.Minute

func newTimeoutPolicy(cfg Config, base *coverage.Baseline) timeoutPolicy {
	factor := cfg.TimeoutFactor
	if factor <= 0 {
		factor = defaultTimeoutFactor
	}
	var slowest time.Duration
	for _, d := range base.PackageTimes {
		slowest = max(slowest, d)
	}
	// The baseline wall time minus the slowest package roughly is build time.
	return timeoutPolicy{
		fixed:    cfg.Timeout,
		factor:   factor,
		pkgTime:  base.PackageTimes,
		testTime: gotest.TestTimes(base.Events),
		build:    max(base.Duration-slowest, minBuildAllowance),
	}
}

// limit returns the limits for a mutant whose tests run in pkgs. tests are
// the top-level tests selected by per-test coverage (nil: all tests of
// pkgs); then the automatic limit is based on their baseline time only.
func (p timeoutPolicy) limit(pkgs, tests []string) runner.Limit {
	test := p.fixed
	if test <= 0 {
		var sum time.Duration
		for _, pkg := range pkgs {
			sum += p.testRunTime(pkg, tests)
		}
		test = max(time.Duration(float64(sum)*p.factor), minTestTimeout)
	}
	return runner.Limit{Test: test, Kill: test + p.build}
}

// testRunTime estimates how long running tests (nil: all) of pkg takes:
// the package's time outside its top-level tests (TestMain, init) plus the
// baseline time of the selected tests, never more than the whole package.
func (p timeoutPolicy) testRunTime(pkg string, tests []string) time.Duration {
	total := p.pkgTime[pkg]
	times := p.testTime[pkg]
	if tests == nil || len(times) == 0 {
		return total
	}
	var all, selected time.Duration
	for _, d := range times {
		all += d
	}
	for _, name := range tests {
		selected += times[name]
	}
	overhead := max(total-all, 0) // all > total with parallel tests
	return min(overhead+selected, total)
}

// slowest returns the largest automatic test limit a mutant affecting one
// of pkgSets may get (0 with a fixed -timeout).
func (p timeoutPolicy) slowest(pkgSets [][]string) time.Duration {
	if p.fixed > 0 {
		return 0
	}
	var worst time.Duration
	for _, pkgs := range pkgSets {
		worst = max(worst, p.limit(pkgs, nil).Test)
	}
	return worst
}

func (p timeoutPolicy) String() string {
	if p.fixed > 0 {
		return fmt.Sprintf("timeout %s per mutant", p.fixed)
	}
	return fmt.Sprintf("timeout %g× test time of the selected tests, at least %s", p.factor, minTestTimeout)
}

// session is the state prepared before any mutant runs.
type session struct {
	cfg      Config
	dir      string
	res      *discover.Result
	ws       *overlay.Workspace
	base     *coverage.Baseline
	timeouts timeoutPolicy
	logDir   string // absolute; empty if logs are not written
	mutants  []mutant.Mutant
	sources  map[string][]byte // original file contents; read-only after open
	perTest  *coverage.PerTest // per-test coverage; nil: every mutant runs all tests of its packages
	schema   *schemata         // nil: every mutant runs with its own overlay
	cache    *resultCache      // nil: no result cache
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
	if cfg.SkipCalls != nil {
		var re *regexp.Regexp
		if *cfg.SkipCalls != "" {
			if re, err = regexp.Compile(*cfg.SkipCalls); err != nil {
				return nil, fmt.Errorf("skip-calls: %w", err)
			}
		}
		mutators = mutator.WithSkipCalls(mutators, re)
	}
	var logDir string
	if cfg.LogDir != "" {
		if logDir, err = filepath.Abs(cfg.LogDir); err != nil {
			return nil, err
		}
		if err := testlog.Prepare(logDir); err != nil {
			return nil, err
		}
	}

	// -diff is checked first: a wrong ref must not cost a baseline run.
	var changes *gitdiff.Changes
	if cfg.Diff != "" {
		if changes, err = gitdiff.Load(ctx, dir, cfg.Diff); err != nil {
			return nil, err
		}
		cfg.logf("-diff %s: %d changed or untracked files in the repository", cfg.Diff, changes.Files())
	}

	// The workspace exists before the first go command that builds: its
	// GOTMPDIR takes the go-build* directories of go commands killed by
	// SIGINT (B34).
	ws, err := overlay.NewWorkspace(cfg.Keep)
	if err != nil {
		return nil, err
	}
	s := &session{cfg: cfg, dir: dir, ws: ws, logDir: logDir, sources: make(map[string][]byte)}
	defer func() {
		if err != nil {
			s.close()
		}
	}()

	cfg.logf("discovering packages…")
	res, err := discover.LoadEnv(ctx, dir, cfg.Tags, patterns, ws.Env())
	if err != nil {
		return nil, err
	}
	s.res = res
	if w := toolchainWarning(goToolchain(ctx, dir), res.GoVersion, runtime.Version()); w != "" {
		cfg.logf("warning: %s", w)
	}

	cfg.logf("running baseline tests…")
	baseCfg := coverage.BaselineConfig{
		Dir:      dir,
		Tags:     cfg.Tags,
		Run:      cfg.Run,
		Skip:     cfg.Skip,
		CoverPkg: res.ModulePath + "/...",
		Patterns: patterns,
		TmpDir:   ws.Dir(),
		Timeout:  cfg.BaseTimeout,
		Env:      ws.Env(),
	}
	s.base, err = coverage.RunBaseline(ctx, baseCfg)
	var baseErr *coverage.BaselineError
	switch {
	case errors.As(err, &baseErr):
		if logDir != "" {
			baseErr.LogDir = filepath.Join(logDir, "baseline")
			if werr := testlog.Write(baseErr.LogDir, baseErr.Events); werr != nil {
				cfg.logf("warning: %v", werr)
			}
		}
		return nil, err
	case err != nil:
		return nil, err
	}
	if logDir != "" {
		if err := testlog.Write(filepath.Join(logDir, "baseline"), s.base.Events); err != nil {
			return nil, err
		}
	}
	executed, err := s.initOnly(ctx, baseCfg, s.base.Profile, "init")
	if err != nil {
		return nil, err
	}
	tested, err := s.testedCoverage(ctx, baseCfg)
	if err != nil {
		return nil, err
	}
	s.timeouts = newTimeoutPolicy(cfg, s.base)

	s.mutants, err = mutant.Generate(res, mutant.Options{
		Mutators:  mutators,
		Coverage:  executed,
		Tested:    tested,
		Uncovered: cfg.Uncovered,
		Warnf:     func(format string, args ...any) { cfg.logf("warning: "+format, args...) },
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
	if changes != nil {
		var outside int
		s.mutants, outside = inDiff(s.mutants, s.sources, changes)
		cfg.logf("-diff %s: %d mutants on changed lines, %d outside the diff (not run, not in the score)", cfg.Diff, len(s.mutants), outside)
		if cfg.OnDiff != nil {
			cfg.OnDiff(outside)
		}
	}
	return s, nil
}

// inDiff keeps the mutants whose replaced range touches a changed line and
// returns them with the number of dropped ones. Lines are counted in the
// raw source (srcs), so //line directives do not shift them.
func inDiff(mutants []mutant.Mutant, srcs map[string][]byte, c *gitdiff.Changes) ([]mutant.Mutant, int) {
	var kept []mutant.Mutant
	for _, m := range mutants {
		src := srcs[m.File]
		from := 1 + bytes.Count(src[:min(m.Offset, len(src))], []byte("\n"))
		to := from + strings.Count(m.Original, "\n")
		if c.Contains(m.File, from, to) {
			kept = append(kept, m)
		}
	}
	return kept, len(mutants) - len(kept)
}

// initOnly removes from prof (a profile of the test binaries of baseCfg)
// the code that only package initialization executes — init(), package
// variable initializers, TestMain setup (B16): the same binaries run once
// more with -run '^$', and a block stays only if the tests executed it more
// often than that (coverage.Profile.Beyond). Such code gets no mutants, as
// if no test executed it (NOT_COVERED with -uncovered). If that run fails,
// prof is returned unchanged with a warning.
func (s *session) initOnly(ctx context.Context, baseCfg coverage.BaselineConfig, prof *coverage.Profile, sub string) (*coverage.Profile, error) {
	dir := filepath.Join(baseCfg.TmpDir, sub)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, fmt.Errorf("pipeline: %w", err)
	}
	cfg := baseCfg
	cfg.TmpDir, cfg.Run, cfg.Skip = dir, "^$", ""
	if sub == "init" {
		s.cfg.logf("running the test binaries without tests (code run only from init() gets no mutants)…")
	}
	b, err := coverage.RunBaseline(ctx, cfg)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		s.cfg.logf("warning: the test binaries fail without running a test (%s); code run only from init() is mutated too", firstLine(err.Error()))
		return prof, nil
	}
	return prof.Beyond(b.Profile), nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// testedCoverage handles test binaries that ran no test in the baseline
// (-run/-skip match none of their tests, every test skips, ...). Code that
// only such a binary executes is covered, but a passing run proves nothing
// about it. If some test binaries ran a test and others did not, the tests
// of the former are run again with coverage (and once more without tests,
// see initOnly) to learn which code a running test can see; mutants outside
// it end as NO_TESTS instead of SURVIVED. nil means every mutant may
// survive (no binary without tests, or none with: then the runner reports
// NO_TESTS itself).
func (s *session) testedCoverage(ctx context.Context, baseCfg coverage.BaselineConfig) (*coverage.Profile, error) {
	ran := gotest.TestedPackages(s.base.Events)
	inRun := make(map[string]bool) // packages go test reported on
	for _, ev := range s.base.Events {
		if ev.Test == "" && ev.Package != "" {
			inRun[ev.Package] = true
		}
	}
	var withTests, without []string
	for _, p := range s.res.TestPackages() {
		switch {
		case !inRun[p]:
		case ran[p]:
			withTests = append(withTests, p)
		default:
			without = append(without, p)
		}
	}
	switch {
	case len(withTests) == 0:
		s.cfg.logf("warning: the baseline ran no test (check -run/-skip, t.Skip and TestMain without m.Run); no mutant can be SURVIVED")
		return nil, nil
	case len(without) == 0:
		return nil, nil
	}
	s.cfg.logf("warning: no test ran in %s; code executed only there is NO_TESTS, not SURVIVED", strings.Join(without, ", "))
	s.cfg.logf("running baseline coverage of the packages with tests…")
	dir := filepath.Join(baseCfg.TmpDir, "tested")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, fmt.Errorf("pipeline: %w", err)
	}
	cfg := baseCfg
	cfg.TmpDir, cfg.Patterns = dir, withTests
	b, err := coverage.RunBaseline(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("pipeline: baseline of the packages with tests: %w", err)
	}
	// Code these binaries only run from init() was not seen by their tests.
	cfg.TmpDir = baseCfg.TmpDir
	return s.initOnly(ctx, cfg, b.Profile, "tested-init")
}

// perTestCoverage records the coverage of every top-level test of the test
// packages that some runnable mutant affects (see coverage.RunPerTest).
// Packages where it fails keep running all their tests.
func (s *session) perTestCoverage(ctx context.Context, workers int) error {
	needed := make(map[string]bool)
	for _, m := range s.mutants {
		if _, hit := s.cached(m); m.Covered && !m.Ignored && !hit {
			for _, p := range s.res.Affected(m.Pkg) {
				needed[p] = true
			}
		}
	}
	ran := gotest.TestedPackages(s.base.Events)
	var pkgs []coverage.TestPackage
	noTests := make(map[string]bool)
	for _, p := range s.res.TestPackages() {
		switch pkg := s.res.Packages[p]; {
		case !needed[p]:
		case !ran[p]:
			noTests[p] = true // nothing to select from; the package keeps its full run
		case pkg != nil:
			pkgs = append(pkgs, coverage.TestPackage{ImportPath: p, Dir: pkg.Dir})
		}
	}
	if len(pkgs) == 0 {
		return nil
	}
	dir := filepath.Join(s.ws.Dir(), "pertest")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return fmt.Errorf("pipeline: %w", err)
	}
	s.cfg.logf("recording per-test coverage of %d packages…", len(pkgs))
	start := time.Now()
	pt, err := coverage.RunPerTest(ctx, coverage.PerTestConfig{
		Dir:      s.dir,
		Tags:     s.cfg.Tags,
		Run:      s.cfg.Run,
		Skip:     s.cfg.Skip,
		CoverPkg: s.res.ModulePath + "/...",
		Packages: pkgs,
		TmpDir:   dir,
		Timeout:  s.cfg.BaseTimeout,
		Workers:  workers,
		Env:      s.ws.Env(),
	})
	if err != nil {
		return fmt.Errorf("pipeline: per-test coverage: %w", err)
	}
	for _, p := range pkgs {
		if pd := pt.Packages[p.ImportPath]; pd.Err != nil {
			s.cfg.logf("warning: no per-test coverage for %s (%v); its mutants run all tests", p.ImportPath, pd.Err)
		}
	}
	for p := range noTests {
		pt.Packages[p] = &coverage.PackageTests{}
	}
	tests, n := pt.Count()
	s.cfg.logf("per-test coverage: %d tests in %d packages (%s)", tests, n-len(noTests), time.Since(start).Round(time.Millisecond))
	s.perTest = pt
	return nil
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
	if hit, ok := s.cached(m); ok {
		if s.logDir != "" {
			hit.LogDir = filepath.Join(s.logDir, mutantLogName(m))
			if err := writeCachedLog(hit); err != nil {
				return hit, err
			}
		}
		return hit, nil
	}

	var overlayPath string
	timeouts, mode := s.timeouts, "overlay (one build per mutant)"
	if s.schema != nil && s.schema.switched[m.ID] {
		overlayPath, timeouts = s.schema.overlay, s.schema.timeouts
		rc.Env = append(slices.Clone(rc.Env), schema.EnvVar+"="+m.ID)
		mode = "schema (" + schema.EnvVar + "=" + m.ID + ")"
	} else {
		mutated, err := m.Apply(s.sources[m.File])
		if err != nil {
			return e, err
		}
		if overlayPath, err = s.ws.Prepare(m.ID, m.File, mutated); err != nil {
			return e, err
		}
		defer func() { _ = s.ws.Remove(m.ID) }()
	}

	var tests []string // nil: all tests of pkgs
	key := m.Pkg + "/" + filepath.Base(m.File)
	if sel, ok := s.perTest.Select(pkgs, key, m.Line, m.Col, rc.Skip); ok {
		pkgs, tests, rc.Skip = sel.Packages, sel.Tests, sel.Skip
	}

	lim := timeouts.limit(pkgs, tests)
	out, err := runner.Run(ctx, rc, overlayPath, pkgs, lim)
	if err != nil {
		return e, err
	}
	e.Status, e.Duration = out.Status, out.Duration
	if e.Status == runner.Survived && !m.Tested {
		// The mutated code only ran in test binaries without a running test.
		e.Status = runner.NoTests
	}

	if s.logDir != "" {
		e.LogDir = filepath.Join(s.logDir, mutantLogName(m))
		if err := writeMutantLogs(e, pkgs, tests, lim, out, mode); err != nil {
			return e, err
		}
	}
	return e, nil
}

// mutantLogName is the log directory name of a mutant: readable position
// and mutator, plus the stable ID to keep names unique.
func mutantLogName(m mutant.Mutant) string {
	file := strings.NewReplacer("/", "_", `\`, "_").Replace(m.RelFile)
	return fmt.Sprintf("%s_%d_%d_%s_%s", file, m.Line, m.Col, m.Mutator, m.ID)
}

// writeMutantLogs writes the test logs of one mutant run plus a short
// description of the mutant (_mutant.txt).
func writeMutantLogs(e report.Entry, pkgs, tests []string, lim runner.Limit, out runner.Outcome, mode string) error {
	if err := testlog.Write(e.LogDir, out.Events); err != nil {
		return err
	}
	m := e.Mutant
	info := fmt.Sprintf(`mutant:   %s
file:     %s:%d:%d
mutator:  %s
change:   %s  →  %s
status:   %s
duration: %s
packages: %s
tests:    %s
timeout:  test %s, kill %s
build:    %s
`, m.ID, m.RelFile, m.Line, m.Col, m.Mutator, m.Before, m.After, e.Status,
		e.Duration.Round(time.Millisecond), strings.Join(pkgs, " "), testList(tests), lim.Test, lim.Kill, mode)
	if err := os.WriteFile(filepath.Join(e.LogDir, "_mutant.txt"), []byte(info), 0o644); err != nil {
		return fmt.Errorf("pipeline: %w", err)
	}
	return nil
}

// writeCachedLog describes a mutant whose result came from the result
// cache: it did not run, so there are no test logs.
func writeCachedLog(e report.Entry) error {
	if err := os.MkdirAll(e.LogDir, 0o755); err != nil {
		return fmt.Errorf("pipeline: %w", err)
	}
	m := e.Mutant
	info := fmt.Sprintf(`mutant:   %s
file:     %s:%d:%d
mutator:  %s
change:   %s  →  %s
status:   %s
duration: %s (of the earlier run)
build:    cached result; the mutant did not run (no test logs; -no-cache runs it)
`, m.ID, m.RelFile, m.Line, m.Col, m.Mutator, m.Before, m.After, e.Status, e.Duration.Round(time.Millisecond))
	if err := os.WriteFile(filepath.Join(e.LogDir, "_mutant.txt"), []byte(info), 0o644); err != nil {
		return fmt.Errorf("pipeline: %w", err)
	}
	return nil
}

// testList describes the tests a mutant ran with.
func testList(tests []string) string {
	if tests == nil {
		return "all (no per-test selection)"
	}
	return strings.Join(tests, " ")
}

// goToolchain returns the version of the Go toolchain the go command really
// uses in dir (`go env GOVERSION`, after GOTOOLCHAIN switching, e.g. because
// of a go or toolchain line in go.mod), or "" if it cannot be determined.
func goToolchain(ctx context.Context, dir string) string {
	cmd := exec.CommandContext(ctx, "go", "env", "GOVERSION")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// toolchainWarning explains that mutatest analyses source code with the
// go/parser, go/types and export data reader compiled into its own binary
// (built). If the toolchain that runs go list / go test (toolchain, from
// goToolchain) or, if that is unknown, the module's go directive (moduleGo)
// is a newer Go release, newer syntax cannot be parsed and newer export data
// cannot be read: files and type information get lost. Patch releases do
// not change either, so only the language versions are compared.
func toolchainWarning(toolchain, moduleGo, built string) string {
	need := toolchain
	if !version.IsValid(need) {
		need = "go" + moduleGo
	}
	if !version.IsValid(need) || !version.IsValid(built) || version.Compare(version.Lang(need), version.Lang(built)) <= 0 {
		return ""
	}
	// GOTOOLCHAIN needs a release name: "go1.27" is a language version, the
	// first release of it is "go1.27.0".
	hint := need
	if version.Lang(hint) == hint {
		hint += ".0"
	}
	return fmt.Sprintf("Go commands run with %s but mutatest was built with %s; files with newer syntax are not mutated "+
		"and type information may be missing (rebuild: GOTOOLCHAIN=%s go build -o bin/mutatest ./cmd/mutatest)", need, built, hint)
}
