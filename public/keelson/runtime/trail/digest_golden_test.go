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
// decision, not a side effect. The v1 (BLAKE3) values were taken before the
// origin component moved to the audit package (2026-10-13) and held after it
// and across ADR-0443's move to cSHAKE256 (v2).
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

	// Retired v1 (keyed BLAKE3-256) digests must never drift.
	var sealedV1 []evidence.SealedRow
	for _, it := range items {
		sealedV1 = append(sealedV1, evidence.SealedRow{Id: it.id, Digest: trail.TrailSealSchemeV1.RowDigest(it.item)})
	}
	assert.Equal(t, "372180d368092e6ce466f9681b9a0f2dd564d6a11d01a2b7a1174a82d2193e8e", sealedV1[0].Digest)
	assert.Equal(t, "d6f0570e680ac57982bad1e41ef82e808db2abda68d2b416822d8a5883813938", sealedV1[1].Digest)
	assert.Equal(t, "a6cb700290c4ff24680c738efb8e8c57b231e9e9de3c92f1864dfc51d85e9509", sealedV1[2].Digest)
	sealV1 := trail.SealOf(trail.TrailSealSchemeV1, "run-1", 0, "", sealedV1)
	assert.Equal(t, "eb1c4f11bcb53daaba5a0a74fc3e055ba7ea2bdca003ebb0de3cab77368b26e5", sealV1.Digest)

	// Current v2 (cSHAKE256) digests are distinct and verifiable beside v1.
	var sealedV2 []evidence.SealedRow
	rawItems := make(map[uint64][]byte, len(items))
	for _, it := range items {
		rawItems[it.id] = it.item
		sealedV2 = append(sealedV2, evidence.SealedRow{Id: it.id, Digest: trail.TrailSealScheme.RowDigest(it.item)})
	}
	sealV2 := trail.SealOf(trail.TrailSealScheme, "run-1", 0, "", sealedV2)
	assert.Equal(t, "4cf96233613644cf62d962b67cec4ac490ff4a61c3395d918d43ae3cc6375408", sealedV2[0].Digest)
	assert.Equal(t, "0aa6af037494123b23d88198ef079d54b38fce4bfcaf36db0657aeccdbbc27be", sealedV2[1].Digest)
	assert.Equal(t, "17238434392aab326db05c690e06ad33906eb2e9f61dcbc7d06735ec041ea3d3", sealedV2[2].Digest)
	assert.Equal(t, "bb28000aad887d8230362eac4a0670126d74efdfd834326f4daa3d0d3d4364f2", sealV2.Digest)
	assert.NotEqual(t, sealV1.Digest, sealV2.Digest)
	assert.Equal(t, trail.TrailSealSchemeV1.Name(), sealV1.Seal(10).Scheme)
	assert.Equal(t, trail.TrailSealScheme.Name(), sealV2.Seal(11).Scheme)
	broken, unnamed := evidence.VerifySealItems(trail.TrailSealScheme, "", []evidence.Seal{sealV1.Seal(10)}, rawItems)
	assert.Equal(t, evidence.SealBreak{}, broken, "retired v1 seal verifies through TrailSealLineage")
	assert.Empty(t, unnamed)
	broken, unnamed = evidence.VerifySealItems(trail.TrailSealScheme, "", []evidence.Seal{sealV2.Seal(11)}, rawItems)
	assert.Equal(t, evidence.SealBreak{}, broken, "current v2 seal verifies")
	assert.Empty(t, unnamed)

	st.DiscardPending()
}
