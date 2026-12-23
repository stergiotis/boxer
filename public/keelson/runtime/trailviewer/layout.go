package trailviewer

import (
	"fmt"
	"math/bits"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
)

// The window under the time controls is one dock (ADR-0350 §SD4): the lists
// at the left, the views in the middle, and the selected row at the right
// while a row is selected, with a dock of its own for the row's tabs. The
// state says which tab is in front (App.side, App.tabs) and the dock only
// shows it, so a command and a click on a tab end in the same place.

const (
	// listsWidth is the width in points the lists' strip of four tabs
	// needs; listsShareMin and listsShareMax bound the share of the window
	// it takes.
	listsWidth    = 280.0
	listsShareMin = 0.18
	listsShareMax = 0.34
	// rowSplit is where the row's pane begins, as a share of the room right
	// of the lists.
	rowSplit = 0.58
	// rowHeadShare is the most of the row's pane its head takes above the
	// marks and the tabs, at least rowHeadMin points; rowHeadMax and
	// rowPaneW hold until the pane has been measured.
	rowHeadShare = 0.4
	rowHeadMin   = 96.0
	rowHeadMax   = 220.0
	rowPaneW     = 320.0
	// markReasonMin and markReasonMax bound the reason's field, which leaves
	// markButtonW to the first mark beside it.
	markReasonMin = 90.0
	markReasonMax = 200.0
	markButtonW   = 95.0
)

// The dock's tab ids: a view is viewTabBase plus its TabE, a list
// listTabBase plus its sideE.
const (
	viewTabBase uint64 = 0x100
	listTabBase uint64 = 0x200
	rowTabId    uint64 = 0x300
)

// dockFollow keeps the front tab of one strip and the window's value for it
// the same. The dock does not say which tab is in front; a tab's body does,
// by a probe that reports only when the body was drawn, one frame late.
type dockFollow struct {
	started bool
	value   uint8
	// was is the tabs drawn on the frame before, a bit each.
	was uint32
	// raising says the value was set by something other than a click on the
	// strip, and its tab has not come to the front yet.
	raising bool
}

// step takes the window's value and the tabs drawn last frame. picked is a
// tab the person brought to the front, to be made the value.
func (inst *dockFollow) step(value uint8, drawn uint32) (picked uint8, ok bool) {
	fresh := drawn &^ inst.was
	inst.was = drawn
	front := drawn&(1<<value) != 0
	if !inst.started || value != inst.value {
		inst.started, inst.value, inst.raising = true, value, true
	}
	if front {
		inst.raising = false
		return
	}
	if !inst.raising && fresh != 0 {
		return uint8(bits.TrailingZeros32(fresh)), true
	}
	return
}

// tabSeq keys the probe of one tab's body.
func (inst *App) tabSeq(id uint64) uint64 {
	return c.ProbeSeq("trailviewer-"+strconv.FormatUint(inst.instance, 10), "tab-"+strconv.FormatUint(id, 16))
}

// markTab arms the probe of one tab's body; it is the first thing in it.
func (inst *App) markTab(id uint64) { c.CaptureUiAvailableRect(inst.tabSeq(id)) }

// drawnTabs is which of n tabs from base on had their body drawn last frame,
// a bit each.
func (inst *App) drawnTabs(base uint64, n int) (drawn uint32) {
	for i := range n {
		if r, ok := c.CurrentApplicationState.StateManager.GetUiRect(inst.tabSeq(base + uint64(i))); ok && r.MaxX > r.MinX {
			drawn |= 1 << i
		}
	}
	return
}

// syncDocks reads which tabs were in front last frame and makes a click on
// one the window's value. It runs before the tabs are declared.
func (inst *App) syncDocks() {
	tabs := inst.drawnTabs(viewTabBase, len(AllTabs))
	detailTabs := uint32(1)<<(TabCompare+1) - 1
	inst.viewsDrawn = tabs &^ detailTabs
	if t, ok := inst.followView.step(uint8(inst.tabs.View), inst.viewsDrawn); ok {
		inst.setTabGesture(TabE(t))
	}
	if s, ok := inst.followSide.step(uint8(inst.side), inst.drawnTabs(listTabBase, len(sideNames))); ok {
		inst.setSideGesture(sideE(s))
	}
	if !inst.hasSelected {
		// The pane is made anew by the next selection.
		inst.followDetail = dockFollow{}
		return
	}
	if t, ok := inst.followDetail.step(uint8(inst.tabs.Detail), tabs&detailTabs); ok {
		inst.setTabGesture(TabE(t))
	}
}

// viewShown reports whether a view is read and drawn: the window's view, and
// one the person has dragged beside it.
func (inst *App) viewShown(t TabE) bool {
	return inst.tabs.View == t || inst.viewsDrawn&(1<<t) != 0
}

