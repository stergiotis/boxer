// Package ladingdump moves snapshots of a lading store through one file
// (ADR-0198).
//
// A dump is an Arrow IPC file holding the rows of one or more snapshots as
// the store's tables hold them, with one column in front, [FieldTable],
// naming the table each row belongs to. The entry table and the block table
// share one descriptor, so one schema carries both.
//
// Four functions, each usable without the others:
//
//   - [Write] copies snapshots from a store into a dump.
//   - [WriteTree] writes a file tree that is in no store as a dump of one
//     snapshot, with no server and no store.
//   - [Load] copies a dump's rows into a store.
//   - [Open] reads a dump as file systems, with no server and no store: it
//     decodes the file's records and hands out the `io/fs` adapter's views
//     of the rows.
//
// [Write] and [Load] are the two that reach a store. [WriteTree] and [Open]
// need no ClickHouse of any kind.
//
// # Two readers
//
// A dump is read by a store, which [Load] fills, and by [Open], which
// decodes it in Go. They are meant to read the same tree out of the same
// file, and nothing but tests makes them: the package's tests put one file
// to both and compare every node, where a `clickhouse` binary is installed.
// What [Open] says in Go that a store says in SQL is short: which rows are
// one snapshot's, that a snapshot exists when its root row commits it, and
// which paths an entry row may have ([ladingadapter.OpenRows]). The path,
// link and block rules are the adapter's and are the same code for both.
//
// # Two writers, one set of columns
//
// [Write] copies the columns as a server answers them and [WriteTree] as the
// stores build them for an insert. The two agree in the columns' names and
// differ in the Arrow type of some: a string-like column is utf8 from a
// server and binary from the stores, a timestamp carries the zone UTC from a
// server and none from the stores. A dump is of one writer throughout.
// [Load] and [Open] take both; a dump a store wrote is kept under testdata
// so that [Open] is seen to, where there is no store to write one.
//
// # What a dump does not carry
//
// The tree columns are materialised by the server and the snapshot index is
// a view of the root rows; both are rebuilt where a dump is loaded. A mount's
// policy record is not a row of these tables and is not carried. Content the
// policy left referenced (ADR-0198 §SD5) is not in the store and so not in
// the dump: such a file is listed and cannot be read.
//
// # Expiry
//
// Rows carry the instant they leave the store. [Write] copies it as it is and
// [Load] keeps it unless told otherwise, so a dump loaded into a store after
// that instant holds nothing a reader is offered. [Open] does not apply it: a
// file is kept for as long as it is kept.
//
// # What a file can do to its reader
//
// A file that is not a dump, or whose columns are of other types, is refused
// with an error. A dump whose length or count columns claim more than the
// file holds is not: the decode sizes its buffers from them, in [Open] and
// in a store's read alike. A dump is opened from a source the caller trusts
// as much as it trusts its own memory.
package ladingdump

