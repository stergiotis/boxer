package notebookcreator

// The draft's phases (ADR-0045 and its 2026-08-21 update): a machine the
// window mirrors and does not drive. Each frame derives the phase from
// what the window holds; the handlers do not consult the machine.

import (
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/inspector"
)

type phaseE uint8

const (
	// phaseEmpty is a draft with no text.
	phaseEmpty phaseE = iota
	// phaseUnreadable is a text that is not a notebook at all.
	phaseUnreadable
	// phaseWritten is a text that reads as a notebook and whose records
	// were not run since it last changed.
	phaseWritten
	// phaseRunning is a run under way, or waiting for the records' check.
	phaseRunning
	// phaseComputed is a live reading on screen with something still
	// listed by the check.
	phaseComputed
	// phaseReady is a live reading on screen and nothing listed.
	phaseReady
)

var allPhases = []phaseE{phaseEmpty, phaseUnreadable, phaseWritten, phaseRunning, phaseComputed, phaseReady}

func (inst phaseE) String() (s string) {
	switch inst {
	case phaseEmpty:
		return "empty"
	case phaseUnreadable:
		return "unreadable"
	case phaseWritten:
		return "written"
	case phaseRunning:
		return "running"
	case phaseComputed:
		return "computed"
	case phaseReady:
		return "ready"
	}
	return "?"
}

// facts is what observePhase reads of the window.
type facts struct {
	empty    bool
	readable bool
	running  bool
	live     bool
	// listed says the check lists something: a problem of the text, a cell
	// refused, a figure that names nothing.
	listed bool
}

// observePhase derives the phase from the facts of one frame, with no
// memory of its own. A run outranks what the text came to; a run that
// fails returns the window to the phase it interrupted.
func observePhase(f facts) (ph phaseE) {
	switch {
	case f.empty:
		return phaseEmpty
	case !f.readable:
		return phaseUnreadable
	case f.running:
		return phaseRunning
	case f.live && f.listed:
		return phaseComputed
	case f.live:
		return phaseReady
	}
	return phaseWritten
}

func (inst *App) facts() (f facts) {
	r := inst.reading()
	f.empty, f.readable = r.text == "", r.nb != nil
	if inst.pane == nil {
		return
	}
	st := inst.pane.State()
	f.running = st.Running || inst.pendingRun
	f.live = st.Reading == "live"
	f.listed = len(r.problems) > 0 || len(st.Refused) > 0 || len(st.Problems) > 0
	return
}

// mirrorPhase moves the machine to the observed phase.
func (inst *App) mirrorPhase() {
	m := inst.phaseMachine
	cur, obs := m.Current(), observePhase(inst.facts())
	if cur == obs || m.Mirror(obs) {
		return
	}
	ev := inst.log.Warn()
	msg := "notebookcreator: the phase moved along an edge the declared graph cannot reach (mirrored)"
	if m.CanReach(cur, obs) {
		ev = inst.log.Debug()
		msg = "notebookcreator: the phase skipped states no frame sampled (mirrored)"
	}
	ev.Stringer("from", cur).Stringer("to", obs).Msg(msg)
}

func newPhaseMachine() (m *fsmview.Machine[phaseE]) {
	m = fsmview.NewMachine(phaseEmpty, 64, fsmview.MachineOptions[phaseE]{
		Label:      func(ph phaseE) string { return ph.String() },
		StateOrder: allPhases,
		StateColor: phaseColor,
	})
	m.AddRule(phaseEmpty, phaseWritten, phaseUnreadable).
		AddRule(phaseUnreadable, phaseWritten, phaseEmpty).
		AddRule(phaseWritten, phaseRunning, phaseUnreadable, phaseEmpty).
		AddRule(phaseRunning, phaseComputed, phaseReady, phaseWritten, phaseUnreadable, phaseEmpty).
		AddRule(phaseComputed, phaseRunning, phaseWritten, phaseUnreadable, phaseEmpty).
		AddRule(phaseReady, phaseRunning, phaseWritten, phaseUnreadable, phaseEmpty).
		EdgeLabel(phaseEmpty, phaseWritten, "write_draft, insert_cell, or a draft handed over").
		EdgeLabel(phaseEmpty, phaseUnreadable, "a write whose frontmatter is not YAML").
		EdgeLabel(phaseUnreadable, phaseWritten, "a write that reads, or Revert").
		EdgeLabel(phaseWritten, phaseRunning, "Run live").
		EdgeLabel(phaseRunning, phaseComputed, "every record answered; the check still lists something").
		EdgeLabel(phaseRunning, phaseReady, "every record answered; nothing listed").
		EdgeLabel(phaseRunning, phaseWritten, "the run did not answer, was cancelled, or the text changed").
		EdgeLabel(phaseComputed, phaseRunning, "Run again").
		EdgeLabel(phaseReady, phaseRunning, "Run again")
	for _, ph := range []phaseE{phaseComputed, phaseReady} {
		m.EdgeLabel(ph, phaseWritten, "a write, Revert, or Show stored")
	}
	for _, ph := range []phaseE{phaseUnreadable, phaseWritten, phaseRunning, phaseComputed, phaseReady} {
		m.EdgeLabel(ph, phaseEmpty, "Revert to the empty draft")
		if ph != phaseUnreadable {
			m.EdgeLabel(ph, phaseUnreadable, "a write whose frontmatter is not YAML")
		}
	}
	return
}

func phaseColor(ph phaseE, _ bool) styletokens.RGBA8 {
	switch ph {
	case phaseRunning, phaseComputed:
		return styletokens.AccentDefault
	case phaseReady:
		return styletokens.SuccessDefault
	case phaseUnreadable:
		return styletokens.ErrorDefault
	}
	return styletokens.NeutralSubtle
}

func phaseTone(ph phaseE) badge.ToneE {
	switch ph {
	case phaseRunning, phaseComputed:
		return badge.TonePrimary
	case phaseReady:
		return badge.ToneSuccess
	case phaseUnreadable:
		return badge.ToneError
	}
	return badge.ToneNeutral
}

// renderPhase draws the phase as the chip of the status row; a click opens
// the machine behind it.
func (inst *App) renderPhase() {
	if inst.phaseChip == nil {
		inst.phaseChip = fsmview.New(inst.ids, "draft-phase", inst.phaseMachine, fsmview.Options[phaseE]{
			Title:      "Draft phase",
			Tethered:   true,
			BadgeTone:  phaseTone,
			AutoAnchor: true,
		})
	}
	inst.phaseChip.Opts.Provenance = inspector.Provenance{
		Subject:   "app.notebookcreator.draft.phase",
		SourceApp: string(AppId),
	}
	inst.phaseChip.Render()
}
