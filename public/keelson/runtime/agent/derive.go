package agent

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
)

// Derived tasks (ADR-0412 §SD4, ADR-0438 §SD3): a coordinator presents any
// live task handle (root or already derived) and obtains a child task whose
// authority is monotonically attenuated from its parent (`child = parent ⊓ mask`):
//   - Existing parent entries are inherited in observe mode, optionally
//     restricted to a subset of instances and/or operations.
//   - No destinations are inherited unless explicitly requested as a subset of
//     the parent's non-notify destinations.
//   - Windows may be enabled only when the parent is root or itself has Windows,
//     optionally restricted to a subset of the parent's launchable apps.
//   - Call budget, deadline, and ceiling are bounded above by every ancestor's
//     remaining budget, deadline, and effective ceiling.
//   - Calls count against the child and every ancestor; ending any ancestor
//     atomically ends every descendant.

// SubjectDerive makes a derived task.
const SubjectDerive = SubjectPrefix + "derive"

// reasonDerivedReadsOnly is what a derived task is told of a service it
// may not use; reasonDerivedWindows what one that opens windows is told.
const (
	reasonDerivedReadsOnly = "a sub-run's task reads only: it launches, captures, marks, links, arranges and widens nothing"
	reasonDerivedWindows   = "a sub-run's task opens windows and works in them: it captures, marks, links, arranges and widens nothing"
)

// derivedRefusal is why a derived task may not use subject, empty when it
// may. Any derived task may also call SubjectDerive to attenuate further.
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
	SubjectCancel: true, SubjectStop: true, SubjectDescribe: true, SubjectHelp: true, SubjectDerive: true,
}

// DeriveRequest asks for a monotonically attenuated child task under handle:
//   - Calls bounds the child's call budget (clamped to the minimum remaining
//     budget across all ancestors).
//   - Windows lets the child open windows within the parent's launch allowance
//     (refused if parent is a read-only derived task).
//   - Instances optionally restricts inherited windows to a subset of the
//     parent's entries.
//   - Operations optionally restricts each inherited entry's allowed operations
//     by intersection.
//   - Launches optionally restricts which apps the child may open (subset of
//     parent's launchable apps).
//   - Destinations optionally carries a subset of the parent's non-notify
//     destinations (empty inherits none, matching the read-only default).
//   - Ceiling optionally applies a stricter ceiling cap (intersected via meet).
//   - Duration optionally sets a shorter deadline cap (capped by parent deadline).
type DeriveRequest struct {
	Handle       string
	Plan         string
	Calls        uint32
	Windows      bool
	Instances    []uint64
	Operations   []string
	Launches     []string
	Destinations []string
	Ceiling      *Ceiling
	Duration     time.Duration
}

