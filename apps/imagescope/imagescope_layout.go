package imagescope

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/imageview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The window is the image, with at most two rows above it — the tools, and
// what of the file is shown — the mark's statistics under it while there is
// a mark, and the status at the foot. How the samples are drawn, the
// regions, the operations and what is known about the image are tabs in a
// pane beside it, which can be closed (ADR-0373, Updates of 2026-12-23).

// sideTabE is a tab of the side pane.
type sideTabE uint8

const (
	sideDisplay sideTabE = iota
	sideRegions
	sideOperations
	sideDetails
	sideTabCount
)

func (inst sideTabE) String() string {
	switch inst {
	case sideRegions:
		return "Regions"
	case sideOperations:
		return "Operations"
	case sideDetails:
		return "Details"
	}
	return "Display"
}

// The dock's tab ids: a side tab is sideTabBase plus its sideTabE.
const (
	imageTabId  uint64 = 0x100
	sideTabBase uint64 = 0x200
)

const (
	// sideWidth is the points the side pane's strip and forms need;
	// sideShareMin and sideShareMax bound the share of the window it takes.
	sideWidth    = 372.0
	sideShareMin = 0.2
	sideShareMax = 0.42
	// bodyFallbackWidth stands in until the window's width is measured.
	bodyFallbackWidth = 1400
	// statusNoteRunes bounds a caveat said in the status row, and
	// statusImageRunes the image's name when an outcome follows it; Details
	// has both whole.
	statusNoteRunes  = 44
	statusImageRunes = 40
)

// sideLayout is whether the person closed the side pane, and the tab to
// bring to the front at the next frame.
type sideLayout struct {
	closed  bool
	raise   sideTabE
	raising bool
}

// show opens the side pane on a tab.
func (inst *sideLayout) show(t sideTabE) {
	inst.closed, inst.raise, inst.raising = false, t, true
}

// front brings a side tab to the front unless the person closed the pane.
func (inst *sideLayout) front(t sideTabE) {
	if !inst.closed {
		inst.show(t)
	}
}

// outcomeNote is the last outcome the status row says: of several sources,
// the one that changed last.
type outcomeNote struct {
	seen [3]string
	from int
	text string
	at   time.Time
}

// step takes the sources' notes as they stand. A source that says something
// new is the note; one that falls silent takes its own note with it.
func (inst *outcomeNote) step(now time.Time, notes [3]string) {
	for i, s := range notes {
		if s == inst.seen[i] {
			continue
		}
		inst.seen[i] = s
		switch {
		case s != "":
			inst.text, inst.from, inst.at = s, i, now
		case inst.from == i:
			inst.text = ""
		}
	}
}

func (inst *App) renderBody() {
	for range c.PanelBottomInside(inst.ids.PrepareStr("status")).Resizable(false).KeepIter() {
		inst.renderStatusRow()
	}
	if inst.pic != nil {
		for range c.PanelTopInside(inst.ids.PrepareStr("controls")).Resizable(false).KeepIter() {
			inst.renderToolRow()
			inst.renderShownRow()
		}
		if inst.measurePaneNeeded() {
			for range c.PanelBottomInside(inst.ids.PrepareStr("measure")).Resizable(false).KeepIter() {
				inst.renderMeasurePane()
			}
		}
	}
	for range c.PanelCentralInside().KeepIter() {
		w, _, ok := c.CapturePaneSize(c.ProbeSeq("imagescope-"+strconv.FormatUint(inst.instance, 10), "body"))
		if !ok || w <= 0 {
			w = bodyFallbackWidth
		}
		if inst.pic == nil {
			inst.renderEmpty()
			continue
		}
		inst.renderDock(w)
	}
}

// renderDock is the image and the side tabs beside it. The image has no tab
// strip of its own while it is alone in its place.
func (inst *App) renderDock(w float32) {
	l := &inst.layout
	for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
		side := make([]uint64, 0, sideTabCount)
		for t := range sideTabCount {
			side = append(side, sideTabBase+uint64(t))
		}
		root := dock.InitRoot(imageTabId)
		share := min(max(sideWidth/w, sideShareMin), sideShareMax)
		dock.Split(root, c.DockRight, 1-share, side...)
		dock.HideTabBarWhenAlone(imageTabId)
		if l.raising {
			dock.ActivateTab(sideTabBase + uint64(l.raise))
			l.raising = false
		}
		for range dock.TabNoScroll(imageTabId, "Image") {
			inst.renderViewer(func() imageview.Events { return inst.viewer.RenderFill(640, 480) })
		}
		for t := range sideTabCount {
			if l.closed {
				break
			}
			for range dock.Tab(sideTabBase+uint64(t), inst.sideTitle(t)) {
				for range c.IdScope(inst.ids.PrepareStr(t.String())) {
					inst.renderSide(t)
				}
			}
		}
	}
}

