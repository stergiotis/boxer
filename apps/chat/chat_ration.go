package chat

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/ration"
	"github.com/stergiotis/boxer/public/keelson/runtime/moderator"
)

// A model call the host's metering rules refuse for a rate (ADR-0300 §SD5,
// ration.RefusalWait) never reached the provider, and the refusal says when
// the next may go out. The turn waits that long and sends the same request
// again in the same round, with no note and no round used: a window the
// moderator slows (ADR-0302 §SD4) is then slow, where before every such
// refusal ended the turn. The running step counts the wait down, and Cancel
// ends it. A refusal that says to stop — a spent budget, a deny rule — is
// not waited out.

const (
	// rationWaitMax is the longest wait a turn sits out. A rolling window
	// of a minute, as the moderator's Slow rule has, frees a call within
	// two; a longer wait is told to the person instead.
	rationWaitMax = 3 * time.Minute
	// rationWaitsMax bounds the waits in a row for one call: others on the
	// same account, such as sub-runs, may take each call that comes free.
	rationWaitsMax = 5
	// rationWaitUntimed is the wait where the moderator's rule names no
	// time: the calls that spend it are still in flight, so the ledger
	// cannot say when they leave the window.
	rationWaitUntimed = 10 * time.Second
)

// rationWait is how long to wait before a call refused with err is sent
// again; ok is false for an error that is not waited out.
func rationWait(err error) (wait time.Duration, refused *llm.RefusedError, ok bool) {
	if !errors.As(err, &refused) || refused.Refusal != ration.RefusalWait {
		return
	}
	wait = refused.RetryAfter
	if wait <= 0 && byModerator(refused.Rule) {
		wait = rationWaitUntimed
	}
	// Any other refusal without a time may be of a call that has already
	// waited in the queue up to its deadline.
	return wait, refused, wait > 0 && wait <= rationWaitMax
}

// pacedCall makes a model call, waiting out the refusals that say when to
// try again. A turn cancelled during a wait ends with the context's error.
func (inst *coordinator) pacedCall(ctx context.Context, call func() (llm.Response, error)) (res llm.Response, err error) {
	for waits := 0; ; waits++ {
		res, err = call()
		wait, refused, ok := rationWait(err)
		if !ok || waits >= rationWaitsMax {
			return
		}
		log.Info().Str("conversation", inst.conversation).Str("rule", refused.Rule).Dur("wait", wait).
			Msg("chat: the host's rate rule holds a model call; the request is sent again after the wait")
		if werr := inst.sitOut(ctx, wait, holdWords(refused)); werr != nil {
			return res, werr
		}
	}
}

// sitOut waits, with the running step saying why and until when.
func (inst *coordinator) sitOut(ctx context.Context, wait time.Duration, why string) (err error) {
	inst.steps.hold(why, time.Now().Add(wait))
	defer inst.steps.resume()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// byModerator says the host's built-in moderator set the rule.
func byModerator(rule string) bool { return strings.HasPrefix(rule, moderator.RulePrefix) }

// holdWords is why a call is held, for the running step's line.
func holdWords(refused *llm.RefusedError) string {
	if byModerator(refused.Rule) {
		return "slowed by the moderator"
	}
	return "held by a rate limit of this host"
}

// refusalWords is a refusal as the failed bubble says it: who refused, why
// and until when. The rule in full stays in the failure's details. A
// refusal no metering rule made speaks for itself.
func refusalWords(refused *llm.RefusedError, now time.Time) (s string) {
	if refused.Refusal == ration.RefusalNone {
		return refused.Reason
	}
	until := ""
	if refused.RetryAfter > 0 {
		at := now.Add(refused.RetryAfter)
		format := "15:04:05"
		if refused.RetryAfter >= 12*time.Hour {
			format = "2006-01-02 15:04"
		}
		until = "; the next call may go out at " + at.Format(format)
	}
	if !byModerator(refused.Rule) {
		return "a usage rule of this host held the model call back" + until + " (" + refused.Reason + ")"
	}
	did := "stopped this window's model calls for a while"
	if refused.Refusal == ration.RefusalWait {
		did = "slowed this window's model calls"
	}
	return "the host's moderator, which watches for loops, " + did + moderatorWhy(refused.Reason) + until
}

// moderatorWhy is the signal behind a moderator's rule in plain words,
// empty for one it does not know. The rule's reason opens with the
// signal's name.
func moderatorWhy(reason string) string {
	for _, k := range []struct {
		signal moderator.SignalE
		words  string
	}{
		{moderator.SignalRepeat, "the model made the same call several times"},
		{moderator.SignalRounds, "a turn took many rounds of model calls"},
		{moderator.SignalContext, "a turn nearly filled the model's context"},
		{moderator.SignalErrors, "several calls in a row were refused or failed"},
	} {
		if strings.Contains(reason, " — "+k.signal.String()+": ") {
			return " because " + k.words
		}
	}
	return ""
}
