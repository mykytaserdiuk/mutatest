package calc

import "testing"

func TestAdd(t *testing.T) {
	if got := Add(2, 3); got != 5 {
		t.Fatalf("Add(2, 3) = %d, want 5", got)
	}
}

func TestMax(t *testing.T) {
	if Max(3, 1) != 3 || Max(1, 3) != 3 {
		t.Fatal("Max is wrong")
	}
}

func TestIsAdult(t *testing.T) {
	if !IsAdult(30) {
		t.Fatal("30 should be adult")
	}
	if IsAdult(5) {
		t.Fatal("5 should not be adult")
	}
}

func TestBoth(t *testing.T) {
	if !Both(true, true) {
		t.Fatal("Both(true, true) should be true")
	}
}

func TestSumTo(t *testing.T) {
	if got := SumTo(3); got != 6 {
		t.Fatalf("SumTo(3) = %d, want 6", got)
	}
}

func TestEnabled(t *testing.T) {
	if !Enabled() {
		t.Fatal("feature should be enabled")
	}
}

func TestGreeting(t *testing.T) {
	if got := Greeting("bob"); got != "hi bob" {
		t.Fatalf("Greeting = %q", got)
	}
}