// sideTitle is a side tab's title: the regions' says how many there are.
func (inst *App) sideTitle(t sideTabE) string {
	if t == sideRegions && len(inst.regs) > 0 {
		return t.String() + " (" + strconv.Itoa(len(inst.regs)) + ")"
	}
	return t.String()
}

func (inst *App) renderSide(t sideTabE) {
	switch t {
	case sideRegions:
		inst.renderRegionsPane()
	case sideOperations:
		inst.renderOperationsPane()
	case sideDetails:
		inst.renderDetailsPane()
	default:
		inst.renderDisplayPane()
	}
}

// renderViewer draws the image with the regions over it and applies what
// the person did on it.
func (inst *App) renderViewer(render func() imageview.Events) {
	inst.prepareViewer()
	inst.handleViewerEvents(render())
	if inst.gestureUnderWay() {
		c.RequestRepaint()
	}
}

// renderStatusRow is the window's instrument panel (keelson-app L7), one
// line at the foot: the phase, what runs with its cancel, the caveats on the
// samples, the image, and what is wrong or the last outcome.
func (inst *App) renderStatusRow() {
	_, sent, _ := inst.handoverState()
	kept := inst.selectNote
	if inst.selBusy {
		kept = ""
	}
	opened := inst.openNote
	if inst.open.Running() {
		// Its row says so in the note's place.
		opened = ""
	}
	inst.note.step(time.Now(), [3]string{opened, kept, sent})
	board := inst.problems.Snapshot()
	for range c.Horizontal().KeepIter() {
		if inst.phaseChip != nil {
			inst.renderPhase()
		} else {
			c.Label(inst.observePhase().String()).Send()
		}
		bgjobrow.Render(bgjobrow.Input{Ids: inst.ids, ScopeKey: "open-row", Job: &inst.open, Note: "opening…", Cancel: true, Inline: true})
		if inst.selBusy {
			bgjobrow.Render(bgjobrow.Input{Ids: inst.ids, ScopeKey: "select-row", Job: &inst.selectJob, Note: "taking the selection…", Cancel: true, Inline: true})
		}
		// The viewer's own work, as rows of the same kind (W4). A cancelled
		// level build leaves the view reducing the tiles it needs one by one.
		bgjobrow.Render(bgjobrow.Input{Ids: inst.ids, ScopeKey: "levels-row", Job: inst.viewer.LevelJob(), Note: "building levels…", Cancel: true, Inline: true})
		bgjobrow.Render(bgjobrow.Input{Ids: inst.ids, ScopeKey: "histogram-row", Job: inst.viewer.HistogramJob(), Note: "counting the histogram…", Inline: true})
		inst.renderCaveatChip()
		// What takes the rest of the line is cut to it, so it comes last.
		image := inst.imageLine()
		if board.Empty() && inst.note.text == "" {
			for range c.HoverText(tipStatusImage).KeepIter() {
				c.Label(image).Truncate().Send()
			}
			continue
		}
		if inst.pic != nil {
			// The outcome is what is new: of the image the name stays.
			name, _, _ := strings.Cut(image, " · ")
			metric(appops.CutText(name, statusImageRunes), tipStatusImage)
		}
		inst.applyProblemResult(problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems",
			Problems: board, State: &inst.problemsChip, Note: inst.note.text, NoteAt: inst.note.at}))
	}
}

const (
	tipStatusImage = "The image shown: its name, size, colour model and sample kind and, of a stack, the selection. Details has the rest."
	tipCaveat      = "Click for every statement about the samples."
)

// renderCaveatChip counts what to know about the samples before a number is
// read off them (F3); Details has the sentences.
func (inst *App) renderCaveatChip() {
	notes := inst.caveats()
	if len(notes) == 0 {
		return
	}
	text := counted(len(notes), "caveat on the samples", "caveats on the samples")
	if head, _, _ := strings.Cut(notes[0], ":"); len(notes) == 1 && utf8.RuneCountInString(head) <= statusNoteRunes {
		// The sentence's own head says which it is.
		text = sentenceCase(head)
	}
	tip := ""
	for _, n := range notes {
		tip += n + "\n"
	}
	if badge.New(inst.ids.PrepareStr("caveats"), text).Tone(badge.ToneWarning).Variant(badge.VariantSoft).Tooltip(tip + tipCaveat).
		SendResp().HasPrimaryClicked() {
		inst.layout.show(sideDetails)
	}
}

// caveats are the store's notes in the warning tone and what its placement
// declares and is not applied.
func (inst *App) caveats() (notes []string) {
	if inst.pic == nil {
		return
	}
	for _, n := range storeNotes(inst.pic) {
		if noteTone(inst.pic, n) == badge.ToneWarning {
			notes = append(notes, n)
		}
	}
	for _, u := range inst.pic.Placement().Unapplied {
		notes = append(notes, "declared and not applied: "+u)
	}
	return
}
