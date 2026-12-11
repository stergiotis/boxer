package ladingdump

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"iter"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stergiotis/boxer/public/fs/lading"
	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// WriteTree writes the file tree fsys into w as a dump of one snapshot of
// mount, with no server, no store and no other program: the walk that takes
// a tree into a store ([ladingingest.Snapshot]) runs over stores whose
// executor writes what they insert into the dump.
//
// It is how a tree that is in no store becomes one file: a report and the
// results beside it, a folder to hand on. A file policy leaves referenced is
// listed in the dump and cannot be read from it, as in any dump.
//
// taken is what the walk made of the tree: how many files have their content
// in the dump, how many are listed without it, and how many could not be
// read. A caller that hands the file on reads it before saying the tree is
// in it.
//
// The rows are written as the walk flushes them, so what is held at a time
// is what the walk holds. The snapshot's root row is the last of them; a
// walk that fails leaves in w rows no root row commits, which [Load] and
// [Open] refuse (ADR-0198 §SD6). The rows are in the walk's order, not the
// key's.
//
// No store sees the rows on their way: an insert transform registered for
// the store's tables is not applied, and the path constraint a store checks
// at insert is not checked here. A walk of an `io/fs.FS` yields the paths
// that constraint admits.
func WriteTree(ctx context.Context, fsys fs.FS, mount identifier.TaggedId, policy ladingingest.Policy, w io.Writer) (ref Ref, taken ladingingest.Result, stats Stats, err error) {
	if fsys == nil {
		err = eh.Errorf("no file tree")
		return
	}
	layout := ladingschema.Layout{}
	exec := &treeExecutor{
		dw:   &dumpWriter{w: w, alloc: memory.NewGoAllocator()},
		data: layout.DataTable(),
		meta: layout.MetaTable(),
	}
	st := lading.NewStores(exec, layout)
	defer st.Meta.Close()
	defer st.Data.Close()

	taken, err = ladingingest.Snapshot(ctx, fsys, mount, policy, st)
	cerr := exec.dw.close()
	if err != nil {
		err = eh.Errorf("take the tree: %w", err)
		return
	}
	if cerr != nil {
		err = cerr
		return
	}
	ref = Ref{Mount: mount, Snap: taken.Snap}
	stats = exec.stats
	stats.Snapshots = 1
	return
}

// errInsertsAlone is what a [treeExecutor] answers a statement or a query
// with.
var errInsertsAlone = errors.New("a tree is written to a dump through an executor that takes inserts alone")

// treeExecutor is the executor [WriteTree] gives the stores of a walk: an
// insert into the block table or the entry table is written to the dump
// under that table's name. It takes nothing else. A walk asks its stores
// nothing and provisions nothing, and one that came to do either would fail
// here, not write a dump that leaves it out.
//
// It is one goroutine's, as the stores over it are.
type treeExecutor struct {
	dw *dumpWriter
	// data and meta are the qualified names the stores insert into.
	data, meta string
	stats      Stats
}

var _ recordstore.ExecutorI = (*treeExecutor)(nil)
var _ recordstore.InsertSettingsI = (*treeExecutor)(nil)

func (inst *treeExecutor) Exec(ctx context.Context, sql string) (err error) {
	return errInsertsAlone
}

func (inst *treeExecutor) QueryArrow(ctx context.Context, sql string) iter.Seq2[arrow.RecordBatch, error] {
	return func(yield func(arrow.RecordBatch, error) bool) {
		yield(nil, errInsertsAlone)
	}
}

func (inst *treeExecutor) InsertArrow(ctx context.Context, table string, records []arrow.RecordBatch) (err error) {
	var name string
	var rows *int64
	switch table {
	case inst.data:
		name, rows = ladingschema.TableNameData, &inst.stats.BlockRows
	case inst.meta:
		name, rows = ladingschema.TableNameMeta, &inst.stats.EntryRows
	default:
		err = eb.Build().Str("table", table).Errorf("an insert into a table a dump does not hold")
		return
	}
	for _, rec := range records {
		err = inst.dw.write(name, rec)
		if err != nil {
			err = eb.Build().Str("table", table).Errorf("write dump rows: %w", err)
			return
		}
		*rows += rec.NumRows()
	}
	return
}

// InsertArrowWith is InsertArrow: a file has no server for the settings to
// reach, so there is nothing they could fail to apply to.
func (inst *treeExecutor) InsertArrowWith(ctx context.Context, table string, records []arrow.RecordBatch, settings recordstore.InsertSettings) (applied bool, err error) {
	return true, inst.InsertArrow(ctx, table, records)
}
