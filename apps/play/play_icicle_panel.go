package play

import (
	"fmt"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/icicle"
	icicleview "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/icicle/view"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// play_icicle_panel.go is the Icicle dock tab: the active result drawn as an
// icicle plot or a flamegraph over the icicle widget (ADR-0160), whose §SD8
// deferred "a generic `play` panel over a stack/value column convention" as one
// of the two obvious next slices. This is that slice.
//
// The column contract it accepts — folded `stack`+`value`, or `id`/`parent`/
// `value` — is no longer this panel's own: it moved to play_hierarchy.go when
// the Treemap tab became its second reader (ADR-0166 §SD1). What stays here is
// the icicle reading of it: the value axis, the depth rows, and the status line
// that names the mode a result took rather than leaving it to be inferred from
// the picture.
//
// SELECTION IS LOCAL, though the panel binds the active result (chMain) as
// Table and World do and could therefore publish the row cursor. It does not:
// in folded mode a frame is a path PREFIX, so an interior frame spans many rows
// and a leaf frame is one row only when the stacks happen to be unique — a
// cursor derived from a frame would point at an arbitrary member of its
// subtree. A clicked frame publishes its label as `selection_key` instead, a
// value rather than a cursor, which is also what a follow-up query wants:
// `WHERE has(stack, {selection_key:String})`. A nodes-form result publishes
// the frame's `id`, which is what such a query joins on (hierTree.KeyOf).

// icicleIDSalt namespaces the panel's pane probe — distinct from the other
// panels' salts; the per-instance idSeed (nextVizSeed) keeps two live PlayApps
// apart.
const icicleIDSalt uint64 = 0x5a11c0de17f10006

// iciclePaneFill is the plot's box — the shared pane rule (play_pane_box.go).
// The floor is a readability one and sits well above implot.MinBoxHeight, which
// is what the value axis needs before it clips its own tick labels;
// TestIciclePlotFloorClearsTheClipFloor holds the two in that order.
var iciclePaneFill = paneFill{
	slack: 12, minW: 360, maxW: 1600, minH: 260,
	fallbackW: 760, fallbackH: 460,
}

// iciclePruneE is the layout-time pruning control, mapped onto
// icicle.Options.MinFraction. Pruning is resolution-independent and
// reproducible, deliberately distinct from the view's sub-pixel culling
// (ADR-0160 §SD7): culling only skips what is currently invisible, where a
// pruned subtree is gone from the layout and counted in the Report, so the
// status line can say how much of the total is missing.
type iciclePruneE uint8

const (
	iciclePruneOff iciclePruneE = iota
	iciclePruneTenth
	iciclePrunePercent
)

func (p iciclePruneE) fraction() float64 {
	switch p {
	case iciclePruneTenth:
		return 0.001
	case iciclePrunePercent:
		return 0.01
	}
	return 0
}

// icicleClaim and icicleStats are this pane's names for the shared hierarchy
// contract (play_hierarchy.go). The contract is the same one the Treemap tab
// resolves; only the reading of it differs.
type (
	icicleClaim = hierClaim
	icicleStats = hierStats
)

// icicleMaxDepth is the shared path cap, named here because the status line
// quotes it.
const icicleMaxDepth = hierMaxDepth

// resolveIcicleColumns resolves the shared contract in this pane's vocabulary.
func resolveIcicleColumns(schema *arrow.Schema) (cl icicleClaim, reason string) {
	return resolveHierarchy(schema, &icicleFormat)
}

// buildIcicleTree builds the shared flat tree and presents it as the widget's
// own type. The three columns are the same slices — icicle.Tree IS the shared
// shape minus the colour channel, which this form has no room for: its fill
// already encodes the frame name or the depth (ADR-0160 §SD6).
func buildIcicleTree(rec arrow.RecordBatch, cl icicleClaim) (t icicle.Tree, st icicleStats) {
	t, _, st = buildIcicleTreeKeyed(rec, cl)
	return
}

// buildIcicleTreeKeyed is buildIcicleTree with each node's key beside it
// (hierTree.KeyOf), which the widget's tree has no field for and a pin
// publishes.
func buildIcicleTreeKeyed(rec arrow.RecordBatch, cl icicleClaim) (t icicle.Tree, keys []string, st icicleStats) {
	h, st := buildHierarchy(rec, cl)
	return icicle.Tree{Labels: h.Labels, Parents: h.Parents, Self: h.Self}, h.Keys, st
}

// icicleTreeOpts is the layout half of the driver's controls.
func icicleTreeOpts(orient icicle.OrientationE, order icicle.OrderE, prune iciclePruneE, unit string) icicle.Options {
	return icicle.Options{
		Orientation: orient,
		Order:       order,
		MinFraction: prune.fraction(),
		Unit:        unit,
	}
}

// icicleLayoutKey is the layout cache key: the tree generation plus every
// control that changes GEOMETRY. Colour and label switches are draw-time only
// and deliberately absent, so recolouring never re-lays-out.
//
// A generation counter rather than a fingerprint of the tree: hashing twenty
// thousand nodes every frame to discover they did not change is the cost the
// cache exists to avoid.
type icicleLayoutKey struct {
	gen    uint64
	orient icicle.OrientationE
	order  icicle.OrderE
	prune  iciclePruneE
}

// IcicleDriver owns the Icicle tab state: the built tree and its cache, the
// laid-out geometry and its cache, the draw options, and the locally-pinned
// selection.
type IcicleDriver struct {
	ids    *c.WidgetIdStack
	idSeed uint64

	// paneW / paneH are the last box the pane probe reported. Held across
	// frames rather than read fresh: the probe answers nothing on the first
	// frame and again on the frame a hidden tab comes back (a seq that did not
	// capture is absent from the drain), and resizing the plot to a fallback on
	// those frames would flash.
	paneW, paneH float32

	// renderer holds the frame and label batch buffers across frames — one per
	// pane, per ADR-0160; the free functions allocate a throwaway per call.
	renderer icicleview.Renderer

	orient     icicle.OrientationE
	order      icicle.OrderE
	colorBy    icicleview.ColorModeE
	prune      iciclePruneE
	hideLabels bool
	static     bool

	// Tree cache: the result identity (the executed timestamp, the same
	// freshness token the pager, World and Kanban use) plus the schema the
	// claim was resolved from. Interning a big result is per-node work and has
	// no business running every frame.
	tree icicle.Tree
	// keys is each node's key beside tree (hierTree.KeyOf); empty for a
	// folded result, whose key is the label.
	keys []string
	// carryPin is the pinned frame's path across a new tree, and carryKey what
	// it published; the next layout resolves the path (syncLayout), and
	// render publishes the outcome when it differs.
	carryPin    []string
	carryKey    string
	forExecuted time.Time
	forSchema   *arrow.Schema
	treeGen     uint64

	layout    *icicle.Layout
	layoutKey icicleLayoutKey
	layoutErr error
	// resetView is raised for exactly one frame whenever the layout is
	// recomputed, and by the "Whole tree" button. implot retains a plot's ranges per plot id and applies the
	// initial limits CondOnce, so a new tree — or the same tree pruned, or
	// flipped — would otherwise be viewed through the previous one's value
	// window (ADR-0160 §SD3).
	resetView bool

	// selected is the click-pinned frame; hover carries last frame's pointer
	// hit, since the readout line is drawn above the plot that produces it.
	// Both are LOCAL — see the file comment on why no cursor is published.
	selected icicleview.Hit
	hover    icicleview.Hit
	// onSelect routes a frame click through select_icicle_frame (ADR-0270
	// §SD6); nil pins directly.
	onSelect func(SelectIcicleFrameArgs)

	stats icicleStats

	// pendingExecuted is stashed by renderIcicleTab before dispatch — the
	// PanelI Render signature carries no result metadata (the World pane's
	// noteExecuted handoff).
	pendingExecuted time.Time

	// valueGloss is how the `value` column is written, set before dispatch as
	// the timestamp is; glossRes is the cache it is resolved through.
	valueGloss amountGloss
	glossRes   glossResolution
}

// NewIcicleDriver builds the driver. It takes no client: unlike Sankey and
// Network the panel reads the ACTIVE RESULT, so it has no lane of its own.
func NewIcicleDriver(ids *c.WidgetIdStack) (inst *IcicleDriver) {
	return &IcicleDriver{ids: ids, idSeed: nextVizSeed()}
}

// noteExecuted hands the driver the active result's freshness token before
// dispatch; the tree cache keys on it.
// valueText writes an amount of the value column. A gloss goes before the
// result's `unit`: it says what the number is, and that only what to put after
// it.
func (inst *IcicleDriver) valueText(v float64) string {
	return amountText(inst.valueGloss.format, v, inst.stats.unit)
}

func (inst *IcicleDriver) noteExecuted(t time.Time) { inst.pendingExecuted = t }

// iciclePanel is the PanelI face. Acceptance is schema-only and cheap — it runs
// every frame — because both contracts are questions about column names and
// one column's type, which the schema answers on its own.
type iciclePanel struct {
	driver *IcicleDriver
}

func (inst iciclePanel) ID() PanelID { return "icicle" }

func (inst iciclePanel) Channels() []ChannelSpec {
	return []ChannelSpec{{ID: chMain, Required: true, Label: "frames"}}
}

func (inst iciclePanel) AcceptForChannel(ch ChannelID, schema *arrow.Schema, sig SignalEnvI) (claim ChannelClaim, reason string) {
	if schema == nil {
		reason = "Run a query with a `stack` array and a `value` (or `id`/`parent`/`value`) to see a flame view."
		return
	}
	cl, r := resolveIcicleColumns(schema)
	if r != "" {
		reason = r
		return
	}
	claim = cl
	return
}

func (inst iciclePanel) Render(filled map[ChannelID]ChannelResult, emit SignalEmitterI) {
	main, ok := filled[chMain]
	if !ok {
		return
	}
	cl, isClaim := main.Claim.(icicleClaim)
	if !isClaim {
		return
	}
	inst.driver.render(main.Rec, main.Rec.Schema(), cl, emit)
}

// render builds the tree (cached on the result identity), lays it out (cached
// on the tree generation and the geometry controls), draws it, and tracks the
// pinned frame.
func (inst *IcicleDriver) render(rec arrow.RecordBatch, schema *arrow.Schema, cl icicleClaim, emit SignalEmitterI) {
	inst.syncTree(rec, schema, cl, emit)
	inst.renderControls()

	if inst.tree.Len() == 0 {
		// Drop the cached layout with the tree that produced it. Kept, it would
		// go on reporting the previous result's total beside a pane that is now
		// empty — the one lie a status line must not tell.
		inst.layout, inst.layoutKey, inst.layoutErr = nil, icicleLayoutKey{}, nil
		inst.settleCarriedPin(emit)
		c.Label(inst.statusLine()).Send()
		for rt := range c.RichTextLabel("No frames: every row was missing a path and an id, or carried a value " +
			"that is not a finite, non-negative number.") {
			rt.Small().Weak()
		}
		return
	}

	if inst.carryPin != nil {
		inst.syncLayout()
		inst.settleCarriedPin(emit)
	} else if inst.syncLayout() && emit != nil {
		emit.Emit(signalSelectionKey, "")
	}
	if inst.layout == nil {
		c.Label(inst.statusLine()).Send()
		msg := "the rows cannot be laid out as a hierarchy"
		if inst.layoutErr != nil {
			msg += ": " + icicleReason(inst.layoutErr)
		}
		for rt := range c.RichTextLabel(msg) {
			rt.Small().Weak()
		}
		return
	}

	// The readouts go ABOVE the plot. Both are one frame behind — a register
	// read always is — so nothing is lost by drawing them before the frame's own
	// Show, and it puts the total, the warnings and the hover readout where a
	// pane too short for the plot cannot push them out of sight (the note
	// ADR-0159's play Update left for the next consumer).
	//
	// The gesture hint rides on the readout's hover rather than taking a line,
	// which keeps the plot the LAST widget in the body: the probe below reports
	// the room left for the next widget, so anything drawn underneath would be
	// pushed past the fold and hold a scrollbar open — which narrows the pane,
	// which resizes the plot.
	if inst.static {
		renderPictureNote(inst.statusNotes())
	} else {
		renderAreaReadout(inst.pointerLine(inst.hover), "Hover a frame for its value and shares. Click it to fit it to the width and pin it, "+
			"click it again to see the whole tree. Drag scrolls the depth. Over the plot the wheel zooms, "+
			"elsewhere it scrolls the pane.")
	}

	// Fill the pane. The height used to be a fixed 0.31 of the width, measured
	// off a tour capture of one leaf, because the pane's own height was
	// unreadable here: the one register carrying it, CaptureAvailableSize, is a
	// single slot the frame's last capture wins, so a second writer corrupts
	// both. captureUiAvailableRect retired that — it reports the free rect into
	// the same seq-keyed r21 slot this probe already uses, so the leaf says how
	// tall it is and a taller one buys what this form spends height on: more
	// depth rows above the fold, since the axis holds them at RowPx and scrolls
	// the rest.
	if !inst.static {
		c.Separator().Horizontal().Send()
	}
	if availW, availH, ok := c.CapturePaneSize(icicleIDSalt ^ inst.idSeed ^ 0x1); ok {
		inst.paneW, inst.paneH = availW, availH
	}
	w, h := iciclePaneFill.box(inst.paneW, inst.paneH)

	reset := inst.resetView
	inst.resetView = false
	// Opts.Hover is deliberately not set: Show overwrites it with what its own
	// Probe returned before drawing, so anything passed here is dead. The
	// driver's copy exists for the readout line above, which is drawn before
	// this call and so reads last frame's.
	axisName := inst.stats.unit
	notation := inst.valueGloss.notation()
	if inst.valueGloss.format != nil {
		// The ticks carry the unit where the gloss has a way of writing them.
		axisName = ""
		if notation == nil {
			axisName = hierValueCol
		}
	}
	hover, click, clicked := inst.renderer.Show(inst.ids, "##playicicle", w, h, inst.layout, icicleview.Opts{
		Color:      inst.colorBy,
		Selected:   inst.selected,
		HideLabels: inst.hideLabels,
		XLabel:     axisName,
		ResetView:  reset,

		FormatValue:   inst.valueText,
		ValueNotation: notation,
	})
	inst.hover = hover
	// Any click updates the pin, including one that landed on no frame — that is
	// what clears it. Clicking the pinned frame again also clears it, so the
	// gesture is its own undo. The published key follows the pin, and an empty
	// one is the honest "nothing focused" value a query reading
	// `{selection_key:String}` sees before anything is clicked.
	if clicked {
		in := SelectIcicleFrameArgs{Clear: true}
		if click != inst.selected && !click.None() {
			// The number pins the frame clicked even when a sibling's label
			// agrees with it; the path is checked against it (review finding).
			frame := int32(click.Node)
			in = SelectIcicleFrameArgs{Path: icicleFrameLabels(inst.layout, int(click.Node)), Frame: &frame}
		}
		inst.requestSelect(in, emit)
	}
}

// syncLayout lays the tree out again when the tree or a control that
// changes geometry moved. A pin indexes the layout, so a new layout keeps
// the pinned frame by its path, and drops the pin when the path is gone
// (pruned away); dropped reports that, so the caller publishes the empty
// selection_key.
func (inst *IcicleDriver) syncLayout() (dropped bool) {
	key := icicleLayoutKey{gen: inst.treeGen, orient: inst.orient, order: inst.order, prune: inst.prune}
	if key == inst.layoutKey {
		return
	}
	var pinned []string
	if !inst.selected.None() && inst.layoutKey.gen == key.gen {
		pinned = icicleFrameLabels(inst.layout, int(inst.selected.Node))
	} else if inst.carryPin != nil {
		// A new tree: the path syncTree carried, which settleCarriedPin
		// publishes the outcome of.
		pinned = inst.carryPin
	}
	inst.layoutKey = key
	inst.layout, inst.layoutErr = icicle.Compute(inst.tree,
		icicleTreeOpts(inst.orient, inst.order, inst.prune, inst.stats.unit))
	// One frame of CondAlways limits, on the frame the geometry changed.
	inst.resetView = true
	inst.hover = icicleview.Hit{}
	inst.selected = icicleview.Hit{}
	if i, ok := icicleFrameByPath(inst.layout, pinned); ok {
		inst.selected = icicleview.NodeHit(i)
	}
	dropped = pinned != nil && inst.selected.None()
	return
}

// requestSelect is a frame click: through select_icicle_frame when play's
// launcher routes it, directly through the pane's emitter otherwise.
func (inst *IcicleDriver) requestSelect(in SelectIcicleFrameArgs, emit SignalEmitterI) {
	if inst.onSelect != nil {
		inst.onSelect(in)
		return
	}
	hit, err := inst.pinFor(in)
	if err != nil {
		return
	}
	inst.selected = hit
	if emit != nil {
		emit.Emit(signalSelectionKey, inst.selectedKey())
	}
}

// syncTree rebuilds the tree when the result is new. The pin's index would
// still resolve, and to a different frame, so the pin travels by its path
// instead (carryPin) and the next layout puts it back where the path still
// leads — the commonest new result is the one the pin caused, a Live query
// reading selection_key re-running on the click. Where the path leads nowhere
// the pin is dropped and the drop published as an empty selection_key, so a
// Live query filtering on it does not keep a key the pane no longer pins.
func (inst *IcicleDriver) syncTree(rec arrow.RecordBatch, schema *arrow.Schema, cl icicleClaim, emit SignalEmitterI) {
	if schema == inst.forSchema && inst.pendingExecuted.Equal(inst.forExecuted) && inst.treeGen != 0 {
		return
	}
	if n := inst.nodeAt(inst.selected); n != nil {
		inst.carryPin = icicleFrameLabels(inst.layout, int(inst.selected.Node))
		inst.carryKey = inst.selectedKey()
	}
	inst.tree, inst.keys, inst.stats = buildIcicleTreeKeyed(rec, cl)
	inst.forSchema, inst.forExecuted = schema, inst.pendingExecuted
	inst.treeGen++
	inst.selected, inst.hover = icicleview.Hit{}, icicleview.Hit{}
}

// settleCarriedPin publishes what became of a pin carried across a new tree:
// nothing when it landed on a frame with the same key, that frame's key when
// the key changed, and an empty key when it was dropped.
func (inst *IcicleDriver) settleCarriedPin(emit SignalEmitterI) {
	if inst.carryPin == nil {
		return
	}
	was := inst.carryKey
	inst.carryPin, inst.carryKey = nil, ""
	if now := inst.selectedKey(); now != was && emit != nil {
		emit.Emit(signalSelectionKey, now)
	}
}

// selectedKey is what the pin publishes as selection_key — the pinned frame's
// id in a nodes-form result, its label in a folded one — or "" when nothing is
// pinned.
func (inst *IcicleDriver) selectedKey() string {
	n := inst.nodeAt(inst.selected)
	if n == nil {
		return ""
	}
	if n.Index >= 0 && int(n.Index) < len(inst.keys) {
		return inst.keys[n.Index]
	}
	return n.Label
}

// nodeAt resolves a hit against the current layout, or nil.
func (inst *IcicleDriver) nodeAt(h icicleview.Hit) *icicle.Node {
	if inst.layout == nil || h.None() {
		return nil
	}
	i := int(h.Node)
	if i < 0 || i >= len(inst.layout.Nodes) {
		return nil
	}
	return &inst.layout.Nodes[i]
}

// icicleControlsOneRowPx is about the pane width at which the whole control
// row fits at the default density. The row wraps on its own past it.
const icicleControlsOneRowPx = 1060

// renderControls draws the orientation, order, colour and prune switches.
// Changing one of the first three re-keys the layout cache, so the next frame
// re-lays-out; the colour and label switches are draw-time only and do not.
//
// The groups are separated by AddSpace, never by c.Separator(): a separator in a
// horizontal row is a VERTICAL rule sized to the row's available height, which
// in a dock leaf is the whole pane — it balloons, makes the control row that
// tall, and shoves the plot off the bottom. The Table pane's options bar hit it
// first and the Sankey's Update recorded it for the next consumer.
//
// The bars are StyleSelectable, not the segmented default: unselected options
// stay bare text and only the selected one takes a highlight, which is the
// densest readable form and what four bars plus a checkbox need to fit one row.
//
// They are emphatically NOT .Frameless(), which is the trap that used to render
// this row: StyleSegmented shows the selection by FILLING the selected segment,
// and Frame(false) is what draws no background, so a frameless segmented bar
// draws its selected and unselected options identically. Two tour captures of
// this pane differing only in orientation came back with pixel-identical
// control rows, which is how it was found — and how the Flow, Network and
// Sankey panels were then found to have it too.
func (inst *IcicleDriver) renderControls() {
	if inst.static {
		return
	}
	gap := styletokens.GapSections(styletokens.ActiveDensity())
	narrow := inst.paneW > 0 && inst.paneW < icicleControlsOneRowPx
	for range c.HorizontalWrapped().KeepIter() {
		selector.Segmented(inst.ids, "icicle-orient", &inst.orient).
			Inline().
			Style(selector.StyleSelectable).
			Option(icicle.OrientIcicle, "icicle").
			Option(icicle.OrientFlame, "flame").
			SendResp()
		c.AddSpace(gap)
		c.Label("order").Send() // designlint:ignore=L1 (field caption; lowercase matches its control's own options)
		selector.Segmented(inst.ids, "icicle-order", &inst.order).
			Inline().
			Style(selector.StyleSelectable).
			Option(icicle.OrderValueDesc, "value").
			Option(icicle.OrderLabel, "name").
			Option(icicle.OrderInput, "input").
			SendResp()
		c.AddSpace(gap)
		c.Label("colour").Send() // designlint:ignore=L1 (field caption; lowercase matches its control's own options)
		selector.Segmented(inst.ids, "icicle-color", &inst.colorBy).
			Inline().
			Style(selector.StyleSelectable).
			Option(icicleview.ColorByBranch, "branch").
			Option(icicleview.ColorByLabel, "label").
			Option(icicleview.ColorByDepth, "depth").
			SendResp()
		if !narrow {
			c.AddSpace(gap)
			inst.renderViewControls(gap)
		}
	}
	// A row of its own when one is not enough: left to the wrapping, the break
	// falls between a caption and its options.
	if narrow {
		for range c.HorizontalWrapped().KeepIter() {
			inst.renderViewControls(gap)
		}
	}
}

// renderViewControls draws the second half of the control row: what is left
// out of the picture, and the way back to the whole of it.
func (inst *IcicleDriver) renderViewControls(gap float32) {
	c.Label("prune").Send() // designlint:ignore=L1 (field caption; lowercase matches its control's own options)
	selector.Segmented(inst.ids, "icicle-prune", &inst.prune).
		Inline().
		Style(selector.StyleSelectable).
		Option(iciclePruneOff, "off").
		Option(iciclePruneTenth, "0.1%").
		Option(iciclePrunePercent, "1%").
		SendResp()
	c.AddSpace(gap)
	c.Checkbox(inst.ids.PrepareStr("icicle-hidelabels"), inst.hideLabels, "hide labels").
		SendRespVal(&inst.hideLabels)
	c.AddSpace(gap)
	for range c.EnabledUi(inst.renderer.Zoomed()).KeepIter() {
		if c.Button(inst.ids.PrepareStr("icicle-whole"), c.Atoms().Text("Whole tree").Keep()).
			HoverText("Zoom back out to the whole tree").
			SendResp().HasPrimaryClicked() {
			inst.resetView = true
		}
	}
}

// pointerLine describes what the pointer is over, falling back to the pinned
// frame and then to the tree's own summary. A frame is read by its share of the
// total and by how much of it is its own — self versus total is the question a
// stack profile is asked, and the one a treemap cannot answer.
func (inst *IcicleDriver) pointerLine(hover icicleview.Hit) string {
	lay := inst.layout
	if lay == nil {
		return inst.statusLine()
	}
	describe := func(h icicleview.Hit) string {
		n := inst.nodeAt(h)
		if n == nil {
			return ""
		}
		var b strings.Builder
		b.WriteString(icicleFramePath(lay, int(h.Node)))
		fmt.Fprintf(&b, " — %s", inst.valueText(n.Total))
		if t := lay.Report.Total; t > 0 {
			fmt.Fprintf(&b, " (%s)", humanfmt.Share(n.Total/t))
		}
		fmt.Fprintf(&b, " · self %s · depth %d", inst.valueText(n.Self), n.Depth)
		return b.String()
	}
	if s := describe(hover); s != "" {
		return s
	}
	if s := describe(inst.selected); s != "" {
		return "pinned: " + s
	}
	return inst.statusLine()
}

// icicleFramePath renders a frame's ancestry (PathTo is root-first) as
// `a › b › leaf`, dropping ancestors from the LEFT until it fits: the frame
// under the pointer is the leaf, and its nearest ancestors say more about it
// than the root does. The leaf itself is always kept, however long it is —
// truncated, but never dropped.
func icicleFramePath(lay *icicle.Layout, node int) string {
	path := lay.PathTo(node)
	parts := make([]string, 0, len(path))
	for _, i := range path {
		if int(i) < len(lay.Nodes) {
			parts = append(parts, truncateRunes(lay.Nodes[i].Label, 48))
		}
	}
	for from := 0; from < len(parts); from++ {
		s := strings.Join(parts[from:], " › ")
		if from > 0 {
			s = "… › " + s
		}
		if len([]rune(s)) <= icicleFramePathRunes || from == len(parts)-1 {
			return s
		}
	}
	return ""
}

// icicleFramePathRunes bounds the breadcrumb. Wide enough for a handful of Go
// frames, short enough to leave the quantities on the same line visible in a
// half-width pane.
const icicleFramePathRunes = 96

// statusLine reports the tree's shape and everything the build or the layout
// noticed but could not decide.
func (inst *IcicleDriver) statusLine() string {
	return inst.statusCounts() + inst.statusNotes()
}

// statusCounts is the shape that is drawn.
func (inst *IcicleDriver) statusCounts() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s frames", humanize.Comma(int64(inst.stats.nodes)))
	if lay := inst.layout; lay != nil {
		fmt.Fprintf(&b, " · %d deep · %s total", lay.Report.Rows, inst.valueText(lay.Report.Total))
	}
	fmt.Fprintf(&b, " · %s input", inst.stats.mode)
	return b.String()
}

