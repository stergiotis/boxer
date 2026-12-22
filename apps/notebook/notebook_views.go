package notebook

import (
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/lazypane"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/linediff"
)

// viewE is one of the window's views of the notebook. The notebook itself is
// always there; the others are opened from the View menu and closed from
// their tab.
type viewE uint8

const (
	viewNotebook viewE = iota
	viewOutline
	viewChanges
	viewSource
	viewQueries
	viewPage

	viewCount
)

// menuViews are the views the View menu opens and closes, in its order: what
// stands beside the notebook, then what takes its place.
var menuViews = []viewE{viewOutline, viewChanges, viewSource, viewQueries, viewPage}

func (inst viewE) String() string {
	switch inst {
	case viewOutline:
		return "outline"
	case viewChanges:
		return "changes"
	case viewSource:
		return "source"
	case viewQueries:
		return "queries"
	case viewPage:
		return "page"
	}
	return "notebook"
}

func (inst viewE) label() string {
	switch inst {
	case viewOutline:
		return "Outline"
	case viewChanges:
		return "Changes"
	case viewSource:
		return "Source"
	case viewQueries:
		return "Queries in play"
	case viewPage:
		return labelPage
	}
	return "Notebook"
}

func (inst viewE) tip() string {
	switch inst {
	case viewOutline:
		return "The headings and queries, beside the notebook. A click goes there."
	case viewChanges:
		return "Every revision with who wrote it and what it changed. An earlier one can be put back."
	case viewSource:
		return "The notebook's markdown as one text, to read or to edit. Charts, tables and recordings are changed here."
	case viewQueries:
		return "The queries as one buffer in play, to work on their results. Use these queries writes them back."
	case viewPage:
		return tipExportHTML
	}
	return ""
}

// viewNamed is the view of that name.
func viewNamed(name string) (v viewE, ok bool) {
	for v = range viewCount {
		if v.String() == name {
			return v, true
		}
	}
	return 0, false
}

// viewsState is which views are open, and what each holds.
type viewsState struct {
	shown [viewCount]bool
	// raise is a view whose tab is brought forward in the next frame; raised
	// says there is one.
	raise  viewE
	raised bool

	source  sourceView
	outline outlineView
	changes changesView
}

func newViews() (v viewsState) {
	v.shown[viewNotebook] = true
	v.source.pane = lazypane.New("notebook-source", viewSource.label())
	return
}

// show opens a view and brings it forward.
func (inst *viewsState) show(v viewE) {
	inst.shown[v] = true
	inst.raise, inst.raised = v, true
}

// open are the views that are open, by name.
func (inst *viewsState) open() (names []string) {
	for v, on := range inst.shown {
		if on {
			names = append(names, viewE(v).String())
		}
	}
	return
}

// toggleView opens or closes a view.
func (inst *App) toggleView(v viewE, on bool) {
	switch {
	case v == viewNotebook || on:
		if v == viewPage {
			inst.page.show()
		}
		inst.views.show(v)
	default:
		if v == viewPage {
			inst.page.close()
		}
		if v == viewSource && inst.views.source.dirty() {
			inst.applySource()
			if inst.views.source.dirty() {
				return // it says why
			}
		}
		inst.views.shown[v] = false
	}
}

// tabOf is the dock's id of a view.
func tabOf(v viewE) uint64 { return uint64(v) + 1 }

// sideShare is the part of the width the notebook keeps beside the outline
// and the changes.
const sideShare = 0.7

