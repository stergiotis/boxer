package chat

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// The Model server view's record sums a conversation's calls by what was
// read again and why, and by what the server said; a call of which nothing
// can be told adds to neither cause.
func TestTheServedLogSumsByCause(t *testing.T) {
	var nilLog *servedLog
	nilLog.note(servedConversation, "", llm.Response{InputTokens: 1})
	_, _, _, changed := nilLog.snapshot(0)
	assert.False(t, changed, "a nil log records nothing")

	log := &servedLog{}
	some := func(n int64) option.Option[int64] { return option.Some(n) }
	log.note(servedConversation, "", llm.Response{InputTokens: 13000})
	log.note(servedConversation, "", llm.Response{InputTokens: 14000, RereadTokens: some(0), ChangedTokens: some(0)})
	log.note(servedSubrun, llm.RouteFar, llm.Response{InputTokens: 4000})
	log.note(servedConversation, "", llm.Response{InputTokens: 15000, RereadTokens: some(14000), ChangedTokens: some(0),
		Account: openaichat.ServerAccount{Served: option.Some(openaichat.ServedRead), Place: option.Some("evict"),
			EvictedTokens: option.Some(int32(4200)), QueueMs: option.Some(int64(3700)), ReadTokens: option.Some(int32(15000)), ReadMs: option.Some(int64(13800))}})
	log.note(servedSummary, "", llm.Response{InputTokens: 9000, RereadTokens: some(0), ChangedTokens: some(6000)})

	calls, tot, ver, changed := log.snapshot(0)
	require.True(t, changed)
	require.Len(t, calls, 5)
	assert.Equal(t, servedTotals{calls: 5, prompt: 55000, told: 3, reread: 14000, rereads: 1, changed: 6000, changes: 1,
		accounts: 1, gaveUp: 1, gaveUpTokens: 4200, waited: 3700 * time.Millisecond}, tot)
	_, _, _, changed = log.snapshot(ver)
	assert.False(t, changed, "nothing new")

	assert.Equal(t, "5 model calls · 55.0k prompt tokens · 20.0k read again (36%)", servedHeadline(tot))
	assert.Equal(t, "State lost: 14.0k tokens in 1 call", servedLostLine(tot))
	assert.Equal(t, "Request changed: 6.0k tokens in 1 call", servedChangedLine(tot))
	assert.Equal(t, "The server gave up another state for 1 call (4.2k tokens) · calls waited 3.7 s for a place", servedServerLine(tot))

	assert.False(t, calls[0].notable(), "a first call")
	assert.False(t, calls[1].notable(), "a held state")
	require.True(t, calls[3].notable())
	line, server := servedCallLine(&calls[3])
	assert.Equal(t, "conversation · 15.0k in · 14.0k read again, state lost", line)
	assert.Equal(t, "server: read · place evict · gave up 4.2k · waited 3.7 s · prompt in after 13.8 s", server)
	line, server = servedCallLine(&calls[4])
	assert.Equal(t, "summary · 9.0k in · 6.0k read again, request changed", line)
	assert.Empty(t, server, "the server said nothing")
	line, _ = servedCallLine(&calls[2])
	assert.Equal(t, "sub-run (far) · 4.0k in", line)

	// The record is bounded; the sums are not.
	for range servedKeep {
		log.note(servedConversation, "", llm.Response{InputTokens: 1})
	}
	calls, tot, _, _ = log.snapshot(0)
	assert.Len(t, calls, servedKeep)
	assert.Equal(t, 5+servedKeep, tot.calls)
}

// The view's first lines say what can be told and, where nothing can, why.
func TestTheServedHeadlineSaysWhatCanBeTold(t *testing.T) {
	assert.Equal(t, "No model call yet. This fills in as the model answers.", servedHeadline(servedTotals{}))
	assert.Empty(t, servedUntold(servedTotals{}, true))

	one := servedTotals{calls: 1, prompt: 13000}
	assert.Equal(t, "1 model call · 13.0k prompt tokens", servedHeadline(one))
	assert.Equal(t, "What was read again shows from the conversation's second call.", servedUntold(one, true))
	assert.Equal(t, "What was read again cannot be told: the lane sends its server no name.", servedUntold(one, false))
	assert.Equal(t, "What was read again cannot be told: the server reports no cached tokens.", servedUntold(servedTotals{calls: 4, prompt: 50000}, true))

	kept := servedTotals{calls: 4, prompt: 50000, told: 3}
	assert.Equal(t, "4 model calls · 50.0k prompt tokens · none read again", servedHeadline(kept))
	assert.Empty(t, servedUntold(kept, true))
	assert.Equal(t, "State lost: none", servedLostLine(kept))
	assert.Equal(t, "Request changed: none", servedChangedLine(kept))
	assert.Empty(t, servedServerLine(kept), "no account, no line")
}

// A lane's lines say whether its server is told names, how many states it
// keeps and who said so, and who wants one now.
func TestALanesLinesSayWhoWantsAState(t *testing.T) {
	assert.Equal(t, "Names: sent in X-Boxer-Session", laneNamesLine(laneInfo{header: "X-Boxer-Session"}))
	assert.Equal(t, "Names: not sent", laneNamesLine(laneInfo{}))
	assert.Equal(t, "Calls at once: 2", laneStreamsLine(laneInfo{streams: 2}))
	assert.Equal(t, "Calls at once: no limit set", laneStreamsLine(laneInfo{}))

	assert.Equal(t, "States: 2, set by BOXER_LLM_STATES", laneStatesLine(2, "BOXER_LLM_STATES"))
	assert.Equal(t, "States: 2, as the server reports", laneStatesLine(2, "endpoint: states"))
	assert.Equal(t, "States: not known, so nothing limits sub-runs here", laneStatesLine(0, ""))

	line, over := laneUse(true, 1, 2, 2)
	assert.Equal(t, "In use now: this conversation, 1 sub-run, 2 other conversations — 4 of 2", line)
	assert.Equal(t, 2, over)
	line, over = laneUse(true, 0, 0, 2)
	assert.Equal(t, "In use now: this conversation — 1 of 2", line)
	assert.Zero(t, over)
	line, over = laneUse(false, 0, 1, 0)
	assert.Equal(t, "In use now: 1 other conversation", line)
	assert.Zero(t, over, "an unknown number is never exceeded")
	line, _ = laneUse(false, 0, 0, 2)
	assert.Equal(t, "In use now: nothing", line)
}

// A conversation's record holds its own calls, its sub-run's and its
// title's, each under its own word.
func TestAConversationsCallsAndItsSubRunsAreRecorded(t *testing.T) {
	r := newSubrunRigWithStates(t, 2, 0, []openaichat.CompletionResponse{
		toolCall("s1", "subrun", `{"brief":"first"}`),
		{Content: "a\nAssumptions: none", FinishReason: "stop"},
		{Content: "ok", FinishReason: "stop"},
	}, nil, func(l *subrunLimits) { l.lane = llm.RouteNear })
	r.answersWithinTheWait(t)
	_, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
	require.NoError(t, err)
	calls, tot, _, _ := r.coord.served.snapshot(0)
	whos := map[servedWhoE]int{}
	for _, call := range calls {
		whos[call.who]++
	}
	assert.Equal(t, 2, whos[servedConversation], "the conversation's two rounds")
	assert.Equal(t, 1, whos[servedSubrun], "the sub-run's call lands in its conversation's record")
	assert.Equal(t, len(calls), tot.calls)
	assert.Contains(t, servedCallsSql("chat-1"), "startsWith(conversation, concat('chat-1', '/'))")
}
