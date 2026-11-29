// Package unused is not imported by any test: it never gets mutants.
package unused

// Sub returns a - b.
func Sub(a, b int) int {
	return a - b
}