type wireDerive struct {
	V            uint8        `json:"v"`
	Handle       string       `json:"handle"`
	Plan         string       `json:"plan,omitempty"`
	Calls        uint32       `json:"calls,omitempty"`
	Windows      bool         `json:"windows,omitempty"`
	Instances    []uint64     `json:"instances,omitempty"`
	Operations   []string     `json:"operations,omitempty"`
	Launches     []string     `json:"launches,omitempty"`
	Destinations []string     `json:"destinations,omitempty"`
	Ceiling      *wireCeiling `json:"ceiling,omitempty"`
	DurationMs   int64        `json:"duration_ms,omitempty"`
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
	w := wireDerive{
		V: wireVersion, Handle: r.Handle, Plan: r.Plan, Calls: r.Calls, Windows: r.Windows,
		Instances: r.Instances, Operations: r.Operations, Launches: r.Launches, Destinations: r.Destinations,
	}
	if r.Ceiling != nil {
		wc := wireOfCeiling(*r.Ceiling)
		w.Ceiling = &wc
	}
	if r.Duration > 0 {
		w.DurationMs = r.Duration.Milliseconds()
		if w.DurationMs <= 0 {
			w.DurationMs = 1
		}
	}
	rep, err := roundTrip[wireDerive, wireDeriveReply](ctx, inst, SubjectDerive, w)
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

// rootOf returns the root task of t's derivation tree. The caller holds mu.
func rootOf(t *task) *task {
	for t.parent != nil {
		t = t.parent
	}
	return t
}

// minAncestorCallsLeft returns the smallest remaining call budget across t and
// every ancestor. The caller holds mu.
func minAncestorCallsLeft(t *task) (left int) {
	left = t.callsBudget - t.callsUsed
	for p := t.parent; p != nil; p = p.parent {
		if rem := p.callsBudget - p.callsUsed; rem < left {
			left = rem
		}
	}
	return
}

// launchAllowedByChain reports whether every derived ancestor (including t)
// permits launching appId, and returns the root task holding the shared launch
// entry. The caller holds mu.
func launchAllowedByChain(t *task, id app.AppIdT) (root *task, allowed bool) {
	for cur := t; cur != nil; cur = cur.parent {
		if cur.parent != nil && cur.launchAllow != nil && !cur.launchAllow[id] {
			return rootOf(t), false
		}
		if cur.parent == nil {
			root = cur
		}
	}
	return root, root != nil && root.launches[id] != nil
}

// intersectOps returns the intersection of an inherited entry's op allowlist
// (empty = all ops) with a requested mask (empty = unchanged).
func intersectOps(parentOps []string, mask []string) (ops []string, ok bool) {
	if len(mask) == 0 {
		return append([]string(nil), parentOps...), true
	}
	for _, op := range mask {
		if len(parentOps) > 0 && !slices.Contains(parentOps, op) {
			return nil, false
		}
		if !slices.Contains(ops, op) {
			ops = append(ops, op)
		}
	}
	return ops, true
}

// derive makes a monotonically attenuated child task from the parent the
// handle names, at arbitrary depth.
func (inst *Service) derive(msg *app.Msg) (rep wireDeriveReply) {
	rep.V = wireVersion
	req, err := decode[wireDerive](msg.Payload)
	if err != nil {
		rep.Reason = err.Error()
		return
	}
	inst.mu.Lock()
	parent, out, ok := inst.resolve(req.Handle, msg)
	if !ok {
		inst.mu.Unlock()
		rep.Reason = out.Reason
		return
	}
	if req.Windows && parent.parent != nil && !parent.windows {
		inst.mu.Unlock()
		rep.Reason = "cannot widen a read-only derived task to open windows"
		return
	}
	if !req.Windows && len(req.Launches) > 0 {
		inst.mu.Unlock()
		rep.Reason = "cannot specify launch apps without windows enabled"
		return
	}
	left := minAncestorCallsLeft(parent)
	if left <= 0 {
		inst.mu.Unlock()
		rep.Reason = "the parent task's call budget is spent"
		return
	}
	calls := int(req.Calls)
	if calls <= 0 || calls > left {
		calls = left
	}

	// Validate instance narrowing (strict subset of parent's entries).
	allowedInstances := make(map[uint64]bool, len(req.Instances))
	for _, k := range req.Instances {
		if parent.entries[k] == nil {
			inst.mu.Unlock()
			rep.Reason = "cannot derive an instance the parent task does not hold"
			return
		}
		allowedInstances[k] = true
	}

	// Validate operation narrowing against each inherited entry.
	derivedEntries := make(map[uint64]*entry, len(parent.entries))
	for k, e := range parent.entries {
		if len(allowedInstances) > 0 && !allowedInstances[k] {
			continue
		}
		ops, opsOk := intersectOps(e.ops, req.Operations)
		if !opsOk {
			inst.mu.Unlock()
			rep.Reason = "cannot derive an operation outside the parent task's grant"
			return
		}
		derivedEntries[k] = &entry{instance: k, app: e.app, alias: e.alias, mode: ModeObserve, ops: ops}
	}

	// Validate launch-app narrowing against ancestor chain.
	var launchAllow map[app.AppIdT]bool
	if req.Windows {
		if len(req.Launches) > 0 {
			launchAllow = make(map[app.AppIdT]bool, len(req.Launches))
			for _, name := range req.Launches {
				id, known := inst.resolveApp(name)
				if !known {
					inst.mu.Unlock()
					rep.Reason = inst.unknownAppReason(name)
					return
				}
				if _, permitted := launchAllowedByChain(parent, id); !permitted {
					inst.mu.Unlock()
					rep.Reason = "cannot derive launch access for " + string(id) + ": not in the parent task's launches"
					return
				}
				launchAllow[id] = true
			}
		} else if parent.launchAllow != nil {
			launchAllow = make(map[app.AppIdT]bool, len(parent.launchAllow))
			for id := range parent.launchAllow {
				launchAllow[id] = true
			}
		} else {
			// Snapshot the root's currently granted launches so later root
			// launch widenings cannot leak into existing derived tasks.
			root := rootOf(parent)
			launchAllow = make(map[app.AppIdT]bool, len(root.launches))
			for id := range root.launches {
				launchAllow[id] = true
			}
		}
	}

	// Validate explicit destination narrowing (strict subset of parent's
	// non-notify destinations). Empty inherits none (read-only default).
	var dests []string
	for _, d := range req.Destinations {
		dc, derr := ParseDestination(d)
		if derr != nil {
			inst.mu.Unlock()
			rep.Reason = derr.Error()
			return
		}
		if dc.Kind == DestKindNotify {
			inst.mu.Unlock()
			rep.Reason = "a derived task cannot inherit notification destination " + d
			return
		}
		if !destinationAllowed(parent.destinations, d) {
			inst.mu.Unlock()
			rep.Reason = "cannot derive destination " + d + ": not in the parent task's grant"
			return
		}
		if !slices.Contains(dests, d) {
			dests = append(dests, d)
		}
	}

	t := inst.newTask(parent.actor, parent.actorInstance, parent.conversation, req.Plan, dests, uint32(calls), 0, parent.test)
	// newTask clamps a budget into the host's range; a child's is the
	// ancestors' minimum remainder at most.
	t.callsBudget = calls
	t.parent = parent
	t.label = inst.effectiveLabel(parent)
	t.windows = req.Windows
	t.launchAllow = launchAllow
	if req.Ceiling != nil {
		c := ceilingOfWire(*req.Ceiling).normal()
		t.lowered = &c
	}
	if req.DurationMs > 0 {
		const maxDurationMs = int64(math.MaxInt64 / int64(time.Millisecond))
		ms := min(req.DurationMs, maxDurationMs)
		t.deadlineCap = time.Now().Add(time.Duration(ms) * time.Millisecond)
	}
	t.followParent()
	// Check requested destinations against the child's effective ceiling.
	for _, d := range t.destinations {
		if why := t.ceiling.refuseDestination(d); why != "" {
			inst.mu.Unlock()
			rep.Reason = why
			return
		}
	}
	t.entries = derivedEntries
	parent.children = append(parent.children, t)
	inst.tasks[t.handle] = t
	for k := range t.entries {
		inst.startTurnAt(t, k)
		// One attachment per task and window, as a grant makes one: the
		// child's end or detach gives back exactly its own. Attached under
		// mu, so the task's end cannot give the attachment back before it
		// is made.
		inst.attach(k)
	}
	why := "derived from task " + parent.id + " for a sub-run; it only narrows the parent's grant"
	if t.windows {
		why += ", and opens windows within the parent's launches"
	}
	inst.grantEvent(trail.GrantEventApproved, "host", why, t, nil)
	rep.Ok, rep.Task, rep.Handle = true, t.id, t.handle
	inst.mu.Unlock()
	return
}

// endedNow is why the task takes no more calls: its own end, or any
// ancestor's end. Empty while it lives. The caller holds mu.
func (inst *task) endedNow() (why string) {
	if inst.revoked != "" {
		return inst.revoked
	}
	for p := inst.parent; p != nil; p = p.parent {
		if p.revoked != "" {
			return "its parent task ended: " + p.revoked
		}
	}
	return ""
}

// syncCeiling recomputes inst.ceiling as the meet of its parent's effective
// ceiling (when derived), its personCeiling (when root), and its monotonic
// moderator/derivation floor (inst.lowered), and caps inst.deadline against
// every ancestor's deadline and inst.deadlineCap. The caller holds mu.
func (inst *task) syncCeiling() {
	var eff *Ceiling
	if inst.parent != nil {
		inst.parent.syncCeiling()
		inst.deadline = inst.parent.deadline
		if !inst.deadlineCap.IsZero() && (inst.deadline.IsZero() || inst.deadlineCap.Before(inst.deadline)) {
			inst.deadline = inst.deadlineCap
		}
		if inst.parent.ceiling != nil {
			c := *inst.parent.ceiling
			eff = &c
		}
	} else if inst.personCeiling != nil {
		c := *inst.personCeiling
		eff = &c
	}
	if inst.lowered != nil {
		if eff == nil {
			c := *inst.lowered
			eff = &c
		} else {
			c := lowerOf(*eff, *inst.lowered)
			eff = &c
		}
	}
	inst.ceiling = eff
}

// followParent takes the parent's ceiling and deadline as they stand: the
// person may move either while the child lives, and a child never has more
// than its parent. A lowering made on the task itself (a moderator's,
// ADR-0300 §SD8, or a derivation mask) stays on top of the ceiling. The caller
// holds mu.
func (inst *task) followParent() {
	inst.syncCeiling()
}

// derivedLaunchDestinations are the destinations a window of id brings a
// derived task: those the app declares for a launch, of those the parent
// holds, permitted by the child's effective ceiling. The caller holds mu.
func (inst *Service) derivedLaunchDestinations(t *task, id app.AppIdT) {
	m, ok := inst.cfg.Registry.LookupManifest(id)
	if !ok || m.LaunchDestinations == nil {
		return
	}
	t.syncCeiling()
	for _, d := range m.LaunchDestinations() {
		if strings.HasPrefix(d, NotifyDestinationPrefix) {
			// A derived task is no listener (see derive).
			continue
		}
		if _, err := ParseDestination(d); err != nil {
			continue
		}
		if t.ceiling.refuseDestination(d) != "" {
			continue
		}
		if d != "" && destinationAllowed(t.parent.destinations, d) && !containsString(t.destinations, d) {
			t.destinations = append(t.destinations, d)
		}
	}
}

// ancestorHolds reports whether every ancestor above the task that launched
// instance still holds instance in its entries. The caller holds mu.
func ancestorHolds(t *task, instance uint64) bool {
	for cur := t; cur.parent != nil; cur = cur.parent {
		if cur.launched[instance] {
			return true
		}
		if cur.parent.entries[instance] == nil {
			return false
		}
	}
	return true
}

// derivedCallOutcome is what a derived task's call may do, within its
// ancestors' budgets. On an instance the parent's grant holds: a query whose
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
	case !own && !ancestorHolds(t, e.instance):
		// The child's entries are those its ancestors held when it was
		// derived; one an ancestor has lost since is the child's no more.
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
	for p := t.parent; p != nil; p = p.parent {
		if p.callsBudget-p.callsUsed <= 0 {
			return refuse("the parent task's call budget is spent")
		}
	}
	switch {
	case out.Phase == opwire.PhaseInputRequired:
		return refuse("a sub-run cannot ask the person: " + out.Reason)
	case out.Phase == opwire.PhaseProposed:
		return refuse("a sub-run cannot wait for the person to accept a change: " + out.Reason)
	}
	return out, need
}
