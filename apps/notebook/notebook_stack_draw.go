package notebook

import (
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/linediff"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sqleditor"
)

// Measures of the cell stack, in points.
const (
	// marginWidth is the room beside the cells for what is said of them, in
	// a window at least marginFrom wide; a narrower one says it above the
	// cell.
	marginWidth = 250
	marginFrom  = 900
	// proseWidth bounds a line of prose, and docWidth a table or a chart.
	proseWidth = 700
	docWidth   = 1100
	// outdatedOpacity dims a result that is not what the text would give.
	outdatedOpacity = 0.55
	// diffLines bounds a comparison of two texts of a cell.
	diffLines = 40
	// statementPreview bounds the line a folded query is.
	statementPreview = 90
)

func small(text string) {
	c.LabelAtoms(c.Atoms().BeginRichText(text).Small().Weak().End().Keep()).Wrap().Send()
}

// toned is a line whose state wants to be seen: a mark in the tone before
// text in the body colour.
func toned(tone styletokens.RGBA8, text string) {
	c.LabelAtoms(c.Atoms().
		BeginRichTextColored(color.Hex(tone.AsHex()), color.Transparent, "● ").Small().End().
		BeginRichText(text).Small().End().Keep()).Wrap().Send()
}

// clock is a time as the person reads it: of today by the clock, before that
// with its day.
func clock(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	at = at.Local()
	if y, m, d := time.Now().Date(); at.Year() == y && at.Month() == m && at.Day() == d {
		return at.Format("15:04")
	}
	return at.Format("2 Jan 15:04")
}

func ofTime(at time.Time) string {
	if t := clock(at); t != "" {
		return " (" + t + ")"
	}
	return ""
}

// stateLine says where a cell's result stands: own for the query's own cell,
// not for one that reads it. Nothing is said of a chart that is current.
func stateLine(qs queryState, own bool) (text string, tone styletokens.RGBA8, wants bool) {
	before := ""
	if qs.shown {
		before = " This is from before" + ofTime(qs.at) + "."
		if own {
			before = " Its result is from before" + ofTime(qs.at) + "."
		}
	}
	warn, neutral := styletokens.WarningDefault, styletokens.NeutralBorderDefault
	switch qs.state {
	case queryCurrent:
		if !own || !qs.shown {
			return
		}
		text = countOf(int(qs.rows), "row", "rows")
		if t := clock(qs.at); t != "" {
			text += " · " + t
		}
		if qs.run == 0 {
			text += " · stored"
		}
		return text, neutral, false
	case queryReading:
		return "Reading the stored result…", neutral, false
	case queryNotRun:
		return "Not run yet.", neutral, true
	case queryEdited:
		if own {
			return "Edited." + before, warn, true
		}
		return qs.name + " was edited." + before, warn, true
	case queryReadsEdited:
		return qs.edited + " changed." + before, warn, true
	case queryRunning:
		return "Running…", styletokens.AccentDefault, true
	case queryFailed:
		if own {
			return "Failed." + before, styletokens.ErrorDefault, true
		}
		return qs.name + " failed." + before, styletokens.ErrorDefault, true
	case queryRefused:
		if own {
			return "Cannot run." + before, styletokens.ErrorDefault, true
		}
		return qs.name + " cannot run." + before, styletokens.ErrorDefault, true
	}
	return
}