// renderDock is the lists, the views and the selected row.
func (inst *App) renderDock() {
	exc := inst.exceptions()
	inst.syncDocks()
	for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
		if inst.hasSelected && dock.CloseRequested(rowTabId) {
			inst.selectGesture(0)
		}
		viewIds := make([]uint64, 0, len(ViewTabs))
		for _, t := range ViewTabs {
			viewIds = append(viewIds, viewTabBase+uint64(t))
		}
		listIds := make([]uint64, 0, len(sideNames))
		for s := range sideNames {
			listIds = append(listIds, listTabBase+uint64(s))
		}
		root := dock.InitRoot(viewIds...)
		dock.Split(root, c.DockLeft, min(max(listsWidth/inst.stripW, listsShareMin), listsShareMax), listIds...)
		dock.Split(root, c.DockRight, rowSplit, rowTabId)
		// One tab is brought forward per frame; the other strip's waits.
		switch {
		case inst.followView.raising:
			dock.ActivateTab(viewTabBase + uint64(inst.tabs.View))
		case inst.followSide.raising:
			dock.ActivateTab(listTabBase + uint64(inst.side))
		}
		for _, t := range ViewTabs {
			body := func() {
				inst.markTab(viewTabBase + uint64(t))
				if !inst.viewShown(t) {
					// Reaches the host only when this tab is in front, which
					// is the frame of the click: the body follows in the next.
					c.RequestRepaint()
					return
				}
				inst.renderView(t)
			}
			// The two plots are taller than a low window and scroll; a table
			// or a tree scrolls itself.
			if t == TabDotted || t == TabSeries {
				for range dock.Tab(viewTabBase+uint64(t), t.Label()) {
					body()
				}
				continue
			}
			for range dock.TabNoScroll(viewTabBase+uint64(t), t.Label()) {
				body()
			}
		}
		for i := range sideNames {
			side := sideE(i)
			for range dock.TabNoScroll(listTabBase+uint64(side), side.title(len(exc.open))) {
				inst.markTab(listTabBase + uint64(side))
				inst.renderSide(side, exc)
			}
		}
		if inst.hasSelected {
			dock.Closable(rowTabId)
			for range dock.TabNoScroll(rowTabId, "Selected row") {
				inst.renderRowPane()
			}
		}
	}
}

func (inst *App) renderView(t TabE) {
	switch t {
	case TabTree:
		inst.renderTree()
	case TabMatrix:
		inst.renderMatrix()
	case TabDotted:
		inst.renderDotted()
	case TabDayHour:
		inst.renderDayHour()
	case TabSeries:
		inst.renderSeries()
	default:
		inst.renderTable()
	}
}

// title is the list's title in its strip; open is the open exceptions.
func (inst sideE) title(open int) string {
	switch inst {
	case sideExceptions:
		return fmt.Sprintf("Exceptions (%d)", open)
	case sideRules:
		return "Rules"
	case sideViews:
		return "Views"
	}
	return "Facets"
}

func (inst *App) renderSide(side sideE, exc exceptionSet) {
	switch side {
	case sideExceptions:
		inst.renderExceptions(exc)
	case sideRules:
		inst.renderRules(exc)
	case sideViews:
		inst.renderViews()
	default:
		inst.renderFacets()
	}
}

// renderRowPane is the selected row: what it is, its exceptions and mark,
// the marks to give it, and under them the four tabs. What the row is
// scrolls past its share of the pane, so a low window still shows the mark
// buttons and a tab's body.
func (inst *App) renderRowPane() {
	head, width := float32(rowHeadMax), float32(rowPaneW)
	if p, ok := c.CurrentApplicationState.StateManager.GetUiRect(inst.tabSeq(rowTabId)); ok {
		head, width = max((p.MaxY-p.MinY)*rowHeadShare, rowHeadMin), p.MaxX-p.MinX
	}
	inst.markTab(rowTabId)
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, true).MaxHeight(head).KeepIter() {
		inst.renderRowHead()
	}
	inst.renderMarking(width)
	c.AddSpace(styletokens.PaddingHair(inst.density))
	inst.renderRowTabs()
}

func (inst *App) renderRowHead() {
	r := &inst.selected
	l := inst.verdicts.line(r.Run)
	for range c.HorizontalWrapped().KeepIter() {
		badge.New(inst.ids.PrepareStr("d-verdict"), l.Mark()).Tone(toneOf(l.Tone())).Variant(badge.VariantSoft).Size(badge.SizeSm).
			Tooltip(l.Label()).Send()
		badge.New(inst.ids.PrepareStr("d-kind"), appops.CutText(r.Kind, 40)).Tone(badge.TonePrimary).Variant(badge.VariantSoft).Size(badge.SizeSm).Send()
		c.LabelAtoms(c.Atoms().BeginRichTextColored(detailMutedFg, detailBgClear,
			inst.picker.format(r.Ts(), "2006-01-02 15:04:05.000 MST")).Small().Monospace().End().Keep()).Send()
	}
	c.Label(appops.CutText(r.Headline, 300)).Wrap().Send()
	if bc := breadcrumb(r); bc != "" {
		c.LabelAtoms(c.Atoms().BeginRichTextColored(detailMutedFg, detailBgClear, bc).Small().End().Keep()).Wrap().Send()
	}
	inst.renderReview()
}

