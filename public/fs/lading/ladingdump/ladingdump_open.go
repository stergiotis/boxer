package ladingdump

import (
	"context"
	"slices"
	"time"

	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladinglocal"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// keep is how far ahead of now an opened dump's rows expire in its scratch
// store. It only has to outlast the handle.
const keep = 50 * 365 * 24 * time.Hour

// Dump is an opened dump: the snapshots it holds, each readable as a file
// system. It is one goroutine's, and so are the views it hands out.
type Dump struct {
	store *ladinglocal.Store
	refs  []Ref
}

// Open reads the dump in src without a server: it loads the rows into a
// scratch store on `clickhouse local`. It answers
// [ladinglocal.ErrUnavailable] where that binary is missing.
//
// A file that is not a dump is refused before a store is created. Opening a
// dump costs what creating and loading a store costs: a handful of process
// starts, whatever the dump holds. src is not read after Open returns.
func Open(ctx context.Context, src SourceI) (inst *Dump, err error) {
	rows, err := readRows(src, LoadOptions{ExpiresAt: time.Now().Add(keep)})
	if err != nil {
		return
	}
	defer rows.release()
	store, err := ladinglocal.OpenScratch(ctx, ladingschema.ProfileFleet)
	if err != nil {
		return
	}
	defer func() {
		if err != nil {
			_ = store.Close()
			inst = nil
		}
	}()
	err = rows.insert(ctx, store.Exec(), store.Layout())
	if err != nil {
		return
	}
	inst = &Dump{store: store, refs: rows.refs}
	return
}

// Snapshots lists what the dump holds: by mount id ascending, a mount's
// snapshots newest first. Never empty.
func (inst *Dump) Snapshots() (refs []Ref) {
	return append(refs, inst.refs...)
}

// FS is one snapshot of the dump as a file system, pinned as
// [ladingadapter.Open] pins it and read whole ([ladingadapter.FS.Preload]):
// this call asks the scratch store for the snapshot, and reading the view
// asks it nothing more, [ladingadapter.FS.MatchPaths] apart. ctx bounds this
// call and any such query.
func (inst *Dump) FS(ctx context.Context, ref Ref) (fsys *ladingadapter.FS, err error) {
	at := slices.IndexFunc(inst.refs, func(have Ref) bool {
		return have.Mount == ref.Mount && have.Snap.Equal(ref.Snap)
	})
	if at < 0 {
		err = eb.Build().Uint64("mount", ref.Mount.Value()).Time("snap", ref.Snap.UTC()).
			Errorf("the dump holds no such snapshot")
		return
	}
	have := inst.refs[at]
	fsys, err = ladingadapter.Open(inst.store.Stores(), have.Mount, have.Snap, ladingadapter.WithContext(ctx))
	if err != nil {
		return
	}
	err = fsys.Preload(0)
	if err != nil {
		fsys = nil
		err = eh.Errorf("read snapshot: %w", err)
	}
	return
}

// Close removes the scratch store. Views handed out by [Dump.FS] read nothing
// afterwards.
func (inst *Dump) Close() (err error) {
	return inst.store.Close()
}
