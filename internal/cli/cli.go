// Package cli implements the mutatest command line: flags, signal handling
// and output. The actual work happens in package pipeline.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"mutatest/internal/coverage"
	"mutatest/internal/pipeline"
	"mutatest/internal/report"
)

// Exit codes.
const (
	exitOK          = 0
	exitError       = 1
	exitUsage       = 2
	exitBelowTarget = 3 // mutation score below -threshold
)

// Main runs the command with the given arguments (without the program
// name) and returns the process exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	// A reader that goes away (`mutatest … | head`) must not kill the
	// process with SIGPIPE before the workspace is removed (B24): with
	// SIGPIPE ignored a write returns EPIPE, which cancels the run, and the
	// deferred cleanup runs as after SIGINT.
	signal.Ignore(syscall.SIGPIPE)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	stdout = pipeWriter{stdout, cancel}
	stderr = pipeWriter{stderr, cancel}

	opts, err := parseFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	cfg, err := opts.config(stderr)
	if err != nil {
		return fail(stderr, err)
	}
	ctx, stop := signal.NotifyContext(base, os.Interrupt, syscall.SIGTERM)
	defer stop()
	var diff *report.Diff
	if cfg.Diff != "" {
		diff = &report.Diff{Ref: cfg.Diff}
		cfg.OnDiff = func(outside int) { diff.Outside = outside }
	}

	if opts.dryRun {
		mutants, err := pipeline.List(ctx, cfg)
		if err != nil {
			return failRun(stderr, err, opts.testOutput)
		}
		if err := report.WriteMutants(stdout, mutants); err != nil {
			return fail(stderr, err)
		}
		return exitOK
	}

	entries, err := pipeline.Run(ctx, cfg)
	if err != nil {
		return failRun(stderr, err, opts.testOutput)
	}
	if err := writeReports(stdout, entries, diff, opts); err != nil {
		return fail(stderr, err)
	}
	if opts.logOut != "" {
		fmt.Fprintf(stderr, "mutatest: test logs written to %s\n", opts.logOut)
	}

	if opts.threshold > 0 {
		if score, ok := report.Summarize(entries).Score(); ok && score < opts.threshold {
			fmt.Fprintf(stderr, "mutatest: mutation score %.1f %% is below the threshold of %.1f %%\n", score, opts.threshold)
			return exitBelowTarget
		}
	}
	return exitOK
}

// pipeWriter cancels the run when its reader is gone (EPIPE).
type pipeWriter struct {
	w      io.Writer
	cancel context.CancelFunc
}

func (p pipeWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if errors.Is(err, syscall.EPIPE) {
		p.cancel()
	}
	return n, err
}

// writeReports prints the text report (unless JSON goes to stdout) and
// writes the JSON report if requested.
func writeReports(stdout io.Writer, entries []report.Entry, diff *report.Diff, opts options) error {
	if opts.jsonPath == "-" {
		return report.WriteJSON(stdout, entries, diff)
	}
	if err := report.WriteText(stdout, entries, opts.verbose, diff); err != nil {
		return err
	}
	if opts.jsonPath == "" {
		return nil
	}
	f, err := os.Create(opts.jsonPath)
	if err != nil {
		return err
	}
	if err := report.WriteJSON(f, entries, diff); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "mutatest: %v\n", err)
	return exitError
}

// failRun reports a pipeline error. A failing baseline comes with the test
// output, which is printed only with -test-output.
func failRun(stderr io.Writer, err error, testOutput bool) int {
	writeRunError(stderr, err, testOutput)
	return exitError
}

func writeRunError(w io.Writer, err error, testOutput bool) {
	fmt.Fprintf(w, "mutatest: %v\n", err)
	var baseErr *coverage.BaselineError
	if !errors.As(err, &baseErr) {
		return
	}
	switch {
	case testOutput:
		if out := baseErr.Output(); out != "" {
			fmt.Fprintf(w, "\n%s", out)
		}
	case baseErr.LogDir == "":
		fmt.Fprintln(w, "mutatest: test output hidden; add -test-output to print it or -log-out <dir> to keep it")
	}
}
