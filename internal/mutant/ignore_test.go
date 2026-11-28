package mutant

import (
	"go/parser"
	"go/token"
	"testing"
)

const ignoreSrc = `package p

func f(a, b int) int {
	x := a + b //mutatest:ignore
	y := a - b //mutatest:ignore arith,relational
	//mutatest:ignore
	z := a * b
	w := a / b //mutatest:ignore equivalent mutant
	v := a % b // mutatest:ignore (space: not a directive)
	return x + y + z + w + v
}
`

func TestParseIgnores(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", ignoreSrc, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	ig := parseIgnores(fset, f, []byte(ignoreSrc))

	tests := []struct {
		line int
		id   string
		want bool
	}{
		{4, "arith", true},      // trailing directive, all mutators
		{4, "const-num", true},  //
		{5, "arith", true},      // listed
		{5, "relational", true}, // listed
		{5, "equality", false},  // not listed
		{6, "arith", false},     // the directive line itself
		{7, "arith", true},      // line after a standalone directive
		{8, "logical", true},    // free-form reason means all mutators
		{9, "arith", false},     // "// mutatest:ignore" is not a directive
		{10, "arith", false},    //
	}
	for _, tt := range tests {
		if got := ig.match(tt.line, tt.id); got != tt.want {
			t.Errorf("match(%d, %s) = %v, want %v", tt.line, tt.id, got, tt.want)
		}
	}
	if ig.file {
		t.Error("file-level ignore detected without directive")
	}
}

func TestParseIgnoresFile(t *testing.T) {
	src := "//mutatest:ignore-file\npackage p\n"
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	if ig := parseIgnores(fset, f, []byte(src)); !ig.file || !ig.match(100, "arith") {
		t.Error("ignore-file not honored")
	}
}
