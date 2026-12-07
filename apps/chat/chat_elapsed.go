package chat

import (
	"context"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
)

// Telling the model its time. A model has no clock: what it is sent carries
// no time, so over a long turn it can only guess how long it has worked,
// and it guesses badly. The host tells it, in notes that are entries of the
// turn like any other, so each stays where it was written and a later round
// resends it unchanged:
//
//   - when a turn starts, what time it is and how long ago the turn before
//     ended (with the clock on), and the working time the turn may take
//     (with a budget);
//   - each time the turn's working time has passed another step, the time
//     so far and, with a budget, what remains of it;
//   - once, when a tenth of the budget is left, that the answer is due.
//
// A turn's rounds of tool calls are a budget of the same kind, and the one
// a model that works fast meets first: with a step in rounds set, the
// starting note names the limit, a note says how many are used and left
// each time that many more are, and the answer is said to be due when a
// tenth of them is left.
//
// The tool read_clock (chat_clock.go) answers the same figures on demand.

// ElapsedStepEnv is the step of working time a turn is told its duration
// at. It is a limit of the profile.
var ElapsedStepEnv = env.NewDuration(env.Spec{
	Name:        "BOXER_CHAT_ELAPSED_STEP",
	Default:     "0s",
	Description: "the working time of a chat turn after which the model is told how long the turn has taken so far, and again each time that much more has passed, such as 5m; the time the turn waited on the person does not count, and 0 tells the model nothing",
	Category:    env.CategoryE("boxer-chat"),
})

// TurnBudgetEnv is the working time a turn is told it may take. It is a
// limit of the profile.
var TurnBudgetEnv = env.NewDuration(env.Spec{
	Name:        "BOXER_CHAT_TURN_BUDGET",
	Default:     "0s",
	Description: "the working time a chat turn is told it may take, such as 45m: the model is told it when the turn starts, the notes of BOXER_CHAT_ELAPSED_STEP and the tool read_clock say what remains of it, and one note says the answer is due when a tenth is left; it tells the model and stops nothing, which is a stop's or the host's to do, and 0 tells the model of no budget",
	Category:    env.CategoryE("boxer-chat"),
})

// RoundsStepEnv is the step in rounds a turn is told its rounds at. It is a
// limit of the profile.
var RoundsStepEnv = env.NewInt(env.Spec{
	Name:        "BOXER_CHAT_ROUNDS_STEP",
	Default:     "0",
	Description: "the rounds of tool calls of a chat turn after which the model is told how many of the turn's rounds (BOXER_CHAT_ROUNDS) it has used and has left, and again each time that many more are used, such as 25; the model is told the limit when the turn starts and that its answer is due when a tenth of the rounds is left, and 0 tells it nothing as it works",
	Category:    env.CategoryE("boxer-chat"),
})

// The names of the notes: the one a turn starts with, and the one of its
// duration.
const (
	turnTimeNoteName = "turn-time"
	elapsedNoteName  = "elapsed"
)

// timeUnit is the unit the notes count in: minutes, or seconds where the
// step is under a minute.
func timeUnit(step time.Duration) time.Duration {
	if step > 0 && step < time.Minute {
		return time.Second
	}
	return time.Minute
}

// spanText is d in whole units, as a person reads it: 6 minutes, 1 minute,
// 45 seconds.
func spanText(d time.Duration, unit time.Duration) string {
	name := "minute"
	if unit == time.Second {
		name = "second"
	}
	n := int64(max(d, 0) / unit)
	if n != 1 {
		name += "s"
	}
	return strconv.FormatInt(n, 10) + " " + name
}

// leftText is what remains of a budget as a clause: 39 minutes are left, 1
// minute is left, less than a minute is left.
func leftText(left time.Duration, unit time.Duration) string {
	switch n := int64(left / unit); {
	case n < 1 && unit == time.Second:
		return "less than a second is left"
	case n < 1:
		return "less than a minute is left"
	case n == 1:
		return spanText(left, unit) + " is left"
	}
	return spanText(left, unit) + " are left"
}

// elapsedNote is the note's text for a turn without a budget that has
// worked that long: in whole minutes, or in whole seconds where the step is
// under a minute.
func elapsedNote(working time.Duration, step time.Duration) string {
	return "You have been working on this turn for " + spanText(working, timeUnit(step)) + "."
}