// statusNotes is the half of the status line a picture keeps: what it leaves
// out of the result, or could not follow.
func (inst *IcicleDriver) statusNotes() string {
	var b strings.Builder
	if lay := inst.layout; lay != nil && lay.Report.Pruned > 0 {
		fmt.Fprintf(&b, " · %s frame(s) pruned (%s)", humanize.Comma(int64(lay.Report.Pruned)),
			inst.valueText(lay.Report.PrunedValue))
	}
	if inst.stats.droppedPath > 0 {
		fmt.Fprintf(&b, " · %s row(s) without a path", humanize.Comma(int64(inst.stats.droppedPath)))
	}
	if inst.stats.droppedValue > 0 {
		fmt.Fprintf(&b, " · %s row(s) without a finite, non-negative value", humanize.Comma(int64(inst.stats.droppedValue)))
	}
	if inst.stats.droppedDup > 0 {
		fmt.Fprintf(&b, " · %s duplicate id(s) dropped", humanize.Comma(int64(inst.stats.droppedDup)))
	}
	if inst.stats.reparented > 0 {
		fmt.Fprintf(&b, " · %s row(s) with an unknown parent, drawn as roots", humanize.Comma(int64(inst.stats.reparented)))
	}
	if inst.stats.truncated > 0 {
		fmt.Fprintf(&b, " · %s path(s) cut at depth %d",
			humanize.Comma(int64(inst.stats.truncated)), icicleMaxDepth)
	}
	if inst.stats.capped {
		fmt.Fprintf(&b, " · capped at %s frames (prune, or aggregate the tail)", humanize.Comma(hierMaxNodes))
		if inst.stats.droppedCapped > 0 {
			fmt.Fprintf(&b, ", %s row(s) past it", humanize.Comma(int64(inst.stats.droppedCapped)))
		}
	}
	return b.String()
}

