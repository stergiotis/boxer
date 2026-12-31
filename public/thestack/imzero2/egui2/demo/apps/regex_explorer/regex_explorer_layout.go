package regex_explorer

import (
	"strconv"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// The window: the pattern and its flags on top, under them a dock with the
// text over the result tabs, and a status row. Two modes offer one or both
// tiers of result tabs over the same inputs.

// modeE is which tier of the explorer the window offers.
type modeE uint8

const (
	// modeRegex is for writing one pattern: the text with its matches
	// marked, the matches with their groups, and the syntax.
	modeRegex modeE = iota
	// modeAdvanced adds what is done with the pattern in ClickHouse: each
	// function's result, a replacement, several patterns searched together,
	// and the playground.
	modeAdvanced
)

// The dock's tab ids. The result tabs follow resultTabE from dockResultBase.
const (
	dockText       uint64 = 1
	dockResultBase uint64 = 2
)

// dockTabs is the order the result tabs are declared in, the advanced ones
// last: turning the advanced mode on appends them.
var dockTabs = [resultTabCount]resultTabE{resultTabMatches, resultTabSyntax, resultTabFunctions, resultTabMulti}

// advanced is whether the tab belongs to the advanced mode only.
func (inst resultTabE) advanced() bool { return inst == resultTabFunctions || inst == resultTabMulti }

func (inst resultTabE) title() string {
	switch inst {
	case resultTabMatches:
		return "Matches"
	case resultTabFunctions:
		return "ClickHouse functions"
	case resultTabMulti:
		return "Several patterns"
	case resultTabSyntax:
		return "Syntax"
	}
	return "?"
}

const (
	// textShare is what the text keeps of the height over the results. The
	// dock gives a pane 175 points at least, which is more in a low window.
	textShare float32 = 0.28
	// paneFallbackW and paneFallbackH stand in for a pane's size on the
	// first frame, before it is measured.
	paneFallbackW float32 = 860
	paneFallbackH float32 = 240
	// sideBySideW is the pane width from which a tab puts two panes beside
	// each other rather than under each other.
	sideBySideW float32 = 520
	// modeReserveW is what the pattern leaves of its row for its caption and
	// the mode.
	modeReserveW float32 = 214
	// patternMinW is the least the pattern gets.
	patternMinW float32 = 160
	// monoRowH is the height of a line in a code editor, and editorChromeH
	// what the field adds around its lines.
	monoRowH      float32 = 15
	editorChromeH float32 = 8
	// scrollBarW is kept free for a scroll area's bar.
	scrollBarW float32 = 14
	tableRowH  float32 = 20
	// raiseFrames is how long a tab brought forward may take to report that
	// it is on screen.
	raiseFrames = 8
	// awaitRepaintSecs is how soon the window looks again while an answer is
	// under way, in a host that draws only on demand.
	awaitRepaintSecs = 0.05
)

// paneProbeSalt keeps the pane probes apart from the widgets' ids.
const paneProbeSalt uint64 = 0x7267785f70616e65

// layoutState carries a request to bring a result tab forward into the dock
// and what the dock last showed.
type layoutState struct {
	// send asks the dock once; waiting counts down the frames in which the
	// dock's own report is not believed yet.
	send    bool
	waiting int
	seen    [resultTabCount]bool
}

// showTab brings a result tab forward, turning the advanced mode on for a
// tab that belongs to it.
func (inst *App) showTab(tab resultTabE) {
	if tab.advanced() {
		inst.mode = modeAdvanced
	}
	inst.tab = tab
	inst.layout.send, inst.layout.waiting = true, raiseFrames
}

// setMode changes the tier the window offers. The inputs of the other tier
// keep their values. Turning the advanced mode on brings its first tab
// forward, turning it off the matches if the tab shown goes.
func (inst *App) setMode(mode modeE) {
	if mode == inst.mode {
		return
	}
	inst.mode = mode
	if mode == modeAdvanced {
		inst.showTab(resultTabFunctions)
		return
	}
	if inst.tab.advanced() {
		inst.showTab(resultTabMatches)
	}
	if inst.lastFocusedInput == inputFieldReplacement || inst.lastFocusedInput == inputFieldPatternList {
		inst.lastFocusedInput = inputFieldPattern
	}
}

// offers is whether the current mode has the tab.
func (inst *App) offers(tab resultTabE) bool {
	return inst.mode == modeAdvanced || !tab.advanced()
}

// readTab takes over the tab the person chose in the dock. The tab shown is
// the one whose body reported a size last frame; with tabs dragged beside
// each other the one shown before stays, as long as it is among them.
func (inst *App) readTab() {
	l := &inst.layout
	seen := l.seen
	l.seen = [resultTabCount]bool{}
	if seen[inst.tab] {
		l.waiting = 0
		return
	}
	if l.waiting > 0 {
		l.waiting--
		return
	}
	for _, t := range dockTabs {
		if seen[t] {
			inst.tab = t
			return
		}
	}
}

// probeSeq names a pane's size probe within this window.
func (inst *App) probeSeq(role string) uint64 {
	return c.ProbeSeq("regex_explorer", role) ^ inst.ids.PrepareHighEntropy(paneProbeSalt).Derive()
}

// paneSize is the pane's size as of the last frame. Call it before the
// pane's first widget: it measures the room left for the next one.
func (inst *App) paneSize(role string) (w, h float32, shown bool) {
	w, h, shown = c.CapturePaneSize(inst.probeSeq(role))
	shown = shown && w > 0
	if !shown {
		w, h = paneFallbackW, paneFallbackH
	}
	return
}

// RenderWindow draws the explorer's body into the caller's UI scope. Per
// ADR-0026 (Amendment 2026-05-12) the host owns the window; the body uses
// only the *Inside panels, and PanelCentralInside gives it a layout scope of
// its own.
func (inst *App) RenderWindow() {
	for range c.PanelTopInside(inst.ids.PrepareStr("inputs")).Resizable(false).KeepIter() {
		if inst.menusInBody {
			for range c.Horizontal().KeepIter() {
				inst.renderMenuButtons()
			}
		}
		inst.renderPattern()
	}
	for range c.PanelBottomInside(inst.ids.PrepareStr("status")).DefaultSize(24).Resizable(false).KeepIter() {
		inst.renderStatusRow()
	}
	for range c.PanelCentralInside().KeepIter() {
		inst.renderDock()
	}
	// Converge the lanes on whatever is in the editors now: every frame, in
	// both modes and whichever tab is showing, so an edit that lands while a
	// query is in flight is picked up by the next frame that finds the lane
	// free (see [queryLane]).
	inst.reconcileQueries()
	if inst.awaiting() {
		c.RequestRepaintAfter(awaitRepaintSecs)
	}
}

// renderPattern is the pattern with the mode beside it, and under it the
// flags with what is wrong with the pattern beside them: the message takes
// the place of nothing and moves nothing while a pattern is being typed.
func (inst *App) renderPattern() {
	w, _, _ := inst.paneSize("inputs")
	for range c.Horizontal().KeepIter() {
		c.Label("Pattern").Send()
		inst.patternEdit.set(inst.ids.PrepareStr("pattern").Derive())
		resp := inst.withInsert(inputFieldPattern, inst.patternHl.TextEdit(inst.ids.PrepareStr("pattern"), inst.pattern, false, regexeditSingle)).
			AccessibleName("Pattern").
			DesiredWidth(max(w-modeReserveW, patternMinW)).
			HintText(`a regular expression, such as \d+`).
			SendRespVal(&inst.pattern)
		if resp.HasGainedFocus() || resp.HasFocus() {
			inst.lastFocusedInput = inputFieldPattern
		}
		mode := inst.mode
		if selector.Segmented(inst.ids, "mode", &mode).
			OptionIcon(modeRegex, "", "Regex", "Write one pattern: what it matches, its groups and the syntax").
			OptionIcon(modeAdvanced, "", "Advanced", "Also what each ClickHouse function returns, replacements, and several patterns at once").
			Inline().SendResp() {
			gesture(inst, opSetMode, SetModeArgs{Mode: modeNames[mode]}, func() { inst.setMode(mode) })
		}
	}
	for range c.Horizontal().KeepIter() {
		c.Checkbox(inst.ids.PrepareStr("ci"), inst.caseInsensitive, "Ignore case (?i)").SendRespVal(&inst.caseInsensitive)
		c.Checkbox(inst.ids.PrepareStr("ml"), inst.multiline, "^ and $ match at lines (?m)").SendRespVal(&inst.multiline)
		c.Checkbox(inst.ids.PrepareStr("dot"), inst.dotAll, "Dot matches newline (?s)").SendRespVal(&inst.dotAll)
		switch s := inst.standing(); s.state {
		case patternStateInvalid:
			noteLabel(errorFg, icons.IconWarning+" "+s.reason, "Not a valid pattern. "+s.full)
		case patternStateClickHouseOnly:
			noteLabel(warnFg, icons.IconWarning+" ClickHouse accepts this pattern; its matches cannot be marked", "This window reads patterns with another engine, which says: "+s.full)
		}
	}
}

// renderDock is the text over the result tabs.
func (inst *App) renderDock() {
	inst.readTab()
	for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
		root := dock.InitRoot(dockText)
		results := make([]uint64, 0, len(dockTabs))
		for _, t := range dockTabs {
			results = append(results, dockResultBase+uint64(t))
		}
		_ = dock.Split(root, c.DockBelow, textShare, results...)
		dock.HideTabBarWhenAlone(dockText)
		if inst.layout.send {
			dock.ActivateTab(dockResultBase + uint64(inst.tab))
			inst.layout.send = false
		}
		for range dock.TabNoScroll(dockText, "Text") {
			inst.renderText()
		}
		for _, t := range dockTabs {
			if !inst.offers(t) {
				continue
			}
			for range dock.TabNoScroll(dockResultBase+uint64(t), inst.tabTitle(t)) {
				for range c.IdScope(inst.ids.PrepareStr(tabNames[t])) {
					w, _, shown := inst.paneSize("result")
					inst.layout.seen[t] = shown
					inst.renderResult(t, w)
				}
			}
		}
	}
}

