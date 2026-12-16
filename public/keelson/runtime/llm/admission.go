package llm

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/cell"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
)

// What a lane's walls would do with content (ADR-0428 (proposed) §SD3),
// told with the lane's description so a window can say it before a call is
// made. It is a forecast from the labels alone: the gate decides each call,
// and its canaries, budgets and rules are not foretold here.

// AdmissionE is what the sensitivity wall and the tier wall do with content
// of one tier.
type AdmissionE uint8

const (
	// AdmissionUnknown is a service that does not say.
	AdmissionUnknown AdmissionE = iota
	// AdmissionFree lets the content through.
	AdmissionFree
	// AdmissionAsks refuses the call until the person approves it.
	AdmissionAsks
	// AdmissionRefused refuses it, and no approval opens it.
	AdmissionRefused
)

var admissionNames = []string{"unknown", "free", "asks", "refused"}

func (inst AdmissionE) String() string {
	if int(inst) < len(admissionNames) {
		return admissionNames[inst]
	}
	return "unknown"
}

// LaneAdmissions are a lane's admissions by the content's TLP tier, as
// agentrun.TierE numbers them: Ordinary for content that derives from no
// sealed data, Confined for content that does.
type LaneAdmissions struct {
	Ordinary []AdmissionE
	Confined []AdmissionE
}

// Of is the admission of content of tier; a tier the service did not list
// is unknown.
func (inst LaneAdmissions) Of(tier uint8, confined bool) AdmissionE {
	by := inst.Ordinary
	if confined {
		by = inst.Confined
	}
	if int(tier) >= len(by) {
		return AdmissionUnknown
	}
	return by[tier]
}

// admissionsOf asks the walls of the gate, in its order, about every tier.
func admissionsOf(decl cell.Declaration, r exitRoute) (a LaneAdmissions) {
	clearance := decl.RouteClearance(r.endpoint)
	of := func(declared agentrun.TierE, confined bool) AdmissionE {
		if confined && !r.local {
			return AdmissionRefused
		}
		tier := decl.TierOf(declared, confined)
		if tier <= clearance {
			return AdmissionFree
		}
		d, _, _ := cell.Decide(agentrun.Label{Tier: tier}, cell.Sink{Kind: cell.SinkKindModelRoute, Edge: r.host, Clearance: clearance}, decl.Approvals)
		if d == harness.DecisionAsk {
			return AdmissionAsks
		}
		return AdmissionRefused
	}
	for t := agentrun.TierClear; t <= agentrun.TierRed; t++ {
		a.Ordinary = append(a.Ordinary, of(t, false))
		a.Confined = append(a.Confined, of(t, true))
	}
	return
}

func wireOfAdmissions(as []AdmissionE) (out []int) {
	for _, a := range as {
		out = append(out, int(a))
	}
	return
}

func admissionsOfWire(ws []int) (out []AdmissionE) {
	for _, w := range ws {
		a := AdmissionUnknown
		if w > 0 && w < len(admissionNames) {
			a = AdmissionE(w)
		}
		out = append(out, a)
	}
	return
}
