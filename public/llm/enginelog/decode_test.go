package enginelog

import (
	"bufio"
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/functional/option"
)

func fixtureLines(t *testing.T, name string) (lines [][]byte, offsets []int64) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	var off int64
	for sc.Scan() {
		lines = append(lines, bytes.Clone(sc.Bytes()))
		offsets = append(offsets, off)
		off += int64(len(sc.Bytes())) + 1
	}
	require.NoError(t, sc.Err())
	return
}

func decodeRequestLog(t *testing.T) (es []Entry, malformed int) {
	t.Helper()
	lines, offsets := fixtureLines(t, "requests.jsonl")
	for i, l := range lines {
		e, err := DecodeRequestLogLine(l, offsets[i])
		if err != nil {
			require.ErrorIs(t, err, ErrMalformedLine)
			malformed++
			continue
		}
		assert.Equal(t, offsets[i], e.Offset)
		es = append(es, e)
	}
	return
}

func TestDecodeRequestLogLine_Fixture(t *testing.T) {
	es, malformed := decodeRequestLog(t)
	assert.Equal(t, 3, malformed, "not JSON, no time, a member of the wrong type")

	kinds := make([]EntryKindE, 0, len(es))
	for _, e := range es {
		kinds = append(kinds, e.Kind)
	}
	assert.Equal(t, []EntryKindE{
		EntryKindStart, EntryKindRequest, EntryKindRequest, EntryKindRequest, EntryKindRequest,
		EntryKindRequest, EntryKindRequest, EntryKindOther, EntryKindStop, EntryKindStart, EntryKindRequest,
	}, kinds)

	start := es[0]
	assert.Equal(t, time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC), start.Ts)
	assert.Equal(t, int64(0), start.Offset)
	assert.Equal(t, Run{
		Pid: option.Some(int64(4242)), Model: option.Some("example-moe"), Family: option.Some("example"),
		Backend: option.Some("rocm"), Ctx: option.Some(int64(65536)), Slots: option.Some(int64(2)),
	}, start.Run)

	// The models listing: no request members, no stages.
	models := es[1].Request
	assert.Equal(t, option.Some("/v1/models"), models.Path)
	assert.False(t, models.Id.Has)
	assert.False(t, models.PromptTokens.Has)
	assert.False(t, models.Slot.Has)
	assert.False(t, models.QueueMs.Has)
	assert.Equal(t, option.Some(0.4), models.TotalMs)

	// A full request, its unknown member ignored.
	a := es[2].Request
	assert.Equal(t, option.Some("chatcmpl-aaa"), a.Id)
	assert.Equal(t, time.Date(2026, 1, 2, 3, 0, 2, 0, time.UTC), es[2].Ts)
	assert.Equal(t, option.Some("conv-1"), a.Session)
	assert.Equal(t, option.Some(int64(1)), a.Turn)
	assert.Equal(t, option.Some(int64(0)), a.Step)
	assert.Equal(t, option.Some(int64(1200)), a.PromptTokens)
	assert.Equal(t, option.Some(int64(0)), a.CachedTokens, "a zero the server wrote is a zero")
	assert.Equal(t, option.Some(int64(0)), a.LiveTokens)
	assert.False(t, a.CommonTokens.Has, "left out by the server when the slot held nothing")
	assert.False(t, a.EvictedTokens.Has)
	assert.Equal(t, option.Some(0.6), a.Temperature)
	assert.False(t, a.TopP.Has)
	assert.Equal(t, option.Some(0.0), a.QueueMs)
	assert.Equal(t, option.Some("tool_calls"), a.Finish)
	assert.Equal(t, option.Some(40.0), a.DecodeTps)

	evict := es[4].Request
	assert.Equal(t, option.Some("evict"), evict.SlotRoute)
	assert.Equal(t, option.Some(int64(1420)), evict.EvictedTokens)
	assert.Equal(t, option.Some("token-mismatch"), evict.CacheMiss)
	assert.Equal(t, option.Some("other"), evict.SlotSession)

	rejected := es[5].Request
	assert.Equal(t, option.Some("rejected"), rejected.Outcome)
	assert.Equal(t, option.Some(`bad "json"`), rejected.Error)
	assert.False(t, rejected.Id.Has)
	assert.False(t, rejected.Model.Has)

	cancelled := es[6].Request
	assert.Equal(t, option.Some("cancelled"), cancelled.Outcome)
	assert.Equal(t, option.Some(int64(0)), cancelled.Status)
	assert.False(t, cancelled.CompletionTokens.Has, "never prefilled: no generation members")
	assert.False(t, cancelled.PrefillMs.Has)
	assert.False(t, cancelled.CacheSource.Has)

	assert.Equal(t, Run{Pid: option.Some(int64(4242))}, es[8].Run, "a stop line names the process that ended")
	assert.Equal(t, option.Some(int64(5151)), es[9].Run.Pid)

	completion := es[10].Request
	assert.False(t, completion.Session.Has, "a request without a message list has no label")
	assert.False(t, completion.Turn.Has)
}

