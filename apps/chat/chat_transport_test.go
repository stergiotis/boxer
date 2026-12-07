package chat

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/config/env/envtest"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
)

func TestTransportLost(t *testing.T) {
	for _, c := range []struct {
		err  error
		lost bool
	}{
		{&llm.CallError{Kind: "other", Reason: "read stream: read tcp 10.0.0.2:1->10.0.0.1:8733: read: connection reset by peer"}, true},
		{&llm.CallError{Kind: "other", Reason: `http do: Post "https://example.org/v1/chat/completions": stream error: stream ID 5; PROTOCOL_ERROR; received from peer`}, true},
		{&llm.CallError{Kind: "other", Reason: "decode stream chunk: jsontext: unexpected EOF"}, true},
		{fmt.Errorf("model call: %w", &llm.CallError{Kind: "other", Reason: "read body: unexpected EOF"}), true},
		{&llm.CallError{Kind: "bad_request", Reason: "openaichat: non-2xx response with an API error: HTTP 400: Provider returned error"}, false},
		{&llm.CallError{Kind: "server", Reason: "http do: whatever"}, false},
		{&llm.CallError{Kind: "other", Reason: "the provider ended the answer early"}, false},
		{&llm.RefusedError{Reason: "read stream: no"}, false},
		{errors.New("read stream: plain"), false},
	} {
		require.Equal(t, c.lost, transportLost(c.err), c.err.Error())
	}
}

func TestTransportWait(t *testing.T) {
	require.Equal(t, 2*time.Second, transportWait(0))
	require.Equal(t, 4*time.Second, transportWait(1))
	require.Equal(t, 30*time.Second, transportWait(4))
	require.Equal(t, 30*time.Second, transportWait(40))
}

func TestRetryTransportLimitAndCancel(t *testing.T) {
	lost := &llm.CallError{Kind: "other", Reason: "read stream: connection reset by peer"}
	envtest.Set(t, TransportRetriesEnv, "0")
	require.False(t, retryTransport(context.Background(), lost, 0, "c"))
	envtest.Set(t, TransportRetriesEnv, "2")
	require.False(t, retryTransport(context.Background(), lost, 2, "c"))
	require.True(t, retryTransport(context.Background(), lost, 0, "c"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.False(t, retryTransport(ctx, lost, 0, "c"))
}
