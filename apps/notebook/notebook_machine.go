package notebook

import (
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/inspector"
)

// phaseE is where the window's notebook stands. The window never drives
// the machine: each frame observes the phase from what it holds
// (observePhase) and mirrors it, as play does for its query result. The
// rules draw the graph the state chip opens and name the gesture behind
// each edge; an edge they do not declare is followed, and graded in the log
// by mirrorPhase.
type phaseE uint8

const (
	phaseEmpty      phaseE = iota // no notebook is open
	phaseOpening                  // a snapshot is being read from the store
	phaseUnreadable               // the text is not a notebook
	phaseReading                  // the stored results are being read
	phaseStored                   // what is on screen is what the notebook stores
	phaseUnstored                 // the text or a result on screen is stored nowhere
	phaseNeedsRun                 // a query has no current result
	phaseRunning                  // queries are being computed
	phaseStoring                  // a snapshot is being written
)

var allPhases = []phaseE{phaseEmpty, phaseOpening, phaseUnreadable, phaseReading, phaseStored, phaseUnstored, phaseNeedsRun, phaseRunning, phaseStoring}

func (inst phaseE) String() (s string) {
	switch inst {
	case phaseEmpty:
		return "nothing open"
	case phaseOpening:
		return "opening"
	case phaseUnreadable:
		return "not a notebook"
	case phaseReading:
		return "reading results"
	case phaseStored:
		return "stored"
	case phaseUnstored:
		return "not stored"
	case phaseNeedsRun:
		return "needs running"
	case phaseRunning:
		return "running"
	case phaseStoring:
		return "storing"
	}
	return "?"
}

// observePhase derives the phase from what the window holds this frame,
// with no memory of its own. A snapshot being written outranks a run, a run
// an open, and all of them where the text on screen stands: a failure
// returns the window to the phase it interrupted.
func (inst *App) observePhase() (ph phaseE) {
	switch {
	case inst.collect.job.Running():
		return phaseStoring
	case inst.cells.runBusy():
		return phaseRunning
	case inst.opening != nil:
		return phaseOpening
	case inst.doc == nil:
		return phaseEmpty
	case inst.nb == nil:
		return phaseUnreadable
	case inst.cells.loading:
		return phaseReading
	case len(inst.cells.needed)+len(inst.cells.blocked) > 0:
		return phaseNeedsRun
	case inst.doc.unsaved() || inst.cells.hasRunResults():
		return phaseUnstored
	}
	return phaseStored
}

// mirrorPhase moves the machine to the observed phase.
func (inst *App) mirrorPhase() {
	m := inst.phaseMachine
	cur, obs := m.Current(), inst.observePhase()
	if cur == obs || m.Mirror(obs) {
		return
	}
	ev := inst.log.Warn()
	msg := "notebook: the phase moved along an edge the declared graph cannot reach (mirrored)"
	if m.CanReach(cur, obs) {
		ev = inst.log.Debug()
		msg = "notebook: the phase skipped states no frame sampled (mirrored)"
	}
	ev.Stringer("from", cur).Stringer("to", obs).Msg(msg)
}

