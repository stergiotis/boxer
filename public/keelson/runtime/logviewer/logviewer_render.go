package logviewer

import (
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

const (
	paneLines uint64 = iota + 1
	paneLine
)

const (
	// linesShare is the part of the window the lines keep when the pane of the
	// selected one opens.
	linesShare = 0.5
	// rowHeight is the height of the bar of This run and All runs, the
	// tallest of the filters, on whose middle line the others stand.
	rowHeight = 36
	appWidth  = 150
	msgWidth  = 220
	// filtersOneRow is the width the filters need on one row, and
	// windowChipWidth what the chip of a single window adds to it.
	filtersOneRow   = 980
	windowChipWidth = 150
)

const (
	tipLevel   = "The least severe level shown"
	tipApp     = "Patterns separated by spaces; a line is shown when the id of the app that wrote it matches all of them. Upper and lower case are the same."
	tipMessage = "Patterns separated by spaces; a line is shown when its message matches all of them. Upper and lower case are the same."
	tipRuns    = "This run is this program since it was started. All runs adds the earlier ones of the last seven days."
	tipClear   = "Show the lines of every level, app and window of this run"
	tipFollow  = "Keep the newest line in view. It waits while a line is selected, and scrolling up turns it off."
	tipRefresh = "Read the log now"
	tipWindow  = "Only the lines one window wrote are shown. Click to show every window's."
	tipTrouble = "The lines at the level of a warning and above"
	whyNoClear = "No filter is set."
	noteNoFull = "A pattern that is not a valid regular expression matches literally."
)

func (inst *LogViewerApp) render() {
	inst.density = styletokens.ActiveDensity()
	src := inst.source()
	if !src.persisted() {
		for range c.PanelCentralInside().KeepIter() {
			inst.renderNotStored(src)
		}
		return
	}
	width, _, ok := c.CapturePaneSize(inst.ids.ProbeSeq("body"))
	for range c.PanelBottomInside(inst.ids.PrepareStr("status")).Resizable(false).KeepIter() {
		inst.renderStatusRow(src)
	}
	need := float32(filtersOneRow)
	if inst.filterInstance != 0 {
		need += windowChipWidth
	}
	for range c.PanelTopInside(inst.ids.PrepareStr("filters")).Resizable(false).KeepIter() {
		inst.renderFilters(ok && width < need)
	}
	for range c.PanelCentralInside().KeepIter() {
		for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
			root := dock.InitRoot(paneLines)
			dock.Split(root, c.DockBelow, linesShare, paneLine)
			dock.HideTabBarWhenAlone(paneLines)
			if inst.hasSelected && dock.CloseRequested(paneLine) {
				inst.selectGesture(Entry{}, false)
			}
			for range dock.TabNoScroll(paneLines, "Lines") {
				inst.renderLines()
			}
			if inst.hasSelected {
				dock.Closable(paneLine)
				for range dock.Tab(paneLine, "Selected line") {
					inst.renderLine()
				}
			}
		}
	}
	inst.requestFrames()
}

// requestFrames asks for the frames the window needs without input: one to
// land a read in flight, a few for a scroll to settle, and one to start the
// next read.
func (inst *LogViewerApp) requestFrames() {
	switch {
	case inst.cache.runner.Running():
		c.RequestRepaintAfter(0.1)
	case inst.table.scrolling():
		c.RequestRepaint()
	case inst.cache.scope != inst.filterValue():
		c.RequestRepaintAfter(scopeSettle.Seconds())
	default:
		c.RequestRepaintAfter(refreshInterval().Seconds())
	}
}

// renderNotStored is the window where no log line reaches the store.
func (inst *LogViewerApp) renderNotStored(src *Source) {
	c.UiSetMinWidthAvailable()
	c.AddSpace(styletokens.PaddingOuter(inst.density))
	c.LabelAtoms(c.Atoms().BeginRichText("The log is not stored").Heading().End().Keep()).Send()
	c.AddSpace(styletokens.PaddingInner(inst.density))
	c.Label("This window reads log lines back from ClickHouse, and this program does not write them there: " + notPersistedWhy(src) + ".").Wrap().Send()
	c.AddSpace(styletokens.PaddingInner(inst.density))
	c.LabelAtoms(c.Atoms().Text("To read them here, start the program with ").BeginRichText("BOXER_LOG_FACTS=1").Monospace().End().
		Text(" and a ClickHouse server it can reach.").Keep()).Wrap().Send()
}

// button draws a command, greyed with its reason in the hover where why says
// it does not apply.
func (inst *LogViewerApp) button(key, label, tip string, kind c.ButtonKindE, why string) (clicked bool) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		clicked = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Kind(kind).ReserveFrame().HoverText(tip).
			SendResp().HasPrimaryClicked() && why == ""
	}
	return
}

// whyNoClearing is why the filter cannot be cleared, "" when it can.
func (inst *LogViewerApp) whyNoClearing() string {
	if inst.filterValue() == noFilter {
		return whyNoClear
	}
	return ""
}

