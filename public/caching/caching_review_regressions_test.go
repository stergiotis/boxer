package caching

// Regression suite for the 2026-07-04 adversarial review. Each
// test is the inverted form of a confirmed defect repro (R1–R15): it
// asserts the remediated behavior, so a regression re-introducing the
// defect fails here.

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// R1: an open circuit breaker must never be laundered into a phantom
// zero-value hit via stash demotion. (Pre-fix: a failed fetch left a
// zero-value placeholder in L1 that eviction demoted to the stash, and a
// later Get served it as a legitimate hit.)
func TestRegressionR1_NoPhantomHitFromFailedFetch(t *testing.T) {
	f := NewMockFetcher()
	f.failKeys["Fail"] = true
	c := NewReadThroughCache[string, int, int](1, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))
	c.SetErrorBackoff(time.Hour)

	for range c.WorkItem(1) {
		c.Get("Fail")
	}
	for range c.IterateRestWorkItems(context.Background()) {
	}
	assert.Equal(t, 0, c.Len(), "a failed fetch must not materialize L1 entries")

	// Unpin and apply insert pressure — the pre-fix laundering path.
	c.AdvanceEpoch()
	c.AddItem("Other", 7)

	v, has := c.Get("Fail")
	assert.False(t, has, "breaker open: must miss, not serve a phantom")
	assert.Zero(t, v)

	// The breaker must still suppress the fetch.
	priorCalls := f.fetchCalls
	for range c.IterateRestWorkItems(context.Background()) {
	}
	assert.Equal(t, priorCalls, f.fetchCalls, "no retry within the backoff window")
}

// R2: staleness must survive an L1→stash demotion. A strict Get on the
// demoted entry misses and queues the refresh; GetAcceptStale keeps serving
// the old value (the SWR contract) until fresh data lands.
func TestRegressionR2_StalenessSurvivesDemotion(t *testing.T) {
	f := NewMockFetcher()
	f.data["K"] = 999
	c := NewReadThroughCache[string, int, int](1, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	c.AddItem("K", 1)
	c.MarkAsStale("K")
	c.AdvanceEpoch()
	c.AddItem("Other", 2) // demotes stale K into the stash

	_, has := c.Get("K")
	assert.False(t, has, "strict Get on a demoted stale entry must miss")

	v, has, stale := c.GetAcceptStale("K")
	assert.True(t, has, "SWR must keep serving the demoted stale value")
	assert.True(t, stale)
	assert.Equal(t, 1, v)

	for range c.IterateRestWorkItems(context.Background()) {
	}
	v, has = c.Get("K")
	assert.True(t, has, "refresh queued by the stale read must have landed")
	assert.Equal(t, 999, v)
}

// R3: MarkAsStale must reach stash-resident entries (pre-fix it silently
// no-oped, dropping the external-writer invalidation signal).
func TestRegressionR3_MarkAsStaleReachesStash(t *testing.T) {
	f := NewMockFetcher()
	f.data["K"] = 999
	c := NewReadThroughCache[string, int, int](1, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	c.AddItem("K", 1)
	c.AdvanceEpoch()
	c.AddItem("Other", 2) // K now stash-resident (fresh)
	c.MarkAsStale("K")

	_, has := c.Get("K")
	assert.False(t, has, "strict Get after MarkAsStale must miss and queue")

	for range c.IterateRestWorkItems(context.Background()) {
	}
	v, has := c.Get("K")
	assert.True(t, has)
	assert.Equal(t, 999, v, "the queued refetch must deliver the fresh value")
}

// R4: breaking out of a WorkItem loop must not leak the work-item context
// into later bare Gets; nesting must restore the outer context.
func TestRegressionR4_WorkItemContextRestoredOnBreak(t *testing.T) {
	f := NewMockFetcher()
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	for range c.WorkItem(1) {
		break // user bails out early
	}
	c.Get("X") // bare Get: no active work item, miss must not register one

	yielded := 0
	for range c.IterateRestWorkItems(context.Background()) {
		yielded++
	}
	assert.Equal(t, 0, yielded, "no work item may leak past the break")

	// Nesting: the outer context must be restored after the inner loop.
	var got []int
	for range c.WorkItem(2) {
		for range c.WorkItem(3) {
		}
		c.Get("Y") // must register under the OUTER item 2
	}
	for w := range c.IterateRestWorkItems(context.Background()) {
		got = append(got, w)
	}
	assert.Equal(t, []int{2}, got, "outer work-item context must survive nesting")
}

// R5: stash Add of an existing key updates in place — never duplicates,
// and the newest value/flag wins (pre-fix SliceStash appended a duplicate
// and served the OLDER value).
func TestRegressionR5_SliceStashUpdateInPlace(t *testing.T) {
	s := NewSliceStash[string, int](4)
	s.Add("k", StashEntry[int]{Value: 1})
	s.Add("k", StashEntry[int]{Value: 2, Stale: true})
	assert.Equal(t, 1, s.Len(), "no duplicate entries")
	e, found := s.GetAndRemove("k")
	assert.True(t, found)
	assert.Equal(t, 2, e.Value, "newest value wins")
	assert.True(t, e.Stale, "newest stale flag wins")
	assert.Equal(t, 0, s.Len())
}

// R6: a failing wide fetch must not grow L1 (pre-fix: one error placeholder
// per failed key, unbounded); breaker bookkeeping is bounded separately.
func TestRegressionR6_FailedFetchDoesNotGrowL1(t *testing.T) {
	f := NewMockFetcher()
	f.failKeys["k-0"] = true // fails the whole partition-0 batch
	c := NewReadThroughCache[string, int, int](2, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](2)))

	for range c.WorkItem(1) {
		for i := range 100 {
			c.Get(fmt.Sprintf("k-%d", i))
		}
	}
	for range c.IterateRestWorkItems(context.Background()) {
	}
	assert.Equal(t, 0, c.Len(), "no placeholders in L1")
	assert.LessOrEqual(t, len(c.errorUntil), c.sideTableBound, "breaker table respects its bound")
}

