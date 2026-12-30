package repo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/repo"
)

// unreadableStore fails the reads of envelopes while down.
type unreadableStore struct {
	*memStore
	down bool
}

func (inst *unreadableStore) GetEnvelope(ctx context.Context, h t.PatchHash) ([]byte, error) {
	if inst.down {
		return nil, errInjected
	}
	return inst.memStore.GetEnvelope(ctx, h)
}

// reopened is a repo opened from a snapshot, so that it has decoded none of
// its patches, with the one patch it holds.
func reopened(tt *testing.T) (r *repo.Repo, st *unreadableStore, h t.PatchHash) {
	tt.Helper()
	ctx := context.Background()
	st = &unreadableStore{memStore: newMemStore()}
	r, err := repo.Open(ctx, memOptions(tt, st))
	require.NoError(tt, err)
	h, _ = recordLine(tt, r, t.RootNodeID, "alpha")
	require.NoError(tt, r.Close(ctx))
	r, err = repo.Open(ctx, memOptions(tt, st))
	require.NoError(tt, err)
	tt.Cleanup(func() { _ = r.Close(ctx) })
	return
}

// TestRepo_ViewFailsWhenAPatchCannotBeRead: a view whose callback takes a
// failed read for an unknown patch fails, and works once the store answers.
func TestRepo_ViewFailsWhenAPatchCannotBeRead(tt *testing.T) {
	ctx := context.Background()
	r, st, h := reopened(tt)
	var ok bool
	look := func(v repo.ViewI) error {
		_, ok = v.PatchInfo(h)
		return nil
	}

	st.down = true
	require.ErrorIs(tt, r.View(ctx, look), errInjected)
	require.False(tt, ok)

	errOwn := errors.New("the callback's own error")
	err := r.View(ctx, func(v repo.ViewI) error { return errors.Join(look(v), errOwn) })
	require.ErrorIs(tt, err, errOwn)
	require.ErrorIs(tt, err, errInjected, "the callback's error does not hide the cause")

	st.down = false
	require.NoError(tt, r.View(ctx, look))
	require.True(tt, ok)
}

// TestRepo_ViewTellsAnUnknownPatchFromAMissingOne: asking for a patch the
// repo does not hold is no error; an applied patch without its envelope is a
// corrupt store.
func TestRepo_ViewTellsAnUnknownPatchFromAMissingOne(tt *testing.T) {
	ctx := context.Background()
	r, st, h := reopened(tt)
	var ok bool
	require.NoError(tt, r.View(ctx, func(v repo.ViewI) error {
		_, ok = v.PatchInfo(t.PatchHash{0xee})
		return nil
	}))
	require.False(tt, ok)

	delete(st.env, h)
	require.ErrorIs(tt, r.View(ctx, func(v repo.ViewI) error {
		_, _ = v.PatchInfo(h)
		return nil
	}), repo.ErrCorruptStore)
}