// tabTitle is a result tab's title; the matches' says how many there are.
func (inst *App) tabTitle(t resultTabE) string {
	if a := inst.analysis(); t == resultTabMatches && inst.standing().state == patternStateValid && a.haystack != "" {
		return t.title() + " (" + strconv.Itoa(len(a.matches)) + ")"
	}
	return t.title()
}

func (inst *App) renderResult(t resultTabE, w float32) {
	switch t {
	case resultTabFunctions:
		inst.renderFunctionsTab(w)
	case resultTabMulti:
		inst.renderMultiTab(w)
	case resultTabSyntax:
		inst.renderSyntaxTab(w)
	default:
		inst.renderMatchesTab(w)
	}
}

// renderText is the text the pattern is matched against, with the matches
// marked in it. It scrolls in its own pane, so its length never takes room
// from the results.
func (inst *App) renderText() {
	c.Label("Text to search").Send()
	w, h, _ := inst.paneSize("text")
	inst.haystackEdit.set(inst.ids.PrepareStr("haystack").Derive())
	edit := c.TextEdit(inst.ids.PrepareStr("haystack"), inst.haystack, true).
		CodeEditor().
		AccessibleName("Text to search").
		HintText("paste or type the text here")
	resp := scrolledEditor(w, h, inst.withInsert(inputFieldHaystack, inst.markMatches(edit)).Frame(false), &inst.haystack)
	if resp.HasGainedFocus() || resp.HasFocus() {
		inst.lastFocusedInput = inputFieldHaystack
	}
}