func TestDecodeExpertLine_Fixture(t *testing.T) {
	lines, offsets := fixtureLines(t, "experts.jsonl")
	var xs []ExpertLine
	malformed := 0
	for i, l := range lines {
		x, err := DecodeExpertLine(l, offsets[i])
		if err != nil {
			require.ErrorIs(t, err, ErrMalformedLine)
			malformed++
			continue
		}
		xs = append(xs, x)
	}
	assert.Equal(t, 2, malformed, "a three-element use, a time that does not parse")
	require.Len(t, xs, 4)

	first := xs[0]
	assert.Equal(t, time.Date(2026, 1, 2, 3, 0, 4, 0, time.UTC), first.Time)
	assert.Equal(t, option.Some("conv-1"), first.Session)
	assert.Equal(t, int64(1), first.Turn)
	assert.Equal(t, int64(0), first.Step)
	assert.Equal(t, [3]uint32{3, 4, 2}, [3]uint32{first.Sites, first.Experts, first.K})
	require.Len(t, first.Uses, 4)
	assert.Equal(t, PhasePrefill, first.Uses[0].Phase)
	assert.Equal(t, option.Some(uint64(3)), first.Uses[0].Rows)
	assert.Equal(t, []Use{{0, 1, 3, 1.5}, {0, 2, 3, 1.5}, {1, 0, 6, 3}}, first.Uses[0].Uses)
	assert.Equal(t, PhaseDraft, first.Uses[3].Phase)
	assert.Empty(t, first.Uses[3].Uses)
	assert.Nil(t, first.Ran, "no ran member")

	rerouted := xs[1]
	require.Len(t, rerouted.Ran, 4)
	assert.Equal(t, []Use{{2, 0, 1, 0.6}, {2, 3, 1, 0.4}}, rerouted.Ran[3].Uses)
	assert.Equal(t, []Use{{2, 0, 1, 0.5}, {2, 1, 1, 0.5}}, rerouted.Uses[3].Uses, "uses keeps the router's choice")

	unlabelled := xs[2]
	assert.False(t, unlabelled.Session.Has, "null session")
	assert.Equal(t, int64(-1), unlabelled.Turn)
	require.Len(t, unlabelled.Uses, 5)
	assert.Equal(t, PhaseE("lookahead"), unlabelled.Uses[4].Phase, "an unknown phase is kept, after the known ones")
	assert.Equal(t, option.Some(uint64(1)), unlabelled.Uses[4].Rows)
	assert.Equal(t, []Use{{0, 2, 1, 0.125}}, unlabelled.Uses[4].Uses, "elements past the fourth are ignored")

	for _, pu := range xs[3].Uses {
		assert.Empty(t, pu.Uses, "phases named, nothing routed")
	}
}

func TestDecodeExpertLine_RejectsBadUses(t *testing.T) {
	for name, uses := range map[string]string{
		"negative site":    `[[-1,0,1,0.5]]`,
		"fractional count": `[[0,0,1.5,0.5]]`,
		"string element":   `[[0,"a",1,0.5]]`,
		"site past uint32": `[[4294967296,0,1,0.5]]`,
	} {
		line := []byte(`{"time":"2026-01-02T03:00:04Z","uses":{"decode":` + uses + `}}`)
		_, err := DecodeExpertLine(line, 0)
		assert.ErrorIs(t, err, ErrMalformedLine, name)
	}
	x, err := DecodeExpertLine([]byte(`{"time":"2026-01-02T03:00:04Z","uses":{},"ran":{}}`), 0)
	require.NoError(t, err)
	assert.NotNil(t, x.Ran, "an empty ran member is present, not absent")
}
