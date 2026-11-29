package mutator

import (
	"go/ast"
	"go/token"
	"go/types"
)

// ConstBool swaps the predeclared constants true and false.
type ConstBool struct{}

func (ConstBool) ID() string { return "const-bool" }

func (ConstBool) Mutations(n ast.Node, c *Context) []Mutation {
	id, ok := n.(*ast.Ident)
	if !ok || (id.Name != "true" && id.Name != "false") || c.Info == nil {
		return nil
	}
	// Only the universe constants, not a shadowing local named "true".
	if obj := c.Info.Uses[id]; obj == nil || obj != types.Universe.Lookup(id.Name) {
		return nil
	}
	// `x == true → x == false` behaves like equality's `x != true`.
	if c.operandOfComparison() || c.resultDiscarded(id) {
		return nil
	}
	repl := "true"
	if id.Name == "true" {
		repl = "false"
	}
	return []Mutation{{Start: id.Pos(), End: id.End(), Replacement: repl, Context: id}}
}

// operandOfComparison reports whether the current node is (in parentheses)
// an operand of an == or != comparison.
func (c *Context) operandOfComparison() bool {
	for i := len(c.Stack) - 1; i >= 0; i-- {
		switch p := c.Stack[i].(type) {
		case *ast.ParenExpr:
			continue
		case *ast.BinaryExpr:
			return p.Op == token.EQL || p.Op == token.NEQ
		}
		return false
	}
	return false
}
