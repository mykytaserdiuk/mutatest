//go:build unit

package buildtags

// Clamp limits x to 10. Only built with -tags unit.
func Clamp(x int) int {
	if x > 10 {
		return 10
	}
	return x
}