// noFilter is the filter a window opens with: every line of this run.
var noFilter = filterState{Level: zerolog.TraceLevel}

func (inst *LogViewerApp) renderFilters(twoRows bool) {
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		inst.renderLevel()
		inst.renderPatterns()
		if !twoRows {
			inst.renderScope()
		}
	}
	if twoRows {
		for range c.Horizontal().KeepIter() {
			c.UiSetMinHeight(rowHeight)
			inst.renderScope()
		}
	}
	if hasLiteral(inst.filterAppId) || hasLiteral(inst.filterMessage) {
		c.Label(noteNoFull).Wrap().Send()
	}
}

func (inst *LogViewerApp) renderLevel() {
	c.Label("Level").Selectable(false).Send()
	for range c.HoverText(tipLevel).KeepIter() {
		for range c.ComboBox(inst.ids.PrepareStr("level"), c.WidgetText().Text("").Keep(),
			c.WidgetText().Text(floorLabel(inst.filterLevel)).Keep()).KeepIter() {
			for _, lvl := range levelOptions {
				if c.Button(inst.ids.PrepareStr("level-"+lvl.String()), c.Atoms().Text(floorLabel(lvl)).Keep()).
					Selected(lvl == inst.filterLevel).FrameWhenInactive(false).
					SendResp().HasPrimaryClicked() && lvl != inst.filterLevel {
					inst.setLevelGesture(lvl)
				}
			}
		}
	}
}

// renderPatterns is the two pattern boxes. They commit on every keystroke and
// apply inside the frame, so their writes are the app's (ADR-0345 §SD3).
func (inst *LogViewerApp) renderPatterns() {
	c.Label("App").Selectable(false).Send()
	inst.appFilterH = widgethandle.Make(inst.ids.PrepareStr("app-filter").Derive())
	for range c.HoverText(tipApp).KeepIter() {
		inst.appHl.TextEdit(inst.ids.PrepareStr("app-filter"), inst.filterAppId, false, regexedit.ModeTokens).DesiredWidth(appWidth).
			HintText("Filter (regex)").AccessibleName("App").SendRespVal(&inst.filterAppId)
	}
	c.Label("Message").Selectable(false).Send()
	inst.msgFilterH = widgethandle.Make(inst.ids.PrepareStr("msg-filter").Derive())
	for range c.HoverText(tipMessage).KeepIter() {
		inst.msgHl.TextEdit(inst.ids.PrepareStr("msg-filter"), inst.filterMessage, false, regexedit.ModeTokens).DesiredWidth(msgWidth).
			HintText("Filter (regex, space = AND)").AccessibleName("Message").SendRespVal(&inst.filterMessage)
	}
}

// renderScope is the rest of the filters: whose lines, back to all of them,
// and whether the table keeps up with the newest.
func (inst *LogViewerApp) renderScope() {
	for range c.HoverText(tipRuns).KeepIter() {
		all := inst.filterAllRuns
		selector.Segmented(inst.ids, "runs", &all).Option(false, "This run").Option(true, "All runs").SendResp()
		if all != inst.filterAllRuns {
			inst.setAllRunsGesture(all)
		}
	}
	if inst.filterInstance != 0 &&
		inst.button("window", fmt.Sprintf("Only window %d %s", inst.filterInstance, icons.PhX), tipWindow, c.ButtonKindSecondary, "") {
		f := inst.filterValue()
		f.Instance = 0
		inst.setFilterGesture(f)
	}
	if inst.button("clear", "Clear filters", tipClear, c.ButtonKindGhost, inst.whyNoClearing()) {
		inst.setFilterGesture(noFilter)
	}
	for range c.HoverText(tipFollow).KeepIter() {
		c.Checkbox(inst.ids.PrepareStr("follow"), inst.followDraft, "Follow").SendRespVal(&inst.followDraft)
	}
}

// renderStatusRow says what is shown, how old it is, and what is wrong.
func (inst *LogViewerApp) renderStatusRow(src *Source) {
	for range c.Horizontal().KeepIter() {
		tip := fmt.Sprintf("The window reads the log every %s, and at once from List, Refresh. A line can take a few seconds to reach the store.", refreshInterval())
		if src.Sink != nil {
			tip += fmt.Sprintf("\nSince this program started it wrote %s, of which %d are stored.", counted(src.Sink.Decoded(), "line", "lines"), src.Sink.Written())
		}
		for range c.HoverText(tip).KeepIter() {
			c.Label(statusText(len(inst.shownRows()), &inst.cache, inst.filterValue(), cacheCap(), time.Now())).Selectable(false).Send()
		}
		found := inst.problems.Snapshot()
		if !found.Empty() {
			c.Separator().Vertical().Send()
		}
		pr := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: found, State: &inst.problemsChip})
		if pr.Dismiss != 0 {
			inst.problems.Dismiss(pr.Dismiss)
		}
	}
}
