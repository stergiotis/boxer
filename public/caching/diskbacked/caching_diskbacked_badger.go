package diskbacked

import (
	"bytes"
	"encoding"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/fxamacker/cbor/v2"
	"github.com/stergiotis/boxer/public/caching"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Compile-time assertion that BadgerStash satisfies caching.StashBackendI.
// Concrete K, V chosen arbitrarily — the check is parametric.
var _ caching.StashBackendI[string, []byte] = (*BadgerStash[string, []byte])(nil)

// badgerGCInterval triggers an opportunistic Badger value-log GC pass every N
// mutations so heavy victim-cache churn reclaims .vlog disk space.
const badgerGCInterval = 512

var (
	timeType            = reflect.TypeFor[time.Time]()
	cborMarshalerType   = reflect.TypeFor[cbor.Marshaler]()
	binaryMarshalerType = reflect.TypeFor[encoding.BinaryMarshaler]()
	textMarshalerType   = reflect.TypeFor[encoding.TextMarshaler]()
)

// validateCBORKeyType rejects struct key types with unexported fields (unless
// handled via time.Time or custom marshalers): fxamacker/cbor silently omits
// unexported fields, which would collapse distinct keys onto the same on-disk
// entry.
func validateCBORKeyType(t reflect.Type) error {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	if t == timeType ||
		t.Implements(cborMarshalerType) || reflect.PointerTo(t).Implements(cborMarshalerType) ||
		t.Implements(binaryMarshalerType) || reflect.PointerTo(t).Implements(binaryMarshalerType) ||
		t.Implements(textMarshalerType) || reflect.PointerTo(t).Implements(textMarshalerType) {
		return nil
	}
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			return eb.Build().Stringer("type", t).Str("field", f.Name).Errorf("caching/diskbacked: key type has an unexported field; CBOR omits unexported fields and would collide distinct keys")
		}
		if err := validateCBORKeyType(f.Type); err != nil {
			return err
		}
	}
	return nil
}

// BadgerStash implements StashBackendI using BadgerDB.
//
// Single-goroutine, matching the ReadThroughCache contract. Keys and values
// are CBOR-encoded, so struct key/value fields that carry identity or state
// must be exported (or implement a CBOR/binary/text marshaler).
//
// Capacity is enforced via a soft cap and an in-memory item counter. softCap=0
// means "unbounded" (disk-limited only); a positive value triggers
// round-robin cursor eviction inside Add once the counter reaches the cap.
//
// Per the StashBackendI contract the stash is best-effort: storage and
// codec errors degrade into misses (GetAndRemove) or dropped writes (Add).
type BadgerStash[K comparable, V any] struct {
	db          *badger.DB
	softCap     int
	count       int
	mutations   int
	evictCursor []byte
}

// NewBadgerStash opens a disk-backed stash at path.
//
//   - softCap: maximum number of entries before Add starts evicting. Must be
//     >= 0; zero disables the bound (disk fills until the OS complains).
//   - cleanStart: if true, removes any existing DB at path before opening.
//     When false, existing entries are counted to seed the in-memory counter
//     (O(n) once) and excess entries above a positive softCap are trimmed.
func NewBadgerStash[K comparable, V any](path string, softCap int, cleanStart bool) (*BadgerStash[K, V], error) {
	if softCap < 0 {
		return nil, eb.Build().Int("softCap", softCap).Errorf("caching/diskbacked: softCap must be >= 0")
	}
	if err := validateCBORKeyType(reflect.TypeFor[K]()); err != nil {
		return nil, err
	}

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
		softCap: softCap,
	}

	// Seed the counter from any pre-existing rows and trim excess if softCap
	// shrank across restarts.
	if !cleanStart {
		var n int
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
		if softCap > 0 && n > softCap {
			toDrop := n - softCap
			var victims [][]byte
			err = db.View(func(txn *badger.Txn) error {
				itOpts := badger.DefaultIteratorOptions
				itOpts.PrefetchValues = false
				it := txn.NewIterator(itOpts)
				defer it.Close()
				for it.Rewind(); it.Valid() && len(victims) < toDrop; it.Next() {
					victims = append(victims, it.Item().KeyCopy(nil))
				}
				return nil
			})
			if err != nil {
				_ = db.Close()
				return nil, eh.Errorf("failed to scan excess badger entries: %w", err)
			}
			wb := db.NewWriteBatch()
			for _, k := range victims {
				if dErr := wb.Delete(k); dErr != nil {
					wb.Cancel()
					_ = db.Close()
					return nil, eh.Errorf("failed to trim excess badger entries: %w", dErr)
				}
			}
			if err = wb.Flush(); err != nil {
				_ = db.Close()
				return nil, eh.Errorf("failed to flush excess badger trims: %w", err)
			}
			n -= len(victims)
		}
		s.count = n
	}

	return s, nil
}

