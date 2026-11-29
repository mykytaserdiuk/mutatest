// Package coverage runs the baseline test run and answers which source
// positions were executed by the selected tests.
package coverage

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mutatest/internal/gotest"
)

// Block is one entry of a Go coverage profile.
type Block struct {
	StartLine, StartCol int
	EndLine, EndCol     int
	NumStmt, Count      int
}

// Profile holds the blocks of a coverage profile grouped by file. Files are
// keyed as they appear in the profile: "<import path>/<file name>".
type Profile struct {
	Mode   string
	blocks map[string][]Block
}

// Parse reads a profile written by `go test -coverprofile`. Profiles merged
// from several test binaries may list the same block more than once.
func Parse(r io.Reader) (*Profile, error) {
	p := &Profile{blocks: make(map[string][]Block)}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if mode, ok := strings.CutPrefix(line, "mode: "); ok {
			p.Mode = mode
			continue
		}
		file, b, err := parseLine(line)
		if err != nil {
			return nil, fmt.Errorf("coverage: line %d: %w", n, err)
		}
		p.blocks[file] = append(p.blocks[file], b)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("coverage: read profile: %w", err)
	}
	return p, nil
}

// parseLine parses "example.com/m/a.go:12.3,15.2 1 1".
func parseLine(line string) (string, Block, error) {
	i := strings.LastIndexByte(line, ':')
	if i < 0 {
		return "", Block{}, fmt.Errorf("malformed entry %q", line)
	}
	var b Block
	if _, err := fmt.Sscanf(line[i+1:], "%d.%d,%d.%d %d %d",
		&b.StartLine, &b.StartCol, &b.EndLine, &b.EndCol, &b.NumStmt, &b.Count); err != nil {
		return "", Block{}, fmt.Errorf("malformed entry %q: %w", line, err)
	}
	return line[:i], b, nil
}

// Covered reports whether the position (1-based line and byte column) in
// file lies in a block that was executed at least once.
func (p *Profile) Covered(file string, line, col int) bool {
	for _, b := range p.blocks[file] {
		if b.Count > 0 && b.contains(line, col) {
			return true
		}
	}
	return false
}

// FileCovered reports whether any block of file was executed.
func (p *Profile) FileCovered(file string) bool {
	for _, b := range p.blocks[file] {
		if b.Count > 0 {
			return true
		}
	}
	return false
}

// Beyond returns a set-mode profile of the blocks that p executes more often
// than base. p and base must come from runs of the same test binaries in
// count or atomic mode; counts of a block listed several times (merged
// profiles of several binaries) are summed. With base the run in which
// only package initialization happened (-run '^$'), Beyond keeps the code
// some test executed beyond what init() (and TestMain setup) already did.
func (p *Profile) Beyond(base *Profile) *Profile {
	out := &Profile{Mode: "set", blocks: make(map[string][]Block)}
	for file, blocks := range p.blocks {
		sums := sumCounts(blocks)
		baseSums := sumCounts(base.blocks[file])
		seen := make(map[blockPos]bool)
		for _, b := range blocks {
			k := b.pos()
			if seen[k] {
				continue
			}
			seen[k] = true
			nb := b
			nb.Count = 0
			if sums[k] > baseSums[k] {
				nb.Count = 1
			}
			out.blocks[file] = append(out.blocks[file], nb)
		}
	}
	return out
}

type blockPos struct{ sl, sc, el, ec int }

func (b Block) pos() blockPos { return blockPos{b.StartLine, b.StartCol, b.EndLine, b.EndCol} }

func sumCounts(blocks []Block) map[blockPos]int {
	m := make(map[blockPos]int, len(blocks))
	for _, b := range blocks {
		m[b.pos()] += b.Count
	}
	return m
}

func (b Block) contains(line, col int) bool {
	afterStart := line > b.StartLine || (line == b.StartLine && col >= b.StartCol)
	beforeEnd := line < b.EndLine || (line == b.EndLine && col <= b.EndCol)
	return afterStart && beforeEnd
}

