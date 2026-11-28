package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"mutatest/internal/mutator"
	"mutatest/internal/pipeline"
	"mutatest/internal/report"
)

// options are the parsed command-line flags.
type options struct {
	dir           string
	run, skip     string
	tags          string
	mutators      string
	timeoutFactor float64
	workers       int
	jsonPath      string
	threshold     float64
	dryRun        bool
	keep          bool
	verbose       bool
	patterns      []string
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
	fs.Float64Var(&o.timeoutFactor, "timeout-factor", 5, "per-mutant timeout as a multiple of the baseline duration (minimum 10s)")
	fs.IntVar(&o.workers, "workers", pipeline.DefaultWorkers(), "number of mutants tested in parallel")
	fs.StringVar(&o.jsonPath, "json", "", "also write a JSON report to this file (\"-\": JSON to stdout instead of text)")
	fs.Float64Var(&o.threshold, "threshold", 0, "exit with code 3 if the mutation score (percent) is below this value")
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

	o.patterns = fs.Args()
	for _, p := range o.patterns {
		if strings.HasPrefix(p, "-") {
			return o, usageError(stderr, fmt.Errorf("flag %s after the packages; flags must come first", p))
		}
	}
	if len(o.patterns) == 0 {
		o.patterns = []string{"./..."}
	}
	if o.timeoutFactor <= 0 {
		return o, usageError(stderr, errors.New("-timeout-factor must be positive"))
	}
	if o.workers < 1 {
		return o, usageError(stderr, errors.New("-workers must be at least 1"))
	}
	if o.threshold < 0 || o.threshold > 100 {
		return o, usageError(stderr, errors.New("-threshold must be between 0 and 100"))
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
		TimeoutFactor: o.timeoutFactor,
		Workers:       o.workers,
		Keep:          o.keep,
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
