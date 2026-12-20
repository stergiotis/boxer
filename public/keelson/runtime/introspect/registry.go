package introspect

import (
	"context"
	"reflect"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

const (
	staticFmtStream uint8 = 1
	staticFmtFile   uint8 = 2
)

type staticCacheKey struct {
	name    string
	format  uint8
	projKey string
}

// Registry holds introspection table providers keyed by table name.
// The zero value is unusable; build one with NewRegistry.
type Registry struct {
	mu     sync.RWMutex
	byName map[string]Provider
	// cacheMu guards staticCache for FreshnessStatic provider snapshots.
	cacheMu     sync.RWMutex
	staticCache map[staticCacheKey][]byte
	// exposures and servedAt are the exposure seam (exposed.go).
	exposures atomic.Pointer[ExposureSourceI]
	servedAt  atomic.Pointer[string]
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		byName:      make(map[string]Provider),
		staticCache: make(map[staticCacheKey][]byte),
	}
}

// Register adds p. The table name must be a valid identifier and unique
// in the registry; a duplicate is an error and the first registration
// is left in place.
func (r *Registry) Register(p Provider) (err error) {
	name := p.Name()
	if !ValidTableName(name) {
		return eb.Build().Str("name", name).Errorf("introspect: invalid table name")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byName[name]; exists {
		return eb.Build().Str("name", name).Errorf("introspect: table already registered")
	}
	r.byName[name] = p
	return
}

// Unregister removes the provider for name if present, reporting whether
// one was removed. It is the counterpart to Register for ephemeral
// entries (ADR-0134): an ad-hoc dataset is retracted by unregistering
// its handle, so the name stops resolving and the namespace does not
// leak. System introspection providers are registered once at startup
// and never unregistered.
func (r *Registry) Unregister(name string) (removed bool) {
	r.mu.Lock()
	if _, ok := r.byName[name]; ok {
		delete(r.byName, name)
		removed = true
	}
	r.mu.Unlock()
	if removed {
		r.cacheMu.Lock()
		for k := range r.staticCache {
			if k.name == name {
				delete(r.staticCache, k)
			}
		}
		r.cacheMu.Unlock()
	}
	return
}

// SnapshotStream snapshots p under proj as ArrowStream bytes, caching the
// encoded bytes for the lifetime of the registration when p declares
// FreshnessStatic.
func (r *Registry) SnapshotStream(ctx context.Context, p Provider, proj Projection) (b []byte, err error) {
	return r.snapshotCached(ctx, p, proj, staticFmtStream, SnapshotStream)
}

// SnapshotFile snapshots p under proj as Arrow IPC file bytes, caching the
// encoded bytes for the lifetime of the registration when p declares
// FreshnessStatic.
func (r *Registry) SnapshotFile(ctx context.Context, p Provider, proj Projection) (b []byte, err error) {
	return r.snapshotCached(ctx, p, proj, staticFmtFile, SnapshotFile)
}

func (r *Registry) snapshotCached(ctx context.Context, p Provider, proj Projection, format uint8, encode func(context.Context, Provider, Projection) ([]byte, error)) (b []byte, err error) {
	if r == nil || p.Freshness() != FreshnessStatic {
		return encode(ctx, p, proj)
	}
	key := staticCacheKey{name: p.Name(), format: format, projKey: proj.cacheKey()}
	r.cacheMu.RLock()
	cached, ok := r.staticCache[key]
	r.cacheMu.RUnlock()
	if ok {
		return cached, nil
	}
	b, err = encode(ctx, p, proj)
	if err != nil {
		return nil, err
	}
	r.keepStatic(key, p, b)
	return b, nil
}

// maxStaticSnapshots bounds how many encoded projections of one table are
// kept. Readers use a few; a request naming other columns each time is
// answered and not kept.
const maxStaticSnapshots = 32

// keepStatic caches b as the snapshot of p for key, if p is still what key's
// name resolves to.
func (r *Registry) keepStatic(key staticCacheKey, p Provider, b []byte) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !sameProvider(r.byName[key.name], p) {
		return
	}
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	kept := 0
	for k := range r.staticCache {
		if k.name == key.name {
			kept++
		}
	}
	if kept < maxStaticSnapshots {
		r.staticCache[key] = b
	}
}

// sameProvider reports whether a and b are the same registration. A provider
// is any value, and one holding a slice cannot be compared: it is never taken
// for the same, so its snapshots are not cached.
func sameProvider(a Provider, b Provider) bool {
	if a == nil || b == nil || !reflect.ValueOf(a).Comparable() || !reflect.ValueOf(b).Comparable() {
		return false
	}
	return a == b
}

// Lookup returns the provider for table name.
func (r *Registry) Lookup(name string) (p Provider, ok bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok = r.byName[name]
	return
}

// Names returns the registered table names, sorted.
func (r *Registry) Names() (names []string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names = make([]string, 0, len(r.byName))
	for n := range r.byName {
		names = append(names, n)
	}
	sort.Strings(names)
	return
}

// Providers returns all providers, sorted by table name.
func (r *Registry) Providers() (ps []Provider) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.byName))
	for n := range r.byName {
		names = append(names, n)
	}
	sort.Strings(names)
	ps = make([]Provider, 0, len(names))
	for _, n := range names {
		ps = append(ps, r.byName[n])
	}
	return
}

// Default is the process-wide registry that subsystems register into.
var Default = NewRegistry()

// Register adds p to the Default registry.
func Register(p Provider) error { return Default.Register(p) }

// Unregister removes name from the Default registry.
func Unregister(name string) bool { return Default.Unregister(name) }

// ValidTableName reports whether name is a safe ClickHouse identifier
// for use as a TEMPORARY table name and a URL path segment:
// `[A-Za-z_][A-Za-z0-9_]*`, up to 64 bytes (ADR-0094 §SD1). It matches
// the chlocalbroker InputTables rule so a name that registers here also
// passes the broker.
func ValidTableName(name string) (ok bool) {
	if name == "" || len(name) > 64 {
		return
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		valid := c == '_' ||
			(c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(i > 0 && c >= '0' && c <= '9')
		if !valid {
			return
		}
	}
	ok = true
	return
}

// IsSealed reports whether the registered provider under name is a sealed
// dataset — one whose bytes are readable only by opening its record in
// this process (ADR-0240, ADR-0145).
//
// It is what a dispatcher consults to decide whether a statement naming
// this table is confined, so it answers about the registry rather than
// about SQL text: a name either resolves to a sealed provider here or it
// does not.
func (inst *Registry) IsSealed(name string) (yes bool) {
	p, ok := inst.Lookup(name)
	if !ok {
		return
	}
	_, yes = p.(EncryptedDatasetI)
	return
}
