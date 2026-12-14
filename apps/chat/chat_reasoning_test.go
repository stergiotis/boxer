package chat

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// reasoningModel answers like fakeModel and reasons before each answer.
type reasoningModel struct{ fakeModel }

func (f *reasoningModel) Complete(ctx context.Context, req openaichat.CompletionRequest) (resp openaichat.CompletionResponse, err error) {
	resp, err = f.fakeModel.Complete(ctx, req)
	resp.Reasoning = "thought before " + resp.Content
	return
}

// A reply's reasoning is written to the journal with the reply, whole, and
// is on the assistant message the next request carries, where the route
// decides whether it is sent; the next turn still continues the first
// (ADR-0426 (proposed) §SD1, §SD4).
func TestAReplysReasoningIsKeptAndProjected(t *testing.T) {
	fm := &reasoningModel{}
	cli, svc, _ := hostWith(t, llm.Config{Retain: llm.RetainRing}, fm)
	conv := keeping()
	turn(t, cli, conv, "q1")
	turn(t, cli, conv, "q2")

	var replies []agentrun.Entry
	for _, e := range conv.coord.journalNow().Entries() {
		if e.Kind == agentrun.KindReply {
			replies = append(replies, e)
		}
	}
	require.Len(t, replies, 2)
	assert.Equal(t, "thought before a1", replies[0].Reasoning)
	assert.Equal(t, "thought before a2", replies[1].Reasoning)
	assert.Contains(t, replies[0].Commitments, "agentrunReasoning", "the reasoning is committed to as its own component")

	fm.mu.Lock()
	seen := fm.seen
	fm.mu.Unlock()
	require.GreaterOrEqual(t, len(seen), 2)
	var second []openaichat.Message
	for _, r := range seen {
		if len(r.Messages) == 3 {
			second = r.Messages
		}
	}
	require.Len(t, second, 3, "q1, a1, q2")
	assert.Equal(t, openaichat.ChatRoleAssistant, second[1].Role)
	assert.Equal(t, "thought before a1", second[1].Reasoning, "the first reply's reasoning is on the message the second request carries")
	assert.Empty(t, second[0].Reasoning)

	msgs := projected(t, conv)
	require.Len(t, msgs, 4)
	assert.Equal(t, "thought before a2", msgs[3].Reasoning)

	calls := svc.Calls()
	require.GreaterOrEqual(t, len(calls), 2)
	var turns []llm.CallRecord
	for _, c := range calls {
		if c.Conversation == conv.id {
			turns = append(turns, c)
		}
	}
	require.Len(t, turns, 2)
	assert.Equal(t, turns[0].CallId, turns[1].ParentCallId, "reasoning on the echoed reply does not break the continuation")
}

// turnRequests are the requests of seen that offered tools: a turn's model
// calls, without the title job's.
func turnRequests(model *scriptedModel) (reqs []openaichat.CompletionRequest) {
	model.mu.Lock()
	defer model.mu.Unlock()
	for _, r := range model.seen {
		if len(r.Tools) > 0 {
			reqs = append(reqs, r)
		}
	}
	return
}

// script hands model its next replies.
func script(model *scriptedModel, replies ...openaichat.CompletionResponse) {
	model.mu.Lock()
	defer model.mu.Unlock()
	model.replies = append(model.replies, replies...)
}

// reasonings are the reasoning of each assistant message of ms, in order.
func reasonings(ms []openaichat.Message) (out []string) {
	for _, m := range ms {
		if m.Role == openaichat.ChatRoleAssistant {
			out = append(out, m.Reasoning)
		}
	}
	return
}

// Through tool rounds every request carries the reasoning of every earlier
// reply of the conversation: a reply of calls alone, a reply of several
// calls that had no reasoning, and an earlier turn's answer. Another app
// over the same record resumes the run and sends the same messages, with
// the same reasoning, that the first would have sent (ADR-0426 (proposed)
// §SD1, §SD4).
func TestReasoningGoesBackThroughToolRoundsAndAResume(t *testing.T) {
	store := agentrun.NewMemStore()
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		{FinishReason: "tool_calls", Reasoning: "write it first", ToolCalls: []openaichat.ToolCall{
			{Id: "w1", Name: "artefact_write", Arguments: `{"title":"Drafting the plan","base_revision":0,"text":"# Plan\n"}`}}},
		{FinishReason: "tool_calls", ToolCalls: []openaichat.ToolCall{
			{Id: "o1", Name: "artefact_outline", Arguments: `{"title":"Checking the outline"}`},
			{Id: "l1", Name: "artefact_lint", Arguments: `{"title":"Linting"}`}}},
		{Content: "written", FinishReason: "stop", Reasoning: "both checks came back"},
	}}
	first := appOver(t, model, store)
	first.artefact = true
	require.True(t, first.startTurn("draft a plan"))
	drainUntil(t, first)
	settleTitle(t, first)

	reqs := turnRequests(model)
	require.Len(t, reqs, 3, "a call per round: %s", first.problemText())
	assert.Empty(t, reasonings(reqs[0].Messages))
	assert.Equal(t, []string{"write it first"}, reasonings(reqs[1].Messages), "the round after a reply of calls alone")
	assert.Equal(t, []string{"write it first", ""}, reasonings(reqs[2].Messages), "a reply without reasoning carries none")
	var answered []string
	for _, m := range reqs[2].Messages {
		if m.Role == openaichat.ChatRoleTool {
			answered = append(answered, m.ToolCallId)
		}
	}
	assert.Equal(t, []string{"w1", "o1", "l1"}, answered, "the calls of one reply are answered in the order they came")

	script(model, openaichat.CompletionResponse{Content: "nothing to add", FinishReason: "stop", Reasoning: "a short answer will do"})
	require.True(t, first.startTurn("anything else?"))
	drainUntil(t, first)
	reqs = turnRequests(model)
	require.Len(t, reqs, 4)
	assert.Equal(t, []string{"write it first", "", "both checks came back"}, reasonings(reqs[3].Messages), "the earlier turn's answer included")

	live := projected(t, first.conv)
	want := []string{"write it first", "", "both checks came back", "a short answer will do"}
	assert.Equal(t, want, reasonings(live))

	resumedModel := &scriptedModel{}
	second := appOver(t, resumedModel, store)
	second.artefact = true
	second.resumeRun(first.conv.id)
	require.Eventually(t, func() bool { second.drain(); return second.conv.id == first.conv.id }, 5*time.Second, 5*time.Millisecond, "resume: %s", second.problemText())
	resumed := projected(t, second.conv)
	require.GreaterOrEqual(t, len(resumed), len(live))
	assert.Equal(t, live, resumed[:len(live)], "the resumed run projects the live run's messages, reasoning included")

	require.True(t, second.startTurn("and now?"))
	drainUntil(t, second)
	reqs = turnRequests(resumedModel)
	require.Len(t, reqs, 1)
	assert.Equal(t, want, reasonings(reqs[0].Messages), "the resumed run's request carries the reasoning the live run's would")
}
