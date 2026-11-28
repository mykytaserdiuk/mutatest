package discover

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const listOutput = `
{"ImportPath":"example.com/m/a","Name":"a","Dir":"/src/a","GoFiles":["a.go"],"Export":"/cache/a","Module":{"Path":"example.com/m","Main":true,"Dir":"/src","GoVersion":"1.27.4"}}
{"ImportPath":"fmt","Name":"fmt","Standard":true,"Export":"/cache/fmt"}
{"ImportPath":"example.com/dep","Name":"dep","Dir":"/mod/dep","GoFiles":["dep.go"],"Export":"/cache/dep","Module":{"Path":"example.com/dep","Main":false,"Dir":"/mod/dep"}}
{"ImportPath":"example.com/m/b","Name":"b","Dir":"/src/b","GoFiles":["b.go"],"Export":"/cache/b","Module":{"Path":"example.com/m","Main":true,"Dir":"/src"}}
{"ImportPath":"example.com/m/b [example.com/m/b.test]","Name":"b","Dir":"/src/b","ForTest":"example.com/m/b","Deps":["example.com/m/a","fmt"],"Module":{"Path":"example.com/m","Main":true,"Dir":"/src"}}
{"ImportPath":"example.com/m/b_test [example.com/m/b.test]","Name":"b_test","Dir":"/src/b","ForTest":"example.com/m/b","Deps":["example.com/m/b [example.com/m/b.test]","example.com/dep"],"Module":{"Path":"example.com/m","Main":true,"Dir":"/src"}}
{"ImportPath":"example.com/m/b.test","Name":"main","Dir":"/src/b","Deps":["example.com/m/b"]}
`

func TestParse(t *testing.T) {
	res, err := parse(strings.NewReader(listOutput), "/src")
	if err != nil {
		t.Fatal(err)
	}
	if res.ModulePath != "example.com/m" || res.ModuleDir != "/src" || res.GoVersion != "1.27.4" {
		t.Errorf("module = %q in %q (go %q), want example.com/m in /src (go 1.27.4)", res.ModulePath, res.ModuleDir, res.GoVersion)
	}

	var got []string
	for _, p := range res.SortedPackages() {
		got = append(got, p.ImportPath)
	}
	if want := []string{"example.com/m/a", "example.com/m/b"}; !slices.Equal(got, want) {
		t.Errorf("packages = %v, want %v", got, want)
	}
	if got, want := res.Packages["example.com/m/a"].GoFiles, []string{filepath.Join("/src/a", "a.go")}; !slices.Equal(got, want) {
		t.Errorf("GoFiles = %v, want %v", got, want)
	}

	tests := map[string][]string{
		"example.com/m/a": {"example.com/m/b"},
		"example.com/m/b": {"example.com/m/b"},
		"example.com/dep": {"example.com/m/b"},
		"example.com/m/c": nil,
	}
	for pkg, want := range tests {
		if got := res.Affected(pkg); !slices.Equal(got, want) {
			t.Errorf("Affected(%s) = %v, want %v", pkg, got, want)
		}
	}
}

// In a go.work workspace several modules have Main == true; only the module
// containing the working directory may be mutated.
func TestParseWorkspaceSelectsModuleOfDir(t *testing.T) {
	const workspace = `
{"ImportPath":"example.com/m/a","Name":"a","Dir":"/src/a","GoFiles":["a.go"],"Module":{"Path":"example.com/m","Main":true,"Dir":"/src"}}
{"ImportPath":"example.com/other","Name":"other","Dir":"/other","GoFiles":["o.go"],"Module":{"Path":"example.com/other","Main":true,"Dir":"/other"}}
{"ImportPath":"example.com/m/nested/x","Name":"x","Dir":"/src/nested/x","GoFiles":["x.go"],"Module":{"Path":"example.com/m/nested","Main":true,"Dir":"/src/nested"}}
`
	tests := []struct {
		dir, module string
		pkgs        []string
	}{
		{"/src", "example.com/m", []string{"example.com/m/a"}},
		{"/src/a", "example.com/m", []string{"example.com/m/a"}},
		{"/other", "example.com/other", []string{"example.com/other"}},
		{"/src/nested/x", "example.com/m/nested", []string{"example.com/m/nested/x"}},
	}
	for _, tt := range tests {
		res, err := parse(strings.NewReader(workspace), tt.dir)
		if err != nil {
			t.Fatalf("dir %s: %v", tt.dir, err)
		}
		var got []string
		for _, p := range res.SortedPackages() {
			got = append(got, p.ImportPath)
		}
		if res.ModulePath != tt.module || !slices.Equal(got, tt.pkgs) {
			t.Errorf("dir %s: module %s with %v, want %s with %v", tt.dir, res.ModulePath, got, tt.module, tt.pkgs)
		}
	}
	if _, err := parse(strings.NewReader(workspace), "/elsewhere"); err == nil {
		t.Error("dir outside all modules accepted")
	}
}

func TestParseRejectsPackageErrors(t *testing.T) {
	_, err := parse(strings.NewReader(`{"ImportPath":"example.com/m/x","Error":{"Err":"boom"}}`), "/src")
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want package error", err)
	}
}

func TestParseRequiresMainModule(t *testing.T) {
	_, err := parse(strings.NewReader(`{"ImportPath":"fmt","Standard":true}`), "/src")
	if err == nil {
		t.Fatal("expected an error when no main-module package matched")
	}
}

func TestLookupUsesImportMap(t *testing.T) {
	res, err := parse(strings.NewReader(listOutput), "/src")
	if err != nil {
		t.Fatal(err)
	}
	pkg := &Package{ImportMap: map[string]string{"alias": "example.com/m/missing"}}
	if _, err := res.Lookup(pkg)("alias"); err == nil || !strings.Contains(err.Error(), "example.com/m/missing") {
		t.Fatalf("err = %v, want lookup of mapped path", err)
	}
}