// renderViews draws the views that are open as the dock's tabs (keelson-ux
// C1): the notebook with what can take its place, and beside it the outline
// and the changes.
func (inst *App) renderViews(ctx app.FrameContextI) (err error) {
	vs := &inst.views
	for dock := range c.DockArea(inst.ids.PrepareStr("views")) {
		root := dock.InitRoot(tabOf(viewNotebook), tabOf(viewSource), tabOf(viewQueries), tabOf(viewPage))
		_ = dock.Split(root, c.DockRight, sideShare, tabOf(viewOutline), tabOf(viewChanges))
		for _, v := range menuViews {
			if vs.shown[v] && dock.CloseRequested(tabOf(v)) {
				inst.toggleView(v, false)
			}
		}
		// The page may have been closed or opened by itself.
		vs.shown[viewPage] = inst.page.shown
		if inst.page.wantsFront() {
			vs.show(viewPage)
		}
		if vs.raised {
			vs.raised = false
			dock.ActivateTab(tabOf(vs.raise))
		}
		dock.HideTabBarWhenAlone(tabOf(viewNotebook))
		for range dock.TabNoScroll(tabOf(viewNotebook), viewNotebook.label()) {
			inst.renderNotebook()
		}
		for _, v := range menuViews {
			if !vs.shown[v] {
				continue
			}
			dock.Closable(tabOf(v))
			tab := dock.TabNoScroll(tabOf(v), v.label())
			if v == viewOutline || v == viewChanges {
				tab = dock.Tab(tabOf(v), v.label())
			}
			for range tab {
				for range c.IdScope(inst.ids.PrepareStr("view-" + v.String())) {
					switch v {
					case viewOutline:
						inst.renderOutline()
					case viewChanges:
						inst.renderChanges(ctx)
					case viewSource:
						inst.renderSource()
					case viewQueries:
						err = inst.renderQueries(ctx)
					case viewPage:
						inst.renderPage(ctx)
					}
				}
			}
		}
	}
	return
}

// The size the notebook is laid out at until its pane was measured.
const (
	fallbackPaneW = 900
	fallbackPaneH = 560
)

func (inst *App) renderNotebook() {
	w, h, ok := c.CapturePaneSize(inst.ids.ProbeSeq("notebook-pane"))
	if !ok {
		w, h = fallbackPaneW, fallbackPaneH
	}
	if inst.nb == nil {
		// The board holds why, in the row above.
		c.Label("The text could not be read as a notebook. Change it in the Source view.").Wrap().Send()
		return
	}
	inst.cells.Render(w, h)
}

// Queries in play.

const (
	labelUseQueries = "Use these queries"
	tipUseQueries   = "Write the buffer's statements into the notebook's queries. Text, charts and queries you left alone stay as they are."
	whySameQueries  = "The buffer holds the notebook's queries as they are."
)

func (inst *App) renderQueries(ctx app.FrameContextI) (err error) {
	inst.ensurePlay()
	if inst.inner == nil {
		c.Label("The notebook's queries cannot be read as one buffer; the row above says why.").Wrap().Send()
		return
	}
	sql := inst.inner.BufferSql()
	same := inst.innerSame.is(sql, inst.textKey, func() bool {
		text, sErr := mdnotebook.SetRecords(inst.nb, sql, "")
		return sErr == nil && string(text) == string(inst.doc.text)
	})
	tip := tipUseQueries
	if same {
		tip = whySameQueries
	}
	for range c.HorizontalWrapped().KeepIter() {
		for range c.EnabledUi(!same).KeepIter() {
			if c.Button(inst.ids.PrepareStr("useQueries"), c.Atoms().Text(labelUseQueries).Keep()).Extend().HoverText(tip).
				SendResp().HasPrimaryClicked() && !same {
				gesture(ctx, opSetRecords, SetRecordsArgs{Sql: sql}, func() {
					changed, tErr := inst.setRecords(thePerson, sql, "")
					inst.noteUsedQueries(changed, tErr)
				})
			}
		}
		weakLabel("What you change here reaches the notebook when you press it.")
	}
	return inst.inner.Frame(ctx)
}

// sameMemo remembers one answer about a buffer and a text.
type sameMemo struct {
	sql, key string
	asked    bool
	same     bool
}

func (inst *sameMemo) is(sql string, key string, ask func() bool) bool {
	if !inst.asked || inst.sql != sql || inst.key != key {
		*inst = sameMemo{sql: sql, key: key, asked: true, same: ask()}
	}
	return inst.same
}

