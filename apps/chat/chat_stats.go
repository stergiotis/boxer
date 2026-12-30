package chat

// Token and answer statistics of a chat window, and their handover to play
// as ad-hoc datasets (ADR-0240): one row per model call, one per turn, for
// every conversation the window held. The records are kept on the render
// thread; a handover encodes a copy off it.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// AdvancedSeed shows the Analytics panel: the conversation's flow
// (ADR-0412 §SD11), its agent surface (ADR-0283), token and answer
// statistics of the window's conversations, and Open in play on them.
var AdvancedSeed = env.NewBool(env.Spec{
	Name:        "BOXER_CHAT_ADVANCED",
	Default:     "true",
	Description: "fill the chat app's Analytics tab — the conversation's flow, its agent surface, token and answer statistics of the window's conversations, and Open in play on them as ad-hoc datasets; false leaves the tab saying how to turn it on",
	Category:    env.CategoryE("boxer-chat"),
})

// The aliases the statistics are published under. Every chat window
// publishes under the same two; a play window follows the newest.
const (
	aliasCalls = "chat_calls"
	aliasTurns = "chat_turns"
)

// Turn outcomes.
const (
	outcomeAnswered  = "answered"
	outcomeStopped   = "stopped"
	outcomeFailed    = "failed"
	outcomeCancelled = "cancelled"
)

// callStat is one model call: a turn without Apps makes one, a turn with
// Apps one per round of its tool loop.
type callStat struct {
	conversation string
	// turnId is the turn's id and callId the call's, as the host's call
	// record names them: what joins a row here to keelson('llm_calls').
	turnId       string
	callId       string
	turn         int
	round        int
	atMs         int64
	inputTokens  int32
	outputTokens int32
	elapsedMs    int64
	finish       string
	toolCalls    int
	incomplete   bool
}

// callStatOf is the record of one answered call.
func callStatOf(round int, res llm.Response) (s callStat) {
	return callStat{round: round, callId: res.CallId, atMs: time.Now().UnixMilli(), inputTokens: res.InputTokens, outputTokens: res.OutputTokens,
		elapsedMs: res.Elapsed.Milliseconds(), finish: res.FinishReason, toolCalls: len(res.ToolCalls), incomplete: res.Incomplete}
}

// turnStat is one turn, from the person's send to its landing.
type turnStat struct {
	conversation string
	turnId       string
	turn         int
	atMs         int64
	rounds       int
	toolCalls    int
	inputTokens  int64
	outputTokens int64
	elapsedMs    int64
	answerChars  int
	outcome      string
}

// chatStats are a window's records, across its conversations.
type chatStats struct {
	calls []callStat
	turns []turnStat
}

const (
	// maxStatTurns and maxStatCalls bound per-window in-memory statistics so
	// long-lived chat windows do not grow unbounded.
	maxStatTurns = 500
	maxStatCalls = 2000
)

// addTurn records a landed turn and its calls. res is nil when the turn
// failed or was cancelled; err says which.
func (inst *chatStats) addTurn(conversation string, turnId string, started time.Time, landedMs int64, res *turnResult, err error) {
	t := turnStat{conversation: conversation, turnId: turnId, atMs: started.UnixMilli(), elapsedMs: landedMs - started.UnixMilli(), outcome: outcomeAnswered}
	for _, prev := range inst.turns {
		if prev.conversation == conversation {
			t.turn = prev.turn + 1
		}
	}
	switch {
	case errors.Is(err, context.Canceled):
		t.outcome = outcomeCancelled
	case err != nil || res == nil:
		t.outcome = outcomeFailed
	case res.stopped != "":
		t.outcome = outcomeStopped
	default:
		t.answerChars = len(res.final.Content)
	}
	if res != nil {
		for _, cs := range res.calls {
			cs.conversation, cs.turnId, cs.turn = conversation, turnId, t.turn
			inst.calls = append(inst.calls, cs)
			t.rounds++
			t.toolCalls += cs.toolCalls
			t.inputTokens += int64(cs.inputTokens)
			t.outputTokens += int64(cs.outputTokens)
		}
		if len(inst.calls) > maxStatCalls {
			inst.calls = append([]callStat(nil), inst.calls[len(inst.calls)-maxStatCalls:]...)
		}
	}
	inst.turns = append(inst.turns, t)
	if len(inst.turns) > maxStatTurns {
		inst.turns = append([]turnStat(nil), inst.turns[len(inst.turns)-maxStatTurns:]...)
	}
}

