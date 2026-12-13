// Package lading is the fs snapshot store (ADR-0198): a walk of an `fs.FS` is
// written once as a snapshot into facts-shaped ClickHouse tables the store
// controls — never updated, never shared, retained by TTL — and read back
// through a snapshot-pinned `io/fs` adapter or queried as SQL.
//
// The name is the ship's paper. A bill of lading is issued once for one
// voyage, lists exactly what was loaded, and is never amended — a later voyage
// gets a later bill. That is this store's contract for a snapshot: written
// once, complete when its root row signs it, superseded rather than edited,
// and expiring on a schedule the paper itself carries.
//
// The kinds live beside this file — [ladingmeta] for entries and the commit
// record, [ladingdata] for blocks, [ladingpolicy] for a mount's declared
// policy on `boxer.facts` — the memberships that tag them are
// [github.com/stergiotis/boxer/public/fs/lading/ladingvocab]'s, and what the
// tables are is [ladingschema]'s. This package is the step between: create the
// tables, add what CREATE TABLE cannot express, and check the result.
//
// # Why provisioning is three steps and not one
//
// A generated store's EnsureTable renders one CREATE TABLE from the leeway
// descriptor plus the ADR-0102 clause seam. Three things the design needs are
// outside that: MATERIALIZED columns over the natural key (a leeway plain, so
// no generator writes them — the read surface records that gap), a CHECK
// constraint, and a materialised view. All three are ALTERs after the fact,
// all three are idempotent, and none of them changes what the store decodes:
// the store selects its generated columns by name, and reads past any other.
package lading

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdata"
	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// Stores is the pair every consumer of a lading store holds: the entry table
// and the block table. One type rather than one per consumer, so a walker and
// a reader cannot drift on what "the store" is.
//
// Both are single-goroutine, like every generated store, and so is everything
// that takes this.
type Stores struct {
	// Meta takes and serves the entry rows and the commit records.
	Meta *ladingmeta.MetaStore
	// Data takes and serves the block rows. Nil is legal for a reader that
	// only stats, and for a writer whose policy stores no content.
	Data *ladingdata.DataStore
}

// SnapshotIndex binds a store over `fssnap`, the snapshot index.
//
// It is the entry store's own generated code pointed at another table: all
// three tables carry one descriptor, so the rows the materialised view copies
// decode through exactly the same reader. Which is why there is no generated
// store of its own for `fssnap` — nothing writes to it, and nothing needs to.
//
// Reading the index rather than the entry table is the difference between one
// row per snapshot and every path of every snapshot: "the newest snapshot of
// this mount" is a question the entry table can only answer by scanning it.
func SnapshotIndex(exec recordstore.ExecutorI) *ladingmeta.MetaStore {
	return SnapshotIndexIn(exec, ladingschema.Layout{})
}

// SnapshotIndexIn is [SnapshotIndex] over the layout's snapshot index.
func SnapshotIndexIn(exec recordstore.ExecutorI, layout ladingschema.Layout) *ladingmeta.MetaStore {
	return ladingmeta.NewMetaStore(exec, nil, ladingmeta.MetaStoreConfig{
		Table: layout.SnapTable(),
	})
}

// NewStores opens the entry and block stores over the layout's tables. It is
// the constructor a consumer whose store is not in the default database
// uses, so the two table overrides cannot drift apart; a caller in the
// default layout may still build the pair by hand with empty configs. The
// stores are the caller's to Close.
func NewStores(exec recordstore.ExecutorI, layout ladingschema.Layout) (st Stores) {
	st.Meta = ladingmeta.NewMetaStore(exec, nil, ladingmeta.MetaStoreConfig{Table: layout.MetaTable()})
	st.Data = ladingdata.NewDataStore(exec, nil, ladingdata.DataStoreConfig{Table: layout.DataTable()})
	return
}

// Provision creates the store's tables and finishes them: the tree columns,
// the path constraint, the directory skip index and the snapshot view.
//
// It is idempotent — every statement is IF NOT EXISTS — so it may run at every
// start, and it must, because a store that starts against a half-provisioned
// table reads correctly and indexes nothing.
//
// The profile reaches all three CREATE TABLEs, and only their granularity; a
// table that already exists keeps the profile it was created under. Changing a
// store's profile is therefore a migration, not a restart.
//
// The CREATE TABLEs are composed here rather than taken from the generated
// stores' EnsureTable, whose DDL is rendered at code-generation time and so
// carries one fixed granularity — see [ladingschema.CreateTableStatements].
func Provision(ctx context.Context, exec recordstore.ExecutorI, p ladingschema.Profile) (err error) {
	return ProvisionIn(ctx, exec, ladingschema.Layout{}, p)
}

