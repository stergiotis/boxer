package openaichat

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sse writes one event per payload, as a streaming endpoint does.
func sse(w http.ResponseWriter, payloads ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, p := range payloads {
		_, _ = w.Write([]byte("data: " + p + "\n\n"))
	}
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
}

// ADR-0286 §SD1: a recorded stream — content, reasoning, two tool calls in
// fragments and a usage chunk — assembles into the response the plain
// call gives, and the deltas hand the pieces on as they come.
func TestCompleteStreamAssemblesTheResponseAndHandsOnDeltas(t *testing.T) {
	var sawStream atomic.Bool
	c := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			sawStream.Store(true)
		}
		sse(w,
			`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"let me "}}]}`,
			`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"reasoning_content":"think"}}]}`,
			`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
			`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":", world"}}]}`,
			`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"get_state","arguments":""}}]}}]}`,
			`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"win"}}]}}]}`,
			`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"dow\":1}"}},{"index":1,"id":"t2","type":"function","function":{"name":"get_map","arguments":"{}"}}]}}]}`,
			`{"id":"c1","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"id":"c1","model":"m","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"completion_tokens_details":{"reasoning_tokens":3}}}`,
		)
	})
	var deltas []Delta
	resp, err := c.CompleteStream(context.Background(), userReq("m"), func(d Delta) { deltas = append(deltas, d) })
	require.NoError(t, err)
	assert.True(t, sawStream.Load(), "the stream is asked for")
	assert.Equal(t, "Hello, world", resp.Content)
	assert.Equal(t, "let me think", resp.Reasoning)
	assert.Equal(t, "tool_calls", resp.FinishReason)
	assert.Equal(t, []ToolCall{{Id: "t1", Name: "get_state", Arguments: `{"window":1}`}, {Id: "t2", Name: "get_map", Arguments: "{}"}}, resp.ToolCalls)
	assert.Equal(t, int32(11), resp.InputTokens)
	assert.Equal(t, int32(7), resp.OutputTokens)
	assert.True(t, resp.ReasoningTokens.Has)
	assert.Equal(t, int32(3), resp.ReasoningTokens.Val)
	assert.Equal(t, "c1", resp.Id)
	assert.Equal(t, []Delta{{Reasoning: "let me "}, {Reasoning: "think"}, {Content: "Hello"}, {Content: ", world"}, {ToolCall: "get_state"}, {ToolCall: "get_map"}}, deltas)
}

// An endpoint that rejects `stream` is asked once more for the plain call,
// and the caller sees no delta.
func TestCompleteStreamFallsBackWhenTheEndpointRefusesToStream(t *testing.T) {
	var calls atomic.Int32
	c := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"the stream parameter is not supported","type":"invalid_request_error"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"p1","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"plain"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	})
	deltas := 0
	resp, err := c.CompleteStream(context.Background(), userReq("m"), func(Delta) { deltas++ })
	require.NoError(t, err)
	assert.Equal(t, "plain", resp.Content)
	assert.Equal(t, int32(2), calls.Load())
	assert.Zero(t, deltas)
}

// A stream that ends early is the plain call's incomplete completion: the
// content so far, marked.
func TestCompleteStreamMarksAnAnswerCutShort(t *testing.T) {
	c := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`{"id":"c2","model":"m","choices":[{"index":0,"delta":{"content":"partial"}}]}`,
			`{"id":"c2","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
		)
	})
	resp, err := c.CompleteStream(context.Background(), userReq("m"), nil)
	require.True(t, errors.Is(err, ErrIncompleteCompletion), "%v", err)
	assert.Equal(t, "partial", resp.Content)
	assert.Equal(t, "length", resp.FinishReason)
}

// A keep-alive comment and a multi-line data field are read as the
// protocol says; an error chunk is the call's error.
func TestCompleteStreamReadsCommentsAndErrorChunks(t *testing.T) {
	c := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(": keep-alive\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"c3\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"a\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"error\":{\"message\":\"out of memory\",\"type\":\"server_error\"}}\n\n"))
	})
	_, err := c.CompleteStream(context.Background(), userReq("m"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "out of memory")
}

// A request's Headers reach the endpoint on the plain call and the stream
// alike, and cannot replace the client's own Authorization.
func TestCompletionRequestHeadersReachTheEndpoint(t *testing.T) {
	var session, auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session.Store(r.Header.Get("X-Session"))
		auth.Store(r.Header.Get("Authorization"))
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			sse(w, `{"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
			return
		}
		_, _ = w.Write([]byte(`{"id":"c1","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL+"/", "key")
	require.NoError(t, err)
	req := userReq("m")
	req.Headers = map[string]string{"X-Session": "conv-1", "Authorization": "Bearer forged"}

	_, err = c.Complete(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, "conv-1", session.Load())
	assert.Equal(t, "Bearer key", auth.Load())

	session.Store("")
	_, err = c.CompleteStream(context.Background(), req, nil)
	require.NoError(t, err)
	assert.Equal(t, "conv-1", session.Load())
	assert.Equal(t, "Bearer key", auth.Load())
}

// streamedCalls is what a stream of these tool_calls fragments, one chunk
// each, assembles into, and the names its deltas gave.
func streamedCalls(t *testing.T, fragments ...string) (calls []ToolCall, named []string) {
	t.Helper()
	c := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		chunks := make([]string, 0, len(fragments)+1)
		for _, f := range fragments {
			chunks = append(chunks, `{"choices":[{"index":0,"delta":{"tool_calls":[`+f+`]}}]}`)
		}
		sse(w, append(chunks, `{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)...)
	})
	resp, err := c.CompleteStream(context.Background(), userReq("m"), func(d Delta) {
		if d.ToolCall != "" {
			named = append(named, d.ToolCall)
		}
	})
	require.NoError(t, err)
	calls = resp.ToolCalls
	return
}

