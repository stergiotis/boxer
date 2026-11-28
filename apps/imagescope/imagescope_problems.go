package imagescope

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/science/imaging/decode"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The board's sources (ADR-0413). open, selection and view are conditions
// the code that owns them states when it changes; measure, run, regions
// and profile are conditions re-stated each frame from the instance by
// publishProblems; seed and the requests are events.
const (
	sourceOpen      = "open"
	sourceSelection = "selection"
	sourceView      = "view"
	sourceSeed      = "seed"
	sourceMeasure   = "measure"
	sourceRun       = "run"
	sourceRegions   = "regions"
	sourceProfile   = "profile"
	sourceHandover  = "handover"
	sourceRequest   = "request"
)

// The anchors a record names, each a pane that carries a badge: the
// bottom pane (the region's statistics and the handover), the regions
// fold and the operations fold.
const (
	anchorMeasure    = "measure"
	anchorRegions    = "regions"
	anchorOperations = "operations"
)

// setOpenProblem states the open's outcome: nil clears, an error is the
// condition with the reader's sentence as its cause.
func (inst *App) setOpenProblem(err error) {
	if err == nil {
		inst.problems.Clear(sourceOpen)
		return
	}
	p := problems.Problem{Code: "open_failed", Cause: err,
		Message: "The image could not be opened, so the window shows what it showed before. Open another file, or a sample."}
	var oe *openError
	if errors.As(err, &oe) {
		p.Message = oe.file + " could not be opened, so the window shows what it showed before. Open another file, or a sample."
		p.Values = []problems.Value{{Key: "file", Value: oe.file}}
	}
	if r := decode.RefusalOf(err); r != 0 {
		p.Code = "open_refused"
		p.Values = append(p.Values, problems.Value{Key: "refusal", Value: refusalName(r)})
	}
	inst.problems.Set(sourceOpen, p)
}

// openErrText is the open's failure as get_view and open_sample's outcome
// carry it: the verbatim cause, or the sentence when there is none; empty
// when the last open did not fail.
func (inst *App) openErrText() (s string) {
	s = problemText(inst.problems.Snapshot().Source(sourceOpen))
	return
}

// setSelectProblem states that a selection or a composite asked for could
// not be shown; the one shown stays.
func (inst *App) setSelectProblem(code string, message string, cause error) {
	inst.problems.Set(sourceSelection, problems.Problem{Code: code, Message: message, Cause: cause})
}

// selectErrText is the selection's failure as the outcomes and get_view
// carry it: the verbatim cause, or the sentence; empty when none.
func (inst *App) selectErrText() (s string) {
	s = problemText(inst.problems.Snapshot().Source(sourceSelection))
	return
}

// setViewRefusal states why the person's last change to the view was
// refused, or clears it for "". A refusal's reason is already the sentence
// that names the remedy, so it is the message, and nothing is folded under
// it.
func (inst *App) setViewRefusal(reason string) {
	if reason == "" {
		inst.problems.Clear(sourceView)
		return
	}
	inst.problems.Set(sourceView, problems.Problem{Code: "change_refused", Severity: problems.SeverityWarning,
		Message: sentence(reason)})
}

// viewRefusal is the last refused change to the view, as get_view's
// refused carries it; empty when none.
func (inst *App) viewRefusal() (s string) {
	if e, ok := inst.problems.Snapshot().Source(sourceView).Worst(); ok {
		s = e.Message
	}
	return
}

// reportSeed records a seed variable that was not applied.
func (inst *App) reportSeed(code string, message string, value string, cause error) {
	inst.problems.Report(sourceSeed, problems.Problem{Code: code, Severity: problems.SeverityWarning,
		Message: message, Cause: cause, Values: []problems.Value{{Key: "value", Value: value}}})
}

// seedProblem is the seed variables' records as get_view's seed_problem
// carries them, joined; empty when none.
func (inst *App) seedProblem() (s string) {
	var b strings.Builder
	for _, e := range inst.problems.Snapshot().Source(sourceSeed).Entries {
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		b.WriteString(e.Message)
	}
	s = b.String()
	return
}

