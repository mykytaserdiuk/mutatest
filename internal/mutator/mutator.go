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

// Mutator proposes mutations for AST nodes. Implementations must only
// propose mutations that still type-check; info may be incomplete if the
// package has type errors, in which case uncertain nodes are skipped.
type Mutator interface {
	ID() string
	Mutations(n ast.Node, info *types.Info) []Mutation
}

// All returns every available mutator in a fixed order.
func All() []Mutator {
	return []Mutator{Arith{}, Relational{}, Equality{}, Logical{}, ConstBool{}}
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