// Render draws the notebook in a scroll area of the given size.
func (inst *cellStack) Render(width float32, height float32) {
	sm := c.CurrentApplicationState.StateManager
	for range c.IdScope(inst.ids.PrepareStr("cell-stack")) {
		if inst.nb == nil {
			break
		}
		inst.applyKeys()
		inst.measure(width)
		anchor := inst.open
		if anchor == 0 {
			anchor = inst.selected
		}
		// Derived here: a slot depends on the scope it is asked for in.
		view := inst.ids.ProbeSeq("view")
		inst.place.begin(sm.GetUiRect, view, height, anchor)
		// A click anywhere is one this empty frame was not under.
		away := c.Frame(inst.ids.PrepareStr("away"))
		inst.place.click = sm.GetResponseByIdRaw(away.Id()).HasClickedElsewhere()
		for range away.KeepIter() {
		}
		c.CaptureUiAvailableRect(view)
		frame := c.Frame(inst.ids.PrepareStr("keys")).CaptureKeys(uint64(cellKeyMask))
		inst.keysFrame = frame.Id()
		for range frame.KeepIter() {
			for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).Animated(false).MaxHeight(height).KeepIter() {
				if inst.view.Notebook() == nil {
					small("Reading the notebook…")
				}
				inst.readText()
				ev := inst.view.Render()
				for _, v := range ev.Vals {
					if i := cellOfRecord(inst.nb, v.Record); i >= 0 {
						inst.unfold(inst.keys[i])
						inst.want = wantedGesture{kind: gestureSelect, key: inst.keys[i], scroll: true}
					}
				}
				inst.renderEnd()
			}
		}
		inst.apply()
	}
}

// measure divides the width between the cells and the margin beside them.
func (inst *cellStack) measure(width float32) {
	inst.marginW = 0
	if width >= marginFrom {
		inst.marginW = marginWidth
	}
	inst.docW = min(width-inst.marginW-48, docWidth)
}

// readText has the editor of the selected text cell hold what the cell says
// now: a write or a result that landed changed it while it was not open.
func (inst *cellStack) readText() {
	if inst.openKey() != 0 || inst.textKey == 0 {
		return
	}
	if i := inst.indexOf(inst.textKey); i < 0 || inst.nb.Cells[i].Kind != mdnotebook.CellKindProse {
		inst.textKey = 0
	} else if text := inst.shownText(i); text != inst.textWas {
		inst.textWas = text
		inst.text.SetSource(text)
	}
}

// figureHover says where a figure in a sentence comes from.
func (inst *cellStack) figureHover(url string) string {
	record, column, ok := mdnotebook.ParseVal(url)
	if !ok {
		return ""
	}
	h, held := inst.held[record]
	if !held {
		return column + " of the query " + record + ", which was not run yet"
	}
	return column + " of the query " + record + ofTime(h.at)
}

// renderCell draws one cell with what is said of it: a rule along the left
// edge says it is selected or open, and takes the same room when it is
// neither.
func (inst *cellStack) renderCell(i int, draw func()) {
	if i >= len(inst.keys) {
		return // the text is ahead of what is drawn, for a frame
	}
	key := inst.keys[i]
	for range c.IdScope(inst.ids.PrepareSeq(key)) {
		seq, endSeq := inst.ids.ProbeSeq("cell"), inst.ids.ProbeSeq("cell-end")
		c.UiKeepPlace(seq, key == inst.place.anchor)
		c.CaptureUiAvailableRect(seq)
		height, far := inst.place.standIn(key)
		far = far && key != inst.open && key != inst.textKey && !inst.addingBefore(key) && key != inst.clashAt && !inst.suggestedAt(key)
		inst.place.drawn(key, seq, endSeq, far)
		if far {
			c.AddSpace(height)
			c.CaptureUiAvailableRect(endSeq)
			continue
		}
		if inst.addingBefore(key) {
			inst.renderAdded()
		}
		if inst.clash != nil && key == inst.clashAt {
			inst.renderClash()
		}
		inst.renderSuggested(key, true)
		if inst.marginW == 0 {
			if inst.hasMargin(i, key) {
				for range c.HorizontalWrapped().KeepIter() {
					inst.renderMargin(i, key)
				}
			}
			// A cell keeps to the page's width when a wide one beside it, a
			// recording or a chart, stretches the page.
			for range c.Vertical().KeepIter() {
				c.UiSetWidth(inst.docW)
				inst.renderBody(i, key, draw)
			}
		} else {
			for range c.HorizontalTop().KeepIter() {
				for range c.Vertical().KeepIter() {
					c.UiSetWidth(inst.docW)
					inst.renderBody(i, key, draw)
				}
				for range c.Vertical().KeepIter() {
					c.UiSetWidth(inst.marginW)
					for range c.HorizontalWrapped().KeepIter() {
						inst.renderMargin(i, key)
					}
				}
			}
		}
		inst.renderComparison(key)
		inst.renderSuggested(key, false)
		c.CaptureUiAvailableRect(endSeq)
	}
}

