package remoteview

import (
	"errors"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
)

// phaseE is where the window stands with its host. The window mirrors it from
// the watcher each frame; it does not drive it.
type phaseE uint8

const (
	phaseIdle        phaseE = iota // no host is watched
	phaseConnecting                // dialling, or waiting for the host's answer
	phaseUnreachable               // no connection yet, and tried again
	phaseWaiting                   // connected, no picture yet
	phaseWatching                  // the picture is the host's screen
	phaseLost                      // the connection ended and is tried again
	phaseFailed                    // this machine cannot decode what the host sends
	phaseRefused                   // no connection, and trying again would not help
)

var allPhases = []phaseE{phaseIdle, phaseConnecting, phaseUnreachable, phaseWaiting, phaseWatching, phaseLost, phaseFailed, phaseRefused}

func (inst phaseE) String() (s string) {
	switch inst {
	case phaseIdle:
		return "not connected"
	case phaseConnecting:
		return "connecting"
	case phaseUnreachable:
		return "not reachable"
	case phaseWaiting:
		return "waiting"
	case phaseWatching:
		return "watching"
	case phaseLost:
		return "connection lost"
	case phaseFailed:
		return "cannot decode"
	case phaseRefused:
		return "refused"
	}
	return "?"
}

// observePhase derives the phase from the watcher's status; watching is false
// when the window has no session.
func observePhase(watching bool, st carrierwatch.Status) (ph phaseE) {
	if !watching {
		return phaseIdle
	}
	lost := phaseLost
	if st.Connects == 0 {
		lost = phaseUnreachable // there was nothing to lose
	}
	switch st.State {
	case carrierwatch.StateConnecting:
		// A retry stays what it was until it succeeds, rather than blinking
		// between the two.
		if st.Err != nil {
			return lost
		}
		return phaseConnecting
	case carrierwatch.StateWaiting:
		return phaseWaiting
	case carrierwatch.StateWatching:
		return phaseWatching
	case carrierwatch.StateLost:
		return lost
	}
	switch {
	case st.Err == nil:
		return phaseIdle
	case errors.Is(st.Err, carrierwatch.ErrNoDecoder):
		return phaseFailed
	}
	return phaseRefused
}

func newPhaseMachine() (m *fsmview.Machine[phaseE]) {
	m = fsmview.NewMachine(phaseIdle, 64, fsmview.MachineOptions[phaseE]{
		Label:      func(ph phaseE) string { return ph.String() },
		StateOrder: allPhases,
		StateColor: phaseColor,
	})
	m.AddRule(phaseIdle, phaseConnecting).
		AddRule(phaseConnecting, phaseUnreachable, phaseWaiting, phaseLost, phaseFailed, phaseRefused, phaseIdle).
		AddRule(phaseUnreachable, phaseWaiting, phaseLost, phaseFailed, phaseRefused, phaseIdle).
		AddRule(phaseWaiting, phaseWatching, phaseLost, phaseFailed, phaseIdle).
		AddRule(phaseWatching, phaseWaiting, phaseLost, phaseFailed, phaseIdle).
		AddRule(phaseLost, phaseWaiting, phaseFailed, phaseRefused, phaseIdle).
		AddRule(phaseFailed, phaseConnecting).
		AddRule(phaseRefused, phaseConnecting).
		EdgeLabel(phaseIdle, phaseConnecting, "Connect").
		EdgeLabel(phaseConnecting, phaseWaiting, "host answered").
		EdgeLabel(phaseConnecting, phaseUnreachable, "no answer").
		EdgeLabel(phaseUnreachable, phaseWaiting, "host answered").
		EdgeLabel(phaseWaiting, phaseWatching, "first picture").
		EdgeLabel(phaseWatching, phaseWaiting, "size or lane changed").
		EdgeLabel(phaseWatching, phaseLost, "connection ended").
		EdgeLabel(phaseLost, phaseWaiting, "connected again").
		EdgeLabel(phaseConnecting, phaseRefused, "trying again does not help").
		EdgeLabel(phaseFailed, phaseConnecting, "Connect").
		EdgeLabel(phaseRefused, phaseConnecting, "Connect")
	for _, ph := range []phaseE{phaseWaiting, phaseWatching, phaseLost} {
		m.EdgeLabel(ph, phaseIdle, "Disconnect")
	}
	for _, ph := range []phaseE{phaseConnecting, phaseUnreachable} {
		m.EdgeLabel(ph, phaseIdle, "Cancel")
	}
	return m
}

func phaseColor(ph phaseE, _ bool) styletokens.RGBA8 {
	switch ph {
	case phaseConnecting, phaseWaiting:
		return styletokens.AccentDefault
	case phaseWatching:
		return styletokens.SuccessDefault
	case phaseLost, phaseUnreachable:
		return styletokens.WarningDefault
	case phaseFailed, phaseRefused:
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
	case phaseLost, phaseUnreachable:
		return badge.ToneWarning
	case phaseFailed, phaseRefused:
		return badge.ToneError
	}
	return badge.ToneNeutral
}
