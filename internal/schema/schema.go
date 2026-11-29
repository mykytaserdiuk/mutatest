// Package schema builds mutant schemata: one overlay version of a package
// that contains many mutants at once, each guarded by a run-time switch.
// The package is compiled once; a run activates exactly one mutant through
// the environment variable EnvVar (unset or empty: original behaviour).
//
// Guards are byte-level insertions around AST nodes of the original source
// (no go/printer). A guard copies the node text once per mutant plus once
// unchanged, so every copy is preceded by a /*line file:line:col*/ directive
// that maps it back to the original position: panics and test output keep
// pointing to the original source lines.
//
//   - expression form, for a non-constant value expression whose type can be
//     spelled at its position:
//     func() T { if on("id") { return <mutated> }; return <original> }()
//   - statement form, for a simple statement directly in a block:
//     if on("id") { <mutated> } else { <original> }
//
// Mutants that cannot be expressed that way (constant expressions, `:=`
// statements, for/if/switch headers, unspellable types, …) or whose guard
// does not type-check are left to the caller's per-mutant overlay.
package schema

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"mutatest/internal/discover"
	"mutatest/internal/mutant"
)

// EnvVar selects the active mutant of a schema build by its mutant ID.
const EnvVar = "MUTATEST_MUTANT"

// Fallback reasons: why a mutant is not switched at run time.
const (
	ReasonConstant  = "constant expression"
	ReasonPosition  = "no switchable expression or statement"
	ReasonTypeCheck = "guard does not type-check"
	ReasonPackage   = "package cannot be type-checked"
	ReasonOrder     = "guard would change the evaluation order"
)

// Plan is the schema of one package.
type Plan struct {
	Pkg string
	// Files maps the absolute path of each original file that contains a
	// guard to its schema version.
	Files map[string][]byte
	// Helper is the absolute path of the extra file that provides the switch
	// (it does not exist on disk), HelperSrc its content.
	Helper    string
	HelperSrc []byte
	// Switched holds the IDs of the mutants switched at run time; Fallback
	// maps every other given mutant to the reason.
	Switched map[string]bool
	Fallback map[string]string
}

// Build creates the schema of pkg for ms (mutants of pkg). The result never
// is nil; mutants that cannot be switched are listed in Fallback. sources
// may hold the original file contents (read from disk if missing).
func Build(res *discover.Result, pkg *discover.Package, ms []mutant.Mutant, sources map[string][]byte) (*Plan, error) {
	p := &Plan{Pkg: pkg.ImportPath, Files: make(map[string][]byte), Switched: make(map[string]bool), Fallback: make(map[string]string)}
	if len(ms) == 0 {
		return p, nil
	}
	srcs := make(map[string][]byte, len(pkg.GoFiles))
	for _, path := range pkg.GoFiles {
		src, ok := sources[path]
		if !ok {
			var err error
			if src, err = os.ReadFile(path); err != nil {
				return nil, fmt.Errorf("schema: %w", err)
			}
		}
		srcs[path] = src
	}
	fallbackAll := func(reason string) (*Plan, error) {
		for _, m := range ms {
			p.Fallback[m.ID] = reason
		}
		return p, nil
	}

	// Type information of the original package decides the guard form.
	fset := token.NewFileSet()
	files := make(map[string]*ast.File, len(pkg.GoFiles))
	var list []*ast.File
	for _, path := range pkg.GoFiles {
		f, err := parser.ParseFile(fset, path, srcs[path], parser.SkipObjectResolution)
		if err != nil {
			return fallbackAll(ReasonPackage)
		}
		files[path] = f
		list = append(list, f)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Uses:  make(map[*ast.Ident]types.Object),
	}
	var typeErr error
	conf := types.Config{
		Importer: mutant.Importer(fset, res.Lookup(pkg)),
		Error: func(err error) {
			if typeErr == nil {
				typeErr = err
			}
		},
	}
	tpkg, _ := conf.Check(pkg.ImportPath, fset, list, info)
	if typeErr != nil || tpkg == nil {
		return fallbackAll(ReasonPackage)
	}

	prefix, helper := helperNames(pkg)
	p.Helper = helper
	p.HelperSrc = helperSource(pkg.Name, prefix)

	a := &analyzer{fset: fset, info: info, pkg: tpkg}
	var guards []*guard
	byKey := make(map[string]*guard)
	for _, m := range ms {
		f := files[m.File]
		if f == nil {
			p.Fallback[m.ID] = ReasonPackage
			continue
		}
		g, reason := a.guardFor(f, m, srcs[m.File])
		if g == nil {
			p.Fallback[m.ID] = reason
			continue
		}
		key := fmt.Sprintf("%s\x00%d\x00%d", m.File, g.start, g.end)
		if old := byKey[key]; old != nil {
			old.mutants = append(old.mutants, m)
			continue
		}
		g.mutants = []mutant.Mutant{m}
		byKey[key] = g
		guards = append(guards, g)
	}

	// Render, type-check, and drop the guards the type checker rejects
	// until the schema is clean.
	for {
		active := guards[:0:0]
		for _, g := range guards {
			if len(g.mutants) > 0 {
				active = append(active, g)
			}
		}
		if len(active) == 0 {
			p.Files = map[string][]byte{}
			return p, nil
		}
		out, spans := render(srcs, active, prefix)
		culprits, ok := typeCheck(res, pkg, srcs, out, spans, p.Helper, p.HelperSrc)
		if !ok {
			for _, g := range active {
				for _, m := range g.mutants {
					p.Fallback[m.ID] = ReasonTypeCheck
				}
			}
			p.Files = map[string][]byte{}
			return p, nil
		}
		if len(culprits) == 0 {
			p.Files = out
			for _, g := range active {
				for _, m := range g.mutants {
					p.Switched[m.ID] = true
				}
			}
			return p, nil
		}
		for _, g := range active {
			g.mutants = slices.DeleteFunc(g.mutants, func(m mutant.Mutant) bool {
				if culprits[m.ID] {
					p.Fallback[m.ID] = ReasonTypeCheck
					return true
				}
				return false
			})
		}
	}
}

