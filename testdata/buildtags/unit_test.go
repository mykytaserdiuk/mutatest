//go:build unit

package buildtags

import "testing"

// The boundary x == 10 is never tested: x > 10 → x >= 10 survives.
func TestClamp(t *testing.T) {
	if Clamp(20) != 10 || Clamp(1) != 1 {
		t.Fatal("Clamp")
	}
}
