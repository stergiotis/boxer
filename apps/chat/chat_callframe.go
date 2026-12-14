package chat

import "sync"

// callFrame is what one tool call found (ADR-0427 (proposed) §SD4), written
// by the tool that runs the call and read once by the round that journals
// its outcome: whether the host refused it, whether its result was
// untrusted text, who wrote the result when a model did, who decided the
// call when the person was asked, and the work it left running. It travels
// with the call (toolOrigin), so a tool can report only on the call it
// runs, and nothing outside a call can mark one: the conversation's own
// state, that it has read untrusted text or confined content, stays on the
// coordinator.
//
// A nil frame takes every report and keeps none: a call made outside a
// round, as a test makes one, has no outcome to label.
type callFrame struct {
	mu sync.Mutex
	// title is the model's title for the call (callTitle).
	title string
	// refusal is the host's reason when it refused the call.
	refusal string
	// untrusted says the call's result was untrusted text.
	untrusted bool
	// writer is who wrote the result when a model did, and decided who
	// decided the call when the person was asked (chat_endorse.go).
	writer  writerRef
	decided string
	// pending is the call's running work, for the round to follow once
	// its outcome is written (ADR-0358 §SD3).
	pending *pendingCall
}

// refuse marks the call as refused by the host.
func (inst *callFrame) refuse(reason string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.refusal = reason
	inst.mu.Unlock()
}

// refusalNow is the host's reason, empty for a call it did not refuse.
func (inst *callFrame) refusalNow() (reason string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.refusal
}

// noteUntrusted marks the call's result as untrusted text. A tool calls
// coordinator.markTainted, which also marks the conversation.
func (inst *callFrame) noteUntrusted() {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.untrusted = true
	inst.mu.Unlock()
}

// untrustedNow says the call's result was untrusted text.
func (inst *callFrame) untrustedNow() (untrusted bool) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.untrusted
}

// noteWriter marks the call's result as a model's earlier output.
func (inst *callFrame) noteWriter(w writerRef) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.writer = w
	inst.mu.Unlock()
}

// noteDecided records who decided the call.
func (inst *callFrame) noteDecided(who string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.decided = who
	inst.mu.Unlock()
}

// writerNow is the call's writer and who decided it, read when the
// outcome is journaled.
func (inst *callFrame) writerNow() (w writerRef, decided string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.writer, inst.decided
}

// notePending remembers the call's running work for the round to pick up
// once its outcome is written; the watcher starts after that outcome, so a
// completed entry never precedes it.
func (inst *callFrame) notePending(p pendingCall) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.pending = &p
	inst.mu.Unlock()
}

// pendingNow is the call's running work, nil for none.
func (inst *callFrame) pendingNow() (p *pendingCall) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.pending
}

// setTitle records the model's title for the call.
func (inst *callFrame) setTitle(title string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.title = title
	inst.mu.Unlock()
}

// titleNow is the call's title.
func (inst *callFrame) titleNow() (title string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.title
}
