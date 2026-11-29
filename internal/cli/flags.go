package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"mutatest/internal/coverage"
	"mutatest/internal/gotest"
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
	skipCalls       string
	tests           string
	timeoutFactor   float64
	timeout         time.Duration
	baselineTimeout time.Duration
	workers         int
	jsonPath        string
	threshold       float64
	testOutput      bool
	uncovered       bool
	perTest         bool
	schemata        bool
	logOut          string
	dryRun          bool
	keep            bool
	verbose         bool
	patterns        []string
	goTest          gotest.Flags // pass-through go test flags after "--"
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
	fs.StringVar(&o.skipCalls, "skip-calls", mutator.DefaultSkipCalls, "remove-call leaves calls alone whose function (e.g. log.Printf, (*example.com/m.Ctx).L) or callee text (e.g. d.ctx.L) matches this regexp; \"\": remove every call")
	fs.StringVar(&o.tests, "tests", "", "the tests to run, comma-separated: directories (every test package below, like dir/...) or *_test.go files (only their Test functions), not both; mutates the module code these tests execute, in any package; replaces the package arguments")
	fs.Float64Var(&o.timeoutFactor, "timeout-factor", 5, "automatic per-mutant timeout: this factor × test time of the affected packages (minimum 5s)")
	fs.DurationVar(&o.timeout, "timeout", 0, "fixed per-mutant test timeout, e.g. 30s (replaces -timeout-factor)")
	fs.DurationVar(&o.baselineTimeout, "baseline-timeout", coverage.DefaultBaselineTimeout, "timeout for the baseline test run")
	fs.IntVar(&o.workers, "workers", pipeline.DefaultWorkers(), "number of mutants tested in parallel")
	fs.StringVar(&o.jsonPath, "json", "", "also write a JSON report to this file (\"-\": JSON to stdout instead of text)")
	fs.Float64Var(&o.threshold, "threshold", 0, "exit with code 3 if the mutation score (percent) is below this value")
	fs.BoolVar(&o.uncovered, "uncovered", false, "also list mutants in code the selected tests never execute (NOT_COVERED, never run)")
	fs.BoolVar(&o.perTest, "per-test", true, "record the coverage of every test first and run each mutant only with the tests that execute it (false: all tests of the affected packages)")
	fs.BoolVar(&o.schemata, "schemata", false, "compile each package once with all switchable mutants (mutant schemata) and select the mutant per run via MUTATEST_MUTANT; the others keep one build each")
	fs.BoolVar(&o.testOutput, "test-output", false, "print test output (of a failing baseline) to the console; hidden by default")
	fs.StringVar(&o.logOut, "log-out", "", "write the output of every test run to this directory, one file per test")
	fs.BoolVar(&o.dryRun, "dry-run", false, "list mutants without running them")
	fs.BoolVar(&o.keep, "keep", false, "keep temporary mutant files for debugging")
	fs.BoolVar(&o.verbose, "v", false, "verbose output: progress and all mutants")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `usage: mutatest [flags] [packages | directories | *_test.go files] [-- go test flags]
       mutatest [flags] -tests dir,...|x_test.go,... [-- go test flags]

Arguments (default ./...):
  ./pkg/...          package pattern, like go test
  path/to/dir        the package in that directory (any module)
  path/to/x_test.go  same as -tests path/to/x_test.go: that package, running only
                     the Test functions of this file (not mixable with the above)

-tests picks the tests instead: every test package below a directory, or the
Test functions of *_test.go files; mutated is the module code they execute.

Flags must come before the arguments. Everything after a standalone -- is
passed to every go test run, e.g. -- -tags unit -race -ldflags=-X=main.v=1;
build flags that change the files or the build (-tags, -race, -gcflags,
-ldflags, -asmflags, -mod, -modfile, -msan, -asan, -trimpath, -pgo,
-buildvcs) also go to go list, test binary arguments follow -args. Flags
mutatest controls itself are rejected after --:
`+wrapFlags(gotest.RejectedFlags(), 78)+`

`)
		fs.PrintDefaults()
	}
	// Split at the first standalone "--" before parsing: the flag package
	// would stop there and leave the rest as positional arguments.
	var passThrough []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, passThrough = args[:i], args[i+1:]
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	o.patterns = fs.Args()
	if set["tests"] {
		switch {
		case len(o.patterns) > 0:
			return o, usageError(stderr, fmt.Errorf("-tests and package or path arguments (%s) are exclusive; put the paths into -tests", strings.Join(o.patterns, " ")))
		case len(splitList(o.tests)) == 0:
			return o, usageError(stderr, errors.New("-tests needs at least one directory or *_test.go file"))
		}
	}
	for _, p := range o.patterns {
		if strings.HasPrefix(p, "-") {
			return o, usageError(stderr, fmt.Errorf("flag %s after the packages; mutatest flags must come first, go test flags after --", p))
		}
	}
	gt, err := gotest.ParseFlags(passThrough)
	if err != nil {
		return o, usageError(stderr, err)
	}
	if set["tags"] && gt.HasBuildFlag("tags") {
		return o, usageError(stderr, fmt.Errorf("build tags given twice: -tags %s and -tags after --; use only one of them", o.tags))
	}
	o.goTest = gt
	if len(o.patterns) == 0 && !set["tests"] {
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
	if _, err := regexp.Compile(o.skipCalls); err != nil {
		return o, usageError(stderr, fmt.Errorf("-skip-calls: %w", err))
	}
	return o, nil
}

