package diskbacked

import (
	"errors"
	"os"
	"sync/atomic"

	"github.com/dgraph-io/badger/v4"
	"github.com/fxamacker/cbor/v2"
	"github.com/stergiotis/boxer/public/caching"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// Compile-time assertion that BadgerStash satisfies caching.StashBackendI.
// Concrete K, V chosen arbitrarily — the check is parametric.
var _ caching.StashBackendI[string, []byte] = (*BadgerStash[string, []byte])(nil)

// BadgerStash implements StashBackendI using BadgerDB.
//
// Capacity is enforced via a soft cap and an atomic item counter. softCap=0
// means "unbounded" (disk-limited only); a positive value triggers
// first-key eviction inside Add once the counter reaches the cap.
//
// Per the StashBackendI contract the stash is best-effort: storage and
// codec errors degrade into misses (GetAndRemove) or dropped writes (Add).
type BadgerStash[K comparable, V any] struct {
	db      *badger.DB
	path    string
	softCap int
	count   atomic.Int64
}

// NewBadgerStash opens a disk-backed stash at path.
//
//   - softCap: maximum number of entries before Add starts evicting. Zero
//     disables the bound (disk fills until the OS complains).
//   - cleanStart: if true, removes any existing DB at path before opening.
//     When false, the existing entries are counted to seed the in-memory
//     counter — that scan is O(n) in the live entry count and runs once.
func NewBadgerStash[K comparable, V any](path string, softCap int, cleanStart bool) (*BadgerStash[K, V], error) {
	if cleanStart {
		_ = os.RemoveAll(path)
	}

	opts := badger.DefaultOptions(path).
		WithLogger(nil).
		WithSyncWrites(false)

	db, err := badger.Open(opts)
	if err != nil {
		return nil, eh.Errorf("failed to open badger db: %w", err)
	}

	s := &BadgerStash[K, V]{
		db:      db,
		path:    path,
		softCap: softCap,
	}

	// Seed the counter from any pre-existing rows.
	if !cleanStart {
		var n int64
		err = db.View(func(txn *badger.Txn) error {
			itOpts := badger.DefaultIteratorOptions
			itOpts.PrefetchValues = false
			it := txn.NewIterator(itOpts)
			defer it.Close()
			for it.Rewind(); it.Valid(); it.Next() {
				n++
			}
			return nil
		})
		if err != nil {
			_ = db.Close()
			return nil, eh.Errorf("failed to scan badger db: %w", err)
		}
		s.count.Store(n)
	}

	return s, nil
}

func (inst *BadgerStash[K, V]) Close() error {
	return inst.db.Close()
}

func (inst *BadgerStash[K, V]) GetAndRemove(key K) (e caching.StashEntry[V], found bool) {
	keyBytes, err := keyEncMode.Marshal(key)
	if err != nil {
		return e, false
	}

	var rec stashRecord[V]
	err = inst.db.Update(func(txn *badger.Txn) error {
		item, gErr := txn.Get(keyBytes)
		if gErr != nil {
			return gErr
		}
		if vErr := item.Value(func(val []byte) error {
			return cbor.Unmarshal(val, &rec)
		}); vErr != nil {
			return vErr
		}
		return txn.Delete(keyBytes)
	})
	if err != nil {
		return e, false
	}
	inst.count.Add(-1)

	return caching.StashEntry[V]{Value: rec.Value, Ver: rec.Ver, Stamp: rec.Stamp, Stale: rec.Stale}, true
}

func (inst *BadgerStash[K, V]) Add(key K, e caching.StashEntry[V]) (evicted bool) {
	kBytes, err := keyEncMode.Marshal(key)
	if err != nil {
		return false
	}
	vBytes, err := cbor.Marshal(stashRecord[V]{Value: e.Value, Ver: e.Ver, Stamp: e.Stamp, Stale: e.Stale})
	if err != nil {
		return false
	}

	// Updating an existing key does not change the count and never evicts
	// (contract); check first.
	var updating bool
	_ = inst.db.View(func(txn *badger.Txn) error {
		_, gErr := txn.Get(kBytes)
		if gErr == nil {
			updating = true
		}
		return nil
	})

	if !updating && inst.softCap > 0 && int(inst.count.Load()) >= inst.softCap {
		if inst.evictOne() {
			evicted = true
		}
	}

	err = inst.db.Update(func(txn *badger.Txn) error {
		return txn.Set(kBytes, vBytes)
	})
	if err == nil && !updating {
		inst.count.Add(1)
	}
	return evicted
}

// evictOne deletes the first key in iteration order, returning true if a
// delete was actually performed. Iteration order is by sorted key bytes,
// which approximates random selection for unrelated cache keys.
func (inst *BadgerStash[K, V]) evictOne() bool {
	var victim []byte
	_ = inst.db.View(func(txn *badger.Txn) error {
		itOpts := badger.DefaultIteratorOptions
		itOpts.PrefetchValues = false
		it := txn.NewIterator(itOpts)
		defer it.Close()
		it.Rewind()
		if it.Valid() {
			victim = it.Item().KeyCopy(nil)
		}
		return nil
	})
	if victim == nil {
		return false
	}
	err := inst.db.Update(func(txn *badger.Txn) error {
		return txn.Delete(victim)
	})
	if err == nil {
		inst.count.Add(-1)
		return true
	}
	return false
}

func (inst *BadgerStash[K, V]) Delete(key K) {
	kBytes, err := keyEncMode.Marshal(key)
	if err != nil {
		return
	}
	// Only decrement if the key was actually present.
	err = inst.db.Update(func(txn *badger.Txn) error {
		if _, gErr := txn.Get(kBytes); gErr != nil {
			return gErr
		}
		return txn.Delete(kBytes)
	})
	if err == nil {
		inst.count.Add(-1)
	} else if !errors.Is(err, badger.ErrKeyNotFound) {
		return
	}
}

// Clear removes every entry. Failures leave a partial clear behind
// (best-effort contract).
func (inst *BadgerStash[K, V]) Clear() {
	if err := inst.db.DropAll(); err == nil {
		inst.count.Store(0)
	}
}

func (inst *BadgerStash[K, V]) Len() int {
	return int(inst.count.Load())
}

func (inst *BadgerStash[K, V]) Cap() int {
	return inst.softCap
}
