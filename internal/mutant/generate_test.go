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

// A type error inside a file that gets no mutants (not executed, or not
// parsable) must not produce a warning; one in a mutated file must (B15).
func TestGenerateTypeErrorsOnlyFromMutatedFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	ok := write("ok.go", "package p\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n")
	// Parse error (stray brace) plus a type error in the partial AST.
	gen := write("gen.go", "package p\n\nfunc Broken() int {\n\treturn undefinedName\n}\n}\n")
	// Parses, but has a type error; executed or not depending on the case.
	typo := write("typo.go", "package p\n\nfunc Typo() int {\n\treturn alsoUndefined\n}\n")
	pkg := &discover.Package{ImportPath: "example.com/p", Name: "p", Dir: dir, GoFiles: []string{gen, ok, typo}}
	res := &discover.Result{ModulePath: "example.com/p", ModuleDir: dir, Packages: map[string]*discover.Package{pkg.ImportPath: pkg}}
	arith, _ := mutator.Select([]string{"arith"})

	tests := []struct {
		name, profile string
		wantWarning   bool
	}{
		{"errors only in skipped files", "mode: set\nexample.com/p/ok.go:3.25,5.2 1 1\n", false},
		{"error in a mutated file", "mode: set\nexample.com/p/ok.go:3.25,5.2 1 1\nexample.com/p/typo.go:3.18,5.2 1 1\n", true},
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
				t.Fatal(err)
			}
			if len(ms) != 1 || ms[0].Before != "a + b" {
				t.Errorf("mutants = %+v, want only a + b", ms)
			}
			joined := strings.Join(warnings, "\n")
			if got := strings.Contains(joined, "type-checking"); got != tt.wantWarning {
				t.Errorf("type-checking warning = %v, want %v; warnings: %q", got, tt.wantWarning, warnings)
			}
			if strings.Contains(joined, "undefinedName") {
				t.Errorf("warning about the skipped unparsable file: %q", warnings)
			}
		})
	}
}

// Different texts that zero the same constant return value are one
// behaviour (B1 verification): return-zero `return 0` vs const-num
// `return -0`, `int64(0)`, `(0)`, `0 * second`. Non-constant results are
// not merged.
func TestGenerateMergesEqualConstantResults(t *testing.T) {
	dir := t.TempDir()
	src := `package p

const second = 1000

func Neg() int { return -1 }

func Conv() int64 { return int64(5) }

func Paren() int { return (5) }

func Mul() int { return 5 * second }

func Var(x int) int { return 5 + x }
`
	path := filepath.Join(dir, "p.go")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := &discover.Package{ImportPath: "example.com/p", Name: "p", Dir: dir, GoFiles: []string{path}}
	res := &discover.Result{ModulePath: "example.com/p", ModuleDir: dir, Packages: map[string]*discover.Package{pkg.ImportPath: pkg}}
	muts, _ := mutator.Select([]string{"const-num", "return-zero"})
	ms, err := Generate(res, Options{Mutators: muts})
	if err != nil {
		t.Fatal(err)
	}
	perFunc := make(map[string][]string)
	for _, m := range ms {
		fn := map[int]string{5: "Neg", 7: "Conv", 9: "Paren", 11: "Mul", 13: "Var"}[m.Line]
		perFunc[fn] = append(perFunc[fn], m.Mutator+" "+m.After)
	}
	want := map[string][]string{
		// The first mutant in report order is kept (lower offset, then
		// mutator name), so sometimes return-zero, sometimes const-num.
		"Neg":   {"return-zero return 0", "const-num -2"},
		"Conv":  {"return-zero return 0", "const-num int64(6)"},
		"Paren": {"return-zero return 0", "const-num (6)"},
		"Mul":   {"const-num 0 * second", "const-num 6 * second"},
		"Var":   {"const-num 0 + x", "const-num 6 + x", "return-zero return 0"}, // not constant: all distinct
	}
	for fn, w := range want {
		if !slices.Equal(perFunc[fn], w) {
			t.Errorf("%s: mutants = %q, want %q", fn, perFunc[fn], w)
		}
	}
}

