package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/tokenmeter"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// sizedModel answers with answerBytes of text, reports the prompt tokens
// the meter would, and answers the summariser, in one request or in parts,
// with a fixed summary, or fails it when failSummary is set.
type sizedModel struct {
	mu          sync.Mutex
	answerBytes int
	failSummary bool
	// callSummary answers the summariser with a tool call and no text.
	callSummary bool
	// cutSummary ends the summariser's answer at its output ceiling.
	cutSummary bool
	seen       []openaichat.CompletionRequest
	summaries  int
}

var errSummariser = errors.New("provider: HTTP 503 upstream unavailable")

func (f *sizedModel) Complete(_ context.Context, req openaichat.CompletionRequest) (openaichat.CompletionResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(req.Messages[0].Content, "Write a title") {
		return openaichat.CompletionResponse{Content: "a title", FinishReason: "stop"}, nil
	}
	f.seen = append(f.seen, req)
	in := int32(tokenmeter.Estimate(req.Messages))
	last := req.Messages[len(req.Messages)-1].Content
	if strings.Contains(last, "Summarise everything before") || req.Messages[0].Content == summariserPartsNote {
		f.summaries++
		if f.failSummary {
			return openaichat.CompletionResponse{}, errSummariser
		}
		if f.callSummary {
			return openaichat.CompletionResponse{FinishReason: "tool_calls", InputTokens: in, OutputTokens: 5,
				ToolCalls: []openaichat.ToolCall{{Id: "x1", Name: "recall", Arguments: `{"ordinal":1}`}}}, nil
		}
		if f.cutSummary {
			return openaichat.CompletionResponse{Content: "SUMMARY of the ear", FinishReason: "length", InputTokens: in, OutputTokens: req.MaxTokens},
				fmt.Errorf("finish_reason length: %w", openaichat.ErrIncompleteCompletion)
		}
		return openaichat.CompletionResponse{Content: "SUMMARY of the earlier turns", FinishReason: "stop", InputTokens: in, OutputTokens: 5}, nil
	}
	n := len(f.seen)
	return openaichat.CompletionResponse{Content: "answer " + string(rune('0'+n)) + " " + strings.Repeat("a", f.answerBytes), FinishReason: "stop", InputTokens: in, OutputTokens: 5}, nil
}
func (f *sizedModel) Close() (err error) { return }

// compactContext is the route context the compaction tests run under: the
// profile's floor, so the trigger is 70% of 16384 tokens.
const compactContext = 16384