// forConversation returns a view of inst restricted to one conversation id.
func (inst *chatStats) forConversation(conversation string) (out chatStats) {
	for _, t := range inst.turns {
		if t.conversation == conversation {
			out.turns = append(out.turns, t)
		}
	}
	for _, cs := range inst.calls {
		if cs.conversation == conversation {
			out.calls = append(out.calls, cs)
		}
	}
	return
}

// clone is a copy a handover may encode off the render thread.
func (inst *chatStats) clone() (out chatStats) {
	return chatStats{calls: slices.Clone(inst.calls), turns: slices.Clone(inst.turns)}
}

// answerSeconds are the answered turns' wall times, sorted.
func (inst *chatStats) answerSeconds() (xs []float64) {
	for _, t := range inst.turns {
		if t.outcome == outcomeAnswered {
			xs = append(xs, float64(t.elapsedMs)/1000)
		}
	}
	slices.Sort(xs)
	return
}

// callTokens are the calls' input or output tokens, sorted.
func (inst *chatStats) callTokens(output bool) (xs []float64) {
	for _, cs := range inst.calls {
		v := cs.inputTokens
		if output {
			v = cs.outputTokens
		}
		xs = append(xs, float64(v))
	}
	slices.Sort(xs)
	return
}

// totals are the summary line's figures.
func (inst *chatStats) totals() (turns int, answered int, calls int, in int64, out int64) {
	for _, t := range inst.turns {
		if t.outcome == outcomeAnswered {
			answered++
		}
	}
	for _, cs := range inst.calls {
		in += int64(cs.inputTokens)
		out += int64(cs.outputTokens)
	}
	return len(inst.turns), answered, len(inst.calls), in, out
}

var tsType = &arrow.TimestampType{Unit: arrow.Microsecond, TimeZone: "UTC"}

var callsSchema = arrow.NewSchema([]arrow.Field{
	{Name: "conversation", Type: arrow.BinaryTypes.String},
	{Name: "turn_id", Type: arrow.BinaryTypes.String},
	{Name: "call_id", Type: arrow.BinaryTypes.String},
	{Name: "turn", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "round", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "at", Type: tsType},
	{Name: "input_tokens", Type: arrow.PrimitiveTypes.Int32},
	{Name: "output_tokens", Type: arrow.PrimitiveTypes.Int32},
	{Name: "elapsed_ms", Type: arrow.PrimitiveTypes.Int64},
	{Name: "finish", Type: arrow.BinaryTypes.String},
	{Name: "tool_calls", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "incomplete", Type: arrow.FixedWidthTypes.Boolean},
}, nil)

var turnsSchema = arrow.NewSchema([]arrow.Field{
	{Name: "conversation", Type: arrow.BinaryTypes.String},
	{Name: "turn_id", Type: arrow.BinaryTypes.String},
	{Name: "turn", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "at", Type: tsType},
	{Name: "outcome", Type: arrow.BinaryTypes.String},
	{Name: "rounds", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "tool_calls", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "input_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "output_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "elapsed_ms", Type: arrow.PrimitiveTypes.Int64},
	{Name: "answer_chars", Type: arrow.PrimitiveTypes.Uint32},
}, nil)

// callsArrow is the calls as an Arrow IPC stream.
func callsArrow(calls []callStat) (stream []byte, err error) {
	rb := array.NewRecordBuilder(memory.DefaultAllocator, callsSchema)
	defer rb.Release()
	for _, cs := range calls {
		rb.Field(0).(*array.StringBuilder).Append(cs.conversation)
		rb.Field(1).(*array.StringBuilder).Append(cs.turnId)
		rb.Field(2).(*array.StringBuilder).Append(cs.callId)
		rb.Field(3).(*array.Uint32Builder).Append(uint32(cs.turn))
		rb.Field(4).(*array.Uint32Builder).Append(uint32(cs.round))
		rb.Field(5).(*array.TimestampBuilder).Append(arrow.Timestamp(cs.atMs * 1000))
		rb.Field(6).(*array.Int32Builder).Append(cs.inputTokens)
		rb.Field(7).(*array.Int32Builder).Append(cs.outputTokens)
		rb.Field(8).(*array.Int64Builder).Append(cs.elapsedMs)
		rb.Field(9).(*array.StringBuilder).Append(cs.finish)
		rb.Field(10).(*array.Uint32Builder).Append(uint32(cs.toolCalls))
		rb.Field(11).(*array.BooleanBuilder).Append(cs.incomplete)
	}
	rec := rb.NewRecordBatch()
	defer rec.Release()
	return adhocdata.EncodeRecord(rec)
}