// R7 / R15: in-memory stash constructors reject unusable capacities up
// front (pre-fix: SliceStash(0) panicked on first Add, MapStash(0) held an
// item above its cap and reported a phantom eviction).
func TestRegressionR7R15_StashConstructorsValidateCapacity(t *testing.T) {
	assert.Panics(t, func() { NewSliceStash[string, int](0) })
	assert.Panics(t, func() { NewMapStash[string, int](-1) })
	assert.Panics(t, func() {
		NewReadThroughCache[string, int, int](0, NewMockFetcher(), FetchCriteria{})
	}, "cache constructor validates capacity too")
}

// R8: a work item whose keys were flushed synchronously (another item's Max
// trigger) must be yielded by IterateReadyWorkItems even though the key
// queue is empty.
func TestRegressionR8_ReadyItemsYieldedWhenQueueEmpty(t *testing.T) {
	f := NewMockFetcher()
	f.data["A"], f.data["B"] = 1, 2
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{MaxKeys: 2},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	// Item 1 queues "A" (below MaxKeys) and suspends.
	for range c.WorkItem(1) {
		c.Get("A")
	}
	assert.Equal(t, 0, f.fetchCalls)

	// Item 2's miss on "B" trips MaxKeys=2: the synchronous flush delivers
	// BOTH keys, and the triggering Get re-routes to the fresh value, so
	// item 2 completes inside its discovery pass.
	completed2 := false
	for range c.WorkItem(2) {
		if v, has := c.Get("B"); has {
			assert.Equal(t, 2, v)
			completed2 = true
		}
	}
	assert.True(t, completed2, "Max-triggered flush must satisfy the triggering Get in-call")
	assert.Equal(t, 1, f.fetchCalls)
	assert.Equal(t, 0, c.QueuedKeys())

	// Item 1 is pending, its data is cached, the queue is empty:
	// IterateReadyWorkItems must yield it (pre-fix it yielded nothing).
	completed1 := false
	ready := 0
	for range c.IterateReadyWorkItems(context.Background()) {
		ready++
		if v, has := c.Get("A"); has {
			assert.Equal(t, 1, v)
			completed1 = true
		}
	}
	assert.Equal(t, 1, ready, "ready-with-data item must be yielded")
	assert.True(t, completed1)
	assert.Equal(t, 1, f.fetchCalls, "no extra fetch was needed")
}

// R9: breaking out of a replay loop must not drop the un-yielded pending
// work items — they stay pending for the next iterate call.
func TestRegressionR9_ReplayBreakKeepsPendingItems(t *testing.T) {
	f := NewMockFetcher()
	f.data["A"], f.data["B"] = 1, 2
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	for range c.WorkItem(1) {
		c.Get("A")
	}
	for range c.WorkItem(2) {
		c.Get("B")
	}
	for range c.IterateRestWorkItems(context.Background()) {
		break // consumer bails after the first item
	}
	n := 0
	for range c.IterateRestWorkItems(context.Background()) {
		n++
	}
	assert.Equal(t, 1, n, "the not-yet-yielded work item must survive the break")
}

// R10: with negative caching enabled, a key that does not exist upstream
// quiesces the flush-until-quiet replay loop after ONE upstream probe.
func TestRegressionR10_NegativeCachingQuiescesAbsentKeys(t *testing.T) {
	f := NewMockFetcher() // upstream has no data at all
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)),
		WithNegativeCaching[string, int, int](time.Hour))
	now := time.Unix(1000, 0)
	c.nowFn = func() time.Time { return now }

	step := func() { c.Get("ghost") }
	for range c.WorkItem(1) {
		step()
	}

	quiesced := false
	for range 5 {
		n := 0
		for range c.IterateRestWorkItems(context.Background()) {
			n++
			step()
		}
		if n == 0 {
			quiesced = true
			break
		}
	}
	assert.True(t, quiesced, "replay loop must terminate on an absent key")
	assert.Equal(t, 1, f.fetchCalls, "exactly one upstream probe within the TTL")

	// TTL expiry re-opens the key for probing.
	now = now.Add(2 * time.Hour)
	c.Get("ghost")
	assert.Equal(t, 1, c.QueuedKeys(), "expired absent mark allows a re-queue")
}

