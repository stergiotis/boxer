package trail

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/storage/recordstore/evidence/anchor"
)

// Every durable flush carries one seal, chained to the one before it; a
// batch retried after a failed flush keeps its seal rather than taking a
// second, and a flush that lands nothing seals nothing (ADR-0327 §SD5).
func TestEveryDurableFlushIsSealedOnce(t *testing.T) {
	exec := &gateExec{open: true}
	anchors := anchor.NewMemStore()
	obs := newKeysObserver()
	rec := NewRecorder(exec, "run-1", zerolog.Nop(), WithAnchors(anchors), WithWriteObserver(obs))
	ctx := context.Background()
	require.NoError(t, rec.Event(ctx, time.Now(), Context{}, event()))
	require.NoError(t, rec.LlmCall(ctx, time.Now(), Context{}, LlmCall{CallId: "c1"}))
	require.NoError(t, rec.Flush(ctx))
	assert.EqualValues(t, 3, exec.landed(), "two rows and their seal")
	require.Len(t, anchors.All(t.Context()), 1)
	first := anchors.All(t.Context())[0].Head
	assert.NotEmpty(t, first.Digest)
	require.NoError(t, rec.Flush(ctx))
	assert.EqualValues(t, 3, exec.landed(), "an empty flush seals nothing")
	assert.Len(t, anchors.All(t.Context()), 1)

	exec.mu.Lock()
	exec.open = false
	exec.mu.Unlock()
	require.NoError(t, rec.Event(ctx, time.Now(), Context{}, event()))
	require.Error(t, rec.Flush(ctx))
	obs.mu.Lock()
	require.Len(t, obs.committed, 5, "the held batch's row and its seal are in the batch before the flush")
	held := obs.committed[4].Key
	obs.mu.Unlock()
	assert.Len(t, anchors.All(t.Context()), 1, "a seal the server did not take is not anchored")

	exec.mu.Lock()
	exec.open = true
	exec.mu.Unlock()
	require.NoError(t, rec.Flush(ctx))
	assert.EqualValues(t, 5, exec.landed(), "the retried batch lands with the seal it had, not a second")
	obs.mu.Lock()
	assert.Len(t, obs.committed, 5, "the retry commits no second seal")
	var durable []uint64
	for _, ks := range obs.durable {
		durable = append(durable, ks...)
	}
	obs.mu.Unlock()
	assert.Contains(t, durable, held)
	rec.Close()
	c := rec.Counts()
	assert.EqualValues(t, 2, c.Seals)
	assert.EqualValues(t, 3, c.Written, "seals are not among the written rows")
	// Each durable seal is the stream's head at its ordinal (ADR-0327 §SD7).
	rows := anchors.All(t.Context())
	require.Len(t, rows, 2)
	assert.Equal(t, anchor.Head{Scope: SealScope("run-1"), Ordinal: 1, Scheme: TrailSealScheme.Name(), Digest: first.Digest}, rows[0].Head)
	assert.Equal(t, SealScope("run-1"), rows[1].Head.Scope)
	assert.EqualValues(t, 2, rows[1].Head.Ordinal)
	assert.Equal(t, TrailSealScheme.Name(), rows[1].Head.Scheme)
	assert.NotEmpty(t, rows[1].Head.Digest)
	assert.NotEqual(t, first.Digest, rows[1].Head.Digest)
}

// Ditching erasable message bodies leaves L34 canonical row digests unchanged
// because LlmMessageBody is excluded from the sealed preimage (D1).
func TestLlmMessageBodyExcludedFromSealedCanonicalItem(t *testing.T) {
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	st := NewTrailStore(nil, nil, TrailStoreConfig{})
	defer st.Close()
	build := func(withBody bool) []byte {
		b := st.Begin(t.Context(), 42, at, TrailEnvelope{NaturalKey: []byte("msg-1")})
		b.AddOrigin(Origin{Id: 42, Run: "run-1", App: "app.chat", Instance: 1})
		b.AddLlmMessage(LlmMessage{Id: 42, Kind: "llmMessage", CallId: "c1", Ordinal: 0, Role: "user", Sensitivity: "ordinary", Bytes: 5, Digest: "abc"})
		if withBody {
			b.AddLlmMessageBody(LlmMessageBody{Id: 42, Content: "hello"})
		}
		ent, _ := b.Entity()
		require.NoError(t, b.Commit())
		var item []byte
		err := (&auditStore{read: st}).sealedCanonicalItems([]*TrailEntity{&ent}, func(_ int, it []byte) error {
			item = append([]byte(nil), it...)
			return nil
		})
		require.NoError(t, err)
		return item
	}
	withBody := build(true)
	withoutBody := build(false)
	assert.Equal(t, TrailSealScheme.RowDigest(withoutBody), TrailSealScheme.RowDigest(withBody),
		"body presence must not alter L34 sealed digest")
	st.DiscardPending()
}

// Under BOXER_TRAIL_REQUIRED, Admit fails closed once a background flush fails
// and recovers once a subsequent flush succeeds.
func TestAdmitFailsClosedAfterFlushError(t *testing.T) {
	exec := &gateExec{open: false}
	rec := NewRecorder(exec, "run-admit", zerolog.Nop())
	rec.required = true
	defer rec.Close()
	ctx := context.Background()
	assert.NoError(t, rec.Admit(), "healthy before first failed flush")
	require.NoError(t, rec.Event(ctx, time.Now(), Context{}, event()))
	require.Error(t, rec.Flush(ctx))
	assert.False(t, rec.Healthy())
	assert.Error(t, rec.Admit(), "unhealthy trail must refuse under BOXER_TRAIL_REQUIRED")

	exec.mu.Lock()
	exec.open = true
	exec.mu.Unlock()
	require.NoError(t, rec.Flush(ctx))
	assert.True(t, rec.Healthy())
	assert.NoError(t, rec.Admit(), "recovers after flush succeeds")
}

// WithCell propagates the host cell identifier onto anchored seal heads.
func TestWithCellStampsAnchoredSeals(t *testing.T) {
	exec := &gateExec{open: true}
	anchors := anchor.NewMemStore()
	rec := NewRecorder(exec, "run-cell", zerolog.Nop(), WithAnchors(anchors), WithCell("workstation-1"))
	defer rec.Close()
	require.NoError(t, rec.Event(context.Background(), time.Now(), Context{}, event()))
	require.NoError(t, rec.Flush(context.Background()))
	rows := anchors.All(t.Context())
	require.Len(t, rows, 1)
	assert.Equal(t, "workstation-1", rows[0].Head.Cell)
}