// turnsArrow is the turns as an Arrow IPC stream.
func turnsArrow(turns []turnStat) (stream []byte, err error) {
	rb := array.NewRecordBuilder(memory.DefaultAllocator, turnsSchema)
	defer rb.Release()
	for _, t := range turns {
		rb.Field(0).(*array.StringBuilder).Append(t.conversation)
		rb.Field(1).(*array.StringBuilder).Append(t.turnId)
		rb.Field(2).(*array.Uint32Builder).Append(uint32(t.turn))
		rb.Field(3).(*array.TimestampBuilder).Append(arrow.Timestamp(t.atMs * 1000))
		rb.Field(4).(*array.StringBuilder).Append(t.outcome)
		rb.Field(5).(*array.Uint32Builder).Append(uint32(t.rounds))
		rb.Field(6).(*array.Uint32Builder).Append(uint32(t.toolCalls))
		rb.Field(7).(*array.Int64Builder).Append(t.inputTokens)
		rb.Field(8).(*array.Int64Builder).Append(t.outputTokens)
		rb.Field(9).(*array.Int64Builder).Append(t.elapsedMs)
		rb.Field(10).(*array.Uint32Builder).Append(uint32(t.answerChars))
	}
	rec := rb.NewRecordBatch()
	defer rec.Release()
	return adhocdata.EncodeRecord(rec)
}

// statsSql is the buffer the play window opens with.
const statsSql = `-- This chat window's turns, from the person's send to the answer.
-- keelson('chat_calls') holds one row per model call,
-- keelson('chat_context') the context length trajectory and compaction events
-- across the full conversation,
-- keelson('chat_surface') the agent surface: one row per window operation,
-- launchable app and desktop verb, with its status and calls, and
-- keelson('chat_flow') the flow as the Analytics panel drew it: one row per
-- span of the conversation and of each sub-run.
SELECT
    conversation,
    turn,
    outcome,
    rounds,
    tool_calls,
    input_tokens,
    output_tokens,
    elapsed_ms / 1000 AS seconds
FROM keelson('chat_turns')
ORDER BY at`

// contextStatsSql opens play on the context-length history when a resumed
// conversation has journal entries without any turn recorded in this window.
const contextStatsSql = `-- Context length and compaction events across the full conversation.
SELECT
    seq,
    kind,
    call,
    turn,
    round,
    lane,
    prompt_tokens,
    estimated_tokens,
    after_tokens,
    fixed_tokens,
    uncompacted_tokens,
    limit_tokens,
    trigger_tokens,
    target_tokens,
    note
FROM keelson('chat_context')
ORDER BY seq`

// statsPublishers hold one window's ad-hoc datasets; each republishes onto
// the handle it holds.
type statsPublishers struct {
	calls   *adhocdata.Publisher
	turns   *adhocdata.Publisher
	surface *adhocdata.Publisher
	flow    *adhocdata.Publisher
	context *adhocdata.Publisher
}

func newStatsPublishers() (p statsPublishers) {
	// Each window publishes under its own aliases (ADR-0288 §SD3); the play
	// window it opens reads them under the base names.
	return statsPublishers{calls: adhocdata.NewWindowPublisher(aliasCalls), turns: adhocdata.NewWindowPublisher(aliasTurns),
		surface: adhocdata.NewWindowPublisher(aliasSurface), flow: adhocdata.NewWindowPublisher(aliasFlow),
		context: adhocdata.NewWindowPublisher(aliasContext)}
}

