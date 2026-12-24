package capinspector

import (
	"context"
	"fmt"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	centerlaunch "github.com/stergiotis/boxer/public/keelson/runtime/appcenter/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/lazypane"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// The window is a dock of two panes: the capabilities at the left, grouped by
// what they are for, and the selected one at the right, what it is and how it
// stands over a dock of its four tabs.

const (
	paneList uint64 = iota + 1
	panePage
	tabUses
	tabHow
	tabStorage
	tabWiring
)

const (
	// listShare is the part of the window the list takes when it opens: its
	// longest line at the narrowest window, 900 points.
	listShare = 0.31
	// listGap is the space between two lines of the list, small so that the
	// whole list stands in the window at the size it opens with.
	listGap float32 = 4
	// listRoomyWidth is the width from which a row has room for the longest
	// name, state and count beside each other.
	listRoomyWidth float32 = 280

	rowHeight float32 = 24
)

const (
	tipRequests = "Requests an app waited on, counted in this program since it started. A message sent without waiting for a reply is not counted."
	tipCenter   = "Open the app center on this app: what else it may do, what it did and what it keeps"
	whyNoApp    = "Select an app in the table."
	whyNoCenter = "This program has no app center."
)

func (inst *App) renderBody() {
	inst.uses.refresh(app.DefaultRegistry)
	for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
		root := dock.InitRoot(panePage)
		dock.Split(root, c.DockLeft, listShare, paneList)
		dock.HideTabBarWhenAlone(paneList)
		dock.HideTabBarWhenAlone(panePage)
		for range dock.Tab(paneList, "Capabilities") {
			inst.renderList()
		}
		for range dock.TabNoScroll(panePage, "Selected") {
			if spec, ok := Registry[inst.selectedCap]; ok {
				inst.renderPage(spec)
			} else {
				c.Label("Select a capability at the left.").Send()
			}
		}
	}
}

// standing is how a capability stands in this session: the state in words,
// its tone, and for a state to know about what follows from it.
func standing(spec CapSpec) (state string, tone badge.ToneE, note string) {
	b, ok := spec.backend()
	switch {
	case !ok:
		note = "Its service did not start in this session, so an app that asks for it gets no answer."
		if spec.Needs != "" {
			note += " " + spec.Needs
		}
		return "Not running", badge.ToneError, note
	case b.Lossy != "":
		return b.State, badge.ToneWarning, b.Lossy
	}
	return b.State, badge.ToneSuccess, ""
}

func inkOf(tone badge.ToneE) color.Color {
	if tone == badge.ToneError {
		return color.Hex(styletokens.ErrorDefault.AsHex())
	}
	return color.Hex(styletokens.WarningDefault.AsHex())
}

func (inst *App) renderList() {
	width, _, _ := c.CapturePaneSize(c.ProbeSeq(inst.schemaScopePrefix(), "list"))
	roomy := width >= listRoomyWidth
	c.UiSetItemSpacing(styletokens.GapItems(inst.density), listGap)
	for _, g := range groups() {
		sectionhead.New(g.Title).Send()
		for range c.VerticalCenteredJustified().KeepIter() {
			for _, id := range g.Caps {
				inst.renderListRow(Registry[id], roomy)
			}
		}
	}
}

// renderListRow is one capability: its name, its state where it does not run
// as it should, and how many apps can ask for it. roomy says that the list is
// wide enough for all three; in a narrower one a row with a state would take
// a second line, so there it leaves the count to the hover and the
// capability's page.
func (inst *App) renderListRow(spec CapSpec, roomy bool) {
	count := "every app"
	if spec.Everyone == "" {
		count = plural(countApps(inst.uses.of[spec.Id]), "app")
	}
	state, tone, note := standing(spec)
	atoms := c.Atoms().Text(spec.Display)
	name, tip, right := spec.Display+", "+count, spec.Purpose, count
	if note != "" {
		atoms = atoms.BeginRichTextColored(inkOf(tone), color.Transparent, icons.PhWarning+" "+lowerFirst(state)).Small().End()
		name = spec.Display + ", " + lowerFirst(state) + ", " + count
		if !roomy {
			tip += "\n\nCan be asked for by " + count + "."
			right = ""
		}
	}
	selected := spec.Id == inst.selectedCap
	if c.Button(inst.ids.PrepareStr("cap-"+spec.Id), atoms.Keep()).
		Selected(selected).FrameWhenInactive(false).ReserveFrame().Small().RightText(right).
		HoverText(tip).AccessibleName(name).SendResp().HasPrimaryClicked() && !selected {
		inst.selectCapGesture(spec.Id)
	}
}

