package diskbacked

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/stergiotis/boxer/public/caching"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTempBadger(t *testing.T, softCap int) *BadgerStash[string, int] {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "badger")
	s, err := NewBadgerStash[string, int](dir, softCap, true)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestBadgerStash_BasicRoundTrip(t *testing.T) {
	s := openTempBadger(t, 0)

	assert.False(t, s.Add("a", caching.StashEntry[int]{Value: 1}))
	assert.False(t, s.Add("b", caching.StashEntry[int]{Value: 2}))
	assert.Equal(t, 2, s.Len())
	assert.Equal(t, 0, s.Cap(), "softCap=0 → unbounded")

	e, has := s.GetAndRemove("a")
	assert.True(t, has)
	assert.Equal(t, 1, e.Value)
	assert.Equal(t, 1, s.Len(), "Len decremented on successful GetAndRemove")

	// Second GetAndRemove for the same key is a miss.
	_, has = s.GetAndRemove("a")
	assert.False(t, has)
	assert.Equal(t, 1, s.Len(), "miss does not decrement")
}

func TestBadgerStash_SoftCapEviction(t *testing.T) {
	s := openTempBadger(t, 2)

	assert.False(t, s.Add("a", caching.StashEntry[int]{Value: 1}))
	assert.False(t, s.Add("b", caching.StashEntry[int]{Value: 2}))
	assert.Equal(t, 2, s.Len())

	// At cap. Next Add must evict one and report it.
	assert.True(t, s.Add("c", caching.StashEntry[int]{Value: 3}), "Add at softCap must evict")
	assert.Equal(t, 2, s.Len(), "Len stays at softCap after eviction")

	// Update of an existing key never evicts and never grows count.
	assert.False(t, s.Add("c", caching.StashEntry[int]{Value: 33}), "update of present key does not evict")
	assert.Equal(t, 2, s.Len())
	e, has := s.GetAndRemove("c")
	assert.True(t, has)
	assert.Equal(t, 33, e.Value, "update overwrote the value")
}

func TestBadgerStash_Delete(t *testing.T) {
	s := openTempBadger(t, 0)
	s.Add("a", caching.StashEntry[int]{Value: 1})
	s.Add("b", caching.StashEntry[int]{Value: 2})
	assert.Equal(t, 2, s.Len())

	s.Delete("a")
	assert.Equal(t, 1, s.Len())

	// Deleting a missing key is a no-op for Len.
	s.Delete("ghost")
	assert.Equal(t, 1, s.Len())
}

func TestBadgerStash_ReopenCountsExisting(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "badger")

	s1, err := NewBadgerStash[string, int](dir, 0, true)
	require.NoError(t, err)
	s1.Add("a", caching.StashEntry[int]{Value: 1})
	s1.Add("b", caching.StashEntry[int]{Value: 2})
	s1.Add("c", caching.StashEntry[int]{Value: 3})
	require.NoError(t, s1.Close())

	// Reopen without cleanStart — must scan and seed count to 3.
	s2, err := NewBadgerStash[string, int](dir, 0, false)
	require.NoError(t, err)
	defer func() { _ = s2.Close() }()
	assert.Equal(t, 3, s2.Len(), "reopened stash must reflect on-disk entries")
}

func TestBadgerStash_ValidationAndKeyTypes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "badger")

	// Negative softCap is rejected.
	_, err := NewBadgerStash[string, int](dir, -1, true)
	assert.Error(t, err)

	// Struct key with unexported field is rejected (CBOR would collide keys).
	type badKey struct {
		A int
		//lint:ignore U1000 the unexported field is what the stash must refuse
		b int
	}
	_, err = NewBadgerStash[badKey, int](dir, 4, true)
	assert.Error(t, err)

	// Exported struct key and time.Time key are accepted.
	type goodKey struct {
		Id    uint64
		Class uint8
	}
	s1, err := NewBadgerStash[goodKey, int](filepath.Join(t.TempDir(), "good"), 4, true)
	require.NoError(t, err)
	require.NoError(t, s1.Close())

	s2, err := NewBadgerStash[time.Time, int](filepath.Join(t.TempDir(), "time"), 4, true)
	require.NoError(t, err)
	require.NoError(t, s2.Close())
}

func TestBadgerStash_ReopenTrimsToSmallerSoftCap(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "badger")
	s1, err := NewBadgerStash[string, int](dir, 0, true)
	require.NoError(t, err)
	for i := range 6 {
		s1.Add(fmt.Sprintf("k%d", i), caching.StashEntry[int]{Value: i})
	}
	require.NoError(t, s1.Close())

	// Reopen with smaller softCap: excess must be trimmed so Len <= Cap.
	s2, err := NewBadgerStash[string, int](dir, 3, false)
	require.NoError(t, err)
	defer func() { _ = s2.Close() }()
	assert.Equal(t, 3, s2.Len(), "reopen must trim excess entries to softCap")
}

func TestBadgerStash_PurgesCorruptEntryOnGetAndRemove(t *testing.T) {
	s := openTempBadger(t, 4)
	s.Add("ok", caching.StashEntry[int]{Value: 1})

	// Inject a corrupt (non-CBOR) value directly under key "bad".
	kBytes, err := keyEncMode.Marshal("bad")
	require.NoError(t, err)
	require.NoError(t, s.db.Update(func(txn *badger.Txn) error {
		return txn.Set(kBytes, []byte{0xff, 0xff, 0xff})
	}))
	s.count++
	assert.Equal(t, 2, s.Len())

	// GetAndRemove must return a miss AND purge the corrupt record + decrement Len.
	_, found := s.GetAndRemove("bad")
	assert.False(t, found)
	assert.Equal(t, 1, s.Len(), "corrupt entry must be purged instead of leaking softCap")
}

func TestBadgerStash_RoundRobinEvictionRotatesPastMinKey(t *testing.T) {
	s := openTempBadger(t, 3)
	s.Add("k1", caching.StashEntry[int]{Value: 1})
	s.Add("k2", caching.StashEntry[int]{Value: 2})
	s.Add("k3", caching.StashEntry[int]{Value: 3})

	// First overflow evicts k1 (cursor moves to k1).
	assert.True(t, s.Add("k4", caching.StashEntry[int]{Value: 4}))
	// Re-insert k1 (smallest key!) and overflow again: cursor must advance to
	// k2/k3 rather than immediately evicting k1 again.
	assert.True(t, s.Add("k1", caching.StashEntry[int]{Value: 10}))
	e, found := s.GetAndRemove("k1")
	assert.True(t, found, "re-inserted smallest key must survive while cursor rotates")
	assert.Equal(t, 10, e.Value)
}