// openStatsInPlay publishes s, and the surface's cells, flow spans and context
// history when there are any, and opens a play window on them. It makes bus
// round trips, so it runs off the render thread.
func openStatsInPlay(ctx context.Context, bus app.BusI, pubs statsPublishers, s chatStats, cells []surfaceCell, flow *flowRunModel, ctxHist *contextModel) (note string, err error) {
	hasContext := ctxHist != nil && len(ctxHist.calls)+len(ctxHist.events) > 0
	if len(s.turns) == 0 && !hasContext {
		err = eh.Errorf("no turn to show yet")
		return
	}
	var datasets []string
	if len(s.turns) > 0 {
		datasets = append(datasets, aliasTurns, aliasCalls)
	}
	if flow != nil && len(flow.spans) > 0 {
		var spans []byte
		spans, err = flowArrow(flow)
		if err != nil {
			return
		}
		if _, err = pubs.flow.Publish(ctx, bus, spans); err != nil {
			err = eb.Build().Str("dataset", aliasFlow).Errorf("publish: %w", err)
			return
		}
		datasets = append(datasets, aliasFlow)
	}
	if hasContext {
		var ctxStream []byte
		ctxStream, err = contextArrow(ctxHist)
		if err != nil {
			return
		}
		if _, err = pubs.context.Publish(ctx, bus, ctxStream); err != nil {
			err = eb.Build().Str("dataset", aliasContext).Errorf("publish: %w", err)
			return
		}
		datasets = append(datasets, aliasContext)
	}
	if len(cells) > 0 {
		var surface []byte
		surface, err = surfaceArrow(cells)
		if err != nil {
			return
		}
		if _, err = pubs.surface.Publish(ctx, bus, surface); err != nil {
			err = eb.Build().Str("dataset", aliasSurface).Errorf("publish: %w", err)
			return
		}
		datasets = append(datasets, aliasSurface)
	}
	if len(s.turns) > 0 {
		var calls, turns []byte
		calls, err = callsArrow(s.calls)
		if err != nil {
			return
		}
		turns, err = turnsArrow(s.turns)
		if err != nil {
			return
		}
		if _, err = pubs.calls.Publish(ctx, bus, calls); err != nil {
			err = eb.Build().Str("dataset", aliasCalls).Errorf("publish: %w", err)
			return
		}
		if _, err = pubs.turns.Publish(ctx, bus, turns); err != nil {
			err = eb.Build().Str("dataset", aliasTurns).Errorf("publish: %w", err)
			return
		}
	}
	scoped := make([]string, 0, len(datasets))
	for _, base := range datasets {
		switch base {
		case aliasTurns:
			scoped = append(scoped, pubs.turns.Alias())
		case aliasCalls:
			scoped = append(scoped, pubs.calls.Alias())
		case aliasFlow:
			scoped = append(scoped, pubs.flow.Alias())
		case aliasContext:
			scoped = append(scoped, pubs.context.Alias())
		default:
			scoped = append(scoped, pubs.surface.Alias())
		}
	}
	sqlText := statsSql
	if len(s.turns) == 0 {
		sqlText = contextStatsSql
	}
	if err = requestPlayOnDatasets(ctx, bus, sqlText, scoped, datasets); err != nil {
		return
	}
	if len(s.turns) > 0 {
		note = fmt.Sprintf("opened in play: %d turns as %s, %d calls as %s", len(s.turns), aliasTurns, len(s.calls), aliasCalls)
		if len(cells) > 0 {
			note += fmt.Sprintf(", %d surface cells as %s", len(cells), aliasSurface)
		}
		if flow != nil && len(flow.spans) > 0 {
			note += fmt.Sprintf(", %d flow spans as %s", len(flow.spans), aliasFlow)
		}
		if hasContext {
			note += fmt.Sprintf(", %d context points as %s", len(ctxHist.calls)+len(ctxHist.events), aliasContext)
		}
	} else {
		note = fmt.Sprintf("opened in play: %d context points as %s", len(ctxHist.calls)+len(ctxHist.events), aliasContext)
		if flow != nil && len(flow.spans) > 0 {
			note += fmt.Sprintf(", %d flow spans as %s", len(flow.spans), aliasFlow)
		}
		if len(cells) > 0 {
			note += fmt.Sprintf(", %d surface cells as %s", len(cells), aliasSurface)
		}
	}
	return
}
