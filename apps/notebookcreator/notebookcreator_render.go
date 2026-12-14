package notebookcreator

import (
	"strconv"
	"time"

	"github.com/stergiotis/boxer/apps/notebook"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/linediff"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// The window's texts (keelson-app A5): named so a scene reads them and the
// help book quotes them.
const (
	labelOpenInNotebook = "Open in notebook"
	labelOpening        = "Opening…"
	labelRevert         = "Revert to this revision"
	tipOpenInNotebook   = "Open the notebook window on this text. There it is collected: its records run once and their results are stored beside it in the lading store. That window holds a copy: a later change here does not reach it."
	labelPage           = "Page"
	tipRevert           = "Make this revision the current one again, as a new revision. The revisions after it stay in the list."
	textEmpty           = "The draft is empty."
	textEmptyHow        = "This window is written by an agent, not typed in. Share it with a chat and ask for a notebook: the model writes the text through the window's operations, and each change appears here as a revision you can compare and revert."
	textUnreadable      = "The draft's text cannot be read as a notebook."
	textNoProblems      = "Nothing is listed."
	textNoPane          = "The notebook is drawn in a mounted window; this scene shows the window's other parts."
	textNotRun          = "The records of this revision were not run, so cells with no answer and figures that name nothing are not listed yet. Run live, on the Notebook tab, computes them."
)

func weak(text string) {
	for rt := range c.RichTextLabel(text) {
		rt.Small().Weak()
	}
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + one + "s"
}

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.frameCtx = ctx
	if inst.pane == nil {
		// Drawn without a mount: nothing to poll.
		inst.renderBody(ctx)
		return nil
	}
	busy := inst.poll()
	// What an export came to: a file written, or a page the host drew.
	ex := inst.pane.Exports()
	if ex.Land(ctx) {
		busy = true
	}
	if note := ex.TakeNote(); note != "" {
		inst.mu.Lock()
		inst.noteLocked(note)
		inst.mu.Unlock()
	}
	if busy {
		c.RequestRepaint()
	}
	inst.mirrorPhase()
	inst.renderBody(ctx)
	return nil
}

// renderBody is the window: the status row, then the tabs.
func (inst *App) renderBody(ctx app.FrameContextI) {
	inst.renderStatus(ctx)
	inst.renderTabs(ctx)
}

// renderStatus is the row a person or a scene reads the window's state
// from: the phase, the draft's name and size, the one command, and the
// board's chip with the last outcome.
func (inst *App) renderStatus(ctx app.FrameContextI) {
	r := inst.reading()
	inst.mu.Lock()
	note, noteAt, busy := inst.note, inst.noteAt, inst.busy
	inst.mu.Unlock()
	for range c.HorizontalTop().KeepIter() {
		inst.renderPhase()
		c.Label(inst.d.name).Send()
		if r.text != "" {
			line := "revision " + strconv.Itoa(r.rev) + " · " + plural(lineCount(r.text), "line")
			if r.nb != nil {
				line += " · " + plural(len(r.nb.Cells), "cell") + " · " + plural(len(r.records), "record")
			}
			c.Label(line).Send()
			label := labelOpenInNotebook
			if busy {
				label = labelOpening
			}
			why := inst.whyNoHandOver()
			for range c.EnabledUi(why == "").KeepIter() {
				tip := tipOpenInNotebook
				if why != "" {
					tip = why
				}
				if c.Button(inst.ids.PrepareStr("openInNotebook"), c.Atoms().Text(label).Keep()).Kind(c.ButtonKindPrimary).HoverText(tip).
					SendResp().HasPrimaryClicked() && why == "" {
					inst.handOverGesture(ctx)
				}
			}
		}
	}
	if snap := inst.problems.Snapshot(); !snap.Empty() || note != "" {
		for range c.HorizontalTop().KeepIter() {
			if res := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: snap, State: &inst.chip,
				Note: note, NoteAt: noteAt}); res.Dismiss != 0 {
				inst.problems.Dismiss(res.Dismiss)
			}
		}
	}
	if inst.pane != nil {
		inst.pane.Exports().RenderJobRow()
	}
	c.Separator().Send()
}

// whyNoHandOver is why the text cannot be handed to a notebook window now,
// "" when it can.
func (inst *App) whyNoHandOver() (why string) {
	inst.mu.Lock()
	busy := inst.busy
	inst.mu.Unlock()
	switch {
	case inst.reading().text == "":
		return textEmpty
	case inst.bus == nil:
		return "This host gives the window no bus to open another window through."
	case busy:
		return "The notebook window is being opened."
	}
	return ""
}