// helperNames picks an identifier prefix that appears in no Go file of the
// package directory and a helper file name that does not exist there.
func helperNames(pkg *discover.Package) (prefix, helper string) {
	var all []byte
	entries, _ := os.ReadDir(pkg.Dir)
	exists := make(map[string]bool)
	for _, e := range entries {
		exists[e.Name()] = true
		if strings.HasSuffix(e.Name(), ".go") {
			if b, err := os.ReadFile(filepath.Join(pkg.Dir, e.Name())); err == nil {
				all = append(all, b...)
			}
		}
	}
	prefix = "_mutatest"
	for n := 2; bytes.Contains(all, []byte(prefix)); n++ {
		prefix = "_mutatest" + strconv.Itoa(n)
	}
	name := "zz_mutatest_schema.go"
	for n := 2; exists[name]; n++ {
		name = fmt.Sprintf("zz_mutatest_schema%d.go", n)
	}
	return prefix, filepath.Join(pkg.Dir, name)
}

func helperSource(pkgName, prefix string) []byte {
	return fmt.Appendf(nil, `// Code generated by mutatest (mutant schemata). DO NOT EDIT.

package %[1]s

import %[2]sos "os"

// %[2]sActive is the ID of the mutant this run activates; empty: none.
var %[2]sActive = %[2]sos.Getenv(%[3]q)

func %[2]sOn(id string) bool { return id == %[2]sActive }
`, pkgName, prefix, EnvVar)
}

// guard is one guarded node with all mutants inside it that use it.
type guard struct {
	file       string
	start, end int  // byte range of the guarded node in the original file
	line, col  int  // position of start
	expr       bool // expression form; false: statement form
	typ        string
	mutants    []mutant.Mutant
}

type analyzer struct {
	fset *token.FileSet
	info *types.Info
	pkg  *types.Package
}

// guardFor finds the node that guards m: the innermost enclosing
// non-constant value expression with a spellable type, or else the
// innermost enclosing statement if it can be wrapped in if/else.
func (a *analyzer) guardFor(f *ast.File, m mutant.Mutant, src []byte) (*guard, string) {
	tf := a.fset.File(f.Pos())
	if tf == nil || m.End > tf.Size() {
		return nil, ReasonPackage
	}
	subtree, ok := mutatedSubtrees(m, src)
	if !ok {
		return nil, ReasonPackage
	}
	start, end := tf.Pos(m.Offset), tf.Pos(m.End)
	path := enclosing(f, start, end)
	reason := ReasonPosition
loop:
	for i, n := range path {
		var parent ast.Node
		if i+1 < len(path) {
			parent = path[i+1]
		}
		// The guard's mutated copy must parse as one node of the mutated
		// file: a swap like `a && b && c` → `a || b && c` regroups the
		// operands, so the guard must hold the whole regrouped expression.
		if !subtree(a.fset.Position(n.Pos()).Offset, a.fset.Position(n.End()).Offset) {
			if _, isStmt := n.(ast.Stmt); isStmt {
				break
			}
			continue
		}
		switch n := n.(type) {
		case ast.Stmt: // the innermost statement decides
			if stmtSwitchable(n, parent) {
				return a.newGuard(m.File, n, false, ""), ""
			}
			break loop
		case ast.Expr:
			if tv, ok := a.info.Types[n]; ok && tv.Value != nil {
				reason = ReasonConstant
				continue
			}
			if typ, ok := a.exprSwitchable(f, n, parent); ok {
				if a.keepsOrder(n, path[i+1:]) {
					return a.newGuard(m.File, n, true, typ), ""
				}
				reason = ReasonOrder // try an enclosing node (B30)
			}
		default: // declarations, specs, fields: no statement around
			break loop
		}
	}
	return nil, reason
}

