package projection

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// A reply's calls come out of the journal as the model made them, the
// provider's extra content byte for byte, and a call without any is stored
// without the member.
func TestARepliesCallsKeepTheirExtraContent(t *testing.T) {
	calls := []openaichat.ToolCall{
		{Id: "a", Name: "read", Arguments: `{"p":1}`, ExtraContent: `{"z": 1, "google": {"thought_signature":"AbC+/w=="}}`},
		{Id: "b", Name: "read", Arguments: `{"p":2}`},
	}
	assert.Equal(t, calls, ParseCalls(CallsBody(calls)))
	assert.Equal(t, `[{"Arguments":"{}","Id":"b","Name":"read"}]`, CallsBody([]openaichat.ToolCall{{Id: "b", Name: "read", Arguments: "{}"}}))

	b := Fold([]agentrun.Entry{
		{Ordinal: 1, Kind: agentrun.KindUser, Role: RoleUser, Body: "go", Turn: "t1"},
		{Ordinal: 2, Kind: agentrun.KindReply, Key: "r", Role: RoleAssistant, Calls: CallsBody(calls), Turn: "t1"},
	}, order)
	msgs, err := Encode(b, nil)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)
	assert.Equal(t, calls, msgs[len(msgs)-1].ToolCalls)
}
