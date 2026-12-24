package agent

import (
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
)

// The window verbs (ADR-0276 §SD3, ADR-0346 §SD6): arrange, raise, place
// and layout change the desktop's geometry, not an app's state, so they go
// to the host rather than to a window's operations. Each is a call of its
// own — keyed, budgeted and recorded with effect view — that completes once
// the host has queued it; where the windows ended up is keelson('windows')
// a frame or more later.

// Verb names, as the record's operation and the subject's last segment.
const (
	verbArrange = "arrange"
	verbRaise   = "raise"
	verbPlace   = "place"
	verbLayout  = "layout"
	verbClose   = "close"
)

// reasonQueued is what a completed window verb says: the reply comes before
// the windows move.
const reasonQueued = "queued; the windows move over the next frames — read keelson('windows') for where they ended"

func (inst *Service) windowAct(msg *app.Msg) (rep wireCallReply) {
	rep.V = wireVersion
	req, err := decode[wireWindowAct](msg.Payload)
	if err != nil {
		rep.Reason = err.Error()
		return
	}
	rep.Ok = true
	verb := strings.TrimPrefix(msg.Subject, SubjectPrefix)
	if why := inst.verifyIntentFields(string(msg.Sender), req.ModelCall, req.Journal, req.Key); why != "" {
		rep.Outcome = wireOutcomeOf(phaseOutcome(opwire.PhaseRefused, why), "", "")
		return
	}
	inst.mu.Lock()
	t, out, ok := inst.resolve(req.Handle, msg)
	if !ok {
		inst.mu.Unlock()
		rep.Outcome = wireOutcomeOf(out, "", "")
		return
	}
	if req.Key == "" {
		inst.mu.Unlock()
		rep.Outcome = wireOutcomeOf(phaseOutcome(opwire.PhaseRefused, "every call carries a key"), "", "")
		return
	}
	if prev, seen := t.keys[req.Key]; seen {
		rep.Outcome = inst.outcomeOf(t, prev, 0)
		inst.mu.Unlock()
		return
	}
	rec := &callRec{key: req.Key, callId: inst.mintCallId(t), instance: req.Instance, spec: app.OperationSpec{Name: verb, Effect: app.OperationEffectView},
		turn: req.Turn, cause: req.cause()}
	t.keys[req.Key] = rec
	if e := t.entries[req.Instance]; e != nil {
		rec.app = e.app
	}
	out = windowCheck(t, verb, req)
	if out.Phase == opwire.PhaseUnspecified {
		t.callsUsed++
	}
	inst.mu.Unlock()
	if out.Phase == opwire.PhaseUnspecified {
		// Moving windows is a change the person sees, paced like the rest.
		inst.pace(t)
		inst.mu.Lock()
		t.followParent()
		ended := t.endedNow()
		var postOut opwire.Outcome
		if ended == "" {
			if taskExpired(t, time.Now()) {
				postOut = phaseOutcome(opwire.PhaseRefused, reasonDeadline)
			} else {
				postOut = windowCheckAuth(t, verb, req)
			}
		}
		inst.mu.Unlock()
		switch {
		case ended != "":
			out = phaseOutcome(opwire.PhaseRefused, ended)
		case postOut.Phase != opwire.PhaseUnspecified:
			out = phaseOutcome(opwire.PhaseRefused, postOut.Reason)
		case inst.cfg.Host == nil:
			out = phaseOutcome(opwire.PhaseRefused, "no window host")
		default:
			switch verb {
			case verbArrange:
				err = inst.cfg.Host.OpsArrange(req.Command, req.Instances)
			case verbRaise:
				err = inst.cfg.Host.OpsRaise(req.Instance)
			case verbPlace:
				err = inst.cfg.Host.OpsPlace(req.Instance, req.X, req.Y, req.W, req.H)
			case verbClose:
				err = inst.cfg.Host.OpsClose(req.Instance)
			case verbLayout:
				if req.Floating != nil {
					err = inst.cfg.Host.OpsFloat(req.Instance, *req.Floating)
				} else {
					err = inst.cfg.Host.OpsLayout(req.Layout, req.Ratio, req.Count)
				}
			}
			if err != nil {
				out = phaseOutcome(opwire.PhaseRefused, err.Error())
			} else {
				out = phaseOutcome(opwire.PhaseCompleted, reasonQueued)
			}
		}
	}
	inst.settle(t, rec, out, false)
	inst.record(t, rec, "dispatch", out)
	rep.Outcome = wireOutcomeOf(out, "", "")
	return
}

// windowCheck is what the grant allows of a window verb (ADR-0276 §SD4,
// ADR-0346 §SD6): arrange and layout need the desktop in act, raise and
// place act on the window. An unspecified phase lets the call through. The
// caller holds mu.
func windowCheck(t *task, verb string, req wireWindowAct) (out opwire.Outcome) {
	if t.callsUsed >= t.callsBudget {
		return phaseOutcome(opwire.PhaseInputRequired, "the task's call budget is spent; request more")
	}
	return windowCheckAuth(t, verb, req)
}

func windowCheckAuth(t *task, verb string, req wireWindowAct) (out opwire.Outcome) {
	switch {
	case verb == verbArrange || verb == verbLayout:
		switch decideArrange(t.ceiling, t.desktop) {
		case decisionAboveCeiling:
			why := t.ceiling.refuseDesktop()
			if why == "" {
				why = t.ceiling.refuseEffect(app.OperationEffectView)
			}
			out = phaseOutcome(opwire.PhaseRefused, why)
		case decisionNotGranted, decisionObserveOnly:
			what := "arranging windows"
			if verb == verbLayout {
				what = "setting the layout"
			}
			out = phaseOutcome(opwire.PhaseInputRequired, what+" needs the desktop in act mode; request it with desktop act")
		}
	case verb == verbClose && !t.launched[req.Instance]:
		out = phaseOutcome(opwire.PhaseRefused, "a task closes only windows it opened; this one stays the person's")
	case verb == verbRaise || verb == verbPlace || verb == verbClose:
		e := t.entries[req.Instance]
		mode := ModeUnspecified
		if e != nil {
			mode = e.mode
		}
		switch decideWindowVerb(t.ceiling, e != nil, mode) {
		case decisionAboveCeiling:
			why := t.ceiling.refuseMode(ModeAct)
			if why == "" {
				why = t.ceiling.refuseEffect(app.OperationEffectView)
			}
			out = phaseOutcome(opwire.PhaseRefused, why)
		case decisionNotGranted:
			out = phaseOutcome(opwire.PhaseInputRequired, "the grant does not cover this instance")
		case decisionObserveOnly:
			out = phaseOutcome(opwire.PhaseInputRequired, verb+" needs act mode on this window; request it")
		}
	default:
		out = phaseOutcome(opwire.PhaseRefused, "no such window verb")
	}
	return
}
