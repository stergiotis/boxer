// Package colorscale renders a value-axis legend for a colormap.Config — the
// same colormap type the scientific texture widgets (heatmapscroll) and treemap
// use. It is a semi-retained widget (ADR-0267): New binds it to a Config and
// its [Options], Render draws it once per frame and returns its [Events], and
// the object keeps the tick layout and label measurements between frames.
// Pass one Config to colorscale.New and to whatever renders the data (a
// treemap via treemap.ContinuousColoringFromMap + its Config(), or a heatmap) so
// the visualization and its legend stay in sync automatically.
//
// Rendering: gradient strip + tick marks + numeric labels. Ticks are
// produced by finddivisions — Talbot with a NotationScorer for linear
// colormaps so labels that would touch are passed over, or TalbotLogarithmic
// for log colormaps — and lie inside the colormap's range. Labels are written
// in the notation finddivisions gives every axis (ADR-0423 SD5): one unit
// letter for a linear scale, the letter of its own magnitude for each label
// of a log one.
//
// Interaction: when the pointer is over the gradient, the widget reports
// the hovered colormap value (Events.Hover, and HoveredValue between
// frames) and paints a white vertical marker at the next frame. One-frame lag is a
// consequence of the paint/canvas/fetch ordering.
package colorscale

import (
	"fmt"
	"math"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// OrientationE selects the scale's primary axis: a horizontal gradient with tick
// marks and labels below it (the default), or a vertical gradient (max at the top)
// with tick marks and labels to its right — the conventional colorbar legend.
type OrientationE uint8

const (
	OrientationHorizontal OrientationE = iota
	OrientationVertical
)

// TickerE selects the finddivisions algorithm used to pick tick positions.
//
// All three support linear and log colormaps. For log colormaps, Heckbert and
// Nelder — which are linear-only algorithms — are run in log10 space and their
// tick values are exp-transformed back, so they align with the gradient (e.g.
// Heckbert on 1..1000 yields labels like 1, 3.16, 10, 31.6, 100, 316, 1000).
// Talbot has a dedicated logarithmic variant that returns clean powers of 10.
type TickerE uint8

const (
	// TickerAuto, the zero value, picks per orientation: Talbot for a
	// horizontal scale, Heckbert for a vertical one (the Talbot legibility
	// scorer penalizes label width, but a vertical axis is constrained by
	// label height, so the width model overcrowds it).
	TickerAuto TickerE = iota
	// TickerTalbot runs Talbot's extended-Wilkinson algorithm with a
	// NotationScorer that rejects overlapping labels, producing
	// legible, range-aware ticks. The horizontal default.
	TickerTalbot
	// TickerHeckbert runs the classic Heckbert (Graphics Gems I) algorithm.
	// Fast, no scorer, ticks are multiples of 1/2/5 × 10ⁿ.
	TickerHeckbert
	// TickerNelder runs Nelder's 1976 scaling algorithm with a nice-number
	// step table. Fast, no scorer, slightly different aesthetic from
	// Heckbert (can pick 1.2/1.6/2.5 step multiples).
	TickerNelder
)

// String returns a short human label, used by demos and logs.
func (inst TickerE) String() string {
	switch inst {
	case TickerAuto:
		return "auto"
	case TickerTalbot:
		return "Talbot"
	case TickerHeckbert:
		return "Heckbert"
	case TickerNelder:
		return "Nelder"
	}
	return fmt.Sprintf("TickerE(%d)", uint8(inst))
}

// Package-level defaults exposed as vars so callers can globally tweak.
var (
	// DefaultSize is the default widget size [w, h] in logical pixels (horizontal orientation).
	DefaultSize = [2]float32{500, 40}
	// DefaultSizeVertical is the default widget size [w, h] for vertical orientation:
	// a narrow strip tall enough to serve as a colorbar legend beside a heatmap.
	DefaultSizeVertical = [2]float32{64, 320}
	// DefaultDesiredTicks is the default tick-count target passed to the chosen TickerE.
	DefaultDesiredTicks = 6
	// DefaultFontSize is the default tick-label font size in logical pixels.
	DefaultFontSize = float32(10)
	// DefaultBg is the default background fill colour (RGBA, 0xRRGGBBAA). Sourced
	// from the IDS neutral spine (ADR-0031 §SD4): NeutralBgSurface — the
	// raised-card/window tier that sibling widget canvases (timeline, treemap,
	// gauge) paint — so a standalone colorscale reads as a surface, not a near-
	// black rectangle. A host that embeds the scale as panel-tier chrome (e.g.
	// the spectrumdisplay colorbar) overrides this via Options.Bg so the composite
	// reads as one surface (ADR-0091 §Update 2026-06-21).
	DefaultBg = styletokens.NeutralBgSurface.AsHex()
	// DefaultTickColor is the default tick-mark stroke colour (RGBA). It and
	// the two below are neutrals of the running theme, like DefaultBg which
	// they are drawn on: styletokens settles the theme before this package
	// is initialised, so a copy taken here has it.
	DefaultTickColor = styletokens.NeutralTextSecondary.AsHex()
	// DefaultLabelColor is the default tick-label text colour (RGBA).
	DefaultLabelColor = styletokens.NeutralTextPrimary.AsHex()
	// DefaultBorderColor is the default outer border stroke colour (RGBA).
	DefaultBorderColor = styletokens.NeutralBorderFaint.AsHex()
)

// Options configures a ColorScale (ADR-0267 W11). Every zero value is the
// default; the widget re-reads [ColorScale.Opts] on every Render, so a change
// is an assignment.
type Options struct {
	// LabelFormat writes the tick labels in place of the shared notation;
	// nil takes that. Such labels are what the tick search measures.
	// Assigning another function to a live scale does not by itself lay it
	// out again.
	LabelFormat func(float64) string
	// DesiredTicks hints at the tick count the ticker should aim for; zero
	// (and anything below 2) takes [DefaultDesiredTicks]. The algorithm may
	// produce slightly more or fewer depending on the range.
	DesiredTicks int
	// Width and Height are the widget's logical-pixel size. Zero takes the
	// orientation's default: [DefaultSize] horizontal, [DefaultSizeVertical]
	// vertical. A horizontal scale is never lower than its numbers need,
	// about 26 points: a smaller Height is raised to that.
	Width, Height float32
	// Bg is the background fill colour (RGBA, 0xRRGGBBAA) painted behind the
	// gradient and the tick/label margins; zero takes [DefaultBg]
	// (NeutralBgSurface, the standalone surface tier). A host embedding the
	// scale as panel-tier chrome — spectrumdisplay's colorbar — passes its own
	// chrome colour so the embedded legend and the surrounding panel read as
	// one surface rather than two darks.
	Bg uint32
	// Orientation selects horizontal (the default) or vertical layout.
	Orientation OrientationE
	// Ticker selects the tick-placement algorithm; [TickerAuto] picks per
	// orientation.
	Ticker TickerE
	// UniformBands, when true and the bound colormap uses explicit non-uniform
	// Boundaries, renders every discrete band at equal visual width (or height)
	// instead of spacing band edges proportionally to their data values.
	UniformBands bool
}

// HoverInfo reports the colormap value currently under the pointer.
// Ok=false when the pointer is not over the widget.
type HoverInfo struct {
	Value float64
	PxX   float32 // hover pixel along the axis (horizontal orientation)
	PxY   float32 // hover pixel along the axis (vertical orientation)
	Ok    bool
}

// ColorScale is a passive value-legend widget rendered as a gradient
// strip + tick axis: a semi-retained widget (ADR-0267) that keeps its tick
// layout and label measurements across frames. Construct with New and call
// Render once per frame.
type ColorScale struct {
	ids             *c.WidgetIdStack
	cmap            *colormap.Config
	scopeKey        string
	cachedTickFracs []float64
	cachedAxis      finddivisions.AxisLayout
	// Opts is re-read on every Render; a change is an assignment.
	Opts Options
	// Hover state: filled from the R24 canvas-pointer row (keyed by this
	// widget's canvas id) after the PaintCanvas each frame; the marker is
	// drawn ONE FRAME LATER (since the canvas has already been flushed).
	// One-frame lag is imperceptible for a live pointer indicator.
	lastHover HoverInfo

	// Cached tick layout, recomputed only when an input that affects the
	// scorer output changes: range (min,max), widget width, desiredTicks,
	// or discrete band configuration.
	cachedMin, cachedMax, cachedWidth float64
	cachedLinThresh                   float64
	cachedBoundsHash                  uint64
	cachedTicks                       int
	desiredTicks                      int
	// The effective values Opts resolves to each frame (see resolve).
	width             float32
	height            float32
	fontSize          float32
	bgColor           uint32
	tickColor         uint32
	labelColor        uint32
	borderColor       uint32
	cachedBins        uint16
	orientation       OrientationE
	ticker            TickerE
	cachedTicker      TickerE
	cachedScale       colormap.ScaleE
	cachedOrientation OrientationE
	cachedUniform     bool
	cachedExact       bool // whether the host's font widths were known
	cachedValid       bool
}

// Events is what one Render reports.
type Events struct {
	// Hover is the colormap value under the pointer, Ok false when the
	// pointer is not over the widget. One frame old, like every canvas
	// readback.
	Hover HoverInfo
}

// New constructs a ColorScale bound to cm, scoped under scopeKey on ids
// (unique among instances sharing the stack). Panics on nil ids or cm, or an
// empty scopeKey.
func New(ids *c.WidgetIdStack, scopeKey string, cm *colormap.Config, opts Options) *ColorScale {
	if ids == nil {
		panic("colorscale: New requires a non-nil ids stack")
	}
	if scopeKey == "" {
		panic("colorscale: New requires a non-empty scopeKey")
	}
	if cm == nil {
		panic("colorscale: New requires a non-nil Colormap")
	}
	inst := &ColorScale{
		Opts:        opts,
		ids:         ids,
		scopeKey:    scopeKey,
		cmap:        cm,
		fontSize:    DefaultFontSize,
		tickColor:   DefaultTickColor,
		labelColor:  DefaultLabelColor,
		borderColor: DefaultBorderColor,
	}
	inst.resolve()
	return inst
}

// resolve turns Opts into the frame's effective values: orientation-dependent
// size and ticker defaults, the default
// background.
func (inst *ColorScale) resolve() {
	o := inst.Opts
	inst.orientation = o.Orientation
	inst.width, inst.height = o.Width, o.Height
	if inst.width <= 0 || inst.height <= 0 {
		if inst.orientation == OrientationVertical {
			inst.width, inst.height = DefaultSizeVertical[0], DefaultSizeVertical[1]
		} else {
			inst.width, inst.height = DefaultSize[0], DefaultSize[1]
		}
	}
	if inst.orientation == OrientationHorizontal {
		inst.height = max(inst.height, inst.minHeight())
	}
	inst.desiredTicks = o.DesiredTicks
	if inst.desiredTicks < 2 {
		inst.desiredTicks = DefaultDesiredTicks
	}
	inst.ticker = o.Ticker
	if inst.ticker == TickerAuto {
		inst.ticker = TickerTalbot
		if inst.orientation == OrientationVertical {
			inst.ticker = TickerHeckbert
		}
	}
	inst.bgColor = o.Bg
	if inst.bgColor == 0 {
		inst.bgColor = DefaultBg
	}
}

// Colormap returns the colormap.Config this scale is bound to.
func (inst *ColorScale) Colormap() *colormap.Config { return inst.cmap }

// HoveredValue returns the colormap value under the pointer as of the most
// recent Render. The returned ok is false when the pointer is not over the
// widget. State is one frame old relative to the latest mouse position.
func (inst *ColorScale) HoveredValue() HoverInfo { return inst.lastHover }

// canvasCursor reads this widget's R24 canvas-pointer row: the pointer in
// canvas-relative coordinates, NaN when it is not over the canvas. R24 is
// keyed per canvas id, so the readback survives other canvases rendering
// in the same frame — the single-slot R14 register this widget read
// before was last-canvas-wins, which blinded the hover whenever another
// canvas-bearing widget (an implot plot, a treemap) was visible. Must be
// called inside the Render id scope so the derived id matches the
// PaintCanvas above it; prepare+Derive is deterministic and does not
// consume id-stack state.
func (inst *ColorScale) canvasCursor() (hx float32, hy float32) {
	hx = float32(math.NaN())
	hy = hx
	if cur, ok := c.CurrentApplicationState.StateManager.GetCanvasCursor(
		widgethandle.Make(inst.ids.PrepareStr("canvas").Derive())); ok {
		hx, hy = cur.PosX, cur.PosY
	}
	return
}

// Render emits the widget inside the current Ui and reports the hover. Wraps
// its body in c.IdScope(scopeKey) so multiple instances sharing the same
// WidgetIdStack don't collide on painter-canvas ids.
func (inst *ColorScale) Render() (ev Events) {
	inst.resolve()
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		if inst.orientation == OrientationVertical {
			inst.renderVertical()
		} else {
			inst.renderHorizontal()
		}
	}
	ev.Hover = inst.lastHover
	return
}

