package agentrun

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/agentrunstore"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence"
)

// fixedOpenings replaces the opening with a counter, so a test's
// commitments are reproducible; the cleanup restores the random one.
func fixedOpenings(t *testing.T) {
	t.Helper()
	was := evidence.NewOpening
	var n byte
	evidence.NewOpening = func() (opening []byte) {
		n++
		opening = make([]byte, evidence.OpeningSize)
		for i := range opening {
			opening[i] = n
		}
		return
	}
	t.Cleanup(func() { evidence.NewOpening = was })
}

// A prepared entry commits to its content one vault row per component,
// each under an opening of its own, names the scheme, and leaves an entry
// without content bare; an erased entry keeps its commitments and its
// ledger records and nothing else, and its canonical form is the one it
// had with content (ADR-0327 §SD4, §SD9).
func TestPreparedCommitsPerComponent(t *testing.T) {
	fixedOpenings(t)
	ctx := context.Background()
	e, err := Entry{Run: 7, Kind: KindReply, Body: "hi", Calls: `[{"Id":"c1","Name":"t","Arguments":"{}"}]`, Reply: &ReplyMeta{CallId: "x"}}.prepared(ctx, evidence.Head{Digest: "seed"})
	require.NoError(t, err)
	assert.Equal(t, uint32(1), e.Ordinal)
	assert.Equal(t, ChainScheme.Name(), e.KeyId)
	require.Len(t, e.Openings, 2, "the prose and the shredded calls are two components")
	require.Len(t, e.Commitments, 2)
	assert.Len(t, e.Openings[componentBody], evidence.OpeningSize)
	assert.Len(t, e.Commitments[componentShredded], 64)
	assert.NotEqual(t, e.Openings[componentBody], e.Openings[componentShredded], "one opening per component")
	assert.Equal(t, `[{"Arguments":"{}","Id":"c1","Name":"t"}]`, e.Calls, "the calls are stored in canonical form")
	assert.True(t, e.BodiesMatch())
	assert.False(t, e.Tombstoned())
	require.NotNil(t, e.WrittenBy)
	assert.Equal(t, "self", e.WrittenBy.OriginBy)

	bare, err := Entry{Run: 7, Kind: KindTurn, TurnEnd: &TurnState{State: "answered"}}.prepared(ctx, evidence.Head{Ordinal: 1, Digest: e.Digest})
	require.NoError(t, err)
	assert.Empty(t, bare.Openings, "a ledger record is not content")
	assert.Empty(t, bare.Commitments)
	assert.Equal(t, ChainScheme.Name(), bare.KeyId, "the scheme is on every entry")
	assert.Equal(t, uint32(1), bare.Prev)
	assert.True(t, bare.BodiesMatch())

	erased := e.Erased()
	assert.Empty(t, erased.Body)
	assert.Empty(t, erased.Calls)
	assert.Nil(t, erased.Openings)
	assert.Equal(t, e.Commitments, erased.Commitments, "the commitments stay")
	assert.Equal(t, e.Reply, erased.Reply, "the ledger's record stays")
	assert.True(t, erased.Tombstoned())
	assert.True(t, erased.BodiesMatch(), "an erased entry matches: there is nothing to open")
	form1, err := e.CanonicalForm()
	require.NoError(t, err)
	form2, err := erased.CanonicalForm()
	require.NoError(t, err)
	assert.Equal(t, form1, form2, "the canonical form is the same with and without the content: the openings are not in it")
	assert.Equal(t, e.Digest, ChainDigest("seed", form1))
}

// A vault record is content: it is committed to, and changing it breaks
// the commitment; a tool call's arguments are committed to as their
// shredded attributes, so their spelling does not move the commitment.
func TestVaultRecordsAndArgumentsAreCommitted(t *testing.T) {
	fixedOpenings(t)
	e, err := Entry{Run: 7, Kind: KindEndorse, Endorse: &Endorsement{Digest: "d", Epoch: "t1", Classes: []string{"publish"}}}.prepared(context.Background(), evidence.Head{Digest: "seed"})
	require.NoError(t, err)
	require.Contains(t, e.Commitments, componentEndorse)
	tampered := e
	tampered.Endorse = &Endorsement{Digest: "other", Epoch: "t1", Classes: []string{"publish"}}
	assert.False(t, tampered.BodiesMatch(), "a changed record does not open the commitment")

	a, err := ArgumentsDigest(`{"b": 1, "a": [true, null]}`)
	require.NoError(t, err)
	b, err := ArgumentsDigest(`{"a":[true,null],"b":1}`)
	require.NoError(t, err)
	assert.Equal(t, a, b, "two spellings of the same arguments are one digest")
	c, err := ArgumentsDigest(`{"a":[true,null],"b":2}`)
	require.NoError(t, err)
	assert.NotEqual(t, a, c)
	text, err := ArgumentsDigest(`not json`)
	require.NoError(t, err)
	assert.NotEqual(t, a, text, "arguments that do not parse are hashed as text")
}

