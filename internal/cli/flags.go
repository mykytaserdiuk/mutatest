package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"mutatest/internal/coverage"
	"mutatest/internal/mutant"
	"mutatest/internal/mutator"
	"mutatest/internal/pipeline"
	"mutatest/internal/report"
)

// options are the parsed command-line flags.
type options struct {
	dir             string
	run, skip       string
	tags            string
	mutators        string
	files           string
	timeoutFactor   float64
	timeout         time.Duration
	baselineTimeout time.Duration
	workers         int
	jsonPath        string
	threshold       float64
	testOutput      bool
	uncovered       bool
	perTest         bool
	logOut          string
	dryRun          bool
	keep            bool
	verbose         bool
	patterns        []string
}

func parseFlags(args []string, stderr io.Writer) (options, error) {
	fs := flag.NewFlagSet("mutatest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o options
	fs.StringVar(&o.dir, "C", ".", "run in this directory (inside the module to test)")
	fs.StringVar(&o.run, "run", "", "only run tests matching this regexp (like go test -run)")
	fs.StringVar(&o.skip, "skip", "", "skip tests matching this regexp (like go test -skip)")
	fs.StringVar(&o.tags, "tags", "", "comma-separated build tags")
	fs.StringVar(&o.mutators, "mutators", "", "comma-separated mutator IDs (default: all of "+strings.Join(mutator.IDs(), ",")+")")
	fs.StringVar(&o.files, "files", "", "only mutate files matching these comma-separated globs: without \"/\" the base name (energymanagement.go, *_calc.go), with \"/\" the path relative to the module root (internal/parser/*.go); tests are not restricted")
	fs.Float64Var(&o.timeoutFactor, "timeout-factor", 5, "automatic per-mutant timeout: this factor × test time of the affected packages (minimum 5s)")
	fs.DurationVar(&o.timeout, "timeout", 0, "fixed per-mutant test timeout, e.g. 30s (replaces -timeout-factor)")
	fs.DurationVar(&o.baselineTimeout, "baseline-timeout", coverage.DefaultBaselineTimeout, "timeout for the baseline test run")
	fs.IntVar(&o.workers, "workers", pipeline.DefaultWorkers(), "number of mutants tested in parallel")
	fs.StringVar(&o.jsonPath, "json", "", "also write a JSON report to this file (\"-\": JSON to stdout instead of text)")
	fs.Float64Var(&o.threshold, "threshold", 0, "exit with code 3 if the mutation score (percent) is below this value")
	fs.BoolVar(&o.uncovered, "uncovered", false, "also list mutants in code the selected tests never execute (NOT_COVERED, never run)")
	fs.BoolVar(&o.perTest, "per-test", true, "record the coverage of every test first and run each mutant only with the tests that execute it (false: all tests of the affected packages)")
	fs.BoolVar(&o.testOutput, "test-output", false, "print test output (of a failing baseline) to the console; hidden by default")
	fs.StringVar(&o.logOut, "log-out", "", "write the output of every test run to this directory, one file per test")
	fs.BoolVar(&o.dryRun, "dry-run", false, "list mutants without running them")
	fs.BoolVar(&o.keep, "keep", false, "keep temporary mutant files for debugging")
	fs.BoolVar(&o.verbose, "v", false, "verbose output: progress and all mutants")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `usage: mutatest [flags] [packages | directories | *_test.go files]

Arguments (default ./...):
  ./pkg/...          package pattern, like go test
  path/to/dir        the package in that directory (any module)
  path/to/x_test.go  that package, running only the Test functions of this file

Flags must come before the arguments.

`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	o.patterns = fs.Args()
	for _, p := range o.patterns {
		if strings.HasPrefix(p, "-") {
			return o, usageError(stderr, fmt.Errorf("flag %s after the packages; flags must come first", p))
		}
	}
	if len(o.patterns) == 0 {
		o.patterns = []string{"./..."}
	}
	switch {
	case o.timeoutFactor <= 0:
		return o, usageError(stderr, errors.New("-timeout-factor must be positive"))
	case o.timeout < 0:
		return o, usageError(stderr, errors.New("-timeout must not be negative"))
	case set["timeout"] && set["timeout-factor"]:
		return o, usageError(stderr, errors.New("use either -timeout or -timeout-factor, not both"))
	case o.baselineTimeout <= 0:
		return o, usageError(stderr, errors.New("-baseline-timeout must be positive"))
	case o.workers < 1:
		return o, usageError(stderr, errors.New("-workers must be at least 1"))
	case o.threshold < 0 || o.threshold > 100:
		return o, usageError(stderr, errors.New("-threshold must be between 0 and 100"))
	}
	if err := mutant.ValidateFilePatterns(splitList(o.files)); err != nil {
		return o, usageError(stderr, fmt.Errorf("-files: %w", err))
	}
	return o, nil
}

func usageError(stderr io.Writer, err error) error {
	fmt.Fprintf(stderr, "mutatest: %v\n", err)
	return err
}

// config resolves the positional arguments and converts the flags into a
// pipeline configuration that logs to stderr.
func (o options) config(stderr io.Writer) (pipeline.Config, error) {
	logf := func(format string, args ...any) { fmt.Fprintf(stderr, format+"\n", args...) }
	t, err := resolveTargets(o.dir, o.patterns, o.run)
	if err != nil {
		return pipeline.Config{}, err
	}
	if len(t.tests) > 0 {
		logf("selected tests: %s", strings.Join(t.tests, ", "))
	}
	cfg := pipeline.Config{
		Dir:           t.dir,
		Patterns:      t.patterns,
		Run:           t.run,
		Skip:          o.skip,
		Tags:          o.tags,
		Mutators:      splitList(o.mutators),
		Files:         splitList(o.files),
		TimeoutFactor: o.timeoutFactor,
		Timeout:       o.timeout,
		BaseTimeout:   o.baselineTimeout,
		Workers:       o.workers,
		Keep:          o.keep,
		LogDir:        o.logOut,
		Uncovered:     o.uncovered,
		PerTest:       o.perTest,
		Logf:          logf,
	}
	if o.verbose {
		cfg.OnResult = func(i, total int, e report.Entry) {
			m := e.Mutant
			logf("[%d/%d] %-13s %s:%d:%d %s", i, total, e.Status, m.RelFile, m.Line, m.Col, m.Mutator)
		}
	}
	return cfg, nil
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