func (inst *BadgerStash[K, V]) Close() error {
	return inst.db.Close()
}

func (inst *BadgerStash[K, V]) maybeRunGC() {
	inst.mutations++
	if inst.mutations >= badgerGCInterval {
		inst.mutations = 0
		_ = inst.db.RunValueLogGC(0.5)
	}
}

func (inst *BadgerStash[K, V]) GetAndRemove(key K) (e caching.StashEntry[V], found bool) {
	keyBytes, err := keyEncMode.Marshal(key)
	if err != nil {
		return e, false
	}

	var rec stashRecord[V]
	var foundKey bool
	var unmarshalErr error
	err = inst.db.Update(func(txn *badger.Txn) error {
		item, gErr := txn.Get(keyBytes)
		if gErr != nil {
			return gErr
		}
		foundKey = true
		unmarshalErr = item.Value(func(val []byte) error {
			return cbor.Unmarshal(val, &rec)
		})
		// Always delete on hit: valid entries promote, and corrupt or
		// pre-envelope entries are purged instead of leaking softCap slots.
		return txn.Delete(keyBytes)
	})
	if err != nil {
		return e, false
	}
	if foundKey {
		inst.count--
		inst.maybeRunGC()
	}
	if unmarshalErr != nil {
		return e, false
	}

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

	var updating bool
	var nextCursor []byte
	err = inst.db.Update(func(txn *badger.Txn) error {
		// Updating an existing key does not change the count and never evicts
		// (contract); check inside the same transaction.
		_, gErr := txn.Get(kBytes)
		switch {
		case gErr == nil:
			updating = true
		case !errors.Is(gErr, badger.ErrKeyNotFound):
			return gErr
		}

		if !updating && inst.softCap > 0 && inst.count >= inst.softCap {
			var didEvict bool
			didEvict, nextCursor, gErr = inst.evictOneInTxn(txn)
			if gErr != nil {
				return gErr
			}
			evicted = didEvict
		}

		return txn.Set(kBytes, vBytes)
	})
	if err != nil {
		return false
	}
	if evicted {
		inst.evictCursor = nextCursor
		inst.count--
	}
	if !updating {
		inst.count++
	}
	inst.maybeRunGC()
	return evicted
}

// evictOneInTxn deletes the next key after inst.evictCursor in sorted key
// order (wrapping around to the start), giving round-robin eviction across
// the keyspace instead of repeatedly targeting the smallest key.
func (inst *BadgerStash[K, V]) evictOneInTxn(txn *badger.Txn) (evicted bool, cursor []byte, err error) {
	itOpts := badger.DefaultIteratorOptions
	itOpts.PrefetchValues = false
	it := txn.NewIterator(itOpts)
	defer it.Close()

	if len(inst.evictCursor) > 0 {
		it.Seek(inst.evictCursor)
		if it.Valid() && bytes.Equal(it.Item().Key(), inst.evictCursor) {
			it.Next()
		}
	} else {
		it.Rewind()
	}
	if !it.Valid() {
		it.Rewind()
	}
	if !it.Valid() {
		return false, nil, nil
	}
	victim := it.Item().KeyCopy(nil)
	if err = txn.Delete(victim); err != nil {
		return false, nil, err
	}
	return true, victim, nil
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
		inst.count--
		inst.maybeRunGC()
	}
}

// Clear removes every entry. Failures leave a partial clear behind
// (best-effort contract).
func (inst *BadgerStash[K, V]) Clear() {
	if err := inst.db.DropAll(); err == nil {
		inst.count = 0
		inst.evictCursor = nil
		inst.mutations = 0
	}
}

func (inst *BadgerStash[K, V]) Len() int {
	return inst.count
}

func (inst *BadgerStash[K, V]) Cap() int {
	return inst.softCap
}
