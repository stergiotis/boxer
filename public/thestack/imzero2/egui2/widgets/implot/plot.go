package implot

import (
	"iter"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/legend"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
	"github.com/stergiotis/boxer/public/thestack/imzero2/metrics"
)

// Typography and tick geometry — palette-independent (the chrome colors
// live in chrome.go behind SetChrome, the data-series colors in palette.go
// behind SetSeriesPalette).
const (
	tickFontSize  = 10.5
	labelFontSize = 12.0
	titleFontSize = 13.5
	tickLen       = 4.0
	// charW is about one tick-label glyph's width: a floor and a threshold
	// at the tick font's size, never the measure of a label — that is
	// monoTextWidth.
	charW = tickFontSize * GlyphWidthRatio
)

// axisState is the retained per-axis half of a plot's state.
type axisState struct {
	rng      Range
	fitNext  bool
	hasRange bool
	flags    AxisFlags
	label    string
	scale    ScaleE
	// loc is a ScaleTime axis's zone (SetupAxisTimeZone); nil is UTC.
	loc *time.Location
	// symLogLinThresh is a ScaleSymLog axis's linear-core half-width
	// (SetupAxisSymLog); non-positive defaults to defaultSymLogLinThresh (2).
	symLogLinThresh float64
	// notator writes the axis's numbers (SetupAxisNotation); nil is
	// UnitsCount.
	notator finddivisions.NotatorI
	// ticks is the linear locator's memory of the axis.
	ticks axisTicks
	// time, log, and symlog retain the non-linear locators' memory.
	time   axisTime
	log    axisLog
	symlog axisSymLog
	// touched: a gesture moved this axis; AxisFlagsFollow stops
	// refitting until the next explicit fit clears it.
	touched bool

	// Axis links (SetupAxisLinks): caller-held shared range endpoints and
	// the values this plot last wrote, distinguishing an external move
	// from this plot's own gesture.
	linkMin, linkMax         *float64
	lastLinkMin, lastLinkMax float64

	// Viewport constraints (SetupAxisLimitsConstraints): the visible
	// range is clamped inside [consMin, consMax] after gestures and fits.
	consMin, consMax float64
	consOk           bool
}

func (ax *axisState) effectiveSymLogLinThresh() float64 {
	if !(ax.symLogLinThresh > 0) || math.IsInf(ax.symLogLinThresh, 0) || math.IsNaN(ax.symLogLinThresh) {
		return defaultSymLogLinThresh
	}
	return ax.symLogLinThresh
}

// plotState is the retained state of one plot id across frames — the
// ImPool slot of the port. Interaction gestures read it one frame behind.
type plotState struct {
	x, y, x2, y2 axisState
	initialized  bool
	onceApplied  bool
	x2Active     bool
	y2Active     bool
	x2Inited     bool
	y2Inited     bool

	// xContext is the row of dates or years under the labels of a time axis.
	xContext []contextPlacement

	// previous frame's transforms + plot-area rect (canvas px), the basis
	// for interpreting this frame's gestures.
	prev     transform
	prev2    transform
	prevOk   bool
	prevX2Ok bool
	prevY2Ok bool
	// prevWheelScrollsPane is WheelScrollsPane as the previous frame's
	// canvas was emitted under: whether it left the plain wheel to the pane.
	prevWheelScrollsPane bool
	// prevDragSelects is DragSelects as the previous frame declared it; a
	// drag starting now takes it into dragSelect for its whole length.
	prevDragSelects SelectE
	dragging        bool
	dragBox         bool
	dragSelect      SelectE
	boxStart        [2]float32
	boxCur          [2]float32
	lastDrag        [2]float32
	hoverPos        [2]float32
	hoverOk         bool

	// Legend state: per-label visibility toggles (clicks) and the label
	// hovered last frame (series highlight). Same-label items share one
	// legend entry and palette slot, as in ImPlot's label→item registry.
	hidden      map[string]bool
	legendHover string
	legendItems []legend.Item // this frame's rows, reused across frames
	// legendSort is the table legend's sort: a 1-based column, 0 for the
	// declaration order, descending when legendSortDesc. Retained like
	// hidden: a header click or SetLegendSort changes it.
	legendSort     int
	legendSortDesc bool
	heatCache      map[string]*heatTex
	densityCache   map[string]*densityTex
	imgSent        map[string]uint64
	imgFlip        map[string]*imgFlipCache

	// lastSeen is the frame (metrics.Current.FrameCounter) of the last
	// Begin, which sweepPools ages the state by; begins counts the Begins,
	// which the heatmap/density texture caches age their entries by.
	lastSeen uint64
	begins   uint64

	// Range gestures the person made, finished, settled and handed to the
	// next frame's handle (gesture.go).
	gestures gestureTrack

	// The per-series readout of the last End (seriesreadout.go): the x it
	// read at and a row per series, reused across frames.
	readout     []ReadoutRow
	readoutAxes [][2]AxisE
	readoutX    float64
	readoutOk   bool

	// Context-menu state: open flag, screen anchor, and an open-counter
	// that salts the window id so each opening re-anchors at the pointer.
	ctxOpen   bool
	ctxScreen [2]float32
	ctxSeq    uint64

	// scratch buffers reused across frames to keep steady-state allocation flat.
	scratchX  []float32
	scratchY  []float32
	segX0     []float32
	segY0     []float32
	segX1     []float32
	segY1     []float32
	segCols   []uint32
	ellX      []float64
	ellY      []float64
	resampleX []float64
	resampleY []float64
	ticksX    []tick
	ticksY    []tick
	ticksX2   []tick
	ticksY2   []tick
	// Tick-label placement, one band per axis (ticklabels.go). Retained
	// with the rest of the frame scratch, not to carry state between
	// frames — each frame's layout refills them from scratch.
	xBand  labelBand
	yBand  labelBand
	x2Band labelBand
	y2Band labelBand
	// The series named at their lines this frame, the band that spaces
	// their names, the row that counts the lines left without one and the
	// frame's tally (serieslabels.go). Refilled each frame.
	// legendCorner is the corner an inside legend stands in; it is kept
	// from frame to frame (placeLegendInside). legendCornerSet is false
	// until a frame has chosen one.
	legendCorner    legendCornerE
	legendCornerSet bool

	seriesLabels     []seriesLabel
	seriesBand       labelBand
	seriesLabelMore  string
	seriesLabelMoreY float32
	seriesLabelStats SeriesLabelStats
	// Point-label placement (package pointlabel). Unlike the bands this does carry
	// state between frames: the layout itself, which is solved again only
	// when what it is made of changes, and the slot each label took, so a
	// label keeps its place while the person pans or zooms. calloutText is
	// the layout's texts by Add order. calloutSig and calloutView are what
	// the layout was made of — a hash of the labels, obstacles and options,
	// and the transform; calloutValid says there is such a layout, and
	// calloutSettled that it was solved with the hand off the plot
	// (layoutPointLabels has the rules).
	callouts       pointlabel.Layout
	calloutText    []string
	calloutSig     uint64
	calloutView    [10]float64
	calloutView2   [10]float64
	calloutInvert  uint8
	calloutValid   bool
	calloutSettled bool
	// movedByHand: this frame's applyInteractions moved a range by a drag
	// or the wheel, as distinct from a fit, a box zoom, a link, a resize.
	movedByHand bool
}