const (
	tickMarkH    float32 = 5
	gradientGapY float32 = 1 // separation between gradient and tick marks
	labelGapY    float32 = 2 // separation between tick marks and labels
	// minGradientH is the least height of the gradient.
	minGradientH float32 = 6
)

// minHeight is the lowest a horizontal scale is drawn: a thin gradient, the
// tick marks and a line of numbers. Lower, the numbers would be cut off, and a
// scale without them says nothing.
func (inst *ColorScale) minHeight() float32 {
	labelH := textmetrics.FontOf(textmetrics.Proportional(inst.fontSize)).RowHeight(1)
	return minGradientH + gradientGapY + tickMarkH + labelGapY + labelH
}

// horizontalRows places the three rows of a horizontal scale: the gradient
// over the upper 55 % of the height, the tick marks below it and the labels
// below those. Where a line of labels needs more than what that leaves, the
// gradient gives it up.
func (inst *ColorScale) horizontalRows() (gradientH, tickY1, labelY float32) {
	below := gradientGapY + tickMarkH + labelGapY
	labelH := textmetrics.FontOf(textmetrics.Proportional(inst.fontSize)).RowHeight(1)
	gradientH = max(min(inst.height*0.55, inst.height-below-labelH), minGradientH)
	tickY1 = gradientH + gradientGapY + tickMarkH
	return gradientH, tickY1, tickY1 + labelGapY
}

