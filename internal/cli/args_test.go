package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testFile = `package a

import "testing"

func TestOne(t *testing.T)   {}
func TestTwo(t *testing.T)   {}
func Testable(t *testing.T)  {} // not a test: lower-case after "Test"
func TestMain(m *testing.M)  {}
func helper(t *testing.T)    {}
func BenchmarkX(b *testing.B) {}
`

// newModule creates root/go.mod plus root/a/{a.go,a_test.go} and a nested
// module root/other with its own go.mod.
func newModule(t *testing.T) string {
	t.Helper()
	root := filepath.Clean(t.TempDir()) // TMPDIR may contain "//"; resolved paths are clean
	files := map[string]string{
		"go.mod":          "module example.com/m\n\ngo 1.22\n",
		"a/a.go":          "package a\n",
		"a/a_test.go":     testFile,
		"other/go.mod":    "module example.com/other\n\ngo 1.22\n",
		"other/o_test.go": "package other\n\nimport \"testing\"\n\nfunc TestO(t *testing.T) {}\n",
	}
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestResolveTargets(t *testing.T) {
	root := newModule(t)
	testPath := filepath.Join(root, "a", "a_test.go")

	tests := []struct {
		name     string
		base     string
		args     []string
		run      string
		dir      string
		patterns []string
		wantRun  string
	}{
		{"test file, absolute", t.TempDir(), []string{testPath}, "", root, []string{"./a"}, "^(TestOne|TestTwo)$"},
		{"test file, relative", root, []string{"a/a_test.go"}, "", root, []string{"./a"}, "^(TestOne|TestTwo)$"},
		{"test file with -run", root, []string{testPath}, "One", root, []string{"./a"}, "^(TestOne)$"},
		{"directory keeps -run", root, []string{"a"}, "X", root, []string{"./a"}, "X"},
		{"module root directory", filepath.Join(root, "a"), []string{".."}, "", root, []string{"."}, ""},
		{"plain pattern", root, []string{"./..."}, "", root, []string{"./..."}, ""},
		{"pattern rebased", filepath.Join(root, "a"), []string{".", "./..."}, "", root, []string{"./a", "./a/..."}, ""},
		{"nested module", root, []string{"other/o_test.go"}, "", filepath.Join(root, "other"), []string{"."}, "^(TestO)$"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveTargets(tt.base, tt.args, tt.run)
			if err != nil {
				t.Fatal(err)
			}
			if got.dir != tt.dir || !slices.Equal(got.patterns, tt.patterns) || got.run != tt.wantRun {
				t.Errorf("got dir=%s patterns=%v run=%q; want dir=%s patterns=%v run=%q",
					got.dir, got.patterns, got.run, tt.dir, tt.patterns, tt.wantRun)
			}
		})
	}
}

func TestResolveTargetsErrors(t *testing.T) {
	root := newModule(t)
	tests := []struct {
		name string
		args []string
		run  string
		want string
	}{
		{"non-test go file", []string{"a/a.go"}, "", "expected a *_test.go file"},
		{"no match for -run", []string{"a/a_test.go"}, "Nope", "no test in the given files"},
		{"subtest -run", []string{"a/a_test.go"}, "TestOne/x", "subtest"},
		{"different modules", []string{"a/a_test.go", "other/o_test.go"}, "", "different modules"},
		{"different modules, directories", []string{"a", "other"}, "", "different modules"},
		{"pattern outside module", []string{"other", "./..."}, "", "outside the module"},
		// *_test.go arguments are handled like -tests (owner decision 2026-11-29).
		{"missing test file", []string{"a/nope_test.go"}, "", "a/nope_test.go: no such file or directory"},
		{"test file and directory", []string{"a/a_test.go", "a"}, "", "cannot mix *_test.go files (a/a_test.go) with directories or package patterns (a)"},
		{"test file and pattern", []string{"./...", "a/a_test.go"}, "", "cannot mix"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := resolveTargets(root, tt.args, tt.run)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
			if err != nil && strings.Contains(err.Error(), "-tests") {
				t.Errorf("positional error mentions -tests: %v", err)
			}
		})
	}
}