// mutatedSubtrees parses the file with m applied and returns a function
// that reports whether the original range [start, end) (which contains m)
// is exactly one node of the mutated file.
func mutatedSubtrees(m mutant.Mutant, src []byte) (func(start, end int) bool, bool) {
	mutated, err := m.Apply(src)
	if err != nil {
		return nil, false
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, m.File, mutated, parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	spans := make(map[[2]int]bool)
	ast.Inspect(f, func(n ast.Node) bool {
		if n != nil {
			spans[[2]int{fset.Position(n.Pos()).Offset, fset.Position(n.End()).Offset}] = true
		}
		return true
	})
	delta := len(m.Replacement) - (m.End - m.Offset)
	return func(start, end int) bool { return spans[[2]int{start, end + delta}] }, true
}

func (a *analyzer) newGuard(file string, n ast.Node, expr bool, typ string) *guard {
	s, e := a.fset.Position(n.Pos()), a.fset.Position(n.End())
	return &guard{file: file, start: s.Offset, end: e.Offset, line: s.Line, col: s.Column, expr: expr, typ: typ}
}

// enclosing returns the nodes of f that contain [start, end), innermost
// first.
func enclosing(f *ast.File, start, end token.Pos) []ast.Node {
	var path []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil || n.Pos() > start || n.End() < end {
			return false
		}
		if _, ok := n.(*ast.CommentGroup); ok {
			return false
		}
		path = append(path, n)
		return true
	})
	slices.Reverse(path)
	return path
}

// stmtSwitchable reports whether s can become `if on(id) { s' } else { s }`:
// a simple statement that declares nothing, directly in a statement list.
func stmtSwitchable(s ast.Stmt, parent ast.Node) bool {
	switch s := s.(type) {
	case *ast.ExprStmt, *ast.IncDecStmt, *ast.SendStmt, *ast.ReturnStmt:
	case *ast.AssignStmt:
		if s.Tok == token.DEFINE {
			return false
		}
	default:
		return false
	}
	var list []ast.Stmt
	switch p := parent.(type) {
	case *ast.BlockStmt:
		list = p.List
	case *ast.CaseClause:
		list = p.Body
	case *ast.CommClause:
		list = p.Body
	default:
		return false
	}
	return slices.Contains(list, s)
}

// exprSwitchable reports whether e can be replaced by a function literal
// call returning its value, and returns the spelled type.
func (a *analyzer) exprSwitchable(f *ast.File, e ast.Expr, parent ast.Node) (string, bool) {
	switch e := e.(type) {
	case *ast.BinaryExpr, *ast.ParenExpr:
	case *ast.UnaryExpr:
		if e.Op == token.AND || e.Op == token.ARROW { // address-of, receive (comma-ok, select)
			return "", false
		}
	case *ast.CallExpr:
		switch p := parent.(type) {
		case *ast.DeferStmt:
			if p.Call == e {
				return "", false
			}
		case *ast.GoStmt:
			if p.Call == e {
				return "", false
			}
		}
	case *ast.CompositeLit:
		if e.Type == nil { // elided type inside another literal
			return "", false
		}
	default:
		return "", false
	}
	tv, ok := a.info.Types[e]
	if !ok || !tv.IsValue() || tv.Value != nil || tv.Assignable() || tv.HasOk() {
		return "", false
	}
	if a.callsRecover(e) { // recover only works called directly by the deferred function
		return "", false
	}
	w := typeWriter{file: f, pkg: a.pkg, pos: e.Pos()}
	if !w.write(tv.Type) {
		return "", false
	}
	return w.b.String(), true
}

