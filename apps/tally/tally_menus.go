package tally

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsbrowser"
)

// The window's menus hold every command it has, listed in every state and
// greyed with the reason in the hover where one does not apply (keelson-ux
// C1, C4).

var _ app.MenuBarAppI = (*App)(nil)

var (
	atomsMenuLocation = c.Atoms().Text("Location").Keep()
	atomsMenuView     = c.Atoms().Text("View").Keep()
)

const (
	whyNoBus     = "This needs the app runtime, and this host has none."
	whyNoStore   = "The window is not connected to a store."
	whyNoPlace   = "The pane shows no snapshot yet. Choose a mount."
	whySending   = "The last request is under way."
	whyOnePane   = "This needs the second pane."
	tipOpenPlay  = "Open this folder in play as a query you can edit"
	tipCopySftp  = "Copy where the pane is, as the SFTP server spells it"
	tipCopyMount = "Copy the rclone command that mounts this snapshot as a read-only folder"
	tipRefresh   = "Read the list of mounts and snapshots again"
	tipSync      = "Going to a folder in one pane goes there in the other too"
)

// RenderMenus are the window's menus, in the menu bar the host draws.
func (inst *App) RenderMenus(ctx app.FrameContextI) {
	inst.frameCtx = ctx
	for range c.MenuButton(atomsMenuLocation).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-location")) {
			inst.renderLocationMenu()
		}
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-view")) {
			inst.renderViewMenu()
		}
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

// whyNoOpenInPlay is why Open in play is off, "" when it is not.
func (inst *App) whyNoOpenInPlay(p *pane) string {
	openBusy, _ := inst.gestures.busy()
	_, placed := inst.locationOf(p)
	return firstWhy(whyUnless(inst.bus != nil, whyNoBus), whyUnless(inst.connected() != nil, whyNoStore),
		whyUnless(placed, whyNoPlace), whyUnless(!openBusy, whySending))
}

func (inst *App) renderLocationMenu() {
	p := inst.activePane()
	loc, placed := inst.locationOf(p)
	_, copyBusy := inst.gestures.busy()
	noCopy := firstWhy(whyUnless(inst.bus != nil, whyNoBus), whyUnless(placed, whyNoPlace), whyUnless(!copyBusy, whySending))
	if inst.menuItem("open-play", "Open in play", tipOpenPlay, inst.whyNoOpenInPlay(p)) {
		inst.openInPlay(inst.connected(), p)
	}
	if inst.menuItem("copy-path", "Copy the SFTP path", tipCopySftp, noCopy) {
		inst.copyToClipboard("the SFTP path", inst.sftpPath(p))
	}
	if inst.menuItem("copy-rclone", "Copy the rclone mount command", tipCopyMount, noCopy) {
		inst.copyToClipboard("the rclone mount command", rcloneMountCommand(loc, p.followLatest))
	}
	c.Separator().Send()
	if inst.menuItem("refresh", "Refresh the mounts", tipRefresh, whyUnless(inst.connected() != nil, whyNoStore)) {
		inst.mounts.Invalidate()
	}
}

func (inst *App) renderViewMenu() {
	offline := whyUnless(inst.connected() != nil, whyNoStore)
	if inst.menuCheck("mounts", "Mounts", "Show the list of mounts and snapshots, or give the files its room", !inst.mountsClosed, offline) {
		inst.mountsClosed = !inst.mountsClosed
	}
	if inst.menuCheck("second", "Second pane", "Browse another snapshot or mount under the first", inst.paneBOpen, offline) {
		if inst.paneBOpen {
			inst.closePaneB()
		} else {
			inst.showTabGesture(dockTabBrowseB)
		}
	}
	if inst.menuCheck("sync", "Browse both panes together", tipSync, inst.syncBrowse, firstWhy(offline, whyUnless(inst.paneBOpen, whyOnePane))) {
		if inst.syncBrowse = !inst.syncBrowse; inst.syncBrowse {
			inst.panes[paneIDB].st.SetDir(inst.panes[paneIDA].st.Dir())
		}
	}
	c.Separator().Send()
	p := inst.activePane()
	if inst.menuCheck("list", "As a list", "One folder at a time, with sizes and times", p.mode == fsbrowser.ModeList, "") {
		p.mode = fsbrowser.ModeList
	}
	if inst.menuCheck("outline", "As an outline", "The tree below the folder", p.mode == fsbrowser.ModeOutline, "") {
		p.mode = fsbrowser.ModeOutline
	}
	if inst.menuCheck("hidden", "Hidden files", "List names that start with a dot too", p.showHidden, "") {
		on := !p.showHidden
		inst.panes[paneIDA].showHidden, inst.panes[paneIDB].showHidden = on, on
	}
	c.Separator().Send()
	for _, id := range []uint64{dockTabDiff, dockTabFind, dockTabDu, dockTabProblems, dockTabPreview, dockTabInfo, dockTabHistory} {
		if inst.menuItem("tab-"+tabSlug(id), tabTitle(id), tabTips[id], offline) {
			inst.showTabGesture(id)
		}
	}
}

// tabTips say what each tab answers.
var tabTips = map[uint64]string{
	dockTabDiff:     "What changed between two snapshots, or between two mounts",
	dockTabFind:     "Find files by name, or lines by what they say",
	dockTabDu:       "Which folders and files take the space",
	dockTabProblems: "What could not be read, and a check of what is stored",
	dockTabPreview:  "The selected file's content",
	dockTabInfo:     "What the snapshot recorded about the selected file",
	dockTabHistory:  "The selected file in every snapshot of its mount",
}
