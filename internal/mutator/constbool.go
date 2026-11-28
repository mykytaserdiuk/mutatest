package mutator

import (
	"go/ast"
	"go/types"
)

// ConstBool swaps the predeclared constants true and false.
type ConstBool struct{}

func (ConstBool) ID() string { return "const-bool" }

func (ConstBool) Mutations(n ast.Node, info *types.Info) []Mutation {
	id, ok := n.(*ast.Ident)
	if !ok || (id.Name != "true" && id.Name != "false") || info == nil {
		return nil
	}
	// Only the universe constants, not a shadowing local named "true".
	if obj := info.Uses[id]; obj == nil || obj != types.Universe.Lookup(id.Name) {
		return nil
	}
	repl := "true"
	if id.Name == "true" {
		repl = "false"
	}
	return []Mutation{{Start: id.Pos(), End: id.End(), Replacement: repl, Context: id}}
}