func TestResolveTargetsWithoutGoMod(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x_test.go")
	if err := os.WriteFile(path, []byte("package x\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveTargets(dir, []string{path}, ""); err == nil || !strings.Contains(err.Error(), "no go.mod") {
		t.Errorf("err = %v, want missing go.mod", err)
	}
}

// addFiles writes files (relative path → content) below root.
func addFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// newTestsModule extends newModule with directories for -tests: a test
// suite in its own folder, a package without tests and a folder whose only
// tests are where go's ./... does not look.
func newTestsModule(t *testing.T) string {
	t.Helper()
	root := newModule(t)
	test := "package x\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {}\n"
	addFiles(t, root, map[string]string{
		"suite/unit/u_test.go":      test,
		"suite/deep/more/m_test.go": test,
		"empty/e.go":                "package empty\n",
		"hidden/h.go":               "package hidden\n",
		"hidden/testdata/t_test.go": test,
		"hidden/_skip/t_test.go":    test,
		"hidden/.dot/t_test.go":     test,
		"hidden/vendor/t_test.go":   test,
		"hidden/_t_test.go":         test,
		"hidden/nested/go.mod":      "module example.com/nested\n\ngo 1.22\n",
		"hidden/nested/n_test.go":   test,
		"notests/n_test.go":         "package n\n\nfunc helper() {}\n",
	})
	return root
}

func TestResolveTests(t *testing.T) {
	root := newTestsModule(t)
	tests := []struct {
		name     string
		base     string
		paths    []string
		run      string
		dir      string
		patterns []string
		wantRun  string
	}{
		{"directory is recursive", root, []string{"suite"}, "", root, []string{"./suite/..."}, ""},
		{"directory keeps -run", root, []string{"suite"}, "X", root, []string{"./suite/..."}, "X"},
		{"module root", filepath.Join(root, "a"), []string{".."}, "", root, []string{"./..."}, ""},
		{"absolute directory from elsewhere", t.TempDir(), []string{filepath.Join(root, "suite")}, "", root, []string{"./suite/..."}, ""},
		{"two directories", root, []string{"suite", "a", "suite"}, "", root, []string{"./suite/...", "./a/..."}, ""},
		{"nested module", root, []string{"other"}, "", filepath.Join(root, "other"), []string{"./..."}, ""},
		{"test file", root, []string{"a/a_test.go"}, "", root, []string{"./a"}, "^(TestOne|TestTwo)$"},
		{"test file with -run", root, []string{"a/a_test.go"}, "Two", root, []string{"./a"}, "^(TestTwo)$"},
		{"two test files", root, []string{"a/a_test.go", "suite/unit/u_test.go"}, "", root, []string{"./a", "./suite/unit"}, "^(TestOne|TestTwo|TestX)$"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveTests(tt.base, tt.paths, tt.run)
			if err != nil {
				t.Fatal(err)
			}
			if got.dir != tt.dir || !slices.Equal(got.patterns, tt.patterns) || got.run != tt.wantRun {
				t.Errorf("got dir=%s patterns=%v run=%q; want dir=%s patterns=%v run=%q",
					got.dir, got.patterns, got.run, tt.dir, tt.patterns, tt.wantRun)
			}
		})
	}
}

func TestResolveTestsErrors(t *testing.T) {
	root := newTestsModule(t)
	tests := []struct {
		name  string
		paths []string
		run   string
		want  string
	}{
		{"nothing", nil, "", "no test file or directory"},
		{"missing directory", []string{"nope"}, "", "-tests nope: no such file or directory"},
		{"missing test file", []string{"a/nope_test.go"}, "", "-tests a/nope_test.go: no such file or directory"},
		{"directory without tests", []string{"empty"}, "", "-tests empty: no *_test.go file"},
		{"tests only where ./... does not look", []string{"hidden"}, "", "-tests hidden: no *_test.go file"},
		{"non-test go file", []string{"a/a.go"}, "", "expected a *_test.go file or a directory"},
		{"file without Test functions", []string{"notests/n_test.go"}, "", "declares no Test functions"},
		{"file and directory", []string{"a/a_test.go", "suite"}, "", "cannot mix *_test.go files (a/a_test.go) and directories (suite)"},
		{"directory and file", []string{"suite", "a/a_test.go"}, "", "cannot mix"},
		{"different modules", []string{"a", "other"}, "", "different modules"},
		{"no match for -run", []string{"a/a_test.go"}, "Nope", "no test in the given files"},
		{"subtest -run with a file", []string{"a/a_test.go"}, "TestOne/x", "subtest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := resolveTests(root, tt.paths, tt.run)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestResolveTestsWithoutGoMod(t *testing.T) {
	dir := t.TempDir()
	addFiles(t, dir, map[string]string{"x/x_test.go": "package x\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {}\n"})
	for _, path := range []string{"x", "x/x_test.go"} {
		if _, err := resolveTests(dir, []string{path}, ""); err == nil || !strings.Contains(err.Error(), "no go.mod") {
			t.Errorf("%s: err = %v, want missing go.mod", path, err)
		}
	}
}

// A *_test.go positional argument is handled exactly like -tests with the
// same file (owner decision 2026-11-29).
func TestResolveTargetsTestFileLikeTests(t *testing.T) {
	root := newTestsModule(t)
	for _, args := range [][]string{
		{"a/a_test.go"},
		{"a/a_test.go", "suite/unit/u_test.go"},
		{filepath.Join(root, "suite", "deep", "more", "m_test.go")},
	} {
		for _, run := range []string{"", "X|One"} {
			pos, perr := resolveTargets(root, args, run)
			tst, terr := resolveTests(root, args, run)
			if perr != nil || terr != nil {
				t.Fatalf("%v -run %q: errors %v / %v", args, run, perr, terr)
			}
			if pos.dir != tst.dir || !slices.Equal(pos.patterns, tst.patterns) || pos.run != tst.run || !slices.Equal(pos.tests, tst.tests) {
				t.Errorf("%v -run %q: positional %+v, -tests %+v", args, run, pos, tst)
			}
		}
	}
	if _, err := resolveTargets(root, []string{"notests/n_test.go"}, ""); err == nil || !strings.Contains(err.Error(), "declares no Test functions") {
		t.Errorf("file without Test functions: err = %v", err)
	}
}