func (inst *cellStack) addingBefore(key uint64) bool {
	return inst.adding != nil && inst.adding.next == key
}

func ruleOf(open bool, selected bool) color.Color {
	switch {
	case open:
		return color.Hex(styletokens.AccentDefault.AsHex())
	case selected:
		return color.Hex(styletokens.NeutralBorderDefault.AsHex())
	}
	return color.Transparent
}

func (inst *cellStack) cellFrame(rule color.Color) c.FrameFluid {
	pad := styletokens.PaddingDefault(styletokens.ActiveDensity())
	return c.Frame(inst.ids.PrepareStr("cell")).
		EdgeBarLeft(styletokens.StrokeStrong, rule).
		InnerMarginSides(styletokens.StrokeStrong+pad, 0, styletokens.StrokeHair, styletokens.StrokeHair)
}

// renderBody draws the cell itself and takes the click on it. The frame
// senses nothing, so the links, the charts and the tables in the cell keep
// their clicks: a click selects the cell under the pointer whatever else it
// does. A second one opens a text or a query; a chart's is the chart's, and
// Edit or Enter opens its statement.
func (inst *cellStack) renderBody(i int, key uint64, draw func()) {
	cell := &inst.nb.Cells[i]
	frame := inst.cellFrame(ruleOf(key == inst.open, key == inst.selected))
	for range frame.KeepIter() {
		c.UiSetMinWidthAvailable()
		switch {
		case cell.Kind == mdnotebook.CellKindProse:
			// Not past the page: a width set here also widens.
			c.UiSetMaxWidth(min(proseWidth, inst.docW))
			if key == inst.textKey {
				inst.renderText(key)
			} else {
				draw()
			}
		case cell.Kind == mdnotebook.CellKindRecord:
			inst.renderQuery(i, key, cell)
		case cell.Kind == mdnotebook.CellKindPresentation:
			inst.renderChart(i, key, cell)
		default:
			draw()
		}
	}
	if key == inst.open || key == inst.textKey || !inst.place.click {
		return
	}
	if c.CurrentApplicationState.StateManager.GetResponseByIdRaw(frame.Id()).HasContainsPointer() && inst.want.kind == gestureNone {
		inst.want = wantedGesture{kind: gestureSelect, key: key}
		if key == inst.selected && cell.Kind == mdnotebook.CellKindRecord && !inst.taken {
			inst.want.kind = gestureOpen
		}
	}
}

// renderText draws the selected text cell with the block editor, in which a
// click opens the block under the pointer.
func (inst *cellStack) renderText(key uint64) {
	ev := inst.text.Render()
	open := inst.openKey() == key
	switch {
	case ev.Editing && !open:
		inst.selected = key
		inst.setOpen(key)
	case !ev.Editing && open:
		inst.want = wantedGesture{kind: gestureClose, key: key}
	case open:
		inst.watchKeyboard(inst.text.Focused())
	case ev.Changed && inst.text.Source() != inst.textWas:
		// A task box, ticked without opening the text.
		inst.setOpen(key)
		inst.want = wantedGesture{kind: gestureClose, key: key}
	}
}

