package notebookview

import (
	"strings"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/waveform"
)

const (
	thumbW = 520
	thumbH = 64
	// defaultResultMaxHeight keeps a result short enough that the prose
	// around it stays in view.
	defaultResultMaxHeight = 360
	// gridRefitFrame is the first frame a table may fit its columns again.
	// The fit measures the rows the table reported visible the frame before,
	// and a table reports its full range only from its second frame on.
	gridRefitFrame = 3
	// gridInViewSlack is how much of a table may be cut off and the table
	// still count as in view: the margin under its last row, or part of
	// that row, which the table still draws and so measures.
	gridInViewSlack = recordtable.DefaultRowHeight
	// gridFitShare is the share of a table in view that fits it a first time:
	// a few rows of one at its greatest height, which a small window may show
	// no more of.
	gridFitShare = 1.0 / 3
	// gridTopSlack is how far above the view a table's top may lie, for the
	// rounding of the two rects, and the table still count as shown.
	gridTopSlack = 1
)

// weakLabel is a line of secondary text.
func weakLabel(text string) {
	c.LabelAtoms(c.Atoms().BeginRichText(text).Weak().End().Keep()).Send()
}

func isVal(url string) bool { return strings.HasPrefix(url, mdnotebook.ValScheme) }

// Render draws the notebook into the current Ui, one cell under another.
func (inst *View) Render() (ev Events) {
	inst.events.Vals = inst.events.Vals[:0]
	inst.events.Media = inst.events.Media[:0]
	inst.events.Links = inst.events.Links[:0]
	inst.events.Tasks = inst.events.Tasks[:0]
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		if inst.nb == nil {
			weakLabel("no notebook")
			break
		}
		if !inst.Opts.Plain && !inst.Opts.StatusHidden {
			inst.renderStatus()
		}
		for i := range inst.cells {
			if inst.scrollCellSet && inst.scrollCell == i {
				// Before the cell's first widget, so its top is where
				// the scroll goes; the scroll shows a frame later.
				c.ScrollToCursor(0)
				c.RequestRepaint()
			}
			if inst.Opts.Cell != nil {
				inst.Opts.Cell(i, func() { inst.renderScopedCell(i) })
				continue
			}
			inst.renderScopedCell(i)
		}
		inst.renderProblems()
	}
	inst.scrollSection, inst.scrollOffset, inst.scrollCellSet = "", -1, false
	return inst.events
}

// renderScopedCell draws cell i in its id scope. A cell that is not prose is
// scoped by its name, so what a renderer keeps on the host survives a cell
// put in above it.
func (inst *View) renderScopedCell(i int) {
	var scope *c.WidgetIdStack
	if key := inst.cells[i].foldKey; key != "" {
		scope = inst.ids.PrepareStr(key)
	} else {
		scope = inst.ids.PrepareSeq(uint64(i))
	}
	for range c.IdScope(scope) {
		inst.renderCell(i)
	}
}

// renderStatus says whether the notebook is sealed: every record stored
// under the pin and fresh. A bound notebook stores nothing: it says whose
// its records are.
func (inst *View) renderStatus() {
	if inst.unrun {
		// A text that was not run has no state of this kind; its host
		// says it was not run.
		return
	}
	if inst.pinLabel == "" {
		if inst.bound {
			inst.pinLabel = count(int64(len(inst.loaded.Records)), "result") + " of a run, not stored"
		} else {
			inst.pinLabel = "data " + mdnotebook.PinOf(inst.nb.Records)
		}
		if len(inst.stale) > 0 {
			inst.staleLabel = "edited since their results were stored: " + strings.Join(inst.stale, ", ")
		}
	}
	// The pin is the builder's word: a bound notebook's line says whose its
	// records are, a stored one's pin is in the badge's hover.
	pinTip := ""
	if !inst.bound {
		pinTip = "The stored results are pinned as " + inst.pinLabel + "."
	}
	for range c.Horizontal().KeepIter() {
		switch {
		case inst.bound && len(inst.problems) > 0:
			badge.New(inst.ids.PrepareStr("status"), "problems").Tone(badge.ToneError).Send()
		case inst.bound:
			badge.New(inst.ids.PrepareStr("status"), "bound").Tone(badge.ToneNeutral).Send()
		case len(inst.stale) > 0:
			badge.New(inst.ids.PrepareStr("status"), "stale").Tone(badge.ToneWarning).Tooltip(pinTip).Send()
			weakLabel(inst.staleLabel)
		case len(inst.problems) > 0:
			badge.New(inst.ids.PrepareStr("status"), "not sealed").Tone(badge.ToneError).Tooltip(pinTip).Send()
		default:
			badge.New(inst.ids.PrepareStr("status"), "sealed").Tone(badge.ToneSuccess).Tooltip(pinTip).Send()
		}
		if inst.bound {
			c.LabelAtoms(c.Atoms().BeginRichText(inst.pinLabel).Weak().Monospace().End().Keep()).Send()
		}
	}
}

