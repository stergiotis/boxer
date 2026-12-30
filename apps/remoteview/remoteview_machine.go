package remoteview

import (
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
)

// phaseE is where the window stands with its host. The window mirrors it from
// the watcher each frame; it does not drive it.
type phaseE uint8

const (
	phaseIdle       phaseE = iota // no host is watched
	phaseConnecting               // dialling, or waiting for the host's answer
	phaseWaiting                  // connected, no picture yet
	phaseWatching                 // the picture is the host's screen
	phaseNoVideo                  // connected to a host that sends no video
	phaseLost                     // the connection ended and is tried again
	phaseFailed                   // this machine cannot decode what the host sends
)

var allPhases = []phaseE{phaseIdle, phaseConnecting, phaseWaiting, phaseWatching, phaseNoVideo, phaseLost, phaseFailed}

func (inst phaseE) String() (s string) {
	switch inst {
	case phaseIdle:
		return "not connected"
	case phaseConnecting:
		return "connecting"
	case phaseWaiting:
		return "waiting"
	case phaseWatching:
		return "watching"
	case phaseNoVideo:
		return "no video"
	case phaseLost:
		return "connection lost"
	case phaseFailed:
		return "cannot decode"
	}
	return "?"
}

// observePhase derives the phase from the watcher's status; watching is false
// when the window has no session.
func observePhase(watching bool, st carrierwatch.Status) (ph phaseE) {
	if !watching {
		return phaseIdle
	}
	switch st.State {
	case carrierwatch.StateConnecting:
		// A retry stays "lost" until it succeeds, rather than blinking
		// between the two.
		if st.Err != nil {
			return phaseLost
		}
		return phaseConnecting
	case carrierwatch.StateWaiting:
		return phaseWaiting
	case carrierwatch.StateWatching:
		return phaseWatching
	case carrierwatch.StateNoVideo:
		return phaseNoVideo
	case carrierwatch.StateLost:
		return phaseLost
	}
	if st.Err != nil {
		return phaseFailed
	}
	return phaseIdle
}

func newPhaseMachine() (m *fsmview.Machine[phaseE]) {
	m = fsmview.NewMachine(phaseIdle, 64, fsmview.MachineOptions[phaseE]{
		Label:      func(ph phaseE) string { return ph.String() },
		StateOrder: allPhases,
		StateColor: phaseColor,
	})
	m.AddRule(phaseIdle, phaseConnecting).
		AddRule(phaseConnecting, phaseWaiting, phaseNoVideo, phaseLost, phaseFailed, phaseIdle).
		AddRule(phaseWaiting, phaseWatching, phaseNoVideo, phaseLost, phaseFailed, phaseIdle).
		AddRule(phaseWatching, phaseWaiting, phaseNoVideo, phaseLost, phaseFailed, phaseIdle).
		AddRule(phaseNoVideo, phaseWaiting, phaseLost, phaseFailed, phaseIdle).
		AddRule(phaseLost, phaseWaiting, phaseNoVideo, phaseFailed, phaseIdle).
		AddRule(phaseFailed, phaseConnecting).
		EdgeLabel(phaseIdle, phaseConnecting, "Connect").
		EdgeLabel(phaseConnecting, phaseWaiting, "host answered").
		EdgeLabel(phaseWaiting, phaseWatching, "first picture").
		EdgeLabel(phaseWatching, phaseWaiting, "size or codec changed").
		EdgeLabel(phaseWatching, phaseLost, "connection ended").
		EdgeLabel(phaseLost, phaseWaiting, "connected again").
		EdgeLabel(phaseNoVideo, phaseWaiting, "host switched to video").
		EdgeLabel(phaseFailed, phaseConnecting, "Connect")
	for _, ph := range []phaseE{phaseConnecting, phaseWaiting, phaseWatching, phaseNoVideo, phaseLost} {
		m.EdgeLabel(ph, phaseIdle, "Disconnect")
	}
	return m
}

func phaseColor(ph phaseE, _ bool) styletokens.RGBA8 {
	switch ph {
	case phaseConnecting, phaseWaiting:
		return styletokens.AccentDefault
	case phaseWatching:
		return styletokens.SuccessDefault
	case phaseNoVideo, phaseLost:
		return styletokens.WarningDefault
	case phaseFailed:
		return styletokens.ErrorDefault
	}
	return styletokens.NeutralSubtle
}

func phaseTone(ph phaseE) badge.ToneE {
	switch ph {
	case phaseConnecting, phaseWaiting:
		return badge.TonePrimary
	case phaseWatching:
		return badge.ToneSuccess
	case phaseNoVideo, phaseLost:
		return badge.ToneWarning
	case phaseFailed:
		return badge.ToneError
	}
	return badge.ToneNeutral
}
