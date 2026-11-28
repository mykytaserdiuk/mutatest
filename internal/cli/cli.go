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

// Main runs the command with the given arguments (without the program
// name) and returns the process exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	opts, err := parseFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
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
		return 0
	}

	entries, err := pipeline.Run(ctx, cfg)
	if err != nil {
		return fail(stderr, err)
	}
	if err := report.WriteText(stdout, entries, opts.verbose); err != nil {
		return fail(stderr, err)
	}
	return 0
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "mutatest: %v\n", err)
	return 1
}
