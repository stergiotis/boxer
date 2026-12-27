package trail_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence"
)

// The row digests and the seal digest of fixed trail rows are pinned: a
// change to a component's DTO, its binding or the canonical wire that
// moves them moves every seal stream already written, and must be a
// decision, not a side effect.
func TestTrailDigestsArePinned(t *testing.T) {
	at := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	st := trail.NewTrailStore(nil, nil, trail.TrailStoreConfig{})
	defer st.Close()
	buildItem := func(name string, id uint64, f func(b *trail.TrailEntityBuilder)) []byte {
		b := st.Begin(t.Context(), id, at, trail.TrailEnvelope{NaturalKey: []byte(name)})
		b.AddOrigin(trail.Origin{Id: id, Run: "run-1", App: "app-x", Instance: 7})
		f(b)
		ent, _ := b.Entity()
		require.NoError(t, b.Commit())
		item, err := st.CanonicalItem(&ent)
		require.NoError(t, err)
		return item
	}
	items := []struct {
		id   uint64
		item []byte
	}{
		{1, buildItem("origin-only", 1, func(b *trail.TrailEntityBuilder) {})},
		{2, buildItem("event", 2, func(b *trail.TrailEntityBuilder) {
			b.AddAuditEvent(trail.AuditEvent{Id: 2, Kind: "auditEvent", Domain: "d", Action: "a", Outcome: "ok", Principal: option.Some("p"), PrincipalBy: "system",
				OriginBy: "self", Subject: 9, Retention: "r", RefTypes: []string{"x"}, RefValues: []string{"y"}})
		})},
		{3, buildItem("conv", 3, func(b *trail.TrailEntityBuilder) {
			b.AddConversation(trail.Conversation{Id: 3, Conversation: "c", Turn: option.Some("t")})
			b.AddDelegation(trail.Delegation{Id: 3, Task: "task", Epoch: 2})
		})},
	}

	var sealed []evidence.SealedRow
	rawItems := make(map[uint64][]byte, len(items))
	for _, it := range items {
		rawItems[it.id] = it.item
		sealed = append(sealed, evidence.SealedRow{Id: it.id, Digest: trail.TrailSealScheme.RowDigest(it.item)})
	}
	seal := trail.SealOf(trail.TrailSealScheme, "run-1", 0, "", sealed)
	assert.Equal(t, "4cf96233613644cf62d962b67cec4ac490ff4a61c3395d918d43ae3cc6375408", sealed[0].Digest)
	assert.Equal(t, "0aa6af037494123b23d88198ef079d54b38fce4bfcaf36db0657aeccdbbc27be", sealed[1].Digest)
	assert.Equal(t, "17238434392aab326db05c690e06ad33906eb2e9f61dcbc7d06735ec041ea3d3", sealed[2].Digest)
	assert.Equal(t, "bb28000aad887d8230362eac4a0670126d74efdfd834326f4daa3d0d3d4364f2", seal.Digest)
	assert.Equal(t, trail.TrailSealScheme.Name(), seal.Seal(11).Scheme)
	broken, unnamed := evidence.VerifySealItems(trail.TrailSealScheme, "", []evidence.Seal{seal.Seal(11)}, rawItems)
	assert.Equal(t, evidence.SealBreak{}, broken)
	assert.Empty(t, unnamed)

	st.DiscardPending()
}
