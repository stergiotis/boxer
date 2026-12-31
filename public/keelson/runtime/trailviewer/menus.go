package trailviewer

import (
	"fmt"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// The window's menus hold every command it has, listed in every state and
// greyed with the reason in the hover where one does not apply (keelson-ux
// C1, C4). The rows under the menu bar repeat the ones used all the time.

var _ app.MenuBarAppI = (*App)(nil)

var (
	atomsMenuTime = c.Atoms().Text("Time").Keep()
	atomsMenuRows = c.Atoms().Text("Rows").Keep()
	atomsMenuView = c.Atoms().Text("View").Keep()
)

const (
	tipRefresh      = "Read the trail again now"
	tipSendToPlay   = "Publish the rows the table holds and open them in a play window"
	tipGroup        = "Fold the rows under the model call that asked for them"
	tipCompare      = "Then click a second row: the Compare tab shows the two field by field. Ctrl- or Cmd-click on a row does the same at once."
	tipColourStatus = "One lane per status in the detail strip, in place of one per kind"

	whyNoRow     = "No row is selected."
	whyNoRows    = "The table holds no row."
	whyNoCompare = "No second row was picked."
	whyNoEarlier = "This is the oldest row the table holds."
	whyNoNewer   = "This is the newest row the table holds."
	whyTreeCase  = "Drawn for a task or a conversation case, whose rows hang off one another."
)

// RenderMenus are the window's menus, in the menu bar the host draws.
func (inst *App) RenderMenus(ctx app.FrameContextI) {
	inst.frameCtx = ctx
	off := ""
	if src := sourceRef.Load(); !src.persisted() {
		off = "The trail is not kept on this host: " + notPersistedReason(src) + "."
	}
	menu := func(key string, body func(off string)) {
		for range c.IdScope(inst.ids.PrepareStr(key)) {
			body(off)
		}
	}
	for range c.MenuButton(atomsMenuTime).KeepIter() {
		menu("menu-time", inst.renderTimeMenu)
	}
	for range c.MenuButton(atomsMenuRows).KeepIter() {
		menu("menu-rows", inst.renderRowsMenu)
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		menu("menu-view", inst.renderViewMenu)
	}
}

func (inst *App) renderTimeMenu(off string) {
	for _, a := range inst.navActions(time.Now()) {
		if cmdwidget.Item(inst.ids.PrepareStr(a.key), a.label).Tip(a.tip).Why(off, a.why).SendResp() {
			inst.navigate(a)
		}
	}
	c.Separator().Send()
	if cmdwidget.Item(inst.ids.PrepareStr("refresh"), "Refresh").Tip(tipRefresh).Why(off).SendResp() {
		inst.refreshGesture()
	}
}

func (inst *App) renderRowsMenu(off string) {
	now := time.Now()
	noRows := cmdwidget.FirstWhy(off, cmdwidget.WhyUnless(len(inst.cache.rows) > 0, whyNoRows))
	noRow := cmdwidget.FirstWhy(off, cmdwidget.WhyUnless(inst.hasSelected, whyNoRow))
	prev, play, next := inst.replayControls()
	if cmdwidget.Item(inst.ids.PrepareStr("prev"), "Previous row").Tip(prev.tip).Why(off, prev.why).SendResp() {
		inst.stepRow(-1)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("next"), "Next row").Tip(next.tip).Why(off, next.why).SendResp() {
		inst.stepRow(1)
	}
	label := "Play the rows"
	if inst.replay.playing {
		label = "Pause"
	}
	if cmdwidget.Item(inst.ids.PrepareStr("play"), label).Tip(play.tip).Why(off, play.why).SendResp() {
		inst.toggleReplay(now)
	}
	c.Separator().Send()
	if cmdwidget.Item(inst.ids.PrepareStr("compare"), "Compare with…").Tip(tipCompare).Why(noRow).SendResp() {
		inst.startPicking()
	}
	if cmdwidget.Item(inst.ids.PrepareStr("compare-clear"), "Clear comparison").
		Tip("Forget the second row").Why(off, cmdwidget.WhyUnless(inst.hasCompare, whyNoCompare)).SendResp() {
		inst.setCompareGesture(0)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("clear"), "Clear selection").Tip("Close the selected row's pane").Why(noRow).SendResp() {
		inst.selectGesture(0)
	}
	c.Separator().Send()
	if cmdwidget.Item(inst.ids.PrepareStr("send-play"), "Send to play").Tip(tipSendToPlay).Why(noRows).SendResp() {
		inst.sendToPlayGesture()
	}
}

func (inst *App) renderViewMenu(off string) {
	view, list := inst.tabs.View, inst.side
	for _, t := range ViewTabs {
		tip := "Show this view of the rows"
		if !t.availableFor(inst.caseValue.Kind) {
			tip = whyTreeCase
		}
		if selector.RadioValue(inst.ids.PrepareStr("view-"+t.String()), &view, t).Text(t.Label()).Tooltip(tip).Why(off).SendResp() {
			inst.setTabGesture(t)
		}
	}
	c.Separator().Send()
	for i := range sideNames {
		side := sideE(i)
		if selector.RadioValue(inst.ids.PrepareStr("list-"+side.String()), &list, side).
			Text(side.title(len(inst.exc.open))).Tooltip("Show this list at the left").Why(off).SendResp() {
			inst.setSideGesture(side)
		}
	}
	c.Separator().Send()
	if cmdwidget.Check(inst.ids.PrepareStr("group"), "Group by parent", inst.grouped).Tip(tipGroup).Why(off).SendResp() {
		inst.setGroupedGesture(!inst.grouped)
	}
	if cmdwidget.Check(inst.ids.PrepareStr("colour-status"), "Colour by status", inst.strip == StripByStatus).Tip(tipColourStatus).Why(off).SendResp() {
		inst.toggleColour()
	}
}

func (inst *App) toggleColour() {
	next := StripByStatus
	if inst.strip == StripByStatus {
		next = StripByKind
	}
	inst.setStripGesture(next)
}

// startPicking makes the next click in the table pick the row to compare
// the selected one with, and brings the table and the Compare tab forward.
func (inst *App) startPicking() {
	inst.picking = true
	if inst.tabs.View != TabTable {
		inst.setTabGesture(TabTable)
	}
	if inst.tabs.Detail != TabCompare {
		inst.setTabGesture(TabCompare)
	}
}

// replayControl is what a replay button does now.
type replayControl struct{ label, tip, why string }

func (inst *App) replayControls() (prev, play, next replayControl) {
	rows := inst.cache.rows
	_, canPrev := neighbourRow(rows, inst.selectionId(), inst.hasSelected, -1)
	_, canNext := neighbourRow(rows, inst.selectionId(), inst.hasSelected, 1)
	none := cmdwidget.WhyUnless(len(rows) > 0, whyNoRows)
	prev = replayControl{labelPrevRow, "The row before the selected one, in time · Left", cmdwidget.FirstWhy(none, cmdwidget.WhyUnless(canPrev, whyNoEarlier))}
	next = replayControl{labelNextRow, "The row after the selected one, in time · Right", cmdwidget.FirstWhy(none, cmdwidget.WhyUnless(canNext, whyNoNewer))}
	play = replayControl{labelPlay, fmt.Sprintf("Replay the window's rows in time order, one every %.1f s, stopping at the newest · Space", replayDwell.Seconds()), none}
	if inst.replay.playing {
		play.label, play.tip = labelPause, "Pause the replay · Space"
	}
	return
}
