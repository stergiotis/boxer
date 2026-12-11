package ladingadapter

import (
	"path"
	"sort"

	"github.com/stergiotis/boxer/public/fs/lading/ladingdata"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// held is a snapshot read whole: once done, every entry is in the view's
// caches and every stored block is here, so a name the caches do not hold
// does not exist and a block that is not here was not stored.
type held struct {
	done bool
	// content is whether the stored blocks are held with the entries. A
	// view bound to no block store holds the entries alone, and reading
	// from it says so.
	content bool
	blocks  map[string]map[uint32][]byte
}

// blockRange is one file's held blocks in an ordinal range, keyed by ordinal.
func (inst *held) blockRange(name string, first, last uint32) (out map[uint32][]byte) {
	out = map[uint32][]byte{}
	for seq, data := range inst.blocks[name] {
		if seq >= first && seq <= last {
			out[seq] = data
		}
	}
	return
}

// Preload reads the whole snapshot — every entry, then every stored block —
// in a fixed number of queries, after which Open, Stat, ReadDir, ReadFile,
// Glob and Sub ask the store nothing. [FS.MatchPaths] still runs its one
// query: the pattern is matched there. [OpenRows] is the same view over rows
// the caller already has, with no store at all.
//
// It is for a snapshot that is read in full and fits in memory, where a query
// per path costs more than the bytes do: a store with no server behind it, a
// report read with its results. maxBytes, unless zero, is the most stored
// content it will hold; a snapshot over it is refused and the view is left as
// it was, reading on demand.
//
// Content the policy left referenced is not stored and is not fetched here.
func (inst *FS) Preload(maxBytes uint64) (err error) {
	if inst.held.done {
		return nil
	}
	rows, err := inst.scan("1", 0)
	if err != nil {
		return
	}
	dirs, stored := listing(rows)
	if maxBytes > 0 && stored > maxBytes {
		err = eb.Build().Uint64("stored", stored).Uint64("max", maxBytes).
			Errorf("the snapshot stores more content than the caller will hold")
		return
	}

	blocks := map[string]map[uint32][]byte{}
	if inst.st.Data != nil && stored > 0 {
		for ent, serr := range inst.st.Data.ScanLadingBlock(inst.ctx, recordstore.ScanOpts{ExtraPredicate: inst.pinned()}) {
			if serr != nil {
				return serr
			}
			keepBlock(blocks, ent)
		}
	}

	inst.hold(rows, dirs, blocks, inst.st.Data != nil)
	return
}

// keepBlock files one block row under its file and ordinal. A row that
// carries no block, or whose key is no block key, is passed over.
func keepBlock(blocks map[string]map[uint32][]byte, ent *ladingdata.DataEntity) {
	if !ent.LadingBlock.Has {
		return
	}
	name, seq, ok := splitBlockKey(ent.NaturalKey)
	if !ok {
		return
	}
	if blocks[name] == nil {
		blocks[name] = map[uint32][]byte{}
	}
	blocks[name][seq] = ent.LadingBlock.Val.Data
}

// listing is what a snapshot's entry rows say of its directories: every
// directory's children by the directory's path, sorted by path, and how many
// bytes of content the snapshot stores. It asks no store.
//
// A directory with no child is listed with none, so a view that holds the
// snapshot answers its ReadDir without asking. The root row is a directory
// and no directory's child. A child is listed under its path's parent
// whether or not that parent has a row of its own.
func listing(rows []*entry) (dirs map[string][]*entry, stored uint64) {
	dirs = map[string][]*entry{}
	for _, r := range rows {
		if modeOf(r).IsDir() {
			if _, seen := dirs[r.name]; !seen {
				dirs[r.name] = nil
			}
		}
		if r.name == ladingschema.RootKey {
			continue
		}
		parent := path.Dir(r.name)
		dirs[parent] = append(dirs[parent], r)
		if r.row.Content == contentBlocks {
			stored += r.row.Size
		}
	}
	for _, kids := range dirs {
		sort.Slice(kids, func(i, j int) bool { return kids[i].name < kids[j].name })
	}
	return
}

// hold makes the view one that holds its snapshot: rows are every entry,
// dirs their [listing] and, where content is set, blocks every stored block
// by file and ordinal. Afterwards a name the caches do not hold does not
// exist.
func (inst *FS) hold(rows []*entry, dirs map[string][]*entry, blocks map[string]map[uint32][]byte, content bool) {
	for _, r := range rows {
		inst.entries[r.name] = r
	}
	for dir, kids := range dirs {
		inst.dirs[dir] = kids
	}
	inst.held.blocks = blocks
	inst.held.content = content
	inst.held.done = true
}
