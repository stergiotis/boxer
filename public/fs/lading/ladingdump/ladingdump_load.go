package ladingdump

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stergiotis/boxer/public/fs/lading"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// SourceI is a dump to read: a file, or its bytes in memory.
type SourceI interface {
	io.Reader
	io.ReaderAt
	io.Seeker
}

// LoadOptions says how a dump's rows enter a store.
type LoadOptions struct {
	// ExpiresAt, when set, replaces the instant every row leaves the store.
	// The zero value keeps what the dump recorded.
	ExpiresAt time.Time
	// Replace removes the rows the store has of the dump's snapshots before
	// the dump's are inserted, where a load is otherwise refused
	// ([ErrPresent]). Between the two a reader is offered neither.
	Replace bool
}

// ErrPresent is what a load is refused with when the store already has rows
// of a snapshot the dump holds. The tables enforce no key, so a second copy
// would stay beside the first: every count and sum over the snapshot doubles,
// and no read says so.
var ErrPresent = errors.New("the store already has rows of a snapshot the dump holds")

// Load copies the rows of the dump in src into the store exec reaches. The
// tables are the layout's and must exist.
//
// It inserts the block rows, then the entry rows, then the root rows, each in
// an insert of its own, so a snapshot is committed (ADR-0198 §SD6) by the
// last of them and a load that fails before it leaves nothing a reader is
// offered. The store's own checks apply to what is inserted: the path
// constraint, and the materialised tree columns computed there.
//
// A snapshot the store already offers rows of is refused with [ErrPresent]
// before anything is inserted, unless opts says to replace it. That includes
// rows a load left behind when it failed: unlike a walk, which is retried
// under a new instant, a load is retried under the same one. Two loads of one
// snapshot at the same time are not told apart.
//
// The dump is held in memory while it loads.
func Load(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout, src SourceI, opts LoadOptions) (stats Stats, err error) {
	if exec == nil {
		err = eh.Errorf("no executor")
		return
	}
	rows, err := readRows(src, opts)
	if err != nil {
		return
	}
	defer rows.release()
	if opts.Replace {
		for _, ref := range rows.refs {
			err = lading.PurgeSnapshotIn(ctx, exec, layout, ref.Mount, ref.Snap)
			if err != nil {
				err = eh.Errorf("remove the snapshot the dump replaces: %w", err)
				return
			}
		}
	} else {
		err = requireAbsent(ctx, exec, layout, rows.refs)
		if err != nil {
			return
		}
	}
	err = rows.insert(ctx, exec, layout)
	if err != nil {
		return
	}
	stats = rows.stats
	return
}

// requireAbsent refuses refs the store has rows of, in any of its tables.
// Rows past their expiry do not count: nothing reads them.
func requireAbsent(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout, refs []Ref) (err error) {
	for _, ref := range refs {
		for _, table := range []string{layout.SnapTable(), layout.MetaTable(), layout.DataTable()} {
			var found bool
			for rec, qerr := range exec.QueryArrow(ctx, "SELECT 1 AS one FROM "+table+" WHERE "+ladingschema.PinPredicate(ref.Mount, ref.Snap)+" LIMIT 1") {
				if qerr != nil {
					err = eb.Build().Str("table", table).Errorf("look for the snapshot in the store: %w", qerr)
					return
				}
				found = found || rec.NumRows() > 0
				rec.Release()
			}
			if found {
				err = eb.Build().Uint64("mount", ref.Mount.Value()).Time("snap", ref.Snap.UTC()).Str("table", table).
					Errorf("%w", ErrPresent)
				return
			}
		}
	}
	return
}

// dumpRows is a dump read into memory: its rows as the store's tables hold
// them, in the three groups a load inserts one after the other.
type dumpRows struct {
	blocks  []arrow.RecordBatch
	entries []arrow.RecordBatch
	roots   []arrow.RecordBatch
	// refs names the snapshots the root rows commit: by mount id ascending,
	// a mount's snapshots newest first, each once.
	refs  []Ref
	stats Stats
}

func (inst *dumpRows) release() {
	for _, group := range [][]arrow.RecordBatch{inst.blocks, inst.entries, inst.roots} {
		for _, rec := range group {
			rec.Release()
		}
	}
	inst.blocks, inst.entries, inst.roots = nil, nil, nil
}

func (inst *dumpRows) insert(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout) (err error) {
	for _, ins := range []struct {
		table   string
		records []arrow.RecordBatch
	}{
		{layout.DataTable(), inst.blocks},
		{layout.MetaTable(), inst.entries},
		{layout.MetaTable(), inst.roots},
	} {
		err = exec.InsertArrow(ctx, ins.table, ins.records)
		if err != nil {
			err = eb.Build().Str("table", ins.table).Errorf("insert dump rows: %w", err)
			return
		}
	}
	return
}

