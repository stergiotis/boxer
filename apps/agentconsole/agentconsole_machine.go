package agentconsole

import (
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
)

// phaseE is where the console stands with its grant. It is derived, never
// driven (keelson-app T1): each frame observes it and mirrors it. A request
// the person declines returns to the phase before it. The console learns of
// a grant that ended elsewhere, by its time or by the person, from the
// refusal of the next call, not from this.
type phaseE uint8

const (
	phaseNoGrant phaseE = iota // nothing can be called
	phaseAsking                // a grant is asked for and the person has not answered
	phaseGranted               // the console holds a grant
)

var allPhases = []phaseE{phaseNoGrant, phaseAsking, phaseGranted}

func (inst phaseE) String() string {
	switch inst {
	case phaseAsking:
		return "asking"
	case phaseGranted:
		return "granted"
	}
	return "no grant"
}

// observePhase derives the phase from what a frame knows.
func observePhase(asking bool, handle string) phaseE {
	switch {
	case asking:
		return phaseAsking
	case handle != "":
		return phaseGranted
	}
	return phaseNoGrant
}

func newPhaseMachine() (m *fsmview.Machine[phaseE]) {
	m = fsmview.NewMachine(phaseNoGrant, 32, fsmview.MachineOptions[phaseE]{
		Label:      func(ph phaseE) string { return ph.String() },
		StateOrder: allPhases,
		StateColor: phaseColor,
	})
	m.AddRule(phaseNoGrant, phaseAsking).
		AddRule(phaseAsking, phaseGranted, phaseNoGrant).
		AddRule(phaseGranted, phaseNoGrant, phaseAsking).
		EdgeLabel(phaseNoGrant, phaseAsking, "Request grant").
		EdgeLabel(phaseAsking, phaseGranted, "the person approves").
		EdgeLabel(phaseAsking, phaseNoGrant, "the person declines, or the request expires").
		EdgeLabel(phaseGranted, phaseNoGrant, "Stop the task").
		EdgeLabel(phaseGranted, phaseAsking, "Request grant, over another window")
	return
}

func phaseColor(ph phaseE, _ bool) styletokens.RGBA8 {
	switch ph {
	case phaseAsking:
		return styletokens.AccentDefault
	case phaseGranted:
		return styletokens.SuccessDefault
	}
	return styletokens.NeutralSubtle
}

func phaseTone(ph phaseE) badge.ToneE {
	switch ph {
	case phaseAsking:
		return badge.TonePrimary
	case phaseGranted:
		return badge.ToneSuccess
	}
	return badge.ToneNeutral
}

const tipPhase = "Whether the console may call anything: no grant, one asked for and waiting for you, or one held. Click for the graph and the history."
