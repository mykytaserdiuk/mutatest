package mutant

import (
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mutatest/internal/coverage"
	"mutatest/internal/discover"
	"mutatest/internal/mutator"
)

// A file that mutatest's go/parser rejects (e.g. syntax from a newer Go
// version than mutatest was built with) must not abort the run: it is
// skipped, and the other files of the package are still mutated.
func TestGenerateSkipsUnparsableFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"ok.go":  "package p\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n",
		"bad.go": "package p\n\nfunc Broken( {\n\treturn 1 + 2\n}\n",
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pkg := &discover.Package{
		ImportPath: "example.com/p",
		Name:       "p",
		Dir:        dir,
		GoFiles:    []string{filepath.Join(dir, "bad.go"), filepath.Join(dir, "ok.go")},
	}
	res := &discover.Result{ModulePath: "example.com/p", ModuleDir: dir, Packages: map[string]*discover.Package{pkg.ImportPath: pkg}}
	arith, err := mutator.Select([]string{"arith"})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		profile   string
		uncovered bool
		warning   bool
	}{
		{"not executed", "mode: set\nexample.com/p/ok.go:3.25,5.2 1 1\n", false, false}, // never mutated anyway: no noise
		{"not executed, -uncovered", "mode: set\nexample.com/p/ok.go:3.25,5.2 1 1\n", true, true},
		{"executed", "mode: set\nexample.com/p/ok.go:3.25,5.2 1 1\nexample.com/p/bad.go:3.15,5.2 1 1\n", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cov, err := coverage.Parse(strings.NewReader(tt.profile))
			if err != nil {
				t.Fatal(err)
			}
			var warnings []string
			ms, err := Generate(res, Options{
				Mutators:  arith,
				Coverage:  cov,
				Uncovered: tt.uncovered,
				Warnf:     func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) },
			})
			if err != nil {
				t.Fatalf("Generate failed on an unparsable file: %v", err)
			}
			if len(ms) != 1 || ms[0].RelFile != "ok.go" || ms[0].Before != "a + b" || !ms[0].Covered {
				t.Errorf("mutants = %+v, want only a + b in ok.go", ms)
			}
			if got := strings.Contains(strings.Join(warnings, "\n"), "bad.go"); got != tt.warning {
				t.Errorf("warnings = %q, want a warning about bad.go: %v", warnings, tt.warning)
			}
		})
	}
}

// Only code the selected tests execute is mutated; -uncovered restores the
// NOT_COVERED mutants. Packages without executed code are not analysed.
func TestGenerateOnlyExecutedCode(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	used := &discover.Package{ImportPath: "example.com/m/used", Name: "used", Dir: filepath.Join(dir, "used"), GoFiles: []string{
		write("used/a.go", "package used\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n\nfunc Sub(a, b int) int {\n\treturn a - b\n}\n"),
		write("used/b.go", "package used\n\nfunc Mul(a, b int) int {\n\treturn a * b\n}\n"),
	}}
	// Never executed and not even parsable: must not be parsed by default.
	idle := &discover.Package{ImportPath: "example.com/m/idle", Name: "idle", Dir: filepath.Join(dir, "idle"), GoFiles: []string{
		write("idle/x.go", "package idle\n\nfunc X( {\n\treturn 1 + 2\n}\n"),
	}}
	res := &discover.Result{ModulePath: "example.com/m", ModuleDir: dir, Packages: map[string]*discover.Package{
		used.ImportPath: used, idle.ImportPath: idle,
	}}
	cov, err := coverage.Parse(strings.NewReader("mode: set\nexample.com/m/used/a.go:3.25,5.2 1 1\nexample.com/m/used/a.go:7.25,9.2 1 0\nexample.com/m/used/b.go:3.25,5.2 1 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	arith, _ := mutator.Select([]string{"arith"})

	for _, uncovered := range []bool{false, true} {
		var warnings []string
		ms, err := Generate(res, Options{
			Mutators:  arith,
			Coverage:  cov,
			Uncovered: uncovered,
			Warnf:     func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) },
		})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range ms {
			got = append(got, fmt.Sprintf("%s %s %v", m.RelFile, m.Before, m.Covered))
		}
		want := []string{"used/a.go a + b true"}
		if uncovered {
			want = []string{"used/a.go a + b true", "used/a.go a - b false", "used/b.go a * b false"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("uncovered=%v: mutants = %q, want %q", uncovered, got, want)
		}
		if parsed := strings.Contains(strings.Join(warnings, "\n"), "idle"); parsed != uncovered {
			t.Errorf("uncovered=%v: warnings about the unexecuted package = %q", uncovered, warnings)
		}
	}
}

type panickingImporter struct{}

func (panickingImporter) Import(string) (*types.Package, error) { panic("unreachable") }
func (panickingImporter) ImportFrom(string, string, types.ImportMode) (*types.Package, error) {
	panic("export data version 5 is greater than maximum supported version 2")
}

func TestSafeImporterRecoversPanics(t *testing.T) {
	_, err := safeImporter{panickingImporter{}}.Import("errors")
	if err == nil || !strings.Contains(err.Error(), "export data version") {
		t.Errorf("err = %v, want the panic as an error", err)
	}
}

// Mutants that produce the same file are kept once (B1 in TODO.md).
func TestGenerateRemovesDuplicates(t *testing.T) {
	dir := t.TempDir()
	src := "package p\n\nfunc Five() int {\n\treturn 5\n}\n\nfunc Yes() bool {\n\treturn true //mutatest:ignore return-zero\n}\n"
	path := filepath.Join(dir, "p.go")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := &discover.Package{ImportPath: "example.com/p", Name: "p", Dir: dir, GoFiles: []string{path}}
	res := &discover.Result{ModulePath: "example.com/p", ModuleDir: dir, Packages: map[string]*discover.Package{pkg.ImportPath: pkg}}
	ms, err := Generate(res, Options{Mutators: mutator.All()})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	seen := make(map[string]bool)
	for _, m := range ms {
		got = append(got, fmt.Sprintf("%s %s→%s ignored=%v", m.Mutator, m.Before, m.After, m.Ignored))
		out, err := m.Apply([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if seen[string(out)] {
			t.Errorf("two mutants produce the same file; second: %s", m.ID)
		}
		seen[string(out)] = true
	}
	want := []string{
		"const-num return 5→return 0 ignored=false", // return-zero produces the same file
		"const-num return 5→return 6 ignored=false",
		"const-bool true→false ignored=true", // same file as the ignored return-zero mutant
	}
	if !slices.Equal(got, want) {
		t.Errorf("mutants:\n got  %q\n want %q", got, want)
	}
}
