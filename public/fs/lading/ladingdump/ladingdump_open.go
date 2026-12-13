package ladingdump

import (
	"slices"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdata"
	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingverify"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Dump is an opened dump: the snapshots it holds, each readable as a file
// system. It holds the dump's rows in memory and nothing else, so there is
// nothing to close; it is let go by dropping it and the views it handed out.
// It may be used from several goroutines.
type Dump struct {
	entries []*ladingmeta.MetaEntity
	blocks  []*ladingdata.DataEntity
	refs    []Ref
}

// Open reads the dump in src with no server, no store and no other program:
// the file's records are decoded as the stores decode a query's answer
// ([ladingmeta.DecodeMetaRecord], [ladingdata.DecodeDataRecord]).
//
// A file that is not a dump, and a dump that holds no committed snapshot
// (ADR-0198 §SD6), are refused. The whole dump is held in memory, its
// content once: the rows share the bytes read from src. src is not read
// after Open returns.
//
// Nothing a store does on the way in is done here. The expiry the rows
// record is not applied: it says when a store stops offering them, and a
// file is not that store. [Load] is the way into a store, where both hold.
func Open(src SourceI) (inst *Dump, err error) {
	inst = &Dump{}
	err = scanDump(src, time.Time{}, func(table string, rows arrow.RecordBatch) (verr error) {
		if table == ladingschema.TableNameData {
			var ents []*ladingdata.DataEntity
			ents, verr = ladingdata.DecodeDataRecord(rows)
			inst.blocks = append(inst.blocks, ents...)
			return
		}
		var ents []*ladingmeta.MetaEntity
		ents, verr = ladingmeta.DecodeMetaRecord(rows)
		inst.entries = append(inst.entries, ents...)
		return
	})
	if err != nil {
		return nil, err
	}
	for _, ent := range inst.entries {
		if string(ent.NaturalKey) == ladingschema.RootKey && ent.LadingSnapshot.Has {
			inst.refs = append(inst.refs, Ref{Mount: identifier.TaggedId(ent.ID), Snap: ent.Ts.UTC()})
		}
	}
	if len(inst.refs) == 0 {
		return nil, eh.Errorf(noSnapshot)
	}
	inst.refs = sortRefs(inst.refs)
	return
}

// Snapshots lists what the dump holds: by mount id ascending, a mount's
// snapshots newest first. Never empty.
func (inst *Dump) Snapshots() (refs []Ref) {
	return append(refs, inst.refs...)
}

// Ledger is the commit records of the dump's snapshots by mount, newest
// first, as [ladingadapter.LedgerIn] lists a store's. The expiry is the one
// the dump records, which nothing applies to a file.
func (inst *Dump) Ledger() (ledger map[identifier.TaggedId][]ladingadapter.Snapshot) {
	ledger = map[identifier.TaggedId][]ladingadapter.Snapshot{}
	for _, ent := range inst.entries {
		if string(ent.NaturalKey) != ladingschema.RootKey {
			continue
		}
		if s, ok := ladingadapter.SnapshotOf(ent); ok {
			mount := identifier.TaggedId(ent.ID)
			ledger[mount] = append(ledger[mount], s)
		}
	}
	for _, snaps := range ledger {
		slices.SortFunc(snaps, func(a, b ladingadapter.Snapshot) int { return b.Snap.Compare(a.Snap) })
	}
	return
}

// FS is one snapshot of the dump as a file system: a view of the rows the
// dump holds ([ladingadapter.OpenRows]), pinned to the snapshot as
// [ladingadapter.Open] pins a store's. It asks nothing of anything, and may
// be read from several goroutines. Each call builds a view of its own.
func (inst *Dump) FS(ref Ref) (fsys *ladingadapter.FS, err error) {
	at := slices.IndexFunc(inst.refs, func(have Ref) bool {
		return have.Mount == ref.Mount && have.Snap.Equal(ref.Snap)
	})
	if at < 0 {
		err = eb.Build().Uint64("mount", ref.Mount.Value()).Time("snap", ref.Snap.UTC()).
			Errorf("the dump holds no such snapshot")
		return
	}
	have := inst.refs[at]
	fsys, err = ladingadapter.OpenRows(have.Mount, have.Snap, inst.entries, inst.blocks)
	if err != nil {
		fsys = nil
		err = eh.Errorf("read snapshot: %w", err)
	}
	return
}

// Verify holds the dump's rows against what the walk that wrote them recorded
// ([ladingverify.Rows]), over every snapshot it has rows of. [Open] reads a
// dump without asking any of it.
func (inst *Dump) Verify(opts ladingverify.Options) ladingverify.Report {
	return ladingverify.Rows(inst.entries, inst.blocks, opts)
}
