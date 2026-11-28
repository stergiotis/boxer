package agent

import (
	"context"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
)

// Derived tasks (ADR-0412 (proposed) §SD4): a coordinator presents its
// task's handle and gets a child task the parent's grant contains, for a
// sub-run to work under. The child holds the parent's entries in observe
// mode and none of its destinations and may call on them only queries whose fork class is read-shared —
// explore read-only (ADR-0315 §SD5); it launches nothing, captures nothing,
// asks the person nothing, and cannot widen. Its calls count against its
// own budget and the parent's; its deadline is the parent's; it ends when
// the parent does. It is made without a dialog, since it only narrows, and
// recorded as a grant event the parent's row can be joined to.

// SubjectDerive makes a derived task.
const SubjectDerive = SubjectPrefix + "derive"

// reasonDerivedReadsOnly is what a derived task is told of a service it
// may not use.
const reasonDerivedReadsOnly = "a sub-run's task reads only: it launches, captures, marks, links, arranges and widens nothing"

// derivedServes are the services a derived task may use.
var derivedServes = map[string]bool{
	SubjectCall: true, SubjectStatus: true, SubjectRead: true, SubjectList: true, SubjectTurn: true,
	SubjectCancel: true, SubjectStop: true, SubjectDescribe: true, SubjectHelp: true,
}

// DeriveRequest asks for a task under handle's grant: Plan is what the
// sub-run is for, Calls its budget, at most what the parent has left.
type DeriveRequest struct {
	Handle string
	Plan   string
	Calls  uint32
}

type wireDerive struct {
	V      uint8  `json:"v"`
	Handle string `json:"handle"`
	Plan   string `json:"plan,omitempty"`
	Calls  uint32 `json:"calls,omitempty"`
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
	rep, err := roundTrip[wireDerive, wireDeriveReply](ctx, inst, SubjectDerive, wireDerive{V: wireVersion, Handle: r.Handle, Plan: r.Plan, Calls: r.Calls})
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
	defer inst.mu.Unlock()
	parent, out, ok := inst.resolve(req.Handle, msg)
	switch {
	case !ok:
		rep.Reason = out.Reason
		return
	case parent.parent != nil:
		rep.Reason = "a sub-run's task derives no task of its own: depth is one"
		return
	}
	left := parent.callsBudget - parent.callsUsed
	if left <= 0 {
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
	t.deadline = parent.deadline
	t.parent = parent
	if parent.ceiling != nil {
		c := *parent.ceiling
		t.ceiling = &c
	}
	for k, e := range parent.entries {
		t.entries[k] = &entry{instance: k, app: e.app, alias: e.alias, mode: ModeObserve, ops: append([]string(nil), e.ops...)}
	}
	parent.children = append(parent.children, t)
	inst.tasks[t.handle] = t
	for k := range t.entries {
		inst.startTurnAt(t, k)
	}
	inst.grantEvent(trail.GrantEventApproved, "host", "derived from task "+parent.id+" for a sub-run; it only narrows the parent's grant", t, nil)
	rep.Ok, rep.Task, rep.Handle = true, t.id, t.handle
	return
}

// derivedCallOutcome is what a derived task's call may do: a query whose
// fork class is read-shared, on an instance the parent's grant holds,
// within the parent's budget. Anything else is refused, never a widening:
// a sub-run does not ask the person. The caller holds mu.
func derivedCallOutcome(t *task, spec app.OperationSpec, e *entry, out opwire.Outcome, need needE) (opwire.Outcome, needE) {
	switch {
	case out.Phase == opwire.PhaseRefused || out.Phase == opwire.PhaseDenied:
		return out, 0
	case e == nil:
		return phaseOutcome(opwire.PhaseRefused, "a sub-run works only in windows its conversation's task holds"), 0
	case spec.Class != app.OperationClassQuery:
		return phaseOutcome(opwire.PhaseRefused, "a sub-run reads only: "+spec.Name+" is not a query"), 0
	case spec.Fork != app.OperationForkReadShared:
		return phaseOutcome(opwire.PhaseRefused, "a sub-run calls only queries declared read-shared; "+spec.Name+" declares "+spec.Fork.String()), 0
	case t.parent.callsBudget-t.parent.callsUsed <= 0:
		return phaseOutcome(opwire.PhaseRefused, "the parent task's call budget is spent"), 0
	case out.Phase == opwire.PhaseInputRequired:
		return phaseOutcome(opwire.PhaseRefused, "a sub-run cannot ask the person: "+out.Reason), 0
	}
	return out, need
}
