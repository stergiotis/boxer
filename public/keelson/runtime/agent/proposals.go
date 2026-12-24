package agent

import (
	"slices"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
)

// Proposals (ADR-0269 §SD5): in suggest mode a command waits for the person
// to accept or reject it, and a consequential command waits for the person's
// confirmation in every mode that allows it. A proposal becomes stale when a
// revision it expects moves before it is accepted.

// ConsentDialogPerson is the consent of a call the person confirmed in the
// host's dialog, as the action row records it beside a grant destination's.
const ConsentDialogPerson = "dialog:person"

// proposalRef names one pending proposal for the chrome.
type proposalRef struct {
	t   *task
	rec *callRec
}

// proposals lists the pending proposals of window key, or of every window
// when key is zero, oldest first. The caller holds mu.
func (inst *Service) proposals(key uint64, confirm bool) (out []proposalRef) {
	for _, t := range inst.tasks {
		for _, rec := range t.keys {
			if rec.proposal == nil || rec.outcome.Phase != opwire.PhaseProposed || rec.proposal.confirm != confirm ||
				rec.proposal.taken {
				continue
			}
			if key != 0 && rec.instance != key {
				continue
			}
			out = append(out, proposalRef{t: t, rec: rec})
		}
	}
	slices.SortFunc(out, func(a, b proposalRef) int { return a.rec.created.Compare(b.rec.created) })
	return
}

// stale reports whether a revision the proposal expects has moved. A command
// that takes any revision is not stale: the window applies it whatever moved,
// and refuses it itself where its arguments no longer fit. The caller holds mu.
func (inst *Service) stale(rec *callRec) (moved bool) {
	if inst.cfg.Host == nil || len(rec.proposal.expects) == 0 || rec.spec.AnyRevision {
		return
	}
	revs, ok := inst.cfg.Host.OpsRevisions(rec.instance)
	if !ok {
		return
	}
	for r, v := range rec.proposal.expects {
		if revs[r] != v {
			return true
		}
	}
	return
}

// accept routes a proposal the person accepted; a stale one ends as stale. why
// says what kept it from being routed, empty for nothing.
func (inst *Service) accept(p proposalRef) (why string) {
	return inst.acceptAs(p, ConsentDialogPerson)
}

// acceptAs is accept with the consent it is recorded under: where the person
// gave it.
func (inst *Service) acceptAs(p proposalRef, consent string) (why string) {
	inst.mu.Lock()
	rec := p.rec
	p.t.followParent()
	if rec.outcome.Phase != opwire.PhaseProposed || rec.proposal.taken || p.t.endedNow() != "" || taskExpired(p.t, time.Now()) {
		inst.mu.Unlock()
		return "it no longer waited"
	}
	e := p.t.entries[rec.instance]
	if e == nil || e.mode < ModeSuggest || !e.covers(rec.spec.Name) {
		rec.outcome = phaseOutcome(opwire.PhaseRefused, "the grant no longer covers this change")
		inst.mu.Unlock()
		return "the grant no longer covers this change"
	}
	if reason := p.t.ceiling.refuseMode(ModeSuggest); reason != "" {
		rec.outcome = phaseOutcome(opwire.PhaseRefused, reason)
		inst.mu.Unlock()
		return reason
	}
	if reason := p.t.ceiling.refuseEffect(rec.spec.Effect); reason != "" {
		rec.outcome = phaseOutcome(opwire.PhaseRefused, reason)
		inst.mu.Unlock()
		return reason
	}
	inst.followAccepted(p.t, rec.instance)
	if inst.stale(rec) {
		rec.outcome = phaseOutcome(opwire.PhaseStale, "a revision it expected moved before it was accepted")
		inst.mu.Unlock()
		return staleWhy
	}
	if inst.holder(rec.instance, p.t) != nil {
		inst.mu.Unlock()
		return "busy: another task holds the instance"
	}
	if inst.isPaused(p.t, rec.instance) {
		ch, _ := inst.pausedBy(p.t, rec.instance)
		reason := pausedReason(ch, p.t)
		inst.mu.Unlock()
		return reason
	}
	req := rec.req
	req.Expects = rec.proposal.expects
	rec.proposal.taken = true
	rec.consent = consent
	rec.entry = e
	inst.grantEventAsked(inst.ctx, trail.GrantEventConfirmed, "person", proposalReason(rec), p.t, nil, rec.asked())
	inst.mu.Unlock()
	go inst.route(inst.ctx, p.t, rec, req, rec.spec, e)
	return ""
}

