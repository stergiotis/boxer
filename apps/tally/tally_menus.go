package tally

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsbrowser"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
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

// whyNoOpenInPlay is why Open in play is off, "" when it is not.
func (inst *App) whyNoOpenInPlay(p *pane) string {
	openBusy, _ := inst.gestures.busy()
	_, placed := inst.locationOf(p)
	return cmdwidget.FirstWhy(cmdwidget.WhyUnless(inst.bus != nil, whyNoBus), cmdwidget.WhyUnless(inst.connected() != nil, whyNoStore),
		cmdwidget.WhyUnless(placed, whyNoPlace), cmdwidget.WhyUnless(!openBusy, whySending))
}

func (inst *App) renderLocationMenu() {
	p := inst.activePane()
	loc, placed := inst.locationOf(p)
	_, copyBusy := inst.gestures.busy()
	noCopy := cmdwidget.FirstWhy(cmdwidget.WhyUnless(inst.bus != nil, whyNoBus), cmdwidget.WhyUnless(placed, whyNoPlace), cmdwidget.WhyUnless(!copyBusy, whySending))
	if cmdwidget.Item(inst.ids.PrepareStr("open-play"), "Open in play").Tip(tipOpenPlay).Why(inst.whyNoOpenInPlay(p)).SendResp() {
		inst.openInPlay(inst.connected(), p)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("copy-path"), "Copy the SFTP path").Tip(tipCopySftp).Why(noCopy).SendResp() {
		inst.copyToClipboard("the SFTP path", inst.sftpPath(p))
	}
	if cmdwidget.Item(inst.ids.PrepareStr("copy-rclone"), "Copy the rclone mount command").Tip(tipCopyMount).Why(noCopy).SendResp() {
		inst.copyToClipboard("the rclone mount command", rcloneMountCommand(loc, p.followLatest))
	}
	c.Separator().Send()
	if cmdwidget.Item(inst.ids.PrepareStr("refresh"), "Refresh the mounts").
		Tip(tipRefresh).Why(cmdwidget.WhyUnless(inst.connected() != nil, whyNoStore)).SendResp() {
		inst.mounts.Invalidate()
	}
}

func (inst *App) renderViewMenu() {
	offline := cmdwidget.WhyUnless(inst.connected() != nil, whyNoStore)
	if cmdwidget.Check(inst.ids.PrepareStr("mounts"), "Mounts", !inst.mountsClosed).
		Tip("Show the list of mounts and snapshots, or give the files its room").Why(offline).SendResp() {
		inst.mountsClosed = !inst.mountsClosed
	}
	if cmdwidget.Check(inst.ids.PrepareStr("second"), "Second pane", inst.paneBOpen).
		Tip("Browse another snapshot or mount under the first").Why(offline).SendResp() {
		if inst.paneBOpen {
			inst.closePaneB()
		} else {
			inst.showTabGesture(dockTabBrowseB)
		}
	}
	if cmdwidget.Check(inst.ids.PrepareStr("sync"), "Browse both panes together", inst.syncBrowse).
		Tip(tipSync).Why(offline, cmdwidget.WhyUnless(inst.paneBOpen, whyOnePane)).SendResp() {
		if inst.syncBrowse = !inst.syncBrowse; inst.syncBrowse {
			inst.panes[paneIDB].st.SetDir(inst.panes[paneIDA].st.Dir())
		}
	}
	c.Separator().Send()
	p := inst.activePane()
	selector.RadioValue(inst.ids.PrepareStr("list"), &p.mode, fsbrowser.ModeList).
		Text("As a list").Tooltip("One folder at a time, with sizes and times").Send()
	selector.RadioValue(inst.ids.PrepareStr("outline"), &p.mode, fsbrowser.ModeOutline).
		Text("As an outline").Tooltip("The tree below the folder").Send()
	c.Separator().Send()
	if cmdwidget.Check(inst.ids.PrepareStr("hidden"), "Hidden files", p.showHidden).Tip("List names that start with a dot too").SendResp() {
		on := !p.showHidden
		inst.panes[paneIDA].showHidden, inst.panes[paneIDB].showHidden = on, on
	}
	c.Separator().Send()
	for _, id := range []uint64{dockTabDiff, dockTabFind, dockTabDu, dockTabProblems, dockTabPreview, dockTabInfo, dockTabHistory} {
		if cmdwidget.Item(inst.ids.PrepareStr("tab-"+tabSlug(id)), tabTitle(id)).Tip(tabTips[id]).Why(offline).SendResp() {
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