func (inst *App) renderRowTabs() {
	for dock := range c.DockArea(inst.ids.PrepareStr("row-dock")) {
		ids := make([]uint64, 0, len(DetailTabs))
		for _, t := range DetailTabs {
			ids = append(ids, viewTabBase+uint64(t))
		}
		dock.InitRoot(ids...)
		if inst.followDetail.raising {
			dock.ActivateTab(viewTabBase + uint64(inst.tabs.Detail))
		}
		for _, t := range DetailTabs {
			for range dock.Tab(viewTabBase+uint64(t), t.Label()) {
				inst.markTab(viewTabBase + uint64(t))
				switch t {
				case TabPrevious:
					inst.renderPrevious()
				case TabContext:
					inst.renderContext()
				case TabCompare:
					inst.renderCompare()
				default:
					inst.renderFields()
				}
			}
		}
	}
}

// renderStatus is the foot of the window, one line that does not wrap, so a
// read moves nothing above it (ADR-0350 §SD12): where the read stands, the
// evidence, and then what the strip holds or, while a read runs, its progress.
func (inst *App) renderStatus() {
	for range c.Horizontal().KeepIter() {
		inst.renderReadState()
		inst.renderVerdicts()
		if !inst.renderReadProgress() {
			c.LabelAtoms(c.Atoms().BeginRichTextColored(detailMutedFg, detailBgClear,
				stripLineIn(inst.cache.buckets, inst.cache.step, inst.picker.loc)).Small().End().Keep()).Truncate().Send()
		}
	}
}

// navAction is one way to move the window: a button of the time row and an
// item of the Time menu.
type navAction struct {
	key, label, tip string
	// why says why the action does nothing now; "" when it does something.
	why    string
	target Window
	back   bool
	// menu says the action is in the Time menu only: the row stays one line
	// at the smallest window.
	menu bool
}

const (
	whyNoRead  = "The window has no span."
	whyNoBack  = "The window has not been changed yet."
	whyNoLater = "The window already ends now."
	whyNoIn    = "The window is as narrow as the buttons make it."
	whyNoFit   = "No row lies in the surroundings the band shows, or the window already fits them."
	whyLive    = "The window already ends now and moves with the clock."
)

// navActions are the window's moves from where it is (ADR-0350 §SD13), in
// the order the row and the menu show them.
func (inst *App) navActions(now time.Time) (as []navAction) {
	from, to := inst.window.Resolve(now)
	var anchor time.Time
	if inst.hasSelected {
		anchor = inst.selected.Ts()
	}
	add := func(a navAction, ok bool, why string) {
		if !ok {
			a.why = why
		}
		as = append(as, a)
	}
	_, canBack := inst.history.top()
	add(navAction{key: "nav-back", label: "Back", tip: "The window before this one", back: true}, canBack, whyNoBack)
	w, ok := shiftWindow(from, to, now, -1)
	add(navAction{key: "nav-earlier", label: "Earlier", tip: "Half a window back in time", target: w}, ok, whyNoRead)
	w, ok = shiftWindow(from, to, now, 1)
	add(navAction{key: "nav-later", label: "Later", tip: "Half a window on in time, never past now", target: w}, ok, whyNoLater)
	w, ok = zoomWindow(from, to, now, anchor, inst.hasSelected, true)
	add(navAction{key: "nav-zoom-out", label: "Zoom out", tip: "Twice the window, about the selected row or the middle", target: w}, ok, whyNoRead)
	w, ok = zoomWindow(from, to, now, anchor, inst.hasSelected, false)
	add(navAction{key: "nav-zoom-in", label: "Zoom in", menu: true, tip: "Half the window, about the selected row or the middle", target: w}, ok, whyNoIn)
	w, ok = fitWindow(inst.cache.ctxBuckets, inst.cache.ctxStep)
	add(navAction{key: "nav-fit", label: "Fit", menu: true, tip: "From the first to the last row the band shows", target: w}, ok, whyNoFit)
	add(navAction{key: "nav-live", label: "Live", tip: "A span ending now, which moves with the clock", target: Window{Last: roundLive(to.Sub(from))}},
		inst.window.Last == 0, whyLive)
	return
}

func (inst *App) navigate(a navAction) {
	if a.back {
		inst.backGesture()
		return
	}
	inst.setWindowGesture(a.target)
}

// renderTimeRow is the row under the band, drawn by it (timescrubber's
// Controls) before its time field: the replay's steps and the window's
// moves, without the two the Time menu keeps to itself. A control that does not apply is greyed in place, so the row does
// not move under the reader.
func (inst *App) renderTimeRow() {
	now := inst.now
	inst.renderReplay(now)
	c.AddSpace(styletokens.GapPanels(inst.density))
	for _, a := range inst.navActions(now) {
		if a.menu {
			continue
		}
		if inst.rowButton(a.key, a.label, a.tip, a.why) {
			inst.navigate(a)
		}
	}
	c.AddSpace(styletokens.GapPanels(inst.density))
}

// rowButton is one control of the time row, greyed with why in its tooltip
// when why is not "".
func (inst *App) rowButton(key, label, tip, why string) (clicked bool) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		clicked = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Kind(c.ButtonKindGhost).ReserveFrame().
			HoverText(tip).SendResp().HasPrimaryClicked()
	}
	return clicked && why == ""
}
