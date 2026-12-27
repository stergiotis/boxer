package agentrun

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/agentrunstore"
)

// A sub-run's parent link (ADR-0412 §SD2) is part of its seed; a run
// without one seeds exactly as it did before the link existed, so the
// chains of journals written before verify unchanged.
func TestTheParentLinkIsInTheSeedAndARunWithoutOneSeedsAsBefore(t *testing.T) {
	plain := Run{Id: 77, Cell: "cell", Conversation: "c1", OwnerApp: "chat", Coordinator: "w1", Created: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	item, err := runSeedItem(plain)
	require.NoError(t, err)
	// The retired v4 (BLAKE3) seed of this run computed before the link was added.
	v4Seed := agentrunstore.ChainSchemeV4.ChainDigest("", item)
	assert.Equal(t, "39c51dc76fcd67833647f0463b6ea051aab9adbb82db7ed4f9bd95578bca26c8", v4Seed)
	v4Run := plain
	v4Run.Digest = v4Seed
	assert.NoError(t, checkRunSeed(v4Run), "a historical v4 run seed verifies through ChainLineage")

	seed, err := RunDigestSeed(plain)
	require.NoError(t, err)
	assert.Equal(t, "8ec5e118ce9b18f75ffdce68e3d787c0443c52d42b9c192d0a1b4bfa38fbf565", seed)
	child := plain
	child.ParentRun, child.ParentKey = 5, "t1/0/c3"
	childSeed, err := RunDigestSeed(child)
	require.NoError(t, err)
	assert.NotEqual(t, seed, childSeed)
	moved := child
	moved.ParentKey = "t1/0/c4"
	movedSeed, _ := RunDigestSeed(moved)
	assert.NotEqual(t, childSeed, movedSeed, "moving the link changes the seed, so a chain over the old one fails")

	ctx := context.Background()
	st := NewMemStore()
	w, err := Open(ctx, st, Run{Conversation: "c1/sub", OwnerApp: "chat", Coordinator: "w1", ParentRun: 5, ParentKey: "t1/0/c3"})
	require.NoError(t, err)
	_, err = w.Append(ctx, Entry{Kind: KindBrief, Key: "b", Body: "count", Turn: "t1"})
	require.NoError(t, err)
	got, found, err := st.GetRun(ctx, w.Run().Id)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, uint64(5), got.ParentRun)
	assert.Equal(t, "t1/0/c3", got.ParentKey)
	rows, err := st.Entries(ctx, got.Id, 0)
	require.NoError(t, err)
	_, err = VerifyRun(got, rows)
	require.NoError(t, err, "a sub-run's chain verifies over its seed")
	got.ParentKey = "elsewhere"
	assert.Error(t, checkRunSeed(got), "a link changed after the fact no longer matches the seed")
}
