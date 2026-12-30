package chat

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// strictModel is a server that refuses a request which, with its answer,
// is over its context, counted at density bytes a token. It answers a part
// of a summary with a summary that names the part, and anything else with
// "ok".
type strictModel struct {
	context int
	density int
	// failPart, when set, is the part answered with a server error.
	failPart int
	// cutPart, when set, is the part whose answer ends at its ceiling.
	cutPart int

	mu      sync.Mutex
	taken   []openaichat.CompletionRequest
	refused int
	parts   int
}

func (f *strictModel) Complete(_ context.Context, req openaichat.CompletionRequest) (openaichat.CompletionResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(req.Messages[0].Content, "Write a title") {
		return openaichat.CompletionResponse{Content: "a title", FinishReason: "stop"}, nil
	}
	n := 0
	for _, m := range req.Messages {
		n += len(m.Content)
	}
	in := n / f.density
	if in+int(req.MaxTokens) > f.context {
		f.refused++
		return openaichat.CompletionResponse{}, fmt.Errorf("HTTP 400 the request exceeds the context: %w", openaichat.ErrBadRequest)
	}
	f.taken = append(f.taken, req)
	if req.Messages[0].Content != summariserPartsNote {
		return openaichat.CompletionResponse{Content: "ok", FinishReason: "stop", InputTokens: int32(in), OutputTokens: 1}, nil
	}
	f.parts++
	if f.parts == f.failPart {
		return openaichat.CompletionResponse{}, fmt.Errorf("HTTP 503: %w", openaichat.ErrServer)
	}
	if f.parts == f.cutPart {
		return openaichat.CompletionResponse{Content: "SUMMARY after pa", FinishReason: "length", InputTokens: int32(in), OutputTokens: req.MaxTokens},
			fmt.Errorf("finish_reason length: %w", openaichat.ErrIncompleteCompletion)
	}
	return openaichat.CompletionResponse{Content: "SUMMARY after part " + strconv.Itoa(f.parts), FinishReason: "stop", InputTokens: int32(in), OutputTokens: 5}, nil
}
func (f *strictModel) Close() (err error) { return }

// summaryOutcomes are the outcomes of the summariser's calls, in order.
func summaryOutcomes(coord *coordinator) (out []agentrun.Entry) {
	for _, e := range coord.journalNow().Entries() {
		if e.Kind == agentrun.KindOutcome && strings.HasPrefix(e.Key, "compact#") {
			out = append(out, e)
		}
	}
	return
}

func entriesOfKind(coord *coordinator, kind agentrun.KindE) (out []agentrun.Entry) {
	for _, e := range coord.journalNow().Entries() {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return
}

// talkOnFar runs turns on far, then moves the pin to near.
func talkOnFar(t *testing.T, coord *coordinator, cli *llm.Client, conv *conversation, turns int) {
	t.Helper()
	coord.setLanePin(llm.RouteFar)
	for i := range turns {
		_, err := runTurn(context.Background(), cli, coord, conv.request("question "+strconv.Itoa(i)), nil)
		require.NoError(t, err)
	}
	require.Empty(t, entriesOfKind(coord, agentrun.KindCompact), "far's context holds the history")
	coord.setLanePin(llm.RouteNear)
}

// A history more than twice near's context is summarised by near in parts,
// and the turn is answered (ADR-0428 §SD5): near, which refuses a request
// over its context, refuses none; each part carries the summary so far; the
// journal holds every call, one compact entry, and its laws.
func TestAHistoryLargerThanNearsContextIsSummarisedInParts(t *testing.T) {
	far := &sizedModel{answerBytes: 16000}
	near := &strictModel{context: compactContext, density: 4}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 8*compactContext)
	talkOnFar(t, coord, cli, conv, 10)
	calls := len(far.seen)

	out, err := runTurn(context.Background(), cli, coord, conv.request("and now?"), nil)
	require.NoError(t, err)
	assert.Equal(t, "ok", out.final.Content)
	assert.Zero(t, near.refused)
	assert.Len(t, far.seen, calls, "the lane that was left writes no summary")
	require.Greater(t, near.parts, 1)
	require.Len(t, near.taken, near.parts+1, "the parts, then the turn")

	names := map[string]bool{}
	all := ""
	for i, r := range near.taken[:near.parts] {
		require.Len(t, r.Messages, 2)
		assert.Empty(t, r.Tools)
		body := r.Messages[1].Content
		assert.Contains(t, body, "Part "+strconv.Itoa(i+1)+" of "+strconv.Itoa(near.parts)+":")
		if i > 0 {
			assert.Contains(t, body, "SUMMARY after part "+strconv.Itoa(i))
		}
		name := r.Headers[llm.DefaultSessionHeader]
		assert.True(t, strings.HasPrefix(name, conv.id+"/summary-"), "a name beside the conversation's: %q", name)
		assert.Equal(t, "1", r.Headers[llm.DefaultSessionHeader+llm.SessionFinalSuffix])
		names[name] = true
		all += body
	}
	assert.Len(t, names, near.parts, "each name is used once")
	for i := range 9 {
		assert.Contains(t, all, "question "+strconv.Itoa(i))
	}

	turn := near.taken[near.parts].Messages
	assert.Contains(t, turn[0].Content, "SUMMARY after part "+strconv.Itoa(near.parts))
	assert.NotContains(t, turn[0].Content, "SUMMARY after part 1\n", "the last summary alone")
	assert.Equal(t, "and now?", turn[len(turn)-1].Content)

	entries := coord.journalNow().Entries()
	require.Len(t, entriesOfKind(coord, agentrun.KindCompact), 1)
	outcomes := summaryOutcomes(coord)
	require.Len(t, outcomes, near.parts)
	for i, o := range outcomes {
		assert.Equal(t, "SUMMARY after part "+strconv.Itoa(i+1), o.Body, "what each part's successor read")
	}
	assert.Empty(t, projection.CheckCompaction(entries))
	assert.Empty(t, projection.CheckBound(entries, sectionOrder(), constantsOf(coord, 0), lastReported))
	broken, err := agentrun.Verify(coord.journalNow().Run().Digest, entries)
	require.NoError(t, err)
	assert.Zero(t, broken)
}