// DefaultBaselineTimeout matches the default -timeout of go test.
const DefaultBaselineTimeout = 10 * time.Minute

// BaselineConfig describes the unmutated test run.
type BaselineConfig struct {
	Dir      string        // working directory for go test
	Tags     string        // build tags
	Run      string        // -run regexp
	Skip     string        // -skip regexp
	CoverPkg string        // -coverpkg pattern, e.g. "example.com/m/..."
	Patterns []string      // packages to test
	TmpDir   string        // where the profile is written
	Timeout  time.Duration // go test -timeout (0: DefaultBaselineTimeout)
	Env      []string      // extra environment variables (KEY=value) for go test
	Flags    gotest.Flags  // the user's pass-through go test flags (after "--")
}

// Baseline is the outcome of a successful baseline run.
type Baseline struct {
	Profile      *Profile
	Duration     time.Duration            // wall time including builds
	PackageTimes map[string]time.Duration // test time per package, without builds
	Events       []gotest.Event           // full go test -json output
}

// BaselineError reports a failing or hanging baseline run. Error() is a
// one-line summary; the test output is in Events (see Output).
type BaselineError struct {
	Events   []gotest.Event
	TimedOut bool
	Timeout  time.Duration
	Running  []string // tests still running when the timeout hit
	LogDir   string   // set by the caller if the output was written to files
	Err      error
}

func (e *BaselineError) Error() string {
	msg := "baseline tests failed"
	if e.TimedOut {
		msg = fmt.Sprintf("baseline tests timed out after %s", e.Timeout)
		if len(e.Running) > 0 {
			msg += " (still running: " + strings.Join(e.Running, ", ") + ")"
		}
	}
	msg += "; they must pass before mutation testing"
	if e.LogDir != "" {
		msg += "; test logs: " + e.LogDir
	}
	return "coverage: " + msg
}

func (e *BaselineError) Unwrap() error { return e.Err }

// Output returns the human-readable test output of the failed run.
func (e *BaselineError) Output() string { return gotest.Text(e.Events) }

// RunBaseline runs the selected tests without mutations. They must pass;
// otherwise mutation testing is meaningless and a *BaselineError is returned.
// The profile counts executions (-covermode=atomic, safe with parallel
// tests), so Profile.Beyond can tell test execution from init().
func RunBaseline(ctx context.Context, cfg BaselineConfig) (*Baseline, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultBaselineTimeout
	}
	profile := filepath.Join(cfg.TmpDir, "baseline.cover")
	args := []string{"test", "-json", "-count=1", "-timeout=" + timeout.String(), "-covermode=atomic",
		"-coverpkg=" + cfg.CoverPkg, "-coverprofile=" + profile}
	if cfg.Tags != "" {
		args = append(args, "-tags", cfg.Tags)
	}
	if cfg.Run != "" {
		args = append(args, "-run", cfg.Run)
	}
	if cfg.Skip != "" {
		args = append(args, "-skip", cfg.Skip)
	}
	before, after := cfg.Flags.GoTestArgs()
	args = append(args, before...)
	args = append(args, cfg.Patterns...)
	args = append(args, after...)

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = cfg.Dir
	if len(cfg.Env) > 0 {
		cmd.Env = append(os.Environ(), cfg.Env...)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	start := time.Now()
	err := cmd.Run()
	dur := time.Since(start)
	evs := gotest.Parse(out.Bytes())
	if err != nil {
		timedOut, running := gotest.TimedOut(evs)
		return nil, &BaselineError{Events: evs, TimedOut: timedOut, Timeout: timeout, Running: running, Err: err}
	}

	f, err := os.Open(profile)
	if err != nil {
		return nil, fmt.Errorf("coverage: %w", err)
	}
	defer f.Close()
	p, err := Parse(f)
	if err != nil {
		return nil, err
	}
	return &Baseline{Profile: p, Duration: dur, PackageTimes: gotest.PackageTimes(evs), Events: evs}, nil
}