// R10 (default): without WithNegativeCaching the pre-existing semantics are
// preserved — absent keys re-probe on every flush. This pins the opt-in
// nature of the feature; if this test starts failing because the loop
// quiesces, negative caching leaked into the default configuration.
func TestRegressionR10_DefaultKeepsReprobingAbsentKeys(t *testing.T) {
	f := NewMockFetcher()
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	step := func() { c.Get("ghost") }
	for range c.WorkItem(1) {
		step()
	}
	for range 3 {
		n := 0
		for range c.IterateRestWorkItems(context.Background()) {
			n++
			step()
		}
		assert.Equal(t, 1, n, "work item stays pending by default")
	}
	assert.Equal(t, 3, f.fetchCalls, "one probe per flush by default")
}

// R11: Delete must dequeue — an invalidated key must not be resurrected by
// the in-flight fetch queue.
func TestRegressionR11_DeleteDequeues(t *testing.T) {
	f := NewMockFetcher()
	f.data["K"] = 1
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	for range c.WorkItem(1) {
		c.Get("K")
	}
	c.Delete("K")
	for range c.IterateRestWorkItems(context.Background()) {
	}
	assert.Equal(t, 0, f.fetchCalls, "dequeued key must not reach the fetcher")
	assert.Equal(t, 0, c.Len(), "invalidated key must not reappear")
}

// R12: Max thresholds fire synchronously on the stale-requeue path too,
// matching the documented FetchCriteria contract — and the triggering Get
// re-routes onto the refreshed entry, so it returns the fresh value
// directly instead of a miss.
func TestRegressionR12_StaleRequeueTriggersMaxCriteria(t *testing.T) {
	f := NewMockFetcher()
	f.data["S"] = 2
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{MaxKeys: 1},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	c.AddItem("S", 1)
	c.MarkAsStale("S")
	v, has := c.Get("S")
	assert.Equal(t, 1, f.fetchCalls, "MaxKeys reached via the stale path must flush synchronously")
	assert.True(t, has, "the synchronous refresh satisfies the triggering Get")
	assert.Equal(t, 2, v)

	// The failure variant: the refresh errors, so the strict read stays a
	// miss and the stale value remains for accept-stale readers.
	f.failKeys["S2"] = true
	c.AddItem("S2", 10)
	c.MarkAsStale("S2")
	_, has = c.Get("S2")
	assert.False(t, has, "failed synchronous refresh keeps the strict miss")
	sv, has, stale := c.GetAcceptStale("S2")
	assert.True(t, has)
	assert.True(t, stale)
	assert.Equal(t, 10, sv, "stale value survives the failed synchronous refresh")
}

// R13: a failed refresh must not hide the still-held stale value —
// GetAcceptStale keeps serving it through the whole breaker window
// (stale-while-revalidate survives outages).
func TestRegressionR13_StaleValueServedThroughFailedRefresh(t *testing.T) {
	f := NewMockFetcher()
	f.failKeys["K"] = true
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))
	c.SetErrorBackoff(time.Hour)
	now := time.Unix(1000, 0)
	c.nowFn = func() time.Time { return now }

	c.AddItem("K", 42)
	c.MarkAsStale("K")
	for range c.WorkItem(1) {
		c.GetAcceptStale("K") // serves 42, queues the refresh
	}
	for range c.IterateRestWorkItems(context.Background()) {
	} // refresh fails; breaker opens
	assert.Equal(t, 1, f.fetchCalls)

	v, has, stale := c.GetAcceptStale("K")
	assert.True(t, has, "stale value must stay servable during the outage")
	assert.True(t, stale)
	assert.Equal(t, 42, v)
	assert.Equal(t, 0, c.QueuedKeys(), "breaker suppresses the re-queue")

	// Outage ends: backoff expires and the upstream recovers.
	now = now.Add(2 * time.Hour)
	delete(f.failKeys, "K")
	f.data["K"] = 100

	v, has, stale = c.GetAcceptStale("K")
	assert.True(t, has)
	assert.True(t, stale, "still stale until the refresh lands")
	assert.Equal(t, 42, v)
	for range c.IterateRestWorkItems(context.Background()) {
	}
	v, has = c.Get("K")
	assert.True(t, has)
	assert.Equal(t, 100, v, "recovered refresh replaces the stale value")
}

// R14: AddItemSlice validates the slice lengths instead of panicking with a
// bare index error deep in the loop.
func TestRegressionR14_AddItemSliceValidatesLengths(t *testing.T) {
	f := NewMockFetcher()
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))
	assert.Panics(t, func() {
		c.AddItemSlice([]string{"a", "b"}, []int{1})
	})
	// Matched lengths still work.
	c.AddItemSlice([]string{"a", "b"}, []int{1, 2})
	v, has := c.Get("b")
	assert.True(t, has)
	assert.Equal(t, 2, v)
}