func (inst *App) noteUsedQueries(changed bool, err error) {
	switch {
	case err != nil:
		inst.fail(sourceTakeBack, problems.Problem{Code: codeNotTakenBack, Cause: err,
			Message: "The notebook's queries were not changed. Change the query the cause names and use the buffer again."})
	case changed:
		inst.setNote("The notebook has the buffer's queries now.")
	default:
		inst.setNote("The buffer holds the notebook's queries as they are; nothing changed.")
	}
}

// The outline.

// outlineRow is a heading or a query of the notebook.
type outlineRow struct {
	key   uint64
	cell  int
	level int
	text  string
	query bool
}

type outlineView struct {
	rows []outlineRow
	of   *mdnotebook.Notebook
}

// outlineOf lists the headings of the text cells and the queries, in order.
// It reads the notebook's text once: O(bytes).
func outlineOf(nb *mdnotebook.Notebook, keys []uint64) (rows []outlineRow) {
	level := 0
	for i := range nb.Cells {
		switch nb.Cells[i].Kind {
		case mdnotebook.CellKindRecord:
			rows = append(rows, outlineRow{key: keys[i], cell: i, level: level + 1, text: nb.Cells[i].Name, query: true})
		case mdnotebook.CellKindProse:
			fence := ""
			for line := range strings.Lines(nb.Text(i)) {
				line = strings.TrimSpace(line)
				if fence != "" {
					if strings.HasPrefix(line, fence) {
						fence = ""
					}
					continue
				}
				if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
					fence = line[:3]
					continue
				}
				text := strings.TrimLeft(line, "#")
				n := len(line) - len(text)
				if n == 0 || n > 6 || !strings.HasPrefix(text, " ") {
					continue
				}
				level = n
				rows = append(rows, outlineRow{key: keys[i], cell: i, level: n, text: strings.TrimSpace(strings.TrimRight(text, "# "))})
			}
		}
	}
	return
}

const outlineIndent = 12

func (inst *App) renderOutline() {
	if inst.nb == nil {
		small("The text is not a notebook.")
		return
	}
	ol := &inst.views.outline
	if ol.of != inst.nb {
		ol.rows, ol.of = outlineOf(inst.nb, inst.cells.keys), inst.nb
	}
	if len(ol.rows) == 0 {
		small("The notebook has no heading and no query yet.")
		return
	}
	top := 6
	for _, r := range ol.rows {
		top = min(top, r.level)
	}
	for i, r := range ol.rows {
		for range c.Horizontal().KeepIter() {
			if r.level > top {
				c.AddSpace(float32(outlineIndent * (r.level - top)))
			}
			b := c.Button(inst.ids.PrepareSeq(uint64(i)), c.Atoms().Text(r.text).Keep()).Kind(c.ButtonKindGhost).Small().Selected(r.key == inst.cells.selected).Truncate().HoverText(r.text)
			if b.SendResp().HasPrimaryClicked() {
				inst.views.show(viewNotebook)
				inst.cells.goTo(r.key)
			}
			if r.query && r.cell < len(inst.cells.cells) {
				if qs := inst.cells.cells[r.cell]; qs.state != queryCurrent {
					small(qs.state.String())
				}
			}
		}
	}
}

// The changes.

type changesView struct {
	// open is the revision whose difference is shown, 0 for none; diff is
	// that difference.
	open int
	diff []linediff.Line
	of   int
}

// changesListed bounds the revisions the list shows.
const changesListed = 60