// Text denser than four bytes a token makes a part the server refuses: it
// is read again, shorter, and the summary goes on.
func TestAPartTheServerFindsTooLongIsReadShorter(t *testing.T) {
	far := &sizedModel{answerBytes: 3000}
	near := &strictModel{context: compactContext, density: 2}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 8*compactContext)
	talkOnFar(t, coord, cli, conv, 40)

	out, err := runTurn(context.Background(), cli, coord, conv.request("and now?"), nil)
	require.NoError(t, err)
	assert.Equal(t, "ok", out.final.Content)
	assert.Equal(t, 1, near.refused, "one part, once")
	require.Len(t, entriesOfKind(coord, agentrun.KindCompact), 1)
	outcomes := summaryOutcomes(coord)
	require.Len(t, outcomes, near.parts+1)
	assert.True(t, strings.HasPrefix(outcomes[0].Body, "error:"), "the refused part is on the record")
}

// A part that fails leaves no compaction: what was summarised before it
// is on the record and goes into no request.
func TestAPartThatFailsLeavesNoCompaction(t *testing.T) {
	far := &sizedModel{answerBytes: 16000}
	near := &strictModel{context: compactContext, density: 4, failPart: 2}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 8*compactContext)
	talkOnFar(t, coord, cli, conv, 10)

	_, err := runTurn(context.Background(), cli, coord, conv.request("and now?"), nil)
	require.Error(t, err, "the whole history does not fit")
	assert.Empty(t, entriesOfKind(coord, agentrun.KindCompact))
	outcomes := summaryOutcomes(coord)
	require.Len(t, outcomes, 2)
	assert.Equal(t, "SUMMARY after part 1", outcomes[0].Body)
	assert.True(t, strings.HasPrefix(outcomes[1].Body, "error:"))

	// The conversation stays on far, and the next try starts over.
	var stayed *notMigratedError
	require.ErrorAs(t, err, &stayed)
	assert.Equal(t, llm.RouteFar, coord.laneNow())
	coord.setLanePin(llm.RouteNear)
	out, err := runTurn(context.Background(), cli, coord, conv.request("again?"), nil)
	require.NoError(t, err, "the next turn asks again")
	assert.Equal(t, "ok", out.final.Content)
	assert.Len(t, entriesOfKind(coord, agentrun.KindCompact), 1)
}

func TestAContextWithNoRoomForAPartSaysSo(t *testing.T) {
	c := defaultProfile().Compact
	b := summaryBudgetOf(c, 0, compactContext)
	assert.GreaterOrEqual(t, partBytes(compactContext, b), projection.MinPartBytes)
	assert.Less(t, partBytes(2048, b), projection.MinPartBytes)
	_, fits := wholeBudget(projection.Plan{Estimated: 1 << 30}, "", b, 0)
	assert.True(t, fits, "an unknown context is not guessed at")
}
