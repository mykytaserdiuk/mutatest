package mutator

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
)

// ReturnZero replaces returned values, one at a time, with the zero value
// of the function's result type: `return x, err` → `return 0, err`.
// Results that already are zero are left alone.
type ReturnZero struct{}

func (ReturnZero) ID() string { return "return-zero" }

func (ReturnZero) Mutations(n ast.Node, c *Context) []Mutation {
	ret, ok := n.(*ast.ReturnStmt)
	if !ok || len(ret.Results) == 0 {
		return nil
	}
	sig := c.enclosingSignature()
	if sig == nil || sig.Results().Len() != len(ret.Results) {
		return nil // e.g. `return f()` with a multi-value call
	}
	if c.inDiscardedFunc(len(c.Stack) - 1) {
		return nil // no caller reads these results (B26)
	}
	var out []Mutation
	for i, res := range ret.Results {
		// Dropping the last use of a local variable would not compile
		// ("declared and not used").
		if c.isZeroValue(res) || c.dropsLastUse(res) {
			continue
		}
		zero, names, ok := zeroValue(sig.Results().At(i).Type(), c.Pkg)
		if !ok || !c.resolvesTo(res.Pos(), names) {
			continue
		}
		out = append(out, Mutation{Start: res.Pos(), End: res.End(), Replacement: zero, Context: ret})
	}
	return out
}

// enclosingSignature returns the signature of the innermost function
// around the current node.
func (c *Context) enclosingSignature() *types.Signature {
	if c.Info == nil {
		return nil
	}
	for i := len(c.Stack) - 1; i >= 0; i-- {
		switch f := c.Stack[i].(type) {
		case *ast.FuncLit:
			sig, _ := c.Info.TypeOf(f).(*types.Signature)
			return sig
		case *ast.FuncDecl:
			if obj := c.Info.Defs[f.Name]; obj != nil {
				sig, _ := obj.Type().(*types.Signature)
				return sig
			}
			return nil
		}
	}
	return nil
}

// dropsLastUse reports whether e contains every read of some local
// variable, or every use of some import of the current file, so that
// replacing e would make the compiler report "declared and not used" or
// "imported and not used".
func (c *Context) dropsLastUse(e ast.Expr) bool {
	if c.Info == nil {
		return false
	}
	f, ok := c.file()
	if !ok {
		return true // cannot count the uses; skip rather than risk it
	}
	if c.uses == nil {
		c.prepareUses(f)
	}
	inside := c.reads(e)
	for key, n := range inside {
		if v, ok := key.(*types.Var); ok {
			if c.isSignatureVar(v) {
				continue // receivers, parameters and results may stay unused
			}
			if e.Pos() <= v.Pos() && v.Pos() < e.End() {
				continue // declared inside e (a function literal): removed with it
			}
		}
		if c.uses[key] == n {
			return true
		}
	}
	return false
}

// file returns the file being walked (the outermost node of the stack).
func (c *Context) file() (*ast.File, bool) {
	if len(c.Stack) == 0 {
		return nil, false
	}
	f, ok := c.Stack[0].(*ast.File)
	return f, ok
}

// prepareUses counts the reads in f. Local variables and imports are only
// visible inside one file, so these counts are complete for them.
func (c *Context) prepareUses(f *ast.File) {
	// Dot imports: their names are used without a package qualifier.
	c.dotImports = make(map[*types.Package]*ast.ImportSpec)
	for _, spec := range f.Imports {
		if spec.Name == nil || spec.Name.Name != "." || c.Pkg == nil {
			continue
		}
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		for _, imp := range c.Pkg.Imports() {
			if imp.Path() == path {
				c.dotImports[imp] = spec
			}
		}
	}
	// In `switch v := x.(type)` every clause has its own implicit v; the
	// compiler reports v as unused only if no clause reads it, so all of
	// them count as one variable.
	c.alias = make(map[types.Object]types.Object)
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSwitchStmt)
		if !ok {
			return true
		}
		var first types.Object
		for _, stmt := range ts.Body.List {
			obj := c.Info.Implicits[stmt]
			if obj == nil {
				continue
			}
			if first == nil {
				first = obj
			}
			c.alias[obj] = first
		}
		return true
	})
	c.uses = c.reads(f)
}

// reads counts the identifiers in n that read a local variable or use an
// import of the current file. Keys are the variable (see c.alias), the
// *types.PkgName of a named import, or the *ast.ImportSpec of a dot
// import. Plain assignment targets (`x = …`, the redeclared names of
// `x, err := …`, `for k, v = range …`) are not reads: the compiler still
// reports such a variable as unused. `x++` and `x += 1` do read x.
func (c *Context) reads(n ast.Node) map[any]int {
	written := make(map[*ast.Ident]bool)
	selector := make(map[*ast.Ident]bool)
	markWritten := func(exprs ...ast.Expr) {
		for _, e := range exprs {
			if e == nil {
				continue
			}
			if id, ok := ast.Unparen(e).(*ast.Ident); ok {
				written[id] = true
			}
		}
	}
	counts := make(map[any]int)
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok == token.ASSIGN || n.Tok == token.DEFINE {
				markWritten(n.Lhs...)
			}
		case *ast.RangeStmt:
			if n.Tok == token.ASSIGN {
				markWritten(n.Key, n.Value)
			}
		case *ast.SelectorExpr:
			selector[n.Sel] = true
		case *ast.Ident:
			if written[n] {
				break
			}
			switch obj := c.Info.Uses[n].(type) {
			case *types.Var:
				if isLocal(obj) {
					if a, ok := c.alias[obj]; ok {
						counts[a]++
					} else {
						counts[obj]++
					}
					break
				}
				c.countDotUse(counts, n, obj, selector)
			case *types.PkgName:
				counts[obj]++
			case types.Object:
				c.countDotUse(counts, n, obj, selector)
			}
		}
		return true
	})
	return counts
}

