// Package lanes holds the UI-free domain primitives for near/far model lane
// selection, health tracking, refusal reporting, and far-lane-down policy
// (ADR-0410, ADR-0428). It must never import egui2, bindings, or widgets.
package lanes

import (
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
)

// Who chose a lane, as recorded on RequestMeta.RouteBy.
const (
	ByChatlet = "pin:chatlet"
	ByLaunch  = "pin:launch"
	ByPerson  = "pin:person"
	ByRule    = "rule:"
	BySetting = "setting:far-down"
)

// Choice is a selected lane together with who chose it and why.
type Choice struct {
	Lane   string
	By     string
	Reason string
}

// Info caches a lane's described properties and live health.
type Info struct {
	Configured   bool
	Model        string
	Host         string
	Local        bool
	Trusted      bool
	Context      int32
	Streams      int32
	States       int32
	StatesSource string
	Header       string
	Reason       string
	Health       llm.LaneHealth
	Admits       llm.LaneAdmissions
}

// ValidPin reports whether s is a valid lane pin ("", "near", or "far").
func ValidPin(s string) bool { return s == "" || s == llm.RouteNear || s == llm.RouteFar }

// RefusedError reports that a model call was not made because its chosen lane
// is unconfigured or barred by a confinement wall.
type RefusedError struct {
	Lane string
	By   string
	Why  string
}

func (inst *RefusedError) Error() string {
	return "the model call was not made: " + inst.Why + ", chosen by " + inst.By
}

// FarDownE is what a conversation does when the far lane stops answering.
type FarDownE string

const (
	FarDownAsk     FarDownE = "ask"
	FarDownMigrate FarDownE = "migrate"
	FarDownStay    FarDownE = "stay"
)

// ParseFarDown parses a far-down policy string, defaulting unknown values to FarDownAsk.
func ParseFarDown(s string) FarDownE {
	switch v := FarDownE(strings.TrimSpace(s)); v {
	case FarDownMigrate, FarDownStay:
		return v
	}
	return FarDownAsk
}

// Recorded returns the policy as stored on the run row (empty for the default).
func (inst FarDownE) Recorded() string {
	if inst == FarDownAsk {
		return ""
	}
	return string(inst)
}
