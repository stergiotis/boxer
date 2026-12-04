package play

// play_problems.go — the window's problem board (ADR-0413). What is wrong in
// the window — the last run failed, a .sql did not load, a handover was
// refused, a publish did not finish — is published here as records, and the
// status row draws them with problemview's chip in place of the result
// summary. The Diagnostics pane and get_diagnostics are a different thing:
// they describe the statement in the buffer, not the window's faults.

import (
	"context"
	"errors"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The board's sources: each names the producer that owns its records.
const (
	// problemSourceRun is the result the panels draw: a condition the next
	// run that lands replaces.
	problemSourceRun = "run"
	// problemSourceWrite is the last write run (ADR-0181 §SD8 M3).
	problemSourceWrite = "write"
	// problemSourceLoad is the Open… panel: a file or an applet's buffer
	// that did not load.
	problemSourceLoad = "load"
	// problemSourceBundle is the bundle the window follows.
	problemSourceBundle = "bundle"
	// problemSourceOpen is a handover to another window: Open in play,
	// Open in tally, Save as applet.
	problemSourceOpen = "open"
	// problemSourceCopy is a copy to the clipboard.
	problemSourceCopy = "copy"
	// problemSourcePublish is the window's publish of its result.
	problemSourcePublish = "publish"
	// problemSourceSession is the window's data session and its data sets.
	problemSourceSession = "session"
	// problemSourceLaunch is what the opening asked for and did not get.
	problemSourceLaunch = "launch"
)

// problemAnchorDatasets is the Data sets pane, as its keep row's badge
// names it.
const problemAnchorDatasets = "datasets"

// SetProblems hands the window the board its instance publishes to
// (problems.Attach in Mount). A PlayApp built without one keeps a board
// only it reads.
func (inst *PlayApp) SetProblems(b *problems.Board) {
	if b != nil {
		inst.problems = b
	}
}

// SetProblemsChipHidden leaves the status row's chip to the host: a host
// that hands play its board with SetProblems and draws its own chip over
// it hides play's, so one board is not drawn twice. The row then draws its
// outcome note as on an empty board.
func (inst *PlayApp) SetProblemsChipHidden(hidden bool) {
	inst.problemsChipHidden = hidden
}

// Problems is the window's board.
func (inst *PlayApp) Problems() (b *problems.Board) {
	return inst.problems
}

// newPlayBoard is the board a PlayApp starts with, before a host hands it
// the instance's.
func newPlayBoard() (b *problems.Board) {
	return problems.NewBoard(AppId, 0, log.Logger)
}

// runProblemMemo keeps the text of the last run error the board was told
// of, so the advice regexp runs once per failure rather than once per frame.
// Text, not the error value: an error's dynamic type need not be comparable.
type runProblemMemo struct {
	seen bool
	text string
}

// checkRunProblem states the drawn result's failure on the board: a
// condition of the run, which the next run that lands replaces or clears.
// Called once a frame with the frame's snapshot error.
func (inst *PlayApp) checkRunProblem(err error) {
	if inst.problems == nil {
		return
	}
	text := ""
	if err != nil {
		text = err.Error()
	}
	if inst.runProblem.seen && text == inst.runProblem.text {
		return
	}
	inst.runProblem = runProblemMemo{seen: true, text: text}
	if err == nil {
		inst.problems.Clear(problemSourceRun)
		return
	}
	inst.problems.Check(problemSourceRun, err, runProblem(err))
}

// runProblem is a failed run's record: the advice the server's text leaves
// unsaid as its sentence where play knows one, and otherwise the server's
// own text (an empty message takes the cause's). A cancel is a warning: the
// person asked for it.
func runProblem(err error) (p problems.Problem) {
	if errors.Is(err, context.Canceled) {
		p = problems.Problem{Code: "run_cancelled", Severity: problems.SeverityWarning,
			Message: "The run was cancelled before it returned a result. Run again to see one."}
		return
	}
	p = problems.Problem{Code: "query_failed", Severity: problems.SeverityError}
	if advice := runErrorAdvice(err.Error()); advice != "" {
		p.Message = advice + "."
	}
	return
}

// reportProblem records an event of source and clears the outcome note,
// so the success it replaced does not reappear once the event is dismissed.
func (inst *PlayApp) reportProblem(source string, p problems.Problem) {
	inst.setActionNote("")
	if inst.problems != nil {
		inst.problems.Report(source, p)
	}
}

// renderProblemsChip draws the board's chip on the status row, with the
// last action's outcome note when it is newer than every record, and
// applies what the reader did with it. A notice outranks the note, so the
// note is left out while one stands. It reports whether anything was drawn;
// when not, the row draws its summary or notice.
func (inst *PlayApp) renderProblemsChip() (drawn bool) {
	if inst.problemsChipHidden {
		return false
	}
	var note string
	var noteAt time.Time
	if inst.queryNotice() == "" {
		note, noteAt = inst.actionNoteWithTime()
	}
	r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems",
		Problems: inst.problems.Snapshot(), State: &inst.problemsChip, Note: note, NoteAt: noteAt})
	inst.applyProblemResult(r)
	return r.Drawn
}

// renderProblemsBadge draws the count of anchor's records, for a pane's
// header row.
func (inst *PlayApp) renderProblemsBadge(anchor string, title string, state *problemview.State) {
	r := problemview.RenderBadge(problemview.Input{Ids: inst.ids, ScopeKey: "problems-" + anchor,
		Problems: inst.problems.Snapshot(), State: state, Anchor: anchor, Title: title})
	inst.applyProblemResult(r)
}

// applyProblemResult dismisses what the reader dismissed. No record of play
// offers a remedy, so an invoked action is not expected.
func (inst *PlayApp) applyProblemResult(r problemview.Result) {
	if r.Dismiss != 0 && inst.problems != nil {
		inst.problems.Dismiss(r.Dismiss)
	}
}
