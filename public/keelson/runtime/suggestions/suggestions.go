// Package suggestions lets a window show the changes a task suggests to it,
// where they apply, and hand the person's answer back (ADR-0433 §SD7).
//
// A suggestion is a command a task called in suggest mode (ADR-0269 §SD5). The
// host's dispatcher holds it and is the one that decides on it: it checks the
// answer, routes an accepted call as it routes any other, and records who
// answered. A window that takes no part here is asked about by the host's
// card, as every window is by default.
//
// A window gets only what is addressed to it, and never a command that writes
// outside its app: that is asked for by the host. A window that says it has
// drawn every change of an item counts as one that shows the question's form,
// so the host opens no card over it (ADR-0431 §SD2).
//
// Attach, once in Mount, gives an app its [Window]. Its methods are called
// from Frame, on the render goroutine.
package suggestions

import (
	"sync/atomic"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// MountKey is the key the host hands its [Host] under
// (app.MountContextI.MountValue).
type MountKey struct{}

// Host is what a host hands every app it mounts. The first windows open
// before the dispatcher starts, so the source is put in when it is there.
type Host struct{ src atomic.Pointer[SourceI] }

// SetSource says who holds the suggestions.
func (inst *Host) SetSource(src SourceI) { inst.src.Store(&src) }

// SourceI is the host service that holds the suggestions: the dispatcher.
type SourceI interface {
	// SuggestionsIn lists what is suggested in window, oldest first: what
	// waits, what was accepted and is being applied, and, once, how a change
	// the window answered turned out.
	SuggestionsIn(window uint64) (list []Change)
	// SuggestionsDrawn says which of them the window shows with a way to
	// answer, all of them each time; none is a window that shows none.
	SuggestionsDrawn(window uint64, ids []string)
	// AnswerSuggestion is the person's answer given in window. One that does
	// not wait there, is not drawn there, or was drawn too short a time ago to
	// have been read is not taken, nor an acceptance while another accepted one
	// of the same task is being applied.
	AnswerSuggestion(window uint64, id string, accept bool) (taken bool)
}

// StateE is where a change stands.
type StateE uint8

const (
	StateWaiting StateE = iota
	// StateRunning is an accepted change the window has not applied yet.
	StateRunning
	StateApplied
	StateRejected
	// StateFailed is an accepted change that was not applied; Outcome says why.
	StateFailed
	// StateWithdrawn is one that was taken back before it was answered.
	StateWithdrawn
)

func (inst StateE) String() string {
	switch inst {
	case StateWaiting:
		return "waiting"
	case StateRunning:
		return "running"
	case StateApplied:
		return "applied"
	case StateRejected:
		return "rejected"
	case StateFailed:
		return "failed"
	case StateWithdrawn:
		return "withdrawn"
	}
	return "unspecified"
}

// Change is one command a task suggests.
type Change struct {
	// Id names it to the source.
	Id string
	// Operation is the command of the app's own catalog, Args its arguments
	// as the command's handler gets them: buscodec's encoding of the
	// command's argument type.
	Operation string
	Args      []byte
	// Who asks, in the person's words; Reason is the model's own.
	Who    string
	Reason string
	// Writer and Key are what the call carries when it is applied
	// (app.OperationCall).
	Writer, Key string
	At          time.Time
	State       StateE
	// Stale says a resource the command expects unchanged has changed, so
	// accepting it applies nothing.
	Stale bool
	// Settling is how long the buttons are still to be off: the change was
	// drawn, or another one answered, just before (ADR-0431 §SD6).
	Settling time.Duration
	// Outcome says in a sentence how an answered change turned out.
	Outcome string
}

// Window is the suggestions of one window. A nil Window is of a host that
// hands none: it lists nothing.
type Window struct {
	host *Host
	key  uint64
}

func (inst *Window) source() SourceI {
	if inst == nil {
		return nil
	}
	if src := inst.host.src.Load(); src != nil {
		return *src
	}
	return nil
}

// Attach returns the suggestions of the window mc mounts, nil where the host
// hands none. Call it once, in Mount.
func Attach(mc app.MountContextI) (inst *Window) {
	host, ok := mc.MountValue(MountKey{}).(*Host)
	if !ok || host == nil || mc.InstanceKey() == 0 {
		return nil
	}
	return &Window{host: host, key: mc.InstanceKey()}
}

// List is SourceI.SuggestionsIn of the window.
func (inst *Window) List() (list []Change) {
	if src := inst.source(); src != nil {
		return src.SuggestionsIn(inst.key)
	}
	return nil
}

// Drawn is SourceI.SuggestionsDrawn of the window; call it each frame.
func (inst *Window) Drawn(ids []string) {
	if src := inst.source(); src != nil {
		src.SuggestionsDrawn(inst.key, ids)
	}
}

// Answer is SourceI.AnswerSuggestion of the window.
func (inst *Window) Answer(id string, accept bool) (taken bool) {
	src := inst.source()
	return src != nil && src.AnswerSuggestion(inst.key, id, accept)
}
