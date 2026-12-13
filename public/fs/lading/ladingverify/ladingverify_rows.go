package ladingverify

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"path"
	"slices"
	"time"

	"lukechampine.com/blake3"

	"github.com/stergiotis/boxer/public/fs/lading/ladingdata"
	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/identity/identifier"
)

// snapKey is one snapshot of one mount, comparable whatever location its
// instant came with.
type snapKey struct {
	mount uint64
	nanos int64
}

func keyOf(id uint64, ts time.Time) snapKey { return snapKey{mount: id, nanos: ts.UnixNano()} }

// snapRows is the rows of one snapshot, sorted into what the checks ask.
type snapRows struct {
	mount   identifier.TaggedId
	snap    time.Time
	commits []ladingmeta.LadingSnapshot
	entries map[string][]ladingmeta.LadingEntry
	blocks  map[string][]numbered
	rows    uint64
}

type numbered struct {
	seq uint32
	row ladingdata.LadingBlock
}

// Rows runs every check but [CheckIndex] over decoded rows, of all the
// snapshots in them: entries are entry rows and blocks are block rows, as a
// store's decode hands them out. The order of the rows does not matter, and no
// store is asked.
func Rows(entries []*ladingmeta.MetaEntity, blocks []*ladingdata.DataEntity, opts Options) (rep Report) {
	snaps := map[snapKey]*snapRows{}
	at := func(id uint64, ts time.Time) *snapRows {
		k := keyOf(id, ts)
		s := snaps[k]
		if s == nil {
			s = &snapRows{mount: identifier.TaggedId(id), snap: ts.UTC(),
				entries: map[string][]ladingmeta.LadingEntry{}, blocks: map[string][]numbered{}}
			snaps[k] = s
		}
		return s
	}
	for _, ent := range entries {
		s := at(ent.ID, ent.Ts)
		s.rows++
		name := string(ent.NaturalKey)
		if name == ladingschema.RootKey && ent.LadingSnapshot.Has {
			s.commits = append(s.commits, ent.LadingSnapshot.Val)
		}
		if ent.LadingEntry.Has {
			s.entries[name] = append(s.entries[name], ent.LadingEntry.Val)
		}
	}
	for _, ent := range blocks {
		s := at(ent.ID, ent.Ts)
		s.rows++
		if !ent.LadingBlock.Has {
			continue
		}
		name, seq := splitKey(ent.NaturalKey)
		s.blocks[name] = append(s.blocks[name], numbered{seq: seq, row: ent.LadingBlock.Val})
	}

	found := map[CheckE][]Finding{}
	for _, s := range snaps {
		if len(s.commits) == 0 {
			rep.Unfinished = append(rep.Unfinished, Walk{Mount: s.mount, Snap: s.snap, Rows: s.rows})
			continue
		}
		rep.Snapshots++
		for _, rows := range s.entries {
			for _, e := range rows {
				rep.Entries++
				if e.Err != "" {
					rep.Unreadable++
				}
				if e.Content == "ref" {
					rep.Referenced++
				}
			}
		}
		for _, rows := range s.blocks {
			rep.Blocks += uint64(len(rows))
			for _, b := range rows {
				rep.StoredBytes += uint64(len(b.row.Data))
			}
		}
		s.check(func(c CheckE, name string, detail string) {
			found[c] = append(found[c], Finding{Check: c, Mount: s.mount, Snap: s.snap, Path: name, Detail: detail})
		})
	}

	slices.SortFunc(rep.Unfinished, func(a, b Walk) int {
		return cmp.Or(cmp.Compare(a.Mount, b.Mount), a.Snap.Compare(b.Snap))
	})
	for _, c := range AllChecks {
		if c == CheckIndex {
			continue
		}
		fs := found[c]
		slices.SortFunc(fs, func(a, b Finding) int {
			return cmp.Or(cmp.Compare(a.Mount, b.Mount), a.Snap.Compare(b.Snap), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Detail, b.Detail))
		})
		rep.Counts = append(rep.Counts, Count{Check: c, Findings: uint64(len(fs))})
		rep.Findings = append(rep.Findings, fs[:min(len(fs), opts.maxFindings())]...)
	}
	return
}

// splitKey takes a block's key apart, `path ‖ 0x00 ‖ be32(seq)`. A key too
// short for the suffix is all path.
func splitKey(key []byte) (name string, seq uint32) {
	const suffix = 5
	if len(key) < suffix {
		return string(key), 0
	}
	return string(key[:len(key)-suffix]), binary.BigEndian.Uint32(key[len(key)-4:])
}

