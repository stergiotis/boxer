package ladingadapter

import (
	"errors"
	"io/fs"
	"testing"
	"time"

	"github.com/stergiotis/boxer/public/fs/lading/ladingdata"
	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	rowsMount  identifier.TaggedId = 0xF5F5_0198_0003_0002
	otherMount identifier.TaggedId = 0xF5F5_0198_0003_0003
)

var rowsSnap = time.Unix(1_700_000_000, 5).UTC()

// given is a snapshot as rows in the stores' own types, the way a decode
// hands them out: [rows] under one mount and instant, the root row with its
// commit record, and the blocks of doc/a.md in two rows. doc/b.arrow
// declares a block the rows do not hold.
func given(mount identifier.TaggedId, snap time.Time) (entries []*ladingmeta.MetaEntity, blocks []*ladingdata.DataEntity) {
	for _, r := range rows() {
		ent := &ladingmeta.MetaEntity{
			ID: mount.Value(), Ts: snap,
			MetaEnvelope: ladingmeta.MetaEnvelope{NaturalKey: []byte(r.name)},
			LadingEntry:  option.Some(r.row),
		}
		switch r.name {
		case ".":
			ent.LadingSnapshot = option.Some(ladingmeta.LadingSnapshot{})
		case "doc/a.md":
			ent.LadingEntry.Val.Blocks = 2
		case "doc/b.arrow":
			ent.LadingEntry.Val.Blocks = 1
		}
		entries = append(entries, ent)
	}
	for seq, data := range []string{"hel", "lo"} {
		blocks = append(blocks, &ladingdata.DataEntity{
			ID: mount.Value(), Ts: snap,
			DataEnvelope: ladingdata.DataEnvelope{NaturalKey: []byte(blockKey("doc/a.md", uint32(seq)))},
			LadingBlock:  option.Some(ladingdata.LadingBlock{Data: []byte(data)}),
		})
	}
	return
}

// TestRowsAreASnapshotWithNoStore: the rows a decode hands out read as the
// tree they are of. The view has no store, so a question put to one would
// not return.
func TestRowsAreASnapshotWithNoStore(t *testing.T) {
	entries, blocks := given(rowsMount, rowsSnap)
	fsys, err := OpenRows(rowsMount, rowsSnap.In(time.FixedZone("elsewhere", 3600)), entries, blocks)
	require.NoError(t, err)
	assert.Equal(t, rowsMount, fsys.Mount())
	assert.True(t, rowsSnap.Equal(fsys.Snap()))

	got, err := fsys.ReadFile("doc/a.md")
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got))
	listed, err := fsys.ReadDir(".")
	require.NoError(t, err)
	assert.Len(t, listed, 3)
	_, err = fsys.Stat("doc/missing.md")
	assert.ErrorIs(t, err, fs.ErrNotExist)
	_, err = fsys.ReadFile("big.bin")
	assert.ErrorIs(t, err, ErrReferenced)
	_, err = fsys.ReadFile("doc/b.arrow")
	assert.Error(t, err, "a file whose blocks the rows do not hold is not read as an empty one")

	require.NoError(t, fsys.Preload(0), "there is nothing left to read")
	_, _, err = fsys.MatchPaths(".", "md$", false, 0)
	assert.ErrorIs(t, err, errors.ErrUnsupported, "a consumer's cue to walk")
}

// TestRowsOfOtherSnapshotsArePassedOver is the pin: what a store's view gets
// from the predicate every query carries.
func TestRowsOfOtherSnapshotsArePassedOver(t *testing.T) {
	entries, blocks := given(rowsMount, rowsSnap)
	later := rowsSnap.Add(time.Second)
	for _, other := range []struct {
		mount identifier.TaggedId
		snap  time.Time
	}{{otherMount, rowsSnap}, {rowsMount, later}} {
		e, b := given(other.mount, other.snap)
		for _, ent := range e {
			if string(ent.NaturalKey) == "doc/a.md" {
				ent.NaturalKey = []byte("doc/theirs.md")
			}
		}
		b[0].LadingBlock.Val.Data = []byte("XXX")
		entries, blocks = append(entries, e...), append(blocks, b...)
	}

	fsys, err := OpenRows(rowsMount, rowsSnap, entries, blocks)
	require.NoError(t, err)
	got, err := fsys.ReadFile("doc/a.md")
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got), "another snapshot's block under the same key is not this one's")
	_, err = fsys.Stat("doc/theirs.md")
	assert.ErrorIs(t, err, fs.ErrNotExist)

	theirs, err := OpenRows(rowsMount, later, entries, blocks)
	require.NoError(t, err)
	_, err = theirs.Stat("doc/theirs.md")
	assert.NoError(t, err)
}

// TestRowsWithoutACommitRecordAreNoSnapshot is the commit rule (ADR-0198
// §SD6), which a store's view asks its first query.
func TestRowsWithoutACommitRecordAreNoSnapshot(t *testing.T) {
	entries, blocks := given(rowsMount, rowsSnap)
	for _, ent := range entries {
		ent.LadingSnapshot = option.None[ladingmeta.LadingSnapshot]()
	}
	_, err := OpenRows(rowsMount, rowsSnap, entries, blocks)
	assert.ErrorIs(t, err, fs.ErrNotExist, "a root row that commits nothing")

	entries, blocks = given(rowsMount, rowsSnap)
	_, err = OpenRows(rowsMount, rowsSnap.Add(time.Nanosecond), entries, blocks)
	assert.ErrorIs(t, err, fs.ErrNotExist, "an instant no walk committed")
	_, err = OpenRows(rowsMount, rowsSnap, nil, nil)
	assert.ErrorIs(t, err, fs.ErrNotExist)
	_, err = OpenRows(0, rowsSnap, entries, blocks)
	assert.Error(t, err, "a mount id that is none")
}

// TestRowsAStoreWouldRefuseAreRefused is the path constraint, which a store
// checks at insert.
func TestRowsAStoreWouldRefuseAreRefused(t *testing.T) {
	for _, bad := range []string{"doc/../a.md", "/doc/a.md", "doc//a.md", ""} {
		entries, blocks := given(rowsMount, rowsSnap)
		entries[0].NaturalKey = []byte(bad)
		_, err := OpenRows(rowsMount, rowsSnap, entries, blocks)
		assert.Error(t, err, "%q", bad)
		assert.NotErrorIs(t, err, fs.ErrNotExist, "%q", bad)
	}
}

// TestAPathNamedTwiceIsItsLaterRow: a store keeps one row of a key; rows
// from a file may hold two.
func TestAPathNamedTwiceIsItsLaterRow(t *testing.T) {
	entries, blocks := given(rowsMount, rowsSnap)
	again, more := given(rowsMount, rowsSnap)
	for _, ent := range again {
		if string(ent.NaturalKey) == "big.bin" {
			ent.LadingEntry.Val.Size = 2000
		}
	}
	more[1].LadingBlock.Val.Data = []byte("p!")
	fsys, err := OpenRows(rowsMount, rowsSnap, append(entries, again...), append(blocks, more...))
	require.NoError(t, err)

	info, err := fsys.Stat("big.bin")
	require.NoError(t, err)
	assert.Equal(t, int64(2000), info.Size())
	listed, err := fsys.ReadDir(".")
	require.NoError(t, err)
	assert.Len(t, listed, 3, "a path is listed once")
	got, err := fsys.ReadFile("doc/a.md")
	require.NoError(t, err)
	assert.Equal(t, "help!", string(got))
}