// scrolledEditor sends a multi-line editor that fills a pane of w by h and
// scrolls in it. The horizontal axis is enabled only so that the editor's
// width does not flow back into the window's: the text wraps.
func scrolledEditor(w, h float32, edit c.TextEditFluid, text *string) (resp c.ResponseFlagsE) {
	rows := max(int((h-editorChromeH)/monoRowH), 1)
	for range c.ScrollArea().Hscroll(true).Vscroll(true).AutoShrink(false, false).KeepIter() {
		resp = edit.DesiredWidth(max(w-scrollBarW, 1)).DesiredRows(uint32(rows)).SendRespVal(text)
	}
	return
}

// renderStatusRow says how many matches there are and whether ClickHouse
// finds as many, and the engine check only when it has something to say.
func (inst *App) renderStatusRow() {
	for range c.Horizontal().KeepIter() {
		a := inst.analysis()
		state := inst.standing().state
		switch {
		case state == patternStateEmpty:
			c.Label("No pattern").Send()
		case state == patternStateInvalid:
			c.Label("No valid pattern").Send()
		case a.haystack == "":
			c.Label("No text").Send()
		case state == patternStateClickHouseOnly:
			c.Label("ClickHouse finds " + counted(int(inst.fnLane.view(inst.singleKey()).Value.Count), "match", "matches")).Send()
		default:
			c.Label(counted(len(a.matches), "match", "matches")).Send()
			c.Separator().Vertical().Send()
			inst.renderVerdict(a)
		}
		if text, tip := inst.engineCheckWarning(); text != "" {
			c.Separator().Vertical().Send()
			noteLabel(warnFg, icons.IconWarning+" "+text, tip)
		}
	}
}

