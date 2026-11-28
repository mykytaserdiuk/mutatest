package mutator

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"
)

// mutations type-checks src (declarations of package p) and returns every
// mutation m proposes, formatted as "original→replacement".
func mutations(t *testing.T, m Mutator, src string) []string {
	t.Helper()
	full := "package p\n\n" + src
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", full, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Uses:  make(map[*ast.Ident]types.Object),
	}
	conf := types.Config{Importer: importer.Default()}
	if _, err := conf.Check("p", fset, []*ast.File{f}, info); err != nil {
		t.Fatalf("type check: %v", err)
	}
	var got []string
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		for _, mt := range m.Mutations(n, info) {
			s, e := fset.Position(mt.Start).Offset, fset.Position(mt.End).Offset
			got = append(got, full[s:e]+"→"+mt.Replacement)
		}
		return true
	})
	return got
}

func TestMutators(t *testing.T) {
	tests := []struct {
		name string
		m    Mutator
		src  string
		want []string
	}{
		{"arith add", Arith{}, `func f(a, b int) int { return a + b }`, []string{"+→-"}},
		{"arith sub", Arith{}, `func f(a, b int) int { return a - b }`, []string{"-→+"}},
		{"arith float div", Arith{}, `func f(a, b float64) float64 { return a / b }`, []string{"/→*"}},
		{"arith rem", Arith{}, `func f(a, b int) int { return a % b }`, []string{"%→*"}},
		{"arith string concat", Arith{}, `func f(a, b string) string { return a + b }`, nil},
		{"arith constant expr", Arith{}, `const c = 1 + 2`, nil},
		{"arith mul by zero", Arith{}, `func f(a int) int { return a * 0 }`, nil},
		{"arith named numeric", Arith{}, `type D int64; func f(a, b D) D { return a * b }`, []string{"*→/"}},
		{"relational", Relational{}, `func f(a, b int) bool { return a < b && a >= b }`, []string{"<→<=", ">=→>"}},
		{"relational strings", Relational{}, `func f(a, b string) bool { return a > b }`, []string{">→>="}},
		{"relational constant", Relational{}, `const c = 1 < 2`, nil},
		{"equality", Equality{}, `func f(a, b int) bool { return a == b || a != b }`, []string{"==→!=", "!=→=="}},
		{"logical", Logical{}, `func f(a, b, c bool) bool { return a && b || c }`, []string{"||→&&", "&&→||"}},
		{"const-bool", ConstBool{}, `func f() bool { return true }`, []string{"true→false"}},
		{"const-bool shadowed", ConstBool{}, `func f() bool { true := false; return true }`, []string{"false→true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mutations(t, tt.m, tt.src); !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSelect(t *testing.T) {
	all, err := Select(nil)
	if err != nil || len(all) != len(All()) {
		t.Fatalf("Select(nil) = %d mutators, %v; want all", len(all), err)
	}
	got, err := Select([]string{"logical", "arith", "logical"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID() != "logical" || got[1].ID() != "arith" {
		t.Errorf("Select returned %v", got)
	}
	if _, err := Select([]string{"nope"}); err == nil {
		t.Error("Select with unknown ID succeeded")
	}
}
