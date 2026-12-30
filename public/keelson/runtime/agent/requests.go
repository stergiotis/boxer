package agent

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/instanceclosed"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// The person's side of a grant (ADR-0269 §SD5, §SD6): a coordinator's
// request waits until the person decides in host chrome, and a call outside
// the grant waits as a widening.

// CoordinatorsEnv names the apps the person registered as coordinators: the
// only apps whose grant requests reach the person (ADR-0269 §SD6). A manifest
// capability for runtime.agent is necessary and not sufficient.
var CoordinatorsEnv = env.NewString(env.Spec{
	Name:        "BOXER_AGENT_COORDINATORS",
	Description: "comma-separated app ids or subject aliases allowed to ask the person for an agent task grant (ADR-0269), e.g. chat,agentconsole; empty allows none",
	Category:    env.CategorySystem,
})

// CoordinatorsWhereEnv selects coordinators by a predicate over keelson.apps
// (ADR-0364), beside the names CoordinatorsEnv lists. The host
// evaluates it once at boot, in the shape of the launch limit (ADR-0272). It
// is spliced into a statement, so it carries the trust of any other variable
// the process reads.
var CoordinatorsWhereEnv = env.NewString(env.Spec{
	Name:        "BOXER_AGENT_COORDINATORS_WHERE",
	Description: "ClickHouse boolean expression over keelson.apps columns; the launchable apps it selects at boot may ask the person for an agent task grant, beside those BOXER_AGENT_COORDINATORS names (ADR-0364, proposed), e.g. kind = 'chatlet'. Unset selects none; set and not evaluable, the host does not boot",
	Category:    env.CategorySystem,
})

