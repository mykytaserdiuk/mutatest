package mutator

import (
	"go/ast"
	"go/token"
	"go/types"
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

// RemoveCall disables call statements. The call is wrapped in
// `if false { … }` instead of being deleted, so variables and imports it
// uses stay referenced and the code still compiles.
type RemoveCall struct{}

func (RemoveCall) ID() string { return "remove-call" }

func (RemoveCall) Mutations(n ast.Node, c *Context) []Mutation {
	s, ok := n.(*ast.ExprStmt)
	if !ok {
		return nil
	}
	call, ok := ast.Unparen(s.X).(*ast.CallExpr)
	if !ok || c.isBuiltin(call.Fun, "panic") {
		// panic may terminate a function; removing it can break "missing return".
		return nil
	}
	return []Mutation{{
		Start:       s.Pos(),
		End:         s.End(),
		Replacement: "if false { " + c.Text(s) + " }",
		Context:     s,
	}}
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
