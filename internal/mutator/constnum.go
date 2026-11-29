package mutator

import (
	"go/ast"
	"go/constant"
	"go/token"
	"slices"
)

// ConstNum changes integer and float literals: zero becomes 1, any other
// value becomes 0 and (for integers) n+1.
type ConstNum struct{}

func (ConstNum) ID() string { return "const-num" }

func (ConstNum) Mutations(n ast.Node, c *Context) []Mutation {
	lit, ok := n.(*ast.BasicLit)
	if !ok || (lit.Kind != token.INT && lit.Kind != token.FLOAT) || !c.mutableLiteral(lit) || c.resultDiscarded(lit) {
		return nil
	}
	v := constant.MakeFromLiteral(lit.Value, lit.Kind, 0)
	if v.Kind() == constant.Unknown {
		return nil
	}

	var repls []string
	if constant.Sign(v) == 0 {
		repls = append(repls, "1")
	} else {
		if !c.isDivisor(lit) {
			repls = append(repls, "0")
		}
		if v.Kind() == constant.Int {
			repls = append(repls, constant.BinaryOp(v, token.ADD, constant.MakeInt64(1)).ExactString())
		}
	}

	ctx := c.Parent()
	if ctx == nil {
		ctx = lit
	}
	out := make([]Mutation, len(repls))
	for i, r := range repls {
		out[i] = Mutation{Start: lit.Pos(), End: lit.End(), Replacement: r, Context: ctx}
	}
	return out
}

// mutableLiteral excludes literals whose change is likely not to compile:
// const declarations, array lengths, case values (duplicates) and
// composite-literal keys (duplicate indices).
func (c *Context) mutableLiteral(lit *ast.BasicLit) bool {
	child := ast.Node(lit)
	for i := len(c.Stack) - 1; i >= 0; i-- {
		switch p := c.Stack[i].(type) {
		case *ast.GenDecl:
			if p.Tok == token.CONST {
				return false
			}
		case *ast.ArrayType:
			if p.Len == child {
				return false
			}
		case *ast.CaseClause:
			// Case values must stay distinct; the body is fine.
			return !slices.ContainsFunc(p.List, func(e ast.Expr) bool { return e == child })
		case *ast.KeyValueExpr:
			if p.Key == child {
				return false
			}
		case *ast.BlockStmt, *ast.FuncDecl, *ast.FuncLit:
			return true // statements below are not inside the constructs above
		}
		child = c.Stack[i]
	}
	return true
}

// isDivisor reports whether lit is the right operand of / or %, where a
// zero would not compile.
func (c *Context) isDivisor(lit *ast.BasicLit) bool {
	be, ok := c.Parent().(*ast.BinaryExpr)
	return ok && be.Y == lit && (be.Op == token.QUO || be.Op == token.REM)
}