var pool = make(map[uint64]*plotState, 8)

// retainFrames is how many frames a plot's retained state outlives the last
// frame that drew it. A plot whose state is gone starts afresh, at its
// default ranges, when it is drawn again; a plot not drawn for that long —
// a closed notebook cell, a window long gone — no longer holds its scratch
// buffers and texture pixels for the rest of the process.
const retainFrames = 36_000

// sweepEvery spaces the sweeps over the pools, so the cost of one is spread
// over many frames.
const sweepEvery = retainFrames / 8

// lastSweep is the frame of the last sweep over pool and subplotPool.
var lastSweep uint64

// sweepPools drops the plot and subplot states no frame has touched for
// retainFrames, at most once every sweepEvery frames.
func sweepPools(now uint64) {
	if now < lastSweep+sweepEvery {
		return
	}
	lastSweep = now
	for id, st := range pool {
		if now-st.lastSeen > retainFrames {
			delete(pool, id)
		}
	}
	for id, st := range subplotPool {
		if now-st.lastSeen > retainFrames {
			delete(subplotPool, id)
		}
	}
}

// seriesFrame is one item call, held until End so auto-fit sees the whole
// frame's data before the ranges freeze. Fields beyond xs/ys apply per
// kind: marker+radius for scatter, width for bars (the bar height of
// horizontal ones), yref for shaded/stems/bars (on the x axis for
// horizontal bars), neg/pos for error bars. slot is the palette slot assigned per label in
// first-declaration order.
type seriesFrame struct {
	kind      seriesKindE
	label     string
	xs, ys    []float64
	neg, pos  []float64
	ys2       []float64
	marker    MarkerE
	lineStyle LineStyleE
	xAxis     AxisE
	yAxis     AxisE
	radius    float32
	width     float64
	yref      float64
	// refs, when set, is a per-bar base replacing yref: a stacked layer
	// (BarGroups) starts each bar where the layer below ended.
	refs []float64
	// outline is the width of the ring in the plot area's color around each
	// marker of a scatter; 0 draws none.
	outline  float32
	slot     int
	colHex   uint32
	colOk    bool
	weight   float32
	heat     *heatFrame
	dens     *densityFrame
	pie      *pieFrame
	img      *imageFrame
	boxes    *boxFrame
	txt      *textFrame
	scatter  *ScatterOptions
	errXY    *errXYFrame
	ellipses []EllipseSpec
	// custom is the seriesKindCustom draw closure (custom.go); unclipped lifts
	// the plot-area clip around its call.
	custom    func(DrawCtx)
	unclipped bool
}

// Plot is the frame-transient handle between Begin and End. Methods follow
// ImPlot's protocol: Setup* first, then items; the first item locks setup.
type Plot struct {
	ids         *c.WidgetIdStack
	st          *plotState
	scopeId     uint64
	w, h        float32
	title       string // full identity string; titleShown is what renders
	titleShown  string
	setupLocked bool
	series      []seriesFrame
	pointLabels []pointLabelFrame
	// pointLabelOpts is this frame's SetupPointLabels.
	pointLabelOpts pointlabel.Options
	tools          []toolFrame
	toolPos        [2]float32
	toolPosOk      bool
	dataXMin       float64
	dataXMax       float64
	dataYMin       float64
	dataYMax       float64
	dataX2Min      float64
	dataX2Max      float64
	dataY2Min      float64
	dataY2Max      float64
	dataXOk        bool
	dataYOk        bool
	dataX2Ok       bool
	dataY2Ok       bool
	curXAxis       AxisE
	curYAxis       AxisE
	rightAxisW     float32
	slotByLabel    map[string]int
	fixedSlots     []int // the slots SetupSeriesSlot gave out
	nextOutline    float32
	nextSlot       int
	digitalOffset  float32
	nextColHex     uint32
	nextColOk      bool
	nextWeight     float32
	nextLineStyle  LineStyleE
	noInputs       bool
	noLegend       bool
	equalAspect    bool
	resampleMode   ResampleModeE
	// wheelScrollsPane leaves the plain wheel to the surrounding pane.
	wheelScrollsPane bool
	// dragSelects makes a plain drag select instead of pan (gesture.go).
	dragSelects SelectE
	// Per-series hover readout and crosshair link (seriesreadout.go).
	hoverSeries bool
	noSeriesBox bool
	crosshair   *CrosshairLink
	// legendPlace is this frame's SetupLegend; legendW/H the box End
	// measured for it before the layout, which an outside legend shrinks.
	legendPlace      LegendPlacementE
	legendCornerPin  LegendCornerE
	legendW, legendH float32
	// seriesLabelsOn and seriesLabelOpts are this frame's SetupSeriesLabels;
	// seriesLabelW the widest name End measured before the layout, which
	// the names' gutter shrinks.
	seriesLabelsOn  bool
	seriesLabelOpts SeriesLabelOptions
	seriesLabelW    float32
	// seriesValueW is the width of the gutter's value column and
	// seriesValueForm/seriesValueFormY2 how its values are written;
	// sizeSeriesLabelValues sets them in the layout.
	seriesValueW      float32
	seriesValueForm   finddivisions.Notation
	seriesValueFormY2 finddivisions.Notation
	// legendColumns makes the legend a table (SetupLegendTable);
	// legendCells holds each label's cells for it (LegendCells).
	legendColumns []string
	legendCells   []labelCells
	noMouseText   bool
	ended         bool
	// emitting is true while End invokes item renderers; item declarations
	// from inside a Custom closure are debug-logged no-ops (they would
	// silently never render — the series loop is already underway).
	emitting  bool
	customSeq uint64 // ordinal of the next Custom item emitted; scopes its hit-region ids
	densSeq   int    // ordinal of the next DensityScatter emitted; disambiguates colliding labels
	clickOk   bool
	clickPos  [2]float32
	// gesture is what RangeGesture reports: the gestures that settled last
	// frame, taken over from the plot state at Begin.
	gesture       [axisCount]gestureRec
	xCustomTicks  []tick
	yCustomTicks  []tick
	x2CustomTicks []tick
	y2CustomTicks []tick
}

