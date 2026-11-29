package schema

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mutatest/internal/discover"
	"mutatest/internal/mutant"
	"mutatest/internal/mutator"
)

const testSrc = `package p

import (
	"errors"
	tm "time"
)

type P struct{ X, Y int }

func Expr(a, b int) bool { return a < b }

func Named(d tm.Duration) tm.Duration { return d * 3 }

func Stmt(a int) int {
	a++
	return a
}

func Define(a int) int {
	x := a * 3
	return x
}

func DefineConst() int {
	x := 5
	return x
}

func ForPost(n int) (s int) {
	for i := 0; i < n; i++ {
		s -= i
	}
	return s
}

func Addr(x int) *P { return &P{X: x, Y: 7} }

func Rec() (v int) {
	defer func() {
		if recover() != nil {
			v = v * 3
		}
	}()
	panic("x")
}

func Gen[T int | float64](a, b T) T { return a * b }

func Shadow(d tm.Duration) tm.Duration {
	tm := 3
	_ = tm
	return d * 3
}

func Multi(xs []int, i int) int {
	n := 0
	n = len(xs) *
		i
	return xs[n]
}

func Prec(a, b, c bool) bool { return a && b && c }

func Err(err error) error {
	if err != nil {
		return errors.New("wrapped")
	}
	return nil
}

var counter int

func bump() int { counter++; return 1 }

func Order() int { return counter*2 + bump() }

func OrderDefine() int {
	x, y := counter * 3, bump()
	return x + y
}
`

// form returns "expr" or "stmt" for a switched mutant, from the schema text.
func form(t *testing.T, src []byte, id string) string {
	t.Helper()
	switch {
	case regexp.MustCompile(`_mutatestOn\("` + id + `"\) \{ return `).Match(src):
		return "expr"
	case regexp.MustCompile(`_mutatestOn\("` + id + `"\) \{ /\*line `).Match(src):
		return "stmt"
	}
	return "?"
}

func TestBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list and go build")
	}
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module p\n\ngo 1.22\n")
	write("p.go", testSrc)
	res, err := discover.Load(context.Background(), dir, "", []string{"./..."})
	if err != nil {
		t.Fatal(err)
	}
	pkg := res.Packages["p"]
	ms, err := mutant.Generate(res, mutant.Options{Mutators: mutator.All()})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Build(res, pkg, ms, nil)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "p.go")
	schemaSrc := plan.Files[file]

	// want: mutant (mutator + "|" + After) -> "expr", "stmt" or a reason.
	tests := []struct{ key, want string }{
		{"relational|a <= b", "expr"},
		{"arith|d / 3", "expr"},                       // type spelled with the import name: tm.Duration
		{"incdec|a--", "stmt"},                        // statement in a block
		{"arith|a / 3", "expr"},                       // expression inside x := …
		{"const-num|x := 0", ReasonConstant},          // constant in a := statement
		{"incdec|i--", ReasonPosition},                // for post statement
		{"const-num|Y: 0", ReasonTypeCheck},           // &func() P {…}() does not type-check
		{"equality|recover() == nil", ReasonPosition}, // recover must stay a direct call
		{"arith|v / 3", "expr"},
		{"return-zero|return *new(T)", "expr"}, // type parameter T
		{"arith|d / 3 ", "stmt"},               // tm shadowed in Shadow: the return statement is guarded
		{"arith|len(xs) / i", "expr"},
		{"if-err|false && (err != nil)", "expr"},
		{"logical|a || b", "expr"}, // a || b && c regrouped: guards the whole a && b && c
		// B30: a guard around counter*2 alone would run before bump(); the
		// whole counter*2 + bump() is guarded instead (checked below).
		{"arith|counter/2", "expr"},
		{"arith|counter*2 - bump()", "expr"}, // the call is inside the guard
		{"arith|counter / 3", ReasonOrder},   // := statement: no statement form either
	}
	byKey := make(map[string][]mutant.Mutant)
	for _, m := range ms {
		k := m.Mutator + "|" + m.After
		byKey[k] = append(byKey[k], m)
	}
	for _, tt := range tests {
		key, idx := strings.TrimSuffix(tt.key, " "), 0
		if key != tt.key {
			idx = 1 // second mutant with the same text (Shadow after Named)
		}
		cands := byKey[key]
		if len(cands) <= idx {
			t.Errorf("%s: no such mutant; have %v", tt.key, keys(byKey))
			continue
		}
		m := cands[idx]
		got := plan.Fallback[m.ID]
		if plan.Switched[m.ID] {
			got = form(t, schemaSrc, m.ID)
		}
		if got != tt.want {
			t.Errorf("%s (line %d): got %q, want %q", tt.key, m.Line, got, tt.want)
		}
	}
	// a || b && c is a || (b && c) in the mutated file: its guard must be
	// the whole expression, not the inner a && b.
	if !regexp.MustCompile(`a \|\| b && c \}; (if _mutatestOn\("[0-9a-f]+"\) \{ return /\*line [^*]*\*/[^}]*\}; )*return /\*line [^*]*\*/a && b && c \}\(\)`).Match(schemaSrc) {
		t.Errorf("a || b && c is not guarded as a whole:\n%s", schemaSrc)
	}
	// B30: counter*2 is never guarded on its own, only together with bump().
	if regexp.MustCompile(`return /\*line [^*]*\*/counter\*2 \}\(\)`).Match(schemaSrc) ||
		!regexp.MustCompile(`counter/2 \+ bump\(\) \}; `).Match(schemaSrc) {
		t.Errorf("counter*2 is guarded apart from bump():\n%s", schemaSrc)
	}
	if len(plan.Switched)+len(plan.Fallback) != len(ms) {
		t.Errorf("switched %d + fallback %d != %d mutants", len(plan.Switched), len(plan.Fallback), len(ms))
	}

	// Every line of the schema file that contains original code must be
	// the original line: the number of newlines before each guard is kept.
	if got, want := strings.Count(string(schemaSrc), "\n"), strings.Count(testSrc, "\n")+strings.Count(multiLineCopies(schemaSrc), "\n"); got != want {
		t.Errorf("schema has %d newlines, want %d (original plus copies)", got, want)
	}

	// The schema must build with the go command.
	files := map[string][]byte{plan.Helper: plan.HelperSrc}
	for f, src := range plan.Files {
		files[f] = src
	}
	replace := make(map[string]string)
	for orig, src := range files {
		path := filepath.Join(t.TempDir(), filepath.Base(orig))
		if err := os.WriteFile(path, src, 0o644); err != nil {
			t.Fatal(err)
		}
		replace[orig] = path
	}
	data, _ := json.Marshal(map[string]any{"Replace": replace})
	overlay := filepath.Join(t.TempDir(), "overlay.json")
	if err := os.WriteFile(overlay, data, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-overlay", overlay, "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("schema does not build: %v\n%s\n%s", err, out, schemaSrc)
	}
}

