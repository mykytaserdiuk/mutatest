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
	root := t.TempDir()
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
		{"different modules", []string{"a/a_test.go", "other"}, "", "different modules"},
		{"pattern outside module", []string{"other", "./..."}, "", "outside the module"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := resolveTargets(root, tt.args, tt.run)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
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