func (inst *App) renderPage(spec CapSpec) {
	inst.renderHead(spec)
	for dock := range c.DockArea(inst.ids.PrepareStr("page-dock")) {
		dock.InitRoot(tabUses, tabHow, tabStorage, tabWiring)
		for range dock.TabNoScroll(tabUses, "Used by") {
			inst.renderUses(spec)
		}
		for range dock.Tab(tabHow, "How it works") {
			inst.renderHow(spec)
		}
		for range dock.TabNoScroll(tabStorage, "Storage") {
			if !inst.lazy(&inst.storagePane, "storage").Skip() {
				inst.renderStorage(spec)
			}
		}
		for range dock.TabNoScroll(tabWiring, "Wiring") {
			if !inst.lazy(&inst.wiringPane, "wiring").Skip() {
				inst.renderWiring(spec)
			}
		}
	}
}

// lazy is a tab's pane, made on first use: the key it is told apart by takes
// the window's own salt, which is on the id stack only while a frame runs.
func (inst *App) lazy(pane **lazypane.Pane, name string) *lazypane.Pane {
	if *pane == nil {
		*pane = lazypane.New("capinspector-"+name+"-"+inst.schemaScopePrefix(), name)
	}
	return *pane
}

func (inst *App) renderHead(spec CapSpec) {
	state, tone, note := standing(spec)
	for range c.Horizontal().KeepIter() {
		c.LabelAtoms(c.Atoms().BeginRichText(spec.Display).Heading().End().Keep()).Send()
		badge.New(inst.ids.PrepareStr("state"), state).Tone(tone).Variant(badge.VariantSoft).Size(badge.SizeSm).Send()
	}
	c.Label(spec.Purpose).Wrap().Send()
	if note != "" {
		c.LabelAtoms(c.Atoms().BeginRichTextColored(inkOf(tone), color.Transparent, icons.PhWarning+" "+note).End().Keep()).Wrap().Send()
	}
	c.AddSpace(styletokens.PaddingInner(inst.density))
}

// renderUses is the apps that can ask for the capability, each with its
// reason, and the way to an app's own page.
func (inst *App) renderUses(spec CapSpec) {
	inst.renderRequests(spec)
	if spec.Everyone != "" {
		c.Label(spec.Everyone).Wrap().Send()
		return
	}
	uses := inst.uses.of[spec.Id]
	if len(uses) == 0 {
		c.Label(usesText(uses)).Send()
		return
	}
	t := &inst.table
	t.bind(spec.Id, inst.uses.gen, uses)
	var picked *use
	if t.picked >= 0 && t.picked < int64(len(uses)) {
		picked = &uses[t.picked]
	}
	inst.renderUsesBar(uses, picked)
	inst.renderSectionProblems(anchorOpen)
	pane, _, ok := c.CapturePaneSize(c.ProbeSeq(inst.schemaScopePrefix(), "uses"))
	if !ok {
		c.RequestRepaint()
		return
	}
	reasonWidth, changed := t.layout(pane)
	cell := func(text, hover func(u *use) string) func(row int64) recordtable.Cell {
		return func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: text(&uses[row]), LeftAlign: true, Hover: hover(&uses[row])}
		}
	}
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: "uses", TableTag: "uses", Record: t.rec,
		Columns: []recordtable.Column{
			{Arrow: 0, Width: appWidth, NoFit: true, Hover: "The app that declares it", Cell: cell(
				func(u *use) string { return u.name }, func(u *use) string { return string(u.app) })},
			{Arrow: 1, Width: reasonWidth, NoFit: true, Hover: "What the app says it needs it for", Cell: cell(
				func(u *use) string { return u.why }, func(u *use) string { return u.reason + "\n" + u.subject })},
		},
		Widths: inst.widths, Sort: &t.sort, Order: t.sort.OrderFor(t.rec, t.rec.NumRows()),
		Selected: t.picked, HasSelection: t.picked >= 0, Refit: changed, WrapText: true,
		NoRowNumbers: true, State: &t.state,
	})
	t.sort.Apply(res)
	if res.Clicked >= 0 {
		t.picked = res.Clicked
	}
}

// renderUsesBar says how many apps the table holds, and has the one command
// on the selected one; the line under them says what is selected, or what to
// do, so that a selection does not move the table.
func (inst *App) renderUsesBar(uses []use, picked *use) {
	why := ""
	switch _, ok := app.LookupManifest(centerlaunch.AppId); {
	case !ok:
		why = whyNoCenter
	case picked == nil:
		why = whyNoApp
	}
	tip := why
	if why == "" {
		tip = tipCenter
	}
	for range c.Horizontal().KeepIter() {
		c.Label(usesText(uses) + ".").Send()
		for range c.EnabledUi(why == "").KeepIter() {
			if c.Button(inst.ids.PrepareStr("center"), c.Atoms().Text("Show in app center").Keep()).
				HoverText(tip).SendResp().HasPrimaryClicked() && picked != nil {
				inst.showInCenter(*picked)
			}
		}
	}
	line := c.Atoms().BeginRichText(why).Weak().End()
	if picked != nil {
		line = c.Atoms().Text(picked.name + " may use ").BeginRichText(picked.subject).Monospace().End()
	}
	c.LabelAtoms(line.Keep()).Wrap().Send()
}

