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
		Types:     make(map[ast.Expr]types.TypeAndValue),
		Defs:      make(map[*ast.Ident]types.Object),
		Uses:      make(map[*ast.Ident]types.Object),
		Implicits: make(map[ast.Node]types.Object),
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
		// Mutators must only propose mutations that compile.
		if err := typeCheck(full[:s] + mt.Replacement + full[e:]); err != nil {
			t.Errorf("mutation %s→%s does not compile: %v", full[s:e], mt.Replacement, err)
		}
	})
	return got
}

// typeCheck reports the first type error in src, including "declared and
// not used" and "imported and not used".
func typeCheck(src string) error {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		return err
	}
	conf := types.Config{Importer: importer.Default()}
	_, err = conf.Check("p", fset, []*ast.File{f}, nil)
	return err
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

		// B9: dropping the last read of a variable or the last use of an
		// import must not produce a mutant ("declared/imported and not used").
		{"return-zero last read after assignment", ReturnZero{},
			`func f(b bool) int { x := 1; if b { x = 2 }; return x }`, nil},
		{"return-zero last read after parenthesized assignment", ReturnZero{},
			`func f() int { var x int; (x) = 2; return x }`, nil},
		{"return-zero last read after multi-assignment", ReturnZero{},
			`func f(g func() (int, error)) (int, error) { var n int; var err error; n, err = g(); return n, err }`, nil},
		{"return-zero redeclared in :=", ReturnZero{},
			`func f(g func() (int, error)) (int, error) { a, err := g(); _ = a; b, err := g(); _ = b; return a + b, err }`,
			[]string{"a + b→0"}},
		{"return-zero last read after range assignment", ReturnZero{},
			`func f(m map[int]int) (int, int) { var k, v int; for k, v = range m {}; return k, v }`, nil},
		{"return-zero increment is a read", ReturnZero{},
			`func f() (int, int) { x, y := 1, 2; x++; y += 3; return x, y }`, []string{"x→0", "y→0"}},
		{"return-zero field assignment is a read", ReturnZero{},
			`type T struct{ f int }; func f() T { var s T; s.f = 1; return s }`, []string{"s→T{}"}},
		{"return-zero read elsewhere", ReturnZero{},
			`func f(b bool) int { x := 1; if b { x = 2 }; _ = x; return x }`, []string{"x→0"}},
		{"return-zero read only in returned closure", ReturnZero{},
			`func f() func() int { x := 1; return func() int { return x } }`, nil},
		{"return-zero local of returned closure", ReturnZero{},
			`func f() func() int { return func() int { x := 1; return x } }`, []string{"func() int { x := 1; return x }→nil"}},
		{"return-zero read inside other closure", ReturnZero{},
			`func f() int { x := 1; g := func() int { return x }; _ = g; return x }`, []string{"x→0", "x→0"}},
		{"return-zero shadowed variable", ReturnZero{},
			`func f(b bool) int { x := 1; _ = x; if b { x := 2; return x }; return 0 }`, nil},
		{"return-zero shadowing outer read", ReturnZero{},
			`func f(b bool) int { x := 1; if b { x := 2; _ = x }; return x }`, nil},
		{"return-zero type switch var read in other clause", ReturnZero{},
			`func f(a any) any { switch v := a.(type) { case int: return v; case string: _ = v }; return nil }`, []string{"v→nil"}},
		{"return-zero type switch var read only once", ReturnZero{},
			`func f(a any) any { switch v := a.(type) { case int: return v; case string: }; return nil }`, nil},
		{"return-zero last use of import", ReturnZero{},
			`import "errors"; func f() error { return errors.New("x") }`, nil},
		{"return-zero import used elsewhere", ReturnZero{},
			`import "errors"; var errX = errors.New("x"); func f() error { return errors.New("y") }`, []string{`errors.New("y")→nil`}},
		{"return-zero import used in type position", ReturnZero{},
			`import "strings"; func f() *strings.Builder { return new(strings.Builder) }`, []string{"new(strings.Builder)→nil"}},
		{"return-zero last use of import in type position", ReturnZero{},
			`import "strings"; func f() any { return strings.Builder{} }`, nil},
		{"return-zero last use of renamed import", ReturnZero{},
			`import e "errors"; func f() error { return e.New("x") }`, nil},
		{"return-zero renamed import used elsewhere", ReturnZero{},
			`import e "errors"; var errX = e.New("x"); func f() error { return e.New("y") }`, []string{`e.New("y")→nil`}},
		{"return-zero last use of dot import", ReturnZero{},
			`import . "errors"; func f() error { return New("x") }`, nil},
		{"return-zero dot import used elsewhere", ReturnZero{},
			`import . "errors"; var errX = New("x"); func f() error { return New("y") }`, []string{`New("y")→nil`}},
		{"return-zero dot import and same package named", ReturnZero{},
			`import (. "errors"; e "errors"); var errX = e.New("x"); func f() error { return New("y") }`, nil},
		{"return-zero blank import", ReturnZero{},
			`import _ "errors"; func f(err error) error { return err }`, []string{"err→nil"}},
		// The zero value text must still denote the same objects at the
		// return: locals shadowing the type or a predeclared name (B9).
		{"return-zero local named like result type", ReturnZero{},
			`type token struct{ kind int }; func lex(s string) token { return token{len(s)} }; func next(s string) token { token := lex(s); if token.kind == 0 { token.kind = 1 }; return token }`,
			[]string{"token{len(s)}→token{}"}},
		{"return-zero local shadows result type", ReturnZero{},
			`type TT struct{ v int }; func mkT() TT { return TT{1} }; func f() TT { TT := 1; _ = TT; return mkT() }`,
			[]string{"TT{1}→TT{}"}},
		{"return-zero local named new", ReturnZero{},
			`func f[X any](x X) X { new := 1; _ = new; return x }`, nil},
		{"return-zero local shadows type parameter", ReturnZero{},
			`func f[X any](x X) X { { X := 1; _ = X; return x } }`, nil},
		{"return-zero local named nil", ReturnZero{},
			`func f(p *int, s []int, e error) (*int, []int, error) { nil := 0; _ = nil; return p, s, e }`, nil},
		{"return-zero local named false", ReturnZero{},
			`func f(b bool) bool { false := 1; _ = false; return b }`, nil},
		{"return-zero local named true", ReturnZero{},
			`func f(b bool) bool { true := 1; _ = true; return b }`, []string{"b→false"}},
		{"return-zero shadowing in unrelated scope", ReturnZero{},
			`type T struct{}; var t0 T; func g() T { return t0 }; func f(b bool, p *int, x int) (T, *int, bool, int) { if b { T, nil, false, new := 1, 2, 3, 4; _, _, _, _ = T, nil, false, new }; return g(), p, b, x }`,
			[]string{"t0→T{}", "g()→T{}", "p→nil", "b→false", "x→0"}},
		{"return-zero shadowed after the return", ReturnZero{},
			`type T struct{}; var t0 T; func g() T { return t0 }; func f() T { if true { return g() }; T := 1; _ = T; return g() }`,
			[]string{"t0→T{}", "g()→T{}"}}, // only the return before `T := 1`
		{"return-zero generic without shadowing", ReturnZero{},
			`func f[X any](x X, s string, n int) (X, string, int) { return x, s, n }`, []string{"x→*new(X)", "s→\"\"", "n→0"}},
		{"return-zero string and number ignore shadowing", ReturnZero{},
			`func f(s string, n int) (string, int) { nil, false, new := 1, 2, 3; _, _, _ = nil, false, new; return s, n }`,
			[]string{"s→\"\"", "n→0"}},
		{"return-zero local type in closure", ReturnZero{},
			`func f() { type L struct{}; g := func(l L) L { return l }; _ = g }`, []string{"l→L{}"}},
		{"return-zero local type shadowed in closure", ReturnZero{},
			`func f() { type L struct{}; g := func(l L) L { L := 1; _ = L; return l }; _ = g }`, nil},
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