// ProvisionIn is [Provision] for a store whose tables live in the layout's
// database.
func ProvisionIn(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout, p ladingschema.Profile) (err error) {
	stmts, err := ProvisionStatementsIn(layout, p)
	if err != nil {
		return
	}
	for _, sql := range stmts {
		err = exec.Exec(ctx, sql)
		if err != nil {
			err = eh.Errorf("provision store: %w", err)
			return
		}
	}
	return
}

// ProvisionStatementsIn is what [ProvisionIn] runs, in order: the tables,
// then what finishes them. An executor that takes several statements in one
// call may be handed them joined, where a call is what costs.
func ProvisionStatementsIn(layout ladingschema.Layout, p ladingschema.Profile) (stmts []string, err error) {
	stmts, err = layout.CreateTableStatements(p)
	if err != nil {
		return
	}
	finish, err := layout.FinishStatements(p)
	if err != nil {
		return
	}
	stmts = append(stmts, finish...)
	return
}

// Verify checks that the live store is the one the code expects, and is meant
// to run at start after [Provision].
//
// It checks more than the two generated VerifySchema verbs, because those
// check less than this store needs. They judge the generated columns the
// store reads, which is exactly the half [Provision] does not add: the tree
// columns are MATERIALIZED and beside the generated ones (a verdict reports
// them as extra), `fssnap` is a table no generated store creates, and the
// view that fills it is not a column at all. A store missing
// any of them decodes every row correctly and then fails on the first ReadDir
// — over a pipe rclone has already mounted, in the `sftp-stdio` case, which
// runs Verify precisely so that it does not create anything.
//
// EnsureTable cannot do this either: IF NOT EXISTS succeeds against any older
// shape, so drift would otherwise fail at the first read.
func Verify(ctx context.Context, exec recordstore.ExecutorI) (err error) {
	return VerifyIn(ctx, exec, ladingschema.Layout{})
}

// VerifyIn is [Verify] for a store whose tables live in the layout's
// database.
func VerifyIn(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout) (err error) {
	st := NewStores(exec, layout)
	meta, data := st.Meta, st.Data
	defer meta.Close()
	defer data.Close()
	snap := SnapshotIndexIn(exec, layout)
	defer snap.Close()

	for _, t := range []struct {
		name   string
		verify func(context.Context) error
	}{
		{ladingschema.TableNameMeta, meta.VerifySchema},
		{ladingschema.TableNameData, data.VerifySchema},
		// `fssnap` decodes through the entry store pointed at another table,
		// so the same check covers it — and it is the table most able to
		// drift, being created by a different path from the other two.
		{ladingschema.TableNameSnap, snap.VerifySchema},
	} {
		err = t.verify(ctx)
		if err != nil {
			err = eb.Build().Str("name", t.name).Errorf("verify: %w", err)
			return
		}
	}

	err = verifyFinished(ctx, exec, layout)
	return
}

// Purge removes every row of one mount from the store's three tables: the
// per-mount purge ADR-0198 §SD1 promises, one lightweight DELETE per table on
// the key's leading column, which is cheap exactly because nothing in the
// store is shared or reference-counted.
//
// It is the only mutation the store admits besides expiry, and it is
// deliberately not reachable from the SFTP head, the SQL macros or the
// adapter, each of which is read-only. The mount's policy record in
// `boxer.facts` is not touched: it is runtime state about the mount, not a
// snapshot of it, and the next walk will want it.
//
// A purge races a walk of the same mount only in the sense that rows written
// after the DELETE stay; the commit rule still holds for them.
func Purge(ctx context.Context, exec recordstore.ExecutorI, mount identifier.TaggedId) (err error) {
	return PurgeIn(ctx, exec, ladingschema.Layout{}, mount)
}

// PurgeIn is [Purge] for a store whose tables live in the layout's database.
func PurgeIn(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout, mount identifier.TaggedId) (err error) {
	return purge(ctx, exec, layout, mount, "")
}