const (
	sourceOpen = "open"
	anchorOpen = "open"
)

// showInCenter asks the host for an app center window on one app. The request
// waits for the host's answer, so it runs off the frame; what fails stands
// under the button until an open succeeds.
func (inst *App) showInCenter(u use) {
	cfg, err := buscodec.Encode(centerlaunch.AppCenterLaunch{AppId: string(u.app)})
	failed := problems.Problem{Code: "open_failed", Anchor: anchorOpen, Message: "The host did not open the app center on " + u.name + "."}
	if err != nil || inst.life == nil {
		inst.problems.Check(sourceOpen, err, failed)
		return
	}
	bus, board := inst.bus, inst.problems
	inst.life.Go(func(ctx context.Context) {
		_, err := windowopen.RequestOpen(ctx, bus, centerlaunch.AppId, centerlaunch.Kind, cfg)
		board.Check(sourceOpen, err, failed)
	})
}

// renderHow is the subjects and the code of the capability, and its text.
func (inst *App) renderHow(spec CapSpec) {
	field := func(name, value string) {
		if value != "" {
			c.LabelAtoms(c.Atoms().BeginRichText(name + " ").Weak().End().
				BeginRichText(value).Monospace().End().Keep()).Wrap().Send()
		}
	}
	field("Answers on", spec.SubjectFamily)
	field("Implemented by", spec.Backend)
	c.AddSpace(styletokens.PaddingInner(inst.density))
	if doc, ok := capDocs[spec.Id]; ok {
		for range c.IdScope(inst.ids.PrepareStr("doc-" + spec.Id)) {
			markdown.Render(markdown.Input{Ids: inst.ids, ScopeKey: "doc", Doc: doc})
		}
	}
}

func (inst *App) renderWiring(spec CapSpec) {
	c.Label("An app reaches a capability over the message bus; each card lists the implementations that ship. Click a card to select it.").Wrap().Send()
	inst.renderArchLegend()
	// The area is pinned to the pane's width: shrunk to its content it would
	// take the canvas's own width of the frame before, which then shrinks
	// from frame to frame.
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
		inst.renderGraph(spec)
	}
}

const (
	requestsW float32 = 180
	requestsH float32 = 18
)

// renderRequests is how much the capability is asked for: the requests since
// the program started, and the last minute as bars, one for two seconds.
// Nothing is drawn for one that is not reached by requests.
func (inst *App) renderRequests(spec CapSpec) {
	if spec.SubjectFamily == "" {
		return
	}
	snap := Tally.Snapshot(spec.Id)
	var most, sum uint64
	for _, v := range snap {
		most, sum = max(most, v), sum+v
	}
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		for range c.HoverText(tipRequests).KeepIter() {
			c.Label(requestsText(Tally.Count(spec.Id), sum)).Send()
		}
		if sum == 0 {
			return
		}
		// A quiet minute is not drawn as a full one.
		scale := requestsH / float32(max(most, 4))
		bar := requestsW / float32(len(snap))
		for i, v := range snap {
			if v > 0 {
				x := float32(i) * bar
				c.PaintRectFilled(x, requestsH-max(float32(v)*scale, 1.5), x+bar-1, requestsH, 0, color.Hex(styletokens.AccentDefault.AsHex())).Send()
			}
		}
		c.PaintLine(0, requestsH, requestsW, requestsH, color.Hex(styletokens.NeutralBorderDefault.AsHex()), 1).Send()
		c.PaintCanvas(inst.ids.PrepareStr("requests"), requestsW, requestsH).Send()
	}
}

func requestsText(all, minute uint64) string {
	switch {
	case all == 0:
		return "No request so far in this session."
	case minute == 0:
		return plural(int(all), "request") + " in this session, none in the last minute."
	}
	return fmt.Sprintf("%s in this session, %d in the last minute:", plural(int(all), "request"), minute)
}

// initWidths acquires the widths the person dragged the table's columns to.
func (inst *App) initWidths(ctx app.FrameContextI) {
	if inst.widthsInit {
		return
	}
	inst.widthsInit = true
	store := colwidth.StoreOf(ctx)
	if store == nil {
		return
	}
	res, err := colwidth.New(app.ContextOf(ctx), store, colwidth.Opts{
		AppId: ctx.AppId(), InstanceKey: ctx.InstanceKey(),
		MinPoints: float64(recordtable.DragMinWidth(inst.density)),
		MaxPoints: float64(recordtable.MaxColumnWidth),
	})
	if err != nil {
		log.Warn().Err(err).Msg("capinspector: column widths are not kept")
		return
	}
	if lErr := res.Load(); lErr != nil {
		log.Warn().Err(lErr).Msg("capinspector: the stored column widths could not be loaded")
	}
	inst.widths = res
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
