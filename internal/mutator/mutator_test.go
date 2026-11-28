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
		Defs:  make(map[*ast.Ident]types.Object),
		Uses:  make(map[*ast.Ident]types.Object),
	}
	conf := types.Config{Importer: importer.Default()}
	pkg, err := conf.Check("p", fset, []*ast.File{f}, info)
	if err != nil {
		t.Fatalf("type check: %v", err)
	}
	var got []string
	c := &Context{Fset: fset, Src: []byte(full), Info: info, Pkg: pkg}
	Walk(f, c, []Mutator{m}, func(_ Mutator, mt Mutation) {
		s, e := fset.Position(mt.Start).Offset, fset.Position(mt.End).Offset
		got = append(got, full[s:e]+"→"+mt.Replacement)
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
		{"const-bool leaves x == true to equality", ConstBool{}, `func f(x bool) bool { return x == (true) }`, nil},
		{"const-bool in && is mutated", ConstBool{}, `func f(x bool) bool { return x && true }`, []string{"true→false"}},
		{"const-bool shadowed", ConstBool{}, `func f() bool { true := false; return true }`, []string{"false→true"}},

		{"const-num int", ConstNum{}, `func f() int { return 5 }`, []string{"5→0", "5→6"}},
		{"const-num zero", ConstNum{}, `func f() int { return 0 }`, []string{"0→1"}},
		{"const-num float", ConstNum{}, `func f() float64 { return 2.5 }`, []string{"2.5→0"}},
		{"const-num hex", ConstNum{}, `func f() int { return 0xff }`, []string{"0xff→0", "0xff→256"}},
		{"const-num divisor", ConstNum{}, `func f(x int) int { return x / 4 }`, []string{"4→5"}},
		{"const-num const decl", ConstNum{}, `const n = 3`, nil},
		{"const-num array length", ConstNum{}, `var a [3]int`, nil},
		{"const-num case value", ConstNum{}, `func f(x int) { switch x { case 1: } }`, nil},
		{"const-num case body", ConstNum{}, `func f(x int) int { switch x { case 1: return 3 }; return 0 }`, []string{"3→0", "3→4", "0→1"}},
		{"const-num array key", ConstNum{}, `var a = []int{2: 7}`, []string{"7→0", "7→8"}},

		{"negate-cond if", NegateCond{}, `func f(a int) { if a > 0 {} }`, []string{"a > 0→!(a > 0)"}},
		{"negate-cond for", NegateCond{}, `func f(n int) { for i := 0; i < n; i++ {} }`, []string{"i < n→!(i < n)"}},
		{"negate-cond constant", NegateCond{}, `func f() { for true { break } }`, nil},
		{"negate-cond leaves == to equality", NegateCond{}, `func f(a int) { if a == 0 {} }`, nil},
		{"negate-cond leaves != to equality", NegateCond{}, `func f(err error) { if (err != nil) {} }`, nil},
		{"negate-cond leaves !(a == b) to equality", NegateCond{}, `func f(a, b int) { if !(a == b) {} }`, nil},
		{"negate-cond leaves !!(a != b) to equality", NegateCond{}, `func f(a, b int) { for !(!(a != b)) {} }`, nil},
		{"negate-cond on !ok", NegateCond{}, `func f(ok bool) { if !ok {} }`, []string{"!ok→!(!ok)"}},
		{"negate-cond on a && b", NegateCond{}, `func f(a, b int) { if a == 0 && b != 1 {} }`, []string{"a == 0 && b != 1→!(a == 0 && b != 1)"}},

		{"if-err", IfErr{}, `func f(g func() error) error { if err := g(); err != nil { return err }; return nil }`,
			[]string{"err != nil→false && (err != nil)"}},
		{"if-err with else", IfErr{}, `func f(err error) int { if err != nil { return 1 } else { return 2 } }`, nil},
		{"if-err not an error", IfErr{}, `func f(p *int) { if p != nil { } }`, nil},

		{"incdec", IncDec{}, `func f(i int) { i++; i-- }`, []string{"++→--", "--→++"}},
		{"assign-op", AssignOp{}, `func f(a, b int) { a += b; a *= b; _ = a }`, []string{"+=→-=", "*=→/="}},
		{"assign-op string", AssignOp{}, `func f(a string) { a += "x"; _ = a }`, nil},
		{"assign-op mul zero", AssignOp{}, `func f(a int) { a *= 0; _ = a }`, nil},

		{"remove-call", RemoveCall{}, `func g() {}; func f() { g() }`, []string{"g()→if false { g() }"}},
		{"remove-call panic", RemoveCall{}, `func f() int { panic("x") }`, nil},

		{"return-zero", ReturnZero{}, `func f(x int, e error) (int, error) { return x, e }`, []string{"x→0", "e→nil"}},
		{"return-zero already zero", ReturnZero{}, `func f() (int, string, bool, error) { return 0, "", false, nil }`, nil},
		{"return-zero kinds", ReturnZero{}, `type S struct{}; func f(s S, p *S, str string, b bool) (S, *S, string, bool) { return s, p, str, b }`,
			[]string{"s→S{}", "p→nil", "str→\"\"", "b→false"}},
		{"return-zero func lit", ReturnZero{}, `func f() func() int { return func() int { return 7 } }`,
			[]string{"func() int { return 7 }→nil", "7→0"}},
		{"return-zero multi-value call", ReturnZero{}, `func g() (int, int) { return 0, 0 }; func f() (int, int) { return g() }`, nil},
		{"return-zero last use of local", ReturnZero{},
			`func f(g func() (int, error)) (*int, error) { n, err := g(); if err != nil { return nil, err }; return &n, nil }`,
			[]string{"err→nil"}},
		{"return-zero generic", ReturnZero{}, `func f[T any](v T) T { return v }`, []string{"v→*new(T)"}},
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

func TestIDsAreUnique(t *testing.T) {
	ids := IDs()
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	if len(slices.Compact(sorted)) != len(ids) {
		t.Errorf("duplicate mutator IDs: %v", ids)
	}
}
