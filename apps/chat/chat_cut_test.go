package chat

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// cuttingModel is a scripted model whose calls of the numbers in cut the
// provider ends early with that finish reason, before any answer text.
type cuttingModel struct {
	*scriptedModel
	cut    map[int]string
	tokens int32
	// text, when set, is what a cut call had written of its answer.
	text  string
	calls int
}

func (inst *cuttingModel) Complete(ctx context.Context, req openaichat.CompletionRequest) (openaichat.CompletionResponse, error) {
	n := inst.calls
	inst.calls++
	finish, cut := inst.cut[n]
	if !cut {
		return inst.scriptedModel.Complete(ctx, req)
	}
	inst.mu.Lock()
	inst.seen = append(inst.seen, req)
	inst.mu.Unlock()
	if inst.text != "" {
		return openaichat.CompletionResponse{FinishReason: finish, OutputTokens: inst.tokens, Content: inst.text},
			fmt.Errorf("the completion did not finish: %w", openaichat.ErrIncompleteCompletion)
	}
	return openaichat.CompletionResponse{FinishReason: finish, OutputTokens: inst.tokens, Reasoning: "Let me think about this once more."},
		fmt.Errorf("the completion did not finish: %w", openaichat.ErrIncompleteCompletion)
}

// cutNotes are the notes of a cut call in a request, with the index each
// stands at.
func cutNotes(req openaichat.CompletionRequest) (texts []string, at []int) {
	for i, m := range req.Messages {
		if m.Role == openaichat.ChatRoleSystem && (m.Content == cutNote(4096, false) || m.Content == cutNote(4096, true)) {
			texts, at = append(texts, m.Content), append(at, i)
		}
	}
	return
}

func TestTheNoteOfACutCall(t *testing.T) {
	assert.Equal(t, "Your last answer was cut off after 4096 output tokens, the most one call may write, before it held an answer or a tool call: it was reasoning only, and that reasoning is lost. Reason briefly this time, in smaller steps, then call a tool or give your answer.", cutNote(4096, false))
	assert.Equal(t, "Your last answer was cut off at the most one call may write, before it held an answer or a tool call: it was reasoning only, and that reasoning is lost. Reason briefly this time, in smaller steps, then call a tool or give your answer.", cutNote(0, false))
	assert.Equal(t, "Your last answer was cut off after 4096 output tokens, the most one call may write, before it was finished, and none of it is kept. Do not think aloud in your answer: reason briefly, in smaller steps, then call a tool or give your answer.", cutNote(4096, true))
}

// The retries are the profile's: off leaves the fingerprint as it was.
func TestTheCutRetriesAreALimitOfTheProfile(t *testing.T) {
	p := defaultProfile()
	require.Zero(t, p.CutRetries, "off unless the host sets it")
	off := p.Fingerprint()
	p.CutRetries = 2
	require.NoError(t, p.Validate())
	assert.NotEqual(t, off, p.Fingerprint())
	assert.Equal(t, "2", p.fields()["cut_retries"])
	p.CutRetries = 0
	assert.Equal(t, off, p.Fingerprint())
	p.CutRetries = -1
	assert.Error(t, p.Validate())
}

// A call cut at its ceiling is asked again in the next round: the model is
// told once, after what the turn had done, and the turn goes on to its
// answer with that work still sent.
func TestACutCallIsAskedAgain(t *testing.T) {
	p := defaultProfile()
	p.CutRetries = 2
	setProfileForTest(t, p)
	model := &cuttingModel{scriptedModel: &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
		toolCall("a2", "no_such_tool", `{}`),
		{Content: "Here is the report.", FinishReason: "stop"},
	}}, cut: map[int]string{1: "length"}, tokens: 4096}
	coord, cli, req := elapsedRig(t, model)
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	require.Empty(t, res.stopped)
	assert.Equal(t, "Here is the report.", res.final.Content)
	require.Len(t, model.seen, 4)
	texts, _ := cutNotes(model.seen[1])
	assert.Empty(t, texts, "nothing is said before a call is cut")
	texts, at := cutNotes(model.seen[2])
	require.Len(t, texts, 1)
	again := model.seen[2].Messages
	assert.Equal(t, len(again)-1, at[0], "the note is the last thing the next call is sent")
	assert.Equal(t, model.seen[1].Messages, again[:len(again)-1], "what the cut call was sent is sent again")
	texts, at2 := cutNotes(model.seen[3])
	require.Len(t, texts, 1, "the note stays and is not said again")
	assert.Equal(t, at[0], at2[0], "where it was written")
}

