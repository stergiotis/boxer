package tally

import (
	"math"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The window is one dock with the status at its foot (ADR-0200, Updates of
// 2026-12-26). At the left the mounts. In the middle what is asked of a
// whole snapshot: its files, what changed, a search, where the space went,
// whether it is intact. At the right what is known about the one selected
// file, as tall as the window. The second pane stands under the first, while
// it is open; the commands are in the menus.

const (
	// mountsWidth and fileWidth are the points the left and the right column
	// need; the shares bound what they take of the window.
	mountsWidth    float32 = 192
	mountsShareMin float32 = 0.14
	mountsShareMax float32 = 0.27
	fileShare      float32 = 0.43
	// bodyFallbackWidth stands in until the window's width is measured.
	bodyFallbackWidth float32 = 1200
)

// tabTitle is a tab's title; the panes' are paneTitle's.
func tabTitle(id uint64) string {
	switch id {
	case dockTabMounts:
		return "Mounts"
	case dockTabResults:
		return "Results"
	case dockTabPreview:
		return "Preview"
	case dockTabInfo:
		return "Details"
	case dockTabHistory:
		return "History"
	case dockTabDiff:
		return "Compare"
	case dockTabFind:
		return "Search"
	case dockTabDu:
		return "Disk usage"
	case dockTabProblems:
		return "Integrity"
	}
	return ""
}

// paneTitle names a browse pane: by its letter and mount while there are two
// to tell apart.
func (inst *App) paneTitle(id paneIDE) string {
	if !inst.paneBOpen {
		return "Files"
	}
	p := &inst.panes[id]
	if p.mount == 0 {
		return id.String()
	}
	return id.String() + " · " + inst.mountLabel(p.mount)
}

// openPaneB puts the second pane on screen: at the place Compare holds
// against the first pane when the reader chose one, else beside the first at
// the same place.
func (inst *App) openPaneB() {
	if inst.paneBOpen {
		return
	}
	inst.paneBOpen = true
	a, b := &inst.panes[paneIDA], &inst.panes[paneIDB]
	if b.mount == 0 {
		b.mount, b.snap, b.followLatest = a.mount, a.snap, a.followLatest
		b.st.SetDir(a.st.Dir())
	}
	inst.otherChosen = true
}

// closePaneB takes the second pane off the screen. Its place stays what
// Compare holds against the first pane.
func (inst *App) closePaneB() {
	inst.paneBOpen, inst.syncBrowse = false, false
	inst.target = paneIDA
	if inst.focus == paneIDB {
		inst.focus = paneIDA
	}
	if inst.raisedTab == dockTabBrowseB {
		inst.raisedTab = 0
	}
}

func (inst *App) renderBody() {
	sc := inst.store()
	if sc != nil {
		inst.pollMounts(sc)
	}
	inst.followOther()
	inst.syncWorkingsetDirty()
	inst.panes[paneIDA].navigated, inst.panes[paneIDB].navigated = false, false
	for range c.PanelBottomInside(inst.ids.PrepareStr("tally-status")).Resizable(false).KeepIter() {
		inst.renderStatusRow()
	}
	for range c.PanelCentralInside().KeepIter() {
		w, _ := inst.paneSize("body")
		if w <= 0 {
			w = bodyFallbackWidth
		}
		if sc == nil {
			c.Label(inst.offlineLine()).Wrap().Send()
			continue
		}
		inst.renderDock(sc, w)
	}
	inst.applySyncBrowsing()
}

// renderDock lays the tabs out. A tab that opens and closes is in the layout
// always and passed to the dock only while open.
func (inst *App) renderDock(sc *storeConn, w float32) {
	for dock := range c.DockArea(inst.ids.PrepareStr("tally-dock")) {
		if dock.CloseRequested(dockTabMounts) {
			inst.mountsClosed = true
		}
		if dock.CloseRequested(dockTabBrowseB) {
			inst.closePaneB()
		}
		if inst.pendingDockActivate != 0 {
			dock.ActivateTab(inst.pendingDockActivate)
			inst.pendingDockActivate = 0
		}
		files := dock.InitRoot(dockTabBrowseA, dockTabResults, dockTabDiff, dockTabFind, dockTabDu, dockTabProblems)
		_ = dock.Split(files, c.DockLeft, min(max(mountsWidth/w, mountsShareMin), mountsShareMax), dockTabMounts)
		_ = dock.Split(files, c.DockRight, 1-fileShare, dockTabPreview, dockTabInfo, dockTabHistory)
		_ = dock.Split(files, c.DockBelow, 0.5, dockTabBrowseB)
		dock.Closable(dockTabMounts)
		dock.Closable(dockTabBrowseB)
		if !inst.mountsClosed {
			for range dock.Tab(dockTabMounts, tabTitle(dockTabMounts)) {
				inst.renderMounts()
			}
		}
		for range dock.Tab(dockTabBrowseA, inst.paneTitle(paneIDA)) {
			inst.renderPane(sc, paneIDA)
		}
		// The Results tab exists only while the window carries a query: the
		// window that was opened without one never asked for it.
		if inst.querySql != "" {
			for range dock.Tab(dockTabResults, tabTitle(dockTabResults)) {
				inst.renderResults(sc)
			}
		}
		if inst.paneBOpen {
			for range dock.Tab(dockTabBrowseB, inst.paneTitle(paneIDB)) {
				inst.renderPane(sc, paneIDB)
			}
		}
		lazy := func(id uint64, body func(*storeConn)) {
			for range dock.Tab(id, tabTitle(id)) {
				if inst.lazyBody(id, tabTitle(id)) {
					continue
				}
				body(sc)
			}
		}
		lazy(dockTabDiff, inst.renderCompare)
		lazy(dockTabFind, inst.renderFind)
		lazy(dockTabDu, inst.renderDu)
		lazy(dockTabProblems, inst.renderProblems)
		lazy(dockTabPreview, inst.renderPreview)
		lazy(dockTabInfo, inst.renderInfo)
		lazy(dockTabHistory, inst.renderHistory)
	}
}

// renderStatusRow is the window's instrument panel (keelson-app L7), one line
// at the foot: whether the store answers, and what is wrong or the last
// outcome.
func (inst *App) renderStatusRow() {
	for range c.Horizontal().KeepIter() {
		if inst.connLabel != "" {
			badge.New(inst.ids.PrepareStr("tb-conn"), inst.connLabel).Tone(inst.connTone).Send()
			c.AddSpace(styletokens.GapInline(inst.density))
		}
		r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: inst.problems.Snapshot(), State: &inst.problemsChip,
			Note: inst.status, NoteAt: inst.statusAt})
		if r.Dismiss != 0 {
			inst.problems.Dismiss(r.Dismiss)
		}
	}
}

// offlineLine is what the window says while there is no connection: the
// status row carries why.
func (inst *App) offlineLine() (s string) {
	if _, _, _, busy := inst.conn.Demand("connect", nil); busy {
		return "Connecting to the store…"
	}
	return "Not connected. The line at the foot of the window says why."
}

// paneSize is the room the tab named tag has, probed before anything is
// placed in it. The answer is a frame late and absent on the frame a tab
// comes back, so the last one is kept; both are 0 before the first.
func (inst *App) paneSize(tag string) (w, h float32) {
	seq := c.ProbeSeq("tally-tab", tag) ^ inst.ids.PrepareHighEntropy(panePaneProbeSalt).Derive()
	last := inst.sizes[tag]
	if pw, ph, ok := c.CapturePaneSize(seq); ok && pw > 0 && ph > 0 && !math.IsNaN(float64(pw)) && !math.IsNaN(float64(ph)) {
		last = [2]float32{pw, ph}
		inst.sizes[tag] = last
	}
	return last[0], last[1]
}

// showTabGesture is a tab chosen in the View menu.
func (inst *App) showTabGesture(id uint64) {
	gestureOr(inst, opShowTab, ShowTabArgs{Tab: tabSlug(id)}, func() { inst.raiseTab(id) })
}
