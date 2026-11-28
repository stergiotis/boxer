package jackstay

import (
	"strconv"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The sources the window publishes problems under (ADR-0413 §SD2). Each is
// a condition its producer clears on its next success, except srcFile,
// whose failures are events of the person's own file gestures.
const (
	srcEnv       = "env"
	srcSave      = "save"
	srcSettings  = "settings"
	srcDiscover  = "discover"
	srcStructure = "structure"
	srcStale     = "stale"
	srcSkipped   = "skipped"
	srcFile      = "file"
	srcPlan      = "plan"
)

// newBoard is the board a window holds before Mount attaches the
// instance's; tests that never mount read it.
func newBoard() (b *problems.Board) {
	return problems.NewBoard(AppId, 0, zerolog.Nop())
}

// setStale records what moved under the plan: the list the phase reads,
// and one error on the board naming the tables.
func (inst *App) setStale(items []string) {
	inst.stale = items
	if len(items) == 0 {
		inst.problems.Clear(srcStale)
		return
	}
	inst.problems.Set(srcStale, problems.Problem{Code: "plan_stale",
		Message: "The servers changed under the plan for " + plural(len(items), "table") + "; plan the structure again.",
		Values:  []problems.Value{{Key: "moved", Value: strconv.Itoa(len(items))}},
		Items:   items})
}

// setSkipped records the tables the last comparison or sync left out: a
// partial success, so a warning naming them.
func (inst *App) setSkipped(items []string) {
	inst.skipped = items
	if len(items) == 0 {
		inst.problems.Clear(srcSkipped)
		return
	}
	inst.problems.Set(srcSkipped, problems.Problem{Code: "tables_skipped", Severity: problems.SeverityWarning,
		Message: plural(len(items), "table") + " were left out of the last comparison or sync; the list names each with its reason.",
		Values:  []problems.Value{{Key: "skipped", Value: strconv.Itoa(len(items))}},
		Items:   items})
}

// statusError is the worst error on the board, for get_plan's Error field;
// empty when the board holds none.
func (inst *App) statusError() (msg string) {
	return inst.problems.Snapshot().WorstMessage(problems.SeverityError)
}

// renderStatus is the top panel's status line: the board's chip and the
// last outcome, which the chip draws while it is newer than every record.
func (inst *App) renderStatus() {
	r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: inst.problems.Snapshot(), State: &inst.problemsChip,
		Note: inst.note, NoteAt: inst.noteAt})
	if r.Dismiss != 0 {
		inst.problems.Dismiss(r.Dismiss)
	}
}