// Past the trigger a turn is compacted before its request: the plan cuts
// at a turn start outside the kept turns, the summariser is asked on the
// turn's route with the projected prefix, the compact entry carries the
// summary with the person's words verbatim, the next request starts from
// the summary rendered as model-written in the recalled band, and the
// laws hold (ADR-0316 §SD1, §SD3, §SD4; ADR-0311 L17).
func TestATurnOverTheTriggerIsSummarised(t *testing.T) {
	// The target at the trigger: every cut that fits reaches it, so the
	// plan takes the earliest.
	p := defaultProfile()
	p.CompactTargetPercent = p.CompactTriggerPercent
	setProfileForTest(t, p)
	model := &sizedModel{answerBytes: 16000}
	inst := appOver(t, model, agentrun.NewMemStore())
	inst.coord.setRoute("", true, compactContext)
	for _, q := range []string{"q1", "q2", "q3"} {
		require.True(t, inst.startTurn(q))
		drainUntil(t, inst)
	}
	require.Len(t, model.seen, 3, "no compaction yet")
	require.True(t, inst.startTurn("q4"))
	drainUntil(t, inst)
	require.Len(t, model.seen, 5, "the summariser's call, then the turn's")
	summariser, turn := model.seen[3], model.seen[4]
	assert.Contains(t, summariser.Messages[len(summariser.Messages)-1].Content, "Summarise everything before the person's message that begins: \"q2\"", "the earliest cut whose summary fits")
	assert.Empty(t, summariser.Tools)
	prefix := model.seen[2].Messages
	require.Len(t, summariser.Messages, len(prefix)+3, "the cached prefix, the third answer, q4 and the instruction")
	assert.Equal(t, prefix, summariser.Messages[:len(prefix)], "the summariser extends the projected prefix")
	assert.Equal(t, "q4", summariser.Messages[len(prefix)+1].Content)
	w := inst.coord.journalNow()
	require.Equal(t, openaichat.ChatRoleSystem, turn.Messages[0].Role)
	assert.True(t, strings.HasPrefix(turn.Messages[0].Content, `<recalled source="self" run="`+strconv.FormatUint(w.Run().Id, 10)+`"`), "the summary is model output re-entering (L17): %s", turn.Messages[0].Content)
	assert.Contains(t, turn.Messages[0].Content, "SUMMARY of the earlier turns")
	assert.Contains(t, turn.Messages[0].Content, "The person said:\nq1")
	_, banded, _ := strings.Cut(turn.Messages[0].Content, ">\n")
	assert.NotContains(t, banded, "q2", "the kept turns are not summarised")
	assert.NotContains(t, turn.Messages[0].Content, projection.PersonSummarisedMark)
	assert.Equal(t, "q2", turn.Messages[1].Content, "the kept turns follow the summary")
	assert.Equal(t, "q4", turn.Messages[len(turn.Messages)-1].Content)
	for _, m := range turn.Messages[1:] {
		assert.NotContains(t, m.Content, "answer 1", "the first turn's answer is gone")
	}
	var names []string
	for _, tool := range turn.Tools {
		names = append(names, tool.Name)
	}
	assert.Equal(t, []string{"recall"}, names, "a conversation without tools gets recall once it was compacted")
	assert.Empty(t, model.seen[0].Tools)

	entries := w.Entries()
	var compacts []agentrun.Entry
	var intents, requests, outcomes int
	for _, e := range entries {
		if e.Kind == agentrun.KindCompact {
			compacts = append(compacts, e)
			continue
		}
		if !strings.HasPrefix(e.Key, "compact#") {
			continue
		}
		switch e.Kind {
		case agentrun.KindIntent:
			intents++
			assert.Equal(t, "summarise", e.Name)
			assert.Equal(t, agentrun.LevelOwnModel, e.Label.Level, "the summariser's call carries the request's label (L3)")
		case agentrun.KindRequest:
			requests++
			require.NotNil(t, e.Request)
			assert.NotEmpty(t, e.Request.Digest)
		case agentrun.KindOutcome:
			outcomes++
			require.NotNil(t, e.Reply)
			assert.NotEmpty(t, e.Reply.CallId)
			assert.Equal(t, agentrun.LevelOwnModel, e.Label.Level)
		}
	}
	for _, e := range entries {
		if e.Kind == agentrun.KindIgnorable {
			assert.NotEqual(t, compactNoteName, e.Name, "nothing stood in the plan's way")
		}
	}
	require.Len(t, compacts, 1)
	c := compacts[0]
	assert.Equal(t, projection.FormSummary, c.Form)
	assert.EqualValues(t, 0, c.From)
	assert.Equal(t, agentrun.KindUser, entries[c.Target-1].Kind)
	assert.Equal(t, "q2", entries[c.Target-1].Body)
	assert.Equal(t, agentrun.LevelOwnModel, c.Label.Level, "a summary is model output")
	assert.Equal(t, w.Run().Id, c.WriterRun)
	assert.Equal(t, w.Run().Id, c.Run)
	assert.NotEmpty(t, c.Key)
	assert.Equal(t, 1, intents)
	assert.Equal(t, 1, requests, "the summariser's call has a request entry of its own")
	assert.Equal(t, 1, outcomes)
	// The compaction is a step of the turn, with what it cut.
	names, steps := compactSteps(inst)
	require.Equal(t, []string{"summarised"}, names)
	assert.True(t, steps[0].done)
	assert.False(t, steps[0].failed)
	assert.Contains(t, steps[0].result, "cut at ordinal "+strconv.FormatUint(uint64(c.Target), 10))
	assert.Zero(t, inst.coord.projectedSize(), "the turn's answer reported its own size since")
	assert.Empty(t, projection.CheckCompaction(entries))
	assert.Empty(t, projection.CheckBound(entries, sectionOrder(), constantsOf(inst.coord, 0), lastReported))
	broken, err := agentrun.Verify(w.Run().Digest, entries)
	require.NoError(t, err)
	assert.Zero(t, broken)
}

