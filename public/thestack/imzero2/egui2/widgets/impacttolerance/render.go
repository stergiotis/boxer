package impacttolerance

import (
	"math"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/observability/eh"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// Point names one estimate: a service and a scenario, by index. -1 in either
// is no point.
type Point struct {
	Service, Scenario int
}

// NoPoint is the Point that names nothing.
var NoPoint = Point{Service: -1, Scenario: -1}

// Valid reports whether p names an estimate.
func (inst Point) Valid() bool { return inst.Service >= 0 && inst.Scenario >= 0 }

// State is the host-owned selection. The zero value selects nothing.
type State struct {
	// sel is the selected point with both indices shifted by one, so the
	// zero value selects none.
	sel Point
}

// SetSelected selects p; NoPoint clears the selection.
func (inst *State) SetSelected(p Point) {
	if !p.Valid() {
		inst.sel = Point{}
		return
	}
	inst.sel = Point{Service: p.Service + 1, Scenario: p.Scenario + 1}
}

// Selected is the selected point, NoPoint when none.
func (inst *State) Selected() Point {
	if inst.sel.Service == 0 {
		return NoPoint
	}
	return Point{Service: inst.sel.Service - 1, Scenario: inst.sel.Scenario - 1}
}

// Input is one frame of the chart.
type Input struct {
	// Ids is the host's id stack and ScopeKey this chart's scope under it;
	// empty is "impacttolerance".
	Ids      *c.WidgetIdStack
	ScopeKey string

	Model *Model
	State *State

	// Width is the canvas width in points; zero is 760. The height follows
	// from the rows.
	Width float32
	// RowHeight is one service's row in points; zero is 62.
	RowHeight float32
	// MinHours and MaxHours fix the time axis; zero derives it from the
	// model, from the duration rung below the smallest value to the one
	// above three times the largest.
	MinHours, MaxHours float64
	// HideLegend drops the scenario legend above the rows, for a host that
	// draws its own.
	HideLegend bool
}

// Result is what a frame drew and what the pointer did, one frame behind
// like every canvas readback.
type Result struct {
	// Hovered is the estimate under the pointer, Clicked the one clicked;
	// NoPoint for none.
	Hovered, Clicked Point
	// Width and Height are the canvas drawn.
	Width, Height float32
	// Err is set when the input cannot be drawn; a short message is drawn in
	// its place.
	Err error
}

const (
	defaultScopeKey          = "impacttolerance"
	defaultWidth     float32 = 760
	defaultRowHeight float32 = 62
	narrowWidth      float32 = 480

	anchorStart  uint8 = 0
	anchorMiddle uint8 = 1
	anchorEnd    uint8 = 2
	anchorTop    uint8 = 0
	anchorCenter uint8 = 1
	anchorBottom uint8 = 2

	pointR float32 = 5.5
)

func (in Input) scopeKey() string {
	if in.ScopeKey == "" {
		return defaultScopeKey
	}
	return in.ScopeKey
}

// Render draws the chart.
func Render(in Input) (res Result) {
	res.Hovered, res.Clicked = NoPoint, NoPoint
	switch {
	case in.Ids == nil:
		res.Err = eh.Errorf("impacttolerance: no id stack")
		return
	case in.State == nil:
		res.Err = eh.Errorf("impacttolerance: no State")
	}
	if res.Err == nil {
		res.Err = in.Model.Validate()
	}
	if res.Err == nil && (in.MinHours < 0 || in.MaxHours < 0 || (in.MaxHours > 0 && in.MaxHours <= in.MinHours)) {
		res.Err = eh.Errorf("impacttolerance: MinHours %v / MaxHours %v is not a range", in.MinHours, in.MaxHours) //boxer:lint disable=CS013 reason="Render draws this message verbatim as the widget's error label; a field the person cannot see would drop the value"
	}
	if res.Err != nil {
		for rt := range c.RichTextLabel(res.Err.Error()) {
			rt.Small().Weak()
		}
		return
	}
	for range c.IdScope(in.Ids.PrepareStr(in.scopeKey())) {
		f := newFrame(in)
		var scenario int
		res.Hovered, res.Clicked, scenario = f.declareRegions()
		f.paint(res.Hovered, scenario)
		c.PaintCanvas(in.Ids.PrepareStr("canvas"), f.w, f.h).
			Background(f.pal.bg).
			Sense(true, false, true).
			Send()
		res.Width, res.Height = f.w, f.h
	}
	return
}

// palette is a frame's colours, every one from the design system.
type palette struct {
	bg, area, grid, ink, ink2, breach color.Color
	outline                           color.Color
	scenario, faint                   []color.Color // faint while another scenario is pointed at
}

func tok(t styletokens.RGBA8) color.Color { return color.Hex(t.AsHex()) }

func tokA(t styletokens.RGBA8, a uint8) color.Color { return color.Hex(t.AsHex()&^0xff | uint32(a)) }

// newPalette resolves the colours. Scenario k takes qualitative slot k, by
// position: the cycle decides what colour that is, and paintMarker's shape
// tells apart the scenarios that share one.
func newPalette(scenarios int) (p palette) {
	p.bg = tok(styletokens.NeutralBgFaint)
	p.area = tok(styletokens.NeutralBgSurface)
	p.grid = tokA(styletokens.NeutralBorderFaint, 0x50)
	p.ink = tok(styletokens.NeutralTextPrimary)
	p.ink2 = tok(styletokens.NeutralTextSecondary)
	p.breach = tokA(styletokens.ToneError.Fill(), 0x24)
	p.outline = tokA(styletokens.NeutralTextPrimary, 0x90)
	p.scenario, p.faint = make([]color.Color, scenarios), make([]color.Color, scenarios)
	for k := range scenarios {
		p.scenario[k] = tok(styletokens.QualitativeCycle(k))
		p.faint[k] = tokA(styletokens.QualitativeCycle(k), 0x38)
	}
	return
}

// legendItem is one entry of the legend row, placed.
type legendItem struct {
	x, y     float32
	scenario int // -1 for the tolerance line
	label    string
}

// frame is one frame's geometry, built before anything is emitted.
type frame struct {
	in               Input
	pal              palette
	w, h             float32
	rowH             float32
	ml, mt, pw       float32
	lo, hi           float64
	legend           []legendItem
	ticks            []float64
	points           [][]pointPos // [service][scenario]
	marks            []mark
	nameFS, detailFS float32
	summaries        []string // the line under each service's name
	tall             bool     // enough rows for a second set of tick labels
}

type pointPos struct {
	x, y float32
	ok   bool
}

const (
	legendRowH float32 = 20
	legendSw   float32 = 16
	legendGap  float32 = 18
	// legendInset keeps the first swatch off the canvas's edge.
	legendInset float32 = 6
	// manyRows is the row count from which the axis is labelled above the rows
	// too: a chart that tall is scrolled, and the labels under it are away
	// from the rows being read.
	manyRows           = 7
	tickLabelH float32 = 18
	// tickEdge is how much closer a tick's label may stand to the canvas's
	// edge than its centring asks.
	tickEdge float32 = 2
)

func newFrame(in Input) (f *frame) {
	m := in.Model
	f = &frame{in: in, w: in.Width, rowH: in.RowHeight,
		nameFS: styletokens.BodyPt, detailFS: styletokens.CaptionPt}
	if f.w <= 0 {
		f.w = defaultWidth
	}
	if f.rowH <= 0 {
		f.rowH = defaultRowHeight
	}
	f.pal = newPalette(len(m.Scenarios))
	f.lo, f.hi = in.MinHours, in.MaxHours
	if f.lo <= 0 || f.hi <= 0 {
		dlo, dhi := m.hourRange()
		alo, ahi := axisRange(dlo, dhi)
		if f.lo <= 0 {
			f.lo = alo
		}
		if f.hi <= 0 {
			f.hi = ahi
		}
	}

	legendH := float32(0)
	if !in.HideLegend {
		legendH = f.layoutLegend() + 8
	}
	narrow := f.w < narrowWidth
	f.summaries = make([]string, len(m.Services))
	labelW := float32(0)
	for s, name := range m.Services {
		f.summaries[s] = m.summary(s, narrow)
		labelW = max(labelW, nameWidth(name), textmetrics.Width(f.summaries[s], textmetrics.Monospace(styletokens.CaptionPt)))
	}
	f.ml = min(max(labelW+16, 96), f.w*0.4)
	mr := float32(18)
	f.mt = legendH + 8
	if f.tall = len(m.Services) >= manyRows; f.tall {
		f.mt += tickLabelH
	}
	f.pw = max(f.w-f.ml-mr, 60)
	f.h = f.mt + float32(len(m.Services))*f.rowH + 40

	minGap := float32(44)
	if narrow {
		minGap = 60
	}
	last := float32(math.Inf(-1))
	for _, r := range hourLadder {
		if r < f.lo*0.999 || r > f.hi*1.001 {
			continue
		}
		if x := f.px(r); x-last >= minGap {
			f.ticks = append(f.ticks, r)
			last = x
		}
	}

	nk := len(m.Scenarios)
	spread := min(9, f.rowH*0.5/float32(max(nk, 1)))
	f.points = make([][]pointPos, len(m.Services))
	for s := range m.Services {
		yc := f.rowY(s)
		f.points[s] = make([]pointPos, nk)
		tol := m.ToleranceHours[s]
		tx := f.px(tol)
		f.marks = append(f.marks, mark{kind: markKindService, x0: 0, y0: yc - f.band(), x1: f.ml - 6, y1: yc + f.band(), point: NoPoint, service: s,
			label: m.Services[s], tip: m.serviceTip(s)})
		f.marks = append(f.marks, mark{kind: markKindTolerance, x0: tx - 4, y0: yc - f.band(), x1: tx + 4, y1: yc + f.band(), point: NoPoint, service: s,
			label: m.Services[s] + " · tolerance",
			tip:   m.serviceTip(s)})
		for k := range nk {
			v := m.Recovery(s, k)
			if math.IsNaN(v) {
				continue
			}
			p := pointPos{x: f.px(v), y: yc + (float32(k)-float32(nk-1)/2)*spread, ok: true}
			f.points[s][k] = p
			tl := "Tolerance " + FormatHours(tol)
			if v > tol {
				tl += " · breached by " + FormatHours(v-tol)
			} else {
				tl += " · " + spareText(tol-v)
			}
			f.marks = append(f.marks, mark{circle: true, cx: p.x, cy: p.y, r: pointR, point: Point{Service: s, Scenario: k}, service: s,
				label: m.Services[s] + " · " + m.Scenarios[k],
				tip:   "Recovery about " + FormatHours(v) + "\n" + tl})
		}
	}
	return
}

// layoutLegend places the legend entries, wrapping at the canvas width, and
// returns the legend's height. An entry longer than the canvas is cut to it.
func (f *frame) layoutLegend() float32 {
	x, y := legendInset, float32(0)
	add := func(scenario int, full string) {
		label := captionElide(full, f.w-2*legendInset-legendSw-6)
		iw := legendSw + 6 + captionWidth(label)
		if x > legendInset && x+iw > f.w-legendInset {
			x, y = legendInset, y+legendRowH
		}
		f.legend = append(f.legend, legendItem{x: x, y: y, scenario: scenario, label: label})
		if scenario >= 0 {
			over, of := f.in.Model.breachedServices(scenario)
			f.marks = append(f.marks, mark{kind: markKindScenario, x0: x - 3, y0: y + 1, x1: x + iw + 3, y1: y + legendRowH - 1,
				point: NoPoint, scenario: scenario, label: "Scenario: " + full, tip: scenarioText(over, of)})
		}
		x += iw + legendGap
	}
	for k, name := range f.in.Model.Scenarios {
		add(k, name)
	}
	add(-1, "Impact tolerance")
	return y + legendRowH
}

// scenarioText is what a scenario does to the services.
func scenarioText(over, of int) string {
	if of == 0 {
		return "No estimate under this scenario"
	}
	return "Breaches " + strconv.Itoa(over) + " of " + strconv.Itoa(of) + " services"
}

// breachText counts a service's breaches. No estimate is said as that: "all
// within" would vouch for a service nobody has looked at.
func breachText(over, of int) string {
	switch {
	case of == 0:
		return "no estimate"
	case over == 0:
		return "all within"
	}
	return strconv.Itoa(over) + " of " + strconv.Itoa(of) + " breach"
}

// spareText is the slack an estimate leaves under the tolerance.
func spareText(h float64) string {
	if h <= 0 {
		return "none to spare"
	}
	return FormatHours(h) + " to spare"
}

// summary is the line under a service's name: its breaches, and by how much
// its worst scenario is over the tolerance or stays under it. short leaves the
// amount to the tooltip, for a canvas with no room for it.
func (inst *Model) summary(s int, short bool) string {
	text := breachText(inst.breaches(s))
	k, v := inst.worst(s)
	if k < 0 || short {
		return text
	}
	if tol := inst.ToleranceHours[s]; v > tol {
		return text + ", " + FormatHours(v-tol) + " over"
	} else {
		return text + ", " + spareText(tol-v)
	}
}

// serviceTip is a service's reading in full: its tolerance, its breaches, the
// scenario that sets its slack, and how many scenarios have no estimate.
func (inst *Model) serviceTip(s int) string {
	tol := inst.ToleranceHours[s]
	over, of := inst.breaches(s)
	tip := "Impact tolerance " + FormatHours(tol) + "\n"
	k, v := inst.worst(s)
	if k < 0 {
		return tip + "No recovery estimate yet"
	}
	if over == 0 {
		tip += "Within it under every estimate"
	} else {
		tip += "Breached in " + strconv.Itoa(over) + " of " + strconv.Itoa(of)
	}
	tip += "\nWorst: " + inst.Scenarios[k] + ", " + FormatHours(v)
	if v > tol {
		tip += ", " + FormatHours(v-tol) + " over"
	} else {
		tip += ", " + spareText(tol-v)
	}
	if missing := len(inst.Scenarios) - of; missing > 0 {
		tip += "\nNo estimate for " + strconv.Itoa(missing) + " of " + strconv.Itoa(len(inst.Scenarios)) + " scenarios"
	}
	return tip
}

// px places a duration on the log axis, clamped to the plot.
func (f *frame) px(h float64) float32 {
	h = math.Min(math.Max(h, f.lo), f.hi)
	return f.ml + float32((math.Log(h)-math.Log(f.lo))/(math.Log(f.hi)-math.Log(f.lo)))*f.pw
}

// rowY is the centre line of service s's row.
func (f *frame) rowY(s int) float32 { return f.mt + float32(s)*f.rowH + f.rowH/2 }

// band is the half height of a row's tolerance band.
func (f *frame) band() float32 { return f.rowH * 0.32 }

// paint emits the frame. scenario is the legend entry pointed at, -1 for
// none: the estimates of the others are then drawn faint.
func (f *frame) paint(hovered Point, scenario int) {
	m, p := f.in.Model, f.pal
	if !f.in.HideLegend {
		for _, it := range f.legend {
			cy := it.y + legendRowH/2
			ink := p.ink2
			if it.scenario >= 0 {
				paintMarker(it.scenario, it.x+6, cy, 4.5, p.scenario[it.scenario], p.outline)
				if it.scenario == scenario {
					ink = p.ink
				}
			} else {
				// Upright, as the line is on the rows.
				c.PaintRectFilled(it.x+5, cy-7, it.x+7, cy+7, 0, p.ink).Send()
			}
			text(it.x+legendSw+6, cy, anchorStart, anchorCenter, it.label, styletokens.CaptionPt, ink)
		}
	}
	top, bottom := f.mt, f.mt+float32(len(m.Services))*f.rowH
	right := f.ml + f.pw
	for _, t := range f.ticks {
		x := f.px(t)
		c.PaintLine(x, top, x, bottom, p.grid, 1).Send()
		label := FormatHours(t)
		// Centred on the tick, but never past the canvas's edge.
		tx := min(x, f.w-tickEdge-textmetrics.Width(label, textmetrics.Monospace(styletokens.CaptionPt))/2)
		mono(tx, bottom+6, anchorMiddle, anchorTop, label, p.ink2)
		if f.tall {
			mono(tx, top-4, anchorMiddle, anchorBottom, label, p.ink2)
		}
	}
	text(f.ml+f.pw/2, f.h-4, anchorMiddle, anchorBottom, "Estimated time to recover (log scale)", styletokens.CaptionPt, p.ink2)
	sel := f.in.State.Selected()
	for s, name := range m.Services {
		yc := f.rowY(s)
		tx := f.px(m.ToleranceHours[s])
		b := f.band()
		c.PaintRectFilled(tx, yc-b, right, yc+b, 0, p.breach).Send()
		c.PaintLine(f.ml, yc, right, yc, p.grid, 1).Send()
		c.PaintLine(tx, yc-b, tx, yc+b, p.ink, 2).Send()
		text(f.ml-10, yc-2, anchorEnd, anchorBottom, nameElide(name, f.ml-14), f.nameFS, p.ink)
		mono(f.ml-10, yc+2, anchorEnd, anchorTop,
			textmetrics.Elide(f.summaries[s], f.ml-14, textmetrics.Monospace(styletokens.CaptionPt)), p.ink2)
		for k, pt := range f.points[s] {
			if !pt.ok {
				continue
			}
			here := Point{Service: s, Scenario: k}
			if here == sel {
				c.PaintCircleStroke(pt.x, pt.y, pointR+4, p.ink, styletokens.StrokeStrong).Send()
			} else if here == hovered {
				c.PaintCircleStroke(pt.x, pt.y, pointR+3, p.ink2, styletokens.StrokeRegular).Send()
			}
			if scenario >= 0 && k != scenario {
				paintMarker(k, pt.x, pt.y, pointR, p.faint[k], color.Color{})
				continue
			}
			paintMarker(k, pt.x, pt.y, pointR, p.scenario[k], p.outline)
		}
	}
}

func text(x, y float32, ah, av uint8, s string, fs float32, col color.Color) {
	c.PaintText(x, y, ah, av, s, fs, col).Send()
}

// mono is the face numbers are set in: ticks and the breach summary.
func mono(x, y float32, ah, av uint8, s string, col color.Color) {
	c.PaintText(x, y, ah, av, s, styletokens.CaptionPt, col).Monospace().Send()
}

// scenarioHues is how many scenarios the qualitative cycle tells apart by
// colour; the next so many take another marker shape.
const scenarioHues = 7

// paintMarker draws scenario k's marker about (x, y): a disc for the first
// scenarioHues scenarios, then a square, a diamond and a triangle, each about
// as large as the disc of radius r. A thin outline in the text's ink keeps the
// light hues readable on a light canvas; the zero colour draws none.
func paintMarker(k int, x, y, r float32, fill, outline color.Color) {
	var xs, ys []float32
	switch k / scenarioHues % 4 {
	case 0:
		c.PaintCircleFilled(x, y, r, fill).Send()
		if outline != (color.Color{}) {
			c.PaintCircleStroke(x, y, r, outline, styletokens.StrokeHair).Send()
		}
		return
	case 1:
		d := r * 0.9
		xs, ys = []float32{x - d, x + d, x + d, x - d, x - d}, []float32{y - d, y - d, y + d, y + d, y - d}
	case 2:
		d := r * 1.3
		xs, ys = []float32{x, x + d, x, x - d, x}, []float32{y - d, y, y + d, y, y - d}
	default:
		d := r * 1.2
		xs, ys = []float32{x, x + d, x - d, x}, []float32{y - d, y + d*0.8, y + d*0.8, y - d}
	}
	n := len(xs) - 1
	c.PaintPolygonFilled(xs[:n], ys[:n], fill).Send()
	if outline != (color.Color{}) {
		c.PaintPolyline(xs, ys, outline, styletokens.StrokeHair).Send()
	}
}

func nameWidth(s string) float32 {
	return textmetrics.Width(s, textmetrics.Proportional(styletokens.BodyPt))
}

func nameElide(s string, avail float32) string {
	return textmetrics.Elide(s, avail, textmetrics.Proportional(styletokens.BodyPt))
}

func captionWidth(s string) float32 {
	return textmetrics.Width(s, textmetrics.Proportional(styletokens.CaptionPt))
}

func captionElide(s string, avail float32) string {
	return textmetrics.Elide(s, avail, textmetrics.Proportional(styletokens.CaptionPt))
}