// PurgeSnapshotIn removes every row of one snapshot of a mount, committed or
// not, and leaves the mount's others. The index row goes first, so the
// snapshot stops being offered before its rows begin to go.
func PurgeSnapshotIn(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout, mount identifier.TaggedId, snap time.Time) (err error) {
	return purge(ctx, exec, layout, mount, " AND "+ladingschema.ColTs+" = "+ladingschema.SnapLiteral(snap))
}

func purge(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout, mount identifier.TaggedId, narrowed string) (err error) {
	if exec == nil {
		return eh.Errorf("no executor")
	}
	if !mount.IsValid() {
		return eh.Errorf("mount id is not a valid tagged id")
	}
	for _, table := range []string{layout.SnapTable(), layout.MetaTable(), layout.DataTable()} {
		err = exec.Exec(ctx, fmt.Sprintf("DELETE FROM %s WHERE %s = %d%s", table, ladingschema.ColID, mount.Value(), narrowed))
		if err != nil {
			return eb.Build().Str("table", table).Uint64("mount", mount.Value()).Errorf("purge: %w", err)
		}
	}
	return
}

// treeColumns is what [ladingschema.FinishStatements] adds to `fsmeta` and
// what the adapter's ReadDir, the `dir` skip index and the SQL surface's
// `name` / `depth` / `ext` all read. Absent, every query naming one fails with
// "unknown expression or function identifier".
var treeColumns = []string{"name", "dir", "depth", "ext"}

// verifyFinished checks the half of provisioning that is not columns of the
// decode: the materialised tree columns and the view that fills `fssnap`.
//
// It reads `system.columns` and `system.tables` rather than DESCRIBE, because
// what is being asked is whether an ALTER and a CREATE ran, not what a reader
// would see.
func verifyFinished(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout) (err error) {
	missing, err := scalarStrings(ctx, exec, fmt.Sprintf(
		`SELECT arrayJoin(arrayFilter(c -> NOT has(groupArray(name), c), %s)) FROM system.columns WHERE database = %s AND table = %s AND default_kind = 'MATERIALIZED'`,
		sqlStringArray(treeColumns), ladingschema.QuoteLiteral(layout.DatabaseName()), ladingschema.QuoteLiteral(ladingschema.TableNameMeta)))
	if err != nil {
		err = eh.Errorf("read materialized columns of "+ladingschema.TableNameMeta+": %w", err)
		return
	}
	if len(missing) > 0 {
		err = eb.Build().Str("table", ladingschema.TableNameMeta).Str("columns", strings.Join(missing, ", ")).
			Errorf("materialized tree columns are missing; the store was created but never finished — run Provision")
		return
	}

	view := layout.SnapView()
	found, err := scalarStrings(ctx, exec, fmt.Sprintf(
		`SELECT name FROM system.tables WHERE database = %s AND name = %s AND engine = 'MaterializedView'`,
		ladingschema.QuoteLiteral(layout.DatabaseName()), ladingschema.QuoteLiteral(view)))
	if err != nil {
		err = eb.Build().Str("view", view).Errorf("read materialized view: %w", err)
		return
	}
	if len(found) == 0 {
		err = eb.Build().Str("view", layout.DatabaseName()+"."+view).
			Errorf("the snapshot view is missing; nothing would commit a snapshot — run Provision")
	}
	return
}

// scalarStrings runs a query of one String column and collects it.
func scalarStrings(ctx context.Context, exec recordstore.ExecutorI, sql string) (out []string, err error) {
	for rec, rerr := range exec.QueryArrow(ctx, sql) {
		if rerr != nil {
			err = rerr
			return
		}
		if rec.NumCols() < 1 {
			rec.Release()
			err = eh.Errorf("query returned no columns")
			return
		}
		col := rec.Column(0)
		if !chrows.IsStringLike(chrows.ValueType(col.DataType())) {
			err = eb.Build().Stringer("dataType", col.DataType()).Errorf("column is not a string")
			rec.Release()
			return
		}
		for i := range int(rec.NumRows()) {
			v, _ := chrows.String(col, i)
			out = append(out, strings.Clone(v))
		}
		rec.Release()
	}
	return
}

// sqlStringArray renders the column-name list of the check above. The values
// are this package's own constants, never a caller's, but they are quoted
// rather than interpolated so the statement's shape cannot depend on them.
func sqlStringArray(ss []string) string {
	parts := make([]string, 0, len(ss))
	for _, s := range ss {
		parts = append(parts, ladingschema.QuoteLiteral(s))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
