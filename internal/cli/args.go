package cli

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// target is what the positional arguments select.
type target struct {
	dir      string   // working directory for all go commands
	patterns []string // package patterns, relative to dir
	run      string   // -run regexp passed to go test
	tests    []string // tests selected via _test.go arguments (for logging)
}

// resolveTargets interprets the positional arguments, relative to base:
//
//   - an existing directory selects the package in it;
//   - an existing *_test.go file selects its package and restricts the run
//     to the Test functions declared in that file (intersected with -run);
//   - anything else is passed to go as a package pattern (./..., import path).
//
// When directories or files are given, the go commands run in the root of
// the module containing them, so paths into another module (for example
// testdata/calc, which has its own go.mod) work from anywhere.
func resolveTargets(base string, args []string, run string) (target, error) {
	base, err := filepath.Abs(base)
	if err != nil {
		return target{}, err
	}

	var dirs, patterns, tests []string
	for _, arg := range args {
		path := arg
		if !filepath.IsAbs(path) {
			path = filepath.Join(base, arg)
		}
		fi, err := os.Stat(path)
		switch {
		case err != nil:
			patterns = append(patterns, arg)
		case fi.IsDir():
			dirs = append(dirs, path)
			tree[path] = recursive
		case strings.HasSuffix(path, "_test.go"):
			names, err := testNames(path)
			if err != nil {
				return target{}, err
			}
			if len(names) == 0 {
				return target{}, fmt.Errorf("%s declares no Test functions", arg)
			}
			dirs = append(dirs, filepath.Dir(path))
			tests = append(tests, names...)
		default:
			return target{}, fmt.Errorf("%s: expected a *_test.go file, a directory or a package pattern", arg)
		}
	}

	if len(dirs) == 0 {
		return target{dir: base, patterns: patterns, run: run}, nil
	}

	root, err := moduleRoot(dirs[0])
	if err != nil {
		return target{}, err
	}
	var out []string
	for _, d := range dirs {
		r, err := moduleRoot(d)
		if err != nil {
			return target{}, err
		}
		if r != root {
			return target{}, fmt.Errorf("%s and %s belong to different modules", dirs[0], d)
		}
		out = appendUnique(out, relPattern(root, d))
	}
	// Relative patterns such as ./... were meant relative to base.
	for _, p := range patterns {
		if strings.HasPrefix(p, ".") {
			rel, err := filepath.Rel(root, filepath.Join(base, p))
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return target{}, fmt.Errorf("pattern %s is outside the module at %s", p, root)
			}
			p = relPattern(root, filepath.Join(root, rel))
		}
		out = appendUnique(out, p)
	}

	t := target{dir: root, patterns: out, run: run}
	if len(tests) > 0 {
		if t.tests, err = filterTests(tests, run); err != nil {
			return target{}, err
		}
		t.run = exactRun(t.tests)
	}
	return t, nil
}

// testNames returns the names of the Test functions declared in a test file.
func testNames(path string) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if ok && fd.Recv == nil && fd.Type.Params.NumFields() == 1 && isTestName(fd.Name.Name) {
			names = append(names, fd.Name.Name)
		}
	}
	return names, nil
}

// isTestName mirrors the go test rule: "Test" followed by nothing or by a
// character that is not a lower-case letter. TestMain is not a test.
func isTestName(name string) bool {
	rest, ok := strings.CutPrefix(name, "Test")
	if !ok || name == "TestMain" {
		return false
	}
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return !unicode.IsLower(r)
}

// filterTests keeps the tests matching the user's -run regexp (if any).
func filterTests(tests []string, run string) ([]string, error) {
	slices.Sort(tests)
	tests = slices.Compact(tests)
	if run == "" {
		return tests, nil
	}
	if strings.Contains(run, "/") {
		return nil, errors.New("-run with subtest patterns cannot be combined with test files")
	}
	re, err := regexp.Compile(run)
	if err != nil {
		return nil, fmt.Errorf("-run: %w", err)
	}
	var out []string
	for _, name := range tests {
		if re.MatchString(name) {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no test in the given files matches -run %q", run)
	}
	return out, nil
}

func exactRun(tests []string) string {
	quoted := make([]string, len(tests))
	for i, name := range tests {
		quoted[i] = regexp.QuoteMeta(name)
	}
	return "^(" + strings.Join(quoted, "|") + ")$"
}

// moduleRoot returns the nearest directory at or above dir with a go.mod.
func moduleRoot(dir string) (string, error) {
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", fmt.Errorf("no go.mod found for %s", dir)
		}
		d = parent
	}
}

// relPattern turns path (inside root) into a "./..." style package pattern.
func relPattern(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return "."
	}
	return "./" + filepath.ToSlash(rel)
}

func appendUnique(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}
