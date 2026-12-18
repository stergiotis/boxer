package agent

import (
	"context"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
)

// Derived tasks (ADR-0412 (proposed) §SD4): a coordinator presents its
// task's handle and gets a child task the parent's grant contains, for a
// sub-run to work under. The child holds the parent's entries in observe
// mode and none of its destinations and may call on them only queries whose fork class is read-shared —
// explore read-only (ADR-0315 §SD5); it captures nothing, asks the person
// nothing, and cannot widen. Its calls count against its own budget and
// the parent's; its deadline and its ceiling are the parent's; it ends when
// the parent does. It is made without a dialog, since it only narrows, and
// recorded as a grant event the parent's row can be joined to.
//
// A child derived with Windows may also open windows of the apps the
// parent may open, each counted against the parent's launch count, and in
// a window it opened make the commands declared per-instance, in the mode
// the parent's grant gave the app. It never makes a consequential command.
// A window it opened brings the child the destinations the app declares
// for a launch, of those the parent holds, and passes to the parent when
// the child ends.

// SubjectDerive makes a derived task.
const SubjectDerive = SubjectPrefix + "derive"

// reasonDerivedReadsOnly is what a derived task is told of a service it
// may not use; reasonDerivedWindows what one that opens windows is told.
const (
	reasonDerivedReadsOnly = "a sub-run's task reads only: it launches, captures, marks, links, arranges and widens nothing"
	reasonDerivedWindows   = "a sub-run's task opens windows and works in them: it captures, marks, links, arranges and widens nothing"
)

// derivedRefusal is why a derived task may not use subject, empty when it
// may.
func derivedRefusal(t *task, subject string) (reason string) {
	switch {
	case derivedServes[subject]:
	case !t.windows:
		reason = reasonDerivedReadsOnly
	case subject != SubjectLaunch:
		reason = reasonDerivedWindows
	}
	return
}

// derivedServes are the services a derived task may use.
var derivedServes = map[string]bool{
	SubjectCall: true, SubjectStatus: true, SubjectRead: true, SubjectList: true, SubjectTurn: true,
	SubjectCancel: true, SubjectStop: true, SubjectDescribe: true, SubjectHelp: true,
}

// DeriveRequest asks for a task under handle's grant: Plan is what the
// sub-run is for, Calls its budget, at most what the parent has left.
// Windows lets the child open windows of the apps the parent may open and
// work in them.
type DeriveRequest struct {
	Handle  string
	Plan    string
	Calls   uint32
	Windows bool
}

type wireDerive struct {
	V       uint8  `json:"v"`
	Handle  string `json:"handle"`
	Plan    string `json:"plan,omitempty"`
	Calls   uint32 `json:"calls,omitempty"`
	Windows bool   `json:"windows,omitempty"`
}

type wireDeriveReply struct {
	V      uint8  `json:"v"`
	Ok     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
	Task   string `json:"task,omitempty"`
	Handle string `json:"handle,omitempty"`
}

// Derive makes a derived task for a sub-run. The grant it returns names the
// child's task and handle.
func (inst *Client) Derive(ctx context.Context, r DeriveRequest) (g Grant, err error) {
	rep, err := roundTrip[wireDerive, wireDeriveReply](ctx, inst, SubjectDerive, wireDerive{V: wireVersion, Handle: r.Handle, Plan: r.Plan, Calls: r.Calls, Windows: r.Windows})
	if err != nil {
		return
	}
	if !rep.Ok {
		err = &RefusedError{Reason: rep.Reason}
		return
	}
	g = Grant{Task: rep.Task, Handle: rep.Handle}
	return
}

// derive makes a derived task from the parent the handle names.
func (inst *Service) derive(msg *app.Msg) (rep wireDeriveReply) {
	rep.V = wireVersion
	req, err := decode[wireDerive](msg.Payload)
	if err != nil {
		rep.Reason = err.Error()
		return
	}
	inst.mu.Lock()
	parent, out, ok := inst.resolve(req.Handle, msg)
	switch {
	case !ok:
		inst.mu.Unlock()
		rep.Reason = out.Reason
		return
	case parent.parent != nil:
		inst.mu.Unlock()
		rep.Reason = "a sub-run's task derives no task of its own: depth is one"
		return
	}
	left := parent.callsBudget - parent.callsUsed
	if left <= 0 {
		inst.mu.Unlock()
		rep.Reason = "the parent task's call budget is spent"
		return
	}
	calls := int(req.Calls)
	if calls <= 0 || calls > left {
		calls = left
	}
	// No destination is inherited: a read-shared query answers from the
	// window's snapshot and reaches nothing a destination admits, and a
	// notify:<app> destination would make the child a second listener
	// whose copies nobody reads.
	t := inst.newTask(parent.actor, parent.actorInstance, parent.conversation, req.Plan, nil, uint32(calls), 0, parent.test)
	// newTask clamps a budget into the host's range; a child's is the
	// parent's remainder at most.
	t.callsBudget = calls
	t.parent = parent
	t.windows = req.Windows
	t.followParent()
	for k, e := range parent.entries {
		t.entries[k] = &entry{instance: k, app: e.app, alias: e.alias, mode: ModeObserve, ops: append([]string(nil), e.ops...)}
	}
	parent.children = append(parent.children, t)
	inst.tasks[t.handle] = t
	attachKeys := make([]uint64, 0, len(t.entries))
	for k := range t.entries {
		inst.startTurnAt(t, k)
		attachKeys = append(attachKeys, k)
	}
	why := "derived from task " + parent.id + " for a sub-run; it only narrows the parent's grant"
	if t.windows {
		why += ", and opens windows within the parent's launches"
	}
	inst.grantEvent(trail.GrantEventApproved, "host", why, t, nil)
	rep.Ok, rep.Task, rep.Handle = true, t.id, t.handle
	inst.mu.Unlock()
	for _, k := range attachKeys {
		// One attachment per task and window, as a grant makes one: the
		// child's end or detach gives back exactly its own.
		inst.attach(k)
	}
	return
}

