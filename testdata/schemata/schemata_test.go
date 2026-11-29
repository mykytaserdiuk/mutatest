package schemata

import "testing"

func TestLess(t *testing.T) {
	calls := 0
	f := func() int { calls++; return 1 }
	g := func() int { calls++; return 2 }
	if !Less(f, g) {
		t.Error("Less(1, 2) = false")
	}
	if calls != 2 {
		t.Errorf("f and g called %d times, want 2", calls)
	}
}

func TestNewPoint(t *testing.T) {
	if p := NewPoint(2); p.X != 2 {
		t.Errorf("X = %d", p.X)
	}
}

func TestCount(t *testing.T) {
	if got := Count([]int{4, 5}); got != 2 {
		t.Errorf("Count = %d", got)
	}
}

func TestPick(t *testing.T) {
	if got := Pick([]int{1, 2, 3}, 1); got != 2 {
		t.Errorf("Pick = %d", got)
	}
}

func TestAll(t *testing.T) {
	if All(true, false, false) || !All(true, true, true) {
		t.Error("All is wrong")
	}
}

func TestOrder(t *testing.T) {
	if got := Order(); got != 5 {
		t.Errorf("Order = %d, want 5 (bump runs before counter is read)", got)
	}
}
