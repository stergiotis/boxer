package ladingadapter

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func row(name string, mode fs.FileMode, content string, size uint64) *entry {
	return &entry{name: name, row: ladingmeta.LadingEntry{Content: content, Mode: uint32(mode), Size: size}}
}

// rows is a snapshot's entry rows in no order: a root, a directory with two
// files, an empty directory, a file at the root whose content is referenced,
// and a file whose parent has no row of its own.
func rows() []*entry {
	return []*entry{
		row("doc/b.arrow", 0o644, contentBlocks, 7),
		row("big.bin", 0o644, contentRef, 1000),
		row(".", fs.ModeDir|0o755, contentNone, 0),
		row("empty", fs.ModeDir|0o755, contentNone, 0),
		row("doc", fs.ModeDir|0o755, contentNone, 0),
		row("doc/a.md", 0o644, contentBlocks, 5),
		row("orphans/c.txt", 0o644, contentBlocks, 3),
	}
}

func names(kids []*entry) (out []string) {
	out = []string{}
	for _, k := range kids {
		out = append(out, k.name)
	}
	return
}

// TestListingIsTheRowsByDirectory: the rule a held view lists by, with no
// store to ask.
func TestListingIsTheRowsByDirectory(t *testing.T) {
	dirs, stored := listing(rows())

	assert.Equal(t, uint64(15), stored, "stored content alone is counted, not what is referenced")
	assert.Equal(t, []string{"big.bin", "doc", "empty"}, names(dirs["."]), "the root lists its children by path and is no one's child")
	assert.Equal(t, []string{"doc/a.md", "doc/b.arrow"}, names(dirs["doc"]))
	kids, listed := dirs["empty"]
	assert.True(t, listed, "a directory with no child is listed")
	assert.Empty(t, kids)
	assert.Equal(t, []string{"orphans/c.txt"}, names(dirs["orphans"]), "a child is listed under its path's parent")
	assert.Len(t, dirs, 4)

	none, stored := listing(nil)
	assert.Empty(t, none)
	assert.Zero(t, stored)
}

// TestAHeldViewStatsAndListsWithNoStore: once a view holds its snapshot, its
// names and directories are answered from what it holds. The view here has
// no store at all, so a question put to one would not return.
func TestAHeldViewStatsAndListsWithNoStore(t *testing.T) {
	all := rows()
	dirs, _ := listing(all)
	fsys := &FS{
		snap: time.Unix(1_700_000_000, 0).UTC(), ctx: context.Background(),
		entries: map[string]*entry{}, dirs: map[string][]*entry{},
		complete: &completeness{}, held: &held{},
	}
	fsys.hold(all, dirs, nil)

	info, err := fsys.Stat("doc/a.md")
	require.NoError(t, err)
	assert.Equal(t, int64(5), info.Size())

	listed, err := fsys.ReadDir(".")
	require.NoError(t, err)
	got := []string{}
	for _, d := range listed {
		got = append(got, d.Name())
	}
	assert.Equal(t, []string{"big.bin", "doc", "empty"}, got)

	listed, err = fsys.ReadDir("empty")
	require.NoError(t, err)
	assert.Empty(t, listed)

	_, err = fsys.Stat("doc/missing.md")
	assert.ErrorIs(t, err, fs.ErrNotExist, "a name the view does not hold does not exist")

	sub, err := fsys.Sub("doc")
	require.NoError(t, err)
	matches, err := fs.Glob(sub, "*.arrow")
	require.NoError(t, err)
	assert.Equal(t, []string{"b.arrow"}, matches)
}
