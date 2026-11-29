package cli

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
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
//   - *_test.go files are handled exactly like -tests with these files
//     (owner decision 2026-11-29, see resolveTestPaths): their packages run
//     only the Test functions they declare (intersected with -run), and
//     the module code these tests execute is mutated, in any package. They
//     cannot be mixed with directories or package patterns;
//   - an existing directory selects the package in it;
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

	var files, others []string
	for _, arg := range args {
		if strings.HasSuffix(arg, "_test.go") {
			files = append(files, arg)
		} else {
			others = append(others, arg)
		}
	}
	if len(files) > 0 {
		if len(others) > 0 {
			return target{}, fmt.Errorf("cannot mix *_test.go files (%s) with directories or package patterns (%s); "+
				"the Test functions of the files would also filter the tests of the other packages, run them separately",
				strings.Join(files, ", "), strings.Join(others, ", "))
		}
		return resolveTestPaths(base, files, run, "")
	}

	var dirs []selection
	var patterns []string
	for _, arg := range args {
		path := absPath(base, arg)
		fi, err := os.Stat(path)
		switch {
		case err != nil:
			patterns = append(patterns, arg)
		case fi.IsDir():
			dirs = append(dirs, selection{dir: path})
		default:
			return target{}, fmt.Errorf("%s: expected a *_test.go file, a directory or a package pattern", arg)
		}
	}
	return buildTarget(base, dirs, patterns, nil, run)
}

// resolveTests interprets the -tests list, relative to base. The user picks
// tests, not code:
//
//   - a directory selects every test package below it (recursively, like
//     dir/...); it must contain at least one *_test.go file;
//   - a *_test.go file selects its package and only the Test functions it
//     declares (intersected with -run).
//
// Files and directories cannot be mixed: the -run filter built from the
// files' Test functions would also filter the directories' tests. Every
// path must exist and lie in the same module. All checks happen here, so a
// wrong path fails before discovery and the baseline. Which code gets
// mutants is decided later by the baseline coverage (-coverpkg covers the
// whole module), so tests in their own folder mutate the code they call.
func resolveTests(base string, paths []string, run string) (target, error) {
	base, err := filepath.Abs(base)
	if err != nil {
		return target{}, err
	}
	if len(paths) == 0 {
		return target{}, errors.New("-tests: no test file or directory given")
	}
	return resolveTestPaths(base, paths, run, "-tests ")
}

// resolveTestPaths implements resolveTests for an absolute base; it also
// handles positional *_test.go arguments. prefix ("-tests " or "") starts
// every error message.
func resolveTestPaths(base string, paths []string, run, prefix string) (target, error) {
	var sel []selection
	var dirArgs, fileArgs, tests []string
	for _, arg := range paths {
		path := absPath(base, arg)
		fi, err := os.Stat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return target{}, fmt.Errorf("%s%s: no such file or directory", prefix, arg)
		case err != nil:
			return target{}, fmt.Errorf("%s%s: %w", prefix, arg, err)
		case fi.IsDir():
			ok, err := hasTestFiles(path)
			if err != nil {
				return target{}, fmt.Errorf("%s%s: %w", prefix, arg, err)
			}
			if !ok {
				return target{}, fmt.Errorf("%s%s: no *_test.go file in this directory or below "+
					"(like go's ./..., testdata, vendor, directories starting with . or _ and nested modules are not searched)", prefix, arg)
			}
			sel = append(sel, selection{dir: path, recursive: true})
			dirArgs = append(dirArgs, arg)
		case strings.HasSuffix(path, "_test.go"):
			names, err := testNames(path)
			if err != nil {
				return target{}, fmt.Errorf("%s%s: %w", prefix, arg, err)
			}
			if len(names) == 0 {
				return target{}, fmt.Errorf("%s%s: declares no Test functions", prefix, arg)
			}
			sel = append(sel, selection{dir: filepath.Dir(path)})
			fileArgs = append(fileArgs, arg)
			tests = append(tests, names...)
		default:
			return target{}, fmt.Errorf("%s%s: expected a *_test.go file or a directory of tests", prefix, arg)
		}
	}
	if len(dirArgs) > 0 && len(fileArgs) > 0 {
		return target{}, fmt.Errorf("%scannot mix *_test.go files (%s) and directories (%s); "+
			"the Test functions of the files would also filter the tests of the directories, run them separately",
			strings.TrimSpace(prefix)+sep(prefix), strings.Join(fileArgs, ", "), strings.Join(dirArgs, ", "))
	}
	t, err := buildTarget(base, sel, nil, tests, run)
	if err != nil && prefix != "" {
		return target{}, fmt.Errorf("%s: %w", strings.TrimSpace(prefix), err)
	}
	return t, err
}

// sep returns ": " after a non-empty -tests prefix.
func sep(prefix string) string {
	if prefix == "" {
		return ""
	}
	return ": "
}

// selection is a directory chosen by a path argument.
type selection struct {
	dir       string // absolute
	recursive bool   // dir/... instead of just the package in dir
}

// buildTarget turns the selected directories, plain package patterns and
// Test function names into a target. With directories, the go commands run
// in the root of the module containing them; all of them must be in the
// same module.
func buildTarget(base string, dirs []selection, patterns, tests []string, run string) (target, error) {
	if len(dirs) == 0 {
		return target{dir: base, patterns: patterns, run: run}, nil
	}

	root, err := moduleRoot(dirs[0].dir)
	if err != nil {
		return target{}, err
	}
	var out []string
	for _, d := range dirs {
		r, err := moduleRoot(d.dir)
		if err != nil {
			return target{}, err
		}
		if r != root {
			return target{}, fmt.Errorf("%s and %s belong to different modules", dirs[0].dir, d.dir)
		}
		p := relPattern(root, d.dir)
		switch {
		case d.recursive && p == ".":
			p = "./..."
		case d.recursive:
			p += "/..."
		}
		out = appendUnique(out, p)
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

// absPath returns arg as an absolute path, relative to base.
func absPath(base, arg string) string {
	if filepath.IsAbs(arg) {
		return arg
	}
	return filepath.Join(base, arg)
}

// hasTestFiles reports whether dir or a directory below it holds a
// *_test.go file that a dir/... pattern would test: like the go command,
// it skips testdata, vendor, directories and files starting with "." or
// "_", and nested modules (directories with their own go.mod).
func hasTestFiles(dir string) (bool, error) {
	found := false
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path == dir {
				return nil
			}
			if name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, "_test.go") && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_") {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found, err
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