// reentrantFetcher exercises the nested-flush guard: it reads the cache
// from inside FetchItemSinglePartition, and the miss trips MaxKeys=1.
type reentrantFetcher struct {
	c     *ReadThroughCache[string, int, int]
	calls int
}

func (f *reentrantFetcher) DeterminePartition(string) uint64 { return 0 }
func (f *reentrantFetcher) FetchItemSinglePartition(_ context.Context, _ uint64, keys []string, target ItemTargetI[string, int]) error {
	f.calls++
	for _, k := range keys {
		target.AddItem(k, 1)
	}
	if f.calls == 1 {
		// Re-entrant read; the miss queues "inner" and trips MaxKeys=1,
		// which must NOT corrupt the running flush (nested flush = no-op).
		f.c.Get("inner")
	}
	return nil
}

// Documents the fetcher-reentrancy contract: keys queued during a flush are
// fetched on the NEXT flush.
func TestRegression_ReentrantFetcherQueuesForNextFlush(t *testing.T) {
	f := &reentrantFetcher{}
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{MaxKeys: 1},
		WithStash[string, int, int](NewSliceStash[string, int](4)))
	f.c = c

	for range c.WorkItem(1) {
		c.Get("outer") // miss trips MaxKeys=1 → synchronous flush
	}
	assert.Equal(t, 1, f.calls, "nested flush must be suppressed")
	assert.Equal(t, 1, c.QueuedKeys(), "reentrantly queued key waits for the next flush")

	for range c.IterateRestWorkItems(context.Background()) {
	}
	assert.Equal(t, 2, f.calls)
	v, has := c.Get("inner")
	assert.True(t, has)
	assert.Equal(t, 1, v)
}

// Documents the cancellation contract: a cancelled flush leaves unprocessed
// keys queued instead of silently dropping them.
func TestRegression_CancelledFlushKeepsQueue(t *testing.T) {
	f := NewMockFetcher()
	f.partitionFn = func(k string) uint64 {
		if k == "alpha" {
			return 0
		}
		return 1
	}
	f.data["alpha"], f.data["beta"] = 1, 2
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	for range c.WorkItem(1) {
		c.Get("alpha")
		c.Get("beta")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range c.IterateRestWorkItems(ctx) {
	}
	assert.Equal(t, 0, f.fetchCalls)
	assert.Equal(t, 2, c.QueuedKeys(), "cancelled flush must keep the queue intact")

	for range c.IterateRestWorkItems(context.Background()) {
	}
	assert.Equal(t, 2, f.fetchCalls, "both partitions fetched after the retry")
	v, has := c.Get("alpha")
	assert.True(t, has)
	assert.Equal(t, 1, v)
	v, has = c.Get("beta")
	assert.True(t, has)
	assert.Equal(t, 2, v)
}

// Clear drops entries and bookkeeping; Close is a no-op for in-memory
// stashes. (New surface from the breaking set.)
func TestRegression_ClearAndClose(t *testing.T) {
	f := NewMockFetcher()
	c := NewReadThroughCache[string, int, int](2, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](2)))

	c.AddItem("a", 1)
	c.AdvanceEpoch()
	c.AddItem("b", 2)
	c.AddItem("c", 3) // forces a demotion into the stash
	for range c.WorkItem(1) {
		c.Get("missing")
	}
	assert.Positive(t, c.Len())
	assert.Positive(t, c.QueuedKeys())
	assert.Equal(t, 1, c.PendingWorkItems())

	c.Clear()
	assert.Equal(t, 0, c.Len())
	assert.Equal(t, 0, c.StashLen())
	assert.Equal(t, 0, c.QueuedKeys())
	assert.Equal(t, 0, c.PendingWorkItems())

	assert.NoError(t, c.Close())
}

