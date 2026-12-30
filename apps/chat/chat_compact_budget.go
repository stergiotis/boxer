package chat

import (
	"maps"
	"math"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
)

// What a summary may write. A provider counts a model's reasoning into the
// call's output ceiling, so a model that reasons before it answers can spend
// a summary's whole ceiling before the first word of it. The lane says how
// much its model may reason beside a summary
// (llm.LaneDescription.SummaryReasoningTokens): that much is added to the
// ceiling, and the server is told to end the reasoning there. The plan still
// counts the profile's SummaryTokens for the summary, and the summariser is
// told a length under it (lengthNote). Nothing else holds the text to that: a
// model that reasons less than it may can write a longer one, and the next
// compaction then comes sooner.

// summaryReasoningShare bounds the allowance: at most one part in this many
// of the lane's context, so that a small context keeps room for the history
// the summary is of.
const summaryReasoningShare = 8

// Where the whole request leaves less room than the allowance, the reasoning
// is shortened to the room: to no less than minSummaryReasoning, and
// summaryEstimateMargin short of the context, whose use is an estimate.
const (
	minSummaryReasoning   = 512
	summaryEstimateMargin = 512
)

// summaryBudget is what one call of the summariser may write, in tokens.
type summaryBudget struct {
	// text is the summary's, reasoning what may come before it; zero
	// reasoning sends the server no budget.
	text, reasoning int64
}

// summaryBudgetOf is the budget under the constants on a lane that allows
// reasoning tokens, in a context of context tokens, 0 for unknown.
func summaryBudgetOf(c projection.Constants, reasoning int32, context int32) (b summaryBudget) {
	b = summaryBudget{text: c.SummaryTokens, reasoning: int64(max(reasoning, 0))}
	if context > 0 {
		b.reasoning = min(b.reasoning, int64(context)/summaryReasoningShare)
	}
	return
}

// ceiling is the call's output ceiling: the reasoning and the summary.
func (inst summaryBudget) ceiling() int32 { return int32(min(inst.text+inst.reasoning, math.MaxInt32)) }

// lengthNote tells the summariser how long its summary may be, since one cut
// at the ceiling is not kept (errSummaryCut). A word is counted at two
// tokens, more than prose takes: a summary is dense in names, ids and
// numbers. The reasoning is no room for the summary, so it is not counted.
func (inst summaryBudget) lengthNote() string {
	words := max(inst.text/2/50*50, 50)
	return "Write at most " + strconv.FormatInt(words, 10) + " words: a longer summary is cut off, and then none of it is kept."
}

// extra is have with the reasoning budget in it; have itself for a lane
// that allows none.
func (inst summaryBudget) extra(have map[string]any) (out map[string]any) {
	if inst.reasoning <= 0 {
		return have
	}
	out = maps.Clone(have)
	if out == nil {
		out = map[string]any{}
	}
	out[llm.ReasoningBudgetField] = inst.reasoning
	return
}

// summaryReasoning is lane's reasoning allowance for a summary, 0 before the
// host has described its lanes.
func (inst *coordinator) summaryReasoning(lane string) int32 {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.lanes[lane].summaryReasoning
}
