package chat

import (
	"encoding/json/jsontext"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// The steps are what a turn with tools did, step by step, as it happens: each
// model call with what it wrote and how long it took, each tool call with
// its arguments and what came back. The tool loop records them on the
// coordinator; the waiting bubble draws them while the turn runs, and the
// tool entries of a landed turn keep their steps to inspect.

// stepKindE is what a step of a turn is.
type stepKindE uint8

const (
	stepModel stepKindE = iota
	stepTool
	// stepCompact is a compaction (ADR-0316): made, refused, failed, or
	// compaction going off for the conversation. Its name is the outcome,
	// its result why or what it cut.
	stepCompact
)

// Bounds on what a step keeps of the text it shows: a result or a
// reasoning can be long, and a turn keeps every step.
const (
	stepArgsMax      = 4 << 10
	stepResultMax    = 16 << 10
	stepReasoningMax = 4 << 10
	stepContentMax   = 4 << 10
)

// turnStep is one step: a model call (round, text, reasoning, tokens, the
// tools it asked for) or a tool call (name, title, arguments, result, the
// transcript's line).
type turnStep struct {
	kind  stepKindE
	round int
	// name is a tool's name; title the person's title the model gave it.
	name  string
	title string
	// args is a tool call's arguments as the model sent them, indented;
	// result what the model read back, bounded.
	args   string
	result string
	// activity is the transcript's line for a tool call.
	activity string
	// content and reasoning are what a model call wrote beside its tool
	// calls, bounded; tools how many it asked for. While the call runs
	// they are what its stream has written so far, whole, and asking the
	// tools it began to call (ADR-0286 §SD4).
	content   string
	reasoning string
	tools     int
	asking    []string
	inTokens  int32
	outTokens int32
	// account is what the model's server said of its own work on the call
	// (llm.Response.Account), zero when it said nothing.
	account openaichat.ServerAccount
	// reread and changed are the model service's count of what the call
	// read again of the conversation's previous prompt: with the request
	// continuing it, and with the request changed (llm.Response).
	reread  option.Option[int64]
	changed option.Option[int64]
	// pace is how the server's time for a model call compares with the
	// conversation's other calls; circling says that what the call writes
	// repeats itself, and watched how much was written at the last look.
	pace     paceE
	circling bool
	watched  int
	// call is a tool call as compared with others: its name and arguments,
	// the title aside. sameCalls counts the turn's calls that were the same
	// and got the same answer, this one included.
	call      string
	sameCalls int
	started   time.Time
	took      time.Duration
	done      bool
	// waitSince is when a tool call began waiting on the person — a
	// widening to decide, a proposal to accept, a request for access —
	// zero while it does not; waited is how long it waited in all.
	waitSince time.Time
	waited    time.Duration
	// held is why the host's metering rules hold the running model call
	// back, and resumeAt when it is sent again; empty while none does.
	// heldFor is how long calls of the step were held in all.
	held      string
	heldSince time.Time
	resumeAt  time.Time
	heldFor   time.Duration
	// refused marks a tool call the host or the coordinator refused, and
	// failed a model call that did not answer.
	refused bool
	failed  bool
	// effect is a tool call's declared effect class (ADR-0269 §SD5), for
	// its level (ADR-0323).
	effect string
}

// turnSteps is the running turn's steps, written by the tool loop and read
// by the window; ver moves with every change so the window copies only on
// news. A nil turnSteps records nothing.
type turnSteps struct {
	mu    sync.Mutex
	steps []turnStep
	ver   uint64
	// acts moves when a tool call starts, finishes, or starts or stops
	// waiting on the person: the moments the host's grants and action
	// records can have changed. Unlike ver it does not move with what the
	// model streams.
	acts uint64
	// base is the handle of the turn's first step. Handles are not reused
	// across turns, so a stopped turn's late finish or delta misses the
	// next turn's steps.
	base int
}

// reset starts a turn's steps.
func (inst *turnSteps) reset() {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.base += len(inst.steps)
	inst.steps = nil
	inst.ver++
	inst.mu.Unlock()
}

// begin appends a running step and returns its handle.
func (inst *turnSteps) begin(s turnStep) (i int) {
	if inst == nil {
		return -1
	}
	s.started = time.Now()
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.steps = append(inst.steps, s)
	inst.ver++
	if s.kind == stepTool {
		inst.acts++
	}
	return inst.base + len(inst.steps) - 1
}

// stepLocked is the step a handle names in this turn, or nil.
func (inst *turnSteps) stepLocked(i int) *turnStep {
	i -= inst.base
	if i < 0 || i >= len(inst.steps) {
		return nil
	}
	return &inst.steps[i]
}

// rename says what a running step is at now.
func (inst *turnSteps) rename(i int, name string) {
	if inst == nil || i < 0 {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if s := inst.stepLocked(i); s != nil && s.name != name {
		s.name = name
		inst.ver++
	}
}

// finish completes step i through f.
func (inst *turnSteps) finish(i int, f func(s *turnStep)) {
	if inst == nil || i < 0 {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	s := inst.stepLocked(i)
	if s == nil {
		return
	}
	f(s)
	s.took, s.done = time.Since(s.started), true
	s.sameCalls = inst.countSameLocked(s)
	if !s.waitSince.IsZero() {
		s.waited += time.Since(s.waitSince)
		s.waitSince = time.Time{}
	}
	inst.ver++
	if s.kind == stepTool {
		inst.acts++
	}
}

// grow adds what the model wrote to running step i (ADR-0286 §SD4). The
// text is advisory: finish replaces it with the reply's.
func (inst *turnSteps) grow(i int, d llm.Delta) {
	if inst == nil || i < 0 {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	s := inst.stepLocked(i)
	if s == nil || s.done {
		return
	}
	s.content += d.Content
	s.reasoning += d.Reasoning
	s.asking = append(s.asking[:len(s.asking):len(s.asking)], d.Tools...)
	s.watch()
	inst.ver++
}

// personWait marks the running tool call as waiting on the person, or as
// no longer waiting, adding the wait to what it waited.
func (inst *turnSteps) personWait(on bool) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for i := len(inst.steps) - 1; i >= 0; i-- {
		s := &inst.steps[i]
		if s.kind != stepTool || s.done {
			continue
		}
		switch {
		case on && s.waitSince.IsZero():
			s.waitSince = time.Now()
		case !on && !s.waitSince.IsZero():
			s.waited += time.Since(s.waitSince)
			s.waitSince = time.Time{}
		}
		inst.ver++
		inst.acts++
		return
	}
}

// hold marks the running step as held back by the host until resumeAt.
func (inst *turnSteps) hold(why string, resumeAt time.Time) {
	inst.running(func(s *turnStep) {
		s.held, s.heldSince, s.resumeAt = why, time.Now(), resumeAt
	})
}

// resume ends hold, adding the wait to what the step was held.
func (inst *turnSteps) resume() {
	inst.running(func(s *turnStep) {
		if s.held != "" {
			s.heldFor += time.Since(s.heldSince)
			s.held, s.heldSince, s.resumeAt = "", time.Time{}, time.Time{}
		}
	})
}

// running changes the latest step that still runs through f.
func (inst *turnSteps) running(f func(s *turnStep)) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for i := len(inst.steps) - 1; i >= 0; i-- {
		if s := &inst.steps[i]; !s.done {
			f(s)
			inst.ver++
			return
		}
	}
}

// toolActivity is acts: a reader that keeps it knows whether a tool call
// started, finished or waited since.
func (inst *turnSteps) toolActivity() (acts uint64) {
	if inst == nil {
		return 0
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.acts
}

// waitingOnPerson says the step waits on the person now.
func (inst *turnStep) waitingOnPerson() bool {
	return !inst.done && !inst.waitSince.IsZero()
}

// snapshot copies the steps when they moved past ver; changed says whether
// they did.
func (inst *turnSteps) snapshot(ver uint64) (steps []turnStep, now uint64, changed bool) {
	if inst == nil {
		return nil, ver, false
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.ver == ver {
		return nil, ver, false
	}
	return append([]turnStep(nil), inst.steps...), inst.ver, true
}

// clip keeps the first n bytes of s, saying how much it left out.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n… " + strconv.Itoa(len(s)-cut) + " bytes more"
}

// clipTail keeps the last n bytes of s, saying how much it left out.
func clipTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := len(s) - n
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return "… " + strconv.Itoa(cut) + " bytes before\n" + s[cut:]
}

// indentArgs is a tool call's arguments as the person reads them: indented
// when they are JSON, as sent when not.
func indentArgs(raw string) string {
	v := jsontext.Value(raw)
	if v.Indent(jsontext.WithIndent("  ")) != nil {
		return clip(raw, stepArgsMax)
	}
	return clip(string(v), stepArgsMax)
}

// stepsOfTools pairs each tool step of a landed turn with the model step
// that asked for it and the compaction before it, each only on the
// round's first tool step: the details a tool entry keeps. The tool steps
// are in the order of the turn's activity lines.
func stepsOfTools(steps []turnStep) (out [][]turnStep) {
	var before []turnStep
	for i := range steps {
		s := &steps[i]
		if s.kind != stepTool {
			before = append(before, *s)
			continue
		}
		out = append(out, append(before, *s))
		before = nil
	}
	return
}
