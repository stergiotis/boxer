package agent

import (
	"slices"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/suggestions"
)

// Suggestions a window shows itself, where they apply (ADR-0433 §SD7). The
// window draws and passes on the person's press; what is suggested, whether
// the press counts and what comes of it stay here.

var _ suggestions.SourceI = (*Service)(nil)

// ConsentWindowPerson is the consent of a suggestion the person accepted in
// the window it changes: the app reported the press, where
// ConsentDialogPerson is one the host took itself.
const ConsentWindowPerson = "window:person"

// windowForm is what one window shows of the suggestions waiting on it.
type windowForm struct {
	// drawn is since when it shows each, without a break.
	drawn map[*callRec]time.Time
	// answered are the ones answered there whose result it was not told yet,
	// and answeredAt when the last was.
	answered   map[*callRec]bool
	answeredAt time.Time
}

func suggestionId(p proposalRef) string { return p.t.id + "/" + p.rec.key }

// inWindow says a window may show and answer the suggestion: one that writes
// outside the app is asked for by the host alone.
func inWindow(rec *callRec) bool {
	return rec.proposal != nil && !rec.proposal.confirm && rec.spec.Effect != app.OperationEffectConsequential
}

// SuggestionsIn implements suggestions.SourceI. It walks every call of every
// task, as proposals does.
func (inst *Service) SuggestionsIn(window uint64) (list []suggestions.Change) {
	now := time.Now()
	inst.mu.Lock()
	defer inst.mu.Unlock()
	form := inst.forms[window]
	var refs []proposalRef
	for _, t := range inst.tasks {
		pending := false
		for _, rec := range t.keys {
			if rec.instance != window || !inWindow(rec) {
				continue
			}
			told := form != nil && form.answered[rec]
			if rec.proposal.taken {
				inst.poll(t, rec)
			}
			r := resultOf(rec)
			if r.pending || r.running || told {
				refs = append(refs, proposalRef{t: t, rec: rec})
				pending = pending || r.pending
			}
		}
		if pending {
			inst.followAccepted(t, window)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	slices.SortFunc(refs, func(a, b proposalRef) int { return a.rec.created.Compare(b.rec.created) })
	names := inst.windowNames()
	for _, p := range refs {
		r := resultOf(p.rec)
		ch := suggestions.Change{Id: suggestionId(p), Operation: p.rec.spec.Name, Args: argsFor(p.rec), Reason: p.rec.req.Reason,
			Who:    names.asker(inst.display(p.t.actor), p.t.actor, p.t.actorInstance),
			Writer: opwire.WriterTask(p.t.id), Key: p.rec.key, At: p.rec.created, State: stateOf(p.rec, r)}
		switch {
		case r.pending:
			ch.Stale = inst.stale(p.rec)
			ch.Settling = form.settling(p.rec, now)
		case !r.running:
			ch.Outcome = r.text
			delete(form.answered, p.rec)
		}
		list = append(list, ch)
	}
	return
}

// argsFor is the arguments in the form the command's handler gets, so an app
// reads a suggestion as it reads the call. They fitted the schema when the
// suggestion was made. The caller holds mu.
func argsFor(rec *callRec) []byte {
	if rec.proposal.args == nil {
		rec.proposal.args, _ = encodeArgs(rec.spec, rec.req.Args)
	}
	return rec.proposal.args
}

func stateOf(rec *callRec, r suggestionResult) suggestions.StateE {
	switch {
	case r.pending:
		return suggestions.StateWaiting
	case r.running:
		return suggestions.StateRunning
	case r.failed:
		return suggestions.StateFailed
	case rec.outcome.Phase == opwire.PhaseRejected:
		return suggestions.StateRejected
	case rec.outcome.Phase.Result() == opwire.ResultDone:
		return suggestions.StateApplied
	}
	return suggestions.StateWithdrawn
}

// settling is how long rec's buttons are still off in the window: a press
// meant for what stood there before is not an answer to it (ADR-0431 §SD6).
func (inst *windowForm) settling(rec *callRec, now time.Time) time.Duration {
	if inst == nil {
		return attention.CardSettle
	}
	since, drawn := inst.drawn[rec]
	if !drawn {
		return attention.CardSettle
	}
	if inst.answeredAt.After(since) {
		since = inst.answeredAt
	}
	return max(0, attention.CardSettle-now.Sub(since))
}

// SuggestionsDrawn implements suggestions.SourceI.
func (inst *Service) SuggestionsDrawn(window uint64, ids []string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	form := inst.forms[window]
	if len(ids) == 0 {
		if form != nil {
			form.drawn = nil
			if len(form.answered) == 0 {
				delete(inst.forms, window)
			}
		}
		return
	}
	now := time.Now()
	drawn := make(map[*callRec]time.Time, len(ids))
	for _, p := range inst.proposals(window, false) {
		if !inWindow(p.rec) || !slices.Contains(ids, suggestionId(p)) {
			continue
		}
		drawn[p.rec] = now
		if form != nil {
			if since, already := form.drawn[p.rec]; already {
				drawn[p.rec] = since
			}
		}
	}
	if form == nil {
		if len(drawn) == 0 {
			return
		}
		if inst.forms == nil {
			inst.forms = make(map[uint64]*windowForm, 1)
		}
		form = &windowForm{}
		inst.forms[window] = form
	}
	form.drawn = drawn
}

// AnswerSuggestion implements suggestions.SourceI.
func (inst *Service) AnswerSuggestion(window uint64, id string, accept bool) (taken bool) {
	now := time.Now()
	inst.mu.Lock()
	var found *proposalRef
	form := inst.forms[window]
	for _, p := range inst.proposals(window, false) {
		if inWindow(p.rec) && suggestionId(p) == id && form != nil && form.settling(p.rec, now) == 0 {
			found = &p
			break
		}
	}
	if found == nil || (accept && inst.runningIn(found.t, window)) {
		inst.mu.Unlock()
		return false
	}
	if form.answered == nil {
		form.answered = make(map[*callRec]bool, 1)
	}
	form.answered[found.rec] = true
	form.answeredAt = now
	inst.mu.Unlock()
	if accept {
		// What kept it from being routed is its result.
		_ = inst.acceptAs(*found, ConsentWindowPerson)
	} else {
		inst.rejectProposal(*found)
	}
	return true
}

// runningIn says an accepted suggestion of the task is still being applied in
// the window. One runs at a time, since a later one may expect what it leaves
// (ADR-0431 §SD7). The caller holds mu.
func (inst *Service) runningIn(t *task, window uint64) bool {
	for _, rec := range t.keys {
		if rec.instance != window || !inWindow(rec) || !rec.proposal.taken {
			continue
		}
		if inst.poll(t, rec); resultOf(rec).running {
			return true
		}
	}
	return false
}

// drawnInWindow is whether window shows every one of a task's suggestions
// there with a way to answer, in a body the host still draws. The caller holds
// mu.
func (inst *Service) drawnInWindow(list []proposalRef, window uint64, names windowNames) bool {
	form := inst.forms[window]
	if form == nil || names.stalled[window] {
		return false
	}
	return !slices.ContainsFunc(list, func(p proposalRef) bool {
		_, drawn := form.drawn[p.rec]
		return !drawn
	})
}