// usageNote is the note's text for a turn that has worked that long of its
// budget: the time so far, what is left, and in the turn's last tenth that
// the answer is due. Without a budget it is elapsedNote.
func usageNote(working time.Duration, step time.Duration, budget time.Duration, due bool) string {
	if budget <= 0 {
		return elapsedNote(working, step)
	}
	unit := timeUnit(step)
	s := "You have been working on this turn for " + spanText(working, unit)
	if working >= budget {
		return s + ": the " + spanText(budget, unit) + " it may take are used up. Give your answer now."
	}
	s += " of the " + spanText(budget, unit) + " it may take; " + leftText(budget-working, unit)
	if due {
		return s + ". " + dueNote
	}
	return s + "."
}

// roundsNote is the note's text for a turn at that round of its limit: the
// rounds used and those left, the running one among them.
func roundsNote(round int, limit int) string {
	left := max(limit-round, 0)
	s := "You have used " + strconv.Itoa(round) + " of this turn's " + strconv.Itoa(limit) + " rounds of tool calls; " + strconv.Itoa(left)
	if left == 1 {
		return s + " is left."
	}
	return s + " are left."
}

// dueNote says the answer is due.
const dueNote = "Finish what you are doing and give your answer now."

// turnTimeNote is the note a turn starts with: with the clock, what time it
// is and, when a turn came before by a minute or more, how long ago it
// ended; with a budget of time or a step in rounds, what the turn may take
// and where the model reads what is left of it. Empty when there is none of
// these.
func turnTimeNote(now time.Time, gap time.Duration, t tellTerms, limit int) (s string) {
	if t.clock {
		s = "It is " + now.Format("Monday, 2 January 2006, 15:04 (UTC-07:00)") + "."
		if gap >= time.Minute {
			s += " The turn before this one ended " + roughDuration(gap) + " ago."
		}
	}
	timed, rounds := t.budget > 0, t.roundsStep > 0 && limit > 0
	if !timed && !rounds {
		return
	}
	if s != "" {
		s += " "
	}
	s += "This turn may take "
	of := "how much of it is"
	switch {
	case timed && rounds:
		s += spanText(t.budget, timeUnit(t.step)) + " of working time and " + strconv.Itoa(limit) + " rounds of tool calls."
		of = "how much of each is"
	case timed:
		s += spanText(t.budget, timeUnit(t.step)) + " of working time."
	default:
		s += strconv.Itoa(limit) + " rounds of tool calls."
		of = "how many of them are"
	}
	switch told := (timed && t.step > 0) || rounds; {
	case told && t.clock:
		s += " You are told " + of + " used as you work, and read_clock tells you at any time."
	case told:
		s += " You are told " + of + " used as you work."
	case t.clock:
		s += " read_clock tells you " + of + " used."
	default:
		return
	}
	if timed {
		s += " Do not guess how long you have worked: go by these figures."
	}
	return
}

// dueShare is the part of a budget at whose remaining the answer is said to
// be due: a tenth.
const dueShare = 10

// answerDue says a turn that has worked that long is in the last tenth of
// its budget, or past it.
func answerDue(working time.Duration, budget time.Duration) bool {
	return budget > 0 && budget-working <= budget/dueShare
}

// roundsDue says a turn at that round is in the last tenth of its rounds.
func roundsDue(round int, limit int) bool {
	return limit > 0 && limit-round <= limit/dueShare
}

// roundSteps is how many whole steps of rounds a round holds; zero where
// no step is set.
func roundSteps(round int, step int) int {
	if step <= 0 || round <= 0 {
		return 0
	}
	return round / step
}

// budgetsNote is the note of a turn's budgets as it works: its time, where
// time is told, then its rounds, where rounds are, and that the answer is
// due when either is in its last tenth.
func budgetsNote(working time.Duration, t tellTerms, round int, limit int) (s string) {
	timeDue, rDue := answerDue(working, t.budget), t.roundsStep > 0 && roundsDue(round, limit)
	if t.step > 0 || t.budget > 0 {
		s = usageNote(working, t.step, t.budget, timeDue)
	}
	if t.roundsStep > 0 {
		if s != "" {
			s += " "
		}
		s += roundsNote(round, limit)
		if rDue && !timeDue {
			s += " " + dueNote
		}
	}
	return
}

// elapsedSteps is how many whole steps a working time holds; zero where no
// step is set.
func elapsedSteps(working time.Duration, step time.Duration) int {
	if step <= 0 || working <= 0 {
		return 0
	}
	return int(working / step)
}