func (inst *App) renderChanges(ctx app.FrameContextI) {
	revs := inst.cells.draft.Revs
	if len(revs) == 0 {
		small("Nothing was written yet.")
		return
	}
	cv := &inst.views.changes
	head := inst.cells.revision()
	first := max(0, len(revs)-changesListed)
	for i := len(revs) - 1; i >= first; i-- {
		r := revs[i]
		for range c.IdScope(inst.ids.PrepareSeq(uint64(r.N))) {
			title := clock(time.UnixMilli(r.AtMs)) + " · " + revisionTitle(r)
			if c.Button(inst.ids.PrepareStr("rev"), c.Atoms().Text(title).Keep()).Kind(c.ButtonKindGhost).Selected(cv.open == r.N).
				HoverText(revisionTip(r)).Truncate().SendResp().HasPrimaryClicked() {
				if cv.open == r.N {
					cv.open = 0
				} else {
					cv.open = r.N
				}
			}
			if cv.open != r.N {
				continue
			}
			if cv.of != r.N || cv.diff == nil {
				cv.of, cv.diff = r.N, linediff.Diff(inst.cells.draft.Before(i), r.Text)
			}
			if r.Source == nbdraft.SourceOpened && i == 0 {
				small("The text the window was opened on.")
			} else {
				linediff.New(cv.diff).MaxShown(diffLines).Send()
			}
			if r.N == head {
				small("This is the notebook as it is now.")
			} else if c.Button(inst.ids.PrepareStr("putBack"), c.Atoms().Text("Go back to this").Keep()).Small().Extend().
				HoverText("Make the whole notebook read as it did then, as a new change. The changes since stay in this list.").SendResp().HasPrimaryClicked() {
				n := r.N
				gesture(ctx, opRevertDraft, nbdraft.RevertArgs{Revision: int32(n)}, func() {
					if err := inst.revertTo(thePerson, n); err != nil {
						inst.setNote("Nothing was changed: " + errorBrief(err) + ".")
					}
				})
			}
		}
	}
	if first > 0 {
		small("The last " + strconv.Itoa(changesListed) + " of " + strconv.Itoa(len(revs)) + " changes.")
	}
}

// revertTo makes an earlier revision's text the notebook's, as w's.
func (inst *App) revertTo(w writer, n int) (err error) {
	if inst.nb == nil {
		return app.RefuseOperation("no notebook is open")
	}
	if !w.agent {
		if err = inst.settleTyping(); err != nil {
			return
		}
	}
	return inst.cells.settleText(func() error { return inst.cells.sheet.revertTo(w, n) })
}

// revisionTitle says what a revision did, and whose it is.
func revisionTitle(r nbdraft.Revision) (s string) {
	switch {
	case r.Source == nbdraft.SourceOpened:
		return "opened"
	case r.Source == nbdraft.SourceRevert && r.RevertedTo > 0:
		s = "back to change " + strconv.Itoa(r.RevertedTo)
	case r.Source == nbdraft.SourceRevert:
		s = "taken back"
	case r.Note != "":
		s = r.Note
	default:
		s = "edited"
	}
	if len(r.Cells) == 1 {
		s += ": " + r.Cells[0]
	} else if len(r.Cells) > 1 {
		s += ": " + strconv.Itoa(len(r.Cells)) + " cells"
	}
	if r.By == writerPerson {
		return "You · " + s
	}
	if r.By != "" {
		return "An agent · " + s
	}
	return
}

func revisionTip(r nbdraft.Revision) (tip string) {
	tip = "Change " + strconv.Itoa(r.N)
	if r.By != "" && r.By != writerPerson {
		tip += " by " + r.By
	}
	for i, name := range r.Cells {
		if i == 12 {
			tip += "\n…"
			break
		}
		tip += "\n" + name
	}
	return
}

// The source.

// sourceView is the notebook's text in an editor. It follows the notebook
// until the person types; what they typed reaches it by Apply.
type sourceView struct {
	pane *lazypane.Pane
	// buf is the editor's text and base the notebook's it was taken from.
	buf, base string
	// rebind says buf was changed under the editor.
	rebind bool
	// over says the person was told that the notebook changed since base.
	over bool
	// job colours the text jobOf.
	job    typed.RetainedFffiHolderTyped[c.CodeViewJobS]
	jobOf  string
	jobSet bool
}

// dirty says the editor holds a text the notebook does not have yet.
func (inst *sourceView) dirty() bool { return inst.buf != inst.base }

// drop lets what was typed go; the editor takes the notebook's text again.
func (inst *sourceView) drop() {
	inst.buf, inst.base, inst.over, inst.rebind = "", "", false, true
}