// A summariser that fails leaves no compaction behind (law L24 is not
// faked with an elision the plan judged too small): the intent and the
// failed outcome are journaled, the turn records that its request went
// out over the trigger, the request goes out as projected, and the next
// turn asks the summariser again.
func TestAFailedSummariserLeavesTheRequestOverTheTrigger(t *testing.T) {
	model := &sizedModel{answerBytes: 16000, failSummary: true}
	inst := appOver(t, model, agentrun.NewMemStore())
	inst.coord.setRoute("", true, compactContext)
	for _, q := range []string{"q1", "q2", "q3", "q4"} {
		require.True(t, inst.startTurn(q))
		drainUntil(t, inst)
	}
	require.Len(t, model.seen, 5, "the summariser's failed call, then the turn's")
	assert.Equal(t, 1, model.summaries)
	turn := model.seen[4]
	assert.Equal(t, "q1", turn.Messages[0].Content, "nothing was compacted")
	assert.True(t, strings.HasPrefix(inst.conv.entries[len(inst.conv.entries)-1].text, "answer "), "the turn was answered")
	w := inst.coord.journalNow()
	var compacts, failed, intents int
	for _, e := range w.Entries() {
		switch {
		case e.Kind == agentrun.KindCompact:
			compacts++
		case e.Kind == agentrun.KindIntent && e.Name == "summarise":
			intents++
		case e.Kind == agentrun.KindOutcome && strings.HasPrefix(e.Body, "error:"):
			assert.Contains(t, e.Body, errSummariser.Error())
		case e.Kind == agentrun.KindIgnorable && e.Name == compactNoteName:
			failed++
			assert.Equal(t, compactNoteFailed, e.Form)
			assert.Contains(t, e.Body, "over the trigger")
		}
	}
	assert.Zero(t, compacts)
	assert.Equal(t, 1, intents)
	assert.Equal(t, 1, failed)
	names, steps := compactSteps(inst)
	require.Equal(t, []string{"failed"}, names, "the failure is a step of the turn")
	assert.True(t, steps[0].failed)
	assert.Contains(t, steps[0].result, errSummariser.Error())
	require.True(t, inst.startTurn("q5"))
	drainUntil(t, inst)
	assert.Equal(t, 2, model.summaries, "the next turn asks again, for a history now read in parts")
}

// The summariser's request is the turn's with one message more: the same
// tools under the same choice, so a provider's cache or a server holding
// the conversation has read all of it but the instruction, which says
// that no tool is to be called.
func TestTheSummariserKeepsTheTurnsTools(t *testing.T) {
	p := defaultProfile()
	p.CompactTargetPercent = p.CompactTriggerPercent
	setProfileForTest(t, p)
	model := &sizedModel{answerBytes: 16000}
	inst := appOver(t, model, agentrun.NewMemStore())
	inst.questions = true
	inst.coord.setRoute("", true, compactContext)
	for _, q := range []string{"q1", "q2", "q3", "q4"} {
		require.True(t, inst.startTurn(q))
		drainUntil(t, inst)
	}
	require.Equal(t, 1, model.summaries)
	at := slices.IndexFunc(model.seen, func(r openaichat.CompletionRequest) bool {
		return strings.Contains(r.Messages[len(r.Messages)-1].Content, "Summarise everything before")
	})
	require.Positive(t, at)
	before, summariser := model.seen[at-1], model.seen[at]
	require.NotEmpty(t, before.Tools)
	assert.Equal(t, before.Tools, summariser.Tools, "the turn's tools, as the turn sends them")
	assert.Equal(t, before.ToolChoice, summariser.ToolChoice)
	assert.Empty(t, summariser.ToolChoice, "\"none\" is what a server may render by leaving the tools out")
	require.Greater(t, len(summariser.Messages), len(before.Messages))
	assert.Equal(t, before.Messages, summariser.Messages[:len(before.Messages)], "the request before it is its prefix")
	instruction := summariser.Messages[len(summariser.Messages)-1].Content
	assert.True(t, strings.HasPrefix(instruction, summariserNote))
	assert.Contains(t, instruction, "call no tool")
	assert.NotContains(t, summariserInstruction("q", false, summaryBudget{text: 1024}), "call no tool", "said only to a request with tools")
	var compacts int
	for _, e := range inst.coord.journalNow().Entries() {
		if e.Kind == agentrun.KindCompact {
			compacts++
			assert.Equal(t, projection.FormSummary, e.Form)
			assert.True(t, strings.HasPrefix(e.Body, "SUMMARY of the earlier turns"))
		}
	}
	assert.Equal(t, 1, compacts)
}