// ParseCoordinators splits CoordinatorsEnv's value.
func ParseCoordinators(s string) (names []string) {
	for _, n := range strings.Split(s, ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	return
}

type reqStateE uint8

const (
	reqStatePending reqStateE = iota
	reqStateApproved
	reqStateRejected
	reqStateExpired
)

func (inst reqStateE) String() (s string) {
	switch inst {
	case reqStatePending:
		s = "pending"
	case reqStateApproved:
		s = "approved"
	case reqStateRejected:
		s = "rejected"
	default:
		s = "expired"
	}
	return
}

// need names what a held call is missing.
type needE uint8

const (
	needInstance needE = iota + 1
	needOperation
	needMode
	needBudget
	// needDeadline is a call to a task whose deadline passed.
	needDeadline
)

// held is a call waiting on a widening.
type held struct {
	rec  *callRec
	req  wireCall
	need needE
	mode ModeE
	// extra says, for a deadline, how much time approving adds.
	extra string
}

// request is one decision the person owes: a new grant, or the widening of
// a task's grant, asked for by its coordinator or by a call outside it.
type request struct {
	key           string
	actor         app.AppIdT
	actorInstance uint64
	conversation  string
	// task is the task being widened; nil for a new grant.
	task *task
	plan string
	// purpose is the requesting app's own sentence, shown as the app's.
	purpose string
	// rounds is how many more rounds of its turn the coordinator asks for.
	rounds       uint32
	wanted       map[uint64]ModeE
	wantedOps    map[uint64][]string
	destinations []string
	calls        uint32
	deadline     time.Duration
	held         *held
	launches     []wireLaunchEntry
	created      time.Time
	state        reqStateE
	why          string
	// The person's choices, edited in the dialog on the render goroutine.
	// shareFlag holds the checkbox bindings, which need stable pointers.
	share     map[uint64]bool
	shareFlag map[uint64]*bool
	mode      map[uint64]ModeE
	// ceiling is the ceiling the request brought, nil when none.
	ceiling *Ceiling
	// desktop is the desktop mode asked for, ModeUnspecified when none;
	// desktopShare the person's choice, desktopFlag its checkbox binding.
	desktop      ModeE
	desktopShare bool
	desktopFlag  *bool
	// callsFlag is the budget slider's binding, set on the dialog's first
	// frame from what the coordinator asked for.
	callsFlag *float64
	// asked is the turn and the model call that asked for the request, as
	// the coordinator states them; its grant events carry them.
	asked wireCause
	// cardWindows are the windows its card offered when it opened
	// (ADR-0324 §SD2); nil until then.
	cardWindows []windowRow
}

func (inst *Service) isCoordinator(id app.AppIdT) (ok bool) {
	for _, n := range inst.cfg.Coordinators {
		if n == string(id) || n == app.AliasOf(id) {
			return true
		}
	}
	return
}

// requestGrant answers runtime.agent.request: a test grant at once where
// those are on, otherwise a pending request the person decides. Every
// refusal is a row of the actions file.
func (inst *Service) requestGrant(msg *app.Msg) (rep wireGrantReply) {
	rep.V = wireVersion
	var req wireGrantRequest
	defer func() {
		if !rep.Ok {
			inst.recordGrantRefusal(msg, req, rep.Reason)
		}
	}()
	req, err := decode[wireGrantRequest](msg.Payload)
	if err != nil {
		rep.Reason = err.Error()
		return
	}
	if why := unmatchableConsents(req.Destinations); why != "" {
		// A consent no call can ever meet would be granted and then cover
		// nothing; refused here with the reason, so the request is redone.
		rep.Reason = why
		inst.grantEvent(trail.GrantEventRefused, "host", why, nil, asked(msg, req))
		return
	}
	if len(req.Launches) > 0 {
		var reason string
		if req.Launches, reason = inst.resolveLaunches(req.Launches); reason != "" {
			rep.Reason = reason
			inst.grantEvent(trail.GrantEventRefused, "host", reason, nil, asked(msg, req))
			return
		}
	}
	var ceiling *Ceiling
	if req.Ceiling != nil {
		c := ceilingOfWire(*req.Ceiling).normal()
		ceiling = &c
	}
	if req.Handle == "" {
		req.Destinations = inst.withLaunchDestinations(req.Destinations, req.Launches, ceiling)
	}
	if why := overCeiling(ceiling, req); why != "" {
		// Above what the person's settings allow: refused here, so the
		// person is never asked for it (ADR-0280).
		rep.Reason = why
		inst.grantEvent(trail.GrantEventRefused, "host", why, nil, asked(msg, req))
		return
	}
	if inst.cfg.TestGrants && req.Handle == "" {
		return inst.testGrant(msg, req)
	}
	var t *task
	if req.Handle != "" {
		inst.mu.Lock()
		var out opwire.Outcome
		var ok bool
		// A widening of a task past its deadline is how it gets more time.
		t, out, ok, _ = inst.resolveLate(req.Handle, msg, true)
		inst.mu.Unlock()
		if !ok {
			rep.Reason = out.Reason
			return
		}
		inst.mu.Lock()
		t.syncCeiling()
		eff := t.ceiling
		if ceiling != nil {
			c := ceiling.normal()
			if t.lowered != nil {
				c = lowerOf(c, *t.lowered)
			}
			eff = &c
		}
		req.Destinations = inst.withLaunchDestinations(req.Destinations, req.Launches, eff)
		why := overCeiling(eff, req)
		inst.mu.Unlock()
		if why != "" {
			rep.Reason = why
			inst.grantEvent(trail.GrantEventRefused, "host", why, nil, asked(msg, req))
			return
		}
	} else if !inst.isCoordinator(msg.Sender) {
		rep.Reason = "this app is not registered as a coordinator (BOXER_AGENT_COORDINATORS)"
		inst.grantEvent(trail.GrantEventRefused, "host", rep.Reason, nil, asked(msg, req))
		return
	}
	r := &request{key: "req-" + randomHex(8), actor: msg.Sender, actorInstance: msg.SenderInstance, conversation: req.Conversation, task: t,
		plan: req.Plan, purpose: req.Purpose, wanted: make(map[uint64]ModeE), wantedOps: make(map[uint64][]string),
		destinations: req.Destinations, calls: req.Calls, deadline: time.Duration(req.DeadlineSecs) * time.Second,
		rounds: req.Rounds, launches: req.Launches, ceiling: ceiling,
		created: time.Now(), share: make(map[uint64]bool), shareFlag: make(map[uint64]*bool), mode: make(map[uint64]ModeE),
		desktop: ParseMode(req.Desktop), asked: req.wireCause}
	r.desktopShare = r.desktop != ModeUnspecified
	for _, e := range req.Entries {
		m := ParseMode(e.Mode)
		if m == ModeUnspecified {
			m = ModeObserve
		}
		r.wanted[e.Instance], r.wantedOps[e.Instance] = m, e.Operations
		r.share[e.Instance], r.mode[e.Instance] = true, m
	}
	inst.mu.Lock()
	inst.grantEvent(trail.GrantEventRequested, "coordinator", "", nil, r)
	inst.mu.Unlock()
	if inst.cfg.TestGrants {
		// A widening under test grants: the test grant stands in for the
		// person here too, since nobody answers the dialog (ADR-0269 §SD6).
		return inst.testWiden(r)
	}
	inst.mu.Lock()
	if r.task != nil {
		r.task.syncCeiling()
		if ended := r.task.endedNow(); ended != "" {
			rep.Reason = reasonTaskEnded + ": " + ended
			inst.grantEvent(trail.GrantEventRefused, "host", rep.Reason, r.task, r)
			inst.mu.Unlock()
			return
		}
		if why := overCeiling(r.task.ceiling, req); why != "" {
			rep.Reason = why
			inst.grantEvent(trail.GrantEventRefused, "host", why, r.task, r)
			inst.mu.Unlock()
			return
		}
	}
	if !inst.autoDecides(r) {
		// What reaches the person counts against the flood limit (ADR-0324
		// §SD6); what unattended mode decides does not.
		conv := r.conversation
		if conv == "" && t != nil {
			conv = t.conversation
		}
		if ok, why := inst.admit(r.actor, r.actorInstance, conv); !ok {
			rep.Reason = why
			inst.grantEvent(trail.GrantEventRefused, "host", why, nil, r)
			inst.mu.Unlock()
			return
		}
	}
	inst.requests[r.key] = r
	inst.requestOrder = append(inst.requestOrder, r.key)
	var route *held
	if inst.autoDecides(r) {
		// Unattended (ADR-0298): the host approves in the person's place;
		// the coordinator's status poll finds the request approved.
		route = inst.autoApprove(r)
	}
	rep.Ok, rep.Key, rep.Phase = true, r.key, r.state.String()
	if r.state == reqStateApproved && r.task != nil {
		// Decided in the person's place: the coordinator has its grant,
		// and its terms, without polling for it.
		rep.Task, rep.Handle, rep.Unattended, rep.Terms = r.task.id, r.task.handle, true, termsOf(r.task)
	}
	inst.mu.Unlock()
	if route != nil {
		inst.routeHeld(route)
	}
	return
}

// requestStatus answers status on a request key; only the requesting
// instance may ask. The caller holds mu.
func (inst *Service) requestStatus(key string, msg *app.Msg) (w wireOutcome) {
	r := inst.requests[key]
	if r == nil || r.actor != msg.Sender || r.actorInstance != msg.SenderInstance {
		w = wireOutcome{Phase: opwire.PhaseRefused.String(), Reason: "no request by that key from this instance"}
		return
	}
	inst.expireRequest(r)
	w = wireOutcome{Phase: r.state.String(), Reason: r.why}
	if r.state == reqStateApproved {
		t := r.task
		if t != nil {
			w.Task, w.Handle, w.Terms = t.id, t.handle, termsOf(t)
		}
	}
	return
}

// unpinCoordinator lets t's coordinator window go once no other task of it
// runs. The caller holds mu.
func (inst *Service) unpinCoordinator(t *task) {
	p, ok := inst.cfg.Host.(tilePinnerI)
	if !ok || t.actorInstance == 0 {
		return
	}
	for _, other := range inst.tasks {
		if other != t && other.actorInstance == t.actorInstance && other.revoked == "" {
			return
		}
	}
	p.OpsPinTiled(t.actorInstance, false)
}

// termsOf is t's bounds for the answer to its grant. The caller holds mu.
func termsOf(t *task) (w *wireGrantTerms) {
	if t == nil {
		return nil
	}
	w = &wireGrantTerms{Calls: int32(max(t.callsBudget, 0)), CallsUsed: int32(t.callsUsed), Destinations: slices.Clone(t.destinations)}
	if !t.deadline.IsZero() {
		w.DeadlineMs = t.deadline.UnixMilli()
	}
	return
}

// expireRequest ends a request the person left too long. The caller holds
// mu.
func (inst *Service) expireRequest(r *request) {
	if r.state != reqStatePending || time.Since(r.created) < inst.requestTimeout() {
		return
	}
	r.state, r.why = reqStateExpired, "the person did not decide in time"
	inst.grantEvent(trail.GrantEventRefused, "host", r.why, nil, r)
	if r.held != nil {
		r.held.rec.outcome = phaseOutcome(opwire.PhaseExpired, r.why)
	}
}

// holdForWidening turns a call outside the grant into a widening the
// person decides; the call stays input_required until then. route is the
// held call when the host approved it in the person's place, for the caller
// to route after releasing mu. refused is the flood limit's refusal (ADR-0324
// §SD6), the call's outcome instead of a hold. The caller holds mu.
func (inst *Service) holdForWidening(t *task, rec *callRec, req wireCall, need needE, mode ModeE) (route *held, refused string) {
	r := &request{key: "req-" + randomHex(8), actor: t.actor, actorInstance: t.actorInstance, task: t,
		plan: req.Reason, wanted: map[uint64]ModeE{req.Instance: mode}, wantedOps: map[uint64][]string{},
		created: time.Now(), share: map[uint64]bool{req.Instance: true}, shareFlag: make(map[uint64]*bool),
		mode:  map[uint64]ModeE{req.Instance: mode},
		held:  &held{rec: rec, req: req, need: need, mode: mode, extra: inst.deadline().String()},
		asked: wireCause{Turn: req.Turn, ModelCall: req.ModelCall, ToolCall: req.ToolCall, ToolIndex: req.ToolIndex}}
	if need == needOperation {
		r.wantedOps[req.Instance] = []string{req.Operation}
	}
	if !inst.autoDecides(r) {
		if ok, why := inst.admit(t.actor, t.actorInstance, t.conversation); !ok {
			inst.grantEvent(trail.GrantEventRefused, "host", why, nil, r)
			return nil, why
		}
	}
	rec.heldBy = r
	inst.grantEvent(trail.GrantEventRequested, "coordinator", "a call outside the grant: "+req.Operation, nil, r)
	inst.requests[r.key] = r
	inst.requestOrder = append(inst.requestOrder, r.key)
	if inst.autoDecides(r) {
		// Unattended (ADR-0298): approved in the person's place. The
		// caller routes the call once it has answered it as held.
		route = inst.autoApprove(r)
	}
	return
}

// pending lists the undecided requests, oldest first, expiring stale ones.
// The caller holds mu.
func (inst *Service) pending() (out []*request) {
	for _, k := range inst.requestOrder {
		r := inst.requests[k]
		inst.expireRequest(r)
		if r.state == reqStatePending {
			out = append(out, r)
		}
	}
	return
}

// testWiden approves a widening of a test task in place.
func (inst *Service) testWiden(r *request) (rep wireGrantReply) {
	rep.V = wireVersion
	for _, m := range r.mode {
		if m != ModeObserve && m != ModeAct {
			rep.Reason = "a test grant takes observe or act; suggest needs the person's proposal surface"
			return
		}
	}
	inst.mu.Lock()
	route := inst.approve(r)
	if r.state != reqStateApproved || r.task == nil {
		why := r.why
		if why == "" {
			why = "widening could not be approved"
		}
		inst.mu.Unlock()
		rep.Reason = why
		return
	}
	t := r.task
	terms := termsOf(t)
	inst.mu.Unlock()
	if route != nil {
		inst.routeHeld(route)
	}
	rep.Ok, rep.Task, rep.Handle, rep.Phase, rep.Terms = true, t.id, t.handle, reqStateApproved.String(), terms
	return
}

// approve applies the person's decision. The caller holds mu; a held call
// is routed after it is released.
func (inst *Service) approve(r *request) (route *held) {
	return inst.approveAs(r, inst.decider(), "")
}

// approveAs is approve with who decided and why, as the grant event
// records them. The caller holds mu.
func (inst *Service) approveAs(r *request, decidedBy string, reason string) (route *held) {
	if r.state != reqStatePending {
		return
	}
	if r.task != nil {
		r.task.syncCeiling()
		if ended := r.task.endedNow(); ended != "" {
			r.state, r.why = reqStateExpired, "the task ended"
			return
		}
		effCeiling := r.task.ceiling
		if r.ceiling != nil {
			c := r.ceiling.normal()
			if r.task.lowered != nil {
				c = lowerOf(c, *r.task.lowered)
			}
			effCeiling = &c
		}
		if why := requestOverCeiling(effCeiling, r); why != "" {
			r.state, r.why = reqStateExpired, why
			return
		}
	}
	event := trail.GrantEventWidened
	if r.task == nil {
		t := inst.newTask(r.actor, r.actorInstance, r.conversation, r.plan, r.destinations, r.calls, r.deadline, false)
		r.task = t
		inst.tasks[t.handle] = t
		event = trail.GrantEventApproved
		if r.ceiling != nil {
			c := r.ceiling.normal()
			t.personCeiling = &c
			t.syncCeiling()
		}
	} else if r.ceiling != nil {
		inst.setCeiling(r.task, *r.ceiling)
	}
	t := r.task
	// A widening's destinations join the task's.
	for _, d := range r.destinations {
		if !slices.Contains(t.destinations, d) {
			t.destinations = append(t.destinations, d)
		}
	}
	for k, share := range r.share {
		if !share {
			continue
		}
		m := r.mode[k]
		e := t.entries[k]
		if e == nil {
			info, open := inst.openInstance(k)
			if !open {
				continue
			}
			e = &entry{instance: k, app: info.App, alias: info.Alias, mode: m, ops: slices.Clone(r.wantedOps[k])}
			t.entries[k] = e
			inst.startTurnAt(t, k)
			inst.attach(k)
		} else {
			if m > e.mode {
				e.mode = m
			}
			if ops := r.wantedOps[k]; len(e.ops) > 0 {
				if r.held == nil && len(ops) == 0 && r.wanted[k] != ModeUnspecified {
					// Widening explicitly asks for all operations on this instance.
					e.ops = nil
				} else {
					for _, op := range ops {
						if !slices.Contains(e.ops, op) {
							e.ops = append(e.ops, op)
						}
					}
				}
			}
		}
	}
	if time.Now().After(t.deadline) || (r.held != nil && r.held.need == needDeadline) {
		t.deadline = time.Now().Add(inst.deadline())
	}
	if r.held != nil && r.held.need == needBudget {
		t.callsBudget += DefaultCallBudget / 4
	}
	inst.addLaunches(t, r.launches)
	if r.desktopShare && r.desktop > t.desktop {
		t.desktop = r.desktop
	}
	r.state = reqStateApproved
	inst.grantEvent(event, decidedBy, reason, t, r)
	route = r.held
	return
}

// reject applies the person's refusal. The caller holds mu.
func (inst *Service) reject(r *request) {
	if r.state != reqStatePending {
		return
	}
	r.state, r.why = reqStateRejected, "the person declined"
	inst.grantEvent(trail.GrantEventRefused, "person", r.why, nil, r)
	if r.held != nil {
		r.held.rec.outcome = phaseOutcome(opwire.PhaseRejected, "the person declined the widening")
		r.held.rec.heldBy = nil
	}
}

// withdraw ends the widening a held call waits on, at its coordinator's
// cancel: the dialog closes and the call ends cancelled, so a person who
// comes back later cannot approve a call nobody waits for. The caller
// holds mu.
func (inst *Service) withdraw(rec *callRec) {
	r := rec.heldBy
	if r == nil || r.state != reqStatePending {
		return
	}
	r.state, r.why = reqStateExpired, "withdrawn by the coordinator"
	inst.grantEvent(trail.GrantEventRefused, "coordinator", r.why, nil, r)
	rec.outcome = phaseOutcome(opwire.PhaseCancelled, "withdrawn by cancel")
	rec.heldBy = nil
}

// routeHeld re-runs a call whose widening the person approved, off the
// render goroutine.
func (inst *Service) routeHeld(h *held) {
	go func() {
		inst.mu.Lock()
		h.rec.heldBy = nil
		t := inst.taskOf(h.rec)
		if t == nil {
			inst.mu.Unlock()
			return
		}
		t.followParent()
		if ended := t.endedNow(); ended != "" {
			out := phaseOutcome(opwire.PhaseDenied, reasonTaskEnded+": "+ended)
			h.rec.outcome = out
			inst.mu.Unlock()
			inst.record(t, h.rec, "dispatch", out)
			return
		}
		out, spec, e, need, mode, consent := inst.check(t, h.req)
		h.rec.spec, h.rec.consent = spec, consent
		if time.Now().After(t.deadline) {
			// The deadline passed between the approval and this re-check:
			// the call waits for more time, as it would in call.
			out, need, mode = pastDeadline(t, e, out, need, mode)
		}
		// Unattended (ADR-0298): accepted on arrival, as in call.
		out, _ = inst.acceptOnArrival(t, h.rec, out)
		if out.Phase == opwire.PhaseProposed {
			if _, aerr := encodeArgs(spec, h.req.Args); aerr != nil {
				out = phaseOutcome(opwire.PhaseRefused, aerr.Error())
			} else {
				t.callsUsed++
				h.rec.req, h.rec.entry = h.req, e
				h.rec.proposal = &proposal{confirm: spec.Effect == app.OperationEffectConsequential && consent == "",
					expects: inst.expectsFor(t, h.req, spec)}
				if why := inst.admitProposal(t, h.rec); why != "" {
					t.callsUsed--
					out = phaseOutcome(opwire.PhaseRefused, why)
				}
			}
		}
		var again *held
		if out.Phase == opwire.PhaseInputRequired && need != 0 && !t.test {
			// The widening let the call further, and it needs another — a
			// spent budget, say: the person is asked for that one too,
			// rather than the call ending on a question nobody saw.
			var refused string
			if again, refused = inst.holdForWidening(t, h.rec, h.req, need, mode); refused != "" {
				out = phaseOutcome(opwire.PhaseRefused, refused)
			}
		}
		if out.Phase != opwire.PhaseUnspecified {
			h.rec.outcome = out
			inst.mu.Unlock()
			inst.record(t, h.rec, "dispatch", out)
			if again != nil {
				inst.routeHeld(again)
			}
			return
		}
		t.callsUsed++
		inst.mu.Unlock()
		if spec.Effect != app.OperationEffectNone {
			// A change the person can see, paced as in call: an approval
			// in the person's place takes no time of its own.
			inst.pace(t)
		}
		inst.route(inst.ctx, t, h.rec, h.req, spec, e)
	}()
}

// taskOf finds the task a call belongs to. The caller holds mu.
func (inst *Service) taskOf(rec *callRec) (t *task) {
	for _, cand := range inst.tasks {
		if cand.keys[rec.key] == rec {
			return cand
		}
	}
	return
}

func (inst *Service) openInstance(key uint64) (info opwire.InstanceInfo, ok bool) {
	if inst.cfg.Host == nil {
		return
	}
	for _, i := range inst.cfg.Host.OpsInstances() {
		if i.Key == key {
			return i, true
		}
	}
	return
}

func (inst *Service) attach(key uint64) {
	if inst.cfg.Host != nil {
		inst.cfg.Host.OpsAttach(key, true)
	}
}

// holder returns the task other than t that holds key in suggest or act
// mode: one task at a time does (ADR-0269 §SD4). The caller holds mu.
func (inst *Service) holder(key uint64, t *task) (other *task) {
	for _, cand := range inst.tasks {
		if cand == t || cand.endedNow() != "" {
			continue
		}
		if e := cand.entries[key]; e != nil && e.mode >= ModeSuggest {
			return cand
		}
	}
	return
}

// endTask revokes a task: the epoch moves, its queued calls expire, its
// windows detach. Instances are told after mu is released. by is who ended
// it — "person", "coordinator" or "host" — for the grant's record.
func (inst *Service) endTask(t *task, why string, by string) {
	inst.endTaskAsked(t, why, by, wireCause{})
}

type taskEndCleanup struct {
	taskId string
	why    string
	queued map[uint64][]string
	passed map[uint64]bool
}

// endTaskAsked is endTask with the model call that asked for the end, when
// one did. The task and its entire descendant subtree are marked revoked
// atomically under one mu lock acquisition before host notifications run.
func (inst *Service) endTaskAsked(t *task, why string, by string, asked wireCause) {
	inst.mu.Lock()
	var cleanups []taskEndCleanup
	inst.endSubtreeLocked(t, why, by, asked, &cleanups)
	inst.mu.Unlock()
	if inst.cfg.Host == nil {
		return
	}
	for _, cl := range cleanups {
		// The authority the task's marks were drawn under is gone
		// (ADR-0297 §SD8).
		inst.cfg.Host.Marks().Clear(cl.taskId, "")
		for k, ids := range cl.queued {
			if len(ids) > 0 {
				inst.cfg.Host.OpsExpire(k, ids, cl.why)
			}
			// One attachment per task and window (attach); a window passed
			// to the parent keeps the one it was opened with.
			if !cl.passed[k] {
				inst.cfg.Host.OpsAttach(k, false)
			}
		}
	}
}

func (inst *Service) endSubtreeLocked(t *task, why string, by string, asked wireCause, cleanups *[]taskEndCleanup) {
	if t == nil || t.revoked != "" {
		return
	}
	t.revoked = why
	if t.parent != nil {
		inst.joinLabelLocked(t.parent, t.label)
	}
	inst.grantEventAsked(inst.ctx, trail.GrantEventEnded, by, why, t, nil, asked)
	inst.unpinCoordinator(t)
	// The task's captures go with it: each sealed artifact's key is dropped
	// once its last reader leaves (ADR-0281 §SD6).
	if inst.captures != nil {
		for _, rec := range t.keys {
			if rec.job != "" {
				inst.captures.Release(rec.job, captureReleaseCeiling)
			}
		}
	}
	t.epoch++
	// What the task held of notifications goes with its epoch (ADR-0411
	// §SD4).
	t.discardNotifications()
	queued := make(map[uint64][]string)
	for k := range t.entries {
		queued[k] = t.queuedOn(k)
	}
	passed := map[uint64]bool{}
	for _, r := range inst.requests {
		if r.task == t && r.state == reqStatePending {
			r.state, r.why = reqStateExpired, "the task ended"
		}
	}
	inst.discardProposals(t, 0, "the task ended")
	// The windows it opened pass to the person (ADR-0269 §SD6); a derived
	// task's pass to the task it was made from, whose launch count they
	// were opened under, while that task lives (ADR-0412 §SD4).
	for k := range t.launched {
		e := t.entries[k]
		switch {
		case e == nil:
		case t.parent != nil && t.parent.endedNow() == "" && t.parent.entries[k] == nil && inst.isOpen(k):
			inst.handOver(t.parent, k, e)
			// The child's attachment becomes the parent's.
			passed[k] = true
		case t.parent != nil && t.parent.endedNow() == "" && t.parent.entries[k] != nil:
			// The parent was granted the window meanwhile and holds it; at
			// its end the window is left as one a task opened.
			t.parent.launched[k] = true
		default:
			inst.leftBy[k] = t.id
		}
	}
	*cleanups = append(*cleanups, taskEndCleanup{taskId: t.id, why: why, queued: queued, passed: passed})
	// A derived task ends atomically with the task it was made from (ADR-0412 §SD4).
	for _, c := range t.children {
		inst.endSubtreeLocked(c, "its parent task ended: "+why, by, wireCause{}, cleanups)
	}
}

// handOver gives the live task to the window key that a task derived from
// it opened, in the mode it was opened under; the attachment the launch
// made stays with the window (ADR-0412 §SD4). The caller holds mu.
func (inst *Service) handOver(to *task, key uint64, e *entry) {
	to.entries[key] = &entry{instance: key, app: e.app, alias: e.alias, mode: e.mode}
	to.launched[key] = true
	inst.startTurnAt(to, key)
}

// isOpen reports whether the host still has window key. The caller holds
// mu.
func (inst *Service) isOpen(key uint64) (open bool) {
	_, open = inst.openInstance(key)
	return
}

// detachEntry removes one instance from a task, and from the tasks derived
// from it that hold the window as its: a child never reads a window its
// parent has lost (ADR-0412 §SD4).
func (inst *Service) detachEntry(t *task, key uint64, why string, decidedBy string) {
	inst.mu.Lock()
	if t.revoked != "" {
		// An ended task gave its attachments back and expired what it had
		// queued at its end; only its entry is left to drop.
		delete(t.entries, key)
		inst.mu.Unlock()
		return
	}
	e := t.entries[key]
	delete(t.entries, key)
	ids := t.queuedOn(key)
	inst.discardProposals(t, key, why)
	var children []*task
	if e != nil {
		// The grant shrinks: its history on the trail says so (ADR-0277 §SD2).
		inst.grantEvent(trail.GrantEventDetached, decidedBy, "window "+strconv.FormatUint(key, 10)+": "+why, t, nil)
		for _, c := range t.children {
			if c.revoked == "" && c.entries[key] != nil && !c.launched[key] {
				children = append(children, c)
			}
		}
	}
	inst.mu.Unlock()
	for _, c := range children {
		inst.detachEntry(c, key, "its conversation's task lost the window: "+why, decidedBy)
	}
	if e == nil || inst.cfg.Host == nil {
		return
	}
	inst.cfg.Host.Marks().ClearWindow(t.id, key)
	if len(ids) > 0 {
		// No ids would expire every task's queued commands in the window.
		inst.cfg.Host.OpsExpire(key, ids, why)
	}
	inst.cfg.Host.OpsAttach(key, false)
}

// instanceClosed ends the tasks whose coordinator closed and detaches a
// closed window from every task (ADR-0269 §SD6).
func (inst *Service) instanceClosed(msg *app.Msg) {
	ev, err := buscodec.Decode[instanceclosed.InstanceClosed](msg.Payload)
	if err != nil {
		return
	}
	inst.mu.Lock()
	var ends, detaches []*task
	for _, t := range inst.tasks {
		if t.revoked != "" {
			continue
		}
		if string(t.actor) == ev.AppId && t.actorInstance == ev.InstanceKey {
			ends = append(ends, t)
		} else if t.entries[ev.InstanceKey] != nil {
			detaches = append(detaches, t)
		}
	}
	inst.mu.Unlock()
	for _, t := range ends {
		inst.endTask(t, "the coordinator closed", "host")
	}
	for _, t := range detaches {
		inst.detachEntry(t, ev.InstanceKey, "the window closed", "host")
	}
}

// AwaitGrant polls a request key until the person decides or ctx ends.
func (inst *Client) AwaitGrant(ctx context.Context, key string) (g Grant, err error) {
	for {
		var out Outcome
		out, err = inst.Status(ctx, "", key, MaxStatusWait)
		if err != nil {
			return
		}
		switch out.Phase {
		case reqStateApproved.String():
			g = Grant{Task: out.Task, Handle: out.Handle, Terms: out.Terms}
			return
		case reqStatePending.String():
			if err = ctx.Err(); err != nil {
				return
			}
			continue
		default:
			err = &RefusedError{Reason: out.Phase + ": " + out.Reason}
			return
		}
	}
}

// asked is a grant request as the event record takes it, for a request the
// host refuses before it becomes one the person sees.
func asked(msg *app.Msg, req wireGrantRequest) (r *request) {
	r = &request{actor: msg.Sender, actorInstance: msg.SenderInstance, conversation: req.Conversation, plan: req.Plan,
		destinations: req.Destinations, launches: req.Launches, wanted: make(map[uint64]ModeE), desktop: ParseMode(req.Desktop),
		asked: req.wireCause}
	for _, e := range req.Entries {
		r.wanted[e.Instance] = ParseMode(e.Mode)
	}
	return
}

// overCeiling is why a grant request asks for more than ceiling allows, ""
// when it does not or there is no ceiling.
func overCeiling(ceiling *Ceiling, req wireGrantRequest) (why string) {
	if ceiling == nil {
		return ""
	}
	modes := make([]ModeE, 0, len(req.Entries)+len(req.Launches))
	for _, e := range req.Entries {
		m := ParseMode(e.Mode)
		if m == ModeUnspecified {
			m = ModeObserve
		}
		modes = append(modes, m)
	}
	for _, l := range req.Launches {
		m := ParseMode(l.Mode)
		if m == ModeUnspecified {
			m = ModeAct
		}
		modes = append(modes, m)
	}
	return ceiling.refuseRequest(modes, len(req.Launches) > 0, ParseMode(req.Desktop), req.Destinations)
}

// requestOverCeiling re-checks a pending *request against ceiling (used when a
// ceiling lowers while a request is pending, and right before approval).
func requestOverCeiling(ceiling *Ceiling, r *request) (why string) {
	if ceiling == nil || r == nil {
		return ""
	}
	modes := make([]ModeE, 0, len(r.share)+len(r.launches))
	for k, share := range r.share {
		if !share {
			continue
		}
		m := r.mode[k]
		if m == ModeUnspecified {
			m = ModeObserve
		}
		modes = append(modes, m)
	}
	for _, l := range r.launches {
		m := ParseMode(l.Mode)
		if m == ModeUnspecified {
			m = ModeAct
		}
		modes = append(modes, m)
	}
	desktop := ModeUnspecified
	if r.desktopShare {
		desktop = r.desktop
	}
	return ceiling.refuseRequest(modes, len(r.launches) > 0, desktop, r.destinations)
}

// unmatchableConsents validates every requested destination via
// ParseDestination, returning the first actionable reason or "".
func unmatchableConsents(destinations []string) (why string) {
	for _, d := range destinations {
		if _, err := ParseDestination(d); err != nil {
			return err.Error()
		}
	}
	return ""
}

// withLaunchDestinations adds to a request's destinations those the apps it
// opens declare in Manifest.LaunchDestinations, leaving out any the ceiling
// refuses, so the request is decided as a whole as before and shows what it
// asks for.
func (inst *Service) withLaunchDestinations(dests []string, launches []wireLaunchEntry, ceiling *Ceiling) (out []string) {
	out = dests
	for _, l := range launches {
		m, ok := inst.cfg.Registry.LookupManifest(app.AppIdT(l.App))
		if !ok || m.LaunchDestinations == nil {
			continue
		}
		for _, d := range m.LaunchDestinations() {
			if d == "" || slices.Contains(out, d) || ceiling.refuseDestination(d) != "" {
				continue
			}
			out = append(slices.Clip(out), d)
		}
	}
	return
}