// Pin × WithNegativeCaching: a sticky-pinned dirty entry must survive a clean
// fetch that does not deliver it (brand-new key not yet upstream, or a
// recordstore-style fetcher that skips dirty keys).
func TestRegression_PinSurvivesNegativeCaching(t *testing.T) {
	f := NewMockFetcher() // upstream does not have "k" yet
	c := NewReadThroughCache[string, int, int](4, f, FetchCriteria{},
		WithVersioning[string, int, int](func(v int) int64 { return int64(v) }),
		WithNegativeCaching[string, int, int](time.Hour),
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	// Cold miss queues "k".
	for range c.WorkItem(1) {
		_, has := c.Get("k")
		assert.False(t, has)
	}
	// Write-through commit + pin lands before flush.
	c.AddItem("k", 42)
	c.Pin("k")

	// Flush runs: upstream does not deliver "k".
	for range c.IterateRestWorkItems(context.Background()) {
	}

	v, has := c.Get("k")
	assert.True(t, has, "pinned dirty entry must not be wiped by negative caching")
	assert.Equal(t, 42, v)
	assert.Empty(t, c.absentUntil, "pinned dirty key must not be marked absent")
}

// Pin × WithFreshnessTTL: a sticky-pinned dirty entry must not age out into
// staleness and trigger an infinite refetch loop against an older upstream.
func TestRegression_PinImmuneToFreshnessTTL(t *testing.T) {
	f := NewMockFetcher()
	f.data["k"] = 1 // older durable version upstream
	now := time.Unix(1000, 0)
	c := NewReadThroughCache[string, int, int](4, f, FetchCriteria{},
		WithVersioning[string, int, int](func(v int) int64 { return int64(v) }),
		WithFreshnessTTL[string, int, int](10*time.Second),
		WithStash[string, int, int](NewSliceStash[string, int](4)))
	c.nowFn = func() time.Time { return now }

	c.AddItem("k", 2)
	c.Pin("k")

	// Advance well past freshTTL while still dirty/pinned.
	now = now.Add(time.Hour)
	v, has := c.Get("k")
	assert.True(t, has, "pinned dirty entry must remain fresh past TTL")
	assert.Equal(t, 2, v)
	assert.Equal(t, 0, c.QueuedKeys(), "must not queue refresh for pinned dirty entry")

	// After Flush (Unpin), age-staleness resumes normally.
	c.Unpin("k")
	_, has = c.Get("k")
	assert.False(t, has, "unpinned entry past TTL reads as stale")
	assert.Equal(t, 1, c.QueuedKeys())
}

// Pin overshoot must drain back to L1 capacity once entries are unpinned and
// the epoch advances, rather than ratcheting at the high-water mark forever.
func TestRegression_PinOvershootDrainsAfterUnpin(t *testing.T) {
	f := NewMockFetcher()
	c := NewReadThroughCache[string, int, int](2, f, FetchCriteria{},
		WithStash[string, int, int](NewMapStash[string, int](16)))

	// Push L1 well past capacity with 6 pinned entries.
	for i := range 6 {
		k := fmt.Sprintf("p%d", i)
		c.AddItem(k, i)
		c.Pin(k)
	}
	assert.Equal(t, 6, c.Len())

	// Flush: unpin all and advance epoch.
	for i := range 6 {
		c.Unpin(fmt.Sprintf("p%d", i))
	}
	c.AdvanceEpoch()

	// A single new insert must drain unpinned overshoot back to capacity.
	c.AddItem("fresh", 99)
	assert.Equal(t, 2, c.Len(), "L1 overshoot must drain back to capacity")
}

// Re-entrant Get inside FetchItemSinglePartition must not be visited in the
// same flush even when it queues into a different partition.
type multiPartReentrantFetcher struct {
	c       *ReadThroughCache[string, int, int]
	fetched [][]string
}

func (f *multiPartReentrantFetcher) DeterminePartition(k string) uint64 {
	if len(k) == 0 {
		return 0
	}
	return uint64(k[0])
}

func (f *multiPartReentrantFetcher) FetchItemSinglePartition(_ context.Context, _ uint64, keys []string, target ItemTargetI[string, int]) error {
	cp := append([]string(nil), keys...)
	f.fetched = append(f.fetched, cp)
	for _, k := range keys {
		target.AddItem(k, 1)
	}
	if len(f.fetched) == 1 {
		// Queue new keys in both a brand-new partition and an already-present one.
		f.c.Get("z_newpart")
		f.c.Get("a_samepart")
	}
	return nil
}

func TestRegression_ReentrantFetcherMultiPartitionQueuesForNextFlush(t *testing.T) {
	f := &multiPartReentrantFetcher{}
	c := NewReadThroughCache[string, int, int](16, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](8)))
	f.c = c

	c.Get("a_init")
	c.Get("b_init")
	for range c.IterateRestWorkItems(context.Background()) {
	}
	assert.Len(t, f.fetched, 2, "only the 2 initial partitions may run in the first flush")
	assert.Equal(t, 2, c.QueuedKeys(), "re-entrantly queued keys wait for the next flush")

	for range c.IterateRestWorkItems(context.Background()) {
	}
	assert.Len(t, f.fetched, 4, "next flush fetches the 2 re-entrant partitions")
	_, hasZ := c.Get("z_newpart")
	_, hasA := c.Get("a_samepart")
	assert.True(t, hasZ)
	assert.True(t, hasA)
}

// MaxWorkItems must fire synchronously on the work item that reaches the
// threshold without spuriously marking it pending when the flush succeeds.
func TestRegression_MaxWorkItemsFiresOnThreshold(t *testing.T) {
	f := NewMockFetcher()
	f.data["k1"], f.data["k2"] = 10, 20
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{MaxWorkItems: 1},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	var got int
	var has bool
	for range c.WorkItem(1) {
		got, has = c.Get("k1")
	}
	assert.Equal(t, 1, f.fetchCalls, "MaxWorkItems=1 must fire on item 1's miss")
	assert.True(t, has, "synchronous flush satisfies the triggering Get")
	assert.Equal(t, 10, got)
	assert.Equal(t, 0, c.PendingWorkItems(), "satisfied work item must not stay pending")
}