// Without retries a cut call stops the turn, as it did.
func TestWithoutRetriesACutCallStopsTheTurn(t *testing.T) {
	model := &cuttingModel{scriptedModel: &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
	}}, cut: map[int]string{1: "length"}, tokens: 4096}
	coord, cli, req := elapsedRig(t, model)
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	assert.Contains(t, res.stopped, "ended the answer early")
	assert.Len(t, model.seen, 2)
}

// The limit counts the calls cut in a row: one more than it stops the
// turn, and a call that came through starts the count again.
func TestCutsInARowStopTheTurnAtTheLimit(t *testing.T) {
	p := defaultProfile()
	p.CutRetries = 1
	setProfileForTest(t, p)
	model := &cuttingModel{scriptedModel: &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
	}}, cut: map[int]string{1: "length", 2: "length"}, tokens: 4096}
	coord, cli, req := elapsedRig(t, model)
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	assert.Contains(t, res.stopped, "ended the answer early")
	assert.Len(t, model.seen, 3)

	model = &cuttingModel{scriptedModel: &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
		toolCall("a2", "no_such_tool", `{}`),
		{Content: "Here is the report.", FinishReason: "stop"},
	}}, cut: map[int]string{1: "length", 3: "length"}, tokens: 4096}
	coord, cli, req = elapsedRig(t, model)
	res, err = runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	require.Empty(t, res.stopped)
	assert.Equal(t, "Here is the report.", res.final.Content)
	texts, _ := cutNotes(model.seen[len(model.seen)-1])
	assert.Len(t, texts, 2)
}

// A turn's first call can be cut too, before it has done anything.
func TestATurnsFirstCallIsAskedAgain(t *testing.T) {
	p := defaultProfile()
	p.CutRetries = 1
	setProfileForTest(t, p)
	model := &cuttingModel{scriptedModel: &scriptedModel{replies: []openaichat.CompletionResponse{
		{Content: "Here is the report.", FinishReason: "stop"},
	}}, cut: map[int]string{0: "length"}, tokens: 4096}
	coord, cli, req := elapsedRig(t, model)
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	require.Empty(t, res.stopped)
	assert.Equal(t, "Here is the report.", res.final.Content)
}

// A filter's cut is not asked again: the same request would meet it again.
func TestAFiltersCutIsNotAskedAgain(t *testing.T) {
	p := defaultProfile()
	p.CutRetries = 2
	setProfileForTest(t, p)
	model := &cuttingModel{scriptedModel: &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
	}}, cut: map[int]string{1: "content_filter"}, tokens: 12}
	coord, cli, req := elapsedRig(t, model)
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	assert.Contains(t, res.stopped, "ended the answer early")
	assert.Len(t, model.seen, 2)
}

// The turn's last round is not asked again: no round is left to ask in.
func TestACutInTheLastRoundStopsTheTurn(t *testing.T) {
	p := defaultProfile()
	p.CutRetries = 2
	setProfileForTest(t, p)
	t.Setenv("BOXER_CHAT_ROUNDS", "2")
	model := &cuttingModel{scriptedModel: &scriptedModel{}, tokens: 4096}
	coord, cli, req := elapsedRig(t, model)
	limit := coord.roundLimit()
	for i := range limit - 1 {
		model.replies = append(model.replies, toolCall("a"+strconv.Itoa(i), "no_such_tool", `{}`))
	}
	model.cut = map[int]string{limit - 1: "length"}
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	assert.Contains(t, res.stopped, "ended the answer early")
	assert.Len(t, model.seen, limit)
}

// A call cut while the model wrote text and called no tool is asked again
// too: the text is not kept, where it would have stood as the answer.
func TestAnAnswerCutShortIsAskedAgain(t *testing.T) {
	p := defaultProfile()
	p.CutRetries = 2
	setProfileForTest(t, p)
	const aloud = "I will look at the table. Actually, I will look at the table."
	model := &cuttingModel{scriptedModel: &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
		{Content: "Here is the report.", FinishReason: "stop"},
	}}, cut: map[int]string{1: "length"}, tokens: 4096, text: aloud}
	coord, cli, req := elapsedRig(t, model)
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	require.Empty(t, res.stopped)
	assert.Equal(t, "Here is the report.", res.final.Content)
	require.Len(t, model.seen, 3)
	again := model.seen[2].Messages
	assert.Equal(t, cutNote(4096, true), again[len(again)-1].Content)
	assert.Equal(t, model.seen[1].Messages, again[:len(again)-1], "the cut text is not sent")
	for _, m := range res.messages {
		assert.NotContains(t, m.Content, aloud, "nor kept")
	}
}

