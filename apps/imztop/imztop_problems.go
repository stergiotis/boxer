package imztop

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The board's sources (ADR-0413). Every one is a condition re-stated each
// frame from process-wide state, so every imztop window carries the same
// records.
const (
	sourceSampler    = "sampler"
	sourceReplay     = "replay"
	sourceReplayRead = "replay_read"
	sourceCoverage   = "coverage"
	sourcePreview    = "preview"
	sourceCollectors = "collectors"
)

// The anchors a record names: the replay bar and the availability legend,
// each of which carries a badge.
const (
	anchorReplay       = "replay"
	anchorAvailability = "availability"
)

// checkSampler states whether the sampler started.
func (inst *App) checkSampler(err error) {
	inst.problems.Check(sourceSampler, err, problems.Problem{Code: "sampler_failed",
		Message: "The metrics sampler did not start, so there is nothing to show. Reopen the window once the cause is fixed."})
}

// publishProblems re-states the board from this frame's state: a replay
// session that could not open, a read of the stored window that stopped,
// the coverage and preview queries behind the availability strip, and the
// collectors that failed on the latest sample. A republish of an unchanged
// view changes nothing.
func (inst *App) publishProblems(snap *PublishedSnapshot) {
	st := inst.frameReplay
	var openErr error
	if st.State == ReplayFailed {
		openErr = st.Err
	}
	inst.problems.Check(sourceReplay, openErr, problems.Problem{Code: "replay_failed", Anchor: anchorReplay,
		Message: "Replay could not open, so the panels show live data. Check the endpoint and the store, then open replay again.",
		Values:  []problems.Value{{Key: "host", Value: st.Host}, {Key: "endpoint", Value: st.Endpoint}},
		Action:  problems.Action{Label: "Go live", Op: opLeaveReplay}})

	var readErr, coverageErr, previewErr error
	if st.State == ReplayOn {
		if session := ActiveReplay(); session != nil {
			readErr = session.ReadErr()
		}
		_, _, _, coverageErr = coverageSnapshot()
		previewErr = previewErrSnapshot()
	}
	inst.problems.Check(sourceReplayRead, readErr, problems.Problem{Code: "replay_read_failed", Severity: problems.SeverityWarning, Anchor: anchorReplay,
		Message: "Reading the stored history stopped partway, so the plots end at the last bundle read. Jog or pick another window to read again."})
	inst.problems.Check(sourceCoverage, coverageErr, problems.Problem{Code: "coverage_failed", Severity: problems.SeverityWarning, Anchor: anchorAvailability,
		Message: "The coverage query failed, so the strip cannot show where history is stored. It is asked again as the view moves."})
	inst.problems.Check(sourcePreview, previewErr, problems.Problem{Code: "preview_failed", Severity: problems.SeverityWarning, Anchor: anchorAvailability,
		Message: "The load preview query failed, so the strip has no load line; the availability bands stand."})

	if snap == nil || len(snap.Errors) == 0 {
		inst.problems.Clear(sourceCollectors)
		return
	}
	inst.problems.Set(sourceCollectors, collectorProblem(snap))
}

// collectorProblem is the one warning for the collectors that failed on a
// sample: their domains as values, sorted, and their errors joined as the
// cause.
func collectorProblem(snap *PublishedSnapshot) (p problems.Problem) {
	domains := make([]string, 0, len(snap.Errors))
	for d, e := range snap.Errors {
		if e != nil {
			domains = append(domains, string(d))
		}
	}
	slices.Sort(domains)
	errs := make([]error, 0, len(domains))
	vals := make([]problems.Value, 0, len(domains))
	for _, d := range domains {
		e := snap.Errors[sysmsnap.Domain(d)]
		errs = append(errs, fmt.Errorf("%s: %w", d, e))
		vals = append(vals, problems.Value{Key: d, Value: e.Error()})
	}
	p = problems.Problem{Code: "collector_errors", Severity: problems.SeverityWarning,
		Message: fmt.Sprintf("%d collector(s) failed on the latest sample (%s); their panels may be empty or stale.", len(domains), strings.Join(domains, ", ")),
		Cause:   errors.Join(errs...), Values: vals}
	return
}

// applyProblemResult applies what a problemview part reported: a
// dismissal, or the remedy of a failed replay, which leaves it through the
// catalog as the person's.
func (inst *App) applyProblemResult(res problemview.Result) {
	if res.Dismiss != 0 {
		inst.problems.Dismiss(res.Dismiss)
	}
	if res.Invoked && res.Action.Op == opLeaveReplay {
		gestureOrShared(inst, opLeaveReplay, appops.None{}, func() { _ = LeaveReplay() })
	}
}
