package repo_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/envelope"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/exchange"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/exchange/inproc"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/patch"
	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/repo"
)

// frameOf is a patch as another repo would ship it.
func frameOf(tt *testing.T, producer string, deps []t.PatchHash, changes []patch.Change) (framed []byte, h t.PatchHash) {
	tt.Helper()
	reg, err := envelope.NewRegistry(envelope.CBORV1{})
	require.NoError(tt, err)
	p := patch.NewPatch(producer, "", deps, changes)
	framed, err = reg.Encode(envelope.CBORV1Name, envelope.EnvelopeV1{Patch: p, Producer: producer, Timestamp: time.Unix(1, 0)})
	require.NoError(tt, err)
	return framed, p.Hash
}

// orphanChange is ill-formed: a node with nothing above it.
func orphanChange() []patch.Change {
	return []patch.Change{{Kind: patch.ChangeKindNewNode, NodeID: t.NodeID{Patch: t.PlaceholderHash}, Content: []byte("orphan\n")}}
}

// TestRepo_IllFormedPatchIsRefused: no verb takes an ill-formed patch; in a
// batch it fails the batch and nothing is written.
func TestRepo_IllFormedPatchIsRefused(tt *testing.T) {
	ctx := context.Background()
	r := openTest(tt, tt.TempDir())

	_, err := r.Record(ctx, "a", "", orphanChange())
	require.ErrorIs(tt, err, patch.ErrIllFormed)
	bad, _ := frameOf(tt, "peer", nil, orphanChange())
	_, applied, err := r.ApplyEnvelope(ctx, bad)
	require.ErrorIs(tt, err, patch.ErrIllFormed)
	require.False(tt, applied)

	good, hGood := frameOf(tt, "peer", nil, []patch.Change{{
		Kind: patch.ChangeKindNewNode, NodeID: t.NodeID{Patch: t.PlaceholderHash}, Content: []byte("good\n"), UpContext: []t.NodeID{t.RootNodeID},
	}})
	_, err = r.ApplyEnvelopes(ctx, [][]byte{good, bad})
	require.ErrorIs(tt, err, patch.ErrIllFormed)
	_, err = r.EncodedEnvelope(ctx, hGood)
	require.ErrorIs(tt, err, repo.ErrEnvelopeNotFound)
	hs, err := r.Applied(ctx)
	require.NoError(tt, err)
	require.Empty(tt, hs)
}

// TestRepo_StoredIllFormedPatchStays: a store that holds an ill-formed patch
// from before it was refused still opens, and a patch that deletes the node
// restores the order. A peer that lacks the patch takes nothing from the repo
// and gets the reason.
func TestRepo_StoredIllFormedPatchStays(tt *testing.T) {
	ctx := context.Background()
	st := newMemStore()
	bad, hBad := frameOf(tt, "old", nil, orphanChange())
	require.NoError(tt, st.PutEnvelope(ctx, hBad, bad))
	require.NoError(tt, st.AppendApplied(ctx, hBad))
	old, err := repo.Open(ctx, memOptions(tt, st))
	require.NoError(tt, err)
	isLinear := func() (linear bool) {
		require.NoError(tt, old.View(ctx, func(v repo.ViewI) error { linear = v.LinearOrder() != nil; return nil }))
		return
	}
	require.False(tt, isLinear())
	recordDelete(tt, old, t.NodeID{Patch: hBad})
	require.True(tt, isLinear())

	fresh := openTest(tt, tt.TempDir())
	_, err = exchange.Pull(ctx, fresh, inproc.New(old))
	require.ErrorIs(tt, err, patch.ErrIllFormed)
}

// TestRepo_NodeDeletedTwiceIsUndone: a patch that deletes one node twice can
// be unrecorded, and a commit of it that fails changes nothing.
func TestRepo_NodeDeletedTwiceIsUndone(tt *testing.T) {
	ctx := context.Background()
	st := &faultStore{StorageI: newMemStore()}
	r, err := repo.Open(ctx, memOptions(tt, st))
	require.NoError(tt, err)
	_, node := recordLine(tt, r, t.RootNodeID, "a")
	before := fingerprint(tt, r)
	del := patch.Change{Kind: patch.ChangeKindDeleteNode, NodeID: node}

	st.failAppend = true
	_, err = r.Record(ctx, "a", "", []patch.Change{del, del})
	require.ErrorIs(tt, err, errInjected)
	st.failAppend = false
	require.Equal(tt, before, fingerprint(tt, r))

	h, err := r.Record(ctx, "a", "", []patch.Change{del, del})
	require.NoError(tt, err)
	require.NoError(tt, r.Unrecord(ctx, h))
	require.Equal(tt, before, fingerprint(tt, r))
}

// slowSnapshotStore holds its first SaveSnapshot until release is closed.
type slowSnapshotStore struct {
	*memStore
	entered, release chan struct{}
}

func (inst *slowSnapshotStore) SaveSnapshot(ctx context.Context, snap repo.Snapshot) error {
	select {
	case <-inst.entered:
	default:
		close(inst.entered)
		<-inst.release
	}
	return inst.memStore.SaveSnapshot(ctx, snap)
}

// TestRepo_CheckpointDoesNotUndoASweep: a sweep that starts while a checkpoint
// is being saved waits for the checkpoint and lands after it, so the purged
// content is not brought back when the next Open restores the snapshot and
// reconciles the retention ledger.
func TestRepo_CheckpointDoesNotUndoASweep(tt *testing.T) {
	ctx := context.Background()
	st := &slowSnapshotStore{memStore: newMemStore(), entered: make(chan struct{}), release: make(chan struct{})}
	r, err := repo.Open(ctx, memOptions(tt, st))
	require.NoError(tt, err)
	_, node := recordLine(tt, r, t.RootNodeID, "secret")
	recordDelete(tt, r, node)

	checkpointed, swept := make(chan error, 1), make(chan error, 1)
	go func() { checkpointed <- r.Checkpoint(ctx) }()
	<-st.entered
	go func() {
		_, serr := r.Sweep(ctx, time.Now().Add(1000*time.Hour), time.Nanosecond)
		swept <- serr
	}()
	select {
	case serr := <-swept:
		tt.Errorf("the sweep finished while the checkpoint was being saved: %v", serr)
	case <-time.After(50 * time.Millisecond):
	}
	close(st.release)
	require.NoError(tt, <-checkpointed)
	if !tt.Failed() {
		require.NoError(tt, <-swept)
	}

	// A crash: no Close, which would save a fresh snapshot.
	reopened, err := repo.Open(ctx, memOptions(tt, st))
	require.NoError(tt, err)
	require.NoError(tt, reopened.View(ctx, func(v repo.ViewI) error {
		require.Equal(tt, t.NodeContentStatusPurged, v.Graph().NodeContentStatus(node))
		return nil
	}))
}
