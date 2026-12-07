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
// the connection, an HTTP/2 stream failed, or the stream stopped in the
// middle of a chunk. The model has not answered, and the request holds
// all a call needs, so the same request is sent again in the same round.
// No note is written: the model never saw the lost call. The round is not
// used, and the time the lost call took counts toward the turn.

// TransportRetriesEnv is how many times in a row a turn sends a request
// again after it was lost in transport.
var TransportRetriesEnv = env.NewInt(env.Spec{
	Name:        "BOXER_CHAT_TRANSPORT_RETRIES",
	Default:     "0",
	Description: "how many times in a row a chat turn sends a model request again, unchanged and in the same round, after the call was lost in transport (the request did not go out, the connection was reset, an HTTP/2 stream failed, or the reply stream broke off in the middle of a chunk); no note is written and no round is used, the wait before each resend grows from 2 s to at most 30 s, and 0 ends the turn at the first such call",
	Category:    env.CategoryE("boxer-chat"),
})

// transportMarks are the openaichat client's prefixes of a call lost in
// transport; the service hands them over in the call error's reason.
var transportMarks = []string{"http do: ", "read stream: ", "read body: ", "decode stream chunk: "}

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

// transportWait is the wait before the resend after that many lost calls
// in a row.
func transportWait(lost int) time.Duration {
	d := 2 * time.Second << min(lost, 4)
	return min(d, 30*time.Second)
}

// retryTransport says whether the round sends its request again after a
// call that failed with err, and waits before it does: it does when the
// call was lost in transport, fewer than the limit were lost in a row
// before it, and the turn has not been cancelled.
func retryTransport(ctx context.Context, err error, lost int, conversation string) bool {
	if !transportLost(err) || lost >= int(max(TransportRetriesEnv.Get(), 0)) || ctx.Err() != nil {
		return false
	}
	wait := transportWait(lost)
	log.Warn().Err(err).Str("conversation", conversation).Int("lost", lost+1).Dur("wait", wait).Msg("chat: a model call was lost in transport; the request is sent again")
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