func (inst *ColorScale) renderHorizontal() {
	cm := inst.cmap
	minVal, maxVal := cm.Range()
	axis := inst.ensureAxis(minVal, maxVal, float64(inst.width))

	gradientH, tickY1, labelY := inst.horizontalRows()

	// --- Paint gradient or discrete bands.
	if cm.IsDiscrete() {
		k := cm.BandCount()
		uniform := inst.Opts.UniformBands
		hasBounds := !uniform && cm.HasValidBoundaries()
		xPrev := float32(0)
		for j := range k {
			xNext := float32(bandFractionWith(cm, j+1, k, hasBounds)) * inst.width
			c.PaintRectFilled(xPrev, 0, xNext+0.5, gradientH, 0, color.Hex(cm.BandColor(j))).Send()
			xPrev = xNext
		}
		xPrev = 0
		xCur := float32(bandFractionWith(cm, 1, k, hasBounds)) * inst.width
		for j := 1; j < k; j++ {
			xNext := float32(bandFractionWith(cm, j+1, k, hasBounds)) * inst.width
			if min(xCur-xPrev, xNext-xCur) >= 4 {
				c.PaintLine(xCur, 0, xCur, gradientH, color.Hex(inst.borderColor), styletokens.StrokeHair).Send()
			}
			xPrev, xCur = xCur, xNext
		}
	} else {
		const steps = 128
		stepW := inst.width / float32(steps)
		for i := range steps {
			t := float64(i) / float64(steps-1)
			rgba := cm.At(sampleAtNormalized(cm, t))
			x := float32(i) * stepW
			c.PaintRectFilled(x, 0, x+stepW+0.5, gradientH, 0, color.Hex(rgba)).Send()
		}
	}

	// --- Gradient border.
	c.PaintRectStroke(0, 0, inst.width, gradientH, 0, color.Hex(inst.borderColor), styletokens.StrokeHair).Send()

	// --- Tick marks + labels. Labels are center-anchored, except within an
	// `edgeGuard` px of the left/right edges where we switch to left/right
	// anchor so the text doesn't clip the widget boundary.
	const edgeGuard float32 = 12
	for i, tickVal := range axis.TickValues {
		tickLabel := axis.TickLabels[i]
		px := float32(inst.tickFraction(i, tickVal)) * inst.width
		c.PaintLine(px, gradientH, px, tickY1, color.Hex(inst.tickColor), 1.0).Send()
		var anchorH uint8 = 1
		switch {
		case px < edgeGuard:
			anchorH = 0
		case px > inst.width-edgeGuard:
			anchorH = 2
		}
		c.PaintText(px, labelY, anchorH, 0 /*anchorV=top*/, tickLabel, inst.fontSize, color.Hex(inst.labelColor)).Send()
	}

	// --- Hover marker: a thick vertical line at last frame's hover x.
	// One-frame lag is a consequence of the paint/canvas/fetch ordering;
	// imperceptible for pointer tracking.
	if inst.lastHover.Ok {
		hx := inst.lastHover.PxX
		if hx < 0 {
			hx = 0
		}
		if hx > inst.width {
			hx = inst.width
		}
		c.PaintLine(hx, 0, hx, tickY1+1, color.Hex(styletokens.NeutralTextExtreme.AsHex()), 2.0).Send()
	}

	// Flush the frame's accumulated paint commands into an egui-allocated
	// canvas. PaintCanvas allocates (width, height) in the parent Ui's
	// current layout cursor — so the scale flows naturally between whatever
	// the caller emitted before and after. The canvas stamps a per-id R24
	// pointer row read back below.
	c.PaintCanvas(inst.ids.PrepareStr("canvas"), inst.width, inst.height).
		Background(color.Hex(inst.bgColor)).
		Send()

	// Read the canvas's pointer state from the StateManager cache
	// (populated last frame by Sync) and translate it to a colormap
	// value. Store for next frame's marker and fire the optional
	// callback. Reads cache rather than inline-fetching because inline
	// fetches inside deferred-block captures (e.g. dock.Tab bodies)
	// buffer instead of flushing and deadlock the render loop.
	hx, _ := inst.canvasCursor()
	hover := HoverInfo{}
	if !math.IsNaN(float64(hx)) && hx >= 0 && hx <= inst.width {
		t := float64(hx) / float64(inst.width)
		hover.PxX = hx
		hover.Value = hoverValueAt(cm, t, inst.Opts.UniformBands)
		hover.Ok = true
	}
	inst.lastHover = hover
}

