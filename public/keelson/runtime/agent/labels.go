package agent

import (
	"encoding/json/v2"
	"slices"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
)

// Labels and taint (ADR-0269 §SD7, ADR-0438 §SD4). A task and its conversation
// carry one unified dual-lattice agentrun.Label (confidentiality Tier +
// integrity Level + provenance marks). Joining untrusted or elevated content on
// a derived task propagates monotonically up every ancestor and onto the
// conversation; tainted(t) is simply effectiveLabel(t).Level >= LevelExternal.

// modelLocal reports whether the coordinator's model endpoint is local, so
// confined content may reach it (ADR-0254 §SD3).
func (inst *Service) modelLocal() (local bool) {
	if inst.cfg.ModelLocal != nil {
		local = inst.cfg.ModelLocal()
	}
	return
}

func conversationKeyOf(actor app.AppIdT, actorInstance uint64, conversation string) (k string) {
	return string(actor) + "|" + strconv.FormatUint(actorInstance, 10) + "|" + conversation
}

func conversationKey(t *task) (k string) {
	return conversationKeyOf(t.actor, t.actorInstance, t.conversation)
}

func clampTier(raw uint8) uint8 {
	if raw > uint8(agentrun.TierRed) {
		return uint8(agentrun.TierRed)
	}
	return raw
}

// joinLabel joins l monotonically onto t, every ancestor of t, and t's
// conversation label.
func (inst *Service) joinLabel(t *task, l agentrun.Label) {
	inst.mu.Lock()
	inst.joinLabelLocked(t, l)
	inst.mu.Unlock()
}

// joinLabelLocked joins l onto t, every ancestor of t, and t's conversation.
// When t.conversation is empty, only the integrity axis (taint) shares across
// the empty-conversation slot so unrelated anonymous test tasks do not share
// confidentiality tiers. The caller holds mu.
func (inst *Service) joinLabelLocked(t *task, l agentrun.Label) {
	if t == nil {
		return
	}
	for cur := t; cur != nil; cur = cur.parent {
		cur.label = cur.label.Join(l)
	}
	ck := conversationKey(t)
	if t.conversation != "" {
		inst.convLabels[ck] = inst.convLabels[ck].Join(l)
	} else if l.Level > 0 {
		cur := inst.convLabels[ck]
		cur.Level = max(cur.Level, l.Level)
		inst.convLabels[ck] = cur
	}
}

// effectiveLabel returns the monotonically joined dual-lattice label in force
// for t (joining t's label, every ancestor's label, and t's conversation
// label). The caller holds mu.
func (inst *Service) effectiveLabel(t *task) (l agentrun.Label) {
	if t == nil {
		return
	}
	l = t.label
	for p := t.parent; p != nil; p = p.parent {
		l = l.Join(p.label)
	}
	l = l.Join(inst.convLabels[conversationKey(t)])
	return
}

// TaskLabel returns the current effective dual-lattice label of taskId.
func (inst *Service) TaskLabel(taskId string) (label agentrun.Label, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, t := range inst.tasks {
		if t.id == taskId {
			return inst.effectiveLabel(t), true
		}
	}
	return label, false
}

// taint marks t, every ancestor, and t's conversation as having read untrusted
// content (LevelExternal).
func (inst *Service) taint(t *task) {
	inst.joinLabel(t, agentrun.Label{Level: agentrun.LevelExternal})
}

// tainted reports whether t's effective dual-lattice label has reached
// LevelExternal or above. The caller holds mu.
func (inst *Service) tainted(t *task) (tainted bool) {
	return inst.effectiveLabel(t).Level >= agentrun.LevelExternal
}

// requestTainted reports whether request r belongs to a tainted task or an
// already-tainted conversation (even before r.task is allocated on a fresh
// grant request). The caller holds mu.
func (inst *Service) requestTainted(r *request) bool {
	if r == nil {
		return false
	}
	if r.task != nil && inst.tainted(r.task) {
		return true
	}
	conv := r.conversation
	if conv == "" && r.task != nil {
		conv = r.task.conversation
	}
	return inst.convLabels[conversationKeyOf(r.actor, r.actorInstance, conv)].Level >= agentrun.LevelExternal
}

// refsUntrusted reports whether any ref passed in req.Args for spec.Refs
// carries untrusted content. Used under mu during check() so passing an unread
// untrusted ref into a consequential operation still triggers Law L15.
func refsUntrusted(t *task, spec app.OperationSpec, rawArgs string) bool {
	if t == nil || len(spec.Refs) == 0 || rawArgs == "" {
		return false
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return false
	}
	for _, field := range spec.Refs {
		raw, present := args[field]
		if !present || raw == nil {
			continue
		}
		name, ok := raw.(string)
		if !ok {
			continue
		}
		if ref := t.refs[name]; ref != nil && ref.untrusted {
			return true
		}
	}
	return false
}

