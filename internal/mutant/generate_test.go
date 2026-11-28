package mutant

import (
	"fmt"
	"go/types"
	"os"
	"path/filepath"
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
		name    string
		profile string
		warning string
	}{
		{"not executed", "mode: set\nexample.com/p/ok.go:3.25,5.2 1 1\n", "not executed by the selected tests"},
		{"executed", "mode: set\nexample.com/p/ok.go:3.25,5.2 1 1\nexample.com/p/bad.go:3.15,5.2 1 1\n", "its code is not mutated"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cov, err := coverage.Parse(strings.NewReader(tt.profile))
			if err != nil {
				t.Fatal(err)
			}
			var warnings []string
			ms, err := Generate(res, Options{
				Mutators: arith,
				Coverage: cov,
				Warnf:    func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) },
			})
			if err != nil {
				t.Fatalf("Generate failed on an unparsable file: %v", err)
			}
			if len(ms) != 1 || ms[0].RelFile != "ok.go" || ms[0].Before != "a + b" || !ms[0].Covered {
				t.Errorf("mutants = %+v, want only a + b in ok.go", ms)
			}
			if !strings.Contains(strings.Join(warnings, "\n"), "bad.go") || !strings.Contains(strings.Join(warnings, "\n"), tt.warning) {
				t.Errorf("warnings = %q, want one about bad.go containing %q", warnings, tt.warning)
			}
		})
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
