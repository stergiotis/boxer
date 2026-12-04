package ladingadapter

import (
	"path"
	"sort"

	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// held is a snapshot read whole: once done, every entry is in the view's
// caches and every stored block is here, so a name the caches do not hold
// does not exist and a block that is not here was not stored.
type held struct {
	done   bool
	blocks map[string]map[uint32][]byte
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
// query: the pattern is matched there.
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
	var stored uint64
	dirs := map[string][]*entry{}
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
			if !ent.LadingBlock.Has {
				continue
			}
			name, seq, ok := splitBlockKey(ent.NaturalKey)
			if !ok {
				continue
			}
			if blocks[name] == nil {
				blocks[name] = map[uint32][]byte{}
			}
			blocks[name][seq] = ent.LadingBlock.Val.Data
		}
	}

	for _, r := range rows {
		inst.entries[r.name] = r
	}
	for dir, kids := range dirs {
		sort.Slice(kids, func(i, j int) bool { return kids[i].name < kids[j].name })
		inst.dirs[dir] = kids
	}
	inst.held.blocks = blocks
	inst.held.done = true
	return
}
