// Package inventory is an example for the v0.2 mutators used by the
// mutatest end-to-end test. Its tests are deliberately incomplete.
package inventory

import "errors"

// ErrEmpty is returned by Take when the stock is empty.
var ErrEmpty = errors.New("empty")

// Limit is the maximum stock. Constants in const declarations are never mutated.
const Limit = 100

// Stock counts items and logs operations.
type Stock struct {
	items int
	log   []string
}

// Add adds n items.
func (s *Stock) Add(n int) {
	s.items += n
	s.record("add")
}

// Take removes one item and returns how many are left.
func (s *Stock) Take() (int, error) {
	if s.items == 0 {
		return 0, ErrEmpty
	}
	s.items--
	return s.items, nil
}

// Full reports whether the stock reached the limit.
func (s *Stock) Full() bool {
	return s.items >= Limit //mutatest:ignore
}

func (s *Stock) record(op string) {
	s.log = append(s.log, op)
}

// Load creates a stock from a loader function.
func Load(load func() (int, error)) (*Stock, error) {
	n, err := load()
	if err != nil {
		return nil, err
	}
	return &Stock{items: n}, nil
}

// Discount returns the discount in percent for an order of qty items.
func Discount(qty int) int {
	if qty > 10 {
		return 5
	}
	return 0
}
