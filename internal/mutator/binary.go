package mutator

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

// Arith swaps arithmetic operators on numeric operands.
type Arith struct{}

var arithSwaps = map[token.Token]token.Token{
	token.ADD: token.SUB,
	token.SUB: token.ADD,
	token.MUL: token.QUO,
	token.QUO: token.MUL,
	token.REM: token.MUL,
}

func (Arith) ID() string { return "arith" }

func (Arith) Mutations(n ast.Node, info *types.Info) []Mutation {
	be, to, ok := binarySwap(n, info, arithSwaps)
	// "+" is also string concatenation; only mutate numeric operands.
	if !ok || !isNumeric(info, be.X) {
		return nil
	}
	// x * 0 -> x / 0 does not compile.
	if to == token.QUO && isZero(info, be.Y) {
		return nil
	}
	return replaceOp(be, to)
}

// Relational swaps ordering operators (off-by-one / boundary errors).
type Relational struct{}

var relationalSwaps = map[token.Token]token.Token{
	token.LSS: token.LEQ,
	token.LEQ: token.LSS,
	token.GTR: token.GEQ,
	token.GEQ: token.GTR,
}

func (Relational) ID() string { return "relational" }

func (Relational) Mutations(n ast.Node, info *types.Info) []Mutation {
	if be, to, ok := binarySwap(n, info, relationalSwaps); ok {
		return replaceOp(be, to)
	}
	return nil
}

// Equality swaps == and !=.
type Equality struct{}

var equalitySwaps = map[token.Token]token.Token{
	token.EQL: token.NEQ,
	token.NEQ: token.EQL,
}

func (Equality) ID() string { return "equality" }

func (Equality) Mutations(n ast.Node, info *types.Info) []Mutation {
	if be, to, ok := binarySwap(n, info, equalitySwaps); ok {
		return replaceOp(be, to)
	}
	return nil
}

// Logical swaps && and ||.
type Logical struct{}

var logicalSwaps = map[token.Token]token.Token{
	token.LAND: token.LOR,
	token.LOR:  token.LAND,
}

func (Logical) ID() string { return "logical" }

func (Logical) Mutations(n ast.Node, info *types.Info) []Mutation {
	if be, to, ok := binarySwap(n, info, logicalSwaps); ok {
		return replaceOp(be, to)
	}
	return nil
}

// binarySwap matches a non-constant binary expression whose operator has a
// replacement in swaps. Constant expressions are skipped: mutating them can
// break compilation (overflow, division by zero, array lengths).
func binarySwap(n ast.Node, info *types.Info, swaps map[token.Token]token.Token) (*ast.BinaryExpr, token.Token, bool) {
	be, ok := n.(*ast.BinaryExpr)
	if !ok {
		return nil, token.ILLEGAL, false
	}
	to, ok := swaps[be.Op]
	if !ok || isConstant(info, be) {
		return nil, token.ILLEGAL, false
	}
	return be, to, true
}

func replaceOp(be *ast.BinaryExpr, to token.Token) []Mutation {
	return []Mutation{{
		Start:       be.OpPos,
		End:         be.OpPos + token.Pos(len(be.Op.String())),
		Replacement: to.String(),
		Context:     be,
	}}
}

func isConstant(info *types.Info, e ast.Expr) bool {
	if info == nil {
		return false
	}
	tv, ok := info.Types[e]
	return ok && tv.Value != nil
}

func isNumeric(info *types.Info, e ast.Expr) bool {
	if info == nil {
		return false
	}
	t := info.TypeOf(e)
	if t == nil {
		return false
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsNumeric != 0
}

func isZero(info *types.Info, e ast.Expr) bool {
	tv, ok := info.Types[e]
	if !ok || tv.Value == nil {
		return false
	}
	switch tv.Value.Kind() {
	case constant.Int, constant.Float, constant.Complex:
		return constant.Sign(tv.Value) == 0
	}
	return false
}
