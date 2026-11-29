// Package mutator defines mutation operators. Each operator inspects one AST
// node at a time and proposes byte-range replacements for it.
package mutator

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

// Mutation is a single proposed change: replace the source between Start
// and End with Replacement.
type Mutation struct {
	Start, End  token.Pos
	Replacement string
	// Context is the enclosing node shown in reports (e.g. the whole binary
	// expression). It must contain [Start, End).
	Context ast.Node
}

// Context gives mutators access to everything known about the node.
type Context struct {
	Fset *token.FileSet
	Src  []byte         // source of the file being mutated
	Info *types.Info    // may be incomplete if the package has type errors
	Pkg  *types.Package // the package being mutated; may be nil

	// Files are all parsed files of the package (with Info), TestNames the
	// identifiers of its in-package test files (see TestNames). Both are
	// optional; without Files no result counts as discarded.
	Files     []*ast.File
	TestNames map[string]bool

	// Stack holds the ancestors of the current node, outermost first.
	Stack []ast.Node

	// Lazily built per file, see dropsLastUse.
	uses       map[any]int
	alias      map[types.Object]types.Object
	dotImports map[*types.Package]*ast.ImportSpec
	discarded  map[*types.Func]bool // see discardedFuncs
}

// Text returns the source text of n.
func (c *Context) Text(n ast.Node) string {
	return string(c.Src[c.Fset.Position(n.Pos()).Offset:c.Fset.Position(n.End()).Offset])
}

// Parent returns the direct parent of the current node, or nil.
func (c *Context) Parent() ast.Node {
	if len(c.Stack) == 0 {
		return nil
	}
	return c.Stack[len(c.Stack)-1]
}

// Mutator proposes mutations for AST nodes. Implementations must only
// propose mutations that still compile; when type information is missing
// for a node, they skip it.
type Mutator interface {
	ID() string
	Mutations(n ast.Node, c *Context) []Mutation
}

// Walk visits every node of f in source order and calls emit for each
// mutation proposed by ms. It maintains c.Stack while walking.
func Walk(f *ast.File, c *Context, ms []Mutator, emit func(Mutator, Mutation)) {
	c.Stack = c.Stack[:0]
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			c.Stack = c.Stack[:len(c.Stack)-1]
			return false
		}
		for _, m := range ms {
			for _, mt := range m.Mutations(n, c) {
				emit(m, mt)
			}
		}
		c.Stack = append(c.Stack, n)
		return true
	})
}

// All returns every available mutator in a fixed order.
func All() []Mutator {
	return []Mutator{
		Arith{}, Relational{}, Equality{}, Logical{}, ConstBool{},
		ConstNum{}, NegateCond{}, IfErr{}, IncDec{}, AssignOp{}, ReturnZero{}, RemoveCall{Skip: defaultSkipCalls},
	}
}

// IDs returns the IDs of all available mutators.
func IDs() []string {
	all := All()
	ids := make([]string, len(all))
	for i, m := range all {
		ids[i] = m.ID()
	}
	return ids
}

// Select returns the mutators with the given IDs, or all mutators if ids
// is empty.
func Select(ids []string) ([]Mutator, error) {
	if len(ids) == 0 {
		return All(), nil
	}
	byID := make(map[string]Mutator)
	for _, m := range All() {
		byID[m.ID()] = m
	}
	var out []Mutator
	seen := make(map[string]bool)
	for _, id := range ids {
		m, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("mutator: unknown mutator %q (known: %s)", id, strings.Join(IDs(), ", "))
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, m)
		}
	}
	return out, nil
}

// typeOf returns the type of e, or nil if unknown.
func (c *Context) typeOf(e ast.Expr) types.Type {
	if c.Info == nil {
		return nil
	}
	return c.Info.TypeOf(e)
}

// constValue reports whether e is a constant expression.
func (c *Context) isConstant(e ast.Expr) bool {
	if c.Info == nil {
		return false
	}
	tv, ok := c.Info.Types[e]
	return ok && tv.Value != nil
}