// renderVertical mirrors renderHorizontal with the axes transposed: a gradient
// strip down the left (max at the top, the conventional colorbar), tick marks in a
// column to its right, labels to the right of those, and a horizontal hover marker.
func (inst *ColorScale) renderVertical() {
	cm := inst.cmap
	minVal, maxVal := cm.Range()
	axis := inst.ensureAxis(minVal, maxVal, float64(inst.height))

	// Layout: gradient strip on the left; a tickMarkW-wide tick column to its
	// right; labels fill the remaining width.
	const (
		tickMarkW    float32 = 5
		gradientGapX float32 = 1
	)
	gradientW := inst.width * 0.30
	if gradientW < 10 {
		gradientW = 10
	}
	tickX1 := gradientW + gradientGapX + tickMarkW
	labelX := tickX1 + 2

	// --- Paint gradient or discrete bands, max at top.
	if cm.IsDiscrete() {
		k := cm.BandCount()
		uniform := inst.Opts.UniformBands
		hasBounds := !uniform && cm.HasValidBoundaries()
		yBot := inst.height
		for j := range k {
			yTop := float32(1-bandFractionWith(cm, j+1, k, hasBounds)) * inst.height
			c.PaintRectFilled(0, yTop, gradientW, yBot+0.5, 0, color.Hex(cm.BandColor(j))).Send()
			yBot = yTop
		}
		yPrev := inst.height
		yCur := float32(1-bandFractionWith(cm, 1, k, hasBounds)) * inst.height
		for j := 1; j < k; j++ {
			yNext := float32(1-bandFractionWith(cm, j+1, k, hasBounds)) * inst.height
			if min(yPrev-yCur, yCur-yNext) >= 4 {
				c.PaintLine(0, yCur, gradientW, yCur, color.Hex(inst.borderColor), styletokens.StrokeHair).Send()
			}
			yPrev, yCur = yCur, yNext
		}
	} else {
		const steps = 128
		stepH := inst.height / float32(steps)
		for i := range steps {
			t := float64(i) / float64(steps-1)         // 0 at the top
			rgba := cm.At(sampleAtNormalized(cm, 1-t)) // top=max, bottom=min
			y := float32(i) * stepH
			c.PaintRectFilled(0, y, gradientW, y+stepH+0.5, 0, color.Hex(rgba)).Send()
		}
	}

	// --- Gradient border.
	c.PaintRectStroke(0, 0, gradientW, inst.height, 0, color.Hex(inst.borderColor), styletokens.StrokeHair).Send()

	// --- Tick marks + labels. Labels are vertically center-anchored, except within
	// edgeGuard px of the top/bottom edges where we switch to top/bottom anchor so the
	// text doesn't clip the boundary.
	const edgeGuard float32 = 8
	for i, tickVal := range axis.TickValues {
		tickLabel := axis.TickLabels[i]
		py := float32(1-inst.tickFraction(i, tickVal)) * inst.height // top=max, bottom=min
		c.PaintLine(gradientW, py, tickX1, py, color.Hex(inst.tickColor), 1.0).Send()
		var anchorV uint8 = 1 // center
		switch {
		case py < edgeGuard:
			anchorV = 0 // top
		case py > inst.height-edgeGuard:
			anchorV = 2 // bottom
		}
		c.PaintText(labelX, py, 0 /*anchorH=left*/, anchorV, tickLabel, inst.fontSize, color.Hex(inst.labelColor)).Send()
	}

	// --- Hover marker: a thick horizontal line at last frame's hover y (one-frame
	// lag, as in renderHorizontal).
	if inst.lastHover.Ok {
		hy := inst.lastHover.PxY
		if hy < 0 {
			hy = 0
		}
		if hy > inst.height {
			hy = inst.height
		}
		c.PaintLine(0, hy, tickX1, hy, color.Hex(styletokens.NeutralTextExtreme.AsHex()), 2.0).Send()
	}

	// Flush the accumulated paint into an egui-allocated canvas (see
	// renderHorizontal for the cache-read rationale).
	c.PaintCanvas(inst.ids.PrepareStr("canvas"), inst.width, inst.height).
		Background(color.Hex(inst.bgColor)).
		Send()

	_, hy := inst.canvasCursor()
	hover := HoverInfo{}
	if !math.IsNaN(float64(hy)) && hy >= 0 && hy <= inst.height {
		t := float64(hy) / float64(inst.height) // 0 at the top
		hover.PxY = hy
		hover.Value = hoverValueAt(cm, 1-t, inst.Opts.UniformBands) // top=max
		hover.Ok = true
	}
	inst.lastHover = hover
}

func (inst *ColorScale) tickFraction(i int, tickVal float64) float64 {
	if i < len(inst.cachedTickFracs) {
		return inst.cachedTickFracs[i]
	}
	if inst.cmap.Scale == colormap.ScaleDbE {
		lo, hi := inst.cmap.Range()
		span := hi - lo
		if !(span > 0) || math.IsInf(span, 0) {
			return 0
		}
		f := (tickVal - lo) / span
		if !(f > 0) {
			return 0
		}
		if f > 1 {
			return 1
		}
		return f
	}
	return inst.cmap.Normalize(tickVal)
}

// ensureAxis returns the cached tick layout, recomputing it only when an input that
// affects tick selection changes: range (min,max), scale/linthresh, discrete
// bands/boundaries/uniformity, orientation, axis length, desiredTicks, ticker,
// or the arrival of the host's own font widths.
func (inst *ColorScale) ensureAxis(minVal, maxVal, axisLen float64) finddivisions.AxisLayout {
	scale := inst.cmap.Scale
	lt := inst.cmap.EffectiveLinThresh()
	exact := textmetrics.HasMeasurer()
	bins := inst.cmap.Bins
	boundsHash := hashBoundaries(inst.cmap.Boundaries)
	uniform := inst.Opts.UniformBands
	orient := inst.orientation
	if !inst.cachedValid ||
		inst.cachedScale != scale ||
		(scale == colormap.ScaleSymLogE && inst.cachedLinThresh != lt) ||
		inst.cachedBins != bins ||
		inst.cachedBoundsHash != boundsHash ||
		inst.cachedUniform != uniform ||
		inst.cachedOrientation != orient ||
		inst.cachedExact != exact ||
		inst.cachedMin != minVal ||
		inst.cachedMax != maxVal ||
		inst.cachedWidth != axisLen ||
		inst.cachedTicks != inst.desiredTicks ||
		inst.cachedTicker != inst.ticker {
		if inst.cmap.IsDiscrete() {
			inst.cachedAxis, inst.cachedTickFracs = inst.computeDiscreteAxis(minVal, maxVal, axisLen)
		} else {
			inst.cachedAxis = inst.labelled(inst.computeAxis(minVal, maxVal, axisLen), minVal, maxVal)
			inst.cachedTickFracs = nil
		}
		inst.cachedScale, inst.cachedLinThresh, inst.cachedExact = scale, lt, exact
		inst.cachedBins, inst.cachedBoundsHash, inst.cachedUniform = bins, boundsHash, uniform
		inst.cachedOrientation = orient
		inst.cachedMin = minVal
		inst.cachedMax = maxVal
		inst.cachedWidth = axisLen
		inst.cachedTicks = inst.desiredTicks
		inst.cachedTicker = inst.ticker
		inst.cachedValid = true
	}
	return inst.cachedAxis
}

