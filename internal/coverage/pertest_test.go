package coverage

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSkipTests(t *testing.T) {
	tests := []struct {
		user  string
		names []string
		want  string
	}{
		{"", nil, ""},
		{"TestSlow", nil, "TestSlow"},
		{"", []string{"TestB", "TestA"}, "^(TestA|TestB)$"},
		{"TestSlow", []string{"TestA"}, "TestSlow|^(TestA)$"},
		// Subtest patterns of the user stay one alternative of their own.
		{"TestX/slow", []string{"TestA"}, "TestX/slow|^(TestA)$"},
		{"", []string{"Example_x.y"}, `^(Example_x\.y)$`},
	}
	for _, tt := range tests {
		if got := SkipTests(tt.user, tt.names); got != tt.want {
			t.Errorf("SkipTests(%q, %v) = %q, want %q", tt.user, tt.names, got, tt.want)
		}
	}
}

func mustProfile(t *testing.T, s string) *Profile {
	t.Helper()
	p, err := Parse(strings.NewReader("mode: set\n" + s))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSelect(t *testing.T) {
	const file = "m/lib/a.go"
	line5 := mustProfile(t, "m/lib/a.go:5.1,6.10 1 1\nm/lib/a.go:8.1,9.10 1 0\n")
	line8 := mustProfile(t, "m/lib/a.go:5.1,6.10 1 0\nm/lib/a.go:8.1,9.10 1 1\n")
	both := mustProfile(t, "m/lib/a.go:5.1,6.10 1 1\nm/lib/a.go:8.1,9.10 1 1\n")
	pt := &PerTest{Packages: map[string]*PackageTests{
		"m/a": {Listed: []string{"TestA5", "TestA8", "TestASkipped"}, Tests: map[string]*Profile{"TestA5": line5, "TestA8": line8}},
		"m/b": {Listed: []string{"TestB"}, Tests: map[string]*Profile{"TestB": both}},
		"m/c": {Listed: []string{"TestC8"}, Tests: map[string]*Profile{"TestC8": line8}},
		"m/e": {Listed: []string{"TestE"}, Err: errors.New("TestE fails when run alone")},
		"m/n": {}, // no test ran in m/n
	}}

	tests := []struct {
		name     string
		pt       *PerTest
		pkgs     []string
		line     int
		skip     string
		wantOK   bool
		wantPkgs []string
		wantTest []string
		wantSkip string
	}{
		{name: "nil", pt: nil, pkgs: []string{"m/a"}, line: 5},
		{name: "one test", pt: pt, pkgs: []string{"m/a"}, line: 5, wantOK: true,
			wantPkgs: []string{"m/a"}, wantTest: []string{"TestA5"}, wantSkip: "^(TestA8|TestASkipped)$"},
		{name: "user skip kept", pt: pt, pkgs: []string{"m/a"}, line: 8, skip: "TestSlow", wantOK: true,
			wantPkgs: []string{"m/a"}, wantTest: []string{"TestA8"}, wantSkip: "TestSlow|^(TestA5|TestASkipped)$"},
		// m/c's test does not reach line 5: the package is not run at all.
		{name: "package dropped", pt: pt, pkgs: []string{"m/a", "m/b", "m/c"}, line: 5, wantOK: true,
			wantPkgs: []string{"m/a", "m/b"}, wantTest: []string{"TestA5", "TestB"}, wantSkip: "^(TestA8|TestASkipped)$"},
		{name: "several packages", pt: pt, pkgs: []string{"m/a", "m/c"}, line: 8, wantOK: true,
			wantPkgs: []string{"m/a", "m/c"}, wantTest: []string{"TestA8", "TestC8"}, wantSkip: "^(TestA5|TestASkipped)$"},
		// A package without running tests stays (its init may still fail the run).
		{name: "package without tests kept", pt: pt, pkgs: []string{"m/a", "m/n"}, line: 5, wantOK: true,
			wantPkgs: []string{"m/a", "m/n"}, wantTest: []string{"TestA5"}, wantSkip: "^(TestA8|TestASkipped)$"},
		{name: "no covering test", pt: pt, pkgs: []string{"m/a", "m/n"}, line: 20},
		{name: "only package without tests", pt: pt, pkgs: []string{"m/n"}, line: 5},
		{name: "package with error", pt: pt, pkgs: []string{"m/a", "m/e"}, line: 5},
		{name: "unknown package", pt: pt, pkgs: []string{"m/a", "m/x"}, line: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sel, ok := tt.pt.Select(tt.pkgs, file, tt.line, 3, tt.skip)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v (%+v)", ok, tt.wantOK, sel)
			}
			if !ok {
				return
			}
			if !slices.Equal(sel.Packages, tt.wantPkgs) || !slices.Equal(sel.Tests, tt.wantTest) || sel.Skip != tt.wantSkip {
				t.Errorf("Select = %+v, want packages %v tests %v skip %q", sel, tt.wantPkgs, tt.wantTest, tt.wantSkip)
			}
		})
	}
}

