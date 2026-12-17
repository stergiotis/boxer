// Package harness holds the UI-free turn-harness primitives for apps/chat:
// thread-safe per-tool-call framing (ADR-0427) and prompt/tool prose hashing
// (ADR-0308/ADR-0310). It must never import egui2, bindings, or widgets.
package harness

import (
	"encoding/hex"
	"sync"

	"lukechampine.com/blake3"

	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// CallFrame records per-call outcome metadata written by a tool handler and
// read once by the turn loop when journaling the call's outcome. A nil frame
// accepts every report as a no-op.
type CallFrame[W any, P any] struct {
	mu        sync.Mutex
	title     string
	refusal   string
	untrusted bool
	writer    W
	decided   string
	pending   *P
}

// SetTitle records the model's call title.
func (inst *CallFrame[W, P]) SetTitle(title string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.title = title
	inst.mu.Unlock()
}

// Title returns the call's recorded title.
func (inst *CallFrame[W, P]) Title() (title string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.title
}

// Refuse marks the call as refused by the host.
func (inst *CallFrame[W, P]) Refuse(reason string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.refusal = reason
	inst.mu.Unlock()
}

// Refusal returns the host refusal reason, empty if not refused.
func (inst *CallFrame[W, P]) Refusal() (reason string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.refusal
}

// NoteUntrusted marks the call's output as untrusted external content.
func (inst *CallFrame[W, P]) NoteUntrusted() {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.untrusted = true
	inst.mu.Unlock()
}

// Untrusted reports whether the call's output was marked untrusted.
func (inst *CallFrame[W, P]) Untrusted() (untrusted bool) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.untrusted
}

// NoteWriter records the prior model writer of the call's output.
func (inst *CallFrame[W, P]) NoteWriter(w W) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.writer = w
	inst.mu.Unlock()
}

// NoteDecided records who decided the call when human approval was asked.
func (inst *CallFrame[W, P]) NoteDecided(who string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.decided = who
	inst.mu.Unlock()
}

// Writer returns the recorded prior model writer and human decider.
func (inst *CallFrame[W, P]) Writer() (w W, decided string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.writer, inst.decided
}

// NotePending attaches asynchronous background work started by the call.
func (inst *CallFrame[W, P]) NotePending(p P) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	inst.pending = &p
	inst.mu.Unlock()
}

// Pending returns any attached background work, or nil.
func (inst *CallFrame[W, P]) Pending() (p *P) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.pending
}

// FingerprintOf computes the canonical BLAKE3 prose digest over the named
// prompt sections and tool declarations (names, descriptions, and schemas).
func FingerprintOf(sections []string, text func(slug string) string, tools []openaichat.Tool) string {
	h := blake3.New(32, nil)
	for _, slug := range sections {
		_, _ = h.Write([]byte("section\x00" + slug + "\x00" + text(slug) + "\x00"))
	}
	for _, t := range tools {
		_, _ = h.Write([]byte("tool\x00" + t.Name + "\x00" + t.Description + "\x00" + string(t.Parameters) + "\x00"))
	}
	return hex.EncodeToString(h.Sum(nil))
}