// logSignificant is the number of significant digits of a label on a log
// scale, whose ticks may stand at the root of ten: "31.6".
const logSignificant = 3

// labelled drops the ticks outside the range, which the fitted searches place
// where they round a range outward and the gradient has no place for, and
// writes the labels of the others.
func (inst *ColorScale) labelled(axis finddivisions.AxisLayout, min, max float64) finddivisions.AxisLayout {
	kept := make([]float64, 0, len(axis.TickValues))
	var keptLabels []string
	preserveLabels := inst.Opts.LabelFormat == nil &&
		inst.cmap.Scale == colormap.ScaleSymLogE &&
		len(axis.TickLabels) == len(axis.TickValues)
	if preserveLabels {
		keptLabels = make([]string, 0, len(axis.TickLabels))
	}
	slack := (max - min) * 1e-9
	if inst.cmap.IsLog() {
		slack = min * 1e-9
	}
	for i, v := range axis.TickValues {
		if v >= min-slack && v <= max+slack {
			kept = append(kept, v)
			if preserveLabels {
				keptLabels = append(keptLabels, axis.TickLabels[i])
			}
		}
	}
	if len(kept) == 0 {
		kept = append(kept, min, max)
		preserveLabels = false
	}
	axis.TickValues = kept
	switch {
	case inst.Opts.LabelFormat != nil:
		axis.TickLabels = labelsOf(kept, inst.Opts.LabelFormat)
	case preserveLabels:
		axis.TickLabels = keptLabels
	case inst.cmap.IsLog() || inst.cmap.Scale == colormap.ScaleSymLogE:
		axis.Notation = finddivisions.UnitsCount.Each(logSignificant)
		axis.TickLabels = labelsOf(kept, axis.Notation.Text)
	default:
		axis.Notation, axis.TickLabels = finddivisions.NotateTicks(kept, finddivisions.UnitsCount)
	}
	return axis
}

func labelsOf(ticks []float64, format func(float64) string) (labels []string) {
	labels = make([]string, len(ticks))
	for i, v := range ticks {
		labels[i] = format(v)
	}
	return
}

// notator is how the tick search takes the labels to be written.
func (inst *ColorScale) notator() finddivisions.NotatorI {
	if format := inst.Opts.LabelFormat; format != nil {
		return finddivisions.NotatorFunc(func(v float64, _ int) string { return format(v) })
	}
	return finddivisions.UnitsCount
}

// tickMeasurer gives the tick search the widths the labels are drawn with. It
// takes the canvas's points as they are, hence the 72 dpi below.
type tickMeasurer struct{}

// MeasureSingleLine implements finddivisions.TextMeasurerI.
func (tickMeasurer) MeasureSingleLine(s string, fontSizePt float64, _ float64) float64 {
	return float64(textmetrics.Width(s, textmetrics.Proportional(float32(fontSizePt))))
}

// computeAxis picks the best tick layout for the current colormap using the
// currently selected TickerE. axisLen is the axis length in pixels (width for
// horizontal, height for vertical), used by the Talbot legibility scorer. On
// failure any path falls back to a two-tick endpoint axis and logs a warning
// (validation policy: log + safe default).
func (inst *ColorScale) computeAxis(min, max, axisLen float64) finddivisions.AxisLayout {
	if !axisRangeResolvable(min, max) {
		// Degenerate / float-unresolvable range: a zero-or-reversed span, a
		// non-finite endpoint, or a span so small relative to its magnitude that
		// it is a single value at float64 resolution (e.g. a uint64 id/hash
		// column near 2^63 where every row is ~equal). No ticker can place
		// meaningful interior ticks there, and the Talbot search would probe
		// sub-ULP steps whose offset/count loops cannot advance — a hang. An
		// endpoints-only axis is the honest, always-terminating result.
		return endpointsAxis(min, max)
	}
	switch inst.cmap.Scale {
	case colormap.ScaleSymLogE:
		return inst.computeAxisSymLog(min, max, axisLen)
	case colormap.ScaleSqrtE:
		return inst.computeAxisSqrt(min, max)
	}
	switch inst.ticker {
	case TickerHeckbert:
		return inst.computeAxisHeckbert(min, max)
	case TickerNelder:
		return inst.computeAxisNelder(min, max)
	default:
		return inst.computeAxisTalbot(min, max, axisLen)
	}
}

func (inst *ColorScale) computeAxisSymLog(min, maxVal, axisLen float64) finddivisions.AxisLayout {
	spacing := axisLen / float64(max(inst.desiredTicks-1, 1))
	opts := finddivisions.SymLogViewportOptions{
		ViewportOptions: finddivisions.ViewportOptions{
			AxisLengthPx: axisLen,
			SpacingPx:    spacing,
			Weights:      finddivisions.ViewportDensityOnly,
			Notator:      inst.notator(),
			Measurer:     tickMeasurer{},
			FontSizePt:   float64(inst.fontSize),
			Dpi:          72,
			LabelGapPx:   4,
		},
	}
	if inst.orientation == OrientationVertical {
		opts.LabelExtentPx = float64(inst.fontSize) * 1.2
		opts.LabelGapPx = 2
	}
	res := finddivisions.ViewportSymLog(min, maxVal, inst.cmap.EffectiveLinThresh(), opts, finddivisions.SymLogAxisLayout{})
	if len(res.TickValues) == 0 {
		return endpointsAxis(min, maxVal)
	}
	return res.AxisLayout
}

