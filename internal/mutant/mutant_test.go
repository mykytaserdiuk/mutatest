package mutant

import (
	"strings"
	"testing"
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