// readRows reads and checks the dump in src. It asks no store, so a file that
// is not a dump is refused before one is involved. The caller releases the
// result.
func readRows(src SourceI, opts LoadOptions) (rows *dumpRows, err error) {
	rows = &dumpRows{}
	defer func() {
		if err != nil {
			rows.release()
			rows = nil
		}
	}()
	err = scanDump(src, opts.ExpiresAt, func(table string, batch arrow.RecordBatch) (verr error) {
		if table == ladingschema.TableNameData {
			batch.Retain()
			rows.blocks = append(rows.blocks, batch)
			rows.stats.BlockRows += batch.NumRows()
			return
		}
		rows.stats.EntryRows += batch.NumRows()
		rest, roots, verr := splitRoots(batch)
		rows.entries = append(rows.entries, rest...)
		rows.roots = append(rows.roots, roots...)
		return
	})
	if err != nil {
		return
	}
	for _, rec := range rows.roots {
		rows.stats.Snapshots += int(rec.NumRows())
		rows.refs, err = appendRefs(rows.refs, rec)
		if err != nil {
			return
		}
	}
	if rows.stats.Snapshots == 0 {
		err = eh.Errorf(noSnapshot)
		return
	}
	rows.refs = sortRefs(rows.refs)
	return
}

// noSnapshot is what a dump without a root row is refused with: a walk that
// did not reach its end, or a file cut before it.
const noSnapshot = "the dump holds no snapshot"

// sortRefs orders refs as a dump lists them: by mount id ascending, a
// mount's snapshots newest first, each once.
func sortRefs(refs []Ref) []Ref {
	slices.SortFunc(refs, func(a, b Ref) int {
		if c := cmp.Compare(a.Mount, b.Mount); c != 0 {
			return c
		}
		return b.Snap.Compare(a.Snap)
	})
	return slices.CompactFunc(refs, func(a, b Ref) bool {
		return a.Mount == b.Mount && a.Snap.Equal(b.Snap)
	})
}

// scanDump reads and checks the dump in src and hands visit each record's
// rows as the store's table holds them, with the table they belong to: the
// block table's or the entry table's, no other. The expiry is replaced when
// expiresAt is set. A record without rows is passed over.
//
// rows is released when visit returns; a visit that keeps it retains it.
// The file is read with the Go allocator, so what a decode of rows hands out
// stays valid after the release.
func scanDump(src SourceI, expiresAt time.Time, visit func(table string, rows arrow.RecordBatch) error) (err error) {
	alloc := memory.NewGoAllocator()
	rdr, err := ipc.NewFileReader(src, ipc.WithAllocator(alloc))
	if err != nil {
		err = eh.Errorf("not an arrow file: %w", err)
		return
	}
	defer func() { _ = rdr.Close() }()
	err = checkSchema(rdr.Schema())
	if err != nil {
		return
	}
	for i := range rdr.NumRecords() {
		var rec arrow.RecordBatch
		rec, err = rdr.RecordBatchAt(i)
		if err != nil {
			err = eb.Build().Int("record", i).Errorf("read dump record: %w", err)
			return
		}
		var table string
		var batch arrow.RecordBatch
		table, batch, err = tableRows(rec, alloc, expiresAt)
		rec.Release()
		if err == nil && batch != nil {
			switch table {
			case ladingschema.TableNameData, ladingschema.TableNameMeta:
				err = visit(table, batch)
			default:
				err = eb.Build().Str("table", table).Errorf("the dump names a table the store does not have")
			}
			batch.Release()
		}
		if err != nil {
			err = eb.Build().Int("record", i).Errorf("read dump record: %w", err)
			return
		}
	}
	return
}

// appendRefs reads the mount and the instant of each root row in roots.
func appendRefs(refs []Ref, roots arrow.RecordBatch) (out []Ref, err error) {
	out = refs
	schema := roots.Schema()
	idAt, tsAt := schema.FieldIndices(ladingschema.FieldID), schema.FieldIndices(ladingschema.FieldTs)
	if len(idAt) != 1 || len(tsAt) != 1 {
		err = eh.Errorf("the dump has no mount or no snapshot column")
		return
	}
	ids, ok := roots.Column(idAt[0]).(*array.Uint64)
	if !ok {
		err = eb.Build().Stringer("type", roots.Column(idAt[0]).DataType()).Errorf("the mount column is not an unsigned 64-bit column")
		return
	}
	instants, ok := roots.Column(tsAt[0]).(*array.Timestamp)
	if !ok {
		err = eb.Build().Stringer("type", roots.Column(tsAt[0]).DataType()).Errorf("the snapshot column is not a timestamp column")
		return
	}
	unit := instants.DataType().(*arrow.TimestampType).Unit
	for i := range int(roots.NumRows()) {
		out = append(out, Ref{
			Mount: identifier.TaggedId(ids.Value(i)),
			Snap:  instants.Value(i).ToTime(unit).UTC(),
		})
	}
	return
}

