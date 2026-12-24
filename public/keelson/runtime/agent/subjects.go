package agent

import (
	"strings"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

// ServiceAppId is the identity the host's service holds on the bus; it is
// the dispatcher the window host accepts operation calls from.
const ServiceAppId app.AppIdT = opwire.DispatcherAppId

// The family (ADR-0269 §SD3): one request/reply subject per service.
const (
	// SubjectPrefix precedes the service name.
	SubjectPrefix = "runtime.agent."
	// SubjectAll is the service's subscription pattern.
	SubjectAll = "runtime.agent.*"
	// SubjectDescribe answers an app's operations, or those matching a
	// search.
	SubjectDescribe = SubjectPrefix + "describe"
	// SubjectHelp reads the inline help apps ship.
	SubjectHelp = SubjectPrefix + "help"
	// SubjectRequest asks for a task grant.
	SubjectRequest = SubjectPrefix + "request"
	// SubjectList lists the task's instances.
	SubjectList = SubjectPrefix + "list"
	// SubjectCall calls one command or query.
	SubjectCall = SubjectPrefix + "call"
	// SubjectStatus reads a call's or a job's phase by key.
	SubjectStatus = SubjectPrefix + "status"
	// SubjectCancel withdraws a queued call by key.
	SubjectCancel = SubjectPrefix + "cancel"
	// SubjectRead reads a result reference or an artifact handle.
	SubjectRead = SubjectPrefix + "read"
	// SubjectCapture captures an instance's window.
	SubjectCapture = SubjectPrefix + "capture"
	// SubjectDetach removes one instance from the task.
	SubjectDetach = SubjectPrefix + "detach"
	// SubjectStop ends the task.
	SubjectStop = SubjectPrefix + "stop"
	// SubjectLaunch opens a window of an app the grant names.
	SubjectLaunch = SubjectPrefix + "launch"
	// SubjectArrange arranges windows on the desktop (ADR-0276 §SD3).
	SubjectArrange = SubjectPrefix + "arrange"
	// SubjectRaise brings one of the task's windows to the front.
	SubjectRaise = SubjectPrefix + "raise"
	// SubjectPlace sets the outer rect of one of the task's windows.
	SubjectPlace = SubjectPrefix + "place"
	// SubjectClose closes a window the task opened.
	SubjectClose = SubjectPrefix + "close"
	// SubjectLayout sets the desktop's layout and its parameters, or floats
	// a window out of it (ADR-0346 §SD6).
	SubjectLayout = SubjectPrefix + "layout"
	// SubjectMark puts a mark on the overlay (ADR-0297 §SD8).
	SubjectMark = SubjectPrefix + "mark"
	// SubjectUnmark removes the task's marks, one or all.
	SubjectUnmark = SubjectPrefix + "unmark"
	// SubjectAuthority reads a task's ceiling and what its grant allows
	// under it, and moves the ceiling (ADR-0280).
	SubjectAuthority = SubjectPrefix + "authority"
	// SubjectDisclose records a view of a screenshot's pixels a
	// coordinator's model asked for (ADR-0287 §SD6).
	SubjectDisclose = SubjectPrefix + "disclose"
	// SubjectTurn starts a model turn: the changes by other writers since
	// the previous one, and the task's pauses lifted.
	SubjectTurn = SubjectPrefix + "turn"
	// SubjectEventPrefix precedes a coordinator alias and task id: the task's
	// events, without content.
	SubjectEventPrefix = SubjectPrefix + "event."
	// SubjectEvents matches every coordinator's task events (service publish cap).
	SubjectEvents = SubjectEventPrefix + ">"
)

func coordinatorEventNamespace(coordinatorAppId app.AppIdT) (ns string) {
	if coordinatorAppId == "" {
		return ""
	}
	ns = strings.ReplaceAll(string(coordinatorAppId), "/", ".")
	if err := inprocbus.ValidateSubject(SubjectEventPrefix + ns); err != nil {
		return ""
	}
	return ns
}

// EventsPatternFor returns the bus subscription pattern covering only the
// named coordinator's task events (`runtime.agent.event.<appId>.*`), or ""
// when coordinatorAppId is empty or invalid.
func EventsPatternFor(coordinatorAppId app.AppIdT) (pattern string) {
	ns := coordinatorEventNamespace(coordinatorAppId)
	if ns == "" {
		return ""
	}
	return SubjectEventPrefix + ns + ".*"
}

// EventSubjectFor returns the concrete event subject for a task owned by
// coordinatorAppId (`runtime.agent.event.<appId>.<task>`), or "" when
// coordinatorAppId or task is invalid.
func EventSubjectFor(coordinatorAppId app.AppIdT, task string) (subject string) {
	ns := coordinatorEventNamespace(coordinatorAppId)
	if ns == "" || task == "" {
		return ""
	}
	return SubjectEventPrefix + ns + "." + task
}

// TableGrants is the introspection table of task grants (ADR-0269 §SD6).
const TableGrants = "agent_grants"

// TableActions is the introspection table of action records (ADR-0269
// §SD9).
const TableActions = "agent_actions"

// TableOperations is the introspection table of every registered catalog
// (ADR-0269 §SD2).
const TableOperations = "app_operations"

// ActionsFileEnv names a file the headless host appends the action record
// to, one JSON line per row, so a run can be scored after the host exits
// (ADR-0269 M6). Honoured only on a host a scene launched.
var ActionsFileEnv = env.NewString(env.Spec{
	Name:        "BOXER_AGENT_ACTIONS_FILE",
	Description: "file the headless host appends every runtime.agent action record to, as JSON lines, for trials (ADR-0269); honoured only on a host a scene launched (headless, under a scene-* BOXER_COMPONENT mark)",
	Category:    env.CategoryDev,
})

// DeadlineEnv is how long a task runs before the person is asked for more
// time.
var DeadlineEnv = env.NewDuration(env.Spec{
	Name:        "BOXER_AGENT_DEADLINE",
	Default:     "30m",
	Description: "how long a runtime.agent task runs before its calls wait for the person to give it more time, and how much more an approval gives",
	Category:    env.CategoryDev,
})

// RequestTimeoutEnv is how long a grant request or a widening waits for the
// person before it expires.
var RequestTimeoutEnv = env.NewDuration(env.Spec{
	Name:        "BOXER_AGENT_REQUEST_TIMEOUT",
	Default:     "30m",
	Description: "how long a runtime.agent grant request or widening waits in the person's dialog before it expires; the coordinator's call waits as long",
	Category:    env.CategoryDev,
})

// CallsMinEnv and CallsMaxEnv bound the call budget the person picks for a
// new task in the host's dialog; a budget a coordinator asks for is clamped
// into the range.
var CallsMinEnv = env.NewInt(env.Spec{
	Name:        "BOXER_AGENT_CALLS_MIN",
	Default:     "20",
	Description: "the least call budget the person can give a new runtime.agent task in the host's approval dialog; a budget a coordinator asks for below it is raised to it",
	Category:    env.CategoryDev,
})

var CallsMaxEnv = env.NewInt(env.Spec{
	Name:        "BOXER_AGENT_CALLS_MAX",
	Default:     "1000",
	Description: "the largest call budget the person can give a new runtime.agent task in the host's approval dialog; a budget a coordinator asks for above it is lowered to it",
	Category:    env.CategoryDev,
})

// PaceEnv is the least time between two changes of a paced task that the
// person can see.
var PaceEnv = env.NewDuration(env.Spec{
	Name:        "BOXER_AGENT_PACE",
	Default:     "750ms",
	Description: "the least time between two visible changes — a change to a window, a window opened, an arrangement — of a runtime.agent task whose coordinator's ceiling does not let the model work unpaced",
	Category:    env.CategoryDev,
})

// TestGrantsEnv asks the host to issue task grants without the person's
// approval, for scenes and tests (ADR-0269 §SD6). The host honours it only
// on a host a scene launched.
var TestGrantsEnv = env.NewBool(env.Spec{
	Name:        "BOXER_AGENT_TEST_GRANTS",
	Default:     "false",
	Description: "issue runtime.agent task grants without the person's approval, for scenes and tests (ADR-0269); honoured only on a host a scene launched (headless, under a scene-* BOXER_COMPONENT mark)",
	Category:    env.CategoryDev,
})

// UnattendedEnv turns the unattended mode on (ADR-0298): the host decides
// grant requests, widenings and suggest-mode proposals in the person's
// place, inside the ceiling and the call budget and deadline knobs. It is
// honoured only by a binary built with the boxer_unattended tag
// (Unattended).
var UnattendedEnv = env.NewBool(env.Spec{
	Name:        "BOXER_AGENT_UNATTENDED",
	Default:     "false",
	Description: "turn on the unattended mode (ADR-0298): the host approves runtime.agent grant requests and widenings and accepts suggest-mode proposals in the person's place, within the coordinator's ceiling, BOXER_AGENT_CALLS_MAX and BOXER_AGENT_DEADLINE; a spent budget, a passed deadline and a consequential command still wait for the person; honoured only by a binary built with the boxer_unattended tag",
	Category:    env.CategoryDev,
})

// ServiceCaps is what the host's service holds.
func ServiceCaps() (caps []app.SubjectFilter) {
	caps = []app.SubjectFilter{
		{Pattern: SubjectAll, Direction: app.CapDirectionSub, Reason: "agent: serve runtime.agent requests"},
		{Pattern: opwire.Pattern, Direction: app.CapDirectionPub, Reason: "agent: call operations of instances"},
		{Pattern: app.SubjectInstanceClosed, Direction: app.CapDirectionSub, Reason: "agent: end a task when its coordinator closes"},
		{Pattern: SubjectModerateAll, Direction: app.CapDirectionSub, Reason: "agent: serve the moderators' stop and lower-ceiling requests (ADR-0300 §SD8)"},
		{Pattern: SubjectActionRecorded, Direction: app.CapDirectionPub, Reason: "agent: publish each action record for moderators (ADR-0302 §SD2)"},
		{Pattern: SubjectEvents, Direction: app.CapDirectionPub, Reason: "agent: announce a task's events"},
		{Pattern: inprocbus.InboxPrefix + ">", Direction: app.CapDirectionPub, Reason: "agent: reply to inboxes"},
	}
	return
}

// ClientCaps is what coordinatorAppId declares in Manifest.Caps to reach the
// agent services and subscribe to its own task events. The bus check is
// necessary and not sufficient: every service past describe and request checks
// a task grant (ADR-0269 §SD6, ADR-0438 §SD3).
func ClientCaps(coordinatorAppId app.AppIdT, reason string) (caps []app.SubjectFilter) {
	caps = []app.SubjectFilter{
		{Pattern: SubjectAll, Direction: app.CapDirectionPub, Reason: reason},
	}
	if evPattern := EventsPatternFor(coordinatorAppId); evPattern != "" {
		caps = append(caps, app.SubjectFilter{
			Pattern:   evPattern,
			Direction: app.CapDirectionSub,
			Reason:    reason + " (task events, without content)",
		})
	}
	return
}
