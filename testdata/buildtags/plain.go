// Package buildtags is the example for go test flags passed through after
// "--": unit.go and its test only build with -tags unit, and the tests only
// pass when the test binary gets -mode=e2e.
package buildtags

// Diff is built without tags.
func Diff(a, b int) int {
	return a - b
}
