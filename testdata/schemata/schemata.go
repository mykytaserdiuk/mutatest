// Package schemata is the end-to-end example for mutant schemata
// (mutatest -schemata): its mutants must get the same status with one
// schema build as with one build per mutant.
package schemata

// Less compares f() and g(). The schema must call each exactly once.
func Less(f, g func() int) bool {
	return f() < g()
}

// Point is a point.
type Point struct{ X, Y int }

// NewPoint's constant Y cannot be switched at run time: the guard would
// take the address of a function call. It runs with its own overlay.
func NewPoint(x int) *Point {
	return &Point{X: x, Y: 1}
}

// Count's `n := 0` is a constant in a := statement: no switch possible.
func Count(xs []int) int {
	n := 0
	for range xs {
		n++
	}
	return n
}

// Pick has a guarded statement over two lines before the line whose
// mutants panic; the panic must name the original line.
func Pick(xs []int, i int) int {
	n := 0
	n = len(xs) -
		i
	return xs[len(xs)-n]
}

// All: swapping the first && regroups the operands in the mutated file
// (a || b && c is a || (b && c)); the guard must keep that meaning.
func All(a, b, c bool) bool {
	return a && b && c
}

var counter int

func bump() int { counter++; return 1 }

// Order: gc calls bump() before it reads the operand counter, so the
// result is 2*2 + 1. A guard around counter*2 alone would be a call
// evaluated before bump() and read counter too early (B30).
func Order() int {
	counter = 1
	return counter*2 + bump()
}
