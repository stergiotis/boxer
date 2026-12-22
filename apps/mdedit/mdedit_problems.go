package mdedit

import (
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The window's problem board (ADR-0413). A gesture that did not do what was
// asked — an open, a save, a copy, a hand-over — is an event of its source;
// what a later attempt clears — the snapshot store's connection, the
// listing of its mounts, the autosave, the follow — is a condition. The
// status line draws the board's chip, and the outcome of the last gesture
// that succeeded when the board is empty.
const (
	sourceBus      = "bus"
	sourceFile     = "file"
	sourceLoad     = "load"
	sourceHandOver = "handover"
	sourceLink     = "link"
	sourceFollow   = "follow"
	sourceCopy     = "copy"
	sourceSend     = "send"
	sourceProposal = "proposal"
	sourceAutosave = "autosave"
	sourceRestore  = "restore"
	sourceStore    = "store"
	sourceMounts   = "mounts"
	sourceSnapshot = "snapshot"
	sourceBrowse   = "browse"

	codeNoBus               = "no_bus"
	codeOpenFailed          = "open_failed"
	codeSaveFailed          = "save_failed"
	codeLoadFailed          = "load_failed"
	codeSnapshotUnreadable  = "snapshot_unreadable"
	codeHandOverFailed      = "handover_failed"
	codeUnknownMode         = "unknown_view_mode"
	codeBadLocation         = "bad_location"
	codeLocationNotFound    = "location_not_found"
	codeFollowUnavailable   = "follow_unavailable"
	codeReloadFailed        = "reload_failed"
	codeCopyFailed          = "copy_failed"
	codeSendFailed          = "send_failed"
	codeProposalStale       = "proposal_stale"
	codeAutosaveFailed      = "autosave_failed"
	codeRestoreFailed       = "restore_failed"
	codeRestoreLate         = "restore_late"
	codeStoreUnreachable    = "store_unreachable"
	codeMountsUnlisted      = "mounts_unlisted"
	codeFolderUnlisted      = "folder_unlisted"
	codeSnapshotNotViewable = "snapshot_not_viewable"

	// anchorFiles is the side panel's Files view.
	anchorFiles = "files"
)

// board is the window's board: the instance's from Mount, or one of its
// own for a window that was not mounted (a test). Render goroutine only.
func (inst *App) board() (b *problems.Board) {
	if inst.problems == nil {
		inst.problems = problems.NewBoard(manifest.Id, 0, zerolog.Nop())
	}
	return inst.problems
}

// fail reports a gesture that did not do what was asked. The status line's
// note of an earlier gesture is let go, so it does not reappear once the
// event is dismissed.
func (inst *App) fail(source string, p problems.Problem) {
	inst.setStatus("")
	inst.board().Report(source, p)
}

// noBus reports a gesture this host cannot serve: it gives the window no
// bus. what completes "… needs the app runtime".
func (inst *App) noBus(what string) {
	inst.fail(sourceBus, problems.Problem{Code: codeNoBus, Message: what + " needs the app runtime's bus, which this host does not give the window."})
}

// setStatus lands the outcome of a gesture on the status line; empty
// clears it. Render goroutine only.
func (inst *App) setStatus(status string) {
	inst.status, inst.statusAt = status, time.Now()
}

// renderStatusNote draws the board's chip on the status line with the
// outcome of the last gesture: alone over an empty board, after the chip
// while it is the newer.
func (inst *App) renderStatusNote() {
	inst.problemResult(problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: inst.board().Snapshot(), State: &inst.problemsChip,
		Note: inst.status, NoteAt: inst.statusAt}))
}

// renderFilesBadge draws the count of the Files view's problems, nothing
// when it has none.
func (inst *App) renderFilesBadge() {
	inst.problemResult(problemview.RenderBadge(problemview.Input{Ids: inst.ids, ScopeKey: "files-problems", Problems: inst.board().Snapshot(),
		State: &inst.filesBadge, Anchor: anchorFiles, Title: "Files"}))
}

func (inst *App) problemResult(r problemview.Result) {
	if r.Dismiss != 0 {
		inst.board().Dismiss(r.Dismiss)
	}
}

// reportHandedSnapshot says the snapshot a hand-over named cannot be read:
// the handed text stays on screen, without the snapshot's images.
func (inst *App) reportHandedSnapshot(err error) {
	inst.board().Report(sourceHandOver, problems.Problem{Code: codeSnapshotUnreadable, Severity: problems.SeverityWarning, Cause: err,
		Message: "The handed-over text is shown, but its snapshot cannot be read, so its images are missing."})
}
