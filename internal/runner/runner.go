// Package runner executes the tests for one mutant via `go test -overlay`
// and classifies the outcome.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"mutatest/internal/gotest"
)

// Status is the outcome for one mutant.
type Status int

const (
	Killed       Status = iota // tests failed, or the test binary failed on its own
	Survived                   // tests passed: a gap in the tests
	Timeout                    // a test did not finish in time (counts as killed)
	CompileError               // the mutant did not build (ignored in the score)
	NotCovered                 // the selected tests do not execute the code
	Skipped                    // excluded, or no tests to run
	NoTests                    // go test passed but no test ran (ignored in the score)
	// Error: go test failed without evidence that a test or test binary
	// saw the mutant (go command failure, external signal, hard kill
	// before any test started); ignored in the score.
	Error
)

func (s Status) String() string {
	switch s {
	case Killed:
		return "KILLED"
	case Survived:
		return "SURVIVED"
	case Timeout:
		return "TIMEOUT"
	case CompileError:
		return "COMPILE_ERROR"
	case NotCovered:
		return "NOT_COVERED"
	case Skipped:
		return "SKIPPED"
	case NoTests:
		return "NO_TESTS"
	case Error:
		return "ERROR"
	}
	return fmt.Sprintf("Status(%d)", int(s))
}

// Config holds the settings shared by all mutant runs.
type Config struct {
	Dir  string // working directory for go test
	Tags string
	Run  string
	Skip string
	// Env holds extra environment variables (KEY=value) for go test and
	// the test binaries, e.g. the active mutant of a schema build.
	Env []string
}

// Limit bounds one mutant run.
type Limit struct {
	// Test is passed to go test -timeout: Go stops the test binary after
	// this time and prints which test hung.
	Test time.Duration
	// Kill is the hard limit for the whole go test command, including the
	// build; mutatest kills the process group when it is reached.
	Kill time.Duration
}

// Outcome is the result of running the tests against one mutant.
type Outcome struct {
	Status   Status
	Duration time.Duration
	Events   []gotest.Event // full go test -json output
}

// Run tests pkgs with the overlay file applied. An error is returned only
// if the run itself could not be performed or ctx was cancelled.
func Run(ctx context.Context, cfg Config, overlayPath string, pkgs []string, lim Limit) (Outcome, error) {
	runCtx, cancel := context.WithTimeout(ctx, lim.Kill)
	defer cancel()

	args := []string{"test", "-json", "-count=1", "-failfast", "-vet=off",
		"-timeout=" + lim.Test.String(), "-overlay=" + overlayPath}
	if cfg.Tags != "" {
		args = append(args, "-tags", cfg.Tags)
	}
	if cfg.Run != "" {
		args = append(args, "-run", cfg.Run)
	}
	if cfg.Skip != "" {
		args = append(args, "-skip", cfg.Skip)
	}
	args = append(args, pkgs...)

	cmd := exec.CommandContext(runCtx, "go", args...)
	cmd.Dir = cfg.Dir
	if len(cfg.Env) > 0 {
		cmd.Env = append(os.Environ(), cfg.Env...)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	SetProcessGroup(cmd) // kill test binaries together with go test
	cmd.WaitDelay = 5 * time.Second

	start := time.Now()
	err := cmd.Run()
	o := Outcome{Duration: time.Since(start), Events: gotest.Parse(out.Bytes())}

	switch {
	case ctx.Err() != nil:
		return o, ctx.Err()
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		o.Status = killed(o.Events)
		return o, nil
	case err == nil:
		o.Status = passed(o.Events)
		return o, nil
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return o, fmt.Errorf("runner: go test: %w", err)
	}
	o.Status = classify(o.Events)
	return o, nil
}

// passed classifies a run that exited with code 0: the mutant survived only
// if at least one test actually ran against it.
func passed(evs []gotest.Event) Status {
	if !gotest.TestsRan(evs) {
		return NoTests
	}
	return Survived
}

// killed classifies a run that mutatest stopped at the hard kill limit.
// It is a TIMEOUT only if go test's own -timeout fired or a test had
// started; otherwise the time went into the build or the go command (e.g.
// a slow build under load), which says nothing about the tests (B3).
func killed(evs []gotest.Event) Status {
	if timedOut, _ := gotest.TimedOut(evs); timedOut {
		return Timeout
	}
	for _, ev := range evs {
		if ev.Action == "run" && ev.Test != "" {
			return Timeout
		}
	}
	return Error
}

// classify inspects the events of a failed run.
func classify(evs []gotest.Event) Status {
	if timedOut, _ := gotest.TimedOut(evs); timedOut {
		return Timeout
	}
	var testFailed, buildFailed, pkgFailed, signaled bool
	for _, ev := range evs {
		switch {
		case ev.Action == "fail" && ev.Test != "":
			testFailed = true
		case ev.Action == "build-fail":
			buildFailed = true
		case strings.Contains(ev.Output, "[build failed]"), strings.Contains(ev.Output, "[setup failed]"):
			buildFailed = true
		case ev.Action == "fail" && ev.Package != "":
			pkgFailed = true
		case ev.Action == "output" && ev.Package != "" && strings.HasPrefix(ev.Output, "signal: "):
			// go test reports a test binary that died from a signal it
			// did not raise itself (OOM killer, kill from outside); the
			// line is attributed to the test that was running. Go's own
			// panics and fatal errors exit with a status instead.
			signaled = true
		}
	}
	switch {
	case testFailed:
		return Killed
	case buildFailed:
		return CompileError
	case pkgFailed && !signaled:
		// The test binary failed without a failing test (panic in init,
		// TestMain exit, ...): the mutant was still detected.
		return Killed
	default:
		// No evidence that a test binary saw the mutant: the go command
		// failed, or the binary was killed from outside.
		return Error
	}
}
