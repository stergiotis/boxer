package chat

import (
	"encoding/json/v2"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
)

// The model's clock. A model has no clock: what it is sent carries no time,
// so it can only guess what time it is and how long it has worked. With the
// clock on, the tool read_clock answers the system time and how long the
// conversation and its running turn have taken, when the model asks, and
// each turn starts with a note of the time (chat_elapsed.go).

// ClockEnv offers the model the tool read_clock. It is a limit of the
// profile.
var ClockEnv = env.NewBool(env.Spec{
	Name:        "BOXER_CHAT_CLOCK",
	Default:     "false",
	Description: "give a chat's model a clock: the tool read_clock, which answers the system time, how long the conversation and its running turn have taken, how much of the turn's budget (BOXER_CHAT_TURN_BUDGET) is used and left and how many of its rounds are used and left, and a note at each turn's start of the time and of how long ago the turn before ended; off, the model has no clock",
	Category:    env.CategoryE("boxer-chat"),
})

// clockToolName names the tool that reads the clock.
const clockToolName = "read_clock"

// clockReading is what read_clock answers. The durations are wall-clock
// time, whole seconds in Go's form (1h4m12s).
type clockReading struct {
	// Now is the system time with its offset from UTC, and Weekday its day.
	Now     string `json:"now"`
	Weekday string `json:"weekday"`
	// Conversation is the time since the conversation's first message.
	Conversation string `json:"conversation"`
	// Turn is the time since the message the model is answering.
	Turn string `json:"turn"`
	// TurnWorking is the turn's working time, which is Turn less the time
	// it waited on the person, TurnBudget the working time it may take and
	// TurnLeft what is left of it; absent where the turn has no budget.
	TurnWorking string `json:"turn_working,omitempty"`
	TurnBudget  string `json:"turn_budget,omitempty"`
	TurnLeft    string `json:"turn_left,omitempty"`
	// RoundsUsed is how many of the turn's rounds of tool calls are used,
	// RoundsLimit how many it may take and RoundsLeft what is left, the
	// running one among them; absent where the limit is not known.
	RoundsUsed  int `json:"rounds_used,omitempty"`
	RoundsLimit int `json:"rounds_limit,omitempty"`
	RoundsLeft  int `json:"rounds_left,omitempty"`
}

// readingAt is the reading at now of a conversation that began at began and
// whose running turn began at turn, has worked that long of its budget and
// is at that round of its limit; a zero beginning reads as no time, a zero
// budget or limit as none.
func readingAt(now time.Time, began time.Time, turn time.Time, working time.Duration, budget time.Duration, round int, limit int) (r clockReading) {
	since := func(t time.Time) string {
		if t.IsZero() || now.Before(t) {
			return "0s"
		}
		return now.Sub(t).Truncate(time.Second).String()
	}
	r = clockReading{Now: now.Format(time.RFC3339), Weekday: now.Weekday().String(), Conversation: since(began), Turn: since(turn)}
	if budget > 0 {
		r.TurnWorking = max(working, 0).Truncate(time.Second).String()
		r.TurnBudget, r.TurnLeft = budget.Truncate(time.Second).String(), max(budget-working, 0).Truncate(time.Second).String()
	}
	if limit > 0 {
		r.RoundsUsed, r.RoundsLimit, r.RoundsLeft = round, limit, max(limit-round, 0)
	}
	return
}

// clockOn says the run offers read_clock.
func (inst *coordinator) clockOn() bool {
	return inst.tellTerms().clock
}

// conversationBegan is when the conversation's first entry was written,
// read from the journal once; zero while there is none.
func (inst *coordinator) conversationBegan() (began time.Time) {
	inst.mu.Lock()
	began = inst.began
	inst.mu.Unlock()
	if !began.IsZero() {
		return
	}
	w := inst.journalNow()
	if w == nil {
		return
	}
	entries := w.Entries()
	if len(entries) == 0 {
		return
	}
	began = entries[0].At
	inst.mu.Lock()
	inst.began = began
	inst.mu.Unlock()
	return
}

// readClock answers read_clock.
func (inst *coordinator) readClock() (content string, activity string) {
	st := &inst.stops
	st.mu.Lock()
	turn := st.started
	st.mu.Unlock()
	now := time.Now()
	began := inst.conversationBegan()
	if began.IsZero() {
		began = turn
	}
	inst.mu.Lock()
	round, limit := inst.elapsed.round, inst.elapsed.limit
	inst.mu.Unlock()
	r := readingAt(now, began, turn, inst.workingNow(), inst.tellTerms().budget, round, limit)
	b, err := json.Marshal(r)
	if err != nil {
		return "error: " + err.Error(), clockToolName + ": failed"
	}
	return string(b), clockToolName + ": " + r.Turn + " into the turn"
}