func (inst *View) renderProblems() {
	if len(inst.problems) == 0 || inst.Opts.ProblemsHidden {
		return
	}
	c.Separator().Send()
	for range c.IdScope(inst.ids.PrepareStr("problems")) {
		for i, p := range inst.problems {
			for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
				for range c.Horizontal().KeepIter() {
					badge.New(inst.ids.PrepareStr("problem"), "problem").Tone(badge.ToneError).Send()
					c.Label(p).Send()
				}
			}
		}
	}
}

// cellFrame is the frame of a cell that is not prose: a rule along its left
// edge and the cell set in from it, no box, as the markdown widget draws a
// quote. What the rule spans is one cell — its statement, what it says of
// its state and its result — so a reader sees where a stored result ends
// and the prose goes on. The rule takes the tone of the cell's state, which
// then reads down the page's margin: neutral for a cell as collected,
// warning for a stale one, error for one that has nothing to show.
func (inst *View) cellFrame(cell *mdnotebook.Cell, cv *cellView) c.FrameFluid {
	rule, _ := cellTone(cell, cv)
	bar := styletokens.StrokeStrong
	return c.Frame(inst.ids.PrepareStr("cell")).
		EdgeBarLeft(bar, color.Hex(rule.AsHex())).
		InnerMarginSides(bar+styletokens.PaddingDefault(styletokens.ActiveDensity()), 0, styletokens.StrokeHair, styletokens.StrokeHair)
}

// cellTone is the tone of a cell's state, and whether anything is wrong
// with it.
func cellTone(cell *mdnotebook.Cell, cv *cellView) (rule styletokens.RGBA8, wrong bool) {
	switch {
	case cv.refusal != nil && notRun(cv.refusal), cv.unrun && cell.Kind == mdnotebook.CellKindRecord && !cv.stored:
		// Not run is a state the header names, not a fault.
		return styletokens.NeutralBorderDefault, true
	case cv.refusal != nil, cv.mediaErr != "", cell.Kind == mdnotebook.CellKindRecord && !cv.stored:
		return styletokens.ErrorDefault, true
	case cv.stale != "", cv.staleRead != "":
		return styletokens.WarningDefault, true
	}
	return styletokens.NeutralBorderDefault, false
}

func (inst *View) renderCell(i int) {
	cell := &inst.nb.Cells[i]
	cv := &inst.cells[i]
	if cell.Kind == mdnotebook.CellKindProse {
		inst.markdown(cv.doc, cell)
		return
	}
	if inst.Opts.Plain && !cv.folded {
		if _, wrong := cellTone(cell, cv); !wrong {
			// The cell's content alone, where prose would stand.
			inst.renderCellBody(i, cell, cv)
			return
		}
	}
	for range inst.cellFrame(cell, cv).KeepIter() {
		for range c.Vertical().KeepIter() {
			if inst.header(cell, cv) {
				inst.renderCellBody(i, cell, cv)
			}
		}
	}
}

// hasBody says whether a cell has anything under its header. A record's
// body is its statement: with the statements hidden it is one line.
func (inst *View) hasBody(cell *mdnotebook.Cell, cv *cellView) bool {
	if cell.Kind == mdnotebook.CellKindRecord {
		return inst.Opts.Statements == StatementsShown || cv.stale != ""
	}
	return true
}

