package chat

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// servedIn is an account of a call: tokens read and written, and the times.
func servedIn(queueMs int64, readTokens int32, readMs int64, answerTokens int32, answerMs int64) openaichat.ServerAccount {
	return openaichat.ServerAccount{QueueMs: option.Some(queueMs), ReadTokens: option.Some(readTokens), ReadMs: option.Some(readMs),
		AnswerTokens: option.Some(answerTokens), AnswerMs: option.Some(answerMs)}
}

// A long call's line names the stage that took over half of it; a short
// call, a failed one, and a server that left the longest stage out get no
// guess.
func TestALongCallSaysWhatItsTimeWentTo(t *testing.T) {
	step := func(took time.Duration, a openaichat.ServerAccount) *turnStep {
		return &turnStep{kind: stepModel, done: true, took: took, account: a}
	}
	assert.Equal(t, " · mostly reading", waitNote(step(41*time.Second, servedIn(500, 30000, 30000, 200, 9000))))
	assert.Equal(t, " · mostly writing", waitNote(step(41*time.Second, servedIn(0, 300, 1000, 1500, 39000))))
	assert.Equal(t, " · mostly waiting for its turn", waitNote(step(41*time.Second, servedIn(30000, 300, 1000, 100, 9000))))
	assert.Empty(t, waitNote(step(9*time.Second, servedIn(0, 9000, 8000, 10, 500))), "short")
	assert.Empty(t, waitNote(step(41*time.Second, openaichat.ServerAccount{})), "a server that says nothing")
	assert.Empty(t, waitNote(step(41*time.Second, openaichat.ServerAccount{ReadMs: option.Some(int64(9000))})), "most of the time is in a stage it left out")
	failed := step(41*time.Second, servedIn(0, 30000, 40000, 0, 0))
	failed.failed = true
	assert.Empty(t, waitNote(failed))

	slow := step(41*time.Second, servedIn(0, 30000, 30000, 200, 9000))
	slow.pace = paceSlow
	assert.True(t, strings.HasSuffix(readerStepLine(slow), "answered · mostly reading · slow for its size"), readerStepLine(slow))
	assert.Contains(t, stepLine(slow), "mostly reading · slow for its size")

	// The answer keeps it: its own call is not among the steps listed later.
	conv := &conversation{entries: []entry{{speaker: speakerUser, text: "q"}}}
	conv.landTurn(llm.Request{}, &turnResult{final: llm.Response{Content: "a"}, steps: []turnStep{*slow}}, nil, 1)
	assert.Equal(t, "took 41.0 s · mostly reading · slow for its size", conv.entries[1].wait)
	conv.landTurn(llm.Request{}, &turnResult{final: llm.Response{Content: "b"}, steps: []turnStep{{kind: stepModel, done: true, took: time.Second}}}, nil, 2)
	assert.Empty(t, conv.entries[2].wait, "a short call needs no word")
}

// A call is slow against the other calls of its lane, by what it read and
// wrote; a wait for a place is not slowness, and too few calls say nothing.
func TestACallIsComparedWithOthersOfItsLane(t *testing.T) {
	log := &servedLog{}
	note := func(lane string, a openaichat.ServerAccount) paceE {
		log.note(servedConversation, "conv", lane, llm.Response{Account: a})
		return log.paceOf(lane, a)
	}
	assert.Equal(t, paceUnknown, note("", servedIn(0, 1000, 1000, 100, 2000)))
	assert.Equal(t, paceUnknown, note("", servedIn(0, 2000, 2100, 200, 4100)))
	assert.Equal(t, paceUnknown, note("", servedIn(0, 1500, 1400, 100, 2100)))
	assert.Equal(t, paceNormal, note("", servedIn(0, 30000, 31000, 400, 8000)), "long because it is large")
	assert.Equal(t, paceNormal, note("", servedIn(90000, 3000, 3000, 100, 2000)), "waiting is not slowness")
	assert.Equal(t, paceSlow, note("", servedIn(0, 3000, 9000, 100, 5000)))
	assert.Equal(t, paceNormal, note("", servedIn(0, 10, 900, 300, 6000)), "a few tokens read are left out")
	assert.Equal(t, paceUnknown, note("far", servedIn(0, 3000, 9000, 100, 5000)), "another lane is another server")
	assert.Equal(t, paceUnknown, log.paceOf("", openaichat.ServerAccount{}))

	// A call is not compared with itself, and one just like it counts.
	log = &servedLog{}
	same := servedIn(0, 1000, 1000, 100, 2000)
	assert.Equal(t, paceUnknown, note("", same))
	assert.Equal(t, paceUnknown, note("", same))
	assert.Equal(t, paceUnknown, note("", same), "two others are too few")
	assert.Equal(t, paceNormal, note("", same))
	assert.Equal(t, paceUnknown, (*servedLog)(nil).paceOf("", servedIn(0, 1000, 1000, 100, 2000)))
}

