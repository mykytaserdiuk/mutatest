package sign

import (
	"testing"

	"split/calc"
)

// Deliberately weak: 0 is never checked, so the boundary mutants of
// n > 0 and n < 0 survive.
func TestSign(t *testing.T) {
	if calc.Sign(5) != 1 || calc.Sign(-5) != -1 {
		t.Error("wrong sign")
	}
}