// Begin opens a plot with the given title (which is also its identity, as
// in ImPlot — the "##" convention applies: everything from "##" on is
// identity only and does not render, so "##rates" shows no title bar) and
// canvas size in pixels. Interactions from the previous frame are applied
// to the retained ranges here, before any Setup call. Every Begin must be
// paired with End.
func Begin(ids *c.WidgetIdStack, title string, w float32, h float32) *Plot {
	scope := ids.PrepareStr(title)
	scopeId := scope.DeriveStacked()
	now := metrics.Current.FrameCounter()
	sweepPools(now)
	st, ok := pool[scopeId]
	if !ok {
		st = &plotState{hidden: make(map[string]bool, 4)}
		pool[scopeId] = st
	}
	st.lastSeen = now
	st.begins++
	st.beginFrame()
	shown, _, _ := strings.Cut(title, "##")
	p := &Plot{
		ids: ids, st: st, scopeId: scopeId, w: w, h: h, title: title, titleShown: shown,
		curXAxis: AxisX1, curYAxis: AxisY1,
		dataXMin: math.Inf(1), dataXMax: math.Inf(-1),
		dataYMin: math.Inf(1), dataYMax: math.Inf(-1),
		dataX2Min: math.Inf(1), dataX2Max: math.Inf(-1),
		dataY2Min: math.Inf(1), dataY2Max: math.Inf(-1),
	}
	p.gesture = st.gestures.done
	st.gestures.done = [axisCount]gestureRec{}
	p.applyInteractions()
	st.x2.flags, st.y2.flags = AxisFlagsNone, AxisFlagsNone
	return p
}

// beginFrame returns the Setup state a caller re-declares every frame to its
// default, leaving the retained interaction state (ranges, gesture history,
// legend visibility) alone.
func (st *plotState) beginFrame() {
	for _, ax := range st.allAxes() {
		ax.scale = ScaleLinear
		ax.symLogLinThresh = defaultSymLogLinThresh
		ax.loc = nil
		ax.notator = nil
	}
	st.x2Active, st.y2Active = false, false
	st.x2.label, st.y2.label = "", ""
}

// Scoped opens a plot and yields it exactly once; End runs when the
// body finishes or breaks early, so the id scope always closes — the
// range-based counterpart to Begin/End, mirroring c.IdScope (including
// its deferred pop-on-panic discipline). Prefer it for straight-line
// plot bodies:
//
//	for p := range implot.Scoped(ids, "##rates", w, h) {
//		p.SetupAxes("t", "MiB/s", implot.AxisFlagsNone, implot.AxisFlagsNone)
//		p.Line("rate", xs, ys)
//	}
//
// Begin/End remains for bodies where the handle must outlive a lexical
// block; an explicit End inside a Scoped body is harmless (End is
// idempotent).
func Scoped(ids *c.WidgetIdStack, title string, w float32, h float32) iter.Seq[*Plot] {
	return func(yield func(*Plot) bool) {
		p := Begin(ids, title, w, h)
		defer p.End()
		yield(p)
	}
}

// ScopeId is the id Begin derived for this plot, under which its retained
// state lives until [Release], or until no frame has drawn the plot for a
// long while.
func (p *Plot) ScopeId() uint64 { return p.scopeId }

// Release drops the retained state — ranges, gesture history, legend
// visibility — of the plot whose [Plot.ScopeId] is scopeId. The state of a
// plot outlives its last frame, so a caller whose plots come and go, such as
// a notebook's cells, releases each one it will not draw again; a plot drawn
// after its release starts afresh. A state no frame has drawn for a long
// while is dropped without it. Call it from the frame goroutine, like Begin.
func Release(scopeId uint64) { delete(pool, scopeId) }

// NewDetached returns a plot handle bound to no canvas and no frame,
// for headless tests of widgets that declare into a *Plot: items
// accumulate and fit extents compute, nothing renders. End must not be
// called on it (there is no id stack to close).
func NewDetached() *Plot {
	return &Plot{
		st:       &plotState{hidden: make(map[string]bool, 4)},
		curXAxis: AxisX1, curYAxis: AxisY1,
		dataXMin: math.Inf(1), dataXMax: math.Inf(-1),
		dataYMin: math.Inf(1), dataYMax: math.Inf(-1),
		dataX2Min: math.Inf(1), dataX2Max: math.Inf(-1),
		dataY2Min: math.Inf(1), dataY2Max: math.Inf(-1),
	}
}

// canvasHandle / areaHandle derive the same ids the render pass will use,
// without consuming the id-stack state (prepare + Derive is deterministic).
func (p *Plot) canvasHandle() widgethandle.WidgetHandle {
	return widgethandle.Make(p.ids.PrepareStr("implot-canvas").Derive())
}

func (p *Plot) areaHandle() widgethandle.WidgetHandle {
	return widgethandle.Make(p.ids.PrepareStr("implot-area").Derive())
}

// pxWindow is the plot-area rect a gesture manipulates, in canvas pixels.
// Pan and zoom compose here rather than in plot space, so every gesture
// stays correct on any monotone scale (log, symlog), not just linear: the
// window is inverted through the transform once, at the end.
type pxWindow struct{ x0, x1, y0, y1 float32 }

// gestureLocks is the per-axis AxisFlagsNoPan / AxisFlagsNoZoom pair,
// resolved once a frame.
//
// The locks are applied per gesture kind rather than to the resulting
// range, because the two are not the same: an anchored wheel zoom moves an
// axis's centre as well as its span, so restoring only the span afterwards
// would let the wheel pan a NoZoom axis.
type gestureLocks struct{ noPanX, noPanY, noZoomX, noZoomY bool }

func locksOf(x *axisState, y *axisState) gestureLocks {
	return gestureLocks{
		noPanX:  x.flags&AxisFlagsNoPan != 0,
		noPanY:  y.flags&AxisFlagsNoPan != 0,
		noZoomX: x.flags&AxisFlagsNoZoom != 0,
		noZoomY: y.flags&AxisFlagsNoZoom != 0,
	}
}

// pan translates the window by a pixel delta, skipping a NoPan axis, and
// reports which axes moved. A zero delta on an axis does not count as a
// move: a purely vertical drag must not push x through the transform and
// back, which is lossy and would creep frame after frame.
func (g gestureLocks) pan(w *pxWindow, dx float32, dy float32) (movedX bool, movedY bool) {
	if !g.noPanX && dx != 0 {
		w.x0 -= dx
		w.x1 -= dx
		movedX = true
	}
	if !g.noPanY && dy != 0 {
		w.y0 -= dy
		w.y1 -= dy
		movedY = true
	}
	return movedX, movedY
}

// zoom scales the window about the anchor point, skipping a NoZoom axis.
func (g gestureLocks) zoom(w *pxWindow, ax float32, ay float32, factor float32) (movedX bool, movedY bool) {
	if !g.noZoomX {
		w.x0 = ax - (ax-w.x0)/factor
		w.x1 = ax + (w.x1-ax)/factor
		movedX = true
	}
	if !g.noZoomY {
		w.y0 = ay - (ay-w.y0)/factor
		w.y1 = ay + (w.y1-ay)/factor
		movedY = true
	}
	return movedX, movedY
}