// follow gives the editor the notebook's text while nothing is typed.
func (inst *sourceView) follow(text string) {
	if inst.dirty() || inst.buf == text {
		return
	}
	inst.buf, inst.base, inst.over, inst.rebind = text, text, false, true
}

const (
	labelApply   = "Apply"
	labelOver    = "Apply over it"
	labelDiscard = "Discard"
	// sourceColourMax bounds the text that is coloured: it is read on the
	// frame after each key.
	sourceColourMax = 128 << 10
	// sourceChrome is what the row above the editor takes of the pane.
	sourceChrome = 40
	fallbackRow  = 15
)

func (inst *App) renderSource() {
	sv := &inst.views.source
	text := string(inst.doc.text)
	sv.follow(text)
	if sv.pane.Skip() {
		return
	}
	dirty := sv.dirty()
	moved := dirty && sv.base != text
	for range c.HorizontalWrapped().KeepIter() {
		label, kind := labelApply, c.ButtonKindSecondary
		if moved {
			label = labelOver
		}
		for range c.EnabledUi(dirty).KeepIter() {
			if c.Button(inst.ids.PrepareStr("apply"), c.Atoms().Text(label).Keep()).Kind(kind).Extend().HoverText("Make this text the notebook's. Results whose query did not change stay.").
				SendResp().HasPrimaryClicked() && dirty {
				sv.over = moved
				inst.applySource()
			}
			if c.Button(inst.ids.PrepareStr("discard"), c.Atoms().Text(labelDiscard).Keep()).Kind(c.ButtonKindGhost).Extend().HoverText("Go back to the notebook's text.").
				SendResp().HasPrimaryClicked() && dirty {
				sv.drop()
				sv.follow(text)
			}
		}
		switch {
		case moved:
			toned(styletokens.WarningDefault, "The notebook changed since you began to edit here. Applying puts this text in place of those changes.")
		case dirty:
			small("Not in the notebook yet.")
		default:
			small("Edit the text here; Apply makes it the notebook's.")
		}
	}
	w, h, ok := c.CapturePaneSize(inst.ids.ProbeSeq("source-pane"))
	if !ok {
		w, h = fallbackPaneW, fallbackPaneH-sourceChrome
	}
	if len(sv.buf) <= sourceColourMax && (!sv.jobSet || sv.jobOf != sv.buf) {
		sv.job, sv.jobOf, sv.jobSet = codeview.BuildMarkdownLex(sv.buf), sv.buf, true
	}
	for range c.ScrollArea().Hscroll(true).Vscroll(true).AutoShrink(false, false).KeepIter() {
		ed := c.TextEdit(inst.ids.PrepareStr("editor"), sv.buf, true).CodeEditor().AccessibleName("Notebook source").
			DesiredWidth(max(w-16, 1)).DesiredRows(uint32(max(h/fallbackRow, 4)))
		if len(sv.buf) <= sourceColourMax {
			ed = ed.HighlightJob(sv.job)
		}
		ed.SendRespVal(&sv.buf)
		if sv.rebind {
			sv.rebind = false
			c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&sv.buf)
		}
	}
}

// applySource makes the editor's text the notebook's, as the person's. What
// changed in the notebook meanwhile is written over only when the person said
// so.
func (inst *App) applySource() {
	sv := &inst.views.source
	err := func() error {
		if inst.nb != nil && !inst.cells.closeCell() {
			return eh.Errorf("the cell being edited in the notebook could not be closed")
		}
		if sv.base != string(inst.doc.text) && !sv.over {
			return eh.Errorf("the notebook changed since you began to edit here; Apply over it, or Discard")
		}
		text := sv.buf
		if _, tErr := inst.setText(thePerson, []byte(text), "edited in the source"); tErr != nil {
			return tErr
		}
		sv.base, sv.buf, sv.over, sv.rebind = string(inst.doc.text), string(inst.doc.text), false, true
		inst.cells.loadText(inst.cells.selected)
		return nil
	}()
	if err != nil {
		inst.setNote("The source was not applied: " + errorBrief(err) + ".")
	}
}
