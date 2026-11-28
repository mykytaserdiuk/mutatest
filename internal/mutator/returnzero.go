package mutator

import (
	"go/ast"
	"go/constant"
	"go/types"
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
	var out []Mutation
	for i, res := range ret.Results {
		// Dropping the last use of a local variable would not compile
		// ("declared and not used").
		if c.isZeroValue(res) || c.dropsLastUse(res) {
			continue
		}
		zero, ok := zeroValue(sig.Results().At(i).Type(), c.Pkg)
		if !ok {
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

// dropsLastUse reports whether e contains every use of some local variable,
// so that replacing e would leave the variable unused.
func (c *Context) dropsLastUse(e ast.Expr) bool {
	if c.Info == nil {
		return false
	}
	inside := make(map[types.Object]int)
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if v, ok := c.Info.Uses[id].(*types.Var); ok && isLocal(v) && !c.isSignatureVar(v) {
				inside[v]++
			}
		}
		return true
	})
	if len(inside) == 0 {
		return false
	}
	if c.uses == nil {
		c.uses = make(map[types.Object]int)
		for _, obj := range c.Info.Uses {
			c.uses[obj]++
		}
	}
	for v, n := range inside {
		if c.uses[v] == n {
			return true
		}
	}
	return false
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
// without referring to another package's names.
func zeroValue(t types.Type, pkg *types.Package) (string, bool) {
	t = types.Unalias(t)
	if tp, ok := t.(*types.TypeParam); ok {
		return "*new(" + tp.Obj().Name() + ")", true
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		switch {
		case u.Info()&types.IsBoolean != 0:
			return "false", true
		case u.Info()&types.IsString != 0:
			return `""`, true
		case u.Info()&types.IsNumeric != 0:
			return "0", true
		case u.Kind() == types.UnsafePointer:
			return "nil", true
		}
	case *types.Pointer, *types.Slice, *types.Map, *types.Chan, *types.Signature, *types.Interface:
		return "nil", true
	case *types.Struct, *types.Array:
		if named, ok := t.(*types.Named); ok && pkg != nil && named.Obj().Pkg() == pkg && named.TypeArgs().Len() == 0 {
			return named.Obj().Name() + "{}", true
		}
	}
	return "", false
}