// handOverGesture opens the notebook window on the text as the person:
// through the host where it serves the catalog, else directly.
func (inst *App) handOverGesture(ctx app.FrameContextI) {
	if _, gErr := appops.Gesture[appops.None, appops.None](ctx, opOpenInNotebook, appops.None{}); gErr != nil {
		if oErr := inst.openInNotebook(); oErr != nil {
			inst.problems.Report(sourceHandOver, problems.Problem{Code: codeHandOverFailed, Cause: oErr, Message: "The notebook window was not opened."})
		}
	}
}

// RenderMenus is the window's menu, in the menu bar the host draws: the
// ways the notebook leaves the window (keelson-ux C1, rare commands are
// the menu bar's). Every item is listed in every state; one that does not
// apply is greyed with the reason in its hover (C4).
func (inst *App) RenderMenus(ctx app.FrameContextI) {
	for range c.MenuButton(atomsMenuNotebook).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-notebook")) {
			why := inst.whyNoHandOver()
			tip := tipOpenInNotebook
			if why != "" {
				tip = why
			}
			for range c.EnabledUi(why == "").KeepIter() {
				if c.Button(inst.ids.PrepareStr("open"), c.Atoms().Text(labelOpenInNotebook).Keep()).HoverText(tip).SendResp().HasPrimaryClicked() && why == "" {
					inst.handOverGesture(ctx)
				}
			}
			c.Separator().Send()
			if inst.pane != nil {
				inst.pane.Exports().RenderMenu(inst.d.name)
			}
		}
	}
}

var atomsMenuNotebook = c.Atoms().Text("Notebook").Keep()

// The dock's tabs (keelson-ux C1: a switch between views is the dock's),
// and the page the notebook is exported as, a tab that opens and closes.
const (
	tabNotebook  = uint64(viewNotebook) + 1
	tabSource    = uint64(viewSource) + 1
	tabRevisions = uint64(viewRevisions) + 1
	tabProblems  = uint64(viewProblems) + 1
	tabPage      = tabProblems + 1
)

func (inst *App) renderTabs(ctx app.FrameContextI) {
	r := inst.reading()
	listed := inst.listed()
	problemsLabel := "Problems"
	if listed > 0 {
		problemsLabel += " (" + strconv.Itoa(listed) + ")"
	}
	revisionsLabel := "Revisions"
	if n := len(inst.d.revs); n > 0 {
		revisionsLabel += " (" + strconv.Itoa(n) + ")"
	}
	for dock := range c.DockArea(inst.ids.PrepareStr("tabs")) {
		dock.InitRoot(tabNotebook, tabSource, tabRevisions, tabProblems, tabPage)
		var ex *notebook.Exports
		if inst.pane != nil {
			ex = inst.pane.Exports()
			if ex.PageShown() && dock.CloseRequested(tabPage) {
				ex.ClosePage()
			}
		}
		switch {
		case ex != nil && ex.PageWantsFront():
			dock.ActivateTab(tabPage)
		case inst.raise:
			dock.ActivateTab(uint64(inst.view) + 1)
		}
		inst.raise = false
		for range dock.Tab(tabNotebook, "Notebook") {
			switch {
			case r.text == "":
				c.Label(textEmpty).Send()
				c.Label(textEmptyHow).Wrap().Send()
			case r.nb == nil:
				// The board holds why, in the status row.
				c.Label(textUnreadable).Wrap().Send()
				weak(r.readErr)
			case inst.pane != nil:
				_ = inst.pane.Frame(ctx)
			default:
				// A scene drawn without a mount (the widget tour).
				weak(textNoPane)
			}
		}
		for range dock.Tab(tabSource, "Source") {
			if r.text == "" {
				weak(textEmpty)
				break
			}
			if inst.srcRev != r.rev {
				inst.srcRev, inst.srcJob, inst.srcOk = r.rev, codeview.BuildMarkdownLex(r.text), true
			}
			if inst.srcOk {
				c.CodeView(inst.ids.PrepareStr("source"), inst.srcJob).Send()
			}
		}
		for range dock.Tab(tabRevisions, revisionsLabel) {
			inst.renderRevisions(ctx)
		}
		for range dock.Tab(tabProblems, problemsLabel) {
			inst.renderProblems()
		}
		if ex != nil && ex.PageShown() {
			dock.Closable(tabPage)
			// The tab scrolls its page itself, and not at all while it
			// shows one cell alone.
			for range dock.TabNoScroll(tabPage, labelPage) {
				ex.FramePage(ctx)
			}
		}
	}
}

// listed counts what the check lists for the head.
func (inst *App) listed() (n int) {
	r := inst.reading()
	n = len(r.problems) + len(r.findings)
	if inst.pane != nil {
		if st := inst.pane.State(); st.Reading == "live" {
			n += len(st.Refused) + len(st.Problems)
		}
	}
	return
}

