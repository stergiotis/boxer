package implot

import (
	"math"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/math/numerical/resample"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/legend"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// End resolves fits, lays the plot out, emits every paint command and the
// canvas, stores this frame's transform for next frame's gestures, and
// closes the id scope opened by Begin. Idempotent: a second call is a
// debug-logged no-op, so an explicit End inside a Scoped body cannot
// double-pop the id scope.
func (p *Plot) End() {
	if p.ended {
		log.Debug().Str("plot", p.title).
			Msg("implot: End called twice (a Scoped body needs no explicit End)")
		return
	}
	p.ended = true
	st := p.st
	defer func() {
		p.ids.PopIdFromStackChecked(p.scopeId)
		p.series = nil
		p.tools = nil
	}()

	// --- Fit: explicit request (double-click), AutoFit flag, Follow (auto
	// until a gesture, resumed by an explicit fit), or a plot that has
	// never had ranges. ImPlot fit is exact to the data extents.
	if st.x.fitNext {
		st.x.touched = false
	}
	if st.y.fitNext {
		st.y.touched = false
	}
	fitX := st.x.fitNext || st.x.flags&AxisFlagsAutoFit != 0 || (!st.initialized && !st.x.hasRange) ||
		(st.x.flags&AxisFlagsFollow != 0 && !st.x.touched)
	fitY := st.y.fitNext || st.y.flags&AxisFlagsAutoFit != 0 || (!st.initialized && !st.y.hasRange) ||
		(st.y.flags&AxisFlagsFollow != 0 && !st.y.touched)
	// Per axis: InfLinesV and Digital declare data for x alone, InfLinesH for
	// y alone, and the other axis keeps the range it has.
	if fitX && p.dataXOk {
		st.x.rng = Range{p.dataXMin, p.dataXMax}.fitted(st.x.scale)
	}
	if fitY && p.dataYOk {
		st.y.rng = Range{p.dataYMin, p.dataYMax}.fitted(st.y.scale)
	}
	for _, ax := range [...]*axisState{&st.x, &st.y} {
		if ax.rng == (Range{}) {
			ax.rng = Range{0, 1} // neither set nor fitted so far
		}
	}
	st.x.fitNext, st.y.fitNext = false, false
	st.x.rng = sanitizeScaled(st.x.rng, st.x.scale)
	st.y.rng = sanitizeScaled(st.y.rng, st.y.scale)
	st.x.constrain()
	st.y.constrain()
	p.fitSecondaryAxes()
	st.gestures.settle(st.allAxes())
	// Constraints are per-frame Setup state: consumed here, re-declared
	// by the caller next frame.
	st.x.consOk, st.y.consOk, st.x2.consOk, st.y2.consOk = false, false, false, false
	st.initialized = true
	st.onceApplied = true
	st.writeLinks()

	// --- Legend rows and last frame's clicks and hovers on them, read
	// before the layout (an outside legend takes its room from the plot
	// area) and before the draw, so a toggle applies this frame. One entry
	// per distinct label — same-label items share it. The rows are the
	// shared legend package's; emitLegend fills in colour and state.
	st.legendHover = ""
	sm := c.CurrentApplicationState.StateManager
	var leg []int
	if !p.noLegend {
		leg = legendIndices(p.series)
	}
	// The series named at their lines leave the legend (serieslabels.go).
	p.collectSeriesLabels()
	leg = p.legendWithoutNamed(leg)
	table := len(p.legendColumns) > 0
	if table && len(leg) > 0 {
		if k := legend.ReadColumn(sm, p.ids, legendPrefix, len(p.legendColumns)); k >= 0 {
			st.legendSort, st.legendSortDesc = legend.NextSort(st.legendSort, st.legendSortDesc, k+1)
		}
	}
	st.legendItems = st.legendItems[:0]
	for _, si := range leg {
		s := &p.series[si]
		colHex := seriesColor(s.slot)
		if s.colOk {
			colHex = s.colHex
		}
		glyph, marker := legendGlyph(p.series, s.label)
		it := legend.Item{Label: s.label, Color: color.Hex(colHex), Glyph: glyph, Marker: uint8(marker)}
		if table {
			it.Cells = p.cellsOf(s.label)
		}
		st.legendItems = append(st.legendItems, it)
	}
	if table {
		legend.SortItems(st.legendItems, st.legendSort, st.legendSortDesc)
	}
	if clicked, hovered := legend.Read(sm, p.ids, legendPrefix, st.legendItems); clicked >= 0 || hovered >= 0 {
		if clicked >= 0 {
			l := st.legendItems[clicked].Label
			p.SetSeriesHidden(l, !st.hidden[l])
		}
		if hovered >= 0 {
			st.legendHover = st.legendItems[hovered].Label
		}
	}
	p.legendW, p.legendH = 0, 0
	if len(leg) > 0 {
		p.legendW, p.legendH = legend.Measure(st.legendItems, p.legendStyle())
	}

	// --- Layout, ticks and label placement (layoutFrame). One pass settles
	// it unless the x band stacks: extra lanes there deepen the bottom
	// gutter, which moves everything above them, so that case re-runs the
	// (pure) arithmetic against the depth the band asked for — capped at that
	// depth, so the second pass cannot ask for more and oscillate.
	areaX, areaY, areaW, areaH := p.layoutFrame(1, p.maxBandLanes())
	if st.xBand.lanes > 1 {
		// The band's own bound again, not the lanes it took: turned labels
		// count their depth in lanes, and a band given that many to stack in
		// would stack where it had turned.
		areaX, areaY, areaW, areaH = p.layoutFrame(st.xBand.lanes, min(st.xBand.lanes, p.maxBandLanes()))
	}
	// Equal physical aspect ratio (SetupEqualAspect): converge on 1:1 data
	// units per pixel against the resolved plot-area dimensions, re-locating
	// ticks when ranges adjust so grid lines and tick labels stay exact.
	if p.equalAspect && st.x.scale == ScaleLinear && st.y.scale == ScaleLinear {
		adjusted := false
		for range 3 {
			if !p.applyEqualAspect(areaW, areaH) {
				break
			}
			adjusted = true
			areaX, areaY, areaW, areaH = p.layoutFrame(1, p.maxBandLanes())
			if st.xBand.lanes > 1 {
				areaX, areaY, areaW, areaH = p.layoutFrame(st.xBand.lanes, min(st.xBand.lanes, p.maxBandLanes()))
			}
		}
		if adjusted {
			st.writeLinks()
		}
	}
	tr := newAxisTransform(&st.x, &st.y, areaX, areaY, areaW, areaH)
	tr2 := tr
	if st.x2Active || st.y2Active {
		axX2 := &st.x
		if st.x2Active {
			axX2 = &st.x2
		}
		axY2 := &st.y
		if st.y2Active {
			axY2 = &st.y2
		}
		tr2 = newAxisTransform(axX2, axY2, areaX, areaY, areaW, areaH)
	}
	p.placeLegendInside(tr, areaX, areaY, areaW, areaH)

	// --- Chrome: area fill, grid, tick marks + labels, axis labels, title.
	c.PaintRectFilled(areaX, areaY, areaX+areaW, areaY+areaH, 0, color.Hex(colAreaBg)).Send()
	if st.x.flags&AxisFlagsNoGrid == 0 {
		for i := range st.ticksX {
			t := &st.ticksX[i]
			px := tr.pxX(t.value)
			col := uint32(colGridMinor)
			if t.major {
				col = colGridMajor
			}
			c.PaintLine(px, areaY, px, areaY+areaH, color.Hex(col), 1.0).Send()
		}
	}
	if st.y.flags&AxisFlagsNoGrid == 0 {
		for i := range st.ticksY {
			t := &st.ticksY[i]
			py := tr.pxY(t.value)
			col := uint32(colGridMinor)
			if t.major {
				col = colGridMajor
			}
			c.PaintLine(areaX, py, areaX+areaW, py, color.Hex(col), 1.0).Send()
		}
	}
	for i := range st.ticksX {
		t := &st.ticksX[i]
		if !t.major {
			continue
		}
		px := tr.pxX(t.value)
		c.PaintLine(px, areaY+areaH, px, areaY+areaH+tickLen, color.Hex(colBorder), 1.0).Send()
	}
	for i := range st.ticksY {
		t := &st.ticksY[i]
		if !t.major {
			continue
		}
		py := tr.pxY(t.value)
		c.PaintLine(areaX-tickLen, py, areaX, py, color.Hex(colBorder), 1.0).Send()
	}
	p.emitTickLabels(areaX, areaY, areaH)
	if p.titleShown != "" {
		c.PaintText(areaX+areaW/2, 4, 1, 0, p.titleShown, titleFontSize, color.Hex(colTitle)).Send()
	}
	if st.x.label != "" {
		c.PaintText(areaX+areaW/2, p.h-16-p.legendBelowReserve(), 1, 0, st.x.label, labelFontSize, color.Hex(colAxisLabel)).Send()
	}
	if st.y.label != "" {
		// Turned to read bottom to top, in the column layoutFrame keeps at
		// the box's left edge, centred on the plot area as the x label is
		// under it. A label longer than the area is high is cut.
		c.PaintText(yLabelColW/2, areaY+areaH/2, 1, 1, Elide(st.y.label, areaH, labelFontSize),
			labelFontSize, color.Hex(colAxisLabel)).Angle(-math.Pi / 2).Send()
	}
	p.emitSecondaryChrome(areaX, areaY, areaW, areaH)

	// --- Series, clipped to the plot area (the M0 clip stack). emitting
	// arms the declaration guard for the span in which Custom closures run.
	c.PaintClipPush(areaX, areaY, areaX+areaW, areaY+areaH).Send()
	p.emitting = true
	drawSeries := func(s *seriesFrame) {
		if st.hidden[s.label] {
			return
		}
		colHex := seriesColor(s.slot)
		if s.colOk {
			colHex = s.colHex
		}
		weight := float32(1.5)
		if s.weight > 0 {
			weight = s.weight
		}
		if s.label != "" && s.label == st.legendHover {
			weight *= 2
		}
		sTr := p.seriesTransform(s, tr, areaX, areaY, areaW, areaH)
		p.emitSeries(s, sTr, areaX, areaY, areaW, areaH, colHex, weight)
	}
	// Outlined markers go over the other series: the ring is there to set
	// them off from what they lie on.
	ringed := false
	for si := range p.series {
		if p.series[si].outline > 0 {
			ringed = true
			continue
		}
		drawSeries(&p.series[si])
	}
	for si := range p.series {
		if ringed && p.series[si].outline > 0 {
			drawSeries(&p.series[si])
		}
	}
	p.emitting = false
	p.emitPointLabels(tr, areaX, areaY, areaW, areaH)
	if st.dragging && (st.dragBox || st.dragSelect != SelectNone) {
		x0, y0 := st.boxStart[0], st.boxStart[1]
		x1, y1 := st.boxCur[0], st.boxCur[1]
		if x1 < x0 {
			x0, x1 = x1, x0
		}
		if y1 < y0 {
			y0, y1 = y1, y0
		}
		if st.dragSelect != SelectNone {
			// A selection is held to the plot area, and a one-axis
			// selection spans the other axis whole.
			x0, x1 = clamp32(x0, areaX, areaX+areaW), clamp32(x1, areaX, areaX+areaW)
			y0, y1 = clamp32(y0, areaY, areaY+areaH), clamp32(y1, areaY, areaY+areaH)
			if !st.dragSelect.onY() {
				y0, y1 = areaY, areaY+areaH
			}
			if !st.dragSelect.onX() {
				x0, x1 = areaX, areaX+areaW
			}
		}
		c.PaintRectFilled(x0, y0, x1, y1, 0, color.Hex(colBoxFill)).Send()
		c.PaintRectStroke(x0, y0, x1, y1, 0, color.Hex(colBoxStroke), styletokens.StrokeHair).Send()
	}
	p.emitToolsClipped(tr, areaX, areaY, areaW, areaH)

	// --- Hover guide and per-series readout (seriesreadout.go): the x is
	// the pointer's, or a linked plot's; the line and the marks stay in
	// the clip, the box below may overhang it.
	st.readoutOk = false
	st.readout = st.readout[:0]
	readX, hovered, readOk := p.hoverX(tr)
	showGuide := readOk && (p.hoverSeries || p.crosshair != nil) && st.x.rng.Contains(readX)
	var lineX float64
	if showGuide {
		readX2 := 0.0
		hasX2 := st.x2Active
		if hasX2 {
			px := tr.pxX(readX)
			if st.hoverOk {
				px = st.hoverPos[0]
			}
			readX2 = tr2.plotX(px)
		}
		lineX = p.collectReadout(readX, readX2, hasX2)
		st.readoutX, st.readoutOk = readX, len(st.readout) > 0
		p.emitHoverGuide(tr, lineX, areaX, areaY, areaW, areaH)
	}
	c.PaintClipPop().Send()
	c.PaintRectStroke(areaX, areaY, areaX+areaW, areaY+areaH, 0, color.Hex(colBorder), styletokens.StrokeHair).Send()
	p.layoutSeriesLabels(tr, areaX, areaY, areaW, areaH)
	p.emitSeriesLabels(areaX, areaY, areaW, areaH)

	// --- Hover readout, ImPlot's mouse-position text, in a corner the
	// legend leaves free. Suppressed on NoInputs plots (sparklines, inert
	// popups) and under NoMouseText: hover state stays readable through
	// HoverPlotPos, the inlay text would just be noise there. A per-series
	// box at the pointer replaces it: its header names the x, and the two
	// would overlap near the corner. Both are drawn after the legend, which
	// would otherwise cover the box of a pointer beside it.
	seriesBox := showGuide && hovered && len(st.readout) > 0 && !p.noSeriesBox
	emitHoverValues := func() {
		if st.hoverOk && !p.noInputs && !p.noMouseText && !seriesBox {
			text := st.readoutTextAt(tr, tr2, st.hoverPos[0], st.hoverPos[1])
			p.emitReadout(text, areaX, areaY, areaW, areaH)
		}
		if showGuide {
			p.emitSeriesBox(tr, tr2, lineX, hovered, areaY)
		}
	}

	// --- Interaction surfaces + the canvas drain. Sense-region emission
	// order is hit-test priority (later wins): plot area first, then the
	// drag tools, then the legend rows on top of everything — a legend
	// click must never fall through and start a pan (upstream's legend
	// hover blocks plot interaction the same way). The legend was emitted
	// before the area region until M7; its rows rendered but the area
	// swallowed every click. Under NoInputs no region is stamped and the
	// canvas neither senses nor captures the wheel — the legend still
	// paints, it just is not clickable.
	if !p.noInputs {
		c.PaintSenseRegion(p.ids.PrepareStr("implot-area"), areaX, areaY, areaW, areaH).Send()
		p.emitToolChrome(tr, areaX, areaY, areaW, areaH, true)
		lx, ly := p.legendOrigin(areaX, areaY, areaW, areaH)
		p.emitLegend(leg, lx, ly, true)
		p.emitSeriesLabelSense(areaX, areaW)
		emitHoverValues()
		canvas := c.PaintCanvas(p.ids.PrepareStr("implot-canvas"), p.w, p.h).
			Background(color.Hex(colPlotBg)).
			Sense(true, true, true).
			CaptureZoom()
		if !p.wheelScrollsPane {
			canvas = canvas.CaptureScroll()
		}
		canvas.Send()
	} else {
		p.emitToolChrome(tr, areaX, areaY, areaW, areaH, false)
		lx, ly := p.legendOrigin(areaX, areaY, areaW, areaH)
		p.emitLegend(leg, lx, ly, false)
		emitHoverValues()
		// Hover sense stays on: HoverPlotPos consumers (crosshairs) keep
		// working on an inert plot; only gestures and the wheel are gone.
		c.PaintCanvas(p.ids.PrepareStr("implot-canvas"), p.w, p.h).
			Background(color.Hex(colPlotBg)).
			Sense(false, false, true).
			Send()
	}

	st.prev = tr
	st.prevOk = tr.valid()
	st.prev2 = tr2
	st.prevX2Ok = st.x2Active && tr2.valid()
	st.prevY2Ok = st.y2Active && tr2.valid()
	st.prevWheelScrollsPane = p.wheelScrollsPane
	st.prevDragSelects = p.dragSelects

	p.emitContextMenu()
}

// applyEqualAspect widens the axis with the larger pixels-per-unit scale
// symmetrically about its center (respecting AxisFlagsNoZoom) so both linear
// axes share an identical physical data-unit-per-pixel ratio.
func (p *Plot) applyEqualAspect(areaW, areaH float32) (changed bool) {
	if !(areaW > 0) || !(areaH > 0) {
		return false
	}
	st := p.st
	dx, dy := st.x.rng.Size(), st.y.rng.Size()
	if !(dx > 0) || !(dy > 0) {
		return false
	}
	sx := float64(areaW) / dx
	sy := float64(areaH) / dy
	if math.Abs(sx-sy) <= 1e-6*max(sx, sy) {
		return false
	}
	locks := locksOf(&st.x, &st.y)
	if locks.noZoomX && locks.noZoomY {
		return false
	}
	widenX := func(targetScale float64) {
		newDx := float64(areaW) / targetScale
		cx := (st.x.rng.Min + st.x.rng.Max) / 2
		st.x.rng = Range{cx - newDx/2, cx + newDx/2}.sanitize()
	}
	widenY := func(targetScale float64) {
		newDy := float64(areaH) / targetScale
		cy := (st.y.rng.Min + st.y.rng.Max) / 2
		st.y.rng = Range{cy - newDy/2, cy + newDy/2}.sanitize()
	}
	switch {
	case locks.noZoomX:
		widenY(sx)
	case locks.noZoomY:
		widenX(sy)
	case sx > sy:
		widenX(sy)
	default:
		widenY(sx)
	}
	return true
}

// layoutFrame resolves the plot area, this frame's ticks and both label
// bands. lanes is the x band depth to reserve in the bottom gutter; maxLanes
// the depth the band may use.
//
// The vertical gutters are label-independent, so the plot-area height is
// final immediately; the y ticks computed against it place the y band, whose
// surviving labels size the left gutter, and only then are the x ticks
// located against the final width. Nothing here paints, and the only state it
// writes is this frame's ticks and bands — which is what lets End run it
// twice when the x band asks for a deeper gutter than it was given.
func (p *Plot) layoutFrame(lanes, maxLanes int) (areaX, areaY, areaW, areaH float32) {
	st := p.st
	// The gutters come out of the box (boxheight.go). The horizontal y label
	// sits in the top one; without a title it still needs the band, or it
	// clips above the canvas. Below MinBoxHeight the floor here is what binds,
	// and the layout then exceeds the canvas — which is the caller's cue to
	// keep its boxes off that height, not something this pass can fix.
	topGutter := topGutterFor(p.titleShown != "") + p.x2TopReserve()
	bottomGutter := bottomGutterFor(st.x.label != "", st.x.flags&AxisFlagsNoTickLabels == 0, lanes)
	areaY = topGutter
	areaH = max(p.h-topGutter-bottomGutter-p.legendBelowReserve(), minPlotAreaH)
	// A time axis that locates its own ticks has a row of context labels
	// under them, where the box has the height for it (timeaxis.go).
	timeX := st.x.scale == ScaleTime && len(p.xCustomTicks) == 0 && st.x.flags&AxisFlagsNoTickLabels == 0
	contextRow := timeX && areaH-tickLabelLaneH >= contextMinAreaH
	if contextRow {
		areaH -= tickLabelLaneH
	}
	if timeX {
		maxLanes = 1 // located ticks: on a very short axis labels are dropped, not stacked
	}

	if len(p.yCustomTicks) > 0 {
		st.y.ticks, st.y.time, st.y.log, st.y.symlog = axisTicks{}, axisTime{}, axisLog{}, axisSymLog{}
		st.ticksY = filterTicksInRange(st.y.rng, p.yCustomTicks, st.ticksY)
	} else {
		st.ticksY = st.y.locateTicksScaled(tickOpts{sizePx: areaH, pxPerMajor: tickPxPerMajorY}, st.ticksY)
		if st.y.scale == ScaleTime {
			st.y.time.mergeContext(st.ticksY)
		}
	}
	p.layoutSecondaryY(areaY, areaH)
	p.sizeSeriesLabelValues()
	if st.y.flags&AxisFlagsNoTickLabels != 0 {
		st.yBand.begin(0)
	} else {
		// The y band packs vertically, so each label claims a line box rather
		// than a width, and one lane is all there is — a second column would
		// eat the gutter this band is about to size. pxY ignores the x half
		// of the transform, which is what lets it run this early. The band
		// runs half a line past the area at each end, exactly enough that a
		// label centred on the first or last tick sits inside it: an axis
		// whose labels already fit must come out of this pass untouched.
		slack := float32(tickLabelLaneH) / 2
		trY := newAxisTransform(&st.x, &st.y, 0, areaY, 1, areaH)
		cand := st.yBand.begin(countMajor(st.ticksY))
		for i, m := 0, 0; i < len(st.ticksY); i++ {
			if !st.ticksY[i].major {
				continue
			}
			cand[m] = labelCand{tick: i, pos: trY.pxY(st.ticksY[i].value), width: tickLabelLaneH}
			m++
		}
		st.yBand.layout(areaY-slack, areaY+areaH+slack, tickLabelGapY, 1)
	}
	// The widest label, not the longest one: they part company as soon as a
	// custom tick carries anything but digits. Only the labels the band kept
	// are measured — one it dropped must not go on charging for gutter.
	widestY := float32(charW)
	for _, pl := range st.yBand.place {
		if w := monoTextWidth(st.ticksY[pl.tick].label, tickFontSize); w > widestY {
			widestY = w
		}
	}
	leftGutter := widestY + tickLen + 10
	if st.y.flags&AxisFlagsNoTickLabels != 0 {
		leftGutter = 8
	} else if st.yBand.moved {
		leftGutter += calloutRunPx
	}
	if st.y.label != "" {
		leftGutter += yLabelColW
	}
	areaX = leftGutter
	areaW = max(p.w-leftGutter-p.rightAxisReserve()-p.legendRightReserve()-p.seriesLabelReserve(), 16)

	switch {
	case len(p.xCustomTicks) > 0:
		st.x.ticks, st.x.time, st.x.log, st.x.symlog = axisTicks{}, axisTime{}, axisLog{}, axisSymLog{}
		st.ticksX = filterTicksInRange(st.x.rng, p.xCustomTicks, st.ticksX)
	case st.x.flags&AxisFlagsNoTickLabels != 0:
		st.ticksX = st.x.locateTicksScaled(tickOpts{sizePx: areaW, pxPerMajor: tickPxPerMajorX}, st.ticksX)
	default:
		// Located ticks are a choice rather than data, so an axis whose own
		// labels would collide locates fewer of them instead of stacking.
		st.ticksX = st.x.locateTicksFitted(tickOpts{sizePx: areaW, pxPerMajor: tickPxPerMajorX}, st.ticksX)
		if timeX && !contextRow {
			st.x.time.mergeContext(st.ticksX)
		}
	}
	st.xContext = st.xContext[:0]
	if contextRow {
		trX := newAxisTransform(&st.x, &st.y, areaX, areaY, areaW, areaH)
		st.xContext = st.x.time.placeContext(st.ticksX, trX.pxX, 1, p.w-1, st.xContext)
	}
	if st.x.flags&AxisFlagsNoTickLabels != 0 {
		st.xBand.begin(0)
	} else {
		trX := newAxisTransform(&st.x, &st.y, areaX, areaY, areaW, areaH)
		cand := st.xBand.begin(countMajor(st.ticksX))
		for i, m := 0, 0; i < len(st.ticksX); i++ {
			if !st.ticksX[i].major {
				continue
			}
			cand[m] = labelCand{
				tick:  i,
				pos:   trX.pxX(st.ticksX[i].value),
				width: monoTextWidth(st.ticksX[i].label, tickFontSize),
			}
			m++
		}
		// The band is the canvas, not the plot area: a label centred on the
		// first or last tick has always overhung into the gutter beside it,
		// and taking that away would displace labels that read fine today.
		st.xBand.layout(1, p.w-1, tickLabelGap, maxLanes)
		if len(p.xCustomTicks) > 0 {
			// The caller's labels are names: before a third lane is taken
			// or some are dropped they are turned, within the share of the
			// box turned names may take. It is larger than the lanes'
			// quarter, since a name cut short is the price of a smaller one.
			st.xBand.turnLabels(p.h / 3)
		}
	}
	p.layoutSecondaryX(areaX, areaY, areaW, areaH)
	return areaX, areaY, areaW, areaH
}

// maxBandLanes bounds the x band's stacking by the canvas it is stacking
// into. A caller that sizes a plot to its pane can hand this one very little
// height — play floors a pane-sized box at 80pt (ADR-0172) — and three lanes
// plus the gutters would leave that box with a plot area of a few pixels.
// A quarter of the canvas is the most the names may take from the data.
func (p *Plot) maxBandLanes() int {
	return min(max(int(p.h/4/tickLabelLaneH), 1), labelBandMaxLanes)
}

func countMajor(ticks []tick) int {
	n := 0
	for i := range ticks {
		if ticks[i].major {
			n++
		}
	}
	return n
}

// emitTickLabels draws both bands. Leader lines go first so a callout line
// passes under the labels it crosses rather than over them (paint order is
// z-order), and a label still sitting on its tick gets none — the tick mark
// already says which one it is.
func (p *Plot) emitTickLabels(areaX, areaY, areaH float32) {
	st := p.st
	bandTop := areaY + areaH + tickLen + 2
	if turn := st.xBand.turn; turn > 0 {
		// Turned labels: each ends at its tick and runs down and to the
		// left of it, anchored at the middle of its end and lowered so that
		// the end's upper corner stays under the tick mark. One that would
		// leave the canvas on the left is cut shorter.
		cos := float32(math.Cos(float64(turn)))
		for _, pl := range st.xBand.place {
			run := st.xBand.run
			if cos > 0.01 {
				run = min(run, (pl.at-1)/cos)
			}
			text := textmetrics.Elide(st.ticksX[pl.tick].label, run, textmetrics.Monospace(tickFontSize))
			if text == "" {
				continue
			}
			c.PaintText(pl.at, bandTop+tickLabelLaneH/2*cos, 2, 1,
				text, tickFontSize, color.Hex(colTickLabel)).Monospace().Angle(-turn).Send()
		}
	}
	for _, pl := range st.xBand.place {
		if st.xBand.turn > 0 {
			break
		}
		if pl.lane == 0 && !displaced(pl) {
			continue
		}
		c.PaintLine(pl.at, areaY+areaH+tickLen, pl.center, bandTop+float32(pl.lane)*tickLabelLaneH,
			color.Hex(colBorder), 1.0).Send()
	}
	for _, pl := range st.xBand.place {
		if st.xBand.turn > 0 {
			break
		}
		c.PaintText(pl.center, bandTop+float32(pl.lane)*tickLabelLaneH, 1, 0,
			st.ticksX[pl.tick].label, tickFontSize, color.Hex(colTickLabel)).Monospace().Send()
	}
	for _, ctx := range st.xContext {
		c.PaintText(ctx.center, bandTop+tickLabelLaneH, 1, 0,
			ctx.label, tickFontSize, color.Hex(colTickLabel)).Monospace().Send()
	}
	labelRight := areaX - tickLen - 2
	if st.yBand.moved {
		labelRight -= calloutRunPx
	}
	for _, pl := range st.yBand.place {
		if !displaced(pl) {
			continue
		}
		c.PaintLine(areaX-tickLen, pl.at, labelRight, pl.center, color.Hex(colBorder), 1.0).Send()
	}
	for _, pl := range st.yBand.place {
		c.PaintText(labelRight, pl.center, 2, 1,
			st.ticksY[pl.tick].label, tickFontSize, color.Hex(colTickLabel)).Monospace().Send()
	}
}

func displaced(pl labelPlacement) bool {
	return pl.center-pl.at > calloutMinPx || pl.at-pl.center > calloutMinPx
}

// emitSeries dispatches one frame-declared item to its renderer. All
// coordinates pass the f64 → f32 boundary here (SD4).
func (p *Plot) emitSeries(s *seriesFrame, tr transform, areaX, areaY, areaW, areaH float32, colHex uint32, weight float32) {
	st := p.st
	switch s.kind {
	case seriesKindHeatmap:
		p.emitHeatmap(s, tr)
	case seriesKindDensity:
		seq := p.densSeq
		p.densSeq++
		p.emitDensity(s, seq, tr, areaX, areaY, areaW, areaH)
	case seriesKindLine:
		p.emitLineWeighted(s, tr, areaX, areaY, areaW, areaH, colHex, weight)
	case seriesKindScatter:
		n := min(len(s.xs), len(s.ys))
		st.scratchX = st.scratchX[:0]
		st.scratchY = st.scratchY[:0]
		for i := range n {
			if !tr.validPoint(s.xs[i], s.ys[i]) {
				continue
			}
			st.scratchX = append(st.scratchX, tr.pxX(s.xs[i]))
			st.scratchY = append(st.scratchY, tr.pxY(s.ys[i]))
		}
		ra := s.radius
		if ra <= 0 {
			ra = 3.5
		}
		m := c.PaintMarkers(st.scratchX, st.scratchY, uint8(s.marker), ra, color.Hex(colHex), weight)
		if s.outline > 0 {
			m = m.Outline(color.Hex(colAreaBg), s.outline)
		}
		m.Send()
	case seriesKindScatterStyled:
		p.emitScatterStyled(s, tr, colHex, weight)
	case seriesKindErrXY:
		p.emitErrorBarsXY(s, tr, weight)
	case seriesKindEllipses:
		p.emitEllipses(s, tr, areaX, areaY, areaW, areaH, colHex, weight)
	case seriesKindBars, seriesKindBarsH:
		minXs, minYs, maxXs, maxYs, cols := barRects(s, tr, colHex)
		c.PaintRectsFilled(minXs, minYs, maxXs, maxYs, color.ColorsFromU32(cols)).Send()
	case seriesKindShaded:
		// Per-segment convex quads: curve segment + its baseline mirror.
		// A single whole-run polygon would be concave, which the painter's
		// convex fill mis-tessellates (ADR-0149 SD6 records the deferred
		// alternatives).
		n := min(len(s.xs), len(s.ys))
		fill := (colHex &^ 0xff) | 0x55
		yref := s.yref
		if tr.logY && yref <= 0 {
			yref = tr.yMin
		}
		if tr.validY(yref) {
			yr := tr.pxY(yref)
			for i := 1; i < n; i++ {
				if !tr.validPoint(s.xs[i-1], s.ys[i-1]) || !tr.validPoint(s.xs[i], s.ys[i]) {
					continue
				}
				qx := []float32{tr.pxX(s.xs[i-1]), tr.pxX(s.xs[i]), tr.pxX(s.xs[i]), tr.pxX(s.xs[i-1])}
				qy := []float32{tr.pxY(s.ys[i-1]), tr.pxY(s.ys[i]), yr, yr}
				if quadHasArea(qx, qy) {
					c.PaintPolygonFilled(qx, qy, color.Hex(fill)).Send()
				}
			}
		}
		p.emitLineWeighted(s, tr, areaX, areaY, areaW, areaH, colHex, weight)
	case seriesKindStairs:
		// Step-after: 2n-1 vertices per valid run, one polyline each.
		n := min(len(s.xs), len(s.ys))
		st.scratchX = st.scratchX[:0]
		st.scratchY = st.scratchY[:0]
		flush := func() {
			if len(st.scratchX) > 1 {
				p.emitStyledPolyline(st.scratchX, st.scratchY, s.lineStyle, colHex, weight, areaX, areaY, areaW, areaH)
			}
			st.scratchX = st.scratchX[:0]
			st.scratchY = st.scratchY[:0]
		}
		for i := range n {
			if !tr.validPoint(s.xs[i], s.ys[i]) {
				flush()
				continue
			}
			px, py := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
			if k := len(st.scratchY); k > 0 {
				st.scratchX = append(st.scratchX, px)
				st.scratchY = append(st.scratchY, st.scratchY[k-1])
			}
			st.scratchX = append(st.scratchX, px)
			st.scratchY = append(st.scratchY, py)
		}
		flush()
	case seriesKindStems:
		n := min(len(s.xs), len(s.ys))
		yref := s.yref
		if tr.logY && yref <= 0 {
			yref = tr.yMin
		}
		if !tr.validY(yref) {
			return
		}
		yr := tr.pxY(yref)
		st.scratchX = st.scratchX[:0]
		st.scratchY = st.scratchY[:0]
		for i := range n {
			if !tr.validPoint(s.xs[i], s.ys[i]) {
				continue
			}
			px, py := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
			c.PaintLine(px, yr, px, py, color.Hex(colHex), weight).Send()
			st.scratchX = append(st.scratchX, px)
			st.scratchY = append(st.scratchY, py)
		}
		c.PaintMarkers(st.scratchX, st.scratchY, uint8(MarkerCircle), 3.0, color.Hex(colHex), weight).Send()
	case seriesKindInfV:
		for _, x := range s.xs {
			if !tr.validX(x) {
				continue
			}
			px := tr.pxX(x)
			p.emitStyledSegment(px, areaY, px, areaY+areaH, s.lineStyle, colHex, weight, areaX, areaY, areaW, areaH)
		}
	case seriesKindInfH:
		for _, y := range s.ys {
			if !tr.validY(y) {
				continue
			}
			py := tr.pxY(y)
			p.emitStyledSegment(areaX, py, areaX+areaW, py, s.lineStyle, colHex, weight, areaX, areaY, areaW, areaH)
		}
	case seriesKindErrV:
		// Whiskers default to the fixed error-bar foreground (upstream's
		// ErrorBar style color), not the series color, so they read on
		// top of the bars/lines they decorate; SetNextColor overrides.
		ec := uint32(colErrorBar)
		if s.colOk {
			ec = s.colHex
		}
		n := min(len(s.xs), len(s.ys), len(s.neg), len(s.pos))
		for i := range n {
			if whiskerMissing(s.xs[i], s.ys[i], s.neg[i], s.pos[i]) || !tr.validPoint(s.xs[i], s.ys[i]) {
				continue
			}
			lo := s.ys[i] - s.neg[i]
			hi := s.ys[i] + s.pos[i]
			if tr.logY && lo <= 0 {
				lo = tr.yMin
			}
			if !tr.validY(lo) || !tr.validY(hi) {
				continue
			}
			px := tr.pxX(s.xs[i])
			py0 := tr.pxY(lo)
			py1 := tr.pxY(hi)
			c.PaintLine(px, py0, px, py1, color.Hex(ec), weight).Send()
			c.PaintLine(px-errCapPx, py0, px+errCapPx, py0, color.Hex(ec), weight).Send()
			c.PaintLine(px-errCapPx, py1, px+errCapPx, py1, color.Hex(ec), weight).Send()
		}
	case seriesKindErrH:
		ec := uint32(colErrorBar)
		if s.colOk {
			ec = s.colHex
		}
		n := min(len(s.xs), len(s.ys), len(s.neg), len(s.pos))
		for i := range n {
			if whiskerMissing(s.xs[i], s.ys[i], s.neg[i], s.pos[i]) || !tr.validPoint(s.xs[i], s.ys[i]) {
				continue
			}
			lo := s.xs[i] - s.neg[i]
			hi := s.xs[i] + s.pos[i]
			if tr.logX && lo <= 0 {
				lo = tr.xMin
			}
			if !tr.validX(lo) || !tr.validX(hi) {
				continue
			}
			py := tr.pxY(s.ys[i])
			px0 := tr.pxX(lo)
			px1 := tr.pxX(hi)
			c.PaintLine(px0, py, px1, py, color.Hex(ec), weight).Send()
			c.PaintLine(px0, py-errCapPx, px0, py+errCapPx, color.Hex(ec), weight).Send()
			c.PaintLine(px1, py-errCapPx, px1, py+errCapPx, color.Hex(ec), weight).Send()
		}
	case seriesKindShadedBetween:
		// One quad per segment between the curves. A crossing segment
		// renders its bowtie quad as-is, like upstream's two-curve
		// shaded. An explicit SetNextColor is used verbatim (caller owns
		// the alpha); the palette default gets a soft fill alpha.
		fill := (colHex &^ 0xff) | 0x55
		if s.colOk {
			fill = s.colHex
		}
		n := min(len(s.xs), len(s.ys), len(s.ys2))
		for i := 1; i < n; i++ {
			if !tr.validPoint(s.xs[i-1], s.ys[i-1]) || !tr.validY(s.ys2[i-1]) ||
				!tr.validPoint(s.xs[i], s.ys[i]) || !tr.validY(s.ys2[i]) {
				continue
			}
			qx := []float32{tr.pxX(s.xs[i-1]), tr.pxX(s.xs[i]), tr.pxX(s.xs[i]), tr.pxX(s.xs[i-1])}
			qy := []float32{tr.pxY(s.ys[i-1]), tr.pxY(s.ys[i]), tr.pxY(s.ys2[i]), tr.pxY(s.ys2[i-1])}
			if quadHasArea(qx, qy) {
				c.PaintPolygonFilled(qx, qy, color.Hex(fill)).Send()
			}
		}
	case seriesKindDigital:
		// Digital channels pin to the plot-area bottom in pixel space and
		// ignore the y axis entirely (upstream contract); visible channels
		// stack upward in declaration order via the per-frame offset.
		base := areaY + areaH - 1 - p.digitalOffset
		chanMax := float32(digitalBitH)
		digitalRuns(s.xs, s.ys, func(x0, x1, v float64) {
			if !tr.validX(x0) || !tr.validX(x1) {
				return
			}
			h := float32(1.5)
			if v > 0 {
				h = digitalBitH * float32(v)
			}
			chanMax = max(chanMax, h)
			px0, px1 := tr.pxX(x0), tr.pxX(x1)
			if px1 < px0 {
				px0, px1 = px1, px0
			}
			c.PaintRectFilled(px0, base-h, px1, base, 0, color.Hex(colHex)).Send()
		})
		p.digitalOffset += chanMax + digitalBitGap
	case seriesKindPieSlice:
		p.emitPieSlice(s, tr, colHex)
	case seriesKindImage:
		p.emitImage(s, tr)
	case seriesKindBoxes:
		p.emitBoxes(s, tr)
	case seriesKindText:
		p.emitText(s, tr)
	case seriesKindCustom:
		// Caller-drawn item (custom.go): hand over this frame's transform
		// and geometry; declaration order already put us at the right z.
		if s.custom == nil {
			return
		}
		dc := DrawCtx{
			T:     Transform{tr},
			AreaX: areaX, AreaY: areaY, AreaW: areaW, AreaH: areaH,
			W: p.w, H: p.h,
			Color:       colHex,
			Weight:      weight,
			Highlighted: s.label != "" && s.label == st.legendHover,
			Ids:         p.ids,
		}
		// One id scope per item, keyed by its ordinal among the Custom
		// items emitted, so two closures can each number their hit regions
		// from zero.
		seq := p.customSeq
		p.customSeq++
		for range c.IdScope(p.ids.PrepareStr("implot-custom")) {
			for range c.IdScope(p.ids.PrepareSeq(seq)) {
				if s.unclipped {
					// Lift the plot-area clip for the call, restore it after — the
					// M0 clip stack stays balanced either way.
					c.PaintClipPop().Send()
					s.custom(dc)
					c.PaintClipPush(areaX, areaY, areaX+areaW, areaY+areaH).Send()
				} else {
					s.custom(dc)
				}
			}
		}
	}
}

// barRects projects a bars series (seriesKindBars or seriesKindBarsH) to pixel
// rectangles, one per drawable bar: the bar spans its position ± width/2 on
// the position axis and the reference value (yref) to its value on the
// value axis — x and y for vertical bars, y and x for horizontal ones. A
// non-finite position or value drops the bar. A series with refs takes bar i's
// base from refs[i] instead (a stacked layer). Each rectangle is ordered min/max in
// pixels, so a bar whose value lies on the far side of the reference draws
// toward lower values.
func barRects(s *seriesFrame, tr transform, colHex uint32) (minXs, minYs, maxXs, maxYs []float32, cols []uint32) {
	n := min(len(s.xs), len(s.ys))
	minXs = make([]float32, 0, n)
	minYs = make([]float32, 0, n)
	maxXs = make([]float32, 0, n)
	maxYs = make([]float32, 0, n)
	cols = make([]uint32, 0, n)
	half := s.width / 2
	horizontal := s.kind == seriesKindBarsH
	for i := range n {
		if !tr.validPoint(s.xs[i], s.ys[i]) {
			continue
		}
		ref := s.yref
		if s.refs != nil {
			if i >= len(s.refs) || !isFinite(s.refs[i]) {
				continue
			}
			ref = s.refs[i]
		}
		if horizontal {
			if tr.logX && ref <= 0 {
				ref = tr.xMin
			}
			if !tr.validX(ref) {
				continue
			}
		} else {
			if tr.logY && ref <= 0 {
				ref = tr.yMin
			}
			if !tr.validY(ref) {
				continue
			}
		}
		var x0, x1, y0, y1 float32
		if horizontal {
			loY, hiY := s.ys[i]-half, s.ys[i]+half
			if tr.logY && loY <= 0 {
				loY = tr.yMin
			}
			if !tr.validY(loY) || !tr.validY(hiY) {
				continue
			}
			x0, x1 = tr.pxX(ref), tr.pxX(s.xs[i])
			y0, y1 = tr.pxY(loY), tr.pxY(hiY)
		} else {
			loX, hiX := s.xs[i]-half, s.xs[i]+half
			if tr.logX && loX <= 0 {
				loX = tr.xMin
			}
			if !tr.validX(loX) || !tr.validX(hiX) {
				continue
			}
			x0, x1 = tr.pxX(loX), tr.pxX(hiX)
			y0, y1 = tr.pxY(ref), tr.pxY(s.ys[i])
		}
		if x1 < x0 {
			x0, x1 = x1, x0
		}
		if y1 < y0 {
			y0, y1 = y1, y0
		}
		minXs = append(minXs, x0)
		minYs = append(minYs, y0)
		maxXs = append(maxXs, x1)
		maxYs = append(maxYs, y1)
		cols = append(cols, colHex)
	}
	return minXs, minYs, maxXs, maxYs, cols
}

// Digital-channel geometry: bit height scaled by the sample value, and the
// stacking gap between channels (upstream's DigitalBitHeight/DigitalBitGap
// defaults; there is no style system to override them yet, see doc.go).
const (
	digitalBitH   = 8.0
	digitalBitGap = 4.0
	errCapPx      = 3.0
)

// legendPrefix keys the legend rows' sense regions under the plot's ids.
const legendPrefix = "legend-"

// Outside-legend geometry: the gap between the legend and the plot area or
// the axis label next to it, and the margin a legend below keeps from the
// canvas edges.
const (
	legendGap    = 6
	legendMargin = 4
)

// legendStyle is the shared legend package dressed in this plot's chrome,
// laid out for this frame's placement.
func (p *Plot) legendStyle() legend.Style {
	st := legend.Style{
		FontSize: tickFontSize, RowHeight: 16, Padding: 6, Swatch: 10, Rounding: 3,
		Background: color.Hex(colLegendBg), Border: color.Hex(colBorder),
		Text: color.Hex(colTickLabel), TextHidden: color.Hex(colLegendHidden),
		Monospace: true, TextWidth: monoTextWidth,
	}
	if len(p.legendColumns) > 0 {
		st.Columns = p.legendColumns
		st.SortColumn, st.SortDesc = p.st.legendSort, p.st.legendSortDesc
		switch p.legendPlace {
		case LegendBelow:
			st.MaxWidth = p.w - 2*legendMargin
			st.MaxHeight = p.h / 3
		case LegendRight:
			st.MaxWidth = p.w / 2
			st.MaxHeight = p.h - 2*legendMargin
		default:
			st.MaxWidth = p.w / 2
			st.MaxHeight = p.h / 2
		}
		return st
	}
	if p.legendPlace == LegendBelow {
		st.Horizontal = true
		st.MaxWidth = p.w - 2*legendMargin
	}
	return st
}

// legendRightReserve and legendBelowReserve are the room an outside legend
// takes from the plot area's width and height; zero inside or without one.
func (p *Plot) legendRightReserve() float32 {
	if p.legendPlace != LegendRight || p.legendW == 0 {
		return 0
	}
	return p.legendW + legendGap
}

func (p *Plot) legendBelowReserve() float32 {
	if p.legendPlace != LegendBelow || p.legendH == 0 {
		return 0
	}
	return p.legendH + legendGap
}

// legendOrigin is the legend box's top-left for this frame's placement.
func (p *Plot) legendOrigin(areaX, areaY, areaW, areaH float32) (x, y float32) {
	switch p.legendPlace {
	case LegendRight:
		return areaX + areaW + p.y2LegendOffset() + p.seriesLabelReserve() + legendGap, areaY
	case LegendBelow:
		return max((p.w-p.legendW)/2, legendMargin), p.h - p.legendH - legendMargin
	}
	return p.legendCornerOrigin(p.st.legendCorner, areaX, areaY, areaW, areaH)
}

// emitLegend draws the entry list with color swatches through the shared
// legend package at (lx, ly) and — when interactive — stamps one sense
// region per entry; clicks toggle series visibility, hover highlights. leg
// holds each distinct label's first series index (legendIndices).
func (p *Plot) emitLegend(leg []int, lx, ly float32, interactive bool) {
	st := p.st
	if len(leg) == 0 {
		return
	}
	// The rows were built, coloured and sorted before the layout; only the
	// hidden flags may have moved since (a click read this frame, or
	// SetSeriesHidden from an item renderer).
	items := st.legendItems
	for i := range items {
		items[i].Hidden = st.hidden[items[i].Label]
	}
	lst := p.legendStyle()
	legend.Paint(items, lx, ly, lst)
	if interactive {
		legend.EmitSense(p.ids, legendPrefix, items, lx, ly, lst)
	}
}

// resampledLine returns the (xs, ys) pair to project for s, applying
// peak-preserving M4 resampling into plotState's scratch buffers when enabled
// and above the 4*widthPx threshold. Scratch buffers are updated only when
// M4 actually resampled, so a pass-through return (e.g. non-monotonic
// parametric curve) can never alias a caller's input slice into retained scratch.
func (p *Plot) resampledLine(s *seriesFrame, tr transform, rx Range) (xs []float64, ys []float64) {
	st := p.st
	xs, ys = s.xs, s.ys
	n := min(len(xs), len(ys))
	xs, ys = xs[:n], ys[:n]
	widthPx := int(math.Ceil(tr.plotW))
	if p.resampleMode == ResampleModeOff || widthPx < 1 || n <= 4*widthPx {
		return xs, ys
	}
	var fwdX func(float64) float64
	if tr.logX {
		fwdX = log10Strict
	} else if tr.fwdX != nil {
		fwdX = tr.fwdX
	}
	outX, outY, stats := resample.M4(xs, ys, resample.M4Options{
		ViewMin:   rx.Min,
		ViewMax:   rx.Max,
		WidthPx:   widthPx,
		FwdX:      fwdX,
		MinPoints: 4 * widthPx,
	}, st.resampleX, st.resampleY)
	if stats.Resampled {
		st.resampleX, st.resampleY = outX, outY
	}
	return outX, outY
}

// emitLineWeighted projects one series through the transform and emits one
// polyline per valid (finite and log-domain) run at the given stroke weight.
// When SetupLineResampling is ResampleModeAuto (default) or ResampleModeM4 and a
// monotonic series exceeds 4 samples per plot pixel, peak-preserving M4
// resampling reduces vertex count to <= 4 per pixel without dropping any
// local extreme or interior gap.
func (p *Plot) emitLineWeighted(s *seriesFrame, tr transform, areaX, areaY, areaW, areaH float32, colHex uint32, weight float32) {
	st := p.st
	axX := st.axis(s.effectiveXAxis())
	rx := sanitizeScaled(axX.rng, axX.scale)
	xs, ys := p.resampledLine(s, tr, rx)
	n := min(len(xs), len(ys))
	st.scratchX = st.scratchX[:0]
	st.scratchY = st.scratchY[:0]
	flush := func() {
		if len(st.scratchX) == 1 {
			// A single surviving point still deserves pixels: a dot.
			c.PaintCircleFilled(st.scratchX[0], st.scratchY[0], weight, color.Hex(colHex)).Send()
		} else if len(st.scratchX) > 1 {
			p.emitStyledPolyline(st.scratchX, st.scratchY, s.lineStyle, colHex, weight, areaX, areaY, areaW, areaH)
		}
		st.scratchX = st.scratchX[:0]
		st.scratchY = st.scratchY[:0]
	}
	for i := range n {
		x, y := xs[i], ys[i]
		if !tr.validPoint(x, y) {
			flush()
			continue
		}
		st.scratchX = append(st.scratchX, tr.pxX(x))
		st.scratchY = append(st.scratchY, tr.pxY(y))
	}
	flush()
}

// quadHasArea reports whether a fill quad — the first curve left to right, the
// second one back — is worth painting. One whose ends share an x, or whose
// curves meet at both ends, folds back onto itself; the painter's miter at
// such a turn is not a number, and the fill comes out as a fan across the plot.
func quadHasArea(qx []float32, qy []float32) bool {
	return qx[0] != qx[1] && (qy[0] != qy[3] || qy[1] != qy[2])
}
