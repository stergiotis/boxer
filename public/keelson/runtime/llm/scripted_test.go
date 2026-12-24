package llm

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// ADR-0269 M6: the request's position picks the reply, and "$window"
// takes the last window a tool result reported.
func TestScriptedClientAnswersByPosition(t *testing.T) {
	c, err := NewScriptedClient([]byte(`# a comment
{"tool":"open_window","args":{"app":"play"}}

{"tool":"call","args":{"window":"$window","operation":"get_state"}}
{"content":"done"}
`))
	require.NoError(t, err)
	user := openaichat.Message{Role: openaichat.ChatRoleUser, Content: "go"}
	r, err := c.Complete(context.Background(), openaichat.CompletionRequest{Messages: []openaichat.Message{user}})
	require.NoError(t, err)
	require.Len(t, r.ToolCalls, 1)
	assert.Equal(t, "open_window", r.ToolCalls[0].Name)
	assert.Equal(t, "s0", r.ToolCalls[0].Id)

	msgs := []openaichat.Message{user, {Role: openaichat.ChatRoleAssistant, ToolCalls: r.ToolCalls},
		{Role: openaichat.ChatRoleTool, ToolCallId: "s0", Content: `{"window":42,"note":"a \"quoted\" word"}`}}
	r, err = c.Complete(context.Background(), openaichat.CompletionRequest{Messages: msgs})
	require.NoError(t, err)
	assert.JSONEq(t, `{"window":42,"operation":"get_state"}`, r.ToolCalls[0].Arguments)

	again, err := c.Complete(context.Background(), openaichat.CompletionRequest{Messages: msgs})
	require.NoError(t, err)
	assert.Equal(t, r, again, "a resent request repeats its reply")

	msgs = append(msgs, openaichat.Message{Role: openaichat.ChatRoleAssistant, ToolCalls: r.ToolCalls}, openaichat.Message{Role: openaichat.ChatRoleTool, Content: "{}"})
	r, err = c.Complete(context.Background(), openaichat.CompletionRequest{Messages: msgs})
	require.NoError(t, err)
	assert.Equal(t, "done", r.Content)
	msgs = append(msgs, openaichat.Message{Role: openaichat.ChatRoleAssistant, Content: "done"})
	r, err = c.Complete(context.Background(), openaichat.CompletionRequest{Messages: msgs})
	require.NoError(t, err)
	assert.Contains(t, r.Content, "script has ended")
}

func TestScriptedClientRefusesBadLines(t *testing.T) {
	for _, in := range []string{`{"content":"a","tool":"b"}`, `{}`, `{"what":1}`, `not json`} {
		_, err := NewScriptedClient([]byte(in))
		assert.Error(t, err, in)
	}
}

// "$name" takes the latest tool result's value of name, as its JSON token;
// a name no result gave stays as written.
func TestScriptedPlaceholders(t *testing.T) {
	c, err := NewScriptedClient([]byte(`{"tool":"request_access","args":{"destinations":["$destination"],"n":"$count","x":"$unknown"}}`))
	require.NoError(t, err)
	msgs := []openaichat.Message{
		{Role: openaichat.ChatRoleTool, Content: `{"destination":"clickhouse:old:1","count":1}`},
		{Role: openaichat.ChatRoleTool, Content: `<<untrusted source="play">>` + "\n" + `{"destination":"clickhouse:ch.example:8123"}` + "\n<<end untrusted>>"},
	}
	r, err := c.Complete(context.Background(), openaichat.CompletionRequest{Messages: msgs})
	require.NoError(t, err)
	assert.JSONEq(t, `{"destinations":["clickhouse:ch.example:8123"],"n":1,"x":"$unknown"}`, r.ToolCalls[0].Arguments)
	assert.Equal(t, int32(2), r.InputTokens)
}