// keepsOrder reports whether the expression guard around e evaluates the
// original code in the same order as before (B30). The guard turns e into a
// function call, and gc evaluates the calls of an expression before its
// ordinary operands: in `counter*2 + bump()` the original reads counter
// after bump() ran, the guarded `func() int {…}() + bump()` before. So a
// guard that reads a variable is only allowed if the rest of the
// expression, up to the enclosing statement or declaration, contains no
// call and no receive that could change it. outer holds the ancestors of e,
// innermost first. The check is conservative: any variable and any call
// that is not a conversion counts.
func (a *analyzer) keepsOrder(e ast.Expr, outer []ast.Node) bool {
	if !a.readsVar(e) {
		return true
	}
	var root ast.Node
	for _, n := range outer {
		if _, isExpr := n.(ast.Expr); !isExpr {
			root = n
			break
		}
	}
	if root == nil {
		return false
	}
	effect := false
	ast.Inspect(root, func(n ast.Node) bool {
		if effect || n == nil || n == e {
			return false
		}
		switch n := n.(type) {
		case *ast.FuncLit: // its body does not run here
			return false
		case ast.Stmt:
			return n == root // other statements (if init, bodies) run apart
		case *ast.CallExpr:
			if tv, ok := a.info.Types[n.Fun]; !ok || !tv.IsType() {
				effect = true
			}
		case *ast.UnaryExpr:
			if n.Op == token.ARROW {
				effect = true
			}
		}
		return !effect
	})
	return !effect
}

// readsVar reports whether e reads a variable (or struct field) anywhere.
func (a *analyzer) readsVar(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if _, isVar := a.info.Uses[id].(*types.Var); isVar {
				found = true
			}
		}
		return !found
	})
	return found
}

func (a *analyzer) callsRecover(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == "recover" {
			if _, builtin := a.info.Uses[id].(*types.Builtin); builtin {
				found = true
			}
		}
		return !found
	})
	return found
}

// typeWriter spells a type as it must be written at pos in file, or fails.
type typeWriter struct {
	file *ast.File
	pkg  *types.Package
	pos  token.Pos
	b    strings.Builder
}

func (w *typeWriter) lookup(name string) types.Object {
	scope := w.pkg.Scope().Innermost(w.pos)
	if scope == nil {
		scope = w.pkg.Scope()
	}
	_, obj := scope.LookupParent(name, w.pos)
	return obj
}

func (w *typeWriter) write(t types.Type) bool {
	switch t := t.(type) {
	case *types.Basic:
		name := t.Name()
		switch {
		case t.Kind() == types.UntypedBool:
			name = "bool"
		case t.Info()&types.IsUntyped != 0, t.Kind() == types.UnsafePointer, t.Kind() == types.Invalid:
			return false
		}
		if w.lookup(name) != types.Universe.Lookup(name) {
			return false
		}
		w.b.WriteString(name)
		return true
	case *types.Alias:
		return w.object(t.Obj()) && w.typeArgs(t.TypeArgs())
	case *types.Named:
		return w.object(t.Obj()) && w.typeArgs(t.TypeArgs())
	case *types.TypeParam:
		return w.object(t.Obj())
	case *types.Pointer:
		w.b.WriteString("*")
		return w.write(t.Elem())
	case *types.Slice:
		w.b.WriteString("[]")
		return w.write(t.Elem())
	case *types.Array:
		fmt.Fprintf(&w.b, "[%d]", t.Len())
		return w.write(t.Elem())
	case *types.Map:
		w.b.WriteString("map[")
		if !w.write(t.Key()) {
			return false
		}
		w.b.WriteString("]")
		return w.write(t.Elem())
	case *types.Chan:
		switch t.Dir() {
		case types.SendRecv:
			w.b.WriteString("chan ")
		case types.SendOnly:
			w.b.WriteString("chan<- ")
		case types.RecvOnly:
			w.b.WriteString("<-chan ")
		}
		if c, ok := t.Elem().(*types.Chan); ok && c.Dir() == types.RecvOnly && t.Dir() != types.RecvOnly {
			w.b.WriteString("(")
			defer w.b.WriteString(")")
		}
		return w.write(t.Elem())
	case *types.Signature:
		if t.TypeParams() != nil {
			return false
		}
		w.b.WriteString("func(")
		if !w.tuple(t.Params(), t.Variadic()) {
			return false
		}
		w.b.WriteString(")")
		if r := t.Results(); r.Len() > 0 {
			w.b.WriteString(" (")
			if !w.tuple(r, false) {
				return false
			}
			w.b.WriteString(")")
		}
		return true
	case *types.Interface:
		if t.Empty() {
			w.b.WriteString("interface{}")
			return true
		}
	}
	return false
}