// When a Max-triggered flush returns cleanly without delivering an absent key
// (negative caching off), the retry pass must not immediately re-queue it.
func TestRegression_MaxFlushAbsentKeyDoesNotDoubleQueue(t *testing.T) {
	f := NewMockFetcher() // "ghost" is absent
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{MaxKeys: 1},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	for range c.WorkItem(1) {
		_, has := c.Get("ghost")
		assert.False(t, has)
	}
	assert.Equal(t, 1, f.fetchCalls)
	assert.Equal(t, 0, c.QueuedKeys(), "absent key just flushed must not immediately re-queue")
	assert.Equal(t, 1, c.PendingWorkItems())
}

// Deleting all queued keys from a partition must drop that partition from
// MinPartitions / MaxPartitions evaluation.
func TestRegression_DeleteClearsPhantomPartitions(t *testing.T) {
	f := NewMockFetcher()
	f.partitionFn = func(k string) uint64 { return uint64(k[0]) }
	f.data["b1"] = 2
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{MaxPartitions: 2},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	c.Get("a1")
	c.Delete("a1") // partition 'a' now has 0 live keys
	c.Get("b1")    // only 1 live partition ('b') -> must not trigger MaxPartitions=2
	assert.Equal(t, 0, f.fetchCalls, "deleted partition must not trigger MaxPartitions")
	assert.Equal(t, 1, c.QueuedKeys())
}

// Partial-delivery fetch error must report only undelivered keys to
// RecordFetchError, not the full batch length.
type partialFailFetcher struct{}

func (partialFailFetcher) DeterminePartition(string) uint64 { return 0 }
func (partialFailFetcher) FetchItemSinglePartition(_ context.Context, _ uint64, keys []string, target ItemTargetI[string, int]) error {
	for _, k := range keys {
		if k != "bad" {
			target.AddItem(k, 1)
		}
	}
	return fmt.Errorf("failed on bad")
}