// header draws a cell's header: its title, which is the fold of the whole
// cell, and its state, so a folded cell still says what it is and whether
// something is wrong with it. It reports whether the body is to be drawn;
// under a folded header nothing is built, so a folded cell costs its
// header alone.
func (inst *View) header(cell *mdnotebook.Cell, cv *cellView) (open bool) {
	title := cv.title
	if cell.Kind == mdnotebook.CellKindPresentation && inst.Opts.Statements == StatementsShown {
		// As the fence spells it, beside the statement it heads.
		title = "sql " + title
	}
	body := inst.hasBody(cell, cv)
	for range c.Horizontal().KeepIter() {
		if body {
			caret := icons.PhCaretDown
			if cv.folded {
				caret = icons.PhCaretRight
			}
			if c.Button(inst.ids.PrepareStr("fold"), c.Atoms().Text(caret+" "+title).Keep()).Frame(false).
				SendResp().HasPrimaryClicked() {
				cv.folded = !cv.folded
				if inst.folds == nil {
					inst.folds = make(map[string]bool)
				}
				if cv.folded {
					inst.folds[cv.foldKey] = true
				} else {
					delete(inst.folds, cv.foldKey)
				}
				// The cell was drawn before the click was known.
				c.RequestRepaint()
			}
		} else {
			weakLabel(title)
		}
		switch {
		case cv.refusal != nil:
			kind, _ := refusalText(cv.refusal)
			tone := badge.ToneError
			if kind == kindNotRun {
				tone = badge.ToneNeutral
			}
			badge.New(inst.ids.PrepareStr("state"), kind).Tone(tone).Send()
		case cv.mediaErr != "":
			badge.New(inst.ids.PrepareStr("state"), "media").Tone(badge.ToneError).Send()
		case cv.stale != "", cv.staleRead != "":
			badge.New(inst.ids.PrepareStr("state"), "stale").Tone(badge.ToneWarning).Send()
		}
	}
	return body && !cv.folded
}

func (inst *View) renderCellBody(i int, cell *mdnotebook.Cell, cv *cellView) {
	switch cell.Kind {
	case mdnotebook.CellKindRecord:
		if cv.stale != "" {
			weakLabel(cv.stale)
		}
		inst.statement(cell, cv)
	case mdnotebook.CellKindPresentation:
		inst.statement(cell, cv)
		inst.renderResult(i, cell, cv)
	case mdnotebook.CellKindMedia:
		if cv.mediaErr != "" {
			c.Label(cv.mediaErr).Send()
			return
		}
		inst.recording(i, cell, cv)
	}
}

// recordingRepaintHz keeps a playhead moving while its recording plays.
const recordingRepaintHz = 30

// recording draws a recording: its waveform, and with a host that plays
// recordings a playhead on it and the transport under it — play or pause,
// the position over the length, and why nothing is heard when nothing is.
// A click on the waveform moves the playhead of the recording that plays
// and starts one that does not; it is reported either way.
func (inst *View) recording(i int, cell *mdnotebook.Cell, cv *cellView) {
	player := inst.Opts.Recordings
	var st RecordingState
	if player != nil {
		st = player.State(cell.Path)
	}
	progress := -1.0
	if st.Active && !st.Opening {
		progress = st.Fraction
	}
	res := waveform.RenderThumbnail(waveform.ThumbnailInput{
		Ids: inst.ids, Key: "wave", Overview: cv.overview, W: thumbW, H: thumbH, Progress: progress,
	})
	if res.Clicked {
		inst.events.Media = append(inst.events.Media, MediaClick{Cell: i, Path: cell.Path, Fraction: res.Fraction})
		if player != nil {
			if !st.Active {
				player.Toggle(cell.Path)
			}
			player.Seek(cell.Path, res.Fraction)
			c.RequestRepaint()
		}
	}
	if player == nil {
		return
	}
	for range c.HorizontalTop().KeepIter() {
		// The word beside the glyph is the button's name: what a person
		// reads and a scene clicks.
		label := icons.PhPlay + " Play"
		if st.Playing {
			label = icons.PhPause + " Pause"
		}
		for range c.EnabledUi(!st.Opening).KeepIter() {
			if c.Button(inst.ids.PrepareStr("toggle"), c.Atoms().Text(label).Keep()).Small().
				SendResp().HasPrimaryClicked() {
				player.Toggle(cell.Path)
				// The row was drawn before the click was known: a paused
				// recording asks for no frame of its own.
				c.RequestRepaint()
			}
		}
		readout := gloss.FormatClock(cv.duration)
		if st.Active {
			readout = gloss.FormatClock(st.Position) + " / " + readout
		}
		c.LabelAtoms(c.Atoms().BeginRichText(readout).Small().Monospace().End().Keep()).Selectable(false).Send()
		if st.Note != "" {
			weakLabel(st.Note)
		}
	}
	if st.Playing || st.Opening {
		c.RequestRepaintAfter(1.0 / recordingRepaintHz)
	}
}