func (w *typeWriter) tuple(t *types.Tuple, variadic bool) bool {
	for i := range t.Len() {
		if i > 0 {
			w.b.WriteString(", ")
		}
		typ := t.At(i).Type()
		if variadic && i == t.Len()-1 {
			s, ok := typ.(*types.Slice)
			if !ok {
				return false // variadic string parameter of append-like builtins
			}
			w.b.WriteString("...")
			typ = s.Elem()
		}
		if !w.write(typ) {
			return false
		}
	}
	return true
}

func (w *typeWriter) typeArgs(l *types.TypeList) bool {
	if l.Len() == 0 {
		return true
	}
	w.b.WriteString("[")
	for i := range l.Len() {
		if i > 0 {
			w.b.WriteString(", ")
		}
		if !w.write(l.At(i)) {
			return false
		}
	}
	w.b.WriteString("]")
	return true
}

// object writes the name of a type name object: unqualified if it is
// visible at pos under its own name, qualified with the local import name
// if it comes from a package this file imports.
func (w *typeWriter) object(obj *types.TypeName) bool {
	if obj.Pkg() == nil || obj.Pkg() == w.pkg {
		if w.lookup(obj.Name()) != obj {
			return false
		}
		w.b.WriteString(obj.Name())
		return true
	}
	if !obj.Exported() {
		return false
	}
	for _, imp := range w.file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil || path != obj.Pkg().Path() {
			continue
		}
		name := obj.Pkg().Name()
		if imp.Name != nil {
			name = imp.Name.Name
		}
		switch name {
		case "_":
			continue
		case ".":
			if w.lookup(obj.Name()) == obj {
				w.b.WriteString(obj.Name())
				return true
			}
			continue
		}
		if pn, ok := w.lookup(name).(*types.PkgName); ok && pn.Imported() == obj.Pkg() {
			w.b.WriteString(name + "." + obj.Name())
			return true
		}
	}
	return false
}

// span records where a guard and its mutated copies ended up in the schema
// file.
type span struct {
	g          *guard
	start, end int
	copies     map[string][2]int // mutant ID -> range of its mutated copy
}

// render writes the schema version of every file that has guards.
func render(srcs map[string][]byte, guards []*guard, prefix string) (map[string][]byte, map[string][]span) {
	byFile := make(map[string][]*guard)
	for _, g := range guards {
		byFile[g.file] = append(byFile[g.file], g)
	}
	out := make(map[string][]byte, len(byFile))
	spans := make(map[string][]span, len(byFile))
	for file, gs := range byFile {
		sort.Slice(gs, func(i, j int) bool {
			if gs[i].start != gs[j].start {
				return gs[i].start < gs[j].start
			}
			return gs[i].end > gs[j].end
		})
		r := &renderer{src: srcs[file], file: file, prefix: prefix}
		r.emit(0, len(r.src), gs)
		out[file] = r.buf.Bytes()
		spans[file] = r.spans
	}
	return out, spans
}

type renderer struct {
	src    []byte
	file   string
	prefix string
	buf    bytes.Buffer
	spans  []span
}

// emit writes src[lo:hi] with the guards gs (sorted by start, outer first;
// all inside [lo, hi)).
func (r *renderer) emit(lo, hi int, gs []*guard) {
	pos := lo
	for i := 0; i < len(gs); {
		g := gs[i]
		j := i + 1
		for j < len(gs) && gs[j].start < g.end {
			j++ // nested in g (AST nodes do not overlap partially)
		}
		r.buf.Write(r.src[pos:g.start])
		r.guard(g, gs[i+1:j])
		pos = g.end
		i = j
	}
	r.buf.Write(r.src[pos:hi])
}

