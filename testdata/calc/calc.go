// Package calc is a small example used by the mutatest end-to-end test.
// Its tests are deliberately weak, so some mutants survive.
package calc

// Add returns the sum of a and b.
func Add(a, b int) int {
	return a + b
}

// Max returns the larger of a and b.
func Max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// IsAdult reports whether age is at least 18.
func IsAdult(age int) bool {
	return age >= 18
}

// Both reports whether a and b are both true.
func Both(a, b bool) bool {
	return a && b
}

// SumTo returns the sum of the numbers from 1 to n.
func SumTo(n int) int {
	s := 0
	for i := 1; i <= n; i++ {
		s += i
	}
	return s
}

// Enabled reports whether the feature is enabled.
func Enabled() bool {
	return true
}

// Greeting returns a greeting. String concatenation must not be mutated.
func Greeting(name string) string {
	return "hi " + name
}

// Unused is not called by any test, so its mutants are not covered.
func Unused(x int) bool {
	return x == 0
}
