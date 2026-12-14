package openaichat

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The default route folds a late system message into the next user turn;
// a route declaring LateSystemInHistory sends it where it stands. Nothing
// selects the second value yet.
func TestARouteDecidesHowALateSystemMessageTravels(t *testing.T) {
	req := CompletionRequest{ModelId: "m", Messages: []Message{
		{Role: ChatRoleSystem, Content: "head"},
		{Role: ChatRoleUser, Content: "hello"},
		{Role: ChatRoleAssistant, Content: "hi"},
		{Role: ChatRoleSystem, Content: "late"},
		{Role: ChatRoleUser, Content: "again"},
	}}
	roles := func(body []byte) (out []string) {
		var w struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		require.NoError(t, json.Unmarshal(body, &w))
		for _, m := range w.Messages {
			out = append(out, m.Role+":"+m.Content)
		}
		return
	}
	folded, err := EncodeRequest(req)
	require.NoError(t, err)
	assert.Equal(t, []string{"system:head", "user:hello", "assistant:hi", "user:System note:\nlate\n\nagain"}, roles(folded))
	same, err := DefaultRoute().Encode(req)
	require.NoError(t, err)
	assert.Equal(t, string(folded), string(same), "the default route is the package's unconditional behaviour")

	inHistory, err := Route{LateSystem: LateSystemInHistory}.Encode(req)
	require.NoError(t, err)
	assert.Equal(t, []string{"system:head", "user:hello", "assistant:hi", "system:late", "user:again"}, roles(inHistory))
}

// The default route takes inline think tags out of the content; a route
// declaring fields only leaves them.
func TestARouteDecidesWhereReasoningComesFrom(t *testing.T) {
	content := "<think>why</think>answer"
	clean, thought := DefaultRoute().reasoningOf(content, "field", "")
	assert.Equal(t, "answer", clean)
	assert.Equal(t, "field\n\nwhy", thought)
	clean, thought = Route{ReasoningEcho: ReasoningEchoFields}.reasoningOf(content, "field", "")
	assert.Equal(t, content, clean)
	assert.Equal(t, "field", thought)
}

func TestAClientCarriesItsRoute(t *testing.T) {
	cli, err := NewClient("http://127.0.0.1:1/v1", "", WithRoute(Route{Id: "local", ContextTokens: 8192}))
	require.NoError(t, err)
	assert.Equal(t, "local", cli.Route().Id)
	assert.Equal(t, int32(8192), cli.Route().ContextTokens)
	plain, err := NewClient("http://127.0.0.1:1/v1", "")
	require.NoError(t, err)
	assert.Equal(t, DefaultRoute(), plain.Route())
}

// A call the model made without arguments is echoed back with the empty
// object; arguments it sent go back as they came (ADR-0426 (proposed)
// §SD6).
func TestACallWithoutArgumentsIsEchoedAsTheEmptyObject(t *testing.T) {
	body, err := EncodeRequest(CompletionRequest{ModelId: "m", Messages: []Message{
		{Role: ChatRoleUser, Content: "go"},
		{Role: ChatRoleAssistant, ToolCalls: []ToolCall{
			{Id: "c1", Name: "list"},
			{Id: "c2", Name: "list", Arguments: " \n"},
			{Id: "c3", Name: "read", Arguments: `{ "a" : 1 }`},
		}},
	}})
	require.NoError(t, err)
	var sent struct {
		Messages []struct {
			ToolCalls []struct {
				Function struct {
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(body, &sent))
	require.Len(t, sent.Messages, 2)
	require.Len(t, sent.Messages[1].ToolCalls, 3)
	assert.Equal(t, "{}", sent.Messages[1].ToolCalls[0].Function.Arguments)
	assert.Equal(t, "{}", sent.Messages[1].ToolCalls[1].Function.Arguments)
	assert.Equal(t, `{ "a" : 1 }`, sent.Messages[1].ToolCalls[2].Function.Arguments, "arguments the model sent are not rewritten")
}

// A route that replays reasoning sends reasoning_content on every
// assistant message, empty for a turn without any, and on no other
// message; the default route sends the bytes it sent before a message
// could carry reasoning (ADR-0426 (proposed) §SD2, §SD3).
func TestARouteDecidesWhetherReasoningGoesBack(t *testing.T) {
	plain := []Message{
		{Role: ChatRoleUser, Content: "look it up"},
		{Role: ChatRoleAssistant, ToolCalls: []ToolCall{{Id: "c1", Name: "read", Arguments: "{}"}}},
		{Role: ChatRoleTool, ToolCallId: "c1", Content: "found"},
		{Role: ChatRoleAssistant, Content: "it is there"},
		{Role: ChatRoleUser, Content: "thanks"},
	}
	reasoned := append([]Message(nil), plain...)
	reasoned[1].Reasoning = "a lookup is needed"
	req := func(ms []Message) CompletionRequest { return CompletionRequest{ModelId: "m", Messages: ms} }

	before, err := DefaultRoute().Encode(req(plain))
	require.NoError(t, err)
	def, err := DefaultRoute().Encode(req(reasoned))
	require.NoError(t, err)
	assert.Equal(t, string(before), string(def), "the default route leaves reasoning out")
	assert.NotContains(t, string(def), "reasoning_content")

	body, err := Route{ReasoningReplay: ReasoningReplayAll}.Encode(req(reasoned))
	require.NoError(t, err)
	var sent struct {
		Messages []map[string]any `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(body, &sent))
	require.Len(t, sent.Messages, 5)
	assert.Equal(t, "a lookup is needed", sent.Messages[1]["reasoning_content"])
	assert.Equal(t, "", sent.Messages[3]["reasoning_content"], "a turn without reasoning carries the member empty")
	for _, i := range []int{0, 2, 4} {
		assert.NotContains(t, sent.Messages[i], "reasoning_content", "only assistant messages carry it")
	}
}