// "$part:<role> <name>" is the part of the latest window tree that draws
// that widget, whatever its position; one the tree does not have stays as
// written, so the call is refused and the scene sees it.
func TestScriptedTreeParts(t *testing.T) {
	c, err := NewScriptedClient([]byte(`{"tool":"point_out","args":{"a":"$part:button Clear","b":"$part:label Clear","c":"$part:button Clear all"}}`))
	require.NoError(t, err)
	tree := "tree t1\n#0 window \"Demo\" [0,0 300x200] · Window\n  #7 label \"Clear\" [1,1 9x9] · Label\n  #9 button \"Clear\" [1,20 40x18] · Button"
	r, err := c.Complete(context.Background(), openaichat.CompletionRequest{Messages: []openaichat.Message{
		{Role: openaichat.ChatRoleTool, Content: "#1 button \"Clear\" [0,0 1x1] · Button"},
		{Role: openaichat.ChatRoleTool, Content: tree},
		{Role: openaichat.ChatRoleTool, Content: "{}"},
	}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":"#9","b":"#7","c":"$part:button Clear all"}`, r.ToolCalls[0].Arguments)
}

func TestAScriptedReplyWaitsItsDelay(t *testing.T) {
	cli, err := NewScriptedClient([]byte(`{"content":"slow","delayMs":50}`))
	require.NoError(t, err)
	start := time.Now()
	resp, err := cli.Complete(context.Background(), openaichat.CompletionRequest{})
	require.NoError(t, err)
	assert.Equal(t, "slow", resp.Content)
	assert.GreaterOrEqual(t, time.Since(start), 50*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = cli.Complete(ctx, openaichat.CompletionRequest{})
	assert.ErrorIs(t, err, context.Canceled, "a cancelled request stops waiting")
}

// A reply's reasoning is written ahead of its content, and comes back whole.
func TestAScriptedReplyReasonsBeforeItAnswers(t *testing.T) {
	cli, err := NewScriptedClient([]byte(`{"content":"done now","streamMs":10,"reasoning":"weigh it","reasoningMs":10}`))
	require.NoError(t, err)
	var got []openaichat.Delta
	resp, err := cli.CompleteStream(context.Background(), openaichat.CompletionRequest{}, func(d openaichat.Delta) { got = append(got, d) })
	require.NoError(t, err)
	assert.Equal(t, []openaichat.Delta{{Reasoning: "weigh "}, {Reasoning: "it"}, {Content: "done "}, {Content: "now"}}, got)
	assert.Equal(t, "weigh it", resp.Reasoning)
	assert.Equal(t, "done now", resp.Content)

	_, err = NewScriptedClient([]byte(`{"tool":"t","reasoning":"weigh it"}`))
	assert.Error(t, err, "reasoning goes before a content reply")
	_, err = NewScriptedClient([]byte(`{"content":"x","reasoningMs":10}`))
	assert.Error(t, err, "nothing to write")
}

// A StreamMs reply is written word by word to a caller that streams, and
// whole to one that does not; a tool reply streams its name.
func TestAScriptedReplyStreamsItsWords(t *testing.T) {
	cli, err := NewScriptedClient([]byte("{\"content\":\"one two three\",\"streamMs\":30}\n{\"tool\":\"t\"}"))
	require.NoError(t, err)
	var words []string
	resp, err := cli.CompleteStream(context.Background(), openaichat.CompletionRequest{}, func(d openaichat.Delta) { words = append(words, d.Content) })
	require.NoError(t, err)
	assert.Equal(t, []string{"one ", "two ", "three"}, words)
	assert.Equal(t, "one two three", resp.Content)

	resp, err = cli.Complete(context.Background(), openaichat.CompletionRequest{})
	require.NoError(t, err)
	assert.Equal(t, "one two three", resp.Content)

	var tools []string
	_, err = cli.CompleteStream(context.Background(), openaichat.CompletionRequest{Messages: []openaichat.Message{{Role: openaichat.ChatRoleAssistant}}},
		func(d openaichat.Delta) { tools = append(tools, d.ToolCall) })
	require.NoError(t, err)
	assert.Equal(t, []string{"t"}, tools)

	_, err = NewScriptedClient([]byte(`{"tool":"t","streamMs":10}`))
	assert.Error(t, err)
}

// A scripted reply's usage replaces its token counts and carries what a
// server says of the call, for a scene that shows a state kept and lost.
func TestAScriptedReplyReportsItsUsage(t *testing.T) {
	sc, err := NewScriptedClient([]byte(`{"content":"a","usage":{"in":13000,"cached":0}}
{"content":"b","usage":{"in":14000,"cached":200,"served":"read","place":"evict","evictedTokens":9000,"queueMs":2500,"readMs":13000}}
{"content":"c"}`))
	require.NoError(t, err)
	ask := func(assistants int) openaichat.CompletionResponse {
		ms := []openaichat.Message{{Role: openaichat.ChatRoleUser, Content: "q"}}
		for range assistants {
			ms = append(ms, openaichat.Message{Role: openaichat.ChatRoleAssistant, Content: "x"})
		}
		resp, err := sc.Complete(context.Background(), openaichat.CompletionRequest{Messages: ms})
		require.NoError(t, err)
		return resp
	}
	first := ask(0)
	assert.EqualValues(t, 13000, first.InputTokens)
	assert.Equal(t, option.Some(int32(0)), first.CachedInputTokens)
	assert.True(t, first.Account.IsZero(), "no account without served")
	second := ask(1)
	assert.Equal(t, option.Some(openaichat.ServedRead), second.Account.Served)
	assert.Equal(t, option.Some("evict"), second.Account.Place)
	assert.Equal(t, option.Some(int32(9000)), second.Account.EvictedTokens)
	assert.Equal(t, option.Some(int32(13800)), second.Account.ReadTokens)
	assert.Equal(t, option.Some(int64(2500)), second.Account.QueueMs)
	third := ask(2)
	assert.False(t, third.CachedInputTokens.Has, "a reply without usage reports as before")
}
