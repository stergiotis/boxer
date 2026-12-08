package chat

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
)

// A call lost in transport. The connection to the provider broke before
// the reply was whole: the request failed to go out, the provider reset
// the connection, an HTTP/2 stream failed, the stream stopped in the
// middle of a chunk, or the provider ended the stream with an error event
// of its own (an aborted operation, an idle timeout upstream). The model has not answered, and the request holds
// all a call needs, so the same request is sent again in the same round.
// No note is written: the model never saw the lost call. The round is not
// used, and the time the lost call took counts toward the turn.
//
// A call the provider refused for its rate (HTTP 429) is sent again the
// same way, after longer waits: the provider asks the caller to slow down.

// TransportRetriesEnv is how many times in a row a turn sends a request
// again after it was lost in transport.
var TransportRetriesEnv = env.NewInt(env.Spec{
	Name:        "BOXER_CHAT_TRANSPORT_RETRIES",
	Default:     "0",
	Description: "how many times in a row a chat turn sends a model request again, unchanged and in the same round, after the call was lost in transport (the request did not go out, the connection was reset, an HTTP/2 stream failed, the reply stream broke off in the middle of a chunk, or the provider ended the stream with an error event); no note is written and no round is used, the wait before each resend grows from 2 s to at most 30 s, and 0 ends the turn at the first such call",
	Category:    env.CategoryE("boxer-chat"),
})

// RateLimitRetriesEnv is how many times in a row a turn sends a request
// again after the provider refused it for its rate.
var RateLimitRetriesEnv = env.NewInt(env.Spec{
	Name:        "BOXER_CHAT_RATE_LIMIT_RETRIES",
	Default:     "0",
	Description: "how many times in a row a chat turn sends a model request again, unchanged and in the same round, after the provider refused the call for its rate (HTTP 429, rate limited); no note is written and no round is used, the wait before each resend grows from 10 s to at most 2 min, and 0 ends the turn at the first such call",
	Category:    env.CategoryE("boxer-chat"),
})

// transportMarks are the openaichat client's prefixes of a call lost in
// transport; the service hands them over in the call error's reason.
var transportMarks = []string{"http do: ", "read stream: ", "read body: ", "decode stream chunk: ", "openaichat: the stream reported an error: "}

// transportLost says a failed model call was lost in transport: a provider
// failure of no named class whose reason is one of the client's transport
// failures. A cancelled or timed-out call is not one.
func transportLost(err error) bool {
	var failed *llm.CallError
	if !errors.As(err, &failed) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if !failed.Unclassified() {
		return false
	}
	for _, m := range transportMarks {
		if strings.HasPrefix(failed.Reason, m) {
			return true
		}
	}
	return false
}

// rateLimited says the provider refused a failed model call for its rate.
func rateLimited(err error) bool {
	var failed *llm.CallError
	return errors.As(err, &failed) && failed.RateLimited()
}

// transportWait is the wait before the resend after that many lost calls
// in a row.
func transportWait(lost int) time.Duration {
	d := 2 * time.Second << min(lost, 4)
	return min(d, 30*time.Second)
}

// rateWait is the wait before the resend after that many calls in a row
// refused for the provider's rate.
func rateWait(lost int) time.Duration {
	d := 10 * time.Second << min(lost, 4)
	return min(d, 2*time.Minute)
}

// retryTransport says whether the round sends its request again after a
// call that failed with err, and waits before it does: it does when the
// call was lost in transport or refused for the provider's rate, fewer
// than that kind's limit failed in a row before it, and the turn has not
// been cancelled.
func retryTransport(ctx context.Context, err error, lost int, conversation string) bool {
	if ctx.Err() != nil {
		return false
	}
	var wait time.Duration
	var what string
	switch {
	case transportLost(err) && lost < int(max(TransportRetriesEnv.Get(), 0)):
		wait, what = transportWait(lost), "chat: a model call was lost in transport; the request is sent again"
	case rateLimited(err) && lost < int(max(RateLimitRetriesEnv.Get(), 0)):
		wait, what = rateWait(lost), "chat: the provider refused a model call for its rate; the request is sent again"
	default:
		return false
	}
	log.Warn().Err(err).Str("conversation", conversation).Int("lost", lost+1).Dur("wait", wait).Msg(what)
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