// Without retries the cut text is the turn's answer, as it was.
func TestWithoutRetriesAnAnswerCutShortStands(t *testing.T) {
	model := &cuttingModel{scriptedModel: &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
	}}, cut: map[int]string{1: "length"}, tokens: 4096, text: "The report so far"}
	coord, cli, req := elapsedRig(t, model)
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	require.Empty(t, res.stopped)
	assert.Equal(t, "The report so far", res.final.Content)
	assert.Len(t, model.seen, 2)
}

// emptyNotes counts the notes of an empty call in a request.
func emptyNotes(req openaichat.CompletionRequest) (n int) {
	for _, m := range req.Messages {
		if m.Role == openaichat.ChatRoleSystem && (m.Content == emptyNote(true) || m.Content == emptyNote(false)) {
			n++
		}
	}
	return
}

func TestTheNoteOfAnEmptyCall(t *testing.T) {
	assert.Equal(t, "Your last answer was empty: it held no text and no tool call, only reasoning, and that reasoning is lost. A tool call or an answer written inside your reasoning reaches nobody. Finish your reasoning first, then call the tool or give your answer.", emptyNote(true))
	assert.Equal(t, "Your last answer was empty: it held no text and no tool call. Call a tool or give your answer.", emptyNote(false))
}

// A call that ended of itself with a tool call written inside its reasoning
// is asked again: the turn goes on to its answer, and the note comes last.
func TestAnEmptyCallIsAskedAgain(t *testing.T) {
	p := defaultProfile()
	p.CutRetries = 2
	setProfileForTest(t, p)
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
		{Reasoning: "Next page.\n<tool_call>\n<function=play_query>\n</function>\n</tool_call>", Content: " \n", FinishReason: "stop"},
		toolCall("a2", "no_such_tool", `{}`),
		{Content: "Here is the report.", FinishReason: "stop"},
	}}
	coord, cli, req := elapsedRig(t, model)
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	require.Empty(t, res.stopped)
	assert.Equal(t, "Here is the report.", res.final.Content)
	require.Len(t, model.seen, 4)
	assert.Zero(t, emptyNotes(model.seen[1]))
	again := model.seen[2].Messages
	assert.Equal(t, emptyNote(true), again[len(again)-1].Content)
	assert.Equal(t, model.seen[1].Messages, again[:len(again)-1], "what the empty call was sent is sent again")
	assert.Equal(t, 1, emptyNotes(model.seen[3]), "the note is not said again")
}

// Without retries, and past them, an empty call stops the turn: it does not
// stand as the turn's answer.
func TestAnEmptyCallIsNoAnswer(t *testing.T) {
	for retries, calls := range []int{2, 3} {
		p := defaultProfile()
		p.CutRetries = retries
		setProfileForTest(t, p)
		model := &scriptedModel{replies: []openaichat.CompletionResponse{
			toolCall("a1", "no_such_tool", `{}`),
			{Reasoning: "Next page.", FinishReason: "stop"},
			{Reasoning: "Next page.", FinishReason: "stop"},
			{Content: "never asked for", FinishReason: "stop"},
		}}
		coord, cli, req := elapsedRig(t, model)
		res, err := runTurn(context.Background(), cli, coord, req, nil)
		require.NoError(t, err)
		assert.Equal(t, emptyStopped, res.stopped, "%d retries", retries)
		assert.Len(t, model.seen, calls, "%d retries", retries)
	}
}

// A call cut at its ceiling and an empty one after it are two in a row.
func TestCutAndEmptyCallsShareTheLimit(t *testing.T) {
	p := defaultProfile()
	p.CutRetries = 1
	setProfileForTest(t, p)
	model := &cuttingModel{scriptedModel: &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
		{FinishReason: "stop"},
	}}, cut: map[int]string{1: "length"}, tokens: 4096}
	coord, cli, req := elapsedRig(t, model)
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	assert.Equal(t, emptyStopped, res.stopped)
	assert.Len(t, model.seen, 3)
}
