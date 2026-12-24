package implot

import (
	"math"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

func (a AxisE) isX() bool { return a == AxisX1 || a == AxisX2 }
func (a AxisE) isY() bool { return a == AxisY1 || a == AxisY2 }

func (st *plotState) axis(a AxisE) *axisState {
	switch a {
	case AxisY1:
		return &st.y
	case AxisX2:
		return &st.x2
	case AxisY2:
		return &st.y2
	default:
		return &st.x
	}
}

func (st *plotState) allAxes() [axisCount]*axisState {
	return [axisCount]*axisState{&st.x, &st.y, &st.x2, &st.y2}
}

func (st *plotState) axisTicksSlice(a AxisE) []tick {
	switch a {
	case AxisY1:
		return st.ticksY
	case AxisX2:
		return st.ticksX2
	case AxisY2:
		return st.ticksY2
	default:
		return st.ticksX
	}
}

func (p *Plot) activateAxis(a AxisE) {
	if p == nil || p.st == nil {
		return
	}
	switch a {
	case AxisX2:
		p.st.x2Active = true
	case AxisY2:
		p.st.y2Active = true
	}
}

func (p *Plot) activeXAxis() AxisE {
	if p.curXAxis == AxisX2 {
		return AxisX2
	}
	return AxisX1
}

func (p *Plot) activeYAxis() AxisE {
	if p.curYAxis == AxisY2 {
		return AxisY2
	}
	return AxisY1
}

func (s *seriesFrame) effectiveXAxis() AxisE {
	if s.xAxis == AxisX2 {
		return AxisX2
	}
	return AxisX1
}

func (s *seriesFrame) effectiveYAxis() AxisE {
	if s.yAxis == AxisY2 {
		return AxisY2
	}
	return AxisY1
}

// SetupAxis configures a single axis (AxisX1, AxisY1, AxisX2, or AxisY2) with
// its label and flags. Targeting AxisX2 or AxisY2 activates that secondary
// axis for the frame. Per-frame Setup state; must precede the first item.
func (p *Plot) SetupAxis(axis AxisE, label string, flags AxisFlags) *Plot {
	if p.warnIfLocked("SetupAxis") {
		return p
	}
	p.activateAxis(axis)
	ax := p.st.axis(axis)
	ax.label = label
	ax.flags = flags
	return p
}

// SetAxes selects the active (x, y) axis pair for subsequent item declarations
// this frame (upstream's SetAxes). Defaults to (AxisX1, AxisY1) at Begin.
// Selecting AxisX2 or AxisY2 activates that secondary axis automatically.
// Callable any time between item declarations before End. Drag tools
// (DragLineX/Y, DragPoint), Annotation, TagX/Y, HoverPlotPos, and Clicked
// operate in primary (AxisX1, AxisY1) coordinates.
func (p *Plot) SetAxes(xAxis AxisE, yAxis AxisE) *Plot {
	if p == nil || p.st == nil {
		return p
	}
	if xAxis.isX() {
		p.curXAxis = xAxis
		p.activateAxis(xAxis)
	}
	if yAxis.isY() {
		p.curYAxis = yAxis
		p.activateAxis(yAxis)
	}
	return p
}

// SetAxis selects either the active x axis (AxisX1/AxisX2) or the active y
// axis (AxisY1/AxisY2) for subsequent item declarations this frame without
// altering the orthogonal axis. Drag tools, Annotation, TagX/Y, HoverPlotPos,
// and Clicked operate in primary (AxisX1, AxisY1) coordinates.
func (p *Plot) SetAxis(axis AxisE) *Plot {
	if p == nil || p.st == nil {
		return p
	}
	if axis.isX() {
		p.curXAxis = axis
		p.activateAxis(axis)
	} else if axis.isY() {
		p.curYAxis = axis
		p.activateAxis(axis)
	}
	return p
}

func (p *Plot) transformForAxes(xAxis, yAxis AxisE, primary transform, areaX, areaY, areaW, areaH float32) transform {
	if xAxis != AxisX2 && yAxis != AxisY2 {
		return primary
	}
	return newAxisTransform(p.st.axis(xAxis), p.st.axis(yAxis), areaX, areaY, areaW, areaH)
}

func (p *Plot) seriesTransform(s *seriesFrame, primary transform, areaX, areaY, areaW, areaH float32) transform {
	return p.transformForAxes(s.effectiveXAxis(), s.effectiveYAxis(), primary, areaX, areaY, areaW, areaH)
}

func (p *Plot) fitSecondaryAxes() {
	st := p.st
	if st.x2Active {
		if st.x2.fitNext {
			st.x2.touched = false
		}
		fitX2 := st.x2.fitNext || st.x2.flags&AxisFlagsAutoFit != 0 || (!st.x2Inited && !st.x2.hasRange) ||
			(st.x2.flags&AxisFlagsFollow != 0 && !st.x2.touched)
		if fitX2 && p.dataX2Ok {
			st.x2.rng = Range{p.dataX2Min, p.dataX2Max}.sanitize()
		}
		if st.x2.rng == (Range{}) {
			st.x2.rng = Range{0, 1}
		}
		st.x2.rng = sanitizeScaled(st.x2.rng, st.x2.scale)
		st.x2.constrain()
		st.x2Inited = true
	} else {
		st.x2.flags = AxisFlagsNone
	}
	if st.y2Active {
		if st.y2.fitNext {
			st.y2.touched = false
		}
		fitY2 := st.y2.fitNext || st.y2.flags&AxisFlagsAutoFit != 0 || (!st.y2Inited && !st.y2.hasRange) ||
			(st.y2.flags&AxisFlagsFollow != 0 && !st.y2.touched)
		if fitY2 && p.dataY2Ok {
			st.y2.rng = Range{p.dataY2Min, p.dataY2Max}.sanitize()
		}
		if st.y2.rng == (Range{}) {
			st.y2.rng = Range{0, 1}
		}
		st.y2.rng = sanitizeScaled(st.y2.rng, st.y2.scale)
		st.y2.constrain()
		st.y2Inited = true
	} else {
		st.y2.flags = AxisFlagsNone
	}
	st.x2.fitNext, st.y2.fitNext = false, false
}

func (p *Plot) x2TopReserve() float32 {
	st := p.st
	if !st.x2Active {
		return 0
	}
	var h float32
	if st.x2.flags&AxisFlagsNoTickLabels == 0 {
		h += tickLen + gutterTickLabel + 2
	} else {
		h += tickLen + 2
	}
	if st.x2.label != "" {
		h += gutterAxisLabel
	}
	return h
}

func (p *Plot) rightAxisReserve() float32 {
	if !p.st.y2Active {
		return 10
	}
	return p.rightAxisW
}

func (p *Plot) y2LegendOffset() float32 {
	if !p.st.y2Active {
		return 0
	}
	return p.rightAxisW
}

func (p *Plot) layoutSecondaryY(areaY, areaH float32) {
	st := p.st
	if !st.y2Active {
		p.rightAxisW = 0
		st.y2Band.begin(0)
		return
	}
	if len(p.y2CustomTicks) > 0 {
		st.y2.ticks, st.y2.time, st.y2.log, st.y2.symlog = axisTicks{}, axisTime{}, axisLog{}, axisSymLog{}
		st.ticksY2 = filterTicksInRange(st.y2.rng, p.y2CustomTicks, st.ticksY2)
	} else {
		st.ticksY2 = st.y2.locateTicksScaled(tickOpts{sizePx: areaH, pxPerMajor: tickPxPerMajorY}, st.ticksY2)
		if st.y2.scale == ScaleTime {
			st.y2.time.mergeContext(st.ticksY2)
		}
	}
	if st.y2.flags&AxisFlagsNoTickLabels != 0 {
		st.y2Band.begin(0)
	} else {
		slack := float32(tickLabelLaneH) / 2
		trY2 := newAxisTransform(&st.x, &st.y2, 0, areaY, 1, areaH)
		cand := st.y2Band.begin(countMajor(st.ticksY2))
		for i, m := 0, 0; i < len(st.ticksY2); i++ {
			if !st.ticksY2[i].major {
				continue
			}
			cand[m] = labelCand{tick: i, pos: trY2.pxY(st.ticksY2[i].value), width: tickLabelLaneH}
			m++
		}
		st.y2Band.layout(areaY-slack, areaY+areaH+slack, tickLabelGapY, 1)
	}
	widestY2 := float32(charW)
	for _, pl := range st.y2Band.place {
		if w := monoTextWidth(st.ticksY2[pl.tick].label, tickFontSize); w > widestY2 {
			widestY2 = w
		}
	}
	rightGutter := widestY2 + tickLen + 10
	if st.y2.flags&AxisFlagsNoTickLabels != 0 {
		rightGutter = 10
	} else if st.y2Band.moved {
		rightGutter += calloutRunPx
	}
	if st.y2.label != "" {
		rightGutter += yLabelColW
	}
	p.rightAxisW = rightGutter
}

func (p *Plot) layoutSecondaryX(areaX, areaY, areaW, areaH float32) {
	st := p.st
	if !st.x2Active {
		st.x2Band.begin(0)
		return
	}
	switch {
	case len(p.x2CustomTicks) > 0:
		st.x2.ticks, st.x2.time, st.x2.log, st.x2.symlog = axisTicks{}, axisTime{}, axisLog{}, axisSymLog{}
		st.ticksX2 = filterTicksInRange(st.x2.rng, p.x2CustomTicks, st.ticksX2)
	case st.x2.flags&AxisFlagsNoTickLabels != 0:
		st.ticksX2 = st.x2.locateTicksScaled(tickOpts{sizePx: areaW, pxPerMajor: tickPxPerMajorX}, st.ticksX2)
	default:
		st.ticksX2 = st.x2.locateTicksFitted(tickOpts{sizePx: areaW, pxPerMajor: tickPxPerMajorX}, st.ticksX2)
		if st.x2.scale == ScaleTime {
			st.x2.time.mergeContext(st.ticksX2)
		}
	}
	if st.x2.flags&AxisFlagsNoTickLabels != 0 {
		st.x2Band.begin(0)
		return
	}
	trX2 := newAxisTransform(&st.x2, &st.y, areaX, areaY, areaW, areaH)
	cand := st.x2Band.begin(countMajor(st.ticksX2))
	for i, m := 0, 0; i < len(st.ticksX2); i++ {
		if !st.ticksX2[i].major {
			continue
		}
		cand[m] = labelCand{
			tick:  i,
			pos:   trX2.pxX(st.ticksX2[i].value),
			width: monoTextWidth(st.ticksX2[i].label, tickFontSize),
		}
		m++
	}
	st.x2Band.layout(1, p.w-1, tickLabelGap, 1)
}

func (p *Plot) emitSecondaryChrome(areaX, areaY, areaW, areaH float32) {
	st := p.st
	if st.x2Active {
		trX2 := newAxisTransform(&st.x2, &st.y, areaX, areaY, areaW, areaH)
		for i := range st.ticksX2 {
			t := &st.ticksX2[i]
			if !t.major {
				continue
			}
			px := trX2.pxX(t.value)
			c.PaintLine(px, areaY-tickLen, px, areaY, color.Hex(colBorder), 1.0).Send()
		}
		bandBottom := areaY - tickLen - 2
		for _, pl := range st.x2Band.place {
			if !displaced(pl) {
				continue
			}
			c.PaintLine(pl.at, areaY-tickLen, pl.center, bandBottom, color.Hex(colBorder), 1.0).Send()
		}
		for _, pl := range st.x2Band.place {
			c.PaintText(pl.center, bandBottom, 1, 2,
				st.ticksX2[pl.tick].label, tickFontSize, color.Hex(colTickLabel)).Monospace().Send()
		}
		if st.x2.label != "" {
			labelY := topGutterFor(p.titleShown != "") + 1
			c.PaintText(areaX+areaW/2, labelY, 1, 0, st.x2.label, labelFontSize, color.Hex(colAxisLabel)).Send()
		}
	}
	if st.y2Active {
		trY2 := newAxisTransform(&st.x, &st.y2, areaX, areaY, areaW, areaH)
		rightEdge := areaX + areaW
		for i := range st.ticksY2 {
			t := &st.ticksY2[i]
			if !t.major {
				continue
			}
			py := trY2.pxY(t.value)
			c.PaintLine(rightEdge, py, rightEdge+tickLen, py, color.Hex(colBorder), 1.0).Send()
		}
		labelLeft := rightEdge + tickLen + 2
		if st.y2Band.moved {
			labelLeft += calloutRunPx
		}
		for _, pl := range st.y2Band.place {
			if !displaced(pl) {
				continue
			}
			c.PaintLine(rightEdge+tickLen, pl.at, labelLeft, pl.center, color.Hex(colBorder), 1.0).Send()
		}
		for _, pl := range st.y2Band.place {
			c.PaintText(labelLeft, pl.center, 0, 1,
				st.ticksY2[pl.tick].label, tickFontSize, color.Hex(colTickLabel)).Monospace().Send()
		}
		if st.y2.label != "" {
			labelX := rightEdge + p.rightAxisW - yLabelColW/2
			c.PaintText(labelX, areaY+areaH/2, 1, 1, Elide(st.y2.label, areaH, labelFontSize),
				labelFontSize, color.Hex(colAxisLabel)).Angle(math.Pi / 2).Send()
		}
	}
}