func (r *renderer) guard(g *guard, inner []*guard) {
	sp := span{g: g, start: r.buf.Len(), copies: make(map[string][2]int)}
	line := fmt.Sprintf("/*line %s:%d:%d*/", r.file, g.line, g.col)
	mutated := func(m mutant.Mutant) {
		s := r.buf.Len()
		r.buf.Write(r.src[g.start:m.Offset])
		r.buf.WriteString(m.Replacement)
		r.buf.Write(r.src[m.End:g.end])
		sp.copies[m.ID] = [2]int{s, r.buf.Len()}
	}
	if g.expr {
		fmt.Fprintf(&r.buf, "func() %s { ", g.typ)
		for _, m := range g.mutants {
			fmt.Fprintf(&r.buf, "if %sOn(%q) { return %s", r.prefix, m.ID, line)
			mutated(m)
			r.buf.WriteString(" }; ")
		}
		r.buf.WriteString("return " + line)
		r.emit(g.start, g.end, inner)
		r.buf.WriteString(" }()")
	} else {
		for _, m := range g.mutants {
			fmt.Fprintf(&r.buf, "if %sOn(%q) { %s", r.prefix, m.ID, line)
			mutated(m)
			r.buf.WriteString(" } else ")
		}
		r.buf.WriteString("{ " + line)
		r.emit(g.start, g.end, inner)
		r.buf.WriteString(" }")
	}
	sp.end = r.buf.Len()
	r.spans = append(r.spans, sp)
}

// typeCheck type-checks pkg with the schema files and the helper. It
// returns the mutants whose guards cause errors; ok is false if an error
// cannot be attributed to a guard.
func typeCheck(res *discover.Result, pkg *discover.Package, srcs, schema map[string][]byte, spans map[string][]span, helper string, helperSrc []byte) (culprits map[string]bool, ok bool) {
	fset := token.NewFileSet()
	var list []*ast.File
	paths := append(slices.Clone(pkg.GoFiles), helper)
	for _, path := range paths {
		src := srcs[path]
		if s, ok := schema[path]; ok {
			src = s
		} else if path == helper {
			src = helperSrc
		}
		f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if err != nil {
			if attributeAll(err, spans, &culprits) {
				continue
			}
			return nil, false
		}
		list = append(list, f)
	}
	if culprits != nil {
		return culprits, true // syntax errors first; type-check the rest next round
	}
	var errs []types.Error
	conf := types.Config{
		Importer: osImporter{mutant.Importer(fset, res.Lookup(pkg))},
		Error: func(err error) {
			if te, ok := err.(types.Error); ok {
				errs = append(errs, te)
			} else {
				errs = append(errs, types.Error{Msg: err.Error()})
			}
		},
	}
	_, _ = conf.Check(pkg.ImportPath, fset, list, nil)
	for _, te := range errs {
		if !te.Pos.IsValid() {
			return nil, false
		}
		pos := fset.PositionFor(te.Pos, false)
		if !attribute(pos, spans, &culprits) {
			return nil, false
		}
	}
	return culprits, true
}

// osImporter provides a minimal package os (just Getenv, all the helper
// uses) when its export data is not available: discover only builds export
// data for the dependencies of the tested packages.
type osImporter struct{ types.Importer }

func (i osImporter) Import(path string) (*types.Package, error) {
	p, err := i.Importer.Import(path)
	if err == nil || path != "os" {
		return p, err
	}
	os := types.NewPackage("os", "os")
	str := types.Typ[types.String]
	sig := types.NewSignatureType(nil, nil, nil,
		types.NewTuple(types.NewParam(token.NoPos, os, "key", str)),
		types.NewTuple(types.NewParam(token.NoPos, os, "", str)), false)
	os.Scope().Insert(types.NewFunc(token.NoPos, os, "Getenv", sig))
	os.MarkComplete()
	return os, nil
}

// attributeAll attributes every syntax error of a schema file (see
// attribute).
func attributeAll(err error, spans map[string][]span, culprits *map[string]bool) bool {
	var el scanner.ErrorList
	if !errors.As(err, &el) || len(el) == 0 {
		return false
	}
	for _, e := range el {
		if !attribute(e.Pos, spans, culprits) {
			return false
		}
	}
	return true
}

// attribute marks the mutants responsible for an error at pos (raw
// position in a schema file): the innermost guard containing it, and of
// that guard only the mutant whose mutated copy contains it, if any.
func attribute(pos token.Position, spans map[string][]span, culprits *map[string]bool) bool {
	var best *span
	for i := range spans[pos.Filename] {
		sp := &spans[pos.Filename][i]
		if pos.Offset >= sp.start && pos.Offset <= sp.end && (best == nil || sp.end-sp.start < best.end-best.start) {
			best = sp
		}
	}
	if best == nil {
		return false
	}
	if *culprits == nil {
		*culprits = make(map[string]bool)
	}
	for id, c := range best.copies {
		if pos.Offset >= c[0] && pos.Offset <= c[1] {
			(*culprits)[id] = true
			return true
		}
	}
	for _, m := range best.g.mutants {
		(*culprits)[m.ID] = true
	}
	return true
}