func TestRegression_PartialFetchErrorCountsUndeliveredOnly(t *testing.T) {
	m := &MockMetrics{}
	c := NewReadThroughCache[string, int, int](8, partialFailFetcher{}, FetchCriteria{},
		WithMetrics[string, int, int](m),
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	c.Get("ok1")
	c.Get("ok2")
	c.Get("bad")
	for range c.IterateRestWorkItems(context.Background()) {
	}
	assert.Equal(t, 1, m.Errors, "only the 1 undelivered key failed")
}

// Cancelled context must preserve pending work items (neither IterateReady nor
// IterateRest may drain them without fetching).
func TestRegression_CancelledCtxPreservesPendingWorkItems(t *testing.T) {
	f := NewMockFetcher()
	f.data["A"] = 1
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	for range c.WorkItem(1) {
		c.Get("A")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	yielded := 0
	for range c.IterateReadyWorkItems(ctx) {
		yielded++
	}
	for range c.IterateRestWorkItems(ctx) {
		yielded++
	}
	assert.Equal(t, 0, yielded, "cancelled ctx must not replay against unfetched keys")
	assert.Equal(t, 1, c.PendingWorkItems(), "pending work item stays queued for retry")
	assert.Equal(t, 1, c.QueuedKeys())

	for w := range c.IterateRestWorkItems(context.Background()) {
		yielded++
		assert.Equal(t, 1, w)
	}
	assert.Equal(t, 1, yielded)
	assert.Equal(t, 1, f.fetchCalls)
}

// Option edge cases: WithMetrics(nil) does not panic, WithErrorBackoff(0)
// disables backoff even under a frozen clock, negative Min* does not stall
// IterateReadyWorkItems, and large capacities default to MapStash (O(1)).
func TestRegression_OptionEdgeCases(t *testing.T) {
	f := NewMockFetcher()
	f.failKeys["fail"] = true
	now := time.Unix(1000, 0)
	c := NewReadThroughCache[string, int, int](1000, f, FetchCriteria{MinKeys: -1},
		WithMetrics[string, int, int](nil),
		WithErrorBackoff[string, int, int](0))
	c.nowFn = func() time.Time { return now }

	_, isMap := c.stash.(*MapStash[string, int])
	assert.True(t, isMap, "large capacity must default to O(1) MapStash")

	for range c.WorkItem(1) {
		c.Get("fail")
	}
	// Negative MinKeys behaves as disabled (flushes on IterateReady).
	for range c.IterateReadyWorkItems(context.Background()) {
	}
	assert.Equal(t, 1, f.fetchCalls)

	// WithErrorBackoff(0) must allow immediate retry at the same instant.
	c.Get("fail")
	assert.Equal(t, 1, c.QueuedKeys(), "zero backoff must not suppress same-instant retry")
}

// Rejected/equal versioned delivery for an L2-resident key must leave it in L2
// (matching versioned_cache.qnt) without evicting a live L1 entry.
func TestRegression_VersionedL2NonAdmitStaysInL2(t *testing.T) {
	f := NewMockFetcher()
	c := NewReadThroughCache[string, int, int](2, f, FetchCriteria{},
		WithVersioning[string, int, int](func(v int) int64 { return int64(v) }),
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	c.AddItem("k", 5)
	c.AdvanceEpoch()
	c.AddItem("a", 10)
	c.AddItem("b", 11) // k demoted to L2; L1 holds {a, b}
	assert.Equal(t, 1, c.StashLen())

	c.AddItem("k", 3) // older -> rejected, must stay in L2
	assert.Equal(t, 1, c.StashLen(), "rejected delivery must leave k in L2")
	_, aInL1 := c.primaryStore["a"]
	_, bInL1 := c.primaryStore["b"]
	assert.True(t, aInL1 && bInL1, "L1 must not be disturbed by a rejected L2 delivery")

	c.AddItem("k", 5) // equal -> confirmed in L2
	assert.Equal(t, 1, c.StashLen(), "equal confirmation must leave k in L2")
}

// Counter mode AddItem of a key present in L2 must remove the stale L2 shadow
// so TiersExclusive holds and StashLen stays accurate.
func TestRegression_CounterModeTiersExclusive(t *testing.T) {
	f := NewMockFetcher()
	c := NewReadThroughCache[string, int, int](1, f, FetchCriteria{},
		WithStash[string, int, int](NewSliceStash[string, int](4)))

	c.AddItem("k", 1)
	c.AdvanceEpoch()
	c.AddItem("other", 2) // k demoted to L2
	assert.Equal(t, 1, c.StashLen())

	c.AdvanceEpoch()
	c.AddItem("k", 3) // k enters L1; L2 shadow must be deleted (other demoted to L2)
	assert.Equal(t, 1, c.StashLen())
	assert.False(t, stashHas(c.stash, "k"), "k must not reside in both L1 and L2")
}

// S3FIFOStash: ghost ring slot tracking prevents premature eviction of a
// re-ghosted key, and main cannot starve small below its target share.
func TestRegression_S3FIFOStashGhostAndSmallShare(t *testing.T) {
	// 1. Ghost slot desync: bounce k2 out of ghost, re-ghost k2, then fill
	// one more slot — k2 must still retain its fresh ghost credit.
	s := NewS3FIFOStash[string, int](2)
	s.Add("k1", StashEntry[int]{Value: 1})
	s.Add("k2", StashEntry[int]{Value: 2})
	s.Add("k3", StashEntry[int]{Value: 3}) // evicts k1 -> ghost=[k1]
	s.Add("k4", StashEntry[int]{Value: 4}) // evicts k2 -> ghost=[k1, k2]
	// k2 returns -> hits ghost (enters main), deleted from ghost map while
	// ghostFifo still has k2 at slot 1.
	s.Add("k2", StashEntry[int]{Value: 20})
	// Promote k2, re-insert into small, evict it again -> k2 lands at slot 0.
	_, found := s.GetAndRemove("k2")
	assert.True(t, found)
	s.Add("k2", StashEntry[int]{Value: 21}) // small
	s.Add("k5", StashEntry[int]{Value: 5})  // evicts older small
	s.Add("k6", StashEntry[int]{Value: 6})  // evicts k2 -> ghostFifo[0]=k2
	// Next ghostAdd writes slot 1 (old k2) — must NOT delete k2 from s.ghost!
	s.Add("k7", StashEntry[int]{Value: 7})
	_, stillGhosted := s.ghost["k2"]
	assert.True(t, stillGhosted, "stale ghostFifo slot must not evict freshly re-ghosted k2")

	// 2. Small queue share: with capacity 20 (smallCap=2), filling main must
	// not starve small below smallCap when new keys arrive.
	s2 := NewS3FIFOStash[int, int](20)
	// Evict keys 0..39 so 0..19 enter ghost, then re-insert 0..19 into main.
	for i := range 40 {
		s2.Add(i, StashEntry[int]{Value: i})
	}
	for i := range 20 {
		s2.Add(i, StashEntry[int]{Value: i})
	}
	// Now insert 2 fresh cold keys: small must grow to smallCap=2 (evicting
	// from main instead of immediately evicting the first fresh key).
	s2.Add(1000, StashEntry[int]{Value: 1000})
	s2.Add(1001, StashEntry[int]{Value: 1001})
	assert.GreaterOrEqual(t, s2.small.n, 2, "main must not starve small below its target share")
}

// GetCtx / GetAcceptStaleCtx propagate ctx to Max*-triggered synchronous flushes.
func TestGetCtx_PropagatesContextToMaxFlush(t *testing.T) {
	type ctxKey struct{}
	var seenVal any
	f := NewMockFetcher()
	f.data["k"] = 7
	f.data["s"] = 99
	wrapped := &ctxCaptureFetcher{
		inner: f,
		onCtx: func(ctx context.Context) { seenVal = ctx.Value(ctxKey{}) },
	}
	c := NewReadThroughCache[string, int, int](8, wrapped, FetchCriteria{MaxKeys: 1},
		WithStash[string, int, int](NewNoopStash[string, int]()))

	// Cancelled ctx aborts the synchronous flush and keeps the key queued.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, has := c.GetCtx(cancelled, "k")
	assert.False(t, has)
	assert.Equal(t, 0, f.fetchCalls, "cancelled ctx must prevent synchronous flush")
	assert.Equal(t, 1, c.QueuedKeys())

	// Live ctx carries its value into FetchItemSinglePartition.
	live := context.WithValue(context.Background(), ctxKey{}, "trace-123")
	v, has := c.GetCtx(live, "k")
	assert.True(t, has)
	assert.Equal(t, 7, v)
	assert.Equal(t, "trace-123", seenVal)

	// Stale refresh via GetAcceptStaleCtx also propagates ctx.
	c.AddItem("s", 1)
	c.MarkAsStale("s")
	seenVal = nil
	live2 := context.WithValue(context.Background(), ctxKey{}, "trace-stale")
	sv, has, stale := c.GetAcceptStaleCtx(live2, "s")
	assert.True(t, has)
	assert.False(t, stale, "synchronous refresh replaced the stale entry")
	assert.Equal(t, 99, sv)
	assert.Equal(t, "trace-stale", seenVal)
}

type ctxCaptureFetcher struct {
	inner ItemFetcherI[string, int]
	onCtx func(context.Context)
}

func (f *ctxCaptureFetcher) DeterminePartition(k string) uint64 { return f.inner.DeterminePartition(k) }
func (f *ctxCaptureFetcher) FetchItemSinglePartition(ctx context.Context, p uint64, keys []string, target ItemTargetI[string, int]) error {
	f.onCtx(ctx)
	return f.inner.FetchItemSinglePartition(ctx, p, keys, target)
}

// NextRetryAt reports the earliest unexpired circuit-breaker deadline and
// prunes expired entries so replay loops can wait instead of spinning.
func TestNextRetryAt_EarliestUnexpiredAndPruning(t *testing.T) {
	f := NewMockFetcher()
	f.failKeys["a"] = true
	f.failKeys["b"] = true
	now := time.Unix(1000, 0)
	c := NewReadThroughCache[string, int, int](8, f, FetchCriteria{},
		WithErrorBackoff[string, int, int](10*time.Second))
	c.nowFn = func() time.Time { return now }

	_, ok := c.NextRetryAt()
	assert.False(t, ok, "no failed keys -> no retry deadline")

	c.Get("a")
	for range c.IterateRestWorkItems(context.Background()) {
	}
	tA := now.Add(10 * time.Second)

	now = now.Add(4 * time.Second)
	c.Get("b")
	for range c.IterateRestWorkItems(context.Background()) {
	}
	tB := now.Add(10 * time.Second)

	next, ok := c.NextRetryAt()
	assert.True(t, ok)
	assert.Equal(t, tA, next, "must report the earliest unexpired deadline")

	// Advance past tA (a expires, b still open).
	now = tA.Add(time.Second)
	next, ok = c.NextRetryAt()
	assert.True(t, ok)
	assert.Equal(t, tB, next, "must prune expired a and report b")
	assert.Len(t, c.errorUntil, 1)

	// Advance past tB (all expired).
	now = tB.Add(time.Second)
	_, ok = c.NextRetryAt()
	assert.False(t, ok)
	assert.Empty(t, c.errorUntil)
}

// NoopStash disables L2 storage, keeps StashLen == 0, and reports direct
// L1 evictions as drops (toStash=false) without counting fake L2 demotions.
func TestNoopStash_PureSingleTierL1(t *testing.T) {
	f := NewMockFetcher()
	m := &MockMetrics{}
	ns := NewNoopStash[string, int]()
	assert.Equal(t, 0, ns.Cap())
	assert.Equal(t, 0, ns.Len())

	c := NewReadThroughCache[string, int, int](2, f, FetchCriteria{},
		WithStash[string, int, int](ns),
		WithMetrics[string, int, int](m))

	c.AddItem("a", 1)
	c.AddItem("b", 2)
	c.AdvanceEpoch()
	c.AddItem("c", 3) // evicts a directly (data loss)

	assert.Equal(t, 2, c.Len())
	assert.Equal(t, 0, c.StashLen())
	assert.Equal(t, 0, m.EvictsStash, "NoopStash must not report preserved L2 demotions")
	assert.Equal(t, 1, m.EvictsDrop, "NoopStash must report direct L1 eviction as drop")

	// Pinned-full spill also drops directly.
	c.AddItem("d", 4) // b was unpinned -> evicts b (drop 2), now c & d are epoch-pinned
	c.AddItem("e", 5) // L1 pinned-full -> spills to NoopStash (drop 3)
	assert.Equal(t, 0, c.StashLen())
	assert.Equal(t, 0, m.EvictsStash)
	assert.Equal(t, 3, m.EvictsDrop)
}