// A summariser that calls a tool instead of answering has written no
// summary: the call is not made, the failure is recorded as any other
// failed summary is, and the request goes out over the trigger.
func TestASummariserThatCallsAToolHasFailed(t *testing.T) {
	p := defaultProfile()
	p.CompactTargetPercent = p.CompactTriggerPercent
	setProfileForTest(t, p)
	model := &sizedModel{answerBytes: 16000, callSummary: true}
	inst := appOver(t, model, agentrun.NewMemStore())
	inst.questions = true
	inst.coord.setRoute("", true, compactContext)
	for _, q := range []string{"q1", "q2", "q3", "q4"} {
		require.True(t, inst.startTurn(q))
		drainUntil(t, inst)
	}
	require.Equal(t, 1, model.summaries)
	assert.True(t, strings.HasPrefix(inst.conv.entries[len(inst.conv.entries)-1].text, "answer "), "the turn was answered")
	var compacts, failed, recalls int
	for _, e := range inst.coord.journalNow().Entries() {
		switch {
		case e.Kind == agentrun.KindCompact:
			compacts++
		case e.Kind == agentrun.KindIntent && e.Name == "recall":
			recalls++
		case e.Kind == agentrun.KindOutcome && strings.HasPrefix(e.Body, "error:"):
			assert.Contains(t, e.Body, errSummaryOfCalls.Error())
		case e.Kind == agentrun.KindIgnorable && e.Name == compactNoteName:
			failed++
			assert.Equal(t, compactNoteFailed, e.Form)
			assert.Contains(t, e.Body, "called a tool instead of answering")
			assert.Contains(t, e.Body, "over the trigger")
		}
	}
	assert.Zero(t, compacts)
	assert.Zero(t, recalls, "the summariser's call is not made")
	assert.Equal(t, 1, failed)
	names, steps := compactSteps(inst)
	require.Equal(t, []string{"failed"}, names)
	assert.True(t, steps[0].failed)
}

