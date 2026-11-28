// Package runner executes the tests for one mutant via `go test -overlay`
// and classifies the outcome.
package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Status is the outcome for one mutant.
type Status int

const (
	Killed       Status = iota // tests failed
	Survived                   // tests passed: a gap in the tests
	Timeout                    // tests did not finish in time (counts as killed)
	CompileError               // the mutant did not build (ignored in the score)
	NotCovered                 // the selected tests do not execute the code
	Skipped                    // excluded, or no tests to run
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
	}
	return fmt.Sprintf("Status(%d)", int(s))
}

// Config holds the settings shared by all mutant runs.
type Config struct {
	Dir     string // working directory for go test
	Tags    string
	Run     string
	Skip    string
	Timeout time.Duration
}

// Outcome is the result of running the tests against one mutant.
type Outcome struct {
	Status   Status
	Duration time.Duration
	Output   string // tail of the go test output, for debugging
}

const maxOutput = 4000

// Run tests pkgs with the overlay file applied. An error is returned only
// if the run itself could not be performed or ctx was cancelled.
func Run(ctx context.Context, cfg Config, overlayPath string, pkgs []string) (Outcome, error) {
	runCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	args := []string{"test", "-json", "-count=1", "-failfast", "-vet=off", "-overlay=" + overlayPath}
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
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	setProcessGroup(cmd) // kill test binaries together with go test
	cmd.WaitDelay = 5 * time.Second

	start := time.Now()
	err := cmd.Run()
	o := Outcome{Duration: time.Since(start), Output: tail(out.String(), maxOutput)}

	switch {
	case ctx.Err() != nil:
		return o, ctx.Err()
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		o.Status = Timeout
		return o, nil
	case err == nil:
		o.Status = Survived
		return o, nil
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return o, fmt.Errorf("runner: go test: %w", err)
	}
	o.Status = classify(out.Bytes())
	return o, nil
}

type testEvent struct {
	Action string
	Test   string
	Output string
}

// classify inspects `go test -json` output of a failed run.
func classify(out []byte) Status {
	var testFailed, buildFailed bool
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue // plain stderr output
		}
		var ev testEvent
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		switch {
		case ev.Action == "fail" && ev.Test != "":
			testFailed = true
		case ev.Action == "build-fail":
			buildFailed = true
		case strings.Contains(ev.Output, "[build failed]"), strings.Contains(ev.Output, "[setup failed]"):
			buildFailed = true
		}
	}
	switch {
	case testFailed:
		return Killed
	case buildFailed:
		return CompileError
	default:
		// The package failed without a failing test (panic in init,
		// TestMain exit, ...): the mutant was still detected.
		return Killed
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