// resolveRefs checks the arguments an operation declares as references and
// resolves each to the result it names, for the app; the model never sees
// what they hold. A reference must name a result of this task, and a
// confined one does not cross to another window: its locality is not
// proven (ADR-0145 §SD5). Every resolved reference's label (untrusted level
// and confidentiality tier) is joined onto t before the call is stamped.
func (inst *Service) resolveRefs(t *task, spec app.OperationSpec, req wireCall) (data map[string][]byte, why string) {
	if len(spec.Refs) == 0 {
		return
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(req.Args), &args); err != nil {
		why = "the arguments are not a JSON object"
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	data = make(map[string][]byte, len(spec.Refs))
	for _, field := range spec.Refs {
		raw, present := args[field]
		if !present || raw == nil {
			continue
		}
		name, isString := raw.(string)
		ref := t.refs[name]
		switch {
		case !isString || ref == nil:
			why = "the reference " + field + " names no result of this task"
			return
		case ref.confined && ref.instance != req.Instance:
			why = "the reference " + field + " holds confined content, which does not cross to another window"
			return
		}
		var refLabel agentrun.Label
		if ref.untrusted {
			refLabel.Level = agentrun.LevelExternal
		}
		if ref.tier > 0 {
			refLabel.Tier = ref.tier
		}
		if refLabel.Level > 0 || refLabel.Tier > 0 {
			inst.joinLabelLocked(t, refLabel)
		}
		data[field] = ref.data
	}
	return
}

// onBehalfOf is the context stamped on a routed call (ADR-0269 §SD6),
// with the run's tier raised to at least the task's effective dual-lattice
// label tier (ADR-0312 §SD4, ADR-0438 §SD4).
func (inst *Service) onBehalfOf(t *task, e *entry, rec *callRec) (obo *app.OnBehalfOf) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	tier := max(clampTier(rec.tier), uint8(inst.effectiveLabel(t).Tier))
	obo = &app.OnBehalfOf{Task: t.id, Epoch: t.epoch, Call: rec.callId, Principal: "person",
		Act: []string{"person", string(t.actor) + "#" + strconv.FormatUint(t.actorInstance, 10),
			string(e.app) + "#" + strconv.FormatUint(e.instance, 10)},
		Destinations: slices.Clone(t.destinations), Tier: tier, Run: rec.run}
	return
}

func taskExpired(t *task, now time.Time) bool {
	return !t.deadline.IsZero() && now.After(t.deadline)
}

// AllowDestination answers a host service that reaches outside: the task
// must be live at this epoch and its grant must list the destination
// (ADR-0269 §SD6).
func (inst *Service) AllowDestination(taskId string, epoch uint64, destination string) (ok bool, reason string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	var t *task
	for _, cand := range inst.tasks {
		if cand.id == taskId {
			t = cand
		}
	}
	if t != nil {
		t.followParent()
	}
	switch {
	case t == nil:
		reason = "no task by that id"
	case t.endedNow() != "":
		reason = "the task ended: " + t.endedNow()
	case taskExpired(t, time.Now()):
		reason = reasonDeadline
	case t.epoch != epoch:
		reason = "the task's epoch moved; the work belongs to a stopped turn"
	case t.ceiling.refuseDestination(destination) != "":
		reason = t.ceiling.refuseDestination(destination)
	case !destinationAllowed(t.destinations, destination):
		reason = "the task's grant does not list " + destination
	default:
		ok = true
	}
	return
}

// destinationAllowed reports whether any parsed destination in granted covers target.
func destinationAllowed(granted []string, target string) bool {
	for _, d := range granted {
		if dc, err := ParseDestination(d); err == nil && dc.Matches(target) {
			return true
		}
	}
	return false
}

var _ app.DelegationI = (*Service)(nil)

// TaskLive reports whether a task is known and has not ended, at any
// epoch: a host service that keeps state for a task until it ends asks it
// to let that state go.
func (inst *Service) TaskLive(taskId string) (live bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	now := time.Now()
	for _, t := range inst.tasks {
		if t.id == taskId {
			t.followParent()
			return t.endedNow() == "" && !taskExpired(t, now)
		}
	}
	return false
}

// CallContext answers a host service that records agent-caused work
// (ADR-0288 §SD5): the task must be live at this epoch, and the
// call must be one the dispatcher sent to the sender's app and window,
// in flight or answered. The answer is the dispatcher's record of the call, so a
// sender cannot attach its work to a turn or a call that did not cause it.
func (inst *Service) CallContext(taskId string, epoch uint64, callId string, sender app.AppIdT, senderInstance uint64) (cc app.CallContext, ok bool, reason string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	var t *task
	for _, cand := range inst.tasks {
		if cand.id == taskId {
			t = cand
		}
	}
	if t != nil {
		t.followParent()
	}
	switch {
	case t == nil:
		reason = "no task by that id"
		return
	case t.endedNow() != "":
		reason = "the task ended: " + t.endedNow()
		return
	case taskExpired(t, time.Now()):
		reason = reasonDeadline
		return
	case t.epoch != epoch:
		reason = "the task's epoch moved; the work belongs to a stopped turn"
		return
	}
	var rec *callRec
	for _, r := range t.keys {
		if r.callId == callId {
			rec = r
			break
		}
	}
	switch {
	case callId == "" || rec == nil:
		reason = "the task has no call by that id"
		return
	case !rec.sent:
		// Refused before sending, or turned back into a proposal. A call
		// in flight is sent: a handler that publishes before it replies is
		// attested.
		reason = "the call did not reach a window"
		return
	case rec.app != sender || rec.instance != senderInstance:
		reason = "the call was routed to another window"
		return
	}
	conversation := t.conversation
	if conversation == "" {
		conversation = rec.conversation
	}
	eff := inst.effectiveLabel(t)
	tier := max(clampTier(rec.tier), uint8(eff.Tier))
	cc = app.CallContext{Task: t.id, Epoch: t.epoch, Call: rec.callId, Conversation: conversation, Turn: rec.turn,
		App: rec.app, Instance: rec.instance, Operation: rec.spec.Name, Tier: tier, Level: uint8(eff.Level), Run: rec.run, InFlight: rec.outcome.Phase == opwire.PhaseUnspecified}
	if rec.cause.Has {
		cc.ModelCall = rec.cause.Val.ModelCall
		cc.ToolIndex = rec.cause.Val.ToolIndex
		if rec.cause.Val.ToolCall.Has {
			cc.ToolCall = rec.cause.Val.ToolCall.Val
		}
	}
	return cc, true, ""
}

var _ app.CallContextI = (*Service)(nil)
