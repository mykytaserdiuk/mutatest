package coverage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mutatest/internal/gotest"
	"mutatest/internal/runner"
)

// TestPackage is a package whose tests get per-test coverage.
type TestPackage struct {
	ImportPath string
	Dir        string // package directory; the test binary runs there, like under go test
}

// PerTestConfig describes the per-test coverage runs.
type PerTestConfig struct {
	Dir      string // working directory for go commands (module root)
	Tags     string
	Run      string // user -run: applied to every per-test run
	Skip     string // user -skip: applied to every per-test run
	CoverPkg string
	Packages []TestPackage
	TmpDir   string        // test binaries, profiles and coverage data go here
	Timeout  time.Duration // -test.timeout of one test (0: DefaultBaselineTimeout)
	Workers  int           // tests run in parallel (<= 0: 1)
	Env      []string      // extra environment variables (KEY=value) for go test -c
	// Flags are the user's pass-through go test flags: the build flags go
	// to go test -c, the test flags and test binary arguments to every run
	// of the binary.
	Flags gotest.Flags
}

// PackageTests is the per-test coverage of one test package.
type PackageTests struct {
	Listed []string            // top-level tests, examples and fuzz targets of the test binary
	Tests  map[string]*Profile // coverage of each listed test that actually ran (a passing leaf)
	Err    error               // set if per-test data is unavailable; the package then runs all its tests
}

// PerTest holds the coverage of every single top-level test, per test
// package. It tells which tests can see a mutant at all.
type PerTest struct {
	Packages map[string]*PackageTests
}

// Selection is the reduced test run of one mutant.
type Selection struct {
	Packages []string // packages to test (sorted)
	Tests    []string // tests whose coverage contains the mutant (sorted, unique)
	Skip     string   // -skip for the run: the user's -skip plus every other listed test
}

// Select returns the tests of pkgs whose own coverage contains the position
// (file as keyed in profiles, 1-based line and byte column). Packages that
// ran no test are kept as they are (code run from their init can still fail
// the run); packages whose tests all miss the position are dropped. ok is
// false — run all tests of pkgs as without per-test data — if pt is nil, a
// package has no per-test data (Err, or missing) or no test covers the
// position (e.g. code run only from init of a binary without tests).
func (pt *PerTest) Select(pkgs []string, file string, line, col int, userSkip string) (sel Selection, ok bool) {
	if pt == nil {
		return Selection{}, false
	}
	covering := make(map[string]bool)
	listed := make(map[string]bool)
	for _, p := range pkgs {
		pd := pt.Packages[p]
		if pd == nil || pd.Err != nil {
			return Selection{}, false
		}
		if len(pd.Tests) == 0 {
			sel.Packages = append(sel.Packages, p)
			continue
		}
		hit := false
		for name, prof := range pd.Tests {
			if prof.Covered(file, line, col) {
				covering[name] = true
				hit = true
			}
		}
		if hit {
			sel.Packages = append(sel.Packages, p)
			for _, name := range pd.Listed {
				listed[name] = true
			}
		}
	}
	if len(covering) == 0 {
		return Selection{}, false
	}
	var others []string
	for name := range listed {
		if !covering[name] {
			others = append(others, name)
		}
	}
	for name := range covering {
		sel.Tests = append(sel.Tests, name)
	}
	slices.Sort(sel.Tests)
	slices.Sort(sel.Packages)
	sel.Skip = SkipTests(userSkip, others)
	return sel, true
}

// SkipTests extends a -skip regexp so that the named top-level tests are
// skipped as well. The go test matcher treats a top-level "|" as an
// alternation of whole patterns, so the user's pattern (including subtest
// parts like "TestA/sub") keeps its meaning.
func SkipTests(userSkip string, names []string) string {
	if len(names) == 0 {
		return userSkip
	}
	names = slices.Clone(names)
	slices.Sort(names)
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = regexp.QuoteMeta(n)
	}
	exact := "^(" + strings.Join(quoted, "|") + ")$"
	if userSkip == "" {
		return exact
	}
	return userSkip + "|" + exact
}

