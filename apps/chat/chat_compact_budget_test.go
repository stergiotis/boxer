package chat

import (
	"context"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/tokenmeter"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// allowReasoning gives a lane of the coordinator a reasoning allowance, as
// its description would.
func allowReasoning(coord *coordinator, lane string, tokens int32) {
	coord.mu.Lock()
	defer coord.mu.Unlock()
	info := coord.lanes[lane]
	info.summaryReasoning = tokens
	coord.lanes[lane] = info
}

// A lane's allowance is added to the ceiling, bounded by the context, and
// names the server's member; a lane without one is asked as before.
func TestASummarysBudget(t *testing.T) {
	c := projection.Constants{SummaryTokens: 1000}
	for _, tc := range []struct {
		name                string
		allowed, context    int32
		reasoning, ceilings int64
	}{
		{"no allowance", 0, 65536, 0, 1000},
		{"as allowed", 4096, 65536, 4096, 5096},
		{"at most a share of the context", 32768, 65536, 8192, 9192},
		{"an unknown context bounds nothing", 32768, 0, 32768, 33768},
		{"a negative one is none", -5, 65536, 0, 1000},
		{"the largest does not overflow", math.MaxInt32, math.MaxInt32, math.MaxInt32 / summaryReasoningShare, math.MaxInt32/summaryReasoningShare + 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := summaryBudgetOf(c, tc.allowed, tc.context)
			assert.Equal(t, tc.reasoning, b.reasoning)
			assert.Equal(t, tc.ceilings, int64(b.ceiling()))
			have := map[string]any{"top_k": 5}
			got := b.extra(have)
			assert.Len(t, have, 1, "the request's own members are not written to")
			if tc.reasoning == 0 {
				assert.Equal(t, have, got)
				assert.Nil(t, b.extra(nil))
				return
			}
			assert.Equal(t, map[string]any{"top_k": 5, llm.ReasoningBudgetField: tc.reasoning}, got)
			assert.Equal(t, map[string]any{llm.ReasoningBudgetField: tc.reasoning}, b.extra(nil))
		})
	}
	unbounded := summaryBudgetOf(c, math.MaxInt32, 0)
	assert.Positive(t, unbounded.ceiling(), "an allowance no context bounds does not overflow the ceiling")
}

// The allowance is the lane's word, taken from the host's description.
func TestTheSummaryAllowanceIsTheLanes(t *testing.T) {
	coord := newCoordinator(nil, nil, "c")
	assert.Zero(t, coord.summaryReasoning(llm.RouteNear), "nothing before the description")
	coord.setLanes(llm.Description{Lanes: []llm.LaneDescription{
		{Id: llm.RouteNear, Configured: true, SummaryReasoningTokens: 4096}, {Id: llm.RouteFar, Configured: true}}})
	assert.Equal(t, int32(4096), coord.summaryReasoning(llm.RouteNear))
	assert.Zero(t, coord.summaryReasoning(llm.RouteFar))
}

// The summariser's call carries the budget to the provider, through the
// service and its check against the journal; the turn's own calls do not.
func TestOnlyTheSummariserCarriesAReasoningBudget(t *testing.T) {
	for _, allowed := range []int32{0, 1500} {
		t.Run(strconv.Itoa(int(allowed)), func(t *testing.T) {
			near := &sizedModel{answerBytes: 16000}
			coord, cli, conv := sizedLanesRig(t, near, compactContext, &sizedModel{}, compactContext)
			allowReasoning(coord, llm.RouteNear, allowed)
			for i := range 6 {
				_, err := runTurn(context.Background(), cli, coord, conv.request("question "+strconv.Itoa(i)), nil)
				require.NoError(t, err)
			}
			require.Positive(t, near.summaries)
			require.NotEmpty(t, entriesOfKind(coord, agentrun.KindCompact))
			text := int32(constantsOf(coord, 0).SummaryTokens)
			for _, r := range near.seen {
				last := r.Messages[len(r.Messages)-1].Content
				if !strings.Contains(last, "Summarise everything before") {
					assert.NotContains(t, r.Extra, llm.ReasoningBudgetField, "a turn's call")
					continue
				}
				assert.Contains(t, last, summaryBudget{text: int64(text)}.lengthNote())
				assert.Equal(t, text+allowed, r.MaxTokens)
				if allowed == 0 {
					assert.NotContains(t, r.Extra, llm.ReasoningBudgetField, "a server that was not said to take it is not sent it")
					continue
				}
				assert.EqualValues(t, allowed, r.Extra[llm.ReasoningBudgetField])
				body, err := openaichat.DefaultRoute().Encode(r)
				require.NoError(t, err)
				assert.Contains(t, string(body), `"reasoning_budget_tokens":1500`, "a whole number on the wire")
			}
		})
	}
}

