package mutant

import (
	"bytes"
	"go/token"
	"strings"
	"testing"

	"mutatest/internal/coverage"
	"mutatest/internal/mutator"
)

func TestApply(t *testing.T) {
	src := []byte("return a < b\n")
	m := Mutant{ID: "x", Offset: 9, End: 10, Original: "<", Replacement: "<="}
	got, err := m.Apply(src)
	if err != nil {
		t.Fatal(err)
	}
	if want := "return a <= b\n"; string(got) != want {
		t.Errorf("Apply = %q, want %q", got, want)
	}
	if string(src) != "return a < b\n" {
		t.Errorf("Apply modified its input: %q", src)
	}
}

func TestApplyRejectsBadRanges(t *testing.T) {
	src := []byte("a < b")
	for _, m := range []Mutant{
		{ID: "out", Offset: 3, End: 10, Original: "b", Replacement: "c"},
		{ID: "neg", Offset: -1, End: 1, Original: "a", Replacement: "c"},
		{ID: "mismatch", Offset: 2, End: 3, Original: ">", Replacement: ">="},
	} {
		if _, err := m.Apply(src); err == nil {
			t.Errorf("Apply(%s) succeeded, want error", m.ID)
		}
	}
}

func TestShorten(t *testing.T) {
	if got := Shorten("a  <\n\t b"); got != "a < b" {
		t.Errorf("Shorten collapsed to %q", got)
	}
	long := strings.Repeat("x", 100)
	got := Shorten(long)
	if n := len([]rune(got)); n != maxSnippet || !strings.HasSuffix(got, "…") {
		t.Errorf("Shorten(long) = %q (%d runes)", got, n)
	}
}

func TestNewMutantTested(t *testing.T) {
	src := []byte("package p\n\nfunc f(x int) int {\n\treturn x + 1\n}\n")
	profile := func(t *testing.T, text string) *coverage.Profile {
		t.Helper()
		p, err := coverage.Parse(strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	covered := "mode: set\nm/p/p.go:3.19,5.2 1 1\n"
	notCovered := "mode: set\nm/p/p.go:3.19,5.2 1 0\n"
	tests := []struct {
		name                    string
		cov, tested             string // "" means nil profile
		wantCovered, wantTested bool
	}{
		{"no profiles", "", "", true, true},
		{"covered, no tested profile", covered, "", true, true},
		{"covered and tested", covered, covered, true, true},
		{"covered only by binaries without tests", covered, notCovered, true, false},
		{"not covered", notCovered, "", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fset := token.NewFileSet()
			f := fset.AddFile("p.go", -1, len(src))
			f.SetLinesForContent(src)
			fc := fileCtx{fset: fset, src: src, path: "/m/p/p.go", rel: "p/p.go", pkg: "m/p", coverKey: "m/p/p.go"}
			if tt.cov != "" {
				fc.cov = profile(t, tt.cov)
			}
			if tt.tested != "" {
				fc.tested = profile(t, tt.tested)
			}
			plus := bytes.IndexByte(src, '+')
			m := fc.newMutant("arith", mutator.Mutation{Start: f.Pos(plus), End: f.Pos(plus + 1), Replacement: "-"})
			if m.Covered != tt.wantCovered || m.Tested != tt.wantTested {
				t.Errorf("Covered, Tested = %v, %v; want %v, %v", m.Covered, m.Tested, tt.wantCovered, tt.wantTested)
			}
		})
	}
}