// TestRunPerTest records the coverage of every test of testdata/calc.
func TestRunPerTest(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs a test binary")
	}
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "calc"))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		run, skip string
		wantRan   []string
	}{
		{wantRan: []string{"TestAdd", "TestBoth", "TestEnabled", "TestGreeting", "TestIsAdult", "TestMax", "TestSumTo"}},
		{run: "TestMax|TestAdd", wantRan: []string{"TestAdd", "TestMax"}},
		{skip: "TestMax", wantRan: []string{"TestAdd", "TestBoth", "TestEnabled", "TestGreeting", "TestIsAdult", "TestSumTo"}},
		// A subtest pattern cannot narrow the list; tests without a match run nothing.
		{run: "TestMax/none", wantRan: []string{"TestMax"}},
		{run: "TestNone"},
	}
	for _, tt := range tests {
		t.Run(tt.run+"_"+tt.skip, func(t *testing.T) {
			pt, err := RunPerTest(context.Background(), PerTestConfig{
				Dir:      dir,
				Run:      tt.run,
				Skip:     tt.skip,
				CoverPkg: "example.com/calc/...",
				Packages: []TestPackage{{ImportPath: "example.com/calc", Dir: dir}},
				TmpDir:   t.TempDir(),
				Workers:  4,
			})
			if err != nil {
				t.Fatal(err)
			}
			pd := pt.Packages["example.com/calc"]
			if pd == nil || pd.Err != nil {
				t.Fatalf("package data = %+v", pd)
			}
			var ran []string
			for name := range pd.Tests {
				ran = append(ran, name)
			}
			slices.Sort(ran)
			if !slices.Equal(ran, tt.wantRan) {
				t.Fatalf("tests with coverage = %v, want %v", ran, tt.wantRan)
			}
			// calc.go:12 is the body of Max: only TestMax reaches it.
			if p := pd.Tests["TestMax"]; p != nil && !p.Covered("example.com/calc/calc.go", 12, 5) {
				t.Error("TestMax does not cover Max")
			}
			if p := pd.Tests["TestAdd"]; p != nil && p.Covered("example.com/calc/calc.go", 12, 5) {
				t.Error("TestAdd covers Max")
			}
		})
	}
}

func TestRunPerTestBuildError(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test -c")
	}
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "calc"))
	if err != nil {
		t.Fatal(err)
	}
	pt, err := RunPerTest(context.Background(), PerTestConfig{
		Dir:      dir,
		CoverPkg: "example.com/calc/...",
		Packages: []TestPackage{{ImportPath: "example.com/nosuchpkg", Dir: dir}},
		TmpDir:   t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if pd := pt.Packages["example.com/nosuchpkg"]; pd == nil || pd.Err == nil {
		t.Fatalf("package data = %+v, want an error", pd)
	}
	if _, ok := pt.Select([]string{"example.com/nosuchpkg"}, "example.com/calc/calc.go", 12, 5, ""); ok {
		t.Error("Select succeeded for a package without per-test data")
	}
}