// renderQuery draws a query: one line when it is folded, else its statement
// and its result.
func (inst *cellStack) renderQuery(i int, key uint64, cell *mdnotebook.Cell) {
	open := key == inst.open
	unfolded := open || inst.queriesUnfolded || inst.unfolded[key]
	constants := inst.constantsOf(key, cell)
	if constants.row != nil && !unfolded {
		inst.renderConstantsLine(key, cell, constants)
		inst.renderFailure(i, key)
		return
	}
	for range c.HorizontalTop().KeepIter() {
		inst.renderFold(key, cell, open, unfolded)
		if !unfolded {
			c.LabelAtoms(c.Atoms().BeginRichText(statementLine(cell.Body)).Monospace().Small().Weak().End().Keep()).Truncate().Selectable(false).Send()
		}
	}
	if !unfolded {
		inst.renderFailure(i, key)
		return
	}
	if open {
		inst.renderEditor(true)
	} else {
		inst.view.Statement(i)
	}
	inst.renderFailure(i, key)
	inst.renderResult(i)
}

// renderFold is the query's name, which folds and unfolds it.
func (inst *cellStack) renderFold(key uint64, cell *mdnotebook.Cell, open bool, unfolded bool) {
	caret, tip := icons.PhCaretRight, "Show the query"
	if unfolded {
		caret, tip = icons.PhCaretDown, "Fold the query to one line"
	}
	for range c.EnabledUi(!open && !inst.queriesUnfolded).KeepIter() {
		if c.Button(inst.ids.PrepareStr("fold"), c.Atoms().Text(caret+" "+cell.Name).Keep()).Frame(false).HoverText(tip).SendResp().HasPrimaryClicked() {
			inst.taken = true
			inst.want = wantedGesture{kind: gestureSelect, key: key}
			if unfolded {
				delete(inst.unfolded, key)
			} else {
				inst.unfold(key)
			}
		}
	}
}

// renderConstantsLine is a folded query of constants.
func (inst *cellStack) renderConstantsLine(key uint64, cell *mdnotebook.Cell, constants *constantsShown) {
	for range c.HorizontalWrapped().KeepIter() {
		inst.renderFold(key, cell, false, false)
		inst.renderConstants(key, constants)
	}
}

func statementLine(body string) string {
	return firstLine(strings.Join(strings.Fields(body), " "), statementPreview)
}

// renderFailure is what the server said of a query that failed, or why one is
// not sent.
func (inst *cellStack) renderFailure(i int, key uint64) {
	if i >= len(inst.cells) || inst.cells[i].state != queryFailed && inst.cells[i].state != queryRefused {
		return
	}
	text := inst.cells[i].failure.Error
	c.Label(capital(firstLine(text, 300))).Wrap().Send()
	if strings.TrimSpace(text) != firstLine(text, 300) {
		for range c.CollapsingHeader(inst.ids.PrepareStr("failure"), c.WidgetText().Text("All of it").Keep()).KeepIter() {
			c.LabelAtoms(c.Atoms().BeginRichText(text).Monospace().Small().End().Keep()).Wrap().Send()
		}
	}
}

// renderResult draws what the cell shows, dimmed where the text would give
// another.
func (inst *cellStack) renderResult(i int) {
	refusal, waits := inst.view.Refusal(i)
	switch {
	case waits:
		return // the margin says it was not run
	case refusal != "":
		toned(styletokens.ErrorDefault, "Nothing to show: "+refusal)
		return
	}
	for range c.Vertical().KeepIter() {
		if i < len(inst.cells) && inst.cells[i].shown && inst.cells[i].state != queryCurrent {
			c.UiMultiplyOpacity(outdatedOpacity)
		}
		inst.view.Result(i)
	}
}

// renderChart draws a table or a chart, with its statement while it is
// selected or open.
func (inst *cellStack) renderChart(i int, key uint64, cell *mdnotebook.Cell) {
	switch {
	case key == inst.open:
		small(rendererNoun(cell.Renderer))
		inst.renderForm(cell.Renderer)
		inst.renderEditor(false)
	case key == inst.selected:
		c.LabelAtoms(c.Atoms().BeginRichText(rendererNoun(cell.Renderer) + " · ").Small().Weak().End().
			BeginRichText(statementLine(cell.Body)).Monospace().Small().Weak().End().Keep()).Truncate().Selectable(false).Send()
	}
	if _, waits := inst.view.Refusal(i); waits {
		c.LabelAtoms(c.Atoms().BeginRichText("The " + rendererNoun(cell.Renderer) + " shows here once " + strings.Join(inst.view.Reads(i), ", ") + " has run.").Weak().End().Keep()).Wrap().Send()
		return
	}
	inst.renderResult(i)
}