// A provider that sends no index still gives each call of a reply apart,
// whether the calls share a chunk, carry an id or arrive in fragments.
func TestStreamedCallsWithoutAnIndexStayApart(t *testing.T) {
	two := []ToolCall{{Id: "a", Name: "read", Arguments: `{"p":1}`}, {Id: "b", Name: "read", Arguments: `{"p":2}`}}
	anonymous := []ToolCall{{Name: "read", Arguments: `{"p":1}`}, {Name: "read", Arguments: `{"p":2}`}}
	cases := []struct {
		name      string
		fragments []string
		want      []ToolCall
	}{
		{"one chunk", []string{`{"id":"a","function":{"name":"read","arguments":"{\"p\":1}"}},{"id":"b","function":{"name":"read","arguments":"{\"p\":2}"}}`}, two},
		{"a chunk each", []string{`{"id":"a","function":{"name":"read","arguments":"{\"p\":1}"}}`, `{"id":"b","function":{"name":"read","arguments":"{\"p\":2}"}}`}, two},
		{"fragments without an id", []string{`{"id":"a","function":{"name":"read","arguments":"{\"p\""}}`, `{"function":{"arguments":":1}"}}`,
			`{"id":"b","function":{"name":"read","arguments":"{\"p\""}}`, `{"function":{"arguments":":2}"}}`}, two},
		{"interleaved by id", []string{`{"id":"a","function":{"name":"read","arguments":"{\"p\""}}`, `{"id":"b","function":{"name":"read","arguments":"{\"p\""}}`,
			`{"id":"a","function":{"arguments":":1}"}}`, `{"id":"b","function":{"arguments":":2}"}}`}, two},
		{"neither index nor id", []string{`{"function":{"name":"read","arguments":"{\"p\":1}"}},{"function":{"name":"read","arguments":"{\"p\":2}"}}`}, anonymous},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls, named := streamedCalls(t, tc.fragments...)
			assert.Equal(t, tc.want, calls)
			assert.Equal(t, []string{"read", "read"}, named)
		})
	}
}

// A call's extra content is kept as it came, on the call it came with,
// also when it arrives after the call's name.
func TestAStreamedCallKeepsItsExtraContent(t *testing.T) {
	calls, _ := streamedCalls(t,
		`{"id":"a","function":{"name":"read","arguments":"{}"},"extra_content":{"google":{"thought_signature":"AbC+/w=="}}},{"id":"b","function":{"name":"read","arguments":"{}"},"extra_content":null}`)
	assert.Equal(t, []ToolCall{{Id: "a", Name: "read", Arguments: "{}", ExtraContent: `{"google":{"thought_signature":"AbC+/w=="}}`}, {Id: "b", Name: "read", Arguments: "{}"}}, calls)

	calls, _ = streamedCalls(t,
		`{"index":0,"id":"a","function":{"name":"read","arguments":"{"}}`, `{"index":0,"function":{"arguments":"}"},"extra_content":{"x":1}}`)
	assert.Equal(t, []ToolCall{{Id: "a", Name: "read", Arguments: "{}", ExtraContent: `{"x":1}`}}, calls)
}

func TestCompleteStreamRejectsOutOfRangeToolCallIndex(t *testing.T) {
	for _, tc := range []struct {
		name  string
		index string
	}{
		{name: "negative", index: "-1"},
		{name: "huge", index: "99999999"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
				sse(w, `{"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":`+tc.index+`,"id":"t1","function":{"name":"f","arguments":"{}"}}]}}]}`)
			})
			_, err := c.CompleteStream(context.Background(), userReq("m"), nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "out of range")
		})
	}
}
