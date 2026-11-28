package inventory

import "testing"

func TestAddTake(t *testing.T) {
	var s Stock
	s.Add(3)
	n, err := s.Take()
	if err != nil || n != 2 {
		t.Fatalf("Take() = %d, %v; want 2, nil", n, err)
	}
}

func TestTakeEmpty(t *testing.T) {
	var s Stock
	if _, err := s.Take(); err != ErrEmpty {
		t.Fatalf("Take() error = %v, want ErrEmpty", err)
	}
}

func TestLoad(t *testing.T) {
	s, err := Load(func() (int, error) { return 4, nil })
	if err != nil || s.items != 4 {
		t.Fatalf("Load() = %+v, %v", s, err)
	}
}

func TestDiscount(t *testing.T) {
	if got := Discount(20); got != 5 {
		t.Fatalf("Discount(20) = %d, want 5", got)
	}
}

// TestFull executes Full so that its //mutatest:ignore directive is
// exercised: only executed code gets mutants, ignored ones show as SKIPPED.
func TestFull(t *testing.T) {
	var s Stock
	if s.Full() {
		t.Fatal("empty stock is full")
	}
}