// renderEditor is the SQL editor of the open query or chart.
func (inst *cellStack) renderEditor(named bool) {
	if named {
		for range c.HorizontalTop().KeepIter() {
			small("Name")
			c.TextEdit(inst.ids.PrepareStr("name"), inst.name, false).AccessibleName("Query name").DesiredWidth(180).SendRespVal(&inst.name)
		}
	}
	inst.readTables()
	_, keys := inst.assist.Edit(inst.query, sqleditor.Frame{
		View: inst.queryView, Value: &inst.buf, CaptureKeys: openQueryKeyMask, CaptureChords: openQueryChordMask,
		Rows: uint32(max(strings.Count(inst.buf, "\n")+1, 3)), Hint: "SELECT …",
	})
	key := inst.openKey()
	for _, k := range keys {
		switch {
		case k.Code == keycodes.Escape:
			inst.want = wantedGesture{kind: gestureClose, key: key}
		case k.Code == keycodes.Enter && k.Mods&(modCtrl|modCmd) != 0:
			inst.do = func() { inst.runCell(key) }
		}
	}
	inst.watchKeyboard(c.CurrentApplicationState.StateManager.GetResponse(inst.query.TextHandle()).HasFocus())
}

// renderAdded draws the cell that is being written.
func (inst *cellStack) renderAdded() {
	for range c.IdScope(inst.ids.PrepareStr("added")) {
		for range inst.cellFrame(ruleOf(true, true)).KeepIter() {
			c.UiSetWidth(inst.docW)
			switch inst.adding.kind {
			case mdnotebook.CellKindProse:
				inst.renderText(addedKey)
			case mdnotebook.CellKindRecord:
				inst.renderEditor(true)
				inst.renderRunButton(addedKey)
			default:
				small(rendererNoun(inst.adding.renderer))
				inst.renderForm(inst.adding.renderer)
				inst.renderEditor(false)
			}
		}
	}
}

// watchKeyboard counts the times the open cell lost the keyboard without a
// click, which is how a write to another cell would disturb the person.
func (inst *cellStack) watchKeyboard(focused bool) {
	if inst.hadFocus && !focused && !inst.place.click {
		inst.focusLost++
	}
	inst.hadFocus = focused
}

// marksAt are the agents' changes drawn at the cell, 0 for the end.
func (inst *cellStack) marksAt(key uint64) (marks []*cellMark) {
	for _, m := range inst.marks {
		at := m.cell()
		if inst.indexOf(at) < 0 {
			at = 0
		}
		if at == key {
			marks = append(marks, m)
		}
	}
	return
}

// hasMargin says there is something to say of the cell, where it would take a
// line of its own.
func (inst *cellStack) hasMargin(i int, key uint64) bool {
	if key == inst.selected || key == inst.open || len(inst.marksAt(key)) > 0 {
		return true
	}
	if _, turned := inst.turned[key]; turned {
		return true
	}
	text, _, _ := stateLine(inst.stateAt(i), inst.nb.Cells[i].Kind == mdnotebook.CellKindRecord)
	return text != ""
}

func (inst *cellStack) stateAt(i int) (qs queryState) {
	if i < len(inst.cells) {
		qs = inst.cells[i]
	}
	return
}

