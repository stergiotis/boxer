// Package introspect exposes keelson runtime state as Apache Arrow
// tables that ClickHouse can query (ADR-0094).
//
// A Provider names one table, declares its Arrow schema, and snapshots
// its current rows. Two transports share that provider core:
//
//   - the HTTP table source serves each table as ArrowStream, so a
//     clickhouse-local or clickhouse-server can pull it via the
//     url() table function and JOIN it with other data (§SD3);
//   - the in-process query path analyses a SQL query, snapshots only
//     the referenced tables (projected to the referenced columns), and
//     feeds them to the chlocal broker as TEMPORARY tables (§SD4).
//
// Tables live in a `keelson` namespace by convention — never `system`,
// which ClickHouse reserves for its own introspection tables.
package introspect

import (
	"context"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
)

// FreshnessClass declares how long a provider's snapshot stays valid.
type FreshnessClass uint8

const (
	// FreshnessStatic marks data that is stable for the process
	// lifetime (compile-time registries, build info). The engine may
	// cache its Arrow bytes for the whole run.
	FreshnessStatic FreshnessClass = iota
	// FreshnessLive marks data that reflects mutable runtime state
	// (open windows, live env values). Snapshot per query; do not cache
	// across queries.
	FreshnessLive
)

func (f FreshnessClass) String() (s string) {
	switch f {
	case FreshnessStatic:
		s = "static"
	case FreshnessLive:
		s = "live"
	default:
		s = "unknown"
	}
	return
}

// Provider exposes one introspection table. Implementations register
// with a Registry and are enumerated by the HTTP source and the query
// engine.
type Provider interface {
	// Name is the table name: a ClickHouse identifier with no
	// `keelson.` prefix. It is the URL path segment and the TEMPORARY
	// table name, so it must match ValidTableName.
	Name() string
	// Schema is the full, unprojected Arrow schema. It serves the HTTP
	// endpoint's shape and lets the query analyser expand `SELECT *`.
	Schema() *arrow.Schema
	// Freshness declares the caching class.
	Freshness() FreshnessClass
	// Snapshot materialises the table's current rows. proj is a
	// best-effort column filter — a provider MAY ignore it and emit all
	// columns; the engine re-validates via clickhouse-local, so a
	// superset is always safe (ADR-0094 §SD4). The returned batch is
	// owned by the caller, which must Release it.
	//
	// ctx is the query's (ADR-0395): a provider that reads a store or
	// waits reads under it, bounding a read of its own with BoundRead; a
	// provider that answers from memory ignores it.
	Snapshot(ctx context.Context, proj Projection) (arrow.RecordBatch, error)
}

// Where is a best-effort row filter for a snapshot: the rows whose named
// columns equal the strings given, every pair holding at once. Like a
// Projection it is an optimisation — a provider MAY ignore it and emit
// every row, and the caller filters what comes back — so a superset is
// always safe. nil admits every row.
type Where map[string]string

// Admits says whether a row with value in column passes the filter: it
// does when the column is not named, or named with that value.
func (w Where) Admits(column, value string) bool {
	want, named := w[column]
	return !named || want == value
}

// FilteredProvider is a Provider that can leave out the rows a Where
// excludes before computing them, for a table whose rows are costly to
// compute and keyed by a column — the evidence laws by store and scope.
// The in-process query path does not push predicates down yet; in-process
// callers that know their rows use it through SnapshotWhere.
type FilteredProvider interface {
	Provider
	// SnapshotWhere is Snapshot over the rows where admits, at least.
	SnapshotWhere(ctx context.Context, proj Projection, where Where) (arrow.RecordBatch, error)
}

// BoundRead is the context a provider's own read of a store runs under:
// ctx as it is when it carries a deadline, and ctx ending after d when it
// has none. A query's deadline is not shortened, and a caller without one
// still gets a bounded wait (ADR-0395 §5).
func BoundRead(ctx context.Context, d time.Duration) (bounded context.Context, cancel context.CancelFunc) {
	if _, has := ctx.Deadline(); has {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

// SnapshotWhere snapshots p with the filter when p can take one, and
// without it otherwise; the caller filters the rows either way.
func SnapshotWhere(ctx context.Context, p Provider, proj Projection, where Where) (arrow.RecordBatch, error) {
	if f, ok := p.(FilteredProvider); ok {
		return f.SnapshotWhere(ctx, proj, where)
	}
	return p.Snapshot(ctx, proj)
}

// EncryptedDatasetI marks a Provider that is a sealed dataset (ADR-0240,
// from ADR-0134): its bytes are never snapshotted in process but opened —
// decrypted by the record that owns the key — and served by the loopback
// HTTP table source through `url(...,'ArrowStream',<structure>)`. It is
// the marker the placement wall keys on (ADR-0145: a statement naming one
// is confined to this process's plane), and the in-process engine refuses
// it by name. Its Snapshot always errors.
type EncryptedDatasetI interface {
	Provider
	// Structure is the explicit ClickHouse structure string the
	// ArrowStream read requires; schema inference is not used on this
	// path, so the publish gate's mapping is what the reader applies.
	Structure() string
	// Revision is the dataset revision; a republish bumps it.
	Revision() uint64
	// Open returns a seekable reader over the plaintext Arrow stream and
	// the revision it belongs to, taken together so a republish cannot
	// split them. Seek is load-bearing: it is what lets /table answer the
	// HTTP range requests ClickHouse's Arrow reader issues. The caller
	// closes it.
	Open() (rc io.ReadSeekCloser, revision uint64, err error)
}

// Projection selects which columns a Snapshot materialises. The zero
// value selects nothing; use AllColumns() for "every column". Column
// pruning is only an optimisation: an over-broad projection is always
// safe, and an empty one falls back to all columns at Build time.
type Projection struct {
	all  bool
	cols map[string]struct{}
}

// AllColumns selects every column. The HTTP table source and any
// best-effort fallback use this.
func AllColumns() Projection { return Projection{all: true} }

// Columns selects exactly the named columns. Empty selects nothing
// (which Build treats as "all", never a zero-column table).
func Columns(names ...string) (p Projection) {
	if len(names) == 0 {
		return
	}
	p.cols = make(map[string]struct{}, len(names))
	for _, n := range names {
		p.cols[n] = struct{}{}
	}
	return
}

// IsAll reports whether the projection selects every column.
func (p Projection) IsAll() bool { return p.all }

// wants reports whether column name is selected.
func (p Projection) wants(name string) (ok bool) {
	if p.all {
		return true
	}
	_, ok = p.cols[name]
	return
}

// cacheKey returns a canonical string for p suitable as a map key. AllColumns
// and empty projections share the empty key because Build treats both as all.
func (p Projection) cacheKey() string {
	if p.all || len(p.cols) == 0 {
		return ""
	}
	names := make([]string, 0, len(p.cols))
	for n := range p.cols {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, "\x00")
}