// revLabel says what made a revision, as the list reads.
func revLabel(r revision) (s string) {
	switch r.Source {
	case revSourceRevert:
		s = "reverted to r" + strconv.Itoa(r.RevertedTo)
	case revSourceOpened:
		s = "opened"
	default:
		s = "written"
		if r.Note != "" {
			s = r.Note
		}
	}
	if r.By != "" && r.By != "person" {
		s += " · " + r.By
	} else if r.By == "person" {
		s += " · you"
	}
	switch {
	case r.First > 0 && r.First == r.Last:
		s += " · line " + strconv.Itoa(r.First)
	case r.First > 0:
		s += " · lines " + strconv.Itoa(r.First) + "–" + strconv.Itoa(r.Last)
	}
	return
}

// diffOf is revision revs[i]'s diff against the one before it, built once
// per selection.
func (inst *App) diffOf(i int) []linediff.Line {
	r := inst.d.revs[i]
	if inst.diffKey != r.N || inst.diff == nil {
		inst.diffKey, inst.diff = r.N, linediff.Diff(inst.d.before(i), r.Text)
	}
	return inst.diff
}

// renderRevisions is the revision list, newest first: a click on one shows
// what it changed, and offers to make it current again.
func (inst *App) renderRevisions(ctx app.FrameContextI) {
	revs := inst.d.revs
	if len(revs) == 0 {
		weak("No revision yet.")
		return
	}
	head, _ := inst.d.head()
	for i := len(revs) - 1; i >= 0; i-- {
		r := revs[i]
		label := "r" + strconv.Itoa(r.N) + " · " + revLabel(r) + " · " + time.UnixMilli(r.AtMs).Format("15:04:05")
		if r.N == head {
			label += " · current"
		}
		for range c.IdScope(inst.ids.PrepareSeq(uint64(r.N))) {
			if c.Button(inst.ids.PrepareStr("rev"), c.Atoms().Text(label).Keep()).Frame(false).
				Selected(inst.selected == r.N).SendResp().HasPrimaryClicked() {
				if inst.selected == r.N {
					inst.selected = 0
				} else {
					inst.selected = r.N
				}
			}
			if inst.selected != r.N {
				continue
			}
			d := inst.diffOf(i)
			add, del := linediff.Counts(d)
			weak("+" + strconv.Itoa(add) + " −" + strconv.Itoa(del) + " against the revision before it")
			linediff.New(d).Send()
			if r.N != head {
				if c.Button(inst.ids.PrepareStr("revert"), c.Atoms().Text(labelRevert).Keep()).HoverText(tipRevert).SendResp().HasPrimaryClicked() {
					inst.revertGesture(ctx, r.N)
				}
			}
			c.Separator().Horizontal().Send()
		}
	}
}

// revertGesture is the Revert button: through the catalog where a host
// serves it, so the command log sees the click as the person's, and
// directly otherwise (ADR-0269 §SD8).
func (inst *App) revertGesture(ctx app.FrameContextI, to int) {
	if ctx != nil {
		if _, err := appops.Gesture[RevertArgs, Written](ctx, opRevertDraft, RevertArgs{Revision: int32(to)}); err == nil {
			inst.selected = 0
			return
		}
	}
	if _, err := inst.d.revert(to, "person"); err != nil {
		inst.problems.Report(sourceDraft, problems.Problem{Code: codeRevertFailed, Cause: err, Message: "The draft was not reverted to this revision."})
		return
	}
	inst.selected = 0
	inst.headMoved()
}

// renderProblems is what the check lists, in the order it is cured: the
// text, then what a run showed, then the markdown's lint.
func (inst *App) renderProblems() {
	r := inst.reading()
	if r.text == "" {
		weak(textEmpty)
		return
	}
	list := func(head string, tip string, lines []string) {
		if len(lines) == 0 {
			return
		}
		sectionhead.New(head).Tip(tip).Send()
		for _, l := range lines {
			c.Label(l).Wrap().Send()
		}
	}
	list("The text", "What is wrong with the text as a notebook, found with no server asked.", r.problems)
	live := false
	var refused, unmatched []string
	if inst.pane != nil {
		st := inst.pane.State()
		live = st.Reading == "live"
		if live {
			refused, unmatched = st.Refused, st.Problems
		}
		if st.Refusal != "" && r.nb != nil && len(r.records) > 0 {
			list("Not run", "Why the records may not run live.", []string{st.Refusal})
		}
	}
	list("Cells with no answer", "A presentation cell picks and names columns of one record. A filter, an order or an expression belongs in a record.", refused)
	list("The text and the records", "What the text names that the computed records do not hold.", unmatched)
	list("Markdown", "Lint findings about the markdown, as line:column rule message.", findingLines(r))
	switch {
	case !live && r.nb != nil:
		weak(textNotRun)
	case inst.listed() == 0:
		weak(textNoProblems)
	}
}