// A span whose weight is tool results is elided without a model: the
// results become stubs naming their call key, and recall brings one back
// under the label the journal holds it at (ADR-0316 §SD2). A turn no
// cut can bring under the trigger goes out as it is and says so in the
// journal.
func TestAHeavyResultIsElidedAndRecalled(t *testing.T) {
	model := &sizedModel{answerBytes: 10}
	inst := appOver(t, model, agentrun.NewMemStore())
	inst.coord.setRoute("", true, compactContext)
	// A turn the host ran before: a call whose result is most of the
	// history, and confidential.
	w, err := inst.coord.openJournal(context.Background(), false)
	require.NoError(t, err)
	big := strings.Repeat("<row/>", 8000)
	_, err = w.Append(context.Background(),
		agentrun.Entry{Kind: agentrun.KindUser, Role: projection.RoleUser, Body: "q0", Turn: "t0", Label: harnessLabel()},
		agentrun.Entry{Kind: agentrun.KindReply, Key: "t0#0", Role: projection.RoleAssistant, Calls: projection.CallsBody([]openaichat.ToolCall{{Id: "c0", Name: "read_window_tree", Arguments: "{}"}}), Turn: "t0", Label: agentrun.Label{Level: agentrun.LevelOwnModel}},
		agentrun.Entry{Kind: agentrun.KindIntent, Key: "t0#0#0", Name: "c0", Effect: agentrun.EffectNone, Turn: "t0"},
		agentrun.Entry{Kind: agentrun.KindOutcome, Key: "t0#0#0", Name: "c0", Role: projection.RoleTool, Body: big, Turn: "t0", Label: agentrun.Label{Level: agentrun.LevelExternal, Tier: agentrun.TierAmber}},
		agentrun.Entry{Kind: agentrun.KindReply, Key: "t0#1", Role: projection.RoleAssistant, Body: "answer 0", Turn: "t0", Label: agentrun.Label{Level: agentrun.LevelOwnModel}},
		agentrun.Entry{Kind: agentrun.KindTurn, Turn: "t0", Body: "answered"})
	require.NoError(t, err)
	var resultOrdinal uint32
	for _, e := range w.Entries() {
		if e.Kind == agentrun.KindOutcome {
			resultOrdinal = e.Ordinal
		}
	}
	require.True(t, inst.startTurn("q1"))
	drainUntil(t, inst)
	var refused []agentrun.Entry
	for _, e := range w.Entries() {
		if e.Kind == agentrun.KindIgnorable && e.Name == compactNoteName {
			refused = append(refused, e)
		}
	}
	require.Len(t, refused, 1, "the first turn had no cut outside the kept turns")
	assert.Equal(t, compactNoteRefused, refused[0].Form)
	names, steps := compactSteps(inst)
	require.Equal(t, []string{"refused"}, names, "the refusal is a step of the turn")
	assert.True(t, steps[0].refused)
	assert.Contains(t, steps[0].result, "over the trigger")
	require.True(t, inst.startTurn("q2"))
	drainUntil(t, inst)
	names, steps = compactSteps(inst)
	require.Equal(t, []string{"elided"}, names, "the elision is a step of the turn")
	assert.Contains(t, steps[0].result, "cut at ordinal")
	require.Len(t, model.seen, 2, "no summariser call")
	req := model.seen[1]
	require.Equal(t, openaichat.ChatRoleSystem, req.Messages[0].Role)
	stub := projection.Stub(projection.Message{Ordinal: resultOrdinal, ToolCallId: "c0", Key: "t0#0#0", Content: big})
	assert.Contains(t, req.Messages[0].Content, stub)
	assert.Contains(t, req.Messages[0].Content, "The person said:\nq0")
	for _, m := range req.Messages {
		assert.NotContains(t, m.Content, strings.Repeat("<row/>", 10))
	}
	entries := w.Entries()
	var compacts []agentrun.Entry
	for _, e := range entries {
		if e.Kind == agentrun.KindCompact {
			compacts = append(compacts, e)
		}
	}
	require.Len(t, compacts, 1)
	assert.Equal(t, projection.FormElide, compacts[0].Form)
	assert.Equal(t, agentrun.LevelOwnModel, compacts[0].Label.Level, "the elision's integrity is its inputs' least")
	assert.Empty(t, compacts[0].WriterRun, "no model wrote it")
	assert.Empty(t, projection.CheckCompaction(entries))

	spec := lookupTool("recall")
	require.NotNil(t, spec)
	call := &callFrame{}
	content, activity := inst.coord.recall(call, spec, map[string]any{"ordinal": float64(resultOrdinal)})
	assert.Equal(t, big, content)
	assert.Equal(t, "recalled the result at ordinal "+itoa(resultOrdinal), activity)
	assert.True(t, call.untrustedNow(), "the result re-enters under its label")
	writer, _ := call.writerNow()
	assert.Equal(t, agentrun.TierAmber, writer.label.Tier, "and its tier")
	content, _ = inst.coord.recall(&callFrame{}, spec, map[string]any{"ordinal": float64(resultOrdinal - 1)})
	assert.True(t, strings.HasPrefix(content, "error:"))
}