// A reply's reasoning is a content component of its own: committed to
// under its own opening, read back whole from the store and over the bus,
// and destroyed with the entry's content. An entry without reasoning has
// no such component, so its commitments, and with them its canonical form,
// are what they were before entries carried reasoning (ADR-0426 (proposed)
// §SD1).
func TestAReplysReasoningIsAComponentOfItsOwn(t *testing.T) {
	fixedClock(t)
	fixedOpenings(t)
	ctx := context.Background()
	without, err := Entry{Run: 7, Kind: KindReply, Body: "hi", Reply: &ReplyMeta{CallId: "x"}}.prepared(ctx, evidence.Head{Digest: "seed"})
	require.NoError(t, err)
	require.Len(t, without.Commitments, 1)
	assert.NotContains(t, without.Commitments, componentReasoning, "no reasoning, no component")

	fixedOpenings(t)
	with, err := Entry{Run: 7, Kind: KindReply, Body: "hi", Reasoning: "the person greets; greet back", Reply: &ReplyMeta{CallId: "x"}}.prepared(ctx, evidence.Head{Digest: "seed"})
	require.NoError(t, err)
	require.Len(t, with.Commitments, 2, "the prose and the reasoning are two components")
	assert.Equal(t, without.Commitments[componentBody], with.Commitments[componentBody], "the reasoning does not move the body's commitment")
	assert.Len(t, with.Commitments[componentReasoning], 64)
	assert.NotEqual(t, with.Openings[componentBody], with.Openings[componentReasoning], "one opening per component")
	assert.True(t, with.BodiesMatch())
	assert.NotEqual(t, without.Digest, with.Digest, "the reasoning is in the chain")

	tampered := with
	tampered.Reasoning = "another thought"
	assert.False(t, tampered.BodiesMatch(), "changed reasoning does not open its commitment")

	assert.Equal(t, with, entryOfWire(wireOfEntry(with)), "the bus carries it")

	erased := with.Erased()
	assert.Empty(t, erased.Reasoning)
	assert.Equal(t, with.Commitments, erased.Commitments, "the commitments stay")
	assert.True(t, erased.Tombstoned())

	st := NewMemStore()
	w, err := Open(ctx, st, Run{Id: 9})
	require.NoError(t, err)
	_, err = w.Append(ctx,
		Entry{Kind: KindUser, Body: "ask"},
		Entry{Kind: KindReply, Role: "assistant", Calls: `[{"Id":"c1","Name":"t","Arguments":"{}"}]`, Reasoning: "a tool is needed"},
		Entry{Kind: KindReply, Role: "assistant", Body: "done"})
	require.NoError(t, err)
	entries, err := st.Entries(ctx, 9, 0)
	require.NoError(t, err)
	require.Len(t, entries, 3)
	assert.Equal(t, "a tool is needed", entries[1].Reasoning, "a reply of calls alone keeps its reasoning")
	assert.Empty(t, entries[2].Reasoning)
	broken, err := VerifyRun(w.Run(), entries)
	require.NoError(t, err)
	assert.Zero(t, broken)

	require.NoError(t, w.Close(ctx, StateClosed))
	require.NoError(t, w.Erase(ctx, "person", 2))
	entries, err = st.Entries(ctx, 9, 0)
	require.NoError(t, err)
	assert.Empty(t, entries[1].Reasoning, "an erasure destroys the reasoning with the rest of the content")
	broken, err = VerifyRun(w.Run(), entries)
	require.NoError(t, err)
	assert.Zero(t, broken, "the chain stands")
}

// A run started under a scheme the journal has since retired: its seed is
// accepted, its entries' bodies match, and a run row that lags the entries is
// repaired from them, each entry chaining under the scheme it records.
func TestAJournalIsReadAcrossASchemeCut(t *testing.T) {
	fixedOpenings(t)
	retired := evidence.NewScheme("agentrun-chain/retired-by-this-test")
	lineage := agentrunstore.ChainLineage
	agentrunstore.ChainLineage = evidence.NewLineage(ChainScheme, evidence.Retired{Scheme: retired})
	t.Cleanup(func() { agentrunstore.ChainLineage = lineage })
	ctx := context.Background()
	ledger := agentrunstore.NewEntryStore(nil, nil, agentrunstore.EntryStoreConfig{Scheme: retired})
	defer ledger.Close()
	vault := agentrunstore.NewEntryVaultStore(nil, nil, agentrunstore.EntryVaultStoreConfig{})
	defer vault.Close()

	r := Run{Id: 42, Cell: "cell-a", Conversation: "conv-1", OwnerApp: "apps/chat", Coordinator: "coord", Created: time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)}
	item, err := runSeedItem(r)
	require.NoError(t, err)
	r.Digest = retired.ChainDigest("", item)
	r.Head = r.Digest
	require.NoError(t, checkRunSeed(r))

	raw := Entry{Run: r.Id, Kind: KindUser, Role: "user", Body: "before the cut"}
	ent, err := ledgerEntity(raw)
	require.NoError(t, err)
	rows, err := contentRows(raw)
	require.NoError(t, err)
	_, err = agentrunstore.NewEntryVaulted(ledger, vault).Prepare(ctx, evidence.Head{Digest: r.Head}, ent, rows)
	require.NoError(t, err)
	e1 := withPrepared(raw, ent, rows)
	require.Equal(t, retired.Name(), e1.KeyId)
	assert.True(t, e1.BodiesMatch())
	e2, err := Entry{Run: r.Id, Kind: KindReply, Role: "assistant", Body: "after it"}.prepared(ctx, evidence.Head{Ordinal: uint64(e1.Ordinal), Digest: e1.Digest})
	require.NoError(t, err)
	assert.Len(t, chained(r, []Entry{e1, e2}), 2)

	tampered := e1
	tampered.Body = "tampered"
	assert.False(t, tampered.BodiesMatch())
	forged := e1
	forged.Digest = e2.Digest
	assert.Empty(t, chained(r, []Entry{forged, e2}), "an entry that does not chain ends the prefix")
	relabelled := e1
	relabelled.KeyId = ChainScheme.Name()
	assert.Empty(t, chained(r, []Entry{relabelled}), "a digest does not chain under another scheme than its own")

	agentrunstore.ChainLineage = lineage
	assert.Error(t, checkRunSeed(r), "a scheme outside the lineage")
	assert.False(t, e1.BodiesMatch())
	assert.Empty(t, chained(r, []Entry{e1}))
}
