package ladingadapter_test

import (
	"io"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stergiotis/boxer/public/fs/lading"
	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdata"
	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// counted opens a view of the harness's snapshot whose queries are counted.
func (inst *harness) counted(t *testing.T) (*ladingadapter.FS, *countingExec) {
	t.Helper()
	c := &countingExec{ExecutorI: inst.exec}
	st := lading.Stores{
		Meta: ladingmeta.NewMetaStore(c, nil, ladingmeta.MetaStoreConfig{}),
		Data: ladingdata.NewDataStore(c, nil, ladingdata.DataStoreConfig{}),
	}
	t.Cleanup(func() { st.Meta.Close(); st.Data.Close() })
	fsys, err := ladingadapter.Open(st, testMount, inst.res.Snap)
	require.NoError(t, err)
	return fsys, c
}

// TestAPreloadedViewAsksTheStoreNothing. Counted rather than reasoned about:
// a view that kept querying would return exactly the same bytes. What it
// counts is the property a store without a server needs, where a query is a
// process.
func TestAPreloadedViewAsksTheStoreNothing(t *testing.T) {
	h := seed(t)
	fsys, c := h.counted(t)
	require.NoError(t, fsys.Preload(0))
	assert.LessOrEqual(t, c.meta, 2, "the commit record and every entry")
	assert.Equal(t, 1, c.data, "every block, once")
	meta, data := c.meta, c.data

	for name, f := range h.src {
		if f.Mode&(fs.ModeDir|fs.ModeSymlink) != 0 || name == "big.bin" {
			continue
		}
		got, err := fs.ReadFile(fsys, name)
		require.NoError(t, err, name)
		assert.Equal(t, f.Data, got, name)
	}
	// A ranged read of a file cut at fixed offsets, and one through a link.
	f, err := fsys.Open("linkdir/d.bin")
	require.NoError(t, err)
	part := make([]byte, 100)
	_, err = f.(io.ReaderAt).ReadAt(part, 150)
	require.NoError(t, err)
	assert.Equal(t, h.src["a/c/d.bin"].Data[150:250], part)
	require.NoError(t, f.Close())

	entries, err := fs.ReadDir(fsys, "a/c")
	require.NoError(t, err)
	assert.Len(t, entries, 2)
	empty, err := fs.ReadDir(fsys, "empty")
	require.NoError(t, err)
	assert.Empty(t, empty)
	names, err := fs.Glob(fsys, "a/*/*")
	require.NoError(t, err)
	assert.Equal(t, []string{"a/c/d.bin", "a/c/tiny"}, names)
	sub, err := fs.Sub(fsys, "a")
	require.NoError(t, err)
	_, err = fs.Stat(sub, "c/tiny")
	require.NoError(t, err)
	_, err = fs.Stat(fsys, "a/absent")
	assert.ErrorIs(t, err, fs.ErrNotExist)
	_, err = fs.ReadDir(fsys, "absent")
	assert.ErrorIs(t, err, fs.ErrNotExist)
	_, err = fs.ReadFile(fsys, "big.bin")
	assert.ErrorIs(t, err, ladingadapter.ErrReferenced, "referenced content is not stored, held or fetched")

	assert.Equal(t, meta, c.meta, "no entry query after the preload")
	assert.Equal(t, data, c.data, "no block query after the preload")

	require.NoError(t, fsys.Preload(0))
	assert.Equal(t, meta, c.meta, "a second preload reads nothing")
}

// TestAPreloadedViewConforms: holding the snapshot changes where the answers
// come from and nothing about them.
func TestAPreloadedViewConforms(t *testing.T) {
	src := readableSource()
	h := seedFrom(t, src)
	fsys := h.open(t)
	require.NoError(t, fsys.Preload(0))
	expected := make([]string, 0, len(src))
	for name := range src {
		expected = append(expected, name)
	}
	require.NoError(t, fstest.TestFS(fsys, expected...))
}

// TestPreloadRefusesMoreThanItMayHold: over the bound nothing is held, and
// the view goes on reading on demand.
func TestPreloadRefusesMoreThanItMayHold(t *testing.T) {
	h := seed(t)
	fsys, c := h.counted(t)
	require.Error(t, fsys.Preload(16))
	assert.Zero(t, c.data, "the blocks are not fetched to find out")

	got, err := fs.ReadFile(fsys, "top.md")
	require.NoError(t, err)
	assert.Equal(t, h.src["top.md"].Data, got)
	assert.Equal(t, 1, c.data, "read on demand")
}

func TestPreloadOfAPartialWalkIsNotAView(t *testing.T) {
	h := seed(t)
	fsys, err := ladingadapter.Open(h.stores, testMount, h.res.Snap.Add(1))
	require.NoError(t, err)
	assert.ErrorIs(t, fsys.Preload(0), fs.ErrNotExist)
}