// staleWhy is what the person reads of a proposal that ended as stale.
const staleWhy = "the content changed after it was suggested"

// followAccepted carries the pending proposals of t in window over the changes
// of those the person accepted before them. A task that suggests two changes
// of one resource expects the same revision for both, and accepting the first
// moves it. Only that move is followed: the accepted call was checked against
// the revision the later one expects, and reports the one it left, so a change
// by anybody else still makes the later one stale (ADR-0431 §SD7). The caller
// holds mu.
func (inst *Service) followAccepted(t *task, window uint64) {
	var accepted, pending []*callRec
	for _, rec := range t.keys {
		switch {
		case rec.proposal == nil || rec.instance != window:
		case rec.proposal.taken:
			accepted = append(accepted, rec)
		case rec.outcome.Phase == opwire.PhaseProposed:
			pending = append(pending, rec)
		}
	}
	slices.SortFunc(accepted, func(a, b *callRec) int { return a.created.Compare(b.created) })
	for _, done := range accepted {
		inst.poll(t, done)
		if done.outcome.Phase.Result() != opwire.ResultDone {
			continue
		}
		for r, left := range done.outcome.Revisions {
			found, checked := done.req.Expects[r]
			if !checked {
				continue
			}
			for _, rec := range pending {
				if v, expects := rec.proposal.expects[r]; expects && v == found && rec.created.After(done.created) {
					rec.proposal.expects[r] = left
				}
			}
		}
	}
}

// rejectProposal ends a proposal the person rejected.
func (inst *Service) rejectProposal(p proposalRef) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if p.rec.outcome.Phase == opwire.PhaseProposed {
		reason := "rejected by the person"
		if dest := consentDestination(p.rec.spec.Consent, p.rec.req.Args); dest != "" {
			reason += "; a grant listing " + dest + ", or a shorter prefix of it, covers this call without asking"
		}
		p.rec.outcome = phaseOutcome(opwire.PhaseRejected, reason)
		inst.grantEventAsked(inst.ctx, trail.GrantEventDeclined, "person", proposalReason(p.rec), p.t, nil, p.rec.asked())
	}
}

// asked is the turn and the model call that asked for the call, as a
// grant event about it carries them: a confirmation or a decline joins its
// action rows on the model call and the tool index (ADR-0277 §SD1).
func (inst *callRec) asked() (w wireCause) {
	w.Turn = inst.turn
	if c := inst.cause; c.Has {
		w.ModelCall, w.ToolCall, w.ToolIndex = c.Val.ModelCall, c.Val.ToolCall.Val, c.Val.ToolIndex
	}
	return
}

// proposalReason names the proposal a confirmation or a decline was about:
// the operation, the window and the call's key.
func proposalReason(rec *callRec) (s string) {
	return rec.spec.Name + " in window " + strconv.FormatUint(rec.instance, 10) + ", call " + rec.key
}

// discardProposals ends a task's pending proposals in window key, or in
// every window when key is zero. The caller holds mu.
func (inst *Service) discardProposals(t *task, key uint64, why string) {
	for _, rec := range t.keys {
		if rec.proposal != nil && rec.outcome.Phase == opwire.PhaseProposed && (key == 0 || rec.instance == key) {
			rec.outcome = phaseOutcome(opwire.PhaseExpired, why)
		}
	}
}

// requeueAsProposals turns a task's commands still queued in window key
// into proposals, when the person lowers the mode to suggest.
func (inst *Service) requeueAsProposals(t *task, key uint64) {
	inst.mu.Lock()
	var queued []*callRec
	for _, rec := range t.keys {
		if rec.instance == key && rec.routed && rec.outcome.Phase == opwire.PhaseAccepted {
			queued = append(queued, rec)
		}
	}
	inst.mu.Unlock()
	if inst.cfg.Host == nil {
		return
	}
	for _, rec := range queued {
		out, ok := inst.cfg.Host.OpsCancel(key, rec.callId)
		if !ok || out.Phase != opwire.PhaseCancelled {
			// It applied before the mode moved.
			continue
		}
		inst.mu.Lock()
		rec.routed, rec.sent = false, false
		rec.outcome = phaseOutcome(opwire.PhaseProposed, "the person lowered the mode; now a proposal")
		rec.proposal = &proposal{expects: rec.req.Expects}
		inst.mu.Unlock()
	}
}