// reportRequest records a request the person made off the frame that
// failed: a handover, a document saved or read. title is the request's
// task title, a verb phrase.
func (inst *App) reportRequest(source string, anchor string, title string, err error) {
	inst.problems.Report(source, problems.Problem{Code: "request_failed", Anchor: anchor, Cause: err,
		Message: "The request to " + title + " did not finish. Try again; the cause is below.",
		Values:  []problems.Value{{Key: "request", Value: title}}})
}

// publishProblems re-states the conditions the instance keeps as job
// state: the marked region's measurement, the last run of an operation and
// the regions' measurement and profile. A cancel is a note, not a problem,
// and is not stated. A republish of an unchanged view changes nothing.
func (inst *App) publishProblems() {
	var measureErr error
	if inst.viewer != nil {
		if _, marked := inst.viewer.Region(); marked {
			measureErr = inst.measureErr
		}
	}
	inst.problems.Check(sourceMeasure, measureErr, problems.Problem{Code: "measure_failed", Anchor: anchorMeasure,
		Message: "The marked region could not be measured, so no statistics are shown. Mark it again, or another region."})
	inst.textProblem(sourceRun, inst.runErr, "run_failed", anchorOperations)
	inst.textProblem(sourceRegions, inst.regionJobFailure(), "measure_regions_failed", anchorRegions)
	inst.textProblem(sourceProfile, inst.profileFailure(), "profile_failed", anchorRegions)
}

// textProblem states a failure the instance keeps as a sentence of its
// own, which is the message; "" clears the source.
func (inst *App) textProblem(source string, text string, code string, anchor string) {
	if text == "" {
		inst.problems.Clear(source)
		return
	}
	inst.problems.Set(source, problems.Problem{Code: code, Anchor: anchor, Message: sentence(text)})
}

// The cancel notes the regions' jobs leave where a failure would be.
const (
	noteRegionsCancelled = "the measurement was cancelled"
	noteProfileCancelled = "the profile was cancelled"
)

// regionJobFailure is regionJobErr when it says the job failed; empty for
// none or a cancel.
func (inst *App) regionJobFailure() (s string) {
	if inst.regionJobErr != noteRegionsCancelled {
		s = inst.regionJobErr
	}
	return
}

// profileFailure is profileErr when it says the job failed; empty for
// none or a cancel.
func (inst *App) profileFailure() (s string) {
	if inst.profileErr != noteProfileCancelled {
		s = inst.profileErr
	}
	return
}

// renderProblemBadge draws the count of the board's records about anchor.
func (inst *App) renderProblemBadge(anchor string, state *problemview.State, title string) {
	inst.applyProblemResult(problemview.RenderBadge(problemview.Input{Ids: inst.ids, ScopeKey: "problems-" + anchor,
		Problems: inst.problems.Snapshot(), State: state, Anchor: anchor, Title: title}))
}

// applyProblemResult applies what a problemview part reported. imagescope's
// records carry no remedy, so only a dismissal is acted on.
func (inst *App) applyProblemResult(res problemview.Result) {
	if res.Dismiss != 0 {
		inst.problems.Dismiss(res.Dismiss)
	}
}

// problemText is the worst record of s as an agent's error field carries it:
// its verbatim cause, or its message when it has none.
func problemText(s problems.Snapshot) (text string) {
	e, ok := s.Worst()
	if !ok {
		return
	}
	text = e.CauseText
	if text == "" {
		text = e.Message
	}
	return
}

// sentence is text with its first letter capitalised and a closing full
// stop, so a reason written to follow a colon reads as the message.
func sentence(text string) (s string) {
	s = strings.TrimSpace(text)
	if s == "" {
		return
	}
	r, n := utf8.DecodeRuneInString(s)
	s = string(unicode.ToUpper(r)) + s[n:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return
}
