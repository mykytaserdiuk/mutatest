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

func (Arith) Mutations(n ast.Node, c *Context) []Mutation {
	be, to, ok := binarySwap(n, c, arithSwaps)
	// "+" is also string concatenation; only mutate numeric operands.
	if !ok || !isNumeric(c.typeOf(be.X)) {
		return nil
	}
	// x * 0 -> x / 0 does not compile.
	if to == token.QUO && c.isZeroConst(be.Y) {
		return nil
	}
	// x * 1 == x / 1 and x * -1 == x / -1 (also for the minimum integer):
	// always equivalent (B26).
	if (be.Op == token.MUL || be.Op == token.QUO) && c.isUnitConst(be.Y) {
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

func (Relational) Mutations(n ast.Node, c *Context) []Mutation {
	if be, to, ok := binarySwap(n, c, relationalSwaps); ok {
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

func (Equality) Mutations(n ast.Node, c *Context) []Mutation {
	if be, to, ok := binarySwap(n, c, equalitySwaps); ok {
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

func (Logical) Mutations(n ast.Node, c *Context) []Mutation {
	if be, to, ok := binarySwap(n, c, logicalSwaps); ok {
		return replaceOp(be, to)
	}
	return nil
}

// binarySwap matches a non-constant binary expression whose operator has a
// replacement in swaps. Constant expressions are skipped: mutating them can
// break compilation (overflow, division by zero, array lengths).
func binarySwap(n ast.Node, c *Context, swaps map[token.Token]token.Token) (*ast.BinaryExpr, token.Token, bool) {
	be, ok := n.(*ast.BinaryExpr)
	if !ok {
		return nil, token.ILLEGAL, false
	}
	to, ok := swaps[be.Op]
	if !ok || c.isConstant(be) {
		return nil, token.ILLEGAL, false
	}
	return be, to, true
}

func replaceOp(be *ast.BinaryExpr, to token.Token) []Mutation {
	return []Mutation{replaceToken(be.OpPos, be.Op, to, be)}
}

func replaceToken(pos token.Pos, from, to token.Token, ctx ast.Node) Mutation {
	return Mutation{
		Start:       pos,
		End:         pos + token.Pos(len(from.String())),
		Replacement: to.String(),
		Context:     ctx,
	}
}

func isNumeric(t types.Type) bool {
	if t == nil {
		return false
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsNumeric != 0
}

// isUnitConst reports whether e is a numeric constant equal to 1 or -1.
func (c *Context) isUnitConst(e ast.Expr) bool {
	if c.Info == nil {
		return false
	}
	tv, ok := c.Info.Types[e]
	if !ok || tv.Value == nil {
		return false
	}
	switch tv.Value.Kind() {
	case constant.Int, constant.Float:
		one := constant.MakeInt64(1)
		return constant.Compare(tv.Value, token.EQL, one) || constant.Compare(tv.Value, token.EQL, constant.UnaryOp(token.SUB, one, 0))
	}
	return false
}

// isZeroConst reports whether e is a numeric constant equal to zero.
func (c *Context) isZeroConst(e ast.Expr) bool {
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
	}
	return false
}