// requestFit marks the axes a fit gesture may re-range, skipping a NoZoom
// one. A fit rewrites a span, so it is a zoom by any other name and the axis
// whose range the caller owns declines it exactly as it declines the wheel.
//
// The flag is only ever set here, never cleared: assigning the negation would
// drop a fit already pending from FitNext or from an earlier gesture this
// frame.
func (g gestureLocks) requestFit(x *axisState, y *axisState, wantX bool, wantY bool) (fitX bool, fitY bool) {
	if wantX && !g.noZoomX {
		x.fitNext = true
		fitX = true
	}
	if wantY && !g.noZoomY {
		y.fitNext = true
		fitY = true
	}
	return fitX, fitY
}

// applyInteractions interprets last frame's gesture registers against last
// frame's transform: drag pan (a selection under DragSelects), Shift+drag
// box-zoom, anchored wheel zoom, double-click fit. One-frame lag by design
// (see doc.go).
func (p *Plot) applyInteractions() {
	st := p.st
	st.movedByHand = false
	sm := c.CurrentApplicationState.StateManager
	cur, curOk := sm.GetCanvasCursor(p.canvasHandle())
	canvasFlags := sm.GetResponse(p.canvasHandle())
	flags := sm.GetResponse(p.areaHandle())
	wheel := sm.GetCanvasWheel(p.canvasHandle())
	mods := sm.GetModifiers()
	ptr := sm.GetPointer()

	// Gesture positions come from the global R20 pointer minus the R24
	// canvas origin: R24's own pointer field goes NaN while the sense
	// region (registered above the canvas) owns a drag, since the canvas
	// then neither hovers nor drags. The origin half of R24 is always
	// stamped. Hover display additionally gates on the canvas's
	// contains_pointer bit so a pointer over an overlapping window does
	// not read as a plot hover.
	posOk := curOk && ptr.Valid
	var posX, posY float32
	if posOk {
		posX = ptr.X - cur.OriginX
		posY = ptr.Y - cur.OriginY
	}
	// The sense region's own R24 row is more precise when present: on the
	// drag-started frame it reports the press origin and the press event's
	// own modifiers (fast input batches press, moves and release into one
	// frame; R20 would start mid-gesture and the frame-end modifier state
	// would miss a modifier already released again).
	boxMod := mods.Shift
	if areaCur, areaOk := sm.GetCanvasCursor(p.areaHandle()); areaOk {
		boxMod = areaCur.Shift()
		if !isNaN32(areaCur.PosX) {
			posX, posY = areaCur.PosX, areaCur.PosY
			posOk = true
		}
	}

	p.toolPos = [2]float32{posX, posY}
	p.toolPosOk = posOk

	st.hoverOk = posOk && canvasFlags.HasContainsPointer() && st.prevOk &&
		float64(posX) >= st.prev.px0 && float64(posX) <= st.prev.px0+st.prev.plotW &&
		float64(posY) >= st.prev.py0 && float64(posY) <= st.prev.py0+st.prev.plotH
	if posOk {
		st.hoverPos = [2]float32{posX, posY}
	}
	p.clickOk = flags.HasPrimaryClicked() && posOk
	p.clickPos = [2]float32{posX, posY}

	if !st.prevOk {
		return
	}

	// A wheel run finishes when the wheel has rested, or as soon as another
	// gesture starts. Until it finishes, a repaint is booked for when it
	// would: an idle window draws no frame on its own, and the run would
	// otherwise wait for the next pointer move to report.
	gs := &st.gestures
	now := clockNow()
	otherStarts := flags.HasDragStarted() || flags.HasDoubleClicked()
	if gs.wheelFlush(now, otherStarts) {
		c.RequestRepaintAfter(wheelQuiet.Seconds())
	}

	if flags.HasDragStarted() && posOk {
		st.dragging = true
		gs.panMoved = [axisCount]bool{}
		st.dragBox = boxMod
		st.dragSelect = SelectNone
		if !boxMod {
			st.dragSelect = st.prevDragSelects
		}
		st.boxStart = [2]float32{posX, posY}
		st.boxCur = st.boxStart
		st.lastDrag = st.boxStart
	}

	// Pan and zoom compose in one pixel-space window against last frame's
	// transform: start from the previous plot-area window, shift it by the
	// pan delta, scale it about the wheel anchor, and invert the corners
	// through the transform once. Working in pixels keeps every gesture
	// correct on any monotone scale (log, symlog), not just linear.
	pr := st.prev
	pr2 := st.prev2
	w := pxWindow{
		x0: float32(pr.px0), x1: float32(pr.px0 + pr.plotW),
		y0: float32(pr.py0), y1: float32(pr.py0 + pr.plotH),
	}
	w2 := w
	locks := locksOf(&st.x, &st.y)
	locks2 := locksOf(&st.x2, &st.y2)
	if !st.prevX2Ok {
		locks2.noPanX, locks2.noZoomX = true, true
	}
	if !st.prevY2Ok {
		locks2.noPanY, locks2.noZoomY = true, true
	}
	movedX, movedY := false, false
	movedX2, movedY2 := false, false

	if st.dragging && flags.HasDragged() && posOk {
		if st.dragBox || st.dragSelect != SelectNone {
			st.boxCur = [2]float32{posX, posY}
		} else {
			dx, dy := posX-st.lastDrag[0], posY-st.lastDrag[1]
			mx, my := locks.pan(&w, dx, dy)
			movedX, movedY = movedX || mx, movedY || my
			gs.panMoved[AxisX1] = gs.panMoved[AxisX1] || mx
			gs.panMoved[AxisY1] = gs.panMoved[AxisY1] || my
			if st.prevX2Ok || st.prevY2Ok {
				mx2, my2 := locks2.pan(&w2, dx, dy)
				movedX2, movedY2 = movedX2 || mx2, movedY2 || my2
				gs.panMoved[AxisX2] = gs.panMoved[AxisX2] || mx2
				gs.panMoved[AxisY2] = gs.panMoved[AxisY2] || my2
			}
			st.lastDrag = [2]float32{posX, posY}
		}
	}
	panEnded := false
	if flags.HasDragStopped() && st.dragging {
		if st.dragBox {
			// Box-zoom is a zoom on both axes; a NoZoom axis keeps its
			// range and the box degenerates to a one-axis zoom.
			rx, ry, okX, okY := boxZoomRanges(pr, st.boxStart, st.boxCur, locks)
			if okX {
				st.x.rng = rx
				st.x.touched = true
				gs.finish(AxisX1, GestureBoxZoom, rx)
			}
			if okY {
				st.y.rng = ry
				st.y.touched = true
				gs.finish(AxisY1, GestureBoxZoom, ry)
			}
			if st.prevX2Ok || st.prevY2Ok {
				rx2, ry2, okX2, okY2 := boxZoomRanges(pr2, st.boxStart, st.boxCur, locks2)
				if okX2 {
					st.x2.rng = rx2
					st.x2.touched = true
					gs.finish(AxisX2, GestureBoxZoom, rx2)
				}
				if okY2 {
					st.y2.rng = ry2
					st.y2.touched = true
					gs.finish(AxisY2, GestureBoxZoom, ry2)
				}
			}
		} else if st.dragSelect != SelectNone {
			// A selection reports the range under it and moves nothing.
			rx, ry, okX, okY := selectRanges(pr, st.dragSelect, st.boxStart, st.boxCur)
			if okX {
				gs.finish(AxisX1, GestureSelect, rx)
			}
			if okY {
				gs.finish(AxisY1, GestureSelect, ry)
			}
			if st.prevX2Ok || st.prevY2Ok {
				rx2, ry2, okX2, okY2 := selectRanges(pr2, st.dragSelect, st.boxStart, st.boxCur)
				if okX2 && st.prevX2Ok {
					gs.finish(AxisX2, GestureSelect, rx2)
				}
				if okY2 && st.prevY2Ok {
					gs.finish(AxisY2, GestureSelect, ry2)
				}
			}
		} else {
			panEnded = true
		}
		st.dragging = false
		st.dragBox = false
		st.dragSelect = SelectNone
	}
	if flags.HasDoubleClicked() {
		// The range is the one End fits to; settle fills it in.
		fx, fy := locks.requestFit(&st.x, &st.y, true, true)
		if fx {
			gs.finish(AxisX1, GestureFit, st.x.rng)
		}
		if fy {
			gs.finish(AxisY1, GestureFit, st.y.rng)
		}
		if st.prevX2Ok || st.prevY2Ok {
			fx2, fy2 := locks2.requestFit(&st.x2, &st.y2, st.prevX2Ok, st.prevY2Ok)
			if fx2 {
				gs.finish(AxisX2, GestureFit, st.x2.rng)
			}
			if fy2 {
				gs.finish(AxisY2, GestureFit, st.y2.rng)
			}
		}
	}
	if flags.HasSecondaryClicked() && posOk && curOk {
		st.ctxOpen = true
		st.ctxSeq++
		st.ctxScreen = [2]float32{cur.OriginX + posX, cur.OriginY + posY}
	}

	// Wheel: egui delivers pinch/ctrl-wheel as Zoom and plain wheel as
	// ScrollY; ImPlot's convention is that the plain wheel zooms a plot, so
	// both fold into one multiplicative factor, anchored at the pointer.
	// Under WheelScrollsPane the plain wheel belongs to the surrounding pane.
	wheelX, wheelY := false, false
	wheelX2, wheelY2 := false, false
	zoom := float32(wheel.Zoom)
	if wheel.ScrollY != 0 && !st.prevWheelScrollsPane {
		zoom *= float32(math.Pow(1.1, float64(wheel.ScrollY)/40.0))
	}
	if zoom != 1.0 && zoom > 0 {
		ax, ay := wheel.HoverX, wheel.HoverY
		if isNaN32(ax) {
			ax = (w.x0 + w.x1) / 2
			ay = (w.y0 + w.y1) / 2
		}
		wx, wy := locks.zoom(&w, ax, ay, zoom)
		movedX, movedY = movedX || wx, movedY || wy
		wheelX, wheelY = wx, wy
		if st.prevX2Ok || st.prevY2Ok {
			wx2, wy2 := locks2.zoom(&w2, ax, ay, zoom)
			movedX2, movedY2 = movedX2 || wx2, movedY2 || wy2
			wheelX2, wheelY2 = wx2, wy2
		}
	}
	// Assign per axis: an axis no gesture moved is never written back, so it
	// keeps its exact range instead of accumulating a lossy round trip
	// through the transform on every frame the other axis is dragged.
	st.movedByHand = movedX || movedY || movedX2 || movedY2
	if movedX {
		a, b := pr.plotX(w.x0), pr.plotX(w.x1)
		st.x.rng = Range{math.Min(a, b), math.Max(a, b)}
		st.x.touched = true
	}
	if movedY {
		a, b := pr.plotY(w.y0), pr.plotY(w.y1)
		st.y.rng = Range{math.Min(a, b), math.Max(a, b)}
		st.y.touched = true
	}
	if movedX2 {
		a, b := pr2.plotX(w2.x0), pr2.plotX(w2.x1)
		st.x2.rng = Range{math.Min(a, b), math.Max(a, b)}
		st.x2.touched = true
	}
	if movedY2 {
		a, b := pr2.plotY(w2.y0), pr2.plotY(w2.y1)
		st.y2.rng = Range{math.Min(a, b), math.Max(a, b)}
		st.y2.touched = true
	}
	if wheelX || wheelY || wheelX2 || wheelY2 {
		gs.wheelStep(
			[axisCount]bool{wheelX, wheelY, wheelX2, wheelY2},
			[axisCount]Range{st.x.rng, st.y.rng, st.x2.rng, st.y2.rng},
			now,
		)
		c.RequestRepaintAfter(wheelQuiet.Seconds())
	}
	if panEnded {
		axes := st.allAxes()
		for a := range axisCount {
			if gs.panMoved[a] {
				gs.finish(AxisE(a), GesturePan, axes[a].rng)
			}
		}
		gs.panMoved = [axisCount]bool{}
	}
}