func TestMatchFile(t *testing.T) {
	tests := []struct {
		patterns []string
		rel      string
		want     bool
	}{
		{[]string{"energymanagement.go"}, "energymanagement.go", true},
		{[]string{"energymanagement.go"}, "sub/energymanagement.go", true}, // base name in any directory
		{[]string{"energymanagement.go"}, "energymanagement_test.go", false},
		{[]string{"energymanagement.go"}, "cron.go", false},
		{[]string{"energy*.go"}, "energyflow.go", true},
		{[]string{"internal/parser/*.go"}, "internal/parser/p.go", true},
		{[]string{"internal/parser/*.go"}, "internal/parser/sub/p.go", false}, // * does not cross "/"
		{[]string{"internal/parser/*.go"}, "parser/p.go", false},              // with "/": whole relative path
		{[]string{"a.go", "b.go"}, "b.go", true},
		{nil, "a.go", false},
	}
	for _, tt := range tests {
		if got := MatchFile(tt.patterns, tt.rel); got != tt.want {
			t.Errorf("MatchFile(%q, %q) = %v, want %v", tt.patterns, tt.rel, got, tt.want)
		}
	}
	if err := ValidateFilePatterns([]string{"ok.go", "x[.go"}); err == nil {
		t.Error("malformed pattern accepted")
	}
}

func TestGenerateFilesFilter(t *testing.T) {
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
	pkg := &discover.Package{ImportPath: "example.com/m", Name: "m", Dir: dir, GoFiles: []string{
		write("a.go", "package m\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n"),
		write("b.go", "package m\n\nfunc Mul(a, b int) int {\n\treturn a * b\n}\n"),
		// Excluded by the filter and not parsable: must not even warn.
		write("c.go", "package m\n\nfunc X( {\n\treturn 1 + 2\n}\n"),
	}}
	res := &discover.Result{ModulePath: "example.com/m", ModuleDir: dir, Packages: map[string]*discover.Package{pkg.ImportPath: pkg}}
	arith, _ := mutator.Select([]string{"arith"})

	for _, tt := range []struct {
		files []string
		want  []string
	}{
		{[]string{"b.go"}, []string{"b.go a * b"}},
		{[]string{"a.go", "b.go"}, []string{"a.go a + b", "b.go a * b"}},
	} {
		var warnings []string
		ms, err := Generate(res, Options{
			Mutators: arith,
			Files:    tt.files,
			Warnf:    func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) },
		})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range ms {
			got = append(got, m.RelFile+" "+m.Before)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("files=%q: mutants = %q, want %q", tt.files, got, tt.want)
		}
		if len(warnings) > 0 {
			t.Errorf("files=%q: warnings about excluded files: %q", tt.files, warnings)
		}
	}

	if _, err := Generate(res, Options{Mutators: arith, Files: []string{"nope.go"}}); err == nil || !strings.Contains(err.Error(), "matches no Go file") {
		t.Errorf("filter without match: err = %v", err)
	}
	if _, err := Generate(res, Options{Mutators: arith, Files: []string{"x[.go"}}); err == nil {
		t.Error("malformed pattern accepted")
	}

	// Hints for the usual mistakes; each case must name its cause.
	for _, tt := range []struct {
		name  string
		files []string
		want  []string
		not   []string
	}{
		{"plain typo", []string{"nope.go"}, []string{"module root " + dir}, []string{"hint:"}},
		{"test file", []string{"a_test.go"}, []string{"test files are never mutated", "positional argument"}, []string{"outside"}},
		{"absolute inside module", []string{filepath.Join(dir, "sub", "z.go")}, []string{`use "sub/z.go"`}, []string{"outside", "never mutated"}},
		{"absolute test file outside module", []string{filepath.Join(filepath.Dir(dir), "other", "x_test.go")},
			[]string{"outside the module root", "test files are never mutated"}, []string{"use \""}},
	} {
		_, err := Generate(res, Options{Mutators: arith, Files: tt.files})
		if err == nil {
			t.Errorf("%s: no error", tt.name)
			continue
		}
		for _, w := range tt.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: error %q lacks %q", tt.name, err, w)
			}
		}
		for _, n := range tt.not {
			if strings.Contains(err.Error(), n) {
				t.Errorf("%s: error %q contains %q", tt.name, err, n)
			}
		}
	}
}