import (
	"context"
	"io"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// FieldTable is the dump's first column: the unqualified name of the table a
// row belongs to, [ladingschema.TableNameMeta] or [ladingschema.TableNameData].
const FieldTable = "ladingTable"

// The schema metadata that marks an Arrow file as a dump, and the format its
// rows are in. A build refuses a format newer than it reads.
const (
	// MetadataFormat is the key of the schema metadata that marks a dump.
	MetadataFormat = "lading.dump.format"
	// FormatVersion is the format this build writes, the value under
	// [MetadataFormat].
	FormatVersion = "1"
)

// Ref names one snapshot of one mount.
type Ref struct {
	Mount identifier.TaggedId
	Snap  time.Time
}

// Stats counts what a [Write] or a [Load] moved.
type Stats struct {
	Snapshots int
	EntryRows int64
	BlockRows int64
}

// Write copies the named snapshots from the store exec reaches into w, as one
// dump. A snapshot that is not complete, or that the store no longer offers,
// is refused before anything of it is written.
//
// The rows are streamed: what is held at a time is one batch of the store's
// answer.
func Write(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout, w io.Writer, refs ...Ref) (stats Stats, err error) {
	if exec == nil {
		err = eh.Errorf("no executor")
		return
	}
	if len(refs) == 0 {
		err = eh.Errorf("a dump holds at least one snapshot")
		return
	}
	for _, ref := range refs {
		err = requireComplete(ctx, exec, layout, ref)
		if err != nil {
			return
		}
	}
	dw := &dumpWriter{w: w, alloc: memory.NewGoAllocator()}
	defer func() {
		cerr := dw.close()
		if err == nil {
			err = cerr
		}
	}()
	for _, ref := range refs {
		// Blocks before entries, so a dump read front to back meets a
		// snapshot's root row after everything it commits.
		for _, t := range []struct {
			name  string
			table string
			rows  *int64
		}{
			{ladingschema.TableNameData, layout.DataTable(), &stats.BlockRows},
			{ladingschema.TableNameMeta, layout.MetaTable(), &stats.EntryRows},
		} {
			sql := "SELECT * FROM " + t.table + " WHERE " + ladingschema.PinPredicate(ref.Mount, ref.Snap) +
				" ORDER BY " + ladingschema.ColNaturalKey
			for rec, qerr := range exec.QueryArrow(ctx, sql) {
				if qerr != nil {
					err = eb.Build().Str("table", t.table).Errorf("read snapshot rows: %w", qerr)
					return
				}
				n := rec.NumRows()
				werr := dw.write(t.name, rec)
				rec.Release()
				if werr != nil {
					err = eb.Build().Str("table", t.table).Errorf("write dump rows: %w", werr)
					return
				}
				*t.rows += n
			}
		}
		stats.Snapshots++
	}
	return
}

// requireComplete asks the snapshot index for ref: a snapshot is there
// exactly when its root row was written and it has not expired.
func requireComplete(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout, ref Ref) (err error) {
	snaps, err := ladingadapter.SnapshotsIn(ctx, exec, layout, ref.Mount)
	if err != nil {
		err = eh.Errorf("list snapshots: %w", err)
		return
	}
	for _, s := range snaps {
		if s.Snap.Equal(ref.Snap) {
			return
		}
	}
	err = eb.Build().Uint64("mount", ref.Mount.Value()).Time("snap", ref.Snap.UTC()).
		Errorf("the store offers no complete snapshot of that mount at that instant")
	return
}

// dumpWriter writes batches of one table's rows under the dump's schema,
// which it takes from the first batch.
type dumpWriter struct {
	w      io.Writer
	alloc  memory.Allocator
	schema *arrow.Schema
	fw     *ipc.FileWriter
}

func (inst *dumpWriter) write(table string, rec arrow.RecordBatch) (err error) {
	if rec.NumRows() == 0 {
		return
	}
	if inst.fw == nil {
		md := arrow.NewMetadata([]string{MetadataFormat}, []string{FormatVersion})
		fields := append([]arrow.Field{{Name: FieldTable, Type: arrow.BinaryTypes.String}}, rec.Schema().Fields()...)
		inst.schema = arrow.NewSchema(fields, &md)
		inst.fw, err = ipc.NewFileWriter(inst.w, ipc.WithSchema(inst.schema), ipc.WithAllocator(inst.alloc))
		if err != nil {
			err = eh.Errorf("create arrow writer: %w", err)
			return
		}
	}
	if int(rec.NumCols())+1 != inst.schema.NumFields() {
		err = eb.Build().Int64("columns", rec.NumCols()).Int("want", inst.schema.NumFields()-1).
			Errorf("the store's tables do not share one schema")
		return
	}
	for i, f := range rec.Schema().Fields() {
		want := inst.schema.Field(i + 1)
		if f.Name != want.Name || !arrow.TypeEqual(f.Type, want.Type) {
			err = eb.Build().Str("column", f.Name).Str("want", want.Name).
				Errorf("the store's tables do not share one schema")
			return
		}
	}
	b := array.NewStringBuilder(inst.alloc)
	defer b.Release()
	b.Reserve(int(rec.NumRows()))
	for range rec.NumRows() {
		b.Append(table)
	}
	tableCol := b.NewArray()
	defer tableCol.Release()
	out := array.NewRecordBatch(inst.schema, append([]arrow.Array{tableCol}, rec.Columns()...), rec.NumRows())
	defer out.Release()
	err = inst.fw.Write(out)
	if err != nil {
		err = eh.Errorf("write arrow record: %w", err)
	}
	return
}

func (inst *dumpWriter) close() (err error) {
	if inst.fw == nil {
		return
	}
	err = inst.fw.Close()
	if err != nil {
		err = eh.Errorf("close arrow writer: %w", err)
	}
	return
}