func (inst *ColorScale) computeAxisSqrt(min, maxVal float64) finddivisions.AxisLayout {
	if !(min >= 0 && maxVal > min) {
		return endpointsAxis(min, maxVal)
	}
	sMin, sMax := math.Sqrt(min), math.Sqrt(maxVal)
	ax, err := finddivisions.Heckbert(sMin, sMax, inst.desiredTicks)
	if err != nil {
		return endpointsAxis(min, maxVal)
	}
	slack := (sMax - sMin) * 1e-9
	vals := make([]float64, 0, len(ax.TickValues))
	for _, sv := range ax.TickValues {
		if sv < sMin-slack || sv > sMax+slack || sv < 0 {
			continue
		}
		vals = append(vals, sv*sv)
	}
	if len(vals) == 0 {
		return endpointsAxis(min, maxVal)
	}
	ax.TickValues = vals
	ax.DataMin, ax.DataMax = min, maxVal
	ax.ViewMin, ax.ViewMax = min, maxVal
	return ax
}

// axisRangeResolvable reports whether [min,max] has a finite, positive span wide
// enough — relative to its magnitude — for a tick search to resolve interior
// steps. Below ~2^-40 of the magnitude the span is effectively a single value at
// float64 resolution: candidate steps round to no-ops and the Talbot offset /
// count loops can spin without advancing (a hang). The 2^-40 cut sits ~2^13
// above the ~2^-53 magnitude at which the loops actually stall, so it rejects
// only ranges that already read as a single value.
func axisRangeResolvable(min, max float64) bool {
	if math.IsNaN(min) || math.IsNaN(max) || math.IsInf(min, 0) || math.IsInf(max, 0) {
		return false
	}
	span := max - min
	if span <= 0 {
		return false
	}
	mag := math.Max(math.Abs(min), math.Abs(max))
	return mag == 0 || span > mag*0x1p-40
}

// computeAxisTalbot uses Talbot + NotationScorer for linear colormaps and
// TalbotLogarithmic for log colormaps.
func (inst *ColorScale) computeAxisTalbot(min, max, axisLen float64) finddivisions.AxisLayout {
	if inst.cmap.IsLog() {
		// TalbotLogarithmic calls the inner Talbot with the supplied opts
		// (only Qs is overwritten internally). Without populated Weights
		// the scorer returns 0 for every candidate, and the algorithm
		// picks an arbitrary — possibly out-of-range — tick set
		// (e.g., 10^-10 for a 1..1000 range). DefaultWeights + FastMode
		// give sensible power-of-10 ticks.
		logOpts := finddivisions.TalbotOptions{
			Weights:  finddivisions.DefaultWeights,
			FastMode: true,
		}
		res, err := finddivisions.TalbotLogarithmic(min, max, inst.desiredTicks, logOpts, nil)
		if err != nil {
			log.Warn().
				Str("pkg", "colorscale").
				Float64("min", min).Float64("max", max).
				Err(err).
				Msg("TalbotLogarithmic failed; falling back to endpoints-only axis")
			return endpointsAxis(min, max)
		}
		return res.AxisResult
	}
	// Linear: the room the labels have is part of the score.
	scorer := finddivisions.NotationScorer{
		Notator:      inst.notator(),
		AxisLengthPx: axisLen, // width horizontal, height vertical
		Measurer:     tickMeasurer{},
		FontSizePt:   float64(inst.fontSize),
		Dpi:          72,
	}
	if inst.orientation == OrientationVertical {
		scorer.LabelExtentPx = float64(inst.fontSize) * 1.2
	}
	opts := finddivisions.TalbotOptions{
		Weights:  finddivisions.DefaultWeights,
		Qs:       finddivisions.DefaultQ,
		FastMode: true,
	}
	axis := finddivisions.Talbot(min, max, inst.desiredTicks, opts, scorer)
	if len(axis.TickValues) == 0 {
		return inst.heckbertAxis(min, max)
	}
	return axis
}

// computeAxisHeckbert uses the classic Heckbert algorithm. For log colormaps,
// the range is log-transformed, Heckbert runs in log space, and tick values
// are exp-transformed back so they position correctly on the log gradient.
func (inst *ColorScale) computeAxisHeckbert(min, max float64) finddivisions.AxisLayout {
	return inst.runLinearTicker(min, max, "Heckbert", func(lo, hi float64) (finddivisions.AxisLayout, error) {
		return finddivisions.Heckbert(lo, hi, inst.desiredTicks)
	})
}

// computeAxisNelder uses Nelder's 1976 algorithm. Same log-space treatment
// as computeAxisHeckbert.
func (inst *ColorScale) computeAxisNelder(min, max float64) finddivisions.AxisLayout {
	return inst.runLinearTicker(min, max, "Nelder", func(lo, hi float64) (finddivisions.AxisLayout, error) {
		// Nelder doesn't return an error, but wrap it in the error-returning
		// signature for uniform handling.
		return finddivisions.Nelder(lo, hi, inst.desiredTicks, nil), nil
	})
}

// runLinearTicker executes a linear-only tick algorithm, transparently
// log-transforming the range for log colormaps and inverting ticks back.
// algName is used in warnings. On error it falls back to an endpoints axis.
func (inst *ColorScale) runLinearTicker(min, max float64, algName string, run func(lo, hi float64) (finddivisions.AxisLayout, error)) finddivisions.AxisLayout {
	if inst.cmap.IsLog() {
		// Guard the log transform: math.Log10(0) = -Inf and math.Log10(<0) =
		// NaN, either of which poison the linear algorithm's arithmetic.
		// TalbotLogarithmic validates this internally, so computeAxisTalbot
		// doesn't need the check — Heckbert/Nelder are log-agnostic and
		// would happily consume garbage bounds.
		if !(min > 0 && max > 0) {
			log.Warn().
				Str("pkg", "colorscale").
				Str("alg", algName).
				Float64("min", min).Float64("max", max).
				Msg("log colormap with non-positive bounds; falling back to endpoints-only axis")
			return endpointsAxis(min, max)
		}
		lo, hi := math.Log10(min), math.Log10(max)
		ax, err := run(lo, hi)
		if err != nil {
			log.Warn().
				Str("pkg", "colorscale").
				Str("alg", algName).
				Float64("min", min).Float64("max", max).
				Err(err).
				Msg("linear ticker failed in log space; falling back to endpoints-only axis")
			return endpointsAxis(min, max)
		}
		// Exp-transform back so positions line up with the log gradient.
		for i, v := range ax.TickValues {
			ax.TickValues[i] = math.Pow(10, v)
		}
		ax.DataMin, ax.DataMax = min, max
		ax.ViewMin = math.Pow(10, ax.ViewMin)
		ax.ViewMax = math.Pow(10, ax.ViewMax)
		return ax
	}
	ax, err := run(min, max)
	if err != nil {
		log.Warn().
			Str("pkg", "colorscale").
			Str("alg", algName).
			Float64("min", min).Float64("max", max).
			Err(err).
			Msg("linear ticker failed; falling back to endpoints-only axis")
		return endpointsAxis(min, max)
	}
	return ax
}