// check is the rules of [checkSQL] in Go, over one committed snapshot.
func (inst *snapRows) check(report func(c CheckE, name string, detail string)) {
	var rows, sum uint64
	for name, es := range inst.entries {
		rows += uint64(len(es))
		if name != ladingschema.RootKey {
			for _, e := range es {
				sum += e.Size
			}
		}
		if len(es) > 1 {
			report(CheckDuplicate, name, fmt.Sprintf("%d entry rows", len(es)))
		}
		if name != ladingschema.RootKey && !slices.ContainsFunc(inst.entries[path.Dir(name)], func(e ladingmeta.LadingEntry) bool { return e.NodeKind == "dir" }) {
			report(CheckParent, name, "its directory has no directory entry")
		}
	}
	for _, c := range distinct(inst.commits, func(a, b ladingmeta.LadingSnapshot) bool { return a.Entries == b.Entries && a.Bytes == b.Bytes }) {
		if rows != c.Entries || sum != c.Bytes {
			report(CheckTotals, ladingschema.RootKey, fmt.Sprintf("the commit record counts %d entries and %d bytes; the rows are %d and %d", c.Entries, c.Bytes, rows, sum))
		}
	}

	for name, es := range inst.entries {
		for _, e := range distinct(es, func(a, b ladingmeta.LadingEntry) bool {
			return a.Content == b.Content && a.Blocks == b.Blocks && a.Size == b.Size && bytes.Equal(a.ContentHash, b.ContentHash)
		}) {
			if e.Content == "blocks" {
				inst.checkFile(name, e, report)
			}
		}
	}

	for name, bs := range inst.blocks {
		es := inst.entries[name]
		if !slices.ContainsFunc(es, func(e ladingmeta.LadingEntry) bool { return e.Content == "blocks" }) {
			report(CheckOrphan, name, fmt.Sprintf("%d block rows and no entry that stores content", len(bs)))
		}
		for _, b := range bs {
			if len(b.row.Hash) > 0 {
				if got := blake3.Sum256(b.row.Data); !bytes.Equal(got[:], b.row.Hash) {
					report(CheckBlockDigest, name, fmt.Sprintf("block %d is not the bytes its digest was taken of", b.seq))
				}
			}
		}
		if slices.ContainsFunc(es, func(e ladingmeta.LadingEntry) bool { return e.Text }) {
			if sorted, contiguous := inOrder(bs); contiguous {
				if bad := misnumbered(sorted); bad >= 0 {
					report(CheckLines, name, fmt.Sprintf("block %d is not cut or numbered by its lines", bad))
				}
			}
		}
	}
}

// checkFile holds one file's entry against its blocks: their number, size and
// ordinals, and, where those are right, the file's digest.
func (inst *snapRows) checkFile(name string, e ladingmeta.LadingEntry, report func(c CheckE, name string, detail string)) {
	sorted, contiguous := inOrder(inst.blocks[name])
	var size uint64
	for _, b := range sorted {
		size += uint64(len(b.row.Data))
	}
	if uint64(len(sorted)) != uint64(e.Blocks) || size != e.Size || (len(sorted) > 0 && !contiguous) {
		ordinals := ""
		if len(sorted) > 0 && !contiguous {
			ordinals = ", with ordinals missing or repeated"
		}
		report(CheckBlocks, name, fmt.Sprintf("the entry counts %d blocks and %d bytes; the rows are %d and %d%s", e.Blocks, e.Size, len(sorted), size, ordinals))
		return
	}
	if len(sorted) == 0 {
		return
	}
	h := blake3.New(32, nil)
	for _, b := range sorted {
		_, _ = h.Write(b.row.Data)
	}
	if !bytes.Equal(h.Sum(nil), e.ContentHash) {
		report(CheckFileDigest, name, "the blocks are not the bytes the file's digest was taken of")
	}
}

// inOrder is a file's blocks by ordinal, and whether those are 0, 1, 2 and so
// on.
func inOrder(bs []numbered) (sorted []numbered, contiguous bool) {
	sorted = slices.SortedStableFunc(slices.Values(bs), func(a, b numbered) int { return cmp.Compare(a.seq, b.seq) })
	for i, b := range sorted {
		if uint64(b.seq) != uint64(i) {
			return sorted, false
		}
	}
	return sorted, true
}

// misnumbered is the ordinal of the first block that does not start at the
// line its number says, or that ends inside a line without being the last; -1
// when there is none.
func misnumbered(sorted []numbered) int {
	line := uint64(1)
	for i, b := range sorted {
		if uint64(b.row.Line0) != line || (i < len(sorted)-1 && !bytes.HasSuffix(b.row.Data, []byte{'\n'})) {
			return i
		}
		line += uint64(bytes.Count(b.row.Data, []byte{'\n'}))
	}
	return -1
}

// distinct drops the repeats of a row inserted more than once, which
// [CheckDuplicate] reports, so the other checks speak of it once.
func distinct[T any](rows []T, same func(a, b T) bool) (out []T) {
	for _, r := range rows {
		if !slices.ContainsFunc(out, func(o T) bool { return same(o, r) }) {
			out = append(out, r)
		}
	}
	return
}
