package mutator

import (
	"go/ast"
	"go/token"
	"go/types"
)

// NegateCond negates the condition of if statements and for loops.
// Conditions that are an == or != comparison are left to the equality
// mutator: !(a == b) behaves exactly like a != b.
type NegateCond struct{}

func (NegateCond) ID() string { return "negate-cond" }

func (NegateCond) Mutations(n ast.Node, c *Context) []Mutation {
	var cond ast.Expr
	switch s := n.(type) {
	case *ast.IfStmt:
		cond = s.Cond
	case *ast.ForStmt:
		cond = s.Cond
	}
	if cond == nil || c.isConstant(cond) {
		return nil
	}
	if be, ok := ast.Unparen(cond).(*ast.BinaryExpr); ok && (be.Op == token.EQL || be.Op == token.NEQ) {
		return nil
	}
	return []Mutation{{
		Start:       cond.Pos(),
		End:         cond.End(),
		Replacement: "!(" + c.Text(cond) + ")",
		Context:     cond,
	}}
}

// IfErr disables `if err != nil { … }` blocks (without else), simulating
// code that ignores an error. The condition becomes `false && (err != nil)`
// so err stays used and the code still compiles.
type IfErr struct{}

func (IfErr) ID() string { return "if-err" }

var errorType = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

func (IfErr) Mutations(n ast.Node, c *Context) []Mutation {
	s, ok := n.(*ast.IfStmt)
	if !ok || s.Else != nil || c.Info == nil {
		return nil
	}
	be, ok := s.Cond.(*ast.BinaryExpr)
	if !ok || be.Op != token.NEQ || !c.isNil(be.Y) {
		return nil
	}
	if t := c.typeOf(be.X); t == nil || !types.Implements(t, errorType) {
		return nil
	}
	return []Mutation{{
		Start:       be.Pos(),
		End:         be.End(),
		Replacement: "false && (" + c.Text(be) + ")",
		Context:     be,
	}}
}

func (c *Context) isNil(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && c.Info != nil && c.Info.Uses[id] == types.Universe.Lookup("nil")
}