// markdown draws a cell's text and collects what was clicked in it. cell
// is the prose cell the text is, nil for a statement: scrolling and task
// boxes are prose's.
func (inst *View) markdown(doc *markdown.Doc, cell *mdnotebook.Cell) {
	in := markdown.Input{Ids: inst.ids, ScopeKey: "text", Doc: doc, LinkClaims: inst.claims, LinkHover: inst.Opts.LinkHover}
	if cell != nil {
		in.ScrollToSection = inst.scrollSection
		if off := inst.scrollOffset; off >= cell.Start && off < cell.Stop {
			in.ScrollToOffset, in.ScrollToOffsetSet = off-cell.Start, true
		}
	}
	res := markdown.Render(in)
	for _, l := range res.Links {
		if record, column, ok := mdnotebook.ParseVal(l.URL); ok {
			inst.events.Vals = append(inst.events.Vals, ValClick{Record: record, Column: column, Label: l.Label})
			continue
		}
		inst.events.Links = append(inst.events.Links, l)
	}
	if cell != nil {
		for _, t := range res.Tasks {
			t.Offset += cell.Start
			inst.events.Tasks = append(inst.events.Tasks, t)
		}
	}
}

// claims is the view's own claim on `val:` links and the host's on its.
func (inst *View) claims(url string) bool {
	return isVal(url) || (inst.Opts.LinkClaims != nil && inst.Opts.LinkClaims(url))
}

// statement draws a cell's statement, where statements are shown. It is
// parsed when it is first drawn: a report never parses one.
func (inst *View) statement(cell *mdnotebook.Cell, cv *cellView) {
	if inst.Opts.Statements == StatementsShown {
		inst.statementOf(cell, cv)
	}
}

func (inst *View) statementOf(cell *mdnotebook.Cell, cv *cellView) {
	if cv.doc == nil {
		// The statement alone: the id line is not part of what is shown.
		cv.doc = markdown.Parse([]byte("```sql\n" + strings.TrimRight(cell.Body, "\n") + "\n```\n"))
	}
	inst.markdown(cv.doc, nil)
}

func (inst *View) renderResult(i int, cell *mdnotebook.Cell, cv *cellView) {
	// The header carries the badge; here is what it stands for.
	if cv.refusal != nil {
		kind, text := refusalText(cv.refusal)
		if kind == kindNotRun {
			weakLabel(text)
			return
		}
		c.Label(text).Send()
		return
	}
	if cv.staleRead != "" {
		weakLabel(cv.staleRead)
	}
	inst.renderAnswer(i, cell, cv)
}

// renderAnswer draws a presentation cell's answer.
func (inst *View) renderAnswer(i int, cell *mdnotebook.Cell, cv *cellView) {
	bare := inst.Opts.Controls == nil || !inst.Opts.Controls(i)
	if inst.Opts.Picked != nil && !bare {
		take := func(member string, name string, value any) { inst.Opts.Picked(i, member, name, value) }
		pickActive.Store(&take)
		defer pickActive.Store(nil)
	}
	if !inst.renderDrawn(cell, cv, bare) {
		if cv.fellBack != "" {
			weakLabel(cv.fellBack)
		}
		inst.renderGrid(cv, cv.result.Main)
	}
	if cv.caption != "" {
		c.LabelAtoms(c.Atoms().BeginRichText(cv.caption).Small().Weak().End().Keep()).Wrap().Send()
	}
}

// renderDrawn draws what a cell's renderer draws of its result, and says
// whether it did; bare asks for the picture without its controls. A cell that is not drawn is a table: the built-in one, or
// one whose renderer did not take the result, and cv.fellBack is then why.
func (inst *View) renderDrawn(cell *mdnotebook.Cell, cv *cellView, bare bool) (drawn bool) {
	prev := bareActive.Swap(bare)
	defer bareActive.Store(prev)
	if inst.Opts.Basemap != nil {
		basemapActive.Store(&inst.Opts.Basemap)
		defer basemapActive.Store(nil)
	}
	cv.fellBack = ""
	if cell.Renderer == RendererKV {
		inst.renderFields(cv)
		return true
	}
	if cell.Renderer == mdnotebook.RendererTable {
		return false
	}
	reason := cv.noRenderer
	if cv.renderer != nil {
		for range c.IdScope(inst.ids.PrepareStr("renderer")) {
			// A child Ui of bounded height: what a renderer reads as
			// the room left is the box. The renderer draws in a column
			// of its own inside it: a Ui whose height was set places a
			// row that comes after the box is full in the room left,
			// which is none, so such rows would land on one line.
			for range c.Vertical().KeepIter() {
				c.UiSetMaxHeight(inst.resultMaxHeight(cv))
				for range c.Vertical().KeepIter() {
					reason = cv.renderer(cv.result)
				}
			}
		}
	}
	cv.fellBack = reason
	return reason == ""
}