// multiLineCopies returns the text of all extra copies in src: everything
// between a guard's `{ return /*line …*/` or `{ /*line …*/` and the next
// guard element. Only used to count newlines.
func multiLineCopies(src []byte) string {
	var b strings.Builder
	re := regexp.MustCompile(`(?s)_mutatestOn\("[0-9a-f]+"\) \{ (?:return )?/\*line [^*]*\*/(.*?)( \}; | \} else )`)
	for _, m := range re.FindAllSubmatch(src, -1) {
		b.Write(m[1])
	}
	return b.String()
}

func keys(m map[string][]mutant.Mutant) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestTypeWriter spells the types of the variables declared in F at the
// position of the marker call, or fails where the type cannot be written.
func TestTypeWriter(t *testing.T) {
	src := `package p

import (
	tm "time"
	. "strings"
	_ "fmt"
)

type Local struct{}
type G[T any] struct{ v T }
type MyInt = int

func F[T any](x T) {
	var (
		a int
		b *Local
		c []map[string]tm.Duration
		d [3]chan<- (<-chan int)
		e func(int, ...string) (bool, error)
		f G[Local]
		g T
		h interface{}
		i struct{ X int }
		j *Builder
		k MyInt
		l interface{ M() }
	)
	type inner int
	var m inner
	Local := 1
	var n Local2
	marker()
	_, _, _, _, _, _, _, _, _, _, _, _, _, _ = a, b, c, d, e, f, g, h, i, j, k, l, m, n
	_ = Local
}

type Local2 = *Local

func marker() {}
`
	want := map[string]string{
		"a": "int",
		"b": "", // Local is shadowed by the variable at the marker
		"c": "[]map[string]tm.Duration",
		"d": "[3]chan<- (<-chan int)",
		"e": "func(int, ...string) (bool, error)",
		"f": "",
		"g": "T",
		"h": "interface{}",
		"i": "",
		"j": "*Builder", // dot import
		"k": "MyInt",
		"l": "",
		"m": "inner",
		"n": "Local2",
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Defs: make(map[*ast.Ident]types.Object)}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	pkg, err := conf.Check("p", fset, []*ast.File{f}, info)
	if err != nil {
		t.Fatal(err)
	}
	var markerPos token.Pos
	ast.Inspect(f, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "marker" {
				markerPos = c.Pos()
			}
		}
		return true
	})
	for id, obj := range info.Defs {
		w, ok := want[id.Name]
		if !ok || obj == nil || obj.Parent() == pkg.Scope() {
			continue
		}
		if _, isVar := obj.(*types.Var); !isVar || id.Name == "x" {
			continue
		}
		tw := typeWriter{file: f, pkg: pkg, pos: markerPos}
		got := ""
		if tw.write(obj.Type()) {
			got = tw.b.String()
		}
		if got != w {
			t.Errorf("%s (%s): got %q, want %q", id.Name, obj.Type(), got, w)
		}
	}
}

func TestHelperSource(t *testing.T) {
	src := helperSource("main", "_mutatest3")
	for _, want := range []string{"package main\n", `import _mutatest3os "os"`, `_mutatest3os.Getenv("MUTATEST_MUTANT")`, "func _mutatest3On(id string) bool"} {
		if !strings.Contains(string(src), want) {
			t.Errorf("helper source lacks %q:\n%s", want, src)
		}
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "h.go", src, 0); err != nil {
		t.Errorf("helper source does not parse: %v", err)
	}
}
