package engine

import "slices"

// Subset is a vertex subset — Ligra's vertexSubset — held either as a sorted
// slot list (sparse) or as a membership bitmap (dense). Both forms may be
// present; conversions are cached until the next mutation.
type Subset struct {
	n      int
	sparse []int32
	dense  []bool
	hasS   bool
	hasD   bool
	count  int
}

// NewSubset returns an empty subset over n slots.
func NewSubset(n int) *Subset {
	return &Subset{n: n}
}

// FromSlots returns a subset holding the given slots; they are sorted and
// deduplicated so the representation is canonical.
func FromSlots(n int, slots []int32) *Subset {
	s := NewSubset(n)
	s.SetSparse(slots)
	return s
}

// SetSparse replaces the membership with slots (copied, sorted, deduplicated).
// Out-of-range slots (< 0 or >= n) are ignored.
func (s *Subset) SetSparse(slots []int32) {
	s.sparse = s.sparse[:0]
	for _, v := range slots {
		if v >= 0 && int(v) < s.n {
			s.sparse = append(s.sparse, v)
		}
	}
	slices.Sort(s.sparse)
	s.sparse = slices.Compact(s.sparse)
	s.count = len(s.sparse)
	s.hasS, s.hasD = true, false
}

// SetDense replaces the membership with the bitmap (copied); if len(bits) < n
// the trailing slots are cleared to false.
func (s *Subset) SetDense(bits []bool) {
	if cap(s.dense) < s.n {
		s.dense = make([]bool, s.n)
	}
	s.dense = s.dense[:s.n]
	copied := copy(s.dense, bits)
	clear(s.dense[copied:])
	s.count = 0
	for _, b := range s.dense {
		if b {
			s.count++
		}
	}
	s.hasS, s.hasD = false, true
}

// Len is the member count.
func (s *Subset) Len() int { return s.count }

// IsEmpty reports an empty subset.
func (s *Subset) IsEmpty() bool { return s.count == 0 }

// Sparse returns the members as an ascending slot list, converting from the
// bitmap if needed. Shared; do not modify.
func (s *Subset) Sparse() []int32 {
	if !s.hasS {
		s.sparse = s.sparse[:0]
		for v, b := range s.dense {
			if b {
				s.sparse = append(s.sparse, int32(v))
			}
		}
		s.hasS = true
	}
	return s.sparse
}

// Dense returns the membership bitmap, converting from the list if needed.
// Shared; do not modify.
func (s *Subset) Dense() []bool {
	if !s.hasD {
		if cap(s.dense) < s.n {
			s.dense = make([]bool, s.n)
		}
		s.dense = s.dense[:s.n]
		clear(s.dense)
		for _, v := range s.sparse {
			s.dense[v] = true
		}
		s.hasD = true
	}
	return s.dense
}

// Contains reports membership of v (false for out-of-range slots).
func (s *Subset) Contains(v int32) bool {
	if v < 0 || int(v) >= s.n {
		return false
	}
	if s.hasD {
		return s.dense[v]
	}
	_, ok := slices.BinarySearch(s.sparse, v)
	return ok
}