// checkSchema refuses a file that is not a dump this build reads.
func checkSchema(schema *arrow.Schema) (err error) {
	md := schema.Metadata()
	i := md.FindKey(MetadataFormat)
	if i < 0 {
		err = eh.Errorf("the arrow file is not a lading dump")
		return
	}
	if v := md.Values()[i]; v != FormatVersion {
		err = eb.Build().Str("format", v).Str("reads", FormatVersion).
			Errorf("the dump is in a format this build does not read")
		return
	}
	if schema.NumFields() < 2 || schema.Field(0).Name != FieldTable || schema.Field(0).Type.ID() != arrow.STRING {
		err = eh.Errorf("the dump's first column is not the table name")
	}
	return
}

// tableRows takes one dump record apart: the table its rows belong to, and
// the rows as the store's table holds them, with the expiry replaced when
// expiresAt is set. A record without rows answers nil rows. The caller
// releases rows.
func tableRows(rec arrow.RecordBatch, alloc memory.Allocator, expiresAt time.Time) (table string, rows arrow.RecordBatch, err error) {
	n := rec.NumRows()
	if n == 0 {
		return
	}
	names, ok := rec.Column(0).(*array.String)
	if !ok {
		err = eh.Errorf("the table name column is not a string column")
		return
	}
	if names.NullN() > 0 {
		err = eh.Errorf("a dump row names no table")
		return
	}
	table = names.Value(0)
	for i := 1; i < names.Len(); i++ {
		if names.Value(i) != table {
			err = eb.Build().Str("table", table).Int("row", i).Errorf("a dump record holds rows of more than one table")
			return
		}
	}
	fields := rec.Schema().Fields()[1:]
	cols := append([]arrow.Array(nil), rec.Columns()[1:]...)
	if !expiresAt.IsZero() {
		at := -1
		for i, f := range fields {
			if f.Name == ladingschema.FieldExpiresAt {
				at = i
				break
			}
		}
		if at < 0 {
			err = eb.Build().Str("column", ladingschema.FieldExpiresAt).Errorf("the dump has no expiry column")
			return
		}
		var stamped arrow.Array
		stamped, err = constantInstant(alloc, fields[at].Type, expiresAt, int(n))
		if err != nil {
			return
		}
		defer stamped.Release()
		cols[at] = stamped
	}
	rows = array.NewRecordBatch(arrow.NewSchema(fields, nil), cols, n)
	return
}

// constantInstant builds a column of n rows that all hold t, in the type the
// expiry column has.
func constantInstant(alloc memory.Allocator, typ arrow.DataType, t time.Time, n int) (arr arrow.Array, err error) {
	ts, ok := typ.(*arrow.TimestampType)
	if !ok {
		err = eb.Build().Stringer("type", typ).Errorf("the expiry column is not a timestamp column")
		return
	}
	v, err := arrow.TimestampFromTime(t, ts.Unit)
	if err != nil {
		err = eh.Errorf("the expiry does not fit the column: %w", err)
		return
	}
	b := array.NewTimestampBuilder(alloc, ts)
	defer b.Release()
	b.Reserve(n)
	for range n {
		b.Append(v)
	}
	arr = b.NewArray()
	return
}

// splitRoots cuts a batch of entry rows into the runs that hold no root row
// and the root rows, in order. The slices share the batch's memory; the
// caller releases each.
func splitRoots(rows arrow.RecordBatch) (rest []arrow.RecordBatch, roots []arrow.RecordBatch, err error) {
	idx := rows.Schema().FieldIndices(ladingschema.FieldNaturalKey)
	if len(idx) != 1 {
		err = eb.Build().Str("column", ladingschema.FieldNaturalKey).Errorf("the dump has no path column")
		return
	}
	isRoot, err := rootTest(rows.Column(idx[0]))
	if err != nil {
		return
	}
	n := rows.NumRows()
	start := int64(0)
	for i := range n {
		if !isRoot(int(i)) {
			continue
		}
		if i > start {
			rest = append(rest, rows.NewSlice(start, i))
		}
		roots = append(roots, rows.NewSlice(i, i+1))
		start = i + 1
	}
	if n > start {
		rest = append(rest, rows.NewSlice(start, n))
	}
	return
}

// rootTest answers, for a path column, whether a row is a root row.
func rootTest(col arrow.Array) (isRoot func(i int) bool, err error) {
	switch c := col.(type) {
	case *array.String:
		isRoot = func(i int) bool { return c.Value(i) == ladingschema.RootKey }
	case *array.LargeString:
		isRoot = func(i int) bool { return c.Value(i) == ladingschema.RootKey }
	case *array.Binary:
		isRoot = func(i int) bool { return string(c.Value(i)) == ladingschema.RootKey }
	case *array.LargeBinary:
		isRoot = func(i int) bool { return string(c.Value(i)) == ladingschema.RootKey }
	default:
		err = eb.Build().Stringer("type", col.DataType()).Errorf("the path column is not a string column")
	}
	return
}