// Parts carry the budget and fit with it: near, which refuses a request that is
// over its context with its answer, refuses none.
func TestPartsCarryTheReasoningBudget(t *testing.T) {
	far := &sizedModel{answerBytes: 16000}
	near := &strictModel{context: compactContext, density: 4}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 8*compactContext)
	allowReasoning(coord, llm.RouteNear, 1<<20)
	talkOnFar(t, coord, cli, conv, 10)
	_, err := runTurn(context.Background(), cli, coord, conv.request("and now?"), nil)
	require.NoError(t, err)
	assert.Zero(t, near.refused)
	require.Greater(t, near.parts, 1)
	for _, r := range near.taken[:near.parts] {
		assert.EqualValues(t, compactContext/summaryReasoningShare, r.Extra[llm.ReasoningBudgetField])
		assert.Contains(t, r.Messages[1].Content, summaryBudget{text: constantsOf(coord, 0).SummaryTokens}.lengthNote())
	}
	assert.NotContains(t, near.taken[near.parts].Extra, llm.ReasoningBudgetField, "the turn")
	assert.Len(t, entriesOfKind(coord, agentrun.KindCompact), 1)
}

// A summary cut at the ceiling is no summary: its missing end would be
// taken for the whole. The history stays, and the journal says why.
func TestASummaryCutOffIsNotKept(t *testing.T) {
	model := &sizedModel{answerBytes: 16000, cutSummary: true}
	inst := appOver(t, model, agentrun.NewMemStore())
	inst.coord.setRoute("", true, compactContext)
	for _, q := range []string{"q1", "q2", "q3", "q4"} {
		require.True(t, inst.startTurn(q))
		drainUntil(t, inst)
	}
	require.Equal(t, 1, model.summaries)
	assert.True(t, strings.HasPrefix(inst.conv.entries[len(inst.conv.entries)-1].text, "answer "), "the turn was answered")
	assert.Empty(t, entriesOfKind(inst.coord, agentrun.KindCompact))
	outcomes := summaryOutcomes(inst.coord)
	require.Len(t, outcomes, 1)
	assert.Contains(t, outcomes[0].Body, errSummaryCut.Error())
	names, steps := compactSteps(inst)
	require.Equal(t, []string{"failed"}, names)
	assert.Contains(t, steps[0].result, errSummaryCut.Error())
	for _, r := range model.seen {
		for _, m := range r.Messages {
			assert.NotContains(t, m.Content, "SUMMARY of the ear", "the cut text goes into no request")
		}
	}
}

// A whole request that has too little room for the allowance has the
// reasoning shortened; it is read in parts only where the shortest
// reasoning does not fit either, and without an allowance as before.
func TestReasoningIsShortenedBeforeASummaryGoesInParts(t *testing.T) {
	const ctx, instruction = 16384, "sum up"
	fixed := tokenmeter.Estimate([]openaichat.Message{{Content: instruction}}) + 1024
	for _, tc := range []struct {
		name          string
		allowed, room int64
		want          int64
		fits          bool
	}{
		{"room for all of it", 2048, 2048, 2048, true},
		{"shortened to the room", 2048, 2047, 2047 - summaryEstimateMargin, true},
		{"shortened to the least", 2048, minSummaryReasoning + summaryEstimateMargin, minSummaryReasoning, true},
		{"less than the least", 2048, minSummaryReasoning + summaryEstimateMargin - 1, 2048, false},
		{"a small allowance that fits", 100, 100, 100, true},
		{"a small allowance that does not", 100, 99, 100, false},
		{"no allowance, just fits", 0, 0, 0, true},
		{"no allowance, does not", 0, -1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, fits := wholeBudget(projection.Plan{Estimated: ctx - fixed - tc.room}, instruction, summaryBudget{text: 1024, reasoning: tc.allowed}, ctx)
			assert.Equal(t, tc.fits, fits)
			assert.Equal(t, tc.want, b.reasoning)
			assert.EqualValues(t, 1024, b.text, "the summary's own room stays")
			if fits {
				assert.LessOrEqual(t, b.reasoning, tc.room)
			}
		})
	}
}