// A turn grown past the trigger by its own rounds is elided at a round
// rather than refused (ADR-0316 Update 2026-11-16): the earlier results
// become stubs, the latest rounds stay, and the person's message of that
// turn reaches the model as their message, not inside the recalled band.
func TestALongTurnIsElidedAtARound(t *testing.T) {
	model := &sizedModel{answerBytes: 10}
	inst := appOver(t, model, agentrun.NewMemStore())
	inst.coord.setRoute("", true, compactContext)
	w, err := inst.coord.openJournal(context.Background(), false)
	require.NoError(t, err)
	result := strings.Repeat("<row/>", 2000)
	turn := []agentrun.Entry{{Kind: agentrun.KindUser, Role: projection.RoleUser, Body: "tidy every note", Turn: "t0", Label: harnessLabel()}}
	for r := range 6 {
		key, id := "t0#"+itoa(uint32(r)), "c"+itoa(uint32(r))
		turn = append(turn,
			agentrun.Entry{Kind: agentrun.KindReply, Key: key, Role: projection.RoleAssistant, Calls: projection.CallsBody([]openaichat.ToolCall{{Id: id, Name: "read_window_tree", Arguments: "{}"}}), Turn: "t0", Label: agentrun.Label{Level: agentrun.LevelOwnModel}},
			agentrun.Entry{Kind: agentrun.KindIntent, Key: key + "#0", Name: id, Effect: agentrun.EffectNone, Turn: "t0"},
			agentrun.Entry{Kind: agentrun.KindOutcome, Key: key + "#0", Name: id, Role: projection.RoleTool, Body: result, Turn: "t0", Label: agentrun.Label{Level: agentrun.LevelExternal}})
	}
	turn = append(turn,
		agentrun.Entry{Kind: agentrun.KindReply, Key: "t0#6", Role: projection.RoleAssistant, Body: "tidied", Turn: "t0", Label: agentrun.Label{Level: agentrun.LevelOwnModel}},
		agentrun.Entry{Kind: agentrun.KindTurn, Turn: "t0", Body: "answered"})
	_, err = w.Append(context.Background(), turn...)
	require.NoError(t, err)
	require.True(t, inst.startTurn("q1"))
	drainUntil(t, inst)

	names, steps := compactSteps(inst)
	require.Equal(t, []string{"elided"}, names, "elided, not refused")
	assert.Contains(t, steps[0].result, "keeping your message")
	require.Len(t, model.seen, 1, "no summariser call")
	req := model.seen[0]
	assert.NotContains(t, req.Messages[0].Content, "tidy every note", "the message is not in the recalled band")
	var asked []string
	for _, m := range req.Messages {
		if m.Role == openaichat.ChatRoleUser {
			asked = append(asked, m.Content)
		}
	}
	assert.Equal(t, []string{"tidy every note", "q1"}, asked, "the person's messages, as theirs")
	stubs := strings.Count(req.Messages[0].Content, "was elided")
	assert.Positive(t, stubs)
	results := 0
	for _, m := range req.Messages {
		if m.Role == openaichat.ChatRoleTool {
			results++
		}
	}
	assert.Equal(t, 6, stubs+results, "every result is a stub or whole")
	assert.GreaterOrEqual(t, results, 1, "the latest rounds stay whole")
	assert.Empty(t, projection.CheckCompaction(w.Entries()))
}

// recall is in the tool list from the first request of a conversation that
// offers a tool, so the first compaction leaves the list, and with it the
// head of every later request, as it was; a conversation with no tools
// has none until it was compacted.
func TestRecallIsOfferedBeforeTheFirstCompaction(t *testing.T) {
	ctx := context.Background()
	plain := newCoordinator(nil, nil, "c")
	assert.Empty(t, plain.tools(ctx))
	plain.compacted = true
	assert.Equal(t, []string{"recall"}, toolNames(plain.tools(ctx)))

	coord := newCoordinator(nil, nil, "c")
	coord.offer(false, true)
	before := toolNames(coord.tools(ctx))
	assert.Equal(t, []string{"ask_user", "recall"}, before)
	coord.compacted = true
	assert.Equal(t, before, toolNames(coord.tools(ctx)), "a compaction adds no tool")
}

// A recall over the budget is cut on a rune boundary.
func TestARecallCutsOnARuneBoundary(t *testing.T) {
	inst := appOver(t, &sizedModel{}, agentrun.NewMemStore())
	w, err := inst.coord.openJournal(context.Background(), false)
	require.NoError(t, err)
	body := "a" + strings.Repeat("é", recallBudget)
	written, err := w.Append(context.Background(), agentrun.Entry{Kind: agentrun.KindOutcome, Key: "k", Name: "c", Role: projection.RoleTool, Body: body, Turn: "t0", Label: harnessLabel()})
	require.NoError(t, err)
	content, _ := inst.coord.recall(nil, lookupTool("recall"), map[string]any{"ordinal": float64(written[0].Ordinal)})
	head, _, _ := strings.Cut(content, "\n… cut at")
	assert.True(t, strings.HasSuffix(head, "é"), "cut between runes")
	assert.Len(t, head, recallBudget-1)
	assert.Equal(t, "abc", cutRunes("abc", 3))
	assert.Equal(t, "", cutRunes("é", 1))
}

func itoa(n uint32) string { return strconv.FormatUint(uint64(n), 10) }

