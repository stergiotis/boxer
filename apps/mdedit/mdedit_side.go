package mdedit

import (
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/dockfront"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/mdoutline"
)

// The window's body is a dock (ADR-0437 §SD7): the text, in Split the preview
// beside it, and the outline and the files as tabs the person opens, drags
// and closes. The text's tab is always there and shows whatever the mode
// edits or reads, so a change of mode moves nothing else.

// The tabs of the window's dock.
const (
	tabText uint64 = iota + 1
	tabPreview
	tabOutline
	tabFiles
	tabEnd
)

// What the text keeps beside the preview, and the two of them beside a side
// view, until the person drags the divider.
const (
	dockPreviewShare = float32(0.5)
	dockSideShare    = float32(0.7)
)

// sideViews are the views beside the text, in the order their tabs stand.
var sideViews = []struct {
	tab             uint64
	key, title, tip string
}{
	{tabOutline, "outline", "Outline", tipOutline},
	{tabFiles, "files", "Files", tipFiles},
}

// sideOpen is where the open flag of one of [sideViews] is.
func (inst *App) sideOpen(tab uint64) *bool {
	if tab == tabFiles {
		return &inst.showFiles
	}
	return &inst.showOutline
}

// renderDock is everything between the bar and the status row.
func (inst *App) renderDock() {
	inst.keepShares()
	marks := inst.dockMarks()
	for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
		// Declared whole, open or not, so that a view that opens has a place
		// to go to (ADR-0404 §SD8).
		root := dock.InitRoot(tabText)
		_ = dock.Split(root, c.DockRight, shareOr(inst.sideShare, dockSideShare), tabOutline, tabFiles)
		_ = dock.Split(root, c.DockRight, shareOr(inst.previewShare, dockPreviewShare), tabPreview)
		dock.HideTabBarWhenAlone(tabText)
		dock.HideTabBarWhenAlone(tabPreview)
		// Every body scrolls itself. The side views come before the text:
		// what a click in them asks of it is then done in the same frame.
		for _, v := range sideViews {
			open := inst.sideOpen(v.tab)
			if *open && dock.CloseRequested(v.tab) {
				*open = false
			}
			if !*open {
				continue
			}
			title := v.title
			if v.tab == tabOutline {
				title = outlineSummary(inst.headings())
			}
			dock.Closable(v.tab)
			for range dock.TabNoScroll(v.tab, title) {
				marks.Mark(v.tab)
				if v.tab == tabFiles {
					inst.renderFilesTab()
				} else {
					inst.renderOutlineTab()
				}
			}
		}
		for range dock.TabNoScroll(tabText, "Text") {
			marks.Mark(tabText)
			switch inst.viewMode {
			case viewBlocks:
				inst.renderBlocks()
			case viewRead:
				inst.renderPreviewPane()
			default:
				inst.renderSource()
			}
		}
		if inst.viewMode == viewSplit {
			for range dock.TabNoScroll(tabPreview, "Preview") {
				marks.Mark(tabPreview)
				inst.renderPreviewPane()
			}
		}
	}
}

// dockMarks are the probes that say where each tab's body was drawn.
func (inst *App) dockMarks() dockfront.Probes {
	return dockfront.Probes{Scope: "mdedit-" + strconv.FormatUint(inst.paneProbeSeq("dock"), 16)}
}

// keepShares remembers where the person dragged the dividers. The dock drops
// a divider with the tab beside it and makes it again as declared, so what is
// declared is the share last seen.
func (inst *App) keepShares() {
	marks := inst.dockMarks()
	var at [tabEnd]c.UiRectValue
	for t := tabText; t < tabEnd; t++ {
		at[t], _ = c.CurrentApplicationState.StateManager.GetUiRect(marks.Seq(t))
	}
	text, right := at[tabText], at[tabText]
	if share, ok := dividerShare(text, text, at[tabPreview]); ok {
		inst.previewShare = keepShare(inst.previewShare, dockPreviewShare, share)
		right = at[tabPreview]
	}
	for _, v := range sideViews {
		if share, ok := dividerShare(text, right, at[v.tab]); ok {
			inst.sideShare = keepShare(inst.sideShare, dockSideShare, share)
		}
	}
}

// dividerShare is what the panes from left to right keep of the width they
// have together with next, which stands right beside them at their height; not
// ok for any other arrangement.
func dividerShare(left, right, next c.UiRectValue) (share float32, ok bool) {
	// Two margins and a divider between them, or a tab strip above one alone.
	const near = 40
	if left.MaxX <= left.MinX || next.MaxX <= next.MinX ||
		next.MinX < right.MaxX || next.MinX > right.MaxX+near ||
		max(left.MinY-next.MinY, next.MinY-left.MinY) > near {
		return
	}
	// The rects are the bodies'; the panes reach a margin further, half of
	// what is between two of them.
	margin := (next.MinX - right.MaxX) / 2
	return (right.MaxX + margin - left.MinX + margin) / (next.MaxX - left.MinX + 2*margin), true
}

// keepShare takes a share that differs from the one in use by more than a
// rounding, so closing and opening does not creep.
func keepShare(now, declared, seen float32) float32 {
	if d := seen - shareOr(now, declared); d > -0.002 && d < 0.002 {
		return now
	}
	return seen
}

func shareOr(share, declared float32) float32 {
	if share <= 0 {
		return declared
	}
	return share
}

// renderPreviewPane is the preview in its scroll area. It scrolls sideways
// too: a wide table or a long fenced line does not wrap.
func (inst *App) renderPreviewPane() {
	if w, _, ok := c.CapturePaneSize(inst.paneProbeSeq("preview-pane")); ok && w > 0 {
		inst.previewPaneW = w
	}
	for range c.ScrollArea().Hscroll(true).Vscroll(true).AutoShrink(false, false).KeepIter() {
		inst.renderPreview()
	}
}

func (inst *App) renderOutlineTab() {
	if mdoutline.Count(inst.headings()) == 0 {
		renderEmptyState(icons.PhListBullets, "No headings yet",
			"A line starting with # is a heading; the outline lists them, nested by level.")
		return
	}
	inst.renderOutline()
}

func (inst *App) renderFilesTab() {
	if w, _, ok := c.CapturePaneSize(inst.paneProbeSeq("files-pane")); ok && w > 0 {
		inst.filesPaneW = w
	}
	inst.renderFiles()
}

// filesInnerWidth is the width the files view has: the measurement once it
// lands, the share the view opens with before.
func (inst *App) filesInnerWidth() float32 {
	if inst.filesPaneW > 0 {
		return inst.filesPaneW
	}
	winW := inst.winW
	if winW <= 0 {
		winW = windowFallbackWidthPx
	}
	return winW*(1-dockSideShare) - 2*styletokens.PaddingOuter(styletokens.ActiveDensity())
}

// renderEmptyState is what a view shows when it has nothing to show: what is
// missing, and how to get it.
func renderEmptyState(icon, title, hint string) {
	d := styletokens.ActiveDensity()
	c.AddSpace(styletokens.PaddingOuter(d))
	c.LabelAtoms(c.Atoms().BeginRichText(icon).Heading().Weak().End().Keep()).Send()
	c.LabelAtoms(c.Atoms().BeginRichText(title).Strong().End().Keep()).Send()
	if hint != "" {
		c.LabelAtoms(c.Atoms().BeginRichText(hint).Small().Weak().End().Keep()).Send()
	}
	c.AddSpace(styletokens.PaddingInner(d))
}
