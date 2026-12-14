package chat

import (
	"context"
	"testing"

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