// renderMargin says what there is to say of a cell and offers what can be
// done with it.
func (inst *cellStack) renderMargin(i int, key uint64) {
	cell := &inst.nb.Cells[i]
	own := cell.Kind == mdnotebook.CellKindRecord
	qs := inst.stateAt(i)
	if text, tone, wants := stateLine(qs, own); text != "" {
		if wants {
			toned(tone, text)
		} else {
			small(text)
		}
	}
	if t, turned := inst.turned[key]; turned {
		for range c.HoverText(t.by).KeepIter() {
			toned(styletokens.NeutralBorderDefault, "An agent wanted to change this cell at "+clock(t.at)+" while you had it open.")
		}
	}
	for _, m := range inst.marksAt(key) {
		inst.renderMark(m)
	}
	if key != inst.selected && key != inst.open {
		return
	}
	if own || len(inst.view.Reads(i)) > 0 && qs.state != queryCurrent {
		inst.renderRunButton(key)
	}
	if cell.Kind == mdnotebook.CellKindPresentation && key != inst.open {
		if inst.ghost("edit", icons.PhPencilSimple+" Edit", "Change the statement of this "+rendererNoun(cell.Renderer)+" (Enter)") {
			inst.want = wantedGesture{kind: gestureOpen, key: key}
		}
	}
	next := uint64(0)
	if i+1 < len(inst.keys) {
		next = inst.keys[i+1]
	}
	inst.renderAddMenu("Add below", next)
}

func (inst *cellStack) ghost(id string, label string, tip string) (clicked bool) {
	return c.Button(inst.ids.PrepareStr(id), c.Atoms().Text(label).Keep()).Kind(c.ButtonKindGhost).Small().Extend().HoverText(tip).SendResp().HasPrimaryClicked()
}

func (inst *cellStack) renderRunButton(key uint64) {
	why := inst.whyNoRun()
	if i := inst.indexOf(key); why == "" && i >= 0 && inst.nb.Cells[i].Kind == mdnotebook.CellKindRecord {
		why = inst.whyNotRun([]string{inst.nb.Cells[i].Name})
	}
	if key == addedKey || key == inst.open {
		// What is typed may be the first query there is, or a better one.
		why = ""
		if inst.runBusy() {
			why = "a run is under way"
		}
	}
	tip := "Run this query and what it is computed with (Ctrl+Enter)"
	if why != "" {
		tip = "Not now: " + why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		if inst.ghost("run", icons.PhPlay+" Run this", tip) {
			inst.do = func() { inst.runCell(key) }
		}
	}
}

// renderAddMenu offers the kinds of cell that can be written before next.
func (inst *cellStack) renderAddMenu(label string, next uint64) {
	for range c.IdScope(inst.ids.PrepareStr("add")) {
		for range c.MenuButton(c.Atoms().Text(icons.PhPlus + " " + label).Keep()).KeepIter() {
			inst.addItems(next)
		}
	}
}

func (inst *cellStack) addItems(next uint64) (chosen bool) {
	item := func(id string, label string, kind mdnotebook.CellKindE, renderer string) {
		if c.Button(inst.ids.PrepareStr(id), c.Atoms().Text(label).Keep()).Frame(false).SendResp().HasPrimaryClicked() {
			inst.do = func() { inst.add(next, kind, renderer) }
			chosen = true
		}
	}
	item("text", icons.PhTextT+" Text", mdnotebook.CellKindProse, "")
	item("query", icons.PhDatabase+" Query", mdnotebook.CellKindRecord, "")
	item("values", icons.PhSliders+" Values to set", mdnotebook.CellKindRecord, addedConstants)
	c.Separator().Send()
	usual, others := offeredRenderers()
	for _, s := range usual {
		item("as-"+s.renderer, icons.PhChartLine+" "+s.label, mdnotebook.CellKindPresentation, s.renderer)
	}
	if len(others) > 0 {
		for range c.MenuButton(c.Atoms().Text(icons.PhChartLine + " Other views").Keep()).KeepIter() {
			for _, s := range others {
				item("as-"+s.renderer, s.label, mdnotebook.CellKindPresentation, s.renderer)
			}
		}
	}
	return
}