// elapsedTold is what a coordinator keeps of the notes it wrote: the turn
// they belong to, whether its starting note was seen to, how many steps of
// time and of rounds the model has been told of, whether it was told the
// answer is due by either, and the round the turn is at of its limit.
type elapsedTold struct {
	turn       string
	opened     bool
	steps      int
	due        bool
	roundSteps int
	roundsDue  bool
	round      int
	limit      int
}

// tellTerms are a run's terms of telling the model its budgets: the step
// and the budget of working time, the step in rounds, and the clock.
type tellTerms struct {
	step       time.Duration
	budget     time.Duration
	roundsStep int
	clock      bool
}

// any says something is told.
func (inst tellTerms) any() bool {
	return inst.step > 0 || inst.budget > 0 || inst.roundsStep > 0 || inst.clock
}

// tellTerms are the run's terms: those of the profile it is pinned to, or
// what the variables say before it has one.
func (inst *coordinator) tellTerms() tellTerms {
	inst.mu.Lock()
	p := inst.profile
	inst.mu.Unlock()
	if p.Id == "" {
		return tellTerms{step: max(ElapsedStepEnv.Get(), 0), budget: max(TurnBudgetEnv.Get(), 0), roundsStep: int(max(RoundsStepEnv.Get(), 0)), clock: ClockEnv.Get()}
	}
	return tellTerms{step: p.ElapsedStep, budget: p.TurnBudget, roundsStep: p.RoundsStep, clock: p.Clock}
}

// workingNow is the running turn's working time: the time since it started
// without what it waited on the person.
func (inst *coordinator) workingNow() time.Duration {
	st := &inst.stops
	st.mu.Lock()
	started := st.started
	st.mu.Unlock()
	if started.IsZero() {
		return 0
	}
	return max(time.Since(started)-st.clock.held(), 0)
}

// sinceTurnBefore is the time between the last entry of an earlier turn
// and now; zero when the turn is the run's first.
func sinceTurnBefore(w *agentrun.Writer, turn string, now time.Time) time.Duration {
	if w == nil {
		return 0
	}
	entries := w.Entries()
	for i := len(entries) - 1; i >= 0; i-- {
		if e := &entries[i]; e.Turn != "" && e.Turn != turn {
			return max(now.Sub(e.At), 0)
		}
	}
	return 0
}

// tellElapsed writes the turn's notes of its budgets that are owed: the
// starting note in the turn's first round, and the note of its time and
// rounds when its working time or its rounds have passed a step the model
// was not told of, or either has entered its last tenth. It runs at the
// start of the round of that number, where every tool result of the round
// before is written.
func (inst *coordinator) tellElapsed(ctx context.Context, w *agentrun.Writer, turn string, round int, limit int) (err error) {
	t := inst.tellTerms()
	inst.mu.Lock()
	if inst.elapsed.turn != turn {
		inst.elapsed = elapsedTold{turn: turn}
	}
	inst.elapsed.round, inst.elapsed.limit = round, limit
	told, depth := inst.elapsed, inst.depth
	inst.mu.Unlock()
	if !t.any() {
		return
	}
	note := func(name string, body string) error {
		_, e := inst.append(ctx, w, agentrun.Entry{Kind: agentrun.KindNote, Name: name, Form: contextFormNotice.String(), Body: body, Turn: turn, Label: harnessLabel()})
		return e
	}
	if !told.opened {
		// A sub-run's turn is its brief: the conversation's turn was told.
		if depth == 0 {
			now := time.Now()
			if body := turnTimeNote(now, sinceTurnBefore(w, turn, now), t, limit); body != "" {
				if err = note(turnTimeNoteName, body); err != nil {
					return
				}
			}
		}
		inst.mu.Lock()
		inst.elapsed.opened = true
		inst.mu.Unlock()
	}
	working := inst.workingNow()
	steps, due := elapsedSteps(working, t.step), answerDue(working, t.budget)
	rSteps, rDue := roundSteps(round, t.roundsStep), t.roundsStep > 0 && roundsDue(round, limit)
	if steps <= told.steps && (!due || told.due) && rSteps <= told.roundSteps && (!rDue || told.roundsDue) {
		return
	}
	if err = note(elapsedNoteName, budgetsNote(working, t, round, limit)); err != nil {
		return
	}
	inst.mu.Lock()
	inst.elapsed.steps, inst.elapsed.due = max(steps, told.steps), due || told.due
	inst.elapsed.roundSteps, inst.elapsed.roundsDue = max(rSteps, told.roundSteps), rDue || told.roundsDue
	inst.mu.Unlock()
	return
}
