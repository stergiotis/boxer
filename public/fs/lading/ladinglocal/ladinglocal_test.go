package ladinglocal_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"testing/fstest"

	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladinglocal"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testMount identifier.TaggedId = 0xF5F5_0198_0008_0001

func open(t *testing.T, dir string) *ladinglocal.Store {
	t.Helper()
	st, err := ladinglocal.Open(context.Background(), dir, ladingschema.ProfileFleet)
	if errors.Is(err, ladinglocal.ErrUnavailable) {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	require.NoError(t, err)
	return st
}

// TestAStoreOutlivesItsHandle: what one handle wrote, a second handle on the
// same directory lists — the directory is the store, not the process.
func TestAStoreOutlivesItsHandle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	first := open(t, dir)
	src := fstest.MapFS{"a.txt": {Data: []byte("a\n"), Mode: 0o644}}
	res, err := ladingingest.Snapshot(ctx, src, testMount, ladingingest.DefaultPolicy(), first.Stores())
	require.NoError(t, err)
	require.NoError(t, first.Close())

	second := open(t, dir)
	defer func() { require.NoError(t, second.Close()) }()
	snaps, err := ladingadapter.SnapshotsIn(ctx, second.Exec(), second.Layout(), testMount)
	require.NoError(t, err)
	require.Len(t, snaps, 1)
	assert.True(t, snaps[0].Snap.Equal(res.Snap))
}

func TestAScratchStoreTakesItsDirectoryWithIt(t *testing.T) {
	st, err := ladinglocal.OpenScratch(context.Background(), ladingschema.ProfileFleet)
	if errors.Is(err, ladinglocal.ErrUnavailable) {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	require.NoError(t, err)
	dir := st.Dir()
	_, err = os.Stat(dir)
	require.NoError(t, err)
	require.NoError(t, st.Close())
	_, err = os.Stat(dir)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestOpenNeedsADirectory(t *testing.T) {
	_, err := ladinglocal.Open(context.Background(), "", ladingschema.ProfileFleet)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ladinglocal.ErrUnavailable)
}