// renderMark says what an agent did to a cell, until the person settles it.
func (inst *cellStack) renderMark(m *cellMark) {
	for range c.IdScope(inst.ids.PrepareSeq(m.id)) {
		text := "An agent changed this at "
		switch {
		case len(m.new) == 0:
			text = "An agent removed " + countOf(len(m.old), "cell", "cells") + " here at "
		case len(m.old) == 0:
			text = "An agent added this at "
			if len(m.new) > 1 {
				text = "An agent added " + strconv.Itoa(len(m.new)) + " cells from here at "
			}
		}
		text += clock(m.at) + "."
		if m.note != "" {
			text += " “" + firstLine(m.note, 160) + "”"
		}
		for range c.HoverText(m.by).KeepIter() {
			toned(styletokens.InfoDefault, text)
		}
		if inst.ghost("keep", icons.PhCheck+" Keep", "Leave it as the agent wrote it") {
			inst.do = func() { inst.settleMark(m.id, false) }
		}
		if inst.ghost("revert", icons.PhArrowCounterClockwise+" Revert", "Put back what stood here before") {
			inst.do = func() { inst.settleMark(m.id, true) }
		}
		if len(m.old) > 0 {
			if c.Button(inst.ids.PrepareStr("compare"), c.Atoms().Text(icons.PhGitDiff+" Compare").Keep()).Kind(c.ButtonKindGhost).Small().Extend().
				Selected(inst.comparing == m.id).HoverText("Show what changed, line by line").SendResp().HasPrimaryClicked() {
				id := m.id
				if inst.comparing == id {
					id = 0
				}
				inst.do = func() { inst.comparing = id }
			}
		}
	}
}

// renderComparison shows a mark's texts line by line under its cell.
func (inst *cellStack) renderComparison(key uint64) {
	for _, m := range inst.marksAt(key) {
		if m.id == inst.comparing {
			small("Before and after the agent's change:")
			linediff.New(linediff.Diff(joined(m.old), joined(m.new))).MaxShown(diffLines).Send()
		}
	}
}

// renderClash asks what to do with an undo whose cell somebody changed since.
func (inst *cellStack) renderClash() {
	clash := inst.clash
	res := decision.Render(decision.Input{
		Ids: inst.ids, ScopeKey: "clash", Origin: decision.OriginConfirm,
		Title:   "This cell was changed again since your edit. Undo it all the same?",
		Follows: []string{"Undo puts back what stood here before your edit, and what was written since is gone from the cell. It stays in the list of changes."},
		Options: []decision.Option{
			{Key: "undo", Label: "Undo both changes", Role: decision.RoleAffirm},
			{Key: "leave", Label: "Leave the cell", Role: decision.RoleDecline},
		},
		Detail: func() {
			small("What the cell says now, and what Undo would put there:")
			linediff.New(linediff.Diff(clash.now, clash.was)).MaxShown(diffLines).Send()
		},
	})
	if !res.Has {
		return
	}
	inst.do = func() {
		inst.clash, inst.clashAt = nil, 0
		if res.Chosen != "undo" {
			inst.forgetUndo()
			return
		}
		if err := inst.settleText(inst.overwrite); err != nil {
			inst.say("Nothing was undone: " + errorBrief(err))
			return
		}
		inst.loadText(inst.selected)
		inst.say("Undone.")
	}
}

// renderEnd draws what stands under the last cell.
func (inst *cellStack) renderEnd() {
	for range c.IdScope(inst.ids.PrepareStr("end")) {
		for _, m := range inst.marksAt(0) {
			for range c.HorizontalWrapped().KeepIter() {
				inst.renderMark(m)
			}
		}
		inst.renderComparison(0)
		inst.renderSuggested(0, false)
		if inst.adding != nil && inst.indexOf(inst.adding.next) < 0 {
			inst.renderAdded()
			continue
		}
		if len(inst.nb.Cells) > 0 {
			c.AddSpace(styletokens.PaddingDefault(styletokens.ActiveDensity()))
			inst.renderAddMenu("Add a cell", 0)
		}
	}
}
