package mutator

import (
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
)

// IncDec swaps ++ and --.
type IncDec struct{}

func (IncDec) ID() string { return "incdec" }

func (IncDec) Mutations(n ast.Node, c *Context) []Mutation {
	s, ok := n.(*ast.IncDecStmt)
	if !ok {
		return nil
	}
	to := token.DEC
	if s.Tok == token.DEC {
		to = token.INC
	}
	return []Mutation{replaceToken(s.TokPos, s.Tok, to, s)}
}

// AssignOp swaps compound assignment operators on numeric operands.
type AssignOp struct{}

var assignSwaps = map[token.Token]token.Token{
	token.ADD_ASSIGN: token.SUB_ASSIGN,
	token.SUB_ASSIGN: token.ADD_ASSIGN,
	token.MUL_ASSIGN: token.QUO_ASSIGN,
	token.QUO_ASSIGN: token.MUL_ASSIGN,
}

func (AssignOp) ID() string { return "assign-op" }

func (AssignOp) Mutations(n ast.Node, c *Context) []Mutation {
	s, ok := n.(*ast.AssignStmt)
	if !ok || len(s.Lhs) != 1 || len(s.Rhs) != 1 {
		return nil
	}
	to, ok := assignSwaps[s.Tok]
	// += is also string concatenation; only mutate numeric operands.
	if !ok || !isNumeric(c.typeOf(s.Lhs[0])) {
		return nil
	}
	// x *= 0 -> x /= 0 does not compile.
	if to == token.QUO_ASSIGN && c.isZeroConst(s.Rhs[0]) {
		return nil
	}
	return []Mutation{replaceToken(s.TokPos, s.Tok, to, s)}
}

// DefaultSkipCalls is the default of RemoveCall.Skip: plain logging calls
// of the standard library (log and log/slog: Print*, Debug*, Info*,
// Warn*, Error*, Log*, as package functions or *Logger methods). Tests
// practically never assert log output, so removing such a call yields a
// mutant that always survives (B25). Fatal* and Panic* stay mutated: they
// change control flow.
const DefaultSkipCalls = `^(\(\*)?(log|log/slog)(\.Logger\))?\.(Print|Printf|Println|Debug|Info|Warn|Error)(Context)?$` +
	`|^(\(\*)?log/slog(\.Logger\))?\.Log(Attrs)?$`

var defaultSkipCalls = regexp.MustCompile(DefaultSkipCalls)

// RemoveCall disables call statements. The call is wrapped in
// `if false { … }` instead of being deleted, so variables and imports it
// uses stay referenced and the code still compiles.
type RemoveCall struct {
	// Skip, if set, leaves calls alone whose callee matches it: either the
	// full name of the called function (types.Func.FullName, e.g.
	// "log.Printf", "(*log/slog.Logger).Info",
	// "(*example.com/m/ctx.Ctx).L") or the callee's source text
	// (e.g. "d.ctx.L"). See DefaultSkipCalls.
	Skip *regexp.Regexp
}

func (RemoveCall) ID() string { return "remove-call" }

func (r RemoveCall) Mutations(n ast.Node, c *Context) []Mutation {
	s, ok := n.(*ast.ExprStmt)
	if !ok {
		return nil
	}
	call, ok := ast.Unparen(s.X).(*ast.CallExpr)
	if !ok || c.isBuiltin(call.Fun, "panic") {
		// panic may terminate a function; removing it can break "missing return".
		return nil
	}
	if r.skips(call, c) {
		return nil
	}
	return []Mutation{{
		Start:       s.Pos(),
		End:         s.End(),
		Replacement: "if false { " + c.Text(s) + " }",
		Context:     s,
	}}
}

// skips reports whether r.Skip matches the callee of call.
func (r RemoveCall) skips(call *ast.CallExpr, c *Context) bool {
	if r.Skip == nil {
		return false
	}
	if r.Skip.MatchString(c.Text(call.Fun)) {
		return true
	}
	fn := c.calledFunc(call)
	return fn != nil && r.Skip.MatchString(fn.FullName())
}

// calledFunc returns the function or method call statically calls, or nil
// (function values, conversions, missing type information).
func (c *Context) calledFunc(call *ast.CallExpr) *types.Func {
	if c.Info == nil {
		return nil
	}
	fun := ast.Unparen(call.Fun)
	switch f := fun.(type) { // generic instantiation: f[T](…)
	case *ast.IndexExpr:
		fun = ast.Unparen(f.X)
	case *ast.IndexListExpr:
		fun = ast.Unparen(f.X)
	}
	var id *ast.Ident
	switch f := fun.(type) {
	case *ast.Ident:
		id = f
	case *ast.SelectorExpr:
		id = f.Sel
	default:
		return nil
	}
	fn, _ := c.Info.Uses[id].(*types.Func)
	if fn != nil {
		fn = fn.Origin()
	}
	return fn
}

// WithSkipCalls returns ms with the Skip pattern of remove-call set to re
// (nil: remove every call statement).
func WithSkipCalls(ms []Mutator, re *regexp.Regexp) []Mutator {
	out := make([]Mutator, len(ms))
	for i, m := range ms {
		if _, ok := m.(RemoveCall); ok {
			m = RemoveCall{Skip: re}
		}
		out[i] = m
	}
	return out
}

func (c *Context) isBuiltin(fun ast.Expr, name string) bool {
	id, ok := ast.Unparen(fun).(*ast.Ident)
	if !ok || id.Name != name {
		return false
	}
	if c.Info == nil {
		return true // be conservative without type information
	}
	_, ok = c.Info.Uses[id].(*types.Builtin)
	return ok
}
