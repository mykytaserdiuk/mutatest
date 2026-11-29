package coverage

import (
	"strings"
	"testing"
)

const profile = `mode: set
example.com/m/a.go:3.24,5.2 1 1
example.com/m/a.go:7.24,9.2 1 0
example.com/m/b.go:1.1,2.10 1 0
example.com/m/b.go:1.1,2.10 1 1
`

func TestParseAndCovered(t *testing.T) {
	p, err := Parse(strings.NewReader(profile))
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != "set" {
		t.Errorf("Mode = %q, want set", p.Mode)
	}

	tests := []struct {
		file      string
		line, col int
		want      bool
	}{
		{"example.com/m/a.go", 4, 5, true},
		{"example.com/m/a.go", 3, 24, true},  // block start
		{"example.com/m/a.go", 5, 2, true},   // block end
		{"example.com/m/a.go", 3, 23, false}, // just before the block
		{"example.com/m/a.go", 8, 1, false},  // block never executed
		{"example.com/m/b.go", 2, 1, true},   // merged duplicate counts
		{"example.com/m/c.go", 1, 1, false},  // unknown file
	}
	for _, tt := range tests {
		if got := p.Covered(tt.file, tt.line, tt.col); got != tt.want {
			t.Errorf("Covered(%s, %d, %d) = %v, want %v", tt.file, tt.line, tt.col, got, tt.want)
		}
	}

	for file, want := range map[string]bool{
		"example.com/m/a.go": true,
		"example.com/m/b.go": true, // one of the duplicates was executed
		"example.com/m/c.go": false,
	} {
		if got := p.FileCovered(file); got != want {
			t.Errorf("FileCovered(%s) = %v, want %v", file, got, want)
		}
	}
	if q, _ := Parse(strings.NewReader("mode: set\nexample.com/m/d.go:1.1,2.1 1 0\n")); q.FileCovered("example.com/m/d.go") {
		t.Error("FileCovered = true for a file whose blocks were never executed")
	}
}

func TestParseMalformed(t *testing.T) {
	for _, in := range []string{
		"mode: set\nno-colon-here\n",
		"mode: set\nexample.com/m/a.go:x.y,1.2 1 1\n",
	} {
		if _, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("Parse(%q) succeeded, want error", in)
		}
	}
}

func TestBeyond(t *testing.T) {
	// Two test binaries (merged profile): block 1 runs only from init (same
	// count with and without tests), block 2 is executed by a test in the
	// second binary on top of init, block 3 only by a test, block 4 never.
	const withTests = `mode: atomic
example.com/m/a.go:1.1,2.2 1 3
example.com/m/a.go:4.1,5.2 1 1
example.com/m/a.go:7.1,8.2 1 2
example.com/m/a.go:10.1,11.2 1 0
example.com/m/a.go:1.1,2.2 1 3
example.com/m/a.go:4.1,5.2 1 4
example.com/m/a.go:7.1,8.2 1 0
example.com/m/a.go:10.1,11.2 1 0
`
	const initOnly = `mode: atomic
example.com/m/a.go:1.1,2.2 1 3
example.com/m/a.go:4.1,5.2 1 1
example.com/m/a.go:7.1,8.2 1 0
example.com/m/a.go:10.1,11.2 1 0
example.com/m/a.go:1.1,2.2 1 3
example.com/m/a.go:4.1,5.2 1 1
example.com/m/a.go:7.1,8.2 1 0
example.com/m/a.go:10.1,11.2 1 0
`
	w, err := Parse(strings.NewReader(withTests))
	if err != nil {
		t.Fatal(err)
	}
	i, err := Parse(strings.NewReader(initOnly))
	if err != nil {
		t.Fatal(err)
	}
	b := w.Beyond(i)
	tests := []struct {
		line int
		want bool
	}{
		{1, false}, // only init()
		{4, true},  // init() and a test
		{7, true},  // only a test
		{10, false},
	}
	for _, tt := range tests {
		if got := b.Covered("example.com/m/a.go", tt.line, 1); got != tt.want {
			t.Errorf("Beyond: Covered(line %d) = %v, want %v", tt.line, got, tt.want)
		}
	}
	if !b.FileCovered("example.com/m/a.go") || b.FileCovered("example.com/m/b.go") {
		t.Error("Beyond: FileCovered wrong")
	}
	// An init profile without the file: everything executed counts.
	empty, _ := Parse(strings.NewReader("mode: atomic\n"))
	if !w.Beyond(empty).Covered("example.com/m/a.go", 1, 1) {
		t.Error("Beyond(empty): block 1 not covered")
	}
}