// wrapFlags lists flag names as "-a, -b, …" in lines of at most width
// characters, indented by two spaces.
func wrapFlags(names []string, width int) string {
	var b strings.Builder
	line := 0
	for i, n := range names {
		item := "-" + n
		if i < len(names)-1 {
			item += ","
		}
		if line > 0 && line+1+len(item) > width {
			b.WriteString("\n")
			line = 0
		}
		if line == 0 {
			b.WriteString("  ")
			line = 2
		} else {
			b.WriteString(" ")
			line++
		}
		b.WriteString(item)
		line += len(item)
	}
	return b.String()
}

func usageError(stderr io.Writer, err error) error {
	fmt.Fprintf(stderr, "mutatest: %v\n", err)
	return err
}

// config resolves the positional arguments and converts the flags into a
// pipeline configuration that logs to stderr.
func (o options) config(stderr io.Writer) (pipeline.Config, error) {
	logf := func(format string, args ...any) { fmt.Fprintf(stderr, format+"\n", args...) }
	var t target
	var err error
	if o.tests != "" {
		t, err = resolveTests(o.dir, splitList(o.tests), o.run)
	} else {
		t, err = resolveTargets(o.dir, o.patterns, o.run)
	}
	if err != nil {
		return pipeline.Config{}, err
	}
	if o.tests != "" {
		logf("test packages: %s (module %s)", strings.Join(t.patterns, " "), t.dir)
	}
	if len(t.tests) > 0 {
		logf("selected tests: %s", strings.Join(t.tests, ", "))
	}
	if len(o.goTest.Raw) > 0 {
		logf("go test flags: %s", strings.Join(o.goTest.Raw, " "))
	}
	cfg := pipeline.Config{
		Dir:           t.dir,
		Patterns:      t.patterns,
		Run:           t.run,
		Skip:          o.skip,
		Tags:          o.tags,
		GoTestFlags:   o.goTest,
		Mutators:      splitList(o.mutators),
		SkipCalls:     &o.skipCalls,
		TimeoutFactor: o.timeoutFactor,
		Timeout:       o.timeout,
		BaseTimeout:   o.baselineTimeout,
		Workers:       o.workers,
		Keep:          o.keep,
		LogDir:        o.logOut,
		Uncovered:     o.uncovered,
		PerTest:       o.perTest,
		Schemata:      o.schemata,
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
