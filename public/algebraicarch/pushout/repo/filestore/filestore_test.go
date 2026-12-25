// filestore validated by the storage conformance suite, plus
// filestore-specific crash artifacts (torn tail) and a broken-store
// smoke proving the suite bites.
package filestore

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/repo"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/repo/storagetest"
)

func TestConformance(tt *testing.T) {
	storagetest.Run(tt, func(location string) (repo.StorageI, error) {
		return Open(location)
	})
}

// A last line without its newline was never acknowledged. Open cuts off a part
// of a hash and completes a whole one, so the next append starts a new line.
func TestOpen_RepairsATornTail(tt *testing.T) {
	ctx := context.Background()
	first, torn, next := t.PatchHash{1}, t.PatchHash{2}, t.PatchHash{3}
	tornHex := hex.EncodeToString(torn[:])
	for _, tc := range []struct {
		name string
		tail string
		want []t.PatchHash
	}{
		{"part of a hash", tornHex[:12], []t.PatchHash{first, next}},
		{"all but one digit", tornHex[:63], []t.PatchHash{first, next}},
		{"a whole hash", tornHex, []t.PatchHash{first, torn, next}},
	} {
		tt.Run(tc.name, func(tt *testing.T) {
			dir := tt.TempDir()
			log := hex.EncodeToString(first[:]) + "\n" + tc.tail
			require.NoError(tt, os.WriteFile(filepath.Join(dir, "applied.txt"), []byte(log), 0o644))
			st, err := Open(dir)
			require.NoError(tt, err)
			require.NoError(tt, st.AppendApplied(ctx, next))
			require.NoError(tt, st.Close())
			st, err = Open(dir)
			require.NoError(tt, err)
			defer func() { _ = st.Close() }()
			hs, err := st.LoadApplied(ctx)
			require.NoError(tt, err)
			require.Equal(tt, tc.want, hs)
		})
	}
}

// A malformed line that has its newline is corruption, not a torn tail.
func TestLoadApplied_MalformedLine(tt *testing.T) {
	dir := tt.TempDir()
	require.NoError(tt, os.WriteFile(filepath.Join(dir, "applied.txt"), []byte("garbage\n"), 0o644))
	st, err := Open(dir)
	require.NoError(tt, err)
	defer func() { _ = st.Close() }()
	_, err = st.LoadApplied(context.Background())
	require.Error(tt, err)
}

// An append that reached the file but could not be made durable may or may
// not be in the log. The store says so and refuses to write the log again: a
// retry would list the patch twice.
func TestAppendApplied_FailedSyncLatches(tt *testing.T) {
	ctx := context.Background()
	dir := tt.TempDir()
	st, err := Open(dir)
	require.NoError(tt, err)
	h := t.PatchHash{1}
	disk := errors.New("input/output error")
	st.syncLog = func(*os.File) error { return disk }
	err = st.AppendApplied(ctx, h)
	require.ErrorIs(tt, err, disk)

	st.syncLog = (*os.File).Sync
	require.ErrorIs(tt, st.AppendApplied(ctx, h), repo.ErrReopen)
	require.ErrorIs(tt, st.AppendAppliedBatch(ctx, []t.PatchHash{h}), repo.ErrReopen)
	require.ErrorIs(tt, st.ReplaceApplied(ctx, nil), repo.ErrReopen)
	require.NoError(tt, st.Close())

	st, err = Open(dir)
	require.NoError(tt, err)
	defer func() { _ = st.Close() }()
	hs, err := st.LoadApplied(ctx)
	require.NoError(tt, err)
	require.Equal(tt, []t.PatchHash{h}, hs)
	require.NoError(tt, st.AppendApplied(ctx, t.PatchHash{2}))
}

// A store opens under a parent directory the process may not list.
func TestOpen_UnderAnUnlistableParent(tt *testing.T) {
	parent := filepath.Join(tt.TempDir(), "parent")
	require.NoError(tt, os.Mkdir(parent, 0o700))
	require.NoError(tt, os.Chmod(parent, 0o300))
	defer func() { _ = os.Chmod(parent, 0o700) }()
	st, err := Open(filepath.Join(parent, "store"))
	require.NoError(tt, err)
	require.NoError(tt, st.Close())
}

// A shard directory whose creation could not be made durable is taken back, so
// that a retry makes it durable instead of finding it there.
func TestPutEnvelope_UnsyncedShardDirIsRemoved(tt *testing.T) {
	if os.Geteuid() == 0 {
		tt.Skip("root may list any directory")
	}
	ctx := context.Background()
	st, err := Open(tt.TempDir())
	require.NoError(tt, err)
	defer func() { _ = st.Close() }()
	h, changes := t.PatchHash{1}, filepath.Join(st.root, "changes")
	require.NoError(tt, os.Chmod(changes, 0o300)) // no sync without listing
	perr := st.PutEnvelope(ctx, h, []byte("x"))
	require.NoError(tt, os.Chmod(changes, 0o700))
	require.Error(tt, perr)
	require.NoDirExists(tt, filepath.Dir(st.envelopePath(h)))
	require.NoError(tt, st.PutEnvelope(ctx, h, []byte("x")))
}

// An applied count whose byte length overflows is corruption, not a panic.
func TestLoadSnapshot_CountPastTheEnd(tt *testing.T) {
	st, err := Open(tt.TempDir())
	require.NoError(tt, err)
	defer func() { _ = st.Close() }()
	for _, n := range []uint64{1, 1 << 59, math.MaxUint64} {
		require.NoError(tt, os.WriteFile(st.snapshotPath(), binary.AppendUvarint([]byte(snapshotMagic), n), 0o644))
		_, _, err = st.LoadSnapshot(context.Background())
		require.ErrorContains(tt, err, "truncated", "count %d", n)
	}
}

// forgetfulStore drops everything on Close — the conformance suite must
// catch it in CheckReopenDurability.
type forgetfulStore struct {
	repo.StorageI
	dir string
}

func TestSuiteBites_ForgetfulStore(tt *testing.T) {
	open := func(location string) (repo.StorageI, error) {
		// "Forgets" by opening a fresh throwaway dir each time while
		// pretending it is the same location.
		inner, err := Open(tt.TempDir())
		if err != nil {
			return nil, err
		}
		return &forgetfulStore{StorageI: inner, dir: location}, nil
	}
	if err := storagetest.CheckReopenDurability(context.Background(), open, tt.TempDir()); err == nil {
		tt.Fatal("conformance suite failed to detect a non-durable store")
	}
}

func TestStore_EmptyAppendBatchRefusedWhenPoisoned(tt *testing.T) {
	ctx := context.Background()
	st, err := Open(tt.TempDir())
	if err != nil {
		tt.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	st.syncLog = func(*os.File) error { return errors.New("synthetic sync failure") }
	if err := st.AppendApplied(ctx, t.PatchHash{1}); err == nil {
		tt.Fatal("expected sync failure")
	}
	if err := st.AppendAppliedBatch(ctx, nil); !errors.Is(err, repo.ErrReopen) {
		tt.Fatalf("empty AppendAppliedBatch on poisoned store: got %v, want repo.ErrReopen", err)
	}
}
