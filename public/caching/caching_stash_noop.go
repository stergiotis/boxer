package caching

// NoopStash is a zero-capacity L2 stash that discards every demoted or
// spilled entry. Pass [NewNoopStash] to [WithStash] for a pure single-tier
// L1 cache with zero L2 lookup or memory overhead.
//
// Add always reports evicted=true (data loss) because nothing is retained;
// Len and Cap always return 0. Because it intentionally discards entries,
// NoopStash does not implement round-trip storage (it is exempt from
// stashtest.Run).
//
// Caveat: when L1 is completely pinned (epoch-pinned or sticky-pinned via
// Pin), new unpinned insertions spill to L2 and are discarded immediately.
// Do not pair NoopStash with single-epoch working sets exceeding L1 capacity
// or with two-step write-through (AddItem followed by Pin) when L1 may fill
// with pinned entries — use a bounded stash (e.g. SliceStash or MapStash)
// so spilled entries survive until Pin hoists them.
type NoopStash[K comparable, V any] struct{}

var _ StashBackendI[string, int] = (*NoopStash[string, int])(nil)

// NewNoopStash returns a stash backend that disables L2 storage.
func NewNoopStash[K comparable, V any]() *NoopStash[K, V] {
	return &NoopStash[K, V]{}
}

func (s *NoopStash[K, V]) GetAndRemove(K) (e StashEntry[V], found bool) {
	return e, false
}

func (s *NoopStash[K, V]) Add(K, StashEntry[V]) (evicted bool) {
	return true
}

func (s *NoopStash[K, V]) Delete(K) {}
func (s *NoopStash[K, V]) Len() int { return 0 }
func (s *NoopStash[K, V]) Cap() int { return 0 }
func (s *NoopStash[K, V]) Clear()   {}
