package openaichat

import (
	"math"

	"github.com/stergiotis/boxer/public/functional/option"
)

// How a server's state served a completion's prompt, the closed set of
// [ServerAccount.Served].
const (
	// ServedHeld says the conversation's state was in place and the prompt
	// continued it.
	ServedHeld = "held"
	// ServedRestored says the state was brought back from where the server
	// had put it aside.
	ServedRestored = "restored"
	// ServedRead says no state served the prompt: the server read it again.
	ServedRead = "read"
)

// ServerAccount is what a server said about its own work on one completion,
// beyond the token counts of the answer's usage.
//
// It is read from two optional members of the answer:
//
//   - `timings`, the member the llama.cpp server puts into an answer:
//     `prompt_n` and `prompt_ms` are the prompt tokens the server read and
//     the time it took, `predicted_n` and `predicted_ms` the tokens it
//     answered with and their time, `cache_n` the prompt tokens it took
//     from its cache.
//   - `state`, for what neither that member nor the usage carries:
//     `served` (one of ServedHeld, ServedRestored, ServedRead), `source`
//     (where reused tokens came from), `place` (why the completion got the
//     place in the server it got), `evicted_tokens` (tokens of another
//     state given up for it) and `queue_ms` (how long it waited for a
//     place).
//
// A streamed answer carries both in the chunk that carries its usage. Every
// field is absent when the server sent none, which is not the same as zero.
// Source and Place are the server's own words and are kept as given.
type ServerAccount struct {
	Served        option.Option[string]
	Source        option.Option[string]
	Place         option.Option[string]
	EvictedTokens option.Option[int32]
	QueueMs       option.Option[int64]
	ReadTokens    option.Option[int32]
	ReadMs        option.Option[int64]
	AnswerTokens  option.Option[int32]
	AnswerMs      option.Option[int64]
	CacheTokens   option.Option[int32]
}

// IsZero says the server reported nothing.
func (inst ServerAccount) IsZero() bool { return inst == ServerAccount{} }

// wireTimings is the llama.cpp server's `timings` member, as far as it is
// read. The times are fractional milliseconds on the wire.
type wireTimings struct {
	PromptN     *int32   `json:"prompt_n,omitempty"`
	PromptMs    *float64 `json:"prompt_ms,omitempty"`
	PredictedN  *int32   `json:"predicted_n,omitempty"`
	PredictedMs *float64 `json:"predicted_ms,omitempty"`
	CacheN      *int32   `json:"cache_n,omitempty"`
}

// wireState is the `state` member [ServerAccount] specifies.
type wireState struct {
	Served        *string  `json:"served,omitempty"`
	Source        *string  `json:"source,omitempty"`
	Place         *string  `json:"place,omitempty"`
	EvictedTokens *int32   `json:"evicted_tokens,omitempty"`
	QueueMs       *float64 `json:"queue_ms,omitempty"`
}

// serverAccount reads the two members into an account. A served value
// outside the closed set, a negative count and a time that is negative or
// not a number are dropped as not reported.
func serverAccount(t *wireTimings, s *wireState) (a ServerAccount) {
	if t != nil {
		a.ReadTokens, a.ReadMs = countOf(t.PromptN), millisOf(t.PromptMs)
		a.AnswerTokens, a.AnswerMs = countOf(t.PredictedN), millisOf(t.PredictedMs)
		a.CacheTokens = countOf(t.CacheN)
	}
	if s != nil {
		if s.Served != nil {
			switch *s.Served {
			case ServedHeld, ServedRestored, ServedRead:
				a.Served = option.Some(*s.Served)
			}
		}
		a.Source, a.Place = wordOf(s.Source), wordOf(s.Place)
		a.EvictedTokens, a.QueueMs = countOf(s.EvictedTokens), millisOf(s.QueueMs)
	}
	return
}

func countOf(n *int32) (o option.Option[int32]) {
	if n != nil && *n >= 0 {
		o = option.Some(*n)
	}
	return
}

func millisOf(ms *float64) (o option.Option[int64]) {
	if ms != nil && *ms >= 0 && !math.IsInf(*ms, 0) && !math.IsNaN(*ms) && *ms < math.MaxInt64/2 {
		o = option.Some(int64(math.Round(*ms)))
	}
	return
}

// wordOf keeps a server's word when it is one: not empty, and short enough
// to be a label rather than a text.
func wordOf(s *string) (o option.Option[string]) {
	if s != nil && *s != "" && len(*s) <= 64 {
		o = option.Some(*s)
	}
	return
}