// A part leaves room for the answer with its reasoning and for a summary so
// far that filled the same ceiling.
func TestAPartIsShorterByTheReasoning(t *testing.T) {
	plain, reasoning := summaryBudget{text: 1024}, summaryBudget{text: 1024, reasoning: 2048}
	assert.Equal(t, 2*2048*4*partFillPercent/100, partBytes(compactContext, plain)-partBytes(compactContext, reasoning))
}

// The allowance is that of the lane the summary goes to.
func TestASummaryOnFarHasFarsAllowance(t *testing.T) {
	far := &sizedModel{answerBytes: 16000}
	coord, cli, conv := sizedLanesRig(t, &sizedModel{}, compactContext, far, compactContext)
	allowReasoning(coord, llm.RouteNear, 1500)
	allowReasoning(coord, llm.RouteFar, 700)
	coord.setLanePin(llm.RouteFar)
	for i := range 6 {
		_, err := runTurn(context.Background(), cli, coord, conv.request("question "+strconv.Itoa(i)), nil)
		require.NoError(t, err)
	}
	require.Positive(t, far.summaries)
	for _, r := range far.seen {
		if strings.Contains(r.Messages[len(r.Messages)-1].Content, "Summarise everything before") {
			assert.EqualValues(t, 700, r.Extra[llm.ReasoningBudgetField])
		}
	}
}

// The forecast of a migration counts the target's allowance.
func TestTheForecastCountsTheAllowance(t *testing.T) {
	far := &sizedModel{answerBytes: 16000}
	near := &strictModel{context: compactContext, density: 4}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 8*compactContext)
	talkOnFar(t, coord, cli, conv, 10)
	without := coord.forecastHistory(llm.RouteNear)
	allowReasoning(coord, llm.RouteNear, 2048)
	with := coord.forecastHistory(llm.RouteNear)
	require.Equal(t, prepSummarise, with.prep)
	assert.Greater(t, with.parts, without.parts, "shorter parts are more parts")
}

// A part cut at the ceiling fails the summary, as a whole one does: the
// parts after it would go on from a text without its end.
func TestAPartCutOffLeavesNoCompaction(t *testing.T) {
	far := &sizedModel{answerBytes: 16000}
	near := &strictModel{context: compactContext, density: 4, cutPart: 2}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 8*compactContext)
	talkOnFar(t, coord, cli, conv, 10)
	_, err := runTurn(context.Background(), cli, coord, conv.request("and now?"), nil)
	require.Error(t, err, "the whole history does not fit")
	assert.Equal(t, 2, near.parts, "no part is read after the cut one")
	assert.Empty(t, entriesOfKind(coord, agentrun.KindCompact))
	outcomes := summaryOutcomes(coord)
	require.Len(t, outcomes, 2)
	assert.Contains(t, outcomes[1].Body, errSummaryCut.Error())
}

// The length is a round number of words that fits the summary's own room,
// whatever the model may reason beside it.
func TestTheSummaryLengthNote(t *testing.T) {
	for text, words := range map[int64]string{1024: "500", 256: "100", 60: "50"} {
		for _, reasoning := range []int64{0, 2048} {
			assert.Contains(t, summaryBudget{text: text, reasoning: reasoning}.lengthNote(), "at most "+words+" words")
		}
	}
}

// What is sent is the shortened budget: over histories of several sizes a
// whole request with its ceiling stays within the context, and some of them
// have the reasoning shortened.
func TestAShortenedBudgetIsTheOneSent(t *testing.T) {
	shortened := 0
	for answer := 6000; answer <= 16000; answer += 1000 {
		near := &sizedModel{answerBytes: answer}
		coord, cli, conv := sizedLanesRig(t, near, compactContext, &sizedModel{}, compactContext)
		allowReasoning(coord, llm.RouteNear, 1<<20)
		for i := range 10 {
			_, err := runTurn(context.Background(), cli, coord, conv.request("question "+strconv.Itoa(i)), nil)
			require.NoError(t, err)
		}
		for _, r := range near.seen {
			if !strings.Contains(r.Messages[len(r.Messages)-1].Content, "Summarise everything before") {
				continue
			}
			assert.LessOrEqual(t, tokenmeter.Estimate(r.Messages)+int64(r.MaxTokens), int64(compactContext), "answers of %d bytes", answer)
			if r.MaxTokens < 1024+compactContext/summaryReasoningShare {
				shortened++
				assert.EqualValues(t, r.MaxTokens-1024, r.Extra[llm.ReasoningBudgetField], "the server is told the shortened budget")
			}
		}
	}
	assert.Positive(t, shortened)
}
