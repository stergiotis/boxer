package chat

// The window's own faults are records on its problem board (ADR-0413): a
// copy or an open that failed, a resume that did not take, a seed that did
// not construct, and the conversation's own conditions — read-only, being
// deleted, ended — and the host offering no model. What a turn did not
// answer and what a tool call refused belong to the transcript and are
// drawn there; the board is for what is wrong with the window itself. The
// status line above the composer draws the board's chip; with nothing on
// the board it shows the last outcome instead.

import (
	"strings"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The board's sources: who publishes a record.
const (
	sourceConversation = "conversation"
	sourceModel        = "model"
	sourceAction       = "action"
	sourceTurn         = "turn"
	sourceImage        = "image"
	sourceResume       = "resume"
	sourceStops        = "stops"
	sourceArtefact     = "artefact"
	sourceWatch        = "watch"
	sourceHandover     = "handover"
	sourceAnalytics    = "analytics"
)

// anchorAnalytics is the Analytics view, where the handovers start.
const anchorAnalytics = "analytics"

// newBoard is the board a window has before Mount, and in tests that never
// mount: only the window reads it.
func newBoard() (b *problems.Board) {
	return problems.NewBoard(ManifestId, 0, zerolog.Nop())
}

// attachBoard takes the host's board for the window in Mount, carrying over
// what was published before it — a seed that did not construct is reported
// in newApp, before there is a mount context.
func (inst *App) attachBoard(mc app.MountContextI) {
	prev := inst.problems
	inst.problems = problems.Attach(mc)
	inst.problems.Adopt(prev)
}

// problemSource scopes a board source to an embedded pane's key so two
// chat panes in one host window never overwrite each other's conditions.
func (inst *App) problemSource(source string) string {
	if inst.embed != nil && inst.embed.key != "" {
		return "chat:" + inst.embed.key + ":" + source
	}
	return source
}

// report records a failure of something the person did: it stays on the
// board until dismissed.
func (inst *App) report(source string, code string, message string, cause error) {
	inst.problems.Report(inst.problemSource(source), problems.Problem{Code: code, Message: message, Cause: cause})
}

// warn records an event that did what was asked with a loss.
func (inst *App) warn(source string, code string, message string) {
	inst.problems.Report(inst.problemSource(source), problems.Problem{Code: code, Severity: problems.SeverityWarning, Message: message})
}

// syncProblems re-states the window's conditions each frame: the board
// keeps a view republished unchanged as it was.
func (inst *App) syncProblems() {
	conv := inst.conv
	srcConv := inst.problemSource(sourceConversation)
	switch {
	case inst.deleting != "" && inst.deleting == conv.id:
		inst.problems.Set(srcConv, problems.Problem{Code: "being_deleted", Severity: problems.SeverityWarning,
			Message: "This conversation is being deleted; nothing more is sent in it. New conversation starts over."})
	case conv.stranded:
		inst.problems.Set(srcConv, problems.Problem{Code: "read_only", Severity: problems.SeverityWarning,
			Message: "This conversation is read-only: it resumed under another prompt, tool set, host limits or confined tier, or was deleted. New conversation starts over."})
	case conv.ended != "":
		inst.problems.Set(srcConv, problems.Problem{Code: "conversation_ended", Severity: problems.SeverityWarning,
			Message: "This conversation was ended: " + conv.ended + ". New conversation starts over."})
	default:
		inst.problems.Clear(srcConv)
	}
	srcModel := inst.problemSource(sourceModel)
	if inst.answered && !inst.model.Configured {
		inst.problems.Set(srcModel, problems.Problem{Code: "no_model",
			Message: "The host offers no model to talk to: " + strings.TrimSuffix(inst.model.Reason, ".") + "."})
	} else if inst.coord != nil {
		lane := inst.laneAhead()
		if h := inst.coord.laneOf(lane).health; h.State == llm.HealthDown || h.State == llm.HealthDegraded {
			msg := "Model lane " + lane + " is " + h.State.String()
			if h.Reason != "" {
				msg += ": " + strings.TrimSuffix(h.Reason, ".")
			}
			inst.problems.Set(srcModel, problems.Problem{Code: "lane_" + h.State.String(), Severity: problems.SeverityWarning, Message: msg + "."})
		} else {
			inst.problems.Clear(srcModel)
		}
	} else {
		inst.problems.Clear(srcModel)
	}
	srcAnalytics := inst.problemSource(sourceAnalytics)
	switch {
	case inst.flow.err != "":
		inst.problems.Set(srcAnalytics, problems.Problem{Code: "flow_error", Severity: problems.SeverityWarning, Message: "Flow view: " + inst.flow.err})
	case inst.ctxView.err != "":
		inst.problems.Set(srcAnalytics, problems.Problem{Code: "context_error", Severity: problems.SeverityWarning, Message: "Context view: " + inst.ctxView.err})
	case inst.surface.err != "":
		inst.problems.Set(srcAnalytics, problems.Problem{Code: "surface_error", Severity: problems.SeverityWarning, Message: "Agent surface view: " + inst.surface.err})
	default:
		inst.problems.Clear(srcAnalytics)
	}
}

// actionCode is the code of a failed action of kind, "chat-open-play"
// giving "open_play_failed".
func actionCode(kind string) (code string) {
	return strings.ReplaceAll(strings.TrimPrefix(kind, "chat-"), "-", "_") + "_failed"
}

// renderStatusLine is the board's chip on the status line, with the last
// outcome note until it ages out: alone over an empty board, after the chip
// while it is newer than every record.
func (inst *App) renderStatusLine() {
	note, shown := inst.noteShown()
	r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: inst.problems.Snapshot(), State: &inst.problemsChip,
		Note: note.text, NoteAt: note.at})
	if r.Dismiss != 0 {
		inst.problems.Dismiss(r.Dismiss)
	}
	if shown {
		// The note ages out without input.
		c.RequestRepaint()
	}
}
