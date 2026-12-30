package chat

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// A call cut at its ceiling. A provider ends a call that has written as
// many tokens as one call may. A model that reasons can get there before it
// has written an answer or a tool call, and then the call hands the turn
// nothing to go on with: left alone that stops the turn, and a stopped
// turn's work is not resent. A model that thinks aloud in its answer gets
// there with text and no tool call: left alone that text, cut where the
// ceiling fell, is the turn's answer. With retries set the turn goes on
// instead: what the call wrote is not kept, a note tells the model what
// happened, and the next round asks it again. The cut call has used a
// round of the turn.
//
// A call that ends of itself with neither text nor a tool call is the same
// case with another finish reason: a model that reasons can write its tool
// call, or its answer, inside its reasoning and then stop. There is no
// answer in it either, so it is asked again under the same limit; past the
// limit the turn stops, where an empty text would have stood as its answer.

// CutRetriesEnv is how many calls in a row a turn asks again after a cut.
// It is a limit of the profile.
var CutRetriesEnv = env.NewInt(env.Spec{
	Name:        "BOXER_CHAT_CUT_RETRIES",
	Default:     "0",
	Description: "how many times in a row a chat turn asks the model again after the provider ended a call at the output ceiling (finish_reason length) without a tool call, whether it had only reasoned by then or was writing an answer: each time what the call wrote is not kept, a note tells the model that the call was cut and to reason briefly, and the next round asks again; a cut call uses a round of the turn, the turn's last round is not asked again, and 0 stops the turn at the first such call that holds no text and takes the cut text of one that does as the answer; a call that ended of itself with neither text nor a tool call counts as one that holds no text",
	Category:    env.CategoryE("boxer-chat"),
})

// cutNoteName names the note of a cut call.
const cutNoteName = "cut"

// cutNote is the note's text after a call cut at that many output tokens,
// zero where the provider did not say how many: one that held text, which
// is not kept, or one that had only reasoned.
func cutNote(tokens int32, text bool) (s string) {
	s = "Your last answer was cut off"
	if tokens > 0 {
		s += " after " + strconv.FormatInt(int64(tokens), 10) + " output tokens, the most one call may write,"
	} else {
		s += " at the most one call may write,"
	}
	if text {
		return s + " before it was finished, and none of it is kept. Do not think aloud in your answer: reason briefly, in smaller steps, then call a tool or give your answer."
	}
	return s + " before it held an answer or a tool call: it was reasoning only, and that reasoning is lost. Reason briefly this time, in smaller steps, then call a tool or give your answer."
}

// emptyNote is the note's text after a call that ended of itself and held
// neither text nor a tool call; reasoned says it held reasoning.
func emptyNote(reasoned bool) (s string) {
	s = "Your last answer was empty: it held no text and no tool call"
	if reasoned {
		return s + ", only reasoning, and that reasoning is lost. A tool call or an answer written inside your reasoning reaches nobody. Finish your reasoning first, then call the tool or give your answer."
	}
	return s + ". Call a tool or give your answer."
}

// emptyStopped is why a turn stopped whose model gave no answer.
const emptyStopped = "the model ended its answer without writing one: it held no text and no tool call"

// emptyReply says a reply is one the model ended of itself with nothing to
// hand over: no text, no tool call.
func emptyReply(res llm.Response) bool {
	return !res.Incomplete && len(res.ToolCalls) == 0 && strings.TrimSpace(res.Content) == ""
}

// cutEnd says a finish reason is the provider's for a call that reached its
// output ceiling. A filter's is not one: asking again would meet the filter
// again.
func cutEnd(finish string) bool { return finish == "length" || finish == "max_tokens" }

// cutOff says a failed model call is one the provider ended at its output
// ceiling with nothing to hand over, and after how many output tokens.
func cutOff(err error) (tokens int32, cut bool) {
	var failed *llm.CallError
	if !errors.Is(err, openaichat.ErrIncompleteCompletion) || !errors.As(err, &failed) || !cutEnd(failed.FinishReason) {
		return
	}
	return failed.OutputTokens, true
}

// cutShort says a reply is one the provider ended at its output ceiling
// while the model wrote text: it calls no tool, so the text would stand as
// the turn's answer, cut where the ceiling fell.
func cutShort(res llm.Response) (tokens int32, cut bool) {
	if !res.Incomplete || !cutEnd(res.FinishReason) || len(res.ToolCalls) > 0 {
		return
	}
	return res.OutputTokens, true
}

// cutRetries is the run's limit: that of the profile it is pinned to, or
// what the variable says before it has one.
func (inst *coordinator) cutRetries() int {
	inst.mu.Lock()
	p := inst.profile
	inst.mu.Unlock()
	if p.Id == "" {
		return int(max(CutRetriesEnv.Get(), 0))
	}
	return p.CutRetries
}

// retryCut says whether the turn goes on after a model call that gave it
// nothing to keep, one cut at its ceiling or an empty one: it does when
// fewer than the limit were such calls in a row before it and the round is
// not the turn's last, and then the note is written for the next round to
// send.
func (inst *coordinator) retryCut(ctx context.Context, w *agentrun.Writer, turn string, note string, cuts int, lastRound bool) (again bool, err error) {
	if lastRound || cuts >= inst.cutRetries() {
		return
	}
	if _, err = inst.append(ctx, w, agentrun.Entry{Kind: agentrun.KindNote, Name: cutNoteName, Form: contextFormNotice.String(), Body: note, Turn: turn, Label: harnessLabel()}); err != nil {
		return
	}
	return true, nil
}
