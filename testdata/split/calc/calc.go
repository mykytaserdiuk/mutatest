// Package calc is tested only from the separate test packages in ../tests.
package calc

// Add returns a + b.
func Add(a, b int) int {
	return a + b
}

// Sign returns -1, 0 or 1.
func Sign(n int) int {
	if n > 0 {
		return 1
	}
	if n < 0 {
		return -1
	}
	return 0
}