// SetupAxes names the primary axes (AxisX1, AxisY1) and sets their flags.
// Must precede the first item call, per the ImPlot protocol.
func (p *Plot) SetupAxes(xlabel string, ylabel string, xflags AxisFlags, yflags AxisFlags) *Plot {
	if p.warnIfLocked("SetupAxes") {
		return p
	}
	p.st.x.label, p.st.y.label = xlabel, ylabel
	p.st.x.flags, p.st.y.flags = xflags, yflags
	return p
}

// AxisE selects an axis for SetupAxis* calls, SetAxes/SetAxis, AxisLimits,
// and RangeGesture.
type AxisE uint8

const (
	AxisX1 AxisE = iota
	AxisY1
	AxisX2
	AxisY2
)

const axisCount = 4

// SetupAxisLimits sets an axis range. CondOnce applies only the first
// time this axis is active; CondAlways pins the axis every frame.
func (p *Plot) SetupAxisLimits(axis AxisE, vmin float64, vmax float64, cond Cond) *Plot {
	if p.warnIfLocked("SetupAxisLimits") {
		return p
	}
	p.activateAxis(axis)
	ax := p.st.axis(axis)
	inited := p.st.onceApplied
	switch axis {
	case AxisX2:
		inited = p.st.x2Inited
	case AxisY2:
		inited = p.st.y2Inited
	}
	if cond == CondAlways || !inited {
		ax.rng = sanitizeScaled(Range{vmin, vmax}, ax.scale)
		ax.hasRange = true
	}
	return p
}

