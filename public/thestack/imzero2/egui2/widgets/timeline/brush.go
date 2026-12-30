package timeline

import (
	"math"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// The range brush (ADR-0043 §SD16).
//
// It lives on its own canvas below the tick axis rather than on the main one.
// Drag there is already pan, and the click dispatch relies on egui arbitrating
// click-vs-drag so a pan never lands a selection; a brush on the same surface
// would make that arbitration three-way for every caller, including the ones
// that never asked for a brush. A second canvas has its own id, so its own
// response flags and its own cursor row — the main canvas is untouched by
// construction, and a timeline without Options.Brush emits nothing extra at all.
//
// The brush deliberately does not go through [SelectionInfo]. A range is not
// an interval, bucket, annotation or lane, and widening SelectionKindE to
// pretend otherwise would break the "pointer non-nil iff Kind matches"
// contract the selection model rests on.

// brushCanvasIdKey names the strip's canvas within the widget's id scope. Its
// own key is what keeps its responses and pointer row separate from the main
// canvas's.
const brushCanvasIdKey = "brush-strip"

// BrushRange is a committed brush selection, in epoch milliseconds UTC.
// FromMS < ToMS always: the gesture is normalised, so dragging right-to-left
// gives the same range as left-to-right.
type BrushRange struct {
	FromMS int64
	ToMS   int64
}

// Brush returns the committed range. ok is false when nothing is brushed.
//
// Validation: snapshot at boundary — the value reflects the last completed
// gesture, not one in progress.
func (inst *Timeline) Brush() (r BrushRange, ok bool) {
	if !inst.brushHas {
		return
	}
	r, ok = BrushRange{FromMS: inst.brushFromMS, ToMS: inst.brushToMS}, true
	return
}

// SetBrush sets the committed range programmatically — for restoring a
// persisted selection, or reflecting one a sibling control made. Bounds are
// normalised; an empty or inverted-to-equal range clears instead.
//
// Not reported in Events: those report what the user did, and a caller
// that just set the value already knows.
func (inst *Timeline) SetBrush(fromMS, toMS int64) {
	if fromMS == toMS {
		inst.ClearBrush()
		return
	}
	if fromMS > toMS {
		fromMS, toMS = toMS, fromMS
	}
	inst.brushFromMS, inst.brushToMS, inst.brushHas = fromMS, toMS, true
}

// ClearBrush drops the committed range. Not reported in Events.
func (inst *Timeline) ClearBrush() {
	inst.brushHas = false
	inst.brushFromMS, inst.brushToMS = 0, 0
}

// brushReserved reports whether the strip participates in this frame.
func (inst *Timeline) brushReserved() (yes bool) {
	yes = inst.brushEnabled
	return
}

// renderBrushStrip reads last frame's press state for the strip, advances the
// gesture, paints the track, and emits the strip's own canvas.
//
// It runs after the main canvas has been sent, so the strip sits below it in
// the enclosing Ui and its paint ops drain into its own canvas rather than the
// main one.
//
// Input arrives a frame late, exactly as the main canvas's pan does: the
// response flags and the canvas-relative pointer both describe the frame
// before this one. That is why a gesture is tracked as a state machine over
// frames rather than resolved within one.
func (inst *Timeline) renderBrushStrip(tm layout.TickMap, vl verticalLayout, viewMinMS, viewMaxMS int64) {
	if !inst.brushReserved() {
		return
	}
	stateMgr := c.CurrentApplicationState.StateManager
	handle := widgethandle.Make(inst.ids.PrepareStr(brushCanvasIdKey).Derive())

	resp := stateMgr.GetResponse(handle)
	x, xOK := inst.brushCursorX(stateMgr, handle, vl)
	if inst.interactionEnabled {
		inst.advanceBrush(tm, resp, x, xOK, viewMinMS, viewMaxMS)
	}

	// The affordance layers (§SD19), ordered so nothing the user is doing is
	// covered by something they might do. Hover reads last frame's flags, like
	// every other input here; a frame's lag on a highlight is not visible.
	//
	// All of it is gated on interaction: a strip that cannot be dragged must
	// not advertise a drag, and a read-only timeline renders the plain track
	// it did before the hint existed.
	hovered := inst.interactionEnabled && resp.HasHovered()
	caption := inst.brushCaption(tm, vl, viewMinMS, viewMaxMS)
	if inst.interactionEnabled {
		inst.paintBrushHint(vl, inst.brushHintText(), caption)
	}
	if hovered && !inst.brushing {
		inst.paintBrushHoverWash(vl)
	}
	inst.paintBrushStrip(tm, vl, viewMinMS, viewMaxMS)
	if hovered && !inst.brushing {
		// Over the range fill: the guide answers "where would this press
		// land", and inside an existing range is exactly where that is worth
		// asking.
		inst.paintBrushHoverGuide(vl, x, xOK)
	}
	if caption.text != "" {
		c.PaintText(caption.x0, inst.visuals.BrushStripH/2, anchorLeft, anchorCenter, caption.text, brushCaptionFontSize, inst.visuals.TickLabelColor).Send()
	}
	inst.declareBrushRegion(vl)

	strip := c.PaintCanvas(inst.ids.PrepareStr(brushCanvasIdKey), vl.axisEndPx, inst.visuals.BrushStripH).
		Background(inst.visuals.BrushTrackColor)
	if inst.interactionEnabled {
		// Drag and click only. The strip deliberately does not CaptureZoom:
		// the wheel belongs to the main canvas, and capturing it here would
		// make the zoom gesture depend on which of the two the pointer
		// happened to be over.
		strip = strip.Sense(true, true, true)
	}
	strip.Send()
}

// brushCursorX resolves the strip-relative pointer x, clamped to the axis.
//
// While a gesture is in flight the pointer may leave the strip — dragging past
// either end is the normal way to select up to an edge — and the per-canvas
// row reports NaN for that. Rather than dropping the sample (which would
// freeze the pending range mid-drag), x is then the window's pointer read
// against the strip's origin, which the row still carries. With no row at all
// the last known x is held.
func (inst *Timeline) brushCursorX(stateMgr *c.StateManager, handle widgethandle.WidgetHandle, vl verticalLayout) (x float32, ok bool) {
	cur, got := stateMgr.GetCanvasCursor(handle)
	if got && !math.IsNaN(float64(cur.PosX)) {
		x = min(max(cur.PosX, vl.axisStartPx), vl.axisEndPx)
		inst.brushLastX, inst.brushLastXOK = x, true
		ok = true
		return
	}
	if !inst.brushLastXOK {
		return
	}
	x = inst.brushLastX
	if gp := stateMgr.GetPointer(); got && gp.Valid {
		x = min(max(gp.X-cur.OriginX, vl.axisStartPx), vl.axisEndPx)
	}
	ok = true
	return
}

// advanceBrush runs the press → drag → release machine for one frame.
//
// The two ways a gesture ends are egui's own edges, not something reconstructed
// here: `clicked` on a release that stayed under the drag threshold, and
// `drag_stopped` on one that did not. egui sets exactly one of them, so the
// order below is a statement about which is which rather than a tie-break.
//
// The press itself is still sampled from `is_pointer_button_down_on`, because
// the anchor has to be where the user pressed. `drag_started` arrives only once
// the pointer has travelled past the drag threshold, and anchoring there would
// silently shorten every range by that much.
func (inst *Timeline) advanceBrush(tm layout.TickMap, resp c.ResponseFlagsE, x float32, xOK bool, viewMinMS, viewMaxMS int64) {
	clampMS := func(ms int64) int64 {
		return min(max(ms, viewMinMS), viewMaxMS)
	}
	down := resp.HasIsPointerButtonDown()
	switch {
	case resp.HasPrimaryClicked():
		// A click clears, and it does so whether or not the press was ever
		// observed: the flag is edge-triggered by egui, so a press and release
		// inside one frame — a fast click, and every synthesised one — lands
		// here exactly like a slow one the machine watched go down.
		inst.brushing = false
		inst.clearBrushAndNotify()
	case resp.HasDragStopped():
		inst.brushing = false
		inst.commitBrush()
	case down && !inst.brushing:
		if !xOK {
			return
		}
		inst.brushing = true
		inst.brushAnchorMS = clampMS(tm.MapXToMS(float64(x)))
		inst.brushCurMS = inst.brushAnchorMS
	case down:
		if !xOK {
			return
		}
		inst.brushCurMS = clampMS(tm.MapXToMS(float64(x)))
	case inst.brushing:
		// Neither edge arrived, but the button is no longer down on the strip.
		// Nothing observed should reach here; it is here so a lost edge ends
		// the gesture instead of leaving the pending fill painted forever.
		inst.brushing = false
		inst.commitBrush()
	}
}

// commitBrush turns the finished gesture into a range, or into a clear when it
// does not describe one.
//
// There is no pixel threshold to apply. egui already decided this gesture was a
// drag rather than a click — the same decision, from the same threshold, that
// keeps a pan on the main canvas from landing a selection — so a second one
// here could only disagree with it.
func (inst *Timeline) commitBrush() {
	from, to := inst.brushAnchorMS, inst.brushCurMS
	if from > to {
		from, to = to, from
	}
	if from == to {
		// The drag was real but the range is not: sub-millisecond travel at a
		// coarse zoom, or a press held still past egui's click timeout. Either
		// way it is a clear rather than an empty selection, which would map to
		// an empty replay window.
		inst.clearBrushAndNotify()
		return
	}
	inst.brushFromMS, inst.brushToMS, inst.brushHas = from, to, true
	inst.events.BrushChanged, inst.events.Brush, inst.events.BrushOk = true, BrushRange{FromMS: from, ToMS: to}, true
}

// clearBrushAndNotify drops the range and reports that it went. Both
// ways a gesture can end in "no range" land here, so the host cannot
// observe one of them and miss the other.
func (inst *Timeline) clearBrushAndNotify() {
	inst.ClearBrush()
	inst.events.BrushChanged, inst.events.Brush, inst.events.BrushOk = true, BrushRange{}, false
}

// paintBrushStrip draws the committed range, or the pending one while a
// gesture is in flight. The pending range wins: during a drag the user is
// asking about the range they are making, not the one they made.
func (inst *Timeline) paintBrushStrip(tm layout.TickMap, vl verticalLayout, viewMinMS, viewMaxMS int64) {
	fromMS, toMS, has := inst.brushShown()
	if !has {
		return
	}
	pending := inst.brushing
	// A range entirely outside the view paints nothing; one that overlaps is
	// clipped, so a brush wider than the viewport still reads as "covers this
	// whole strip" rather than vanishing.
	if toMS <= viewMinMS || fromMS >= viewMaxMS {
		return
	}
	x0 := float32(tm.MapMSToX(max(fromMS, viewMinMS)))
	x1 := float32(tm.MapMSToX(min(toMS, viewMaxMS)))
	cx0, cx1, ok := vl.clipToAxis(x0, x1)
	if !ok {
		return
	}
	fill := inst.visuals.BrushFillColor
	edge := inst.visuals.BrushEdgeColor
	if pending {
		fill = inst.visuals.BrushPendingFillColor
	}
	h := inst.visuals.BrushStripH
	c.PaintRectFilled(cx0, 0, cx1, h, 0, fill).Send()
	// Edges are what make the ends graspable, and they are drawn only where
	// the bound is actually in view — an edge painted at a clip boundary would
	// claim the range ends there.
	if x0 >= vl.axisStartPx {
		c.PaintLine(cx0, 0, cx0, h, edge, brushEdgeWidthPx).Send()
	}
	if x1 <= vl.axisEndPx {
		c.PaintLine(cx1, 0, cx1, h, edge, brushEdgeWidthPx).Send()
	}
}

// brushEdgeWidthPx is the vertical rule at each end of the brushed range.
const brushEdgeWidthPx float32 = 1.5

// The resting affordance (ADR-0043 §SD19).
//
// An empty brush strip used to paint as a bare panel-coloured band, which
// reads as a gap in the layout rather than as a control — the option's own
// premise was that the affordance is "visible rather than remembered", and a
// blank row is neither. The strip now carries a slider-like rail with a cap at
// each end of the axis and a caption between them, plus a hover state that
// previews where a press would anchor.
//
// It is chrome, so it yields: nothing of it paints on a non-interactive strip,
// the caption goes once a range is on the track, and the rail degrades rather
// than crowds when the space for it is not there.

// defaultBrushHintText is the caption on an unbrushed strip. It names the
// gesture and its result, in that order, because the gesture is the part the
// user has to guess.
const defaultBrushHintText = "drag to select a range"

const (
	// brushHintFontSize sits one step under the tick labels' 11 px: the hint
	// is read once, the axis is read continuously, and the smaller of the two
	// should be the one that stops being looked at.
	brushHintFontSize    float32 = 9
	brushHintRailWidthPx float32 = 1
	// brushHintCapHeightPx is the upright at each end of the rail. It is what
	// makes the rail read as a bounded track rather than as a rule someone
	// drew across the strip.
	brushHintCapHeightPx float32 = 6
	// brushHintGapPx is the clear space the rail leaves either side of the
	// caption, so the text is framed rather than struck through.
	brushHintGapPx float32 = 6
	// brushHintMinStripH drops the caption on a strip too short to centre it
	// without touching both edges. The rail still paints — it needs one row of
	// pixels, and a caller who shrank the strip still wants it to look like a
	// track.
	brushHintMinStripH float32 = 12
	// brushHintMinFreePx is the rail that must survive on each side of the
	// caption. Below it the two stubs read as decoration flanking a label
	// instead of as one track interrupted by one, so the caption goes and the
	// rail spans the axis whole.
	brushHintMinFreePx float32 = 24
	// brushHoverGuideWidthPx matches the canvas crosshair above it: the guide
	// answers the same question on the same pointer, and a heavier rule would
	// claim to be a bound that has been placed.
	brushHoverGuideWidthPx float32 = 1
)

// brushHintLayout is one frame of resting-affordance geometry: a rail along
// the axis at mid-height, broken over [gapX0, gapX1] for the caption. The gap
// is empty (gapX0 == gapX1) when there is no caption, which is also what text
// == "" says — both are checked so a caller reading one field cannot draw the
// wrong conclusion from the other.
type brushHintLayout struct {
	railY        float32
	x0, x1       float32
	capX0, capX1 float32
	gapX0, gapX1 float32
	capH         float32
	textX        float32
	text         string
}

// computeBrushHintLayout arranges the rail, its caps and the caption within
// the strip. ok is false when there is no axis to draw along.
//
// Split out from the paint so the degradation ladder — caption, then rail
// alone — is testable without a renderer, the way the gesture machine is.
func computeBrushHintLayout(vl verticalLayout, stripH float32, text string) (l brushHintLayout, ok bool) {
	if stripH <= 0 || vl.axisEndPx <= vl.axisStartPx {
		return
	}
	l.x0, l.x1 = vl.axisStartPx, vl.axisEndPx
	l.railY = stripH / 2
	// The caps are inset by half a stroke so neither is clipped in half
	// against the canvas bounds; axisEndPx is the canvas width exactly.
	inset := brushHintRailWidthPx / 2
	l.capX0, l.capX1 = l.x0+inset, l.x1-inset
	l.capH = min(brushHintCapHeightPx, stripH)
	mid := (l.x0 + l.x1) / 2
	l.gapX0, l.gapX1 = mid, mid
	ok = true
	if text == "" || stripH < brushHintMinStripH {
		return
	}
	half := textmetrics.Width(text, textmetrics.Proportional(brushHintFontSize))/2 + brushHintGapPx
	if mid-half-l.x0 < brushHintMinFreePx || l.x1-(mid+half) < brushHintMinFreePx {
		return
	}
	l.gapX0, l.gapX1 = mid-half, mid+half
	l.textX, l.text = mid, text
	return
}

// brushHintText is the caption for this frame: the configured one on an empty
// track, none once a range is on it.
//
// The rail is not part of this. A range explains what it is, not what the strip
// is — and on a strip whose range was set programmatically, it does not even
// explain itself, because the user never made the gesture it is the result of.
// The rail is what says the range sits on a track that goes further, and that
// the track is theirs to sweep again.
func (inst *Timeline) brushHintText() (text string) {
	if inst.brushing || inst.brushHas {
		return
	}
	text = inst.visuals.BrushHintText
	return
}

// brushCaption is the text that says which range is on the strip, and where it
// stands. text is empty when there is no range in view or no room.
type brushCaption struct {
	x0, x1 float32
	text   string
}

const brushCaptionFontSize float32 = 10

// brushCaption words the range on the strip — the one being dragged, else the
// committed one — and places it inside the range, or beside it where that is
// too narrow: to the right if there is room, else to the left.
func (inst *Timeline) brushCaption(tm layout.TickMap, vl verticalLayout, viewMinMS, viewMaxMS int64) (at brushCaption) {
	from, to, ok := inst.brushShown()
	if !ok || to <= viewMinMS || from >= viewMaxMS || inst.visuals.BrushStripH < brushHintMinStripH {
		return
	}
	text := inst.readAxisRange(from, to, inst.viewSpan(viewMinMS, viewMaxMS), vl.axisEndPx-vl.axisStartPx)
	w := textmetrics.Width(text, textmetrics.Proportional(brushCaptionFontSize))
	x0 := max(float32(tm.MapMSToX(max(from, viewMinMS))), vl.axisStartPx)
	x1 := min(float32(tm.MapMSToX(min(to, viewMaxMS))), vl.axisEndPx)
	switch need := w + 2*brushHintGapPx; {
	case x1-x0 >= need:
		at.x0 = (x0 + x1 - w) / 2
	case vl.axisEndPx-x1 >= need:
		at.x0 = x1 + brushHintGapPx
	case x0-vl.axisStartPx >= need:
		at.x0 = x0 - brushHintGapPx - w
	default:
		return
	}
	at.x1, at.text = at.x0+w, text
	return
}

// brushShown is the range on the strip: the one being dragged, else the
// committed one.
func (inst *Timeline) brushShown() (from, to int64, ok bool) {
	from, to, ok = inst.brushFromMS, inst.brushToMS, inst.brushHas
	if inst.brushing {
		from, to, ok = min(inst.brushAnchorMS, inst.brushCurMS), max(inst.brushAnchorMS, inst.brushCurMS), true
	}
	return from, to, ok && from < to
}

// declareBrushRegion names the strip for the accessibility tree and says in a
// tooltip what it does.
func (inst *Timeline) declareBrushRegion(vl verticalLayout) {
	if !inst.interactionEnabled || vl.axisEndPx <= vl.axisStartPx {
		return
	}
	name, tip := "Range", "Drag to select a range."
	if from, to, ok := inst.brushShown(); ok {
		name = "Range: " + inst.formatRange(from, to) + " · " + inst.formatLength(from, to)
		tip = "Drag to select another range; a click clears it."
	}
	c.PaintHitRect(inst.ids.PrepareStr("brush-range"), vl.axisStartPx, 0, vl.axisEndPx, inst.visuals.BrushStripH).Label(name).Tooltip(tip).Send()
}

// paintBrushHint draws the resting affordance, open where a caption stands.
// Callers gate it; it does not consult the gesture state itself.
func (inst *Timeline) paintBrushHint(vl verticalLayout, text string, caption brushCaption) {
	l, ok := computeBrushHintLayout(vl, inst.visuals.BrushStripH, text)
	if !ok {
		return
	}
	if caption.text != "" {
		l.gapX0, l.gapX1 = max(caption.x0-brushHintGapPx, l.x0), min(caption.x1+brushHintGapPx, l.x1)
	}
	col := inst.visuals.BrushHintColor
	if l.gapX0 > l.x0 {
		c.PaintLine(l.x0, l.railY, l.gapX0, l.railY, col, brushHintRailWidthPx).Send()
	}
	if l.x1 > l.gapX1 {
		c.PaintLine(l.gapX1, l.railY, l.x1, l.railY, col, brushHintRailWidthPx).Send()
	}
	capY0, capY1 := l.railY-l.capH/2, l.railY+l.capH/2
	c.PaintLine(l.capX0, capY0, l.capX0, capY1, col, brushHintRailWidthPx).Send()
	c.PaintLine(l.capX1, capY0, l.capX1, capY1, col, brushHintRailWidthPx).Send()
	if l.text != "" {
		c.PaintText(l.textX, l.railY, anchorCenter, anchorCenter, l.text, brushHintFontSize, col).Send()
	}
}

// paintBrushHoverWash tints the track while the pointer is over it. Painted
// under the range fill so a committed range stays the brighter of the two.
func (inst *Timeline) paintBrushHoverWash(vl verticalLayout) {
	if vl.axisEndPx <= vl.axisStartPx {
		return
	}
	c.PaintRectFilled(vl.axisStartPx, 0, vl.axisEndPx, inst.visuals.BrushStripH, 0,
		inst.visuals.BrushHoverColor).Send()
}

// paintBrushHoverGuide previews the bound a press would place, in the same ink
// as a committed edge — the guide is that edge, one gesture early.
func (inst *Timeline) paintBrushHoverGuide(vl verticalLayout, x float32, xOK bool) {
	if !xOK || x < vl.axisStartPx || x > vl.axisEndPx {
		return
	}
	c.PaintLine(x, 0, x, inst.visuals.BrushStripH, inst.visuals.BrushEdgeColor, brushHoverGuideWidthPx).Send()
}

// brushAlpha re-alphas an IDS token, keeping its RGB. The palette's semantic
// tokens are opaque by design, and the brush needs translucency so the layers
// beneath it stay readable — the same bridge imztop's withAlpha makes, kept
// local rather than exported because nothing outside this widget needs it.
//
// Layout matches RGBA8.AsHex (0xRRGGBBAA) and color.Hex's expected input.
func brushAlpha(tokenHex uint32, alpha uint8) (cl color.Color) {
	cl = color.Hex((tokenHex & 0xffffff00) | uint32(alpha)).Keep()
	return
}
