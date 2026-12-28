package chat

import (
	"errors"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/tokenmeter"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// A summary in parts (ADR-0428 §SD5). The summariser's request
// carries the whole history, so it fits only a lane that can hold the
// history: not after a migration to a lane with a smaller context, nor
// after one round that brought more than the trigger leaves. Then the span
// is read in parts that fit, each with the summary so far, on the same lane.
// The parts are requests of their own, without the conversation's head and
// tools: there is no prefix a server could have kept, and the room goes to
// the history. Each has its intent, request and outcome in the journal, and
// the outcome holds the summary so far, which nothing else would keep.

const (
	// partsWhole is how many parts a span may make with its tool results
	// whole; past it the long ones are read as stubs.
	partsWhole = 8
	// partFillPercent is how much of the room a part fills, counted at
	// four bytes a token: the rest is for text that is denser.
	partFillPercent = 75
)

// errPartRoom is a context that leaves no room to read a part in.
var errPartRoom = errors.New("the model's context leaves no room to read the conversation even in parts")

// wholeBudget is the budget of the summariser's whole request, the one that
// extends the turn's, in the lane's context; not ok when the request does
// not fit with its answer. Reasoning that does not fit is shortened, down to
// minSummaryReasoning, before the request is given up for parts, which a
// server reads without the prefix it holds. A lane whose context is unknown
// is taken to hold the request.
func wholeBudget(plan projection.Plan, instruction string, budget summaryBudget, context int32) (b summaryBudget, ok bool) {
	if context <= 0 {
		return budget, true
	}
	room := int64(context) - plan.Estimated - tokenmeter.Estimate([]openaichat.Message{{Content: instruction}}) - budget.text
	if budget.reasoning <= room {
		return budget, true
	}
	if room -= summaryEstimateMargin; room < minSummaryReasoning {
		return budget, false
	}
	budget.reasoning = room
	return budget, true
}

// partMessages are part number n of about total, with the summary so far.
func partMessages(run string, soFar string, part string, n int, total int, budget summaryBudget) []openaichat.Message {
	text := ""
	if soFar != "" {
		text = "The summary so far:\n" + projection.RecalledCompaction(run, soFar) + "\n\n"
	}
	text += "Part " + strconv.Itoa(n) + " of " + strconv.Itoa(total) + ":\n" + projection.RecalledCompaction(run, part) + "\n\nWrite the summary of everything so far. " + budget.lengthNote()
	return []openaichat.Message{{Role: openaichat.ChatRoleSystem, Content: summariserPartsNote}, {Role: openaichat.ChatRoleUser, Content: text}}
}

// partBytes is how many bytes a part may hold on a lane of context tokens:
// what the instruction, the summary so far and the answer with its
// reasoning leave. The summary so far was an answer under the same ceiling,
// and a model that reasoned little may have filled it with text.
func partBytes(context int32, budget summaryBudget) (n int) {
	frame := tokenmeter.Estimate(partMessages("18446744073709551615", "-", "", 999, 999, budget))
	return int((int64(context) - frame - 2*int64(budget.ceiling())) * 4 * partFillPercent / 100)
}

// partsOf is the plan's span as the pieces a lane of context tokens reads
// and the bytes of a part; not ok when there is no room for one.
func partsOf(plan projection.Plan, c projection.Constants, budget summaryBudget, context int32) (pieces []projection.Piece, size int, ok bool) {
	if size = partBytes(context, budget); size < projection.MinPartBytes {
		return
	}
	pieces = projection.SpanPieces(plan.Previous, plan.Span, 0)
	if projection.CountParts(pieces, size) > partsWhole {
		pieces = projection.SpanPieces(plan.Previous, plan.Span, c.ElideMinBytes)
	}
	return pieces, size, true
}

// summariseInParts reads the plan's span in parts and returns the last
// answer, whose content is the summary of all of them, with the tokens of
// every part's call summed. ask is the whole request's: its route, labels
// and limits stay. cerr is why there is no summary; err a journal that
// refused a write.
func (inst *coordinator) summariseInParts(s *requestState, plan projection.Plan, c projection.Constants, budget summaryBudget, ask llm.Request, key string, rl agentrun.Label, context int32, step int) (res llm.Response, cerr error, err error) {
	pieces, size, ok := partsOf(plan, c, budget, context)
	if !ok {
		return res, errPartRoom, nil
	}
	run := projection.RunText(s.w.Run().Id)
	ask.Tools, ask.ToolChoice, ask.ParentCallId, ask.OmitFrom, ask.OmitTo = nil, "", "", 0, 0
	var in, out int32
	soFar := ""
	for n, try := 1, 1; len(pieces) > 0; try++ {
		part, rest := projection.NextPart(pieces, size)
		total := n + projection.CountParts(rest, size)
		inst.steps.rename(step, "summarising part "+strconv.Itoa(n)+" of "+strconv.Itoa(total))
		ask.Messages = partMessages(run, soFar, part, n, total, budget)
		// A name of its own, used once: the part does not continue the
		// conversation, and a server that keeps states by name must not give
		// the conversation's to it.
		ask.SideCall, ask.Final = "summary-"+strconv.Itoa(int(s.w.Len())), true
		if res, cerr, err = inst.askSummary(s, ask, plan, key+"/"+strconv.Itoa(try), "", rl, servedSummaryPart); err != nil {
			return
		}
		if errors.Is(cerr, openaichat.ErrBadRequest) && size/2 >= projection.MinPartBytes {
			// The text is denser than the estimate has it, or the context
			// smaller than the host was told: the same part again, shorter.
			size /= 2
			continue
		}
		if cerr != nil {
			return
		}
		in, out = in+res.InputTokens, out+res.OutputTokens
		soFar, pieces = res.Content, rest
		n++
	}
	res.InputTokens, res.OutputTokens = in, out
	return
}