func newPhaseMachine() (m *fsmview.Machine[phaseE]) {
	m = fsmview.NewMachine(phaseEmpty, 64, fsmview.MachineOptions[phaseE]{
		Label:      func(ph phaseE) string { return ph.String() },
		StateOrder: allPhases,
		StateColor: phaseColor,
	})
	// Where a text that is read stands. An edit, a run and a stored snapshot
	// lead from each of them to any other.
	settled := []phaseE{phaseStored, phaseUnstored, phaseNeedsRun}
	m.AddRule(phaseEmpty, append([]phaseE{phaseOpening, phaseReading, phaseUnreadable}, settled...)...).
		AddRule(phaseOpening, append([]phaseE{phaseEmpty, phaseReading, phaseUnreadable}, settled...)...).
		AddRule(phaseReading, append([]phaseE{phaseOpening, phaseUnreadable}, settled...)...).
		AddRule(phaseUnreadable, append([]phaseE{phaseOpening, phaseReading}, settled...)...).
		AddRule(phaseStored, phaseUnstored, phaseNeedsRun, phaseReading, phaseUnreadable, phaseOpening, phaseRunning, phaseStoring).
		AddRule(phaseUnstored, phaseStored, phaseNeedsRun, phaseReading, phaseUnreadable, phaseOpening, phaseRunning, phaseStoring).
		AddRule(phaseNeedsRun, phaseStored, phaseUnstored, phaseReading, phaseUnreadable, phaseOpening, phaseRunning, phaseStoring).
		AddRule(phaseRunning, append([]phaseE{phaseOpening, phaseReading, phaseUnreadable, phaseStoring}, settled...)...).
		AddRule(phaseStoring, append([]phaseE{phaseOpening, phaseReading, phaseUnreadable, phaseRunning}, settled...)...).
		EdgeLabel(phaseEmpty, phaseOpening, "Open from the store…, or a hand-over with a snapshot").
		EdgeLabel(phaseEmpty, phaseReading, "Open file…, Open committed, a sample, or a hand-over of a text").
		EdgeLabel(phaseEmpty, phaseUnstored, "New notebook").
		EdgeLabel(phaseOpening, phaseEmpty, "could not be opened").
		EdgeLabel(phaseOpening, phaseReading, "the snapshot's text").
		EdgeLabel(phaseReading, phaseStored, "every query has its stored result").
		EdgeLabel(phaseReading, phaseNeedsRun, "a query has no result, or was edited since it was stored").
		EdgeLabel(phaseReading, phaseUnstored, "the text differs from what is stored").
		EdgeLabel(phaseStored, phaseUnstored, "a text or a chart was edited").
		EdgeLabel(phaseUnreadable, phaseReading, "the source was corrected")
	for _, ph := range settled {
		m.EdgeLabel(ph, phaseOpening, "Open from the store…").
			EdgeLabel(phaseOpening, ph, "could not be opened").
			EdgeLabel(ph, phaseRunning, "Run").
			EdgeLabel(ph, phaseStoring, "Store results").
			EdgeLabel(ph, phaseReading, "Show stored results, or another notebook")
	}
	for _, ph := range []phaseE{phaseStored, phaseUnstored} {
		m.EdgeLabel(ph, phaseNeedsRun, "a query was edited or added")
	}
	m.EdgeLabel(phaseRunning, phaseUnstored, "every query answered").
		EdgeLabel(phaseRunning, phaseNeedsRun, "a query failed, or the run was cancelled").
		EdgeLabel(phaseStoring, phaseStored, "the snapshot was written").
		EdgeLabel(phaseStoring, phaseUnstored, "nothing was stored").
		EdgeLabel(phaseNeedsRun, phaseUnstored, "the query reads as before").
		EdgeLabel(phaseNeedsRun, phaseStored, "Undo")
	return
}

func phaseColor(ph phaseE, _ bool) styletokens.RGBA8 {
	switch ph {
	case phaseOpening, phaseReading, phaseRunning, phaseStoring:
		return styletokens.AccentDefault
	case phaseStored:
		return styletokens.SuccessDefault
	case phaseNeedsRun:
		return styletokens.WarningDefault
	case phaseUnreadable:
		return styletokens.ErrorDefault
	}
	return styletokens.NeutralSubtle
}

func phaseTone(ph phaseE) badge.ToneE {
	switch ph {
	case phaseOpening, phaseReading, phaseRunning, phaseStoring:
		return badge.TonePrimary
	case phaseStored:
		return badge.ToneSuccess
	case phaseNeedsRun:
		return badge.ToneWarning
	case phaseUnreadable:
		return badge.ToneError
	}
	return badge.ToneNeutral
}

// renderPhase draws the phase as the chip of the status row; a click opens
// the machine behind it.
func (inst *App) renderPhase() {
	if inst.phaseChip == nil {
		inst.phaseChip = fsmview.New(inst.ids, "notebook-phase", inst.phaseMachine, fsmview.Options[phaseE]{
			Title:      "Notebook phase",
			Tethered:   true,
			BadgeTone:  phaseTone,
			AutoAnchor: true,
		})
	}
	inst.phaseChip.Opts.Provenance = inspector.Provenance{
		Subject:   "app.notebook.document.phase",
		SourceApp: string(AppId),
	}
	inst.phaseChip.Render()
}
