package ladingadapter

import (
	"io/fs"

	"time"

	"github.com/stergiotis/boxer/public/fs/lading/ladingdata"
	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// OpenRows returns one snapshot of one mount as a file system, from rows the
// caller already has: entries are entry rows and blocks are block rows, as a
// store's decode hands them out ([ladingmeta.DecodeMetaRecord],
// [ladingdata.DecodeDataRecord]). The view asks no store, so it needs none.
//
// It is [Open] followed by [FS.Preload] with the store left out, and it
// applies in Go the rules those leave to the store:
//
//   - The pin. A row of another mount or another instant is passed over, so
//     the rows may be of several snapshots.
//   - The commit rule (ADR-0198 §SD6). The snapshot exists when its root row
//     carries the commit record; without one the answer is an error that
//     wraps [fs.ErrNotExist].
//   - The path constraint ([ladingschema.ValidKey]). An entry row whose path
//     a store would not have taken refuses the whole snapshot.
//
// The expiry is not among them: it says when a store stops offering a row,
// and the rows here are in no store.
//
// A path named by two entry rows is the later of them, and so is a block. A
// store keeps one row per key and does not say which.
//
// The view keeps the byte slices of the rows it was given and copies none of
// them. The caller keeps them valid and unchanged while the view, a Sub of
// it or a file it opened is in use.
func OpenRows(mount identifier.TaggedId, snap time.Time, entries []*ladingmeta.MetaEntity, blocks []*ladingdata.DataEntity, opts ...Option) (inst *FS, err error) {
	if !mount.IsValid() {
		err = eh.Errorf("mount id is not a valid tagged id")
		return
	}
	inst = newFS(mount, snap, opts)
	pinned := func(id uint64, ts time.Time) bool {
		return id == mount.Value() && ts.Equal(inst.snap)
	}

	byPath := map[string]*entry{}
	committed := false
	for _, ent := range entries {
		if ent == nil || !pinned(ent.ID, ent.Ts) {
			continue
		}
		name := string(ent.NaturalKey)
		if name == ladingschema.RootKey && ent.LadingSnapshot.Has {
			committed = true
		}
		if !ent.LadingEntry.Has {
			continue
		}
		if !ladingschema.ValidKey(name) {
			err = eb.Build().Str("path", name).Errorf("an entry's path is not one a snapshot holds")
			return nil, err
		}
		byPath[name] = &entry{name: name, row: ent.LadingEntry.Val}
	}
	if !committed {
		err = eb.Build().Uint64("mount", mount.Value()).Time("snap", inst.snap).
			Errorf("the rows hold no committed snapshot of the mount at the instant: %w", fs.ErrNotExist)
		return nil, err
	}
	rows := make([]*entry, 0, len(byPath))
	for _, r := range byPath {
		rows = append(rows, r)
	}

	held := map[string]map[uint32][]byte{}
	for _, ent := range blocks {
		if ent == nil || !pinned(ent.ID, ent.Ts) {
			continue
		}
		keepBlock(held, ent)
	}

	dirs, _ := listing(rows)
	inst.hold(rows, dirs, held, true)
	inst.complete.asked, inst.complete.yes = true, true
	return
}
