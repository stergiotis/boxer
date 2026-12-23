package trailviewer

import (
	"fmt"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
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

// menuItem draws one command, greyed with why in its hover when why is not
// ""; it says whether the command was chosen.
func (inst *App) menuItem(key, label, tip, why string) (chosen bool) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).HoverText(tip).SendResp().HasPrimaryClicked() && why == ""
	}
	return
}

// menuCheck draws a setting as a checked item; it says whether it was
// clicked.
func (inst *App) menuCheck(key, label, tip string, on bool, why string) (clicked bool) {
	if why != "" {
		tip = why
	}
	box := on
	for range c.EnabledUi(why == "").KeepIter() {
		for range c.HoverText(tip).KeepIter() {
			clicked = c.Checkbox(inst.ids.PrepareStr(key), on, label).SendRespVal(&box).HasPrimaryClicked() && why == ""
		}
	}
	return
}

// firstWhy is the first reason that holds.
func firstWhy(whys ...string) string {
	for _, w := range whys {
		if w != "" {
			return w
		}
	}
	return ""
}

func whyUnless(ok bool, why string) string {
	if ok {
		return ""
	}
	return why
}

func (inst *App) renderTimeMenu(off string) {
	for _, a := range inst.navActions(time.Now()) {
		if inst.menuItem(a.key, a.label, a.tip, firstWhy(off, a.why)) {
			inst.navigate(a)
		}
	}
	c.Separator().Send()
	if inst.menuItem("refresh", "Refresh", tipRefresh, off) {
		inst.refreshGesture()
	}
}

func (inst *App) renderRowsMenu(off string) {
	now := time.Now()
	noRows := firstWhy(off, whyUnless(len(inst.cache.rows) > 0, whyNoRows))
	noRow := firstWhy(off, whyUnless(inst.hasSelected, whyNoRow))
	prev, play, next := inst.replayControls()
	if inst.menuItem("prev", "Previous row", prev.tip, firstWhy(off, prev.why)) {
		inst.stepRow(-1)
	}
	if inst.menuItem("next", "Next row", next.tip, firstWhy(off, next.why)) {
		inst.stepRow(1)
	}
	label := "Play the rows"
	if inst.replay.playing {
		label = "Pause"
	}
	if inst.menuItem("play", label, play.tip, firstWhy(off, play.why)) {
		inst.toggleReplay(now)
	}
	c.Separator().Send()
	if inst.menuItem("compare", "Compare with…", tipCompare, noRow) {
		inst.startPicking()
	}
	if inst.menuItem("compare-clear", "Clear comparison", "Forget the second row", firstWhy(off, whyUnless(inst.hasCompare, whyNoCompare))) {
		inst.setCompareGesture(0)
	}
	if inst.menuItem("clear", "Clear selection", "Close the selected row's pane", noRow) {
		inst.selectGesture(0)
	}
	c.Separator().Send()
	if inst.menuItem("send-play", "Send to play", tipSendToPlay, noRows) {
		inst.sendToPlayGesture()
	}
}

func (inst *App) renderViewMenu(off string) {
	for _, t := range ViewTabs {
		tip := "Show this view of the rows"
		if !t.availableFor(inst.caseValue.Kind) {
			tip = whyTreeCase
		}
		if inst.menuCheck("view-"+t.String(), t.Label(), tip, inst.tabs.View == t, off) {
			inst.setTabGesture(t)
		}
	}
	c.Separator().Send()
	for i := range sideNames {
		side := sideE(i)
		if inst.menuCheck("list-"+side.String(), side.title(len(inst.exc.open)), "Show this list at the left", inst.side == side, off) {
			inst.setSideGesture(side)
		}
	}
	c.Separator().Send()
	if inst.menuCheck("group", "Group by parent", tipGroup, inst.grouped, off) {
		inst.setGroupedGesture(!inst.grouped)
	}
	if inst.menuCheck("colour-status", "Colour by status", tipColourStatus, inst.strip == StripByStatus, off) {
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
	none := whyUnless(len(rows) > 0, whyNoRows)
	prev = replayControl{labelPrevRow, "The row before the selected one, in time · Left", firstWhy(none, whyUnless(canPrev, whyNoEarlier))}
	next = replayControl{labelNextRow, "The row after the selected one, in time · Right", firstWhy(none, whyUnless(canNext, whyNoNewer))}
	play = replayControl{labelPlay, fmt.Sprintf("Replay the window's rows in time order, one every %.1f s, stopping at the newest · Space", replayDwell.Seconds()), none}
	if inst.replay.playing {
		play.label, play.tip = labelPause, "Pause the replay · Space"
	}
	return
}
