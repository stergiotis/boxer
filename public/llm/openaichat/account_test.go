package openaichat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/functional/option"
)

// A server's account of a completion is read from the answer's `timings`
// and `state` members, on the plain call and from the stream's usage chunk
// alike, and both give the same account.
func TestAServersAccountIsReadFromTheAnswer(t *testing.T) {
	const members = `"usage":{"prompt_tokens":120,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":100}},` +
		`"timings":{"prompt_n":20,"prompt_ms":14.6,"predicted_n":7,"predicted_ms":250.2,"cache_n":100,"a_member_of_tomorrow":1},` +
		`"state":{"served":"restored","source":"disk","place":"evict","evicted_tokens":4096,"queue_ms":31000.4}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			sse(w,
				`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`,
				`{"id":"c1","model":"m","choices":[],`+members+`}`)
			return
		}
		_, _ = w.Write([]byte(`{"id":"c1","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],` + members + `}`))
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL+"/", "")
	require.NoError(t, err)

	want := ServerAccount{
		Served: option.Some(ServedRestored), Source: option.Some("disk"), Place: option.Some("evict"),
		EvictedTokens: option.Some(int32(4096)), QueueMs: option.Some(int64(31000)),
		ReadTokens: option.Some(int32(20)), ReadMs: option.Some(int64(15)),
		AnswerTokens: option.Some(int32(7)), AnswerMs: option.Some(int64(250)),
		CacheTokens: option.Some(int32(100)),
	}
	plain, err := c.Complete(context.Background(), userReq("m"))
	require.NoError(t, err)
	assert.Equal(t, want, plain.Account)
	streamed, err := c.CompleteStream(context.Background(), userReq("m"), func(Delta) {})
	require.NoError(t, err)
	assert.Equal(t, want, streamed.Account)
	assert.False(t, plain.Account.IsZero())
}

// A server that says nothing leaves the account empty, and what it says
// outside the specification is not reported: an unknown served value, a
// negative count, a time that is no time, a word that is a text.
func TestAnAccountKeepsOnlyWhatIsSpecified(t *testing.T) {
	assert.True(t, serverAccount(nil, nil).IsZero())

	served, long, neg, nan := "warm", strings.Repeat("x", 65), int32(-1), -3.0
	a := serverAccount(&wireTimings{PromptN: &neg, PromptMs: &nan}, &wireState{Served: &served, Source: &long, EvictedTokens: &neg, QueueMs: &nan})
	assert.True(t, a.IsZero(), "%+v", a)

	zero, zeroMs, held := int32(0), 0.0, ServedHeld
	a = serverAccount(&wireTimings{PromptN: &zero, PromptMs: &zeroMs}, &wireState{Served: &held, EvictedTokens: &zero})
	assert.Equal(t, ServerAccount{Served: option.Some(ServedHeld), EvictedTokens: option.Some(int32(0)),
		ReadTokens: option.Some(int32(0)), ReadMs: option.Some(int64(0))}, a, "a zero the server wrote is a zero, not an absence")
}
