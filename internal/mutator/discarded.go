package mutator

import (
	"go/ast"
	"go/types"
)

// resultDiscarded reports whether e is (in parentheses) a whole result of a
// return statement of a function whose results no caller ever uses: then
// changing only that value can never be detected (B26). The function must
// be unexported, called at least once and only as a statement (`f()`,
// `go f()`, `defer f()`), never used as a value, never named in an
// in-package test file and, for methods, not share its name with an
// interface method of the package. Without the package's files
// (Context.Files) nothing is considered discarded.
func (c *Context) resultDiscarded(e ast.Expr) bool {
	if c.Info == nil || c.Files == nil {
		return false
	}
	// Walk up from e (the current node) to its return statement.
	i := len(c.Stack) - 1
	for i >= 0 {
		if _, ok := c.Stack[i].(*ast.ParenExpr); !ok {
			break
		}
		i--
	}
	if i < 0 {
		return false
	}
	ret, ok := c.Stack[i].(*ast.ReturnStmt)
	if !ok || !isResultOf(ret, c.Stack, i, e) {
		return false
	}
	return c.inDiscardedFunc(i - 1)
}

// inDiscardedFunc reports whether the innermost function in c.Stack[:i+1]
// is a declared function whose results no caller uses (see
// resultDiscarded). Function literals never count.
func (c *Context) inDiscardedFunc(i int) bool {
	if c.Info == nil || c.Files == nil {
		return false
	}
	for j := i; j >= 0; j-- {
		switch f := c.Stack[j].(type) {
		case *ast.FuncLit:
			return false
		case *ast.FuncDecl:
			fn, _ := c.Info.Defs[f.Name].(*types.Func)
			return fn != nil && c.discardedFuncs()[fn]
		}
	}
	return false
}

// isResultOf reports whether e, possibly inside the parentheses in
// stack[i+1:], is one of ret's results.
func isResultOf(ret *ast.ReturnStmt, stack []ast.Node, i int, e ast.Expr) bool {
	top := ast.Node(e)
	if i+1 < len(stack) {
		top = stack[i+1]
	}
	for _, r := range ret.Results {
		if r == top {
			return true
		}
	}
	return false
}

// discardedFuncs returns the unexported functions and methods of the
// package whose results every use discards (see resultDiscarded).
func (c *Context) discardedFuncs() map[*types.Func]bool {
	if c.discarded != nil {
		return c.discarded
	}
	ifaceMethods := make(map[string]bool)
	for _, obj := range c.Info.Defs {
		if fn, ok := obj.(*types.Func); ok {
			if recv := fn.Signature().Recv(); recv != nil && types.IsInterface(recv.Type()) {
				ifaceMethods[fn.Name()] = true
			}
		}
	}
	calls := make(map[*types.Func]int) // uses as a discarded call statement
	used := make(map[*types.Func]bool) // any other use
	for _, f := range c.Files {
		stmtCalls := make(map[*ast.Ident]bool)
		ast.Inspect(f, func(n ast.Node) bool {
			var call *ast.CallExpr
			switch s := n.(type) {
			case *ast.ExprStmt:
				call, _ = ast.Unparen(s.X).(*ast.CallExpr)
			case *ast.GoStmt:
				call = s.Call
			case *ast.DeferStmt:
				call = s.Call
			}
			if call != nil {
				if id := calleeIdent(call.Fun); id != nil {
					stmtCalls[id] = true
				}
			}
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			fn, ok := c.Info.Uses[id].(*types.Func)
			if !ok {
				return true
			}
			fn = fn.Origin()
			if stmtCalls[id] {
				calls[fn]++
			} else {
				used[fn] = true
			}
			return true
		})
	}
	c.discarded = make(map[*types.Func]bool)
	for fn, n := range calls {
		if n == 0 || used[fn] || fn.Exported() || fn.Pkg() != c.Pkg || c.TestNames[fn.Name()] {
			continue
		}
		if fn.Signature().Recv() != nil && ifaceMethods[fn.Name()] {
			continue
		}
		c.discarded[fn] = true
	}
	return c.discarded
}

// calleeIdent returns the identifier naming the called function of fun
// (f, x.f, f[T], x.f[T]), or nil.
func calleeIdent(fun ast.Expr) *ast.Ident {
	fun = ast.Unparen(fun)
	switch f := fun.(type) {
	case *ast.IndexExpr:
		fun = ast.Unparen(f.X)
	case *ast.IndexListExpr:
		fun = ast.Unparen(f.X)
	}
	switch f := fun.(type) {
	case *ast.Ident:
		return f
	case *ast.SelectorExpr:
		return f.Sel
	}
	return nil
}

// TestNames returns every identifier name used in files (the in-package
// test files): a function named there may have its result checked by a
// test, so it is never treated as discarded.
func TestNames(files []*ast.File) map[string]bool {
	names := make(map[string]bool)
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				names[id.Name] = true
			}
			return true
		})
	}
	return names
}