// countDotUse counts id as a use of a dot import if it names a
// package-level object of a dot-imported package without a qualifier.
func (c *Context) countDotUse(counts map[any]int, id *ast.Ident, obj types.Object, selector map[*ast.Ident]bool) {
	if selector[id] || obj.Pkg() == nil || obj.Parent() != obj.Pkg().Scope() {
		return
	}
	if spec, ok := c.dotImports[obj.Pkg()]; ok {
		counts[spec]++
	}
}

// isSignatureVar reports whether v is a receiver, parameter or named result
// of an enclosing function; those may stay unused.
func (c *Context) isSignatureVar(v *types.Var) bool {
	for i := len(c.Stack) - 1; i >= 0; i-- {
		var sig *types.Signature
		switch f := c.Stack[i].(type) {
		case *ast.FuncLit:
			sig, _ = c.Info.TypeOf(f).(*types.Signature)
		case *ast.FuncDecl:
			if obj := c.Info.Defs[f.Name]; obj != nil {
				sig, _ = obj.Type().(*types.Signature)
			}
		}
		if sig == nil {
			continue
		}
		if sig.Recv() == v {
			return true
		}
		for _, tuple := range []*types.Tuple{sig.Params(), sig.Results()} {
			for j := range tuple.Len() {
				if tuple.At(j) == v {
					return true
				}
			}
		}
	}
	return false
}

// isLocal reports whether v is a variable declared inside a function.
func isLocal(v *types.Var) bool {
	if v.IsField() || v.Parent() == nil || v.Parent() == types.Universe {
		return false
	}
	return v.Pkg() == nil || v.Parent() != v.Pkg().Scope()
}

// isZeroValue reports whether e is nil or a constant zero value.
func (c *Context) isZeroValue(e ast.Expr) bool {
	if c.isNil(e) {
		return true
	}
	if c.Info == nil {
		return false
	}
	tv, ok := c.Info.Types[e]
	if !ok || tv.Value == nil {
		return false
	}
	switch tv.Value.Kind() {
	case constant.Int, constant.Float, constant.Complex:
		return constant.Sign(tv.Value) == 0
	case constant.String:
		return constant.StringVal(tv.Value) == ""
	case constant.Bool:
		return !constant.BoolVal(tv.Value)
	}
	return false
}

// zeroValue returns Go source for the zero value of t, if it can be written
// without referring to another package's names, together with the objects
// the identifiers in that text must denote (keyed by identifier). The text
// only compiles where every one of these names still resolves to its
// object, see resolvesTo.
func zeroValue(t types.Type, pkg *types.Package) (string, map[string]types.Object, bool) {
	universe := func(text string, names ...string) (string, map[string]types.Object, bool) {
		m := make(map[string]types.Object, len(names))
		for _, n := range names {
			m[n] = types.Universe.Lookup(n)
		}
		return text, m, true
	}
	t = types.Unalias(t)
	if tp, ok := t.(*types.TypeParam); ok {
		name := tp.Obj().Name()
		return "*new(" + name + ")", map[string]types.Object{"new": types.Universe.Lookup("new"), name: tp.Obj()}, true
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		switch {
		case u.Info()&types.IsBoolean != 0:
			return universe("false", "false")
		case u.Info()&types.IsString != 0:
			return universe(`""`)
		case u.Info()&types.IsNumeric != 0:
			return universe("0")
		case u.Kind() == types.UnsafePointer:
			return universe("nil", "nil")
		}
	case *types.Pointer, *types.Slice, *types.Map, *types.Chan, *types.Signature, *types.Interface:
		return universe("nil", "nil")
	case *types.Struct, *types.Array:
		if named, ok := t.(*types.Named); ok && pkg != nil && named.Obj().Pkg() == pkg && named.TypeArgs().Len() == 0 {
			obj := named.Obj()
			return obj.Name() + "{}", map[string]types.Object{obj.Name(): obj}, true
		}
	}
	return "", nil, false
}

// resolvesTo reports whether every name in names denotes its object at pos,
// looked up from the innermost scope there. A local variable called like
// the result type (`token := lex(s); return token` with result type token)
// or like a predeclared identifier (`new`, `nil`, `false`) shadows the name,
// and the zero value text would not compile. Without scope information the
// answer is false unless nothing needs to resolve.
func (c *Context) resolvesTo(pos token.Pos, names map[string]types.Object) bool {
	if len(names) == 0 {
		return true
	}
	if c.Pkg == nil {
		return false
	}
	scope := c.Pkg.Scope().Innermost(pos)
	if scope == nil {
		return false
	}
	for name, want := range names {
		if want == nil {
			return false
		}
		if _, got := scope.LookupParent(name, pos); got != want {
			return false
		}
	}
	return true
}