// The profile's constants pass the thrash check, and a profile whose
// summary, tail and margin reach the trigger does not validate. A route
// whose context is below the floor is checked again with the head as
// projected: when the constants would thrash under its trigger,
// compaction is off for the conversation.
func TestTheProfileDoesNotThrash(t *testing.T) {
	p := defaultProfile()
	require.NoError(t, p.Validate())
	p.Compact.TailTokens = p.CompactContextFloor
	assert.Error(t, p.Validate())

	inst := appOver(t, &sizedModel{}, agentrun.NewMemStore())
	_, err := inst.coord.openJournal(context.Background(), false)
	require.NoError(t, err)
	inst.coord.setRoute("", true, compactContext)
	assert.Positive(t, constantsOf(inst.coord, 2000).TriggerTokens, "at the floor the profile's check stands")
	inst.coord.setRoute("", true, 4096)
	assert.Positive(t, constantsOf(inst.coord, 500).TriggerTokens, "a 4k context compacts for a small head, with the allowances fitted to its trigger")
	assert.Zero(t, constantsOf(inst.coord, 2000).TriggerTokens, "and not for a head that leaves the fitted allowances no room")
	trigger, off, why := inst.coord.compactState()
	assert.Positive(t, trigger, "the trigger stays while compaction is off")
	assert.True(t, off)
	assert.Contains(t, why, "4096-token context")

	// Below the floor the constants are fitted to the trigger: an 8k
	// context compacts with a smaller summary and tail for the chat's
	// starting head, and goes off once the head grows past what the
	// fitted allowances leave; the flip is told to the meter, and on
	// again when the head shrinks.
	inst.coord.setRoute("", true, 8192)
	c := constantsOf(inst.coord, 2500)
	assert.Positive(t, c.TriggerTokens, "an 8k context compacts with a head of 2.5k")
	assert.Less(t, c.SummaryTokens, defaultProfile().Compact.SummaryTokens, "with a summary budget fitted to its trigger")
	assert.Less(t, c.TailTokens, defaultProfile().Compact.TailTokens)
	_, off, _ = inst.coord.compactState()
	assert.False(t, off)
	assert.Zero(t, constantsOf(inst.coord, 4500).TriggerTokens, "a head of 4.5k leaves no room under an 8k context")
	_, off, why = inst.coord.compactState()
	assert.True(t, off)
	assert.Contains(t, why, "4500 tokens")
	assert.Positive(t, constantsOf(inst.coord, 2500).TriggerTokens, "and on again once the head shrinks")
	_, off, _ = inst.coord.compactState()
	assert.False(t, off)
	inst.coord.setRoute("", true, 0)
	assert.Zero(t, constantsOf(inst.coord, 0).TriggerTokens, "an unknown context never compacts")
}

// The compaction target is a share of the context at or under the trigger,
// it reaches the plan's constants as tokens of the route's context, and
// only a target other than the built-in one changes the fingerprint, so
// the runs written before profiles had a target still resume.
func TestTheProfilesCompactionTarget(t *testing.T) {
	p := defaultProfile()
	require.NoError(t, p.Validate())
	assert.Equal(t, defaultCompactTargetPercent, p.CompactTargetPercent)

	inst := appOver(t, &sizedModel{}, agentrun.NewMemStore())
	_, err := inst.coord.openJournal(context.Background(), false)
	require.NoError(t, err)
	inst.coord.setRoute("", true, 65536)
	c := constantsOf(inst.coord, 2000)
	assert.EqualValues(t, 65536*70/100, c.TriggerTokens)
	assert.EqualValues(t, 65536*50/100, c.TargetTokens)

	other := p
	other.CompactTargetPercent = p.CompactTriggerPercent
	require.NoError(t, other.Validate(), "a target at the trigger is the plan without one")
	assert.NotEqual(t, p.Fingerprint(), other.Fingerprint())
	other.CompactTargetPercent = p.CompactTriggerPercent + 1
	assert.Error(t, other.Validate(), "a target over the trigger")
	other.CompactTargetPercent = 0
	assert.Error(t, other.Validate())
}