// SetupAxisScale selects the axis scale (linear, time, log10, symlog).
// Like every Setup call it must precede the first item — and, like every
// Setup call, it holds for THIS frame only: an axis whose scale is not
// re-declared is linear again next frame. A caller toggling a log axis
// therefore states the choice, not the change.
func (p *Plot) SetupAxisScale(axis AxisE, scale ScaleE) *Plot {
	if p.warnIfLocked("SetupAxisScale") {
		return p
	}
	p.activateAxis(axis)
	p.st.axis(axis).scale = scale
	return p
}

// SetupAxisSymLog configures axis as ScaleSymLog with linear-core half-width
// linthresh > 0 (non-positive or non-finite defaults to 2). Per-frame Setup
// state; must precede the first item.
func (p *Plot) SetupAxisSymLog(axis AxisE, linthresh float64) *Plot {
	if p.warnIfLocked("SetupAxisSymLog") {
		return p
	}
	p.activateAxis(axis)
	ax := p.st.axis(axis)
	ax.scale = ScaleSymLog
	if !(linthresh > 0) || math.IsInf(linthresh, 0) || math.IsNaN(linthresh) {
		linthresh = defaultSymLogLinThresh
	}
	ax.symLogLinThresh = linthresh
	return p
}

// SetupEqualAspect enforces a 1:1 data-unit-per-pixel ratio between the x and
// y axes when both axes use ScaleLinear. The axis with more pixels per unit is
// widened symmetrically about its center (respecting AxisFlagsNoZoom) so
// geometric shapes such as circles and vectors are not stretched. Per-frame
// Setup state; must precede the first item.
func (p *Plot) SetupEqualAspect() *Plot {
	if p.warnIfLocked("SetupEqualAspect") {
		return p
	}
	p.equalAspect = true
	return p
}

// SetupLineResampling configures render-time peak-preserving M4 resampling for
// [Plot.Line] this frame (default ResampleModeAuto). Raw input slices remain
// untouched for auto-fit, hover readouts, and series labels. Per-frame Setup
// state; must precede the first item.
func (p *Plot) SetupLineResampling(mode ResampleModeE) *Plot {
	if p.warnIfLocked("SetupLineResampling") {
		return p
	}
	p.resampleMode = mode
	return p
}

// SetupAxisTimeZone sets the zone a ScaleTime axis is read in: its ticks
// fall on the zone's calendar boundaries (midnights, month starts; a day
// with a DST change is 23 or 25 hours long) and its tick labels, the hover
// readout and TagX/TagY print its wall-clock time, the latter two with the
// zone's abbreviation. A nil loc is UTC, the default. The values stay Unix
// seconds; only their reading changes. Other scales ignore it. Per-frame
// Setup state like the scale, and a house extension: upstream has a
// UseLocalTime flag, not a zone.
func (p *Plot) SetupAxisTimeZone(axis AxisE, loc *time.Location) *Plot {
	if p.warnIfLocked("SetupAxisTimeZone") {
		return p
	}
	p.activateAxis(axis)
	p.st.axis(axis).loc = loc
	return p
}

// SetupAxisLimitsConstraints clamps the axis's visible range inside
// [vmin, vmax] — upstream's SetupAxisLimitsConstraints. Pan and zoom
// cannot escape the constraint; a viewport wider than it is pulled in.
// Like all Setup state it is re-declared every frame.
func (p *Plot) SetupAxisLimitsConstraints(axis AxisE, vmin float64, vmax float64) *Plot {
	if p.warnIfLocked("SetupAxisLimitsConstraints") {
		return p
	}
	p.activateAxis(axis)
	ax := p.st.axis(axis)
	ax.consMin, ax.consMax, ax.consOk = vmin, vmax, true
	return p
}

// constrain pulls the range inside the axis's constraints, preserving
// the span when it fits and clamping to the full constraint otherwise.
func (ax *axisState) constrain() {
	ax.rng = ax.constrainRange(ax.rng)
}

// constrainRange is r pulled inside the axis's constraints, as constrain
// does to the visible range; r itself when there are none.
func (ax *axisState) constrainRange(r Range) Range {
	if !ax.consOk {
		return r
	}
	lo, hi := ax.consMin, ax.consMax
	if !(hi > lo) {
		return r
	}
	if r.Size() >= hi-lo {
		return Range{lo, hi}
	}
	if r.Min < lo {
		return Range{lo, lo + r.Size()}
	} else if r.Max > hi {
		return Range{hi - r.Size(), hi}
	}
	return r
}

// SetupAxisTicks replaces the axis's located ticks with caller-supplied
// major ticks (upstream's SetupAxisTicks): values in plot space with
// their labels, re-declared every frame like all Setup state. Ticks
// outside the visible range are dropped at render. An empty values
// slice restores the default locator.
func (p *Plot) SetupAxisTicks(axis AxisE, values []float64, labels []string) *Plot {
	if p.warnIfLocked("SetupAxisTicks") {
		return p
	}
	n := min(len(values), len(labels))
	if n > 0 {
		p.activateAxis(axis)
	}
	var dstPtr *[]tick
	switch axis {
	case AxisY1:
		dstPtr = &p.yCustomTicks
	case AxisX2:
		dstPtr = &p.x2CustomTicks
	case AxisY2:
		dstPtr = &p.y2CustomTicks
	default:
		dstPtr = &p.xCustomTicks
	}
	dst := (*dstPtr)[:0]
	for i := range n {
		dst = append(dst, tick{value: values[i], major: true, label: labels[i]})
	}
	*dstPtr = dst
	return p
}

// NoInputs disables every interaction surface of this plot for the
// frame — upstream's ImPlotFlags_NoInputs: no pan/zoom/box-zoom/fit
// gestures, no wheel capture (the wheel scrolls the surrounding pane
// instead), no clickable legend rows. For sparklines and other inert
// thumbnails. Callable any time before End.
func (p *Plot) NoInputs() *Plot {
	p.noInputs = true
	return p
}

// WheelScrollsPane leaves the plain wheel to the surrounding pane for the
// frame: it scrolls the page the plot sits in instead of zooming the plot.
// Pinch and Ctrl+wheel still zoom, and every other gesture stays. For plots
// stacked in a scrolling page, such as a dashboard's panels, where a wheel
// that zooms whichever plot the pointer crosses keeps the page from
// scrolling. Callable any time before End.
func (p *Plot) WheelScrollsPane() *Plot {
	p.wheelScrollsPane = true
	return p
}

// NoMouseText drops the hover readout in the plot's corner for the frame
// and keeps every interaction — upstream's ImPlotFlags_NoMouseText. For a
// plot that shows its own hover text (a callout, a line under the plot);
// HoverPlotPos still reports the position.
func (p *Plot) NoMouseText() *Plot {
	p.noMouseText = true
	return p
}

// NoLegend suppresses the legend for the frame even when labeled
// series exist — upstream's ImPlotFlags_NoLegend.
func (p *Plot) NoLegend() *Plot {
	p.noLegend = true
	return p
}

// LegendPlacementE says where a plot's legend goes — the location half of
// upstream's SetupLegend, narrowed to the placements a caller has asked for.
type LegendPlacementE uint8