// icicleReason reduces an error to a status line: the first line, clipped.
// The widget's messages carry no package prefix to strip — the pane already
// says which panel this is (CODINGSTANDARDS "Message Text").
func icicleReason(err error) string {
	if err == nil {
		return ""
	}
	return truncateRunes(firstLineOf(err.Error()), 140)
}

// renderIcicleTab is the Icicle dock tab body (ADR-0160): the active result as
// an icicle plot or a flamegraph. A plain PanelI observer with the same guards
// as the World and Kanban tabs, plus the executed timestamp handed to the driver
// as its tree-cache key.
func (inst *PlayApp) renderIcicleTab(rec arrow.RecordBatch, schema *arrow.Schema, loading bool, err error, executed time.Time) {
	inst.renderGuideReturn(iciclePaneId)
	if loading && rec == nil {
		inst.renderResultsLoading()
		return
	}
	if err != nil && rec == nil {
		inst.renderResultsFailed()
		return
	}
	panel := iciclePanel{driver: inst.icicleDriver}
	if rec == nil {
		inst.renderPaneReject(panel, "", nil, nil)
		return
	}

	d := inst.icicleDriver
	d.noteExecuted(executed)
	d.valueGloss = inst.amountGlossOf(&d.glossRes, schema, hierValueCol).amountOnly()
	inputs := map[ChannelID]channelInput{
		chMain: {node: inst.resolvedTabNode("icicle"), rec: rec, schema: schema, sig: inst.frameSig},
	}
	if reject := dispatchPanel(panel, inputs, inst.sigEmit); reject != "" {
		inst.renderPaneReject(panel, reject, inputs, schema)
	}
}