// verdictE is how ClickHouse's own count stands to the matches marked.
type verdictE uint8

const (
	verdictAsking verdictE = iota
	verdictUnchecked
	verdictDiffers
	verdictAgrees
)

// verdictOf compares ClickHouse's own count with the matches marked. The
// marks come from Go's regexp, which reads the pattern as ClickHouse's
// functions do; this is where the person sees that it held. A failure stays
// while it is tried again.
func verdictOf(a *patternAnalysis, view laneView[fnOutcome]) (v verdictE, text, tip string) {
	switch {
	case view.Err != nil:
		return verdictUnchecked, "not checked with ClickHouse", clickHouseMessage(view.Err)
	case !view.Fresh:
		return verdictAsking, "asking ClickHouse…", ""
	case view.Value.Count != uint64(len(a.matches)):
		return verdictDiffers, "ClickHouse counts " + strconv.FormatUint(view.Value.Count, 10),
			"countMatches in ClickHouse returns another number than the matches marked here. Trust ClickHouse's; the Advanced mode shows every function's result."
	}
	return verdictAgrees, "ClickHouse finds the same", ""
}

func (inst *App) renderVerdict(a *patternAnalysis) {
	view := inst.fnLane.view(inst.singleKey())
	v, text, tip := verdictOf(a, view)
	switch v {
	case verdictAsking:
		c.Spinner().Size(14).Send()
		weakLabel(text)
	case verdictAgrees:
		coloredLabel(agreeFg, icons.IconCheck+" "+text)
		if inst.mode == modeAdvanced && view.Elapsed > 0 {
			weakLabel("answered in " + fmtElapsed(view.Elapsed))
		}
	default:
		noteLabel(warnFg, icons.IconWarning+" "+text, tip)
	}
}

// counted is a number with its noun.
func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// noteLabel is one coloured line cut at the room left, whole in its hover.
func noteLabel(fg color.Color, text, hover string) {
	for range c.HoverText(hover).KeepIter() {
		c.LabelAtoms(c.Atoms().BeginRichTextColored(fg, color.Transparent, text).End().Keep()).Truncate().Send()
	}
}

// monoText is a wrapped, selectable value.
func monoText(text string) {
	c.LabelAtoms(c.Atoms().BeginRichText(text).Monospace().End().Keep()).Wrap().Selectable(true).Send()
}

// tableView is one table's state between frames. Its rows are Go values, so
// the record only carries how many there are.
type tableView struct {
	grid recordtable.State
	rec  arrow.RecordBatch
	n    int
}

// rows returns a record of n rows, kept until n changes.
func (inst *tableView) rows(n int) arrow.RecordBatch {
	if inst.rec != nil && inst.n == n {
		return inst.rec
	}
	if inst.rec != nil {
		inst.rec.Release()
	}
	b := array.NewInt64Builder(memory.DefaultAllocator)
	defer b.Release()
	for i := range n {
		b.Append(int64(i))
	}
	col := b.NewArray()
	defer col.Release()
	inst.rec = array.NewRecordBatch(arrow.NewSchema([]arrow.Field{{Name: "row", Type: arrow.PrimitiveTypes.Int64}}, nil), []arrow.Array{col}, int64(n))
	inst.n = n
	return inst.rec
}

// renderTable draws n rows in a pane w wide and returns the row chosen, -1
// for none.
func (inst *App) renderTable(t *tableView, key string, n int, cols []recordtable.Column, w float32, selected int) (clicked int) {
	res := recordtable.Render(recordtable.Input{
		Ids: inst.ids, ScopeKey: key, Record: t.rows(n), Columns: cols, PaneWidth: w,
		NoRowNumbers: true, NoCopy: true, RowHeight: tableRowH,
		Selected: int64(selected), HasSelection: selected >= 0, State: &t.grid,
	})
	return int(res.Clicked)
}

var _ runtimeapp.MenuBarAppI = (*AppInstance)(nil)

// RenderMenus are the window's menus, in the menu bar the host draws.
func (inst *AppInstance) RenderMenus(ctx runtimeapp.FrameContextI) {
	inst.state.frameCtx = ctx
	inst.state.renderMenuButtons()
	inst.state.frameCtx = nil
}