const (
	// LegendInside is the default: a list over a corner of the plot area,
	// over the data — the corner where it covers the least of it, top-left
	// where several cover as little. The corner is kept from frame to frame
	// and given up only for a clearly emptier one.
	LegendInside LegendPlacementE = iota
	// LegendRight is a list to the right of the plot area, top-aligned with
	// it; the area narrows by the legend's width. Upstream's
	// Outside|East|North.
	LegendRight
	// LegendBelow lays the items out in a row under the x axis label,
	// wrapping onto further lines at the canvas width; the area gets shorter
	// by the legend's height. Upstream's Outside|South|Horizontal.
	LegendBelow
)

// SetupLegend places the legend. An outside placement takes its room from
// the plot area, so a long legend leaves less of it; MinBoxHeight does not
// count a legend below. Like every Setup call it holds for this frame only
// and must precede the first item.
func (p *Plot) SetupLegend(place LegendPlacementE) *Plot {
	if p.warnIfLocked("SetupLegend") {
		return p
	}
	p.legendPlace = place
	return p
}

// LegendCell is one value in a table legend's row: the text drawn and the
// number its row sorts by. NaN sorts last.
type LegendCell = legend.Cell //boxer:lint disable=CS008 reason="the legend package draws the cells and owns the type; a named copy here would have LegendCells convert every row's slice each frame, where it now keeps the caller's"

// MakeLegendCell is a LegendCell of text that sorts by value.
func MakeLegendCell(text string, value float64) LegendCell { return legend.MakeCell(text, value) }

// labelCells is one label's table legend cells.
type labelCells struct {
	label string
	cells []LegendCell
}

// SetupLegendTable draws the legend as a table: a header of columns, then
// per series a row of its swatch, its label and the cells LegendCells gave
// it, right-aligned. A row click toggles the series and a hover highlights
// it, as in the list; a header click sorts the rows by that column,
// ascending, then descending, then in declaration order (LegendSort).
// Below the plot the table takes at most a third of the canvas height, to
// the right at most half its width; rows past that are summed up in a
// "+N more" line and labels are shortened with "…". A house extension,
// after Grafana's table legend: upstream's legend is a list.
func (p *Plot) SetupLegendTable(columns ...string) *Plot {
	if p.warnIfLocked("SetupLegendTable") {
		return p
	}
	p.legendColumns = columns
	return p
}

// LegendCells gives the series under label its cells in a table legend, one
// per SetupLegendTable column; a series given none shows empty cells. The
// caller formats the text, so units and precision are its own. Callable any
// time before End; the cells hold for this frame. Data is not copied.
func (p *Plot) LegendCells(label string, cells ...LegendCell) *Plot {
	if p == nil {
		return p
	}
	for i := range p.legendCells {
		if p.legendCells[i].label == label {
			p.legendCells[i].cells = cells
			return p
		}
	}
	p.legendCells = append(p.legendCells, labelCells{label: label, cells: cells})
	return p
}

// cellsOf is the cells LegendCells gave label this frame.
func (p *Plot) cellsOf(label string) []LegendCell {
	for i := range p.legendCells {
		if p.legendCells[i].label == label {
			return p.legendCells[i].cells
		}
	}
	return nil
}

// LegendSort reports the table legend's sort: the 1-based column the rows
// are sorted by, 0 for the declaration order, and whether descending.
func (p *Plot) LegendSort() (column int, desc bool) {
	if p == nil || p.st == nil {
		return 0, false
	}
	return p.st.legendSort, p.st.legendSortDesc
}

// SetLegendSort sorts the table legend's rows by a 1-based column, 0 for
// the declaration order. Like SetSeriesHidden it is retained state: set it
// on a change (a dashboard's sortBy), not every frame, or it undoes the
// person's header clicks.
func (p *Plot) SetLegendSort(column int, desc bool) *Plot {
	if p == nil || p.st == nil {
		return p
	}
	p.st.legendSort, p.st.legendSortDesc = max(column, 0), desc && column > 0
	return p
}

// SeriesHidden reports whether the series under label is hidden — the state
// a click on its legend row toggles. A house extension: upstream keeps the
// flag on its item and exposes it only through the legend.
func (p *Plot) SeriesHidden(label string) bool {
	if p == nil || p.st == nil {
		return false
	}
	return p.st.hidden[label]
}

// SetSeriesHidden hides or shows the series under label, as a click on its
// legend row does. The flag is retained state, not a per-frame declaration:
// it holds until the person clicks the row or the caller sets it again, so
// a caller sets it on a change — restoring saved state, or from a legend it
// draws itself — and not every frame, which would undo the person's clicks.
// Callable any time before End; it applies to this frame.
func (p *Plot) SetSeriesHidden(label string, hidden bool) *Plot {
	if p == nil || p.st == nil {
		return p
	}
	if hidden {
		p.st.hidden[label] = true
	} else {
		delete(p.st.hidden, label)
	}
	return p
}

// FitNext requests a data re-fit of all active axes this frame — the
// programmatic double-click fit (upstream's SetNextAxesToFit, applied
// to the already-open plot). Drive it from a one-frame flag, e.g. a
// "Reset zoom" button clicked last frame.
func (p *Plot) FitNext() *Plot {
	for _, ax := range p.st.allAxes() {
		ax.fitNext = true
	}
	return p
}

// AxisLimits reports an axis's current visible range — upstream's
// GetPlotLimits, narrowed to one axis. It is the readback a caller needs to
// re-pin a range it derives from the plot area (a depth axis whose span is
// the area height over a fixed row height) without discarding the scroll
// position a pan has since put there.
//
// The range is this frame's if Setup has already run, and last frame's
// otherwise; ok is false until the plot has resolved a range once (or for a
// secondary axis that has never been active).
func (p *Plot) AxisLimits(axis AxisE) (vmin float64, vmax float64, ok bool) {
	if p == nil || p.st == nil || !p.st.initialized || int(axis) >= axisCount {
		return 0, 0, false // nil-safe for headless widget tests
	}
	if axis == AxisX2 && !p.st.x2Active && !p.st.x2Inited && !p.st.x2.hasRange {
		return 0, 0, false
	}
	if axis == AxisY2 && !p.st.y2Active && !p.st.y2Inited && !p.st.y2.hasRange {
		return 0, 0, false
	}
	ax := p.st.axis(axis)
	return ax.rng.Min, ax.rng.Max, true
}

// Clicked reports a primary click on the plot area, with the click position in
// primary (AxisX1, AxisY1) plot space — one frame behind, like every register
// read. Serves nearest-point selection on scatter clouds.
func (p *Plot) Clicked() (x float64, y float64, ok bool) {
	if p == nil || p.st == nil || !p.clickOk || !p.st.prevOk {
		return 0, 0, false
	}
	return p.st.prev.plotX(p.clickPos[0]), p.st.prev.plotY(p.clickPos[1]), true
}

