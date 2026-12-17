package chat

import chatharness "github.com/stergiotis/boxer/apps/chat/internal/harness"

// callFrame is what one tool call found (ADR-0427 §SD4), backed by the
// UI-free internal/harness.CallFrame. A nil frame takes every report as a
// no-op.
type callFrame struct {
	inner chatharness.CallFrame[writerRef, pendingCall]
}

func (inst *callFrame) refuse(reason string) {
	if inst != nil {
		inst.inner.Refuse(reason)
	}
}
func (inst *callFrame) refusalNow() string {
	if inst == nil {
		return ""
	}
	return inst.inner.Refusal()
}
func (inst *callFrame) noteUntrusted() {
	if inst != nil {
		inst.inner.NoteUntrusted()
	}
}
func (inst *callFrame) untrustedNow() bool {
	if inst == nil {
		return false
	}
	return inst.inner.Untrusted()
}
func (inst *callFrame) noteWriter(w writerRef) {
	if inst != nil {
		inst.inner.NoteWriter(w)
	}
}
func (inst *callFrame) noteDecided(who string) {
	if inst != nil {
		inst.inner.NoteDecided(who)
	}
}
func (inst *callFrame) writerNow() (w writerRef, decided string) {
	if inst == nil {
		return
	}
	return inst.inner.Writer()
}
func (inst *callFrame) notePending(p pendingCall) {
	if inst != nil {
		inst.inner.NotePending(p)
	}
}
func (inst *callFrame) pendingNow() *pendingCall {
	if inst == nil {
		return nil
	}
	return inst.inner.Pending()
}
func (inst *callFrame) setTitle(title string) {
	if inst != nil {
		inst.inner.SetTitle(title)
	}
}
func (inst *callFrame) titleNow() string {
	if inst == nil {
		return ""
	}
	return inst.inner.Title()
}