func (inst *ColorScale) heckbertAxis(min, max float64) finddivisions.AxisLayout {
	axis, err := finddivisions.Heckbert(min, max, inst.desiredTicks)
	if err != nil {
		log.Warn().
			Str("pkg", "colorscale").
			Float64("min", min).Float64("max", max).
			Err(err).
			Msg("Heckbert failed; falling back to endpoints-only axis")
		return endpointsAxis(min, max)
	}
	return axis
}

func endpointsAxis(min, max float64) finddivisions.AxisLayout {
	return finddivisions.AxisLayout{
		DataMin: min, DataMax: max,
		ViewMin: min, ViewMax: max,
		TickValues: []float64{min, max},
	}
}

// sampleAtNormalized returns the sample value whose palette position under
// cm is t, inverting Normalize per scale. The gradient is walked in palette
// space, as the ticks and the hover readout are, so on a log, sqrt, symlog, or
// dB scale the colour at an x matches the tick drawn there; stepping linearly
// in value instead painted a 1..1e6 log bar almost wholly in its top decade.
// A range the scale cannot invert (a non-positive log bound) falls back to
// the linear step, which Normalize maps to the palette start either way.
func sampleAtNormalized(cm *colormap.Config, t float64) (v float64) {
	lo, hi := cm.Range()
	v = lo + t*(hi-lo)
	switch cm.Scale {
	case colormap.ScaleLogE:
		if lo > 0 && hi > 0 {
			lMin, lMax := math.Log10(lo), math.Log10(hi)
			v = math.Pow(10, lMin+t*(lMax-lMin))
		}
	case colormap.ScaleDbE:
		// DataMin/DataMax are dB; the sample is the power with that dB.
		v = math.Pow(10, v/10)
	case colormap.ScaleSqrtE:
		if lo >= 0 && hi > lo {
			sMin, sMax := math.Sqrt(lo), math.Sqrt(hi)
			s := sMin + t*(sMax-sMin)
			v = s * s
		}
	case colormap.ScaleSymLogE:
		if hi > lo {
			lt := cm.EffectiveLinThresh()
			tMin := finddivisions.SymLogForward(lo, lt)
			tMax := finddivisions.SymLogForward(hi, lt)
			v = finddivisions.SymLogInverse(tMin+t*(tMax-tMin), lt)
		}
	}
	return
}

// axisValueAtNormalized returns the axis-space value corresponding to palette
// fraction t, used for pointer hover readout. Matches sampleAtNormalized on all
// scales except ScaleDbE, whose axis values are dB rather than linear power.
func axisValueAtNormalized(cm *colormap.Config, t float64) float64 {
	if cm.Scale == colormap.ScaleDbE {
		lo, hi := cm.Range()
		return lo + t*(hi-lo)
	}
	return sampleAtNormalized(cm, t)
}

func hashBoundaries(b []float64) uint64 {
	if len(b) == 0 {
		return 0
	}
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64) ^ uint64(len(b))
	h *= prime64
	for _, v := range b {
		bits := math.Float64bits(v)
		h ^= bits
		h *= prime64
	}
	return h
}

func bandFraction(cm *colormap.Config, i, k int, uniform bool) float64 {
	return bandFractionWith(cm, i, k, !uniform && cm.HasValidBoundaries())
}

func bandFractionWith(cm *colormap.Config, i, k int, hasBounds bool) float64 {
	if k <= 0 || i <= 0 {
		return 0
	}
	if i >= k {
		return 1
	}
	if !hasBounds {
		return float64(i) / float64(k)
	}
	b := cm.Boundaries
	useLinear := cm.Scale == colormap.ScaleDbE ||
		(cm.Scale == colormap.ScaleLogE && b[0] <= 0) ||
		(cm.Scale == colormap.ScaleSqrtE && b[0] < 0)
	if useLinear {
		span := b[k] - b[0]
		if !(span > 0) || math.IsInf(span, 0) {
			return float64(i) / float64(k)
		}
		f := (b[i] - b[0]) / span
		if !(f > 0) {
			return 0
		}
		if f > 1 {
			return 1
		}
		return f
	}
	return cm.Normalize(b[i])
}

func hoverValueAt(cm *colormap.Config, t float64, uniform bool) float64 {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	if uniform && cm.HasValidBoundaries() {
		b := cm.Boundaries
		k := len(b) - 1
		pos := t * float64(k)
		j := int(math.Floor(pos))
		if j < 0 {
			return b[0]
		}
		if j >= k {
			return b[k]
		}
		f := pos - float64(j)
		switch cm.Scale {
		case colormap.ScaleLogE:
			if b[j] > 0 && b[j+1] > 0 {
				l0, l1 := math.Log10(b[j]), math.Log10(b[j+1])
				return math.Pow(10, l0+f*(l1-l0))
			}
		case colormap.ScaleSqrtE:
			if b[j] >= 0 && b[j+1] > b[j] {
				s0, s1 := math.Sqrt(b[j]), math.Sqrt(b[j+1])
				s := s0 + f*(s1-s0)
				return s * s
			}
		case colormap.ScaleSymLogE:
			lt := cm.EffectiveLinThresh()
			t0 := finddivisions.SymLogForward(b[j], lt)
			t1 := finddivisions.SymLogForward(b[j+1], lt)
			return finddivisions.SymLogInverse(t0+f*(t1-t0), lt)
		}
		return b[j] + f*(b[j+1]-b[j])
	}
	return axisValueAtNormalized(cm, t)
}

func nonUniformWideBoundaries(edges []float64) bool {
	if len(edges) < 3 {
		return false
	}
	minGap := math.Inf(1)
	maxGap := 0.0
	for i := 1; i < len(edges); i++ {
		g := edges[i] - edges[i-1]
		if g > 0 {
			minGap = min(minGap, g)
			maxGap = max(maxGap, g)
		}
	}
	return minGap > 0 && maxGap/minGap > 5.0
}

