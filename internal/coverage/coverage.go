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

func (b Block) contains(line, col int) bool {
	afterStart := line > b.StartLine || (line == b.StartLine && col >= b.StartCol)
	beforeEnd := line < b.EndLine || (line == b.EndLine && col <= b.EndCol)
	return afterStart && beforeEnd
}

// BaselineConfig describes the unmutated test run.
type BaselineConfig struct {
	Dir      string   // working directory for go test
	Tags     string   // build tags
	Run      string   // -run regexp
	Skip     string   // -skip regexp
	CoverPkg string   // -coverpkg pattern, e.g. "example.com/m/..."
	Patterns []string // packages to test
	TmpDir   string   // where the profile is written
}

// Baseline is the outcome of a successful baseline run.
type Baseline struct {
	Profile  *Profile
	Duration time.Duration
}

// RunBaseline runs the selected tests without mutations. They must pass;
// otherwise mutation testing is meaningless and an error is returned.
func RunBaseline(ctx context.Context, cfg BaselineConfig) (*Baseline, error) {
	profile := filepath.Join(cfg.TmpDir, "baseline.cover")
	args := []string{"test", "-count=1", "-covermode=set",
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
	args = append(args, cfg.Patterns...)

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = cfg.Dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	start := time.Now()
	err := cmd.Run()
	dur := time.Since(start)
	if err != nil {
		return nil, fmt.Errorf("coverage: baseline tests must pass before mutation testing: %w\n%s", err, out.String())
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
	return &Baseline{Profile: p, Duration: dur}, nil
}