// renderGrid draws a cell's table and fits its columns to their content
// when it comes into view. A table measures only the rows it draws, and one
// scrolled out of the page draws none but its first: a fit there would size
// its columns to that row. So until it has fitted, the grid records where
// it lay and what of the page was shown, and fits on a frame after one that
// showed at least a third of it from its top, and again, once, after one that
// showed it whole or filling the view from its top down.
//
// The table stays in its own Ui on every frame, fitted or not: egui keeps a
// table's widths under an id derived from the Ui around it, and a table
// moved out of that Ui would start over with a fit of its own.
func (inst *View) renderGrid(cv *cellView, rec arrow.RecordBatch) {
	cv.gridFrames++
	if cv.gridSeen >= 1 {
		for range c.Vertical().KeepIter() {
			inst.grid("main", cv, rec, false)
		}
		return
	}
	tableSeq, clipSeq := inst.ids.ProbeSeq("grid-rect"), inst.ids.ProbeSeq("grid-clip")
	refit := false
	if cv.gridFrames >= gridRefitFrame {
		sm := c.CurrentApplicationState.StateManager
		table, okTable := sm.GetUiRect(tableSeq)
		clip, okClip := sm.GetUiRect(clipSeq)
		if okTable && okClip {
			seen := shownShare(table, clip)
			if seen >= 1 || (seen >= gridFitShare && cv.gridSeen < gridFitShare) {
				refit, cv.gridSeen = true, seen
			}
		}
	}
	// A Ui of its own, so its rect is the table's.
	for range c.Vertical().KeepIter() {
		c.CaptureUiClipRect(clipSeq)
		inst.grid("main", cv, rec, refit)
		c.CaptureUiRect(tableSeq)
	}
}

// shownShare is how much of a table at rect showed in clip, the part of the
// page that was shown, counted from its top: 1 for the whole table, or for
// one taller than the view that filled it from its top down, with
// gridInViewSlack of it cut off; 0 for none. A table whose top is above the
// view counts as not shown: egui_table takes the cut for its own scroll
// offset and draws none of the rows that show, so there is nothing to fit
// to.
func shownShare(rect, clip c.UiRectValue) (share float32) {
	h, viewH := rect.MaxY-rect.MinY, clip.MaxY-clip.MinY
	if !(h > 0) || !(viewH > 0) || !(min(rect.MaxX, clip.MaxX) > max(rect.MinX, clip.MinX)) {
		return 0
	}
	if rect.MinY < clip.MinY-gridTopSlack {
		return 0
	}
	shown := min(rect.MaxY, clip.MaxY) - max(rect.MinY, clip.MinY)
	if !(shown > 0) {
		return 0
	}
	return min(shown/max(min(h, viewH)-gridInViewSlack, 1), 1)
}

// resultMaxHeight is the ceiling of a cell's drawn result: the cell's own
// when it names one, the view's otherwise.
func (inst *View) resultMaxHeight(cv *cellView) float32 {
	if cv.maxHeight > 0 {
		return cv.maxHeight
	}
	if h := inst.Opts.ResultMaxHeight; h > 0 {
		return h
	}
	return defaultResultMaxHeight
}

// grid draws a cell's own relation as a table, its text wrapped at the
// column widths and each row as tall as its text needs. refit asks the grid to fit
// its columns again: its first fit measures the rows of its first frame,
// which are fewer than the rows it goes on to show, so a column whose first
// values are its shortest comes out too narrow.
func (inst *View) grid(key string, cv *cellView, rec arrow.RecordBatch, refit bool) {
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: key, Record: rec, Columns: cv.cols, State: &cv.grid, MaxHeight: inst.resultMaxHeight(cv), Selected: -1, Refit: refit,
		WrapText: true,
	})
	if res.Err != nil {
		weakLabel(res.Err.Error())
	}
}