// formatDiscreteLabels formats uniform/custom linear discrete bin edges cleanly.
// finddivisions.NotateTicks inspects exact decimal digits of the spacing, which
// expands repeating fractions such as 100/6 or 100/7 into 8-decimal strings.
// When NotateTicks emits more than 3 fractional digits on a spacing that does
// not need them, this falls back to 3-significant-digit UnitsCount (if every
// adjacent boundary stays distinct) or step-grain UnitsCount notation.
func formatDiscreteLabels(edges []float64) (finddivisions.Notation, []string) {
	not, labels := finddivisions.NotateTicks(edges, finddivisions.UnitsCount)
	if !hasExcessDecimals(labels) {
		return not, labels
	}
	each := finddivisions.UnitsCount.Each(logSignificant)
	compact := labelsOf(edges, each.Text)
	if allAdjacentDistinct(compact) {
		return each, compact
	}
	minGap := math.Inf(1)
	most := 0.0
	for i, v := range edges {
		most = max(most, math.Abs(v))
		if i > 0 {
			if g := math.Abs(v - edges[i-1]); g > 0 {
				minGap = min(minGap, g)
			}
		}
	}
	if !math.IsInf(minGap, 1) && minGap > 0 {
		grain := int(math.Floor(math.Log10(minGap)+1e-9)) - 1
		form, _ := finddivisions.UnitsCount.Notation(grain, most)
		return form, labelsOf(edges, form.Text)
	}
	return not, labels
}

func hasExcessDecimals(labels []string) bool {
	for _, s := range labels {
		dot := strings.IndexByte(s, '.')
		if dot < 0 {
			continue
		}
		digits := 0
		for i := dot + 1; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			digits++
		}
		if digits > 3 {
			return true
		}
	}
	return false
}

func allAdjacentDistinct(labels []string) bool {
	for i := 1; i < len(labels); i++ {
		if labels[i] == labels[i-1] {
			return false
		}
	}
	return true
}

func (inst *ColorScale) computeDiscreteAxis(minVal, maxVal, axisLen float64) (finddivisions.AxisLayout, []float64) {
	cm := inst.cmap
	k := cm.BandCount()
	if k < 1 {
		return inst.labelled(endpointsAxis(minVal, maxVal), minVal, maxVal), nil
	}
	hasBounds := cm.HasValidBoundaries()
	if !hasBounds && !axisRangeResolvable(minVal, maxVal) {
		return inst.labelled(endpointsAxis(minVal, maxVal), minVal, maxVal), nil
	}
	n := k + 1
	edges := make([]float64, n)
	fracs := make([]float64, n)
	uniform := inst.Opts.UniformBands
	if hasBounds {
		copy(edges, cm.Boundaries)
		for i := range n {
			fracs[i] = bandFractionWith(cm, i, k, !uniform)
		}
	} else {
		for i := range n {
			f := float64(i) / float64(k)
			fracs[i] = f
			edges[i] = axisValueAtNormalized(cm, f)
		}
	}

	var labels []string
	var notation finddivisions.Notation
	switch {
	case inst.Opts.LabelFormat != nil:
		labels = labelsOf(edges, inst.Opts.LabelFormat)
	case cm.Scale == colormap.ScaleLogE || cm.Scale == colormap.ScaleSymLogE || nonUniformWideBoundaries(edges):
		notation = finddivisions.UnitsCount.Each(logSignificant)
		labels = labelsOf(edges, notation.Text)
		if !allAdjacentDistinct(labels) {
			notation, labels = formatDiscreteLabels(edges)
		}
	default:
		notation, labels = formatDiscreteLabels(edges)
	}

	keptVals, keptLabels, keptFracs := inst.cullDiscreteTicks(edges, labels, fracs, float32(axisLen))
	return finddivisions.AxisLayout{
		DataMin:    minVal,
		DataMax:    maxVal,
		ViewMin:    minVal,
		ViewMax:    maxVal,
		TickValues: keptVals,
		TickLabels: keptLabels,
		Notation:   notation,
	}, keptFracs
}

func labelSpan(pos, axisLen, extent, edgeGuard float32) (lo, hi float32) {
	switch {
	case pos < edgeGuard:
		return pos, pos + extent
	case pos > axisLen-edgeGuard:
		return pos - extent, pos
	default:
		return pos - extent*0.5, pos + extent*0.5
	}
}

func (inst *ColorScale) cullDiscreteTicks(edges []float64, labels []string, fracs []float64, axisLen float32) ([]float64, []string, []float64) {
	n := len(edges)
	if n <= 1 || axisLen <= 0 {
		return edges, labels, fracs
	}
	font := textmetrics.FontOf(textmetrics.Proportional(inst.fontSize))
	vertical := inst.orientation == OrientationVertical
	var edgeGuard, gap float32 = 12, 4
	if vertical {
		edgeGuard, gap = 8, 2
	}
	rowH := font.RowHeight(1)

	spanOf := func(idx int) (float32, float32) {
		var pos, ext float32
		if vertical {
			pos = float32(1-fracs[idx]) * axisLen
			ext = rowH
		} else {
			pos = float32(fracs[idx]) * axisLen
			ext = textmetrics.Width(labels[idx], textmetrics.Proportional(inst.fontSize))
		}
		return labelSpan(pos, axisLen, ext, edgeGuard)
	}

	// Screen-increasing index order: 0..n-1 horizontally, n-1..0 vertically.
	order := make([]int, n)
	if vertical {
		for i := range n {
			order[i] = n - 1 - i
		}
	} else {
		for i := range n {
			order[i] = i
		}
	}

	firstIdx := order[0]
	lastIdx := order[n-1]
	_, firstHi := spanOf(firstIdx)
	lastLo, _ := spanOf(lastIdx)
	keepLast := lastLo >= firstHi+gap

	kept := make([]int, 0, n)
	kept = append(kept, firstIdx)
	prevHi := firstHi
	for k := 1; k < n-1; k++ {
		idx := order[k]
		lo, hi := spanOf(idx)
		if lo < prevHi+gap {
			continue
		}
		if keepLast && hi+gap > lastLo {
			continue
		}
		kept = append(kept, idx)
		prevHi = hi
	}
	if keepLast {
		kept = append(kept, lastIdx)
	}

	outVals := make([]float64, len(kept))
	outLabels := make([]string, len(kept))
	outFracs := make([]float64, len(kept))
	for i, idx := range kept {
		outVals[i] = edges[idx]
		outLabels[i] = labels[idx]
		outFracs[i] = fracs[idx]
	}
	return outVals, outLabels, outFracs
}