// HoverPlotPos returns the pointer's primary (AxisX1, AxisY1) plot-space
// position while it is over the plot area (one-frame lag). ok is false when
// the pointer is elsewhere or the plot has not rendered yet.
func (p *Plot) HoverPlotPos() (x float64, y float64, ok bool) {
	if p == nil || p.st == nil {
		return 0, 0, false // nil-safe for headless widget tests
	}
	st := p.st
	if !st.hoverOk || !st.prevOk {
		return 0, 0, false
	}
	return st.prev.plotX(st.hoverPos[0]), st.prev.plotY(st.hoverPos[1]), true
}

func (p *Plot) warnIfLocked(fn string) bool {
	if p.setupLocked {
		log.Debug().Str("plot", p.title).Str("call", fn).
			Msg("implot: Setup call after the first item is ignored (protocol: Setup* before items)")
		return true
	}
	return false
}

func (p *Plot) warnIfEmitting(fn string) bool {
	if p.emitting {
		log.Debug().Str("plot", p.title).Str("call", fn).
			Msg("implot: item declaration during End emission is ignored (a Custom closure must only paint)")
		return true
	}
	return false
}

// Line declares a line series. The slices must be equal-length; NaN points
// split the line, as in ImPlot. Data is not copied — the slices must stay
// valid until End.
func (p *Plot) Line(label string, xs []float64, ys []float64) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindLine, label: label, xs: xs, ys: ys}, true, true)
	return p
}

// SetNextColor overrides the next declared item's series color (the color half
// of upstream ImPlot's SetNextLineStyle(col, weight)). It applies to the
// immediately following item declaration only; the legend swatch follows the
// override.
func (p *Plot) SetNextColor(colHex uint32) *Plot {
	p.nextColHex = colHex
	p.nextColOk = true
	return p
}

// SeriesColor is the palette color of the series under label. A label no
// item carries yet takes its slot now, so the items declared under it later
// share it: a decoration drawn beneath its series can be declared first,
// colored with SetNextColor. The empty label names no series; it reads the
// next free slot's color and takes no slot.
func (p *Plot) SeriesColor(label string) (colHex uint32) {
	if label == "" {
		return seriesColor(p.nextSlot)
	}
	return seriesColor(p.assignSlot(label))
}

// SetNextWeight overrides the next declared item's stroke weight (the weight
// half of upstream ImPlot's SetNextLineStyle(col, weight)).
func (p *Plot) SetNextWeight(weight float32) *Plot {
	p.nextWeight = weight
	return p
}

// SetNextOutline draws a ring of the given width, in the plot area's color,
// around each marker of the next declared Scatter, so that markers that
// overlap each other or a line stay apart to the eye. An outlined scatter is
// drawn after the frame's other series. The ring is drawn around
// MarkerCircle; other markers have none.
func (p *Plot) SetNextOutline(width float32) *Plot {
	p.nextOutline = width
	return p
}

// SetupSeriesSlot gives the series under label a palette slot of the
// caller's choosing, counted from 0, in place of the next free one in
// declaration order: a series that means the same in several plots then has
// the same color in each, whatever is drawn beside it. Labels may share a
// slot. The series without one take the slots no label was given, for as
// long as there are any. A Setup call: it goes before the first item. An
// empty label or a negative slot is ignored.
func (p *Plot) SetupSeriesSlot(label string, slot int) *Plot {
	if label == "" || slot < 0 || p.warnIfLocked("SetupSeriesSlot") {
		return p
	}
	if p.slotByLabel == nil {
		p.slotByLabel = make(map[string]int, 8)
	}
	p.slotByLabel[label] = slot
	p.fixedSlots = append(p.fixedSlots, slot)
	p.nextSlot = p.freeSlot(p.nextSlot)
	return p
}

// freeSlot is the first slot from s on whose color no SetupSeriesSlot label
// has; s itself where every color of the palette is given out.
func (p *Plot) freeSlot(s int) int {
	n := len(seriesPalette)
	for k := range n {
		if !slices.ContainsFunc(p.fixedSlots, func(f int) bool { return f%n == (s+k)%n }) {
			return s + k
		}
	}
	return s
}

// SetNextLineStyle overrides the next declared line-based item's stroke dash
// pattern (Line, Stairs, InfLinesV, InfLinesH, CovarianceEllipses,
// ConfidenceEllipse). Applies to the immediately following item declaration
// only.
func (p *Plot) SetNextLineStyle(style LineStyleE) *Plot {
	p.nextLineStyle = style
	return p
}

// takeNextStyle consumes the pending SetNext* overrides. Declarators that
// cannot use them (heatmap, pie, image) still consume, so a pending
// override never leaks onto a later item.
func (p *Plot) takeNextStyle() (colHex uint32, colOk bool, weight float32, lineStyle LineStyleE) {
	colHex, colOk, weight, lineStyle = p.nextColHex, p.nextColOk, p.nextWeight, p.nextLineStyle
	p.nextColHex, p.nextColOk, p.nextWeight, p.nextLineStyle = 0, false, 0, LineStyleSolid
	p.nextOutline = 0
	return
}

// assignSlot maps a label to its palette slot in first-declaration order.
// Same-label items share one slot (and one legend entry) — the upstream
// label→item registry semantics, which lets error bars decorate the series
// they belong to. Unlabeled items each consume a slot of their own.
func (p *Plot) assignSlot(label string) int {
	if label != "" {
		if s, ok := p.slotByLabel[label]; ok {
			return s
		}
	}
	s := p.nextSlot
	p.nextSlot = p.freeSlot(s + 1)
	if label != "" {
		if p.slotByLabel == nil {
			p.slotByLabel = make(map[string]int, 8)
		}
		p.slotByLabel[label] = s
	}
	return s
}

// legendIndices returns the index of each label's first declaration, in
// declaration order — one legend row per distinct label.
func legendIndices(series []seriesFrame) []int {
	idxs := make([]int, 0, len(series))
	seen := make(map[string]bool, len(series))
	for si := range series {
		l := series[si].label
		if l == "" || seen[l] {
			continue
		}
		seen[l] = true
		idxs = append(idxs, si)
	}
	return idxs
}

// legendGlyph is the shape of the legend key for label: that of the first
// item declared under it, error bars aside, which decorate the item that
// draws the points.
func legendGlyph(series []seriesFrame, label string) (glyph legend.GlyphE, marker MarkerE) {
	for i := range series {
		if series[i].label != label {
			continue
		}
		switch series[i].kind {
		case seriesKindErrV, seriesKindErrH:
			glyph = legend.GlyphLine
		case seriesKindLine, seriesKindStairs, seriesKindInfV, seriesKindInfH:
			return legend.GlyphLine, 0
		case seriesKindScatter:
			return legend.GlyphMarker, series[i].marker
		default:
			return legend.GlyphSwatch, 0
		}
	}
	return
}

func isNaN32(v float32) bool { return v != v }

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
