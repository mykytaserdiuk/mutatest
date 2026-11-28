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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if opts.dryRun {
		mutants, err := pipeline.List(ctx, cfg)
		if err != nil {
			return fail(stderr, err)
		}
		if err := report.WriteMutants(stdout, mutants); err != nil {
			return fail(stderr, err)
		}
		return exitOK
	}

	entries, err := pipeline.Run(ctx, cfg)
	if err != nil {
		return fail(stderr, err)
	}
	if err := writeReports(stdout, entries, opts); err != nil {
		return fail(stderr, err)
	}

	if opts.threshold > 0 {
		if score, ok := report.Summarize(entries).Score(); ok && score < opts.threshold {
			fmt.Fprintf(stderr, "mutatest: mutation score %.1f %% is below the threshold of %.1f %%\n", score, opts.threshold)
			return exitBelowTarget
		}
	}
	return exitOK
}

// writeReports prints the text report (unless JSON goes to stdout) and
// writes the JSON report if requested.
func writeReports(stdout io.Writer, entries []report.Entry, opts options) error {
	if opts.jsonPath == "-" {
		return report.WriteJSON(stdout, entries)
	}
	if err := report.WriteText(stdout, entries, opts.verbose); err != nil {
		return err
	}
	if opts.jsonPath == "" {
		return nil
	}
	f, err := os.Create(opts.jsonPath)
	if err != nil {
		return err
	}
	if err := report.WriteJSON(f, entries); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "mutatest: %v\n", err)
	return exitError
}