// RunPerTest builds the test binary of every package once (with coverage)
// and runs each of its top-level tests alone, recording which blocks it
// executes. A failing test, a failing build or missing coverage only marks
// that package (PackageTests.Err); an error is returned only if ctx is done
// or the go tool cannot be used at all.
func RunPerTest(ctx context.Context, cfg PerTestConfig) (*PerTest, error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultBaselineTimeout
	}
	test2json, err := toolPath(ctx, cfg.Dir, "test2json")
	if err != nil {
		return nil, err
	}
	pt := &PerTest{Packages: make(map[string]*PackageTests)}
	type job struct {
		pkg  int
		name string
		prof *Profile // nil: the test ran nothing
		err  error
	}
	var (
		bins = make([]string, len(cfg.Packages))
		jobs []*job
	)
	// Build and list each package.
	results := make([]*PackageTests, len(cfg.Packages))
	parallel(ctx, len(cfg.Packages), cfg.Workers, func(i int) {
		bin := filepath.Join(cfg.TmpDir, fmt.Sprintf("p%d.test", i))
		pd := &PackageTests{Tests: make(map[string]*Profile)}
		results[i] = pd
		if pd.Err = buildTest(ctx, cfg, cfg.Packages[i].ImportPath, bin); pd.Err != nil {
			return
		}
		bins[i] = bin
		pd.Listed, pd.Err = listTests(ctx, bin, cfg.Packages[i].Dir, cfg.Run, cfg.Flags.BinaryArgs())
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i, pd := range results {
		pt.Packages[cfg.Packages[i].ImportPath] = pd
		if pd.Err != nil {
			continue
		}
		for _, name := range pd.Listed {
			jobs = append(jobs, &job{pkg: i, name: name})
		}
	}
	parallel(ctx, len(jobs), cfg.Workers, func(k int) {
		j := jobs[k]
		p := cfg.Packages[j.pkg]
		dir := filepath.Join(cfg.TmpDir, fmt.Sprintf("p%d-t%d", j.pkg, k))
		j.prof, j.err = runOne(ctx, cfg, test2json, bins[j.pkg], p, j.name, results[j.pkg].Listed, dir)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, j := range jobs { // in package and listing order: the first failure is deterministic
		pd := results[j.pkg]
		switch {
		case pd.Err != nil:
		case j.err != nil:
			pd.Err = j.err
			pd.Tests = nil
		case j.prof != nil:
			pd.Tests[j.name] = j.prof
		}
	}
	return pt, nil
}

// Count returns the number of tests with coverage and of packages with
// per-test data.
func (pt *PerTest) Count() (tests, pkgs int) {
	for _, pd := range pt.Packages {
		if pd.Err == nil {
			pkgs++
			tests += len(pd.Tests)
		}
	}
	return tests, pkgs
}

// parallel calls fn(0..n-1) with at most workers goroutines; it stops
// starting new calls when ctx is done.
func parallel(ctx context.Context, n, workers int, fn func(int)) {
	idx := make(chan int)
	var wg sync.WaitGroup
	for range min(max(workers, 1), max(n, 1)) {
		wg.Go(func() {
			for i := range idx {
				fn(i)
			}
		})
	}
feed:
	for i := range n {
		select {
		case idx <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(idx)
	wg.Wait()
}

// toolPath returns the path of a go tool (go tool -n name), so it can be
// started without the go command for every test.
func toolPath(ctx context.Context, dir, name string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", "tool", "-n", name)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("coverage: go tool -n %s: %w", name, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// buildTest compiles the test binary of pkg with the same coverage settings
// as the baseline (atomic, so the build cache of the baseline is reused).
func buildTest(ctx context.Context, cfg PerTestConfig, pkg, bin string) error {
	args := []string{"test", "-c", "-o", bin, "-covermode=atomic", "-coverpkg=" + cfg.CoverPkg}
	if cfg.Tags != "" {
		args = append(args, "-tags", cfg.Tags)
	}
	args = append(args, cfg.Flags.Build...) // go test -c rejects test binary flags
	args = append(args, pkg)
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = cfg.Dir
	if len(cfg.Env) > 0 {
		cmd.Env = append(os.Environ(), cfg.Env...)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build test binary: %v: %s", err, firstLine(out))
	}
	if _, err := os.Stat(bin); err != nil {
		return errors.New("no test binary built")
	}
	return nil
}

// listTests returns the top-level tests, examples and fuzz targets of a test
// binary (benchmarks never run without -bench). A -run without "/" filters
// top-level names exactly like -test.list does, so it narrows the list;
// other patterns are applied by the runs themselves.
func listTests(ctx context.Context, bin, dir, run string, extra []string) ([]string, error) {
	pattern := "."
	if run != "" && !strings.Contains(run, "/") {
		pattern = run
	}
	cmd := exec.CommandContext(ctx, bin, append([]string{"-test.list", pattern}, extra...)...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list tests: %w", err)
	}
	var names []string
	for line := range strings.Lines(string(out)) {
		name := strings.TrimSpace(line)
		if token.IsIdentifier(name) && !strings.HasPrefix(name, "Benchmark") {
			names = append(names, name)
		}
	}
	return names, nil
}

// runOne runs a single top-level test of bin alone (the user's -run and
// -skip apply; every other listed test is skipped) and returns its coverage,
// or nil if no test ran. An error means the test failed or hung alone.
func runOne(ctx context.Context, cfg PerTestConfig, test2json, bin string, p TestPackage, name string, listed []string, dir string) (*Profile, error) {
	coverDir := filepath.Join(dir, "covdata")
	if err := os.MkdirAll(coverDir, 0o755); err != nil {
		return nil, fmt.Errorf("coverage: %w", err)
	}
	profile := filepath.Join(dir, "cover.out")
	others := slices.DeleteFunc(slices.Clone(listed), func(n string) bool { return n == name })
	args := []string{"-t", "-p", p.ImportPath, bin, "-test.v=test2json", "-test.paniconexit0",
		"-test.count=1", "-test.timeout=" + cfg.Timeout.String(),
		"-test.coverprofile=" + profile, "-test.gocoverdir=" + coverDir}
	if cfg.Run != "" {
		args = append(args, "-test.run="+cfg.Run)
	}
	if skip := SkipTests(cfg.Skip, others); skip != "" {
		args = append(args, "-test.skip="+skip)
	}
	args = append(args, cfg.Flags.BinaryArgs()...) // last: may end with positional arguments
	runCtx, cancel := context.WithTimeout(ctx, cfg.Timeout+time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, test2json, args...)
	cmd.Dir = p.Dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	runner.SetProcessGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	evs := gotest.Parse(out.Bytes())
	if err != nil {
		if timedOut, _ := gotest.TimedOut(evs); timedOut || runCtx.Err() != nil {
			return nil, fmt.Errorf("%s timed out when run alone", name)
		}
		return nil, fmt.Errorf("%s fails when run alone: %v", name, err)
	}
	if !gotest.TestsRan(evs) {
		return nil, nil
	}
	f, err := os.Open(profile)
	if err != nil {
		return nil, fmt.Errorf("%s wrote no coverage: %w", name, err)
	}
	defer f.Close()
	return Parse(f)
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strconv.Quote(s)
}
