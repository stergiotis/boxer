package chat

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// Whether a wait was a normal one: what most of a long model call went
// to, whether the server took longer over it than over the conversation's
// other calls, and whether the model is repeating itself. All of it comes
// from the calls of this conversation; a stage the server does not report
// is not guessed.

const (
	// waitExplainFrom is the least a model call took for its line to say
	// what the time went to.
	waitExplainFrom = 10 * time.Second

	// paceCalls is how many other calls a rate is taken from at least.
	paceCalls = 3
	// paceReadTokens and paceAnswerTokens are the least a call read or
	// wrote for its rate to count: under them the rate is mostly overhead.
	paceReadTokens   = 256
	paceAnswerTokens = 32
	// paceSlowFrom is how many times its expected time a call takes to be
	// called slow. Rates vary by a third or so with the prompt's length and
	// the machine's clock.
	paceSlowFrom = 1.6

	// sameCallFrom is the repetition of a tool call, with the same answer
	// each time, that its line names.
	sameCallFrom = 3
)

// paceE is how a call's time compares with the conversation's other calls.
type paceE uint8

const (
	paceUnknown paceE = iota
	paceNormal
	paceSlow
)

// waitNote is what a long finished model call's line says of its time:
// the stage that took most of it, and how it compares for its size.
func waitNote(s *turnStep) (note string) {
	if s.kind != stepModel || !s.done || s.failed || s.took < waitExplainFrom {
		return
	}
	most := ""
	var longest int64
	for _, stage := range []struct {
		ms   int64
		word string
	}{
		{s.account.QueueMs.Val, "waiting for its turn"},
		{s.account.ReadMs.Val, "reading"},
		{s.account.AnswerMs.Val, "writing"},
	} {
		if stage.ms > longest {
			most, longest = stage.word, stage.ms
		}
	}
	// Over half of the whole: no stage the server left out can be longer.
	if 2*longest > s.took.Milliseconds() {
		note = " · mostly " + most
	}
	switch s.pace {
	case paceNormal:
		note += " · normal for its size"
	case paceSlow:
		note += " · slow for its size"
	}
	return
}

// paceOf compares the server's time for a call on a lane with what the
// conversation's other calls there make of its size: its tokens read and
// written, each at the median rate. The wait for a place is not part of
// it. Unknown where the server reports no times, where too few calls can
// be compared, or where they cover less than half of the call's time.
func (inst *servedLog) paceOf(lane string, a openaichat.ServerAccount) paceE {
	if inst == nil || a.IsZero() {
		return paceUnknown
	}
	if lane == "" {
		lane = llm.RouteNear
	}
	var read, answer []float64
	inst.mu.Lock()
	itself := false
	for i := len(inst.calls) - 1; i >= 0; i-- {
		call := &inst.calls[i]
		if call.lane != lane {
			continue
		}
		if !itself && call.account == a {
			itself = true
			continue
		}
		if r, ok := msPerToken(call.account.ReadMs.Val, call.account.ReadTokens.Val, paceReadTokens); ok {
			read = append(read, r)
		}
		if r, ok := msPerToken(call.account.AnswerMs.Val, call.account.AnswerTokens.Val, paceAnswerTokens); ok {
			answer = append(answer, r)
		}
	}
	inst.mu.Unlock()
	var took, expected float64
	add := func(ms int64, n int32, least int32, rates []float64) {
		if _, ok := msPerToken(ms, n, least); ok && len(rates) >= paceCalls {
			slices.Sort(rates)
			took += float64(ms)
			expected += float64(n) * rates[len(rates)/2]
		}
	}
	add(a.ReadMs.Val, a.ReadTokens.Val, paceReadTokens, read)
	add(a.AnswerMs.Val, a.AnswerTokens.Val, paceAnswerTokens, answer)
	switch {
	case expected <= 0 || 2*took < float64(a.ReadMs.Val+a.AnswerMs.Val):
		return paceUnknown
	case took >= paceSlowFrom*expected:
		return paceSlow
	}
	return paceNormal
}

// msPerToken is a stage's rate, where it did enough for one.
func msPerToken(ms int64, n int32, least int32) (rate float64, ok bool) {
	if ms <= 0 || n < least {
		return 0, false
	}
	return float64(ms) / float64(n), true
}

// circledNote says that a finished call ended repeating itself.
func circledNote(s *turnStep) string {
	if !s.done || !s.circling {
		return ""
	}
	return " · ended repeating itself"
}

const tipWait = "What the last model call of this answer went to, as its server reports it. Normal or slow compares it with this conversation's other calls to the same server, by how much each read and wrote."

// answerWait is the line under an answer whose model call took long: how
// long, what for, and whether that was usual. Empty where there is nothing
// to say but the time.
func answerWait(steps []turnStep) string {
	if len(steps) == 0 {
		return ""
	}
	s := &steps[len(steps)-1]
	if note := waitNote(s) + circledNote(s); note != "" {
		return "took " + duration(s.took) + note
	}
	return ""
}

// repeatNote says that a tool call was made before in the turn, with the
// same arguments and the same answer.
func repeatNote(s *turnStep) string {
	if s.sameCalls < sameCallFrom {
		return ""
	}
	return " · same call and answer " + strconv.Itoa(s.sameCalls) + " times, may be going in circles"
}

// standsOut says that the step's line names something the person may want
// to act on: a call made over and over, a text that repeats itself, a
// server slower than it was.
func (inst *turnStep) standsOut() bool {
	return inst.sameCalls >= sameCallFrom || inst.circling || waitNote(inst) != "" && inst.pace == paceSlow
}

// countSameLocked is how many finished tool steps of the turn made s's call
// and got its answer, s included.
func (inst *turnSteps) countSameLocked(s *turnStep) (n int) {
	if s.kind != stepTool || s.call == "" {
		return 0
	}
	n = 1
	for i := range inst.steps {
		o := &inst.steps[i]
		if o != s && o.done && o.kind == stepTool && o.call == s.call && o.result == s.result {
			n++
		}
	}
	return
}

const (
	// circleTimes is how many times over a text's end repeats for the
	// model to be called going in circles, and circleBytes the least the
	// repetition covers.
	circleTimes = 4
	circleBytes = 320
	// circlePeriodMax bounds the passage looked for.
	circlePeriodMax = 600
	// circleLetters is the least letters in the passage, so that a rule, a
	// table's border or a row of zeros is not one.
	circleLetters = 12
	// circleCheckEvery is how much a running call writes between two looks.
	circleCheckEvery = 512
)

// circles says whether the end of text is one passage over and over.
func circles(text string) bool {
	for period := 1; period <= circlePeriodMax; period++ {
		span := max(circleTimes*period, circleBytes)
		if span > len(text) {
			return false
		}
		tail := text[len(text)-span:]
		if tail[period:] != tail[:span-period] {
			continue
		}
		letters := 0
		for _, r := range strings.ToValidUTF8(tail[:period], "") {
			if unicode.IsLetter(r) {
				letters++
			}
		}
		// The least period decides: a longer one is a multiple of it.
		return letters >= circleLetters
	}
	return false
}

// watch looks at what a running call has written since the last look.
func (inst *turnStep) watch() {
	n := len(inst.content) + len(inst.reasoning)
	if n-inst.watched < circleCheckEvery {
		return
	}
	inst.watched = n
	inst.circling = inst.circlesNow()
}

// circlesNow says whether what the call writes at present repeats: the
// answer once it has begun, the reasoning before.
func (inst *turnStep) circlesNow() bool {
	if inst.content != "" {
		return circles(inst.content)
	}
	return circles(inst.reasoning)
}