// The trigger's share is counted over what the request's fixed part
// leaves of the context (ADR-0316 Update 2026-12-14): of the whole context
// until a request has sized the fixed part, then the fixed part plus the
// share of the rest, for the plan and for the meter alike; the target
// stays a share of the context. Only a reserve other than the built-in one
// changes the fingerprint, so the runs written before resume.
func TestTheTriggerIsCountedOverTheFixedPart(t *testing.T) {
	p := defaultProfile()
	require.NoError(t, p.Validate())
	assert.EqualValues(t, defaultCompactReserveTokens, p.CompactReserveTokens)

	inst := appOver(t, &sizedModel{answerBytes: 100}, agentrun.NewMemStore())
	_, err := inst.coord.openJournal(context.Background(), false)
	require.NoError(t, err)
	inst.coord.setRoute("", true, 32768)
	trigger, _, _ := inst.coord.compactState()
	assert.EqualValues(t, 32768*70/100, trigger, "no request sized the fixed part yet")

	inst.coord.setFixed(13000)
	trigger, _, _ = inst.coord.compactState()
	assert.EqualValues(t, 13000+(32768-13000)*70/100, trigger, "the meter's trigger")
	c := constantsOf(inst.coord, 2000)
	assert.EqualValues(t, trigger, c.TriggerTokens, "and the plan's")
	assert.EqualValues(t, 32768*50/100, c.TargetTokens, "the target is a share of the context as before")
	inst.coord.setFixed(30000)
	trigger, _, _ = inst.coord.compactState()
	assert.EqualValues(t, 32768-defaultCompactReserveTokens, trigger, "the raise stops at the reserve")

	// A request sizes the fixed part: the system text and the tools the
	// conversation has, here the artefact's.
	inst.coord.mu.Lock()
	inst.coord.fixed, inst.coord.fixedSized = 0, false
	inst.coord.mu.Unlock()
	inst.artefact = true
	require.True(t, inst.startTurn("q1"))
	drainUntil(t, inst)
	drainUntil(t, inst)
	inst.coord.mu.Lock()
	fixed := inst.coord.fixed
	inst.coord.mu.Unlock()
	assert.Positive(t, fixed, "the turn's request sized the fixed part")
	trigger, _, _ = inst.coord.compactState()
	assert.Equal(t, projection.Trigger(32768, p.CompactTriggerPercent, fixed, p.CompactReserveTokens), trigger)
	assert.Greater(t, trigger, int64(32768*70/100))
	// A run no request was made in since it was opened: the meter sizes
	// the fixed part from the journal, once.
	inst.coord.mu.Lock()
	inst.coord.fixed, inst.coord.fixedSized = 0, false
	inst.coord.mu.Unlock()
	resumed, _, _ := inst.coord.compactState()
	assert.Equal(t, trigger, resumed, "the same trigger from the journal alone")

	other := p
	other.CompactReserveTokens = 8192
	require.NoError(t, other.Validate())
	assert.NotEqual(t, p.Fingerprint(), other.Fingerprint())
	other.CompactReserveTokens = -1
	assert.Error(t, other.Validate())
}

// constantsOf is the compaction constants alone, for the tests that read
// no more of compactConstants.
func constantsOf(c *coordinator, head int64) projection.Constants {
	k, _, _ := c.compactConstants(head)
	return k
}

// compactSteps are the last turn's compaction steps, by name.
func compactSteps(inst *App) (names []string, steps []turnStep) {
	all, _, _ := inst.coord.steps.snapshot(0)
	for _, s := range all {
		if s.kind == stepCompact {
			names = append(names, s.name)
			steps = append(steps, s)
		}
	}
	return
}

// The context meter reads the re-projected size after a cut until the
// next answer reports its own (ADR-0316).
func TestTheMeterShowsTheReprojectedSizeAfterACut(t *testing.T) {
	inst := appOver(t, &sizedModel{answerBytes: 100}, agentrun.NewMemStore())
	inst.model.ContextTokens = 10000
	inst.conv.lastIn, inst.conv.lastOut = 8000, 100
	used, _, _, _, _, _ := inst.contextFill()
	assert.EqualValues(t, 8100, used, "the last answer's size")
	inst.coord.setProjected(3000)
	used, _, _, _, _, _ = inst.contextFill()
	assert.EqualValues(t, 3000, used, "the re-projected request stands in")
	inst.coord.noteAnswered(callStat{})
	used, _, _, _, _, _ = inst.contextFill()
	assert.EqualValues(t, 8100, used, "an answer reports its own size again")
}