// endedNow is why the task takes no more calls: its own end, or its
// parent's, which ends it a moment later (endTaskAsked) and must not leave
// it live in between. Empty while it lives. The caller holds mu.
func (inst *task) endedNow() (why string) {
	if why = inst.revoked; why == "" && inst.parent != nil && inst.parent.revoked != "" {
		why = "its parent task ended: " + inst.parent.revoked
	}
	return
}

// followParent takes the parent's ceiling and deadline as they stand: the
// person may move either while the child lives, and a child never has more
// than its parent. A lowering made on the child itself (a moderator's,
// ADR-0300 §SD8) stays on top of the parent's ceiling. The caller holds mu.
func (inst *task) followParent() {
	if inst.parent == nil {
		return
	}
	inst.deadline = inst.parent.deadline
	inst.ceiling = nil
	if inst.parent.ceiling != nil {
		c := *inst.parent.ceiling
		inst.ceiling = &c
	}
	if inst.lowered != nil {
		c := Unlimited()
		if inst.ceiling != nil {
			c = *inst.ceiling
		}
		c = lowerOf(c, *inst.lowered)
		inst.ceiling = &c
	}
}

// derivedLaunchDestinations are the destinations a window of id brings a
// derived task: those the app declares for a launch, of those the parent
// holds. A sub-run that opens a query window can reach the endpoint its
// conversation may reach, and nothing the app does not need. The caller
// holds mu.
func (inst *Service) derivedLaunchDestinations(t *task, id app.AppIdT) {
	m, ok := inst.cfg.Registry.LookupManifest(id)
	if !ok || m.LaunchDestinations == nil {
		return
	}
	for _, d := range m.LaunchDestinations() {
		if strings.HasPrefix(d, NotifyDestinationPrefix) {
			// A derived task is no listener (see derive).
			continue
		}
		if d != "" && containsString(t.parent.destinations, d) && !containsString(t.destinations, d) {
			t.destinations = append(t.destinations, d)
		}
	}
}

// derivedCallOutcome is what a derived task's call may do, within the
// parent's budget. On an instance the parent's grant holds: a query whose
// fork class is read-shared. On a window the child opened itself: a query
// or an external read that does not declare the fork class none, and a
// command whose fork class is per-instance and whose effect is not
// consequential, when the grant's mode for the app lets it apply without
// the person. Anything else is refused, never a widening or a proposal: a
// sub-run does not ask the person. The caller holds mu.
func derivedCallOutcome(t *task, spec app.OperationSpec, e *entry, out opwire.Outcome, need needE) (opwire.Outcome, needE) {
	refuse := func(why string) (opwire.Outcome, needE) { return phaseOutcome(opwire.PhaseRefused, why), 0 }
	own := e != nil && t.launched[e.instance]
	// Neither class has an effect; an external read reaches outside the
	// window through a probe the app owns.
	reads := spec.Class == app.OperationClassQuery || spec.Class == app.OperationClassExternalRead
	switch {
	case out.Phase == opwire.PhaseRefused || out.Phase == opwire.PhaseDenied:
		return out, 0
	case e == nil && t.windows:
		return refuse("a sub-run works only in windows its conversation's task holds, read-only, and in windows it opened itself")
	case e == nil:
		return refuse("a sub-run works only in windows its conversation's task holds")
	case !own && t.parent.entries[e.instance] == nil:
		// The child's entries are those the parent held when it was
		// derived; one the parent has lost since is the child's no more.
		return refuse("the conversation's task no longer holds this window, so its sub-run does not either")
	case own && reads && spec.Fork == app.OperationForkNone:
		return refuse(spec.Name + " declares the fork class none: it is not a sub-run's to call")
	case own && reads:
	case own && spec.Effect == app.OperationEffectConsequential:
		return refuse("a sub-run makes no consequential command: " + spec.Name + " is one; the conversation makes it")
	case own && spec.Fork != app.OperationForkPerInstance:
		return refuse("in a window it opened a sub-run makes only commands declared per-instance; " + spec.Name + " declares " + spec.Fork.String())
	case own:
	case spec.Class == app.OperationClassExternalRead && t.windows:
		return refuse("a sub-run reads its conversation's windows from their snapshots only: " + spec.Name + " reads outside the window; open a window of your own to make it")
	case spec.Class == app.OperationClassExternalRead:
		return refuse("a sub-run reads its conversation's windows from their snapshots only: " + spec.Name + " reads outside the window")
	case spec.Class != app.OperationClassQuery && t.windows:
		return refuse("a sub-run reads only in its conversation's windows: " + spec.Name + " is not a query; open a window of your own to work in")
	case spec.Class != app.OperationClassQuery:
		return refuse("a sub-run reads only: " + spec.Name + " is not a query")
	case spec.Fork != app.OperationForkReadShared:
		return refuse("a sub-run calls only queries declared read-shared; " + spec.Name + " declares " + spec.Fork.String())
	}
	switch {
	case t.parent.callsBudget-t.parent.callsUsed <= 0:
		return refuse("the parent task's call budget is spent")
	case out.Phase == opwire.PhaseInputRequired:
		return refuse("a sub-run cannot ask the person: " + out.Reason)
	case out.Phase == opwire.PhaseProposed:
		return refuse("a sub-run cannot wait for the person to accept a change: " + out.Reason)
	}
	return out, need
}
