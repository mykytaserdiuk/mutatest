// Package gitdiff finds the lines changed relative to a git ref (-diff).
// It only reads: `git rev-parse`, `git diff` and `git ls-files`, run with
// exec.CommandContext, never through a shell.
package gitdiff

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Range is a closed range of 1-based line numbers in the new version of a
// file.
type Range struct{ From, To int }

// Changes are the changed lines per file, relative to a ref.
type Changes struct {
	Ref string
	// lines maps the absolute, symlink-free path of a file to its changed
	// line ranges (sorted, merged); whole holds untracked files, which
	// count as changed completely.
	lines map[string][]Range
	whole map[string]bool
}

// Files returns the number of files with changed lines.
func (c *Changes) Files() int { return len(c.lines) + len(c.whole) }

// Contains reports whether any line in [from, to] of file (an absolute
// path) changed. Symlinks in file are resolved like in Load.
func (c *Changes) Contains(file string, from, to int) bool {
	key := canonical(file)
	if c.whole[key] {
		return true
	}
	for _, r := range c.lines[key] {
		if r.From <= to && from <= r.To {
			return true
		}
	}
	return false
}

// Load runs `git diff --unified=0 <ref>` in dir (working tree, index and
// commits since ref, as git diff does) and adds untracked files that are
// not ignored as completely changed. ref must not start with "-".
func Load(ctx context.Context, dir, ref string) (*Changes, error) {
	switch {
	case ref == "":
		return nil, errors.New("diff: empty ref")
	case strings.HasPrefix(ref, "-"):
		return nil, fmt.Errorf("diff: ref %q must not start with '-'", ref)
	}
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("diff: %s is not inside a git work tree: %w", dir, err)
	}
	root := strings.TrimRight(string(top), "\r\n")
	// Fixed options so that user configuration (diff.noprefix,
	// diff.relative, diff.renames, color, external diff drivers) cannot
	// change the output format.
	out, err := git(ctx, root, "-c", "core.quotePath=false",
		"diff", "--unified=0", "--no-color", "--no-ext-diff", "--no-textconv",
		"--no-relative", "--find-renames", "--src-prefix=a/", "--dst-prefix=b/",
		ref, "--")
	if err != nil {
		return nil, fmt.Errorf("diff: git diff %s: %w", ref, err)
	}
	files, err := Parse(bytes.NewReader(out))
	if err != nil {
		return nil, fmt.Errorf("diff: %w", err)
	}
	untracked, err := git(ctx, root, "ls-files", "-z", "--others", "--exclude-standard", "--full-name")
	if err != nil {
		return nil, fmt.Errorf("diff: git ls-files: %w", err)
	}
	c := &Changes{Ref: ref, lines: make(map[string][]Range), whole: make(map[string]bool)}
	for name, rs := range files {
		if len(rs) > 0 {
			c.lines[canonical(filepath.Join(root, filepath.FromSlash(name)))] = rs
		}
	}
	for _, name := range strings.Split(string(untracked), "\x00") {
		if name != "" {
			c.whole[canonical(filepath.Join(root, filepath.FromSlash(name)))] = true
		}
	}
	return c, nil
}

// git runs one read-only git command and returns its stdout.
func git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, firstLine(msg))
		}
		return nil, err
	}
	return out, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// canonical returns the absolute path with symlinks resolved (e.g. macOS
// /var → /private/var), or the cleaned path if that fails.
func canonical(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return filepath.Clean(path)
}

// Parse reads the output of `git diff --unified=0` (with a/ and b/
// prefixes) and returns the changed line ranges of the new version per
// file, keyed by the slash-separated path relative to the repository
// root. Deleted files are omitted; a hunk that only deletes lines changes
// no line of the new version. Ranges are sorted and merged.
func Parse(r io.Reader) (map[string][]Range, error) {
	files := make(map[string][]Range)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
	var cur string  // current file ("" while unknown or deleted)
	inHunk := false // content lines follow; they may start with "+++"
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "diff --git "), strings.HasPrefix(line, "diff --cc "), strings.HasPrefix(line, "diff --combined "):
			cur, inHunk = "", false
		case !inHunk && strings.HasPrefix(line, "+++ "):
			name, err := unquote(strings.TrimPrefix(line, "+++ "))
			if err != nil {
				return nil, err
			}
			switch {
			case name == "/dev/null":
				cur = ""
			case strings.HasPrefix(name, "b/"):
				cur = name[2:]
			default:
				return nil, fmt.Errorf("unexpected file header %q", line)
			}
		case strings.HasPrefix(line, "@@"):
			inHunk = true
			rg, err := hunkRange(line)
			if err != nil {
				return nil, err
			}
			if cur != "" && rg.To >= rg.From {
				files[cur] = append(files[cur], rg)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	for name, rs := range files {
		files[name] = merge(rs)
	}
	return files, nil
}

// unquote handles git's C-style quoting of unusual file names.
func unquote(s string) (string, error) {
	if !strings.HasPrefix(s, `"`) {
		return s, nil
	}
	u, err := strconv.Unquote(s)
	if err != nil {
		return "", fmt.Errorf("cannot unquote file name %s: %w", s, err)
	}
	return u, nil
}

// hunkRange parses "@@ -a[,b] +c[,d] @@ …" into the new-side range c..c+d-1
// (d defaults to 1; d == 0 yields an empty range).
func hunkRange(line string) (Range, error) {
	bad := fmt.Errorf("malformed hunk header %q", line)
	fields := strings.Fields(line)
	if len(fields) < 4 || fields[0] != "@@" || !strings.HasPrefix(fields[2], "+") {
		return Range{}, bad
	}
	start, count, ok := strings.Cut(fields[2][1:], ",")
	c, err := strconv.Atoi(start)
	if err != nil || c < 0 {
		return Range{}, bad
	}
	n := 1
	if ok {
		if n, err = strconv.Atoi(count); err != nil || n < 0 {
			return Range{}, bad
		}
	}
	return Range{From: c, To: c + n - 1}, nil
}

func merge(rs []Range) []Range {
	sort.Slice(rs, func(i, j int) bool { return rs[i].From < rs[j].From })
	out := rs[:0]
	for _, r := range rs {
		if n := len(out); n > 0 && r.From <= out[n-1].To+1 {
			out[n-1].To = max(out[n-1].To, r.To)
			continue
		}
		out = append(out, r)
	}
	return out
}