// The same call with the same answer is named from the third time on; a
// call whose answer changes makes progress.
func TestARepeatedToolCallIsNamed(t *testing.T) {
	var tr turnSteps
	run := func(call, result string) string {
		i := tr.begin(turnStep{kind: stepTool, name: "read_state", call: call})
		tr.finish(i, func(s *turnStep) { s.result = result })
		steps, _, _ := tr.snapshot(0)
		return readerStepLine(&steps[len(steps)-1])
	}
	assert.NotContains(t, run("a", "x"), "circles")
	assert.NotContains(t, run("a", "x"), "circles")
	assert.NotContains(t, run("a", "y"), "circles", "another answer")
	assert.NotContains(t, run("b", "x"), "circles", "another call")
	assert.Contains(t, run("a", "x"), "same call and answer 3 times, may be going in circles")

	one := callSignature("f", map[string]any{"b": 1, "a": 2})
	assert.Equal(t, one, callSignature("f", map[string]any{"a": 2, "b": 1}))
}

func TestTextThatRepeatsIsSeen(t *testing.T) {
	varied := "First the tables, then their columns. The orders table is the largest of the three, so it is read last. "
	loop := "Wait, let me check the column names again. "
	for _, tc := range []struct {
		name string
		text string
		want bool
	}{
		{"a loop after an opening", varied + strings.Repeat(loop, 10), true},
		{"a loop cut in the middle", varied + strings.Repeat(loop, 10) + loop[:17], true},
		{"a long passage", strings.Repeat(varied+loop+"So the answer has to name both. ", 4), true},
		{"three times is not yet a loop", varied + strings.Repeat(varied, 2), false},
		{"prose", varied + loop, false},
		{"a rule", varied + strings.Repeat("-", 800), false},
		{"a table of zeros", strings.Repeat("| 0 | 0 | 0 |\n", 80), false},
		{"a word over and over", strings.Repeat("ha ", 200), false},
		{"nothing", "", false},
	} {
		assert.Equal(t, tc.want, circles(tc.text), tc.name)
	}
}

// A running call that starts to repeat itself says so while it runs, and
// stops saying so when it moves on.
func TestARunningCallThatRepeatsItselfSaysSo(t *testing.T) {
	var tr turnSteps
	i := tr.begin(turnStep{kind: stepModel})
	line := func() string {
		steps, _, _ := tr.snapshot(0)
		return readerStepLine(&steps[0])
	}
	tr.grow(i, llm.Delta{Reasoning: "Let me look at the tables first. "})
	assert.Contains(t, line(), "reasoning")
	for range 20 {
		tr.grow(i, llm.Delta{Reasoning: "Wait, let me check the column names again. "})
	}
	assert.Contains(t, line(), "may be going in circles")
	tr.grow(i, llm.Delta{Content: strings.Repeat("The answer has many different words in it: "+time.Unix(0, 0).UTC().String()+" ", 2) + strings.Repeat("x", 600)})
	assert.Contains(t, line(), "writing the answer")
	tr.finish(i, func(s *turnStep) { s.circling = false })
	assert.Contains(t, line(), "answered")
}

// A step whose line says that something is off is not folded away with the
// routine ones around it.
func TestAStepThatStandsOutIsNotFolded(t *testing.T) {
	routine := turnStep{kind: stepModel, done: true}
	assert.False(t, routine.standsOut())
	assert.True(t, (&turnStep{kind: stepTool, done: true, sameCalls: sameCallFrom}).standsOut())
	assert.True(t, (&turnStep{kind: stepModel, done: true, circling: true}).standsOut())
	assert.True(t, (&turnStep{kind: stepModel, done: true, took: 20 * time.Second, pace: paceSlow}).standsOut())
	assert.False(t, (&turnStep{kind: stepModel, done: true, took: 2 * time.Second, pace: paceSlow}).standsOut(), "too short to matter")

	inst := newApp()
	steps := []turnStep{routine, routine, {kind: stepModel, done: true, circling: true}, routine, routine}
	assert.Equal(t, 2, inst.routineRun(steps, 0))
}
