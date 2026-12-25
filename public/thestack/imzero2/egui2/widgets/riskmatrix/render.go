package riskmatrix

import (
	"math"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/observability/eh"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// ModeE is the matrix's reading.
type ModeE uint8

const (
	// ModeBanded is the familiar grid: each risk placed in the cell its
	// interval midpoints fall in, cells shaded by expected loss.
	ModeBanded ModeE = iota
	// ModeContinuous drops the bands: log–log axes, each risk's range as a
	// box, lines of equal expected annual loss.
	ModeContinuous
)

// State is the host-owned part of the matrix that survives a frame: the
// reading, whether inherent ratings are drawn, and the selected risk. The zero
// value is the banded reading with nothing selected. Keep it at one address —
// the inherent toggle binds to it.
type State struct {
	Mode         ModeE
	ShowInherent bool
	// sel is the selected risk's index + 1, so the zero value selects none.
	sel int
	// labels is the layout the dots' labels are placed with; kept here for
	// its scratch, not for anything it remembers.
	labels pointlabel.Layout
}

// SetSelected selects risk i; a negative i clears the selection.
func (inst *State) SetSelected(i int) { inst.sel = max(i, -1) + 1 }

// Selected is the selected risk's index, -1 when none.
func (inst *State) Selected() int { return inst.sel - 1 }

// Input is one frame of the matrix.
type Input struct {
	// Ids is the host's id stack and ScopeKey this matrix's scope under it;
	// empty is "riskmatrix".
	Ids      *c.WidgetIdStack
	ScopeKey string

	Model *Model
	State *State

	// Bands bins the banded reading; the zero value is DefaultBands.
	Bands Bands
	// FormatImpact formats an amount — an impact, an expected loss — for
	// labels and tooltips; nil is FormatCompact, a number with no unit. The
	// widget assumes no unit of its own: the host that knows one says it here.
	FormatImpact func(v float64) string
	// ImpactUnit names the unit on the impact axis's title ("EUR", "h"); empty
	// is a title without one.
	ImpactUnit string

	// Width and Height are the canvas in points; zero is 760 × 470. The
	// control row, when shown, sits above the canvas and is not counted.
	Width, Height float32
	// HideControls drops the reading buttons and the inherent toggle, for a
	// host that sets State itself.
	HideControls bool
	// HideKey drops the key at the right. A canvas narrower than 620 points
	// draws none either way.
	HideKey bool
}

// Result is what a frame drew and what the pointer did, one frame behind
// like every canvas readback.
type Result struct {
	// Hovered is the risk under the pointer, Clicked the one clicked; -1 for
	// none.
	Hovered, Clicked int
	// Width and Height are the canvas drawn.
	Width, Height float32
	// Err is set when the input cannot be drawn; a short message is drawn in
	// its place.
	Err error
}

const (
	defaultScopeKey         = "riskmatrix"
	defaultWidth    float32 = 760
	defaultHeight   float32 = 470
	narrowWidth     float32 = 620

	anchorStart  uint8 = 0
	anchorMiddle uint8 = 1
	anchorEnd    uint8 = 2
	anchorTop    uint8 = 0
	anchorCenter uint8 = 1
	anchorBottom uint8 = 2

	dotR       float32 = 6.5
	keyMinW    float32 = 230
	keyMaxW    float32 = 380
	keyInset   float32 = 24 // the plot's edge to the key's text
	keyPadR    float32 = 8
	keyColGap  float32 = 8
	keyRowH    float32 = 19
	growFactor         = 1.15 // each band 15% larger than the one before, toward the high-risk corner
)

func (in Input) scopeKey() string {
	if in.ScopeKey == "" {
		return defaultScopeKey
	}
	return in.ScopeKey
}

// Render draws the matrix.
func Render(in Input) (res Result) {
	res.Hovered, res.Clicked = -1, -1
	switch {
	case in.Ids == nil:
		res.Err = eh.Errorf("riskmatrix: no id stack")
		return
	case in.State == nil:
		res.Err = eh.Errorf("riskmatrix: no State")
	}
	if res.Err == nil {
		res.Err = in.Model.Validate()
	}
	var bands Bands
	if res.Err == nil {
		bands, res.Err = in.Bands.forModel(in.Model).resolved()
	}
	if res.Err != nil {
		for rt := range c.RichTextLabel(res.Err.Error()) {
			rt.Small().Weak()
		}
		return
	}
	for range c.IdScope(in.Ids.PrepareStr(in.scopeKey())) {
		if !in.HideControls {
			in.renderControls(bands)
		}
		f := newFrame(in, bands)
		res.Hovered, res.Clicked = f.declareRegions()
		f.paint(res.Hovered)
		c.PaintCanvas(in.Ids.PrepareStr("canvas"), f.w, f.h).
			Background(f.pal.bg).
			Sense(true, false, true).
			Send()
		res.Width, res.Height = f.w, f.h
	}
	return
}

// renderControls is the reading switch and the inherent toggle. The toggle is
// absent when the register keeps no inherent rating — a checkbox that can
// change nothing is noise.
func (in Input) renderControls(bands Bands) {
	st := in.State
	nl, ni := len(bands.LikelihoodEdges)-1, len(bands.ImpactEdges)-1
	banded := "Banded " + num(float64(nl)) + "×" + num(float64(ni))
	for range c.Horizontal().KeepIter() {
		selector.Segmented(in.Ids, "mode", &st.Mode).
			Option(ModeBanded, banded).
			Option(ModeContinuous, "Continuous with ranges").
			Inline().Send()
		if in.Model.HasInherent() {
			c.AddSpace(styletokens.GapSections(styletokens.ActiveDensity()))
			c.Checkbox(in.Ids.PrepareStr("inherent"), st.ShowInherent, "Show inherent → residual").SendRespVal(&st.ShowInherent)
		}
	}
	c.AddSpace(styletokens.GapItems(styletokens.ActiveDensity()))
}

// palette is a frame's colours, every one from the design system.
type palette struct {
	bg, area, grid, axis, border color.Color
	ink, ink2                    color.Color
	ramp                         []color.Color
	// rawRamp and rawMark are ramp and mark as tokens, for measuring.
	rawRamp                    []styletokens.RGBA8
	rawMark                    styletokens.RGBA8
	mark, markFill, markStroke color.Color
}

func tok(t styletokens.RGBA8) color.Color { return color.Hex(t.AsHex()) }

func tokA(t styletokens.RGBA8, a uint8) color.Color { return color.Hex(t.AsHex()&^0xff | uint32(a)) }

// newPalette resolves the colours for n shade classes.
//
// The risk dots are the theme's extreme ink — white on the dark canvas,
// near-black on the light one — ringed in the canvas colour. No qualitative
// slot will do: the dots must stay disjoint from every semantic Default in
// every theme (ADR-0029 §SD4, measured as the colour generators' cross-palette
// check does), and each Okabe-Ito entry comes within that check's advisory
// distance of one theme's status colours or other. The extreme ink clears it
// in both themes, and selectRamp keeps every class 3:1 from it.
//
// The shade classes come from the IDS sequential palette rampSequential
// resolves, cut to what selectRamp measures against the canvas: magnitude maps
// to contrast against it, the lowest class nearest and the highest farthest.
func newPalette(n int) (p palette) {
	p.bg = tok(styletokens.NeutralBgFaint)
	p.area = tok(styletokens.NeutralBgSurface)
	p.grid = tokA(styletokens.NeutralBorderFaint, 0x50)
	p.axis = tok(styletokens.NeutralBorderFaint)
	p.border = tokA(styletokens.NeutralBorderDefault, 0x60)
	p.ink = tok(styletokens.NeutralTextPrimary)
	p.ink2 = tok(styletokens.NeutralTextSecondary)
	p.rawRamp = rampFor(rampSequential(), n)
	p.ramp = make([]color.Color, n)
	for i, r := range p.rawRamp {
		p.ramp[i] = tok(r)
	}
	p.rawMark = styletokens.NeutralTextExtreme
	p.mark = tok(p.rawMark)
	p.markFill = tokA(p.rawMark, 0x1a)
	p.markStroke = tokA(p.rawMark, 0x8c)
	return
}

// frame is one frame's geometry: the canvas, the plot rect, every risk's
// place, and the hit regions' marks. Built before anything is emitted.
type frame struct {
	in     Input
	bands  Bands
	pal    palette
	format func(float64) string
	w, h   float32
	narrow bool
	key    bool
	keyW   float32 // the key's width, when there is one
	// the key's rows, as model indices, and its columns' widths
	keyRows         []int
	keyIdW, keyLoss float32
	keyMore         int
	outside, of     int // Model.AppetiteCount
	// the plot rect
	ml, mt, pw, ph float32
	// banded: band boundaries in canvas points, xs left to right, ys bottom
	// to top.
	xs, ys []float32
	// continuous: the log axes.
	xMin, xMax, yMin, yMax float64
	res, inh               [][2]float32
	hasInh                 []bool
	marks                  []mark
}

func newFrame(in Input, bands Bands) (f *frame) {
	f = &frame{in: in, bands: bands, format: in.FormatImpact,
		w: in.Width, h: in.Height}
	if f.format == nil {
		f.format = FormatCompact
	}
	if f.w <= 0 {
		f.w = defaultWidth
	}
	if f.h <= 0 {
		f.h = defaultHeight
	}
	f.pal = newPalette(len(bands.ShadeEdges) + 1)
	f.narrow = f.w < narrowWidth
	f.key = !in.HideKey && !f.narrow
	f.ml = f.likelihoodAxisW()
	mr := float32(16)
	f.mt = 30
	f.outside, f.of = in.Model.AppetiteCount()
	if f.key {
		f.layoutKey()
		mr = f.keyW
	}
	mb := float32(62)
	f.pw, f.ph = max(f.w-f.ml-mr, 60), max(f.h-f.mt-mb, 60)

	m := in.Model
	n := m.Len()
	f.res, f.inh, f.hasInh = make([][2]float32, n), make([][2]float32, n), make([]bool, n)
	if in.State.Mode == ModeContinuous {
		f.layoutContinuous()
	} else {
		f.layoutBanded()
	}
	f.declareRiskMarks()
	f.declareKeyMarks()
	return
}

// likelihoodAxisW is the room left of the plot: what the likelihood labels
// take in either reading, so switching between them does not move the plot,
// up to a share of the canvas past which a long label is cut.
func (f *frame) likelihoodAxisW() float32 {
	w := monoWidth(returnPeriodText(0.001))
	for _, l := range f.bands.likelihoodLabels() {
		w = max(w, monoWidth(l))
	}
	w += axisLabelGap + 4
	if !f.narrow {
		w = max(w, 112)
	}
	return min(w, max(f.w*0.3, 92))
}

// axisLabelGap stands between the likelihood labels and the plot.
const axisLabelGap float32 = 8

// showInherent reports whether the inherent arrows are drawn this frame.
func (f *frame) showInherent() bool {
	return f.in.State.ShowInherent && f.in.Model.HasInherent()
}

func (f *frame) layoutBanded() {
	b := f.bands
	nl, ni := len(b.LikelihoodEdges)-1, len(b.ImpactEdges)-1
	f.xs = growingSteps(f.ml, f.pw, ni, 1)
	f.ys = growingSteps(f.mt+f.ph, f.ph, nl, -1)
	pos := func(p, imp float64) [2]float32 {
		li, ii := bandIndex(b.LikelihoodEdges, p), bandIndex(b.ImpactEdges, imp)
		fy := fracIn(b.LikelihoodEdges[li], b.LikelihoodEdges[li+1], p)
		fx := fracIn(b.ImpactEdges[ii], b.ImpactEdges[ii+1], imp)
		return [2]float32{f.xs[ii] + float32(fx)*(f.xs[ii+1]-f.xs[ii]), f.ys[li] - float32(fy)*(f.ys[li]-f.ys[li+1])}
	}
	m := f.in.Model
	inCell := make([][]string, nl*ni)
	for i := range m.Len() {
		p, imp := gmean(m.PLo[i], m.PHi[i]), gmean(m.ImpactLo[i], m.ImpactHi[i])
		f.res[i] = pos(p, imp)
		cell := bandIndex(b.LikelihoodEdges, p)*ni + bandIndex(b.ImpactEdges, imp)
		inCell[cell] = append(inCell[cell], m.Ids[i])
		if p, imp, ok := m.inherent(i); ok {
			f.inh[i], f.hasInh[i] = pos(gmean(p[0], p[1]), gmean(imp[0], imp[1])), true
		}
	}
	labL, labI := b.likelihoodLabels(), b.impactLabels(f.format)
	shades := b.shadeLabels(f.format)
	for li := range nl {
		for ii := range ni {
			f.marks = append(f.marks, mark{risk: -1,
				x0: f.xs[ii], y0: f.ys[li+1], x1: f.xs[ii+1], y1: f.ys[li],
				label: labL[li] + " × " + labI[ii],
				tip:   "Expected loss at the cell centre " + shades[b.cellShade(li, ii)] + " / yr\n" + cellRisksText(inCell[li*ni+ii])})
		}
	}
}

// cellRisksText names the risks a cell holds, the first few by id: dots that
// share a spot cover each other, and the cell can still say who is there.
func cellRisksText(ids []string) string {
	const most = 6
	switch n := len(ids); {
	case n == 0:
		return "No risk here"
	case n == 1:
		return "1 risk: " + ids[0]
	case n > most:
		return num(float64(n)) + " risks: " + strings.Join(ids[:most], ", ") + " and " + num(float64(n-most)) + " more"
	default:
		return num(float64(n)) + " risks: " + strings.Join(ids, ", ")
	}
}

// growingSteps splits span into n steps that grow by growFactor, from origin
// in direction dir (+1 right, -1 up). It returns the n+1 boundaries.
func growingSteps(origin, span float32, n int, dir float32) (out []float32) {
	sum := 0.0
	for i := range n {
		sum += math.Pow(growFactor, float64(i))
	}
	out = make([]float32, n+1)
	out[0] = origin
	for i := range n {
		out[i+1] = out[i] + dir*span*float32(math.Pow(growFactor, float64(i))/sum)
	}
	return
}

// fracIn is v's place within [lo, hi] on a log scale, kept off the cell's
// edges so a mark never sits on a boundary it does not belong to.
func fracIn(lo, hi, v float64) float64 {
	t := (math.Log(v) - math.Log(lo)) / (math.Log(hi) - math.Log(lo))
	return math.Min(0.85, math.Max(0.15, t))
}

func (f *frame) layoutContinuous() {
	m := f.in.Model
	b := f.bands
	xLo, xHi := b.ImpactEdges[0], b.ImpactEdges[len(b.ImpactEdges)-1]
	yLo, yHi := b.LikelihoodEdges[0], b.LikelihoodEdges[len(b.LikelihoodEdges)-1]
	for i := range m.Len() {
		xLo, xHi = math.Min(xLo, m.ImpactLo[i]), math.Max(xHi, m.ImpactHi[i])
		yLo, yHi = math.Min(yLo, m.PLo[i]), math.Max(yHi, m.PHi[i])
		if p, imp, ok := m.inherent(i); ok && f.showInherent() {
			xLo, xHi = math.Min(xLo, imp[0]), math.Max(xHi, imp[1])
			yLo, yHi = math.Min(yLo, p[0]), math.Max(yHi, p[1])
		}
	}
	f.xMin, f.xMax = decadeFloor(xLo), decadeCeil(xHi)
	f.yMin, f.yMax = decadeFloor(yLo), decadeCeil(yHi)
	for i := range m.Len() {
		f.res[i] = [2]float32{f.px(gmean(m.ImpactLo[i], m.ImpactHi[i])), f.py(gmean(m.PLo[i], m.PHi[i]))}
		if p, imp, ok := m.inherent(i); ok {
			f.inh[i], f.hasInh[i] = [2]float32{f.px(gmean(imp[0], imp[1])), f.py(gmean(p[0], p[1]))}, true
		}
	}
}

func decadeFloor(v float64) float64 { return math.Pow(10, math.Floor(math.Log10(v)+1e-9)) }
func decadeCeil(v float64) float64  { return math.Pow(10, math.Ceil(math.Log10(v)-1e-9)) }

// px / py place an impact and a likelihood on the continuous axes.
func (f *frame) px(v float64) float32 {
	return f.ml + float32((math.Log(v)-math.Log(f.xMin))/(math.Log(f.xMax)-math.Log(f.xMin)))*f.pw
}

func (f *frame) py(v float64) float32 {
	return f.mt + f.ph - float32((math.Log(v)-math.Log(f.yMin))/(math.Log(f.yMax)-math.Log(f.yMin)))*f.ph
}

// riskLabel is what a risk is called: "R1 · name", the id the dot is
// labelled with, then the risk's name when it has one.
func (inst *Model) riskLabel(i int) string {
	label := inst.Ids[i]
	if name := inst.name(i); name != label {
		label += " · " + name
	}
	return label
}

// riskTip is a risk's figures: its two ranges, the expected loss they come to,
// that loss against the appetite, and the rating before controls.
func (f *frame) riskTip(i int) string {
	m := f.in.Model
	tip := "Likelihood " + pctText(m.PLo[i]) + "–" + pctText(m.PHi[i]) + " / yr"
	if period := periodRangeText(m.PLo[i], m.PHi[i]); period != "" {
		tip += ", " + period
	}
	tip += "\nImpact " + f.format(m.ImpactLo[i]) + "–" + f.format(m.ImpactHi[i]) +
		"\nExpected loss about " + lossText(m.ExpectedLoss(i), f.format) + " / yr"
	if a, ok := m.appetite(i); ok {
		tip += "\nAppetite " + f.format(a) + " / yr"
		if m.OutsideAppetite(i) {
			tip += " · outside"
		} else {
			tip += " · within"
		}
	}
	if p, imp, ok := m.inherent(i); ok {
		tip += "\nInherent " + pctText(p[0]) + "–" + pctText(p[1]) + " / yr, " + f.format(imp[0]) + "–" + f.format(imp[1])
	}
	return tip
}

// declareRiskMarks adds one mark per risk dot.
func (f *frame) declareRiskMarks() {
	m := f.in.Model
	for i := range m.Len() {
		f.marks = append(f.marks, mark{risk: i, circle: true, cx: f.res[i][0], cy: f.res[i][1], r: dotR,
			label: m.riskLabel(i), tip: f.riskTip(i)})
	}
}

// declareKeyMarks adds one mark per row of the key.
func (f *frame) declareKeyMarks() {
	for k, i := range f.keyRows {
		x0, y0, x1, y1 := f.keyRowRect(k)
		f.marks = append(f.marks, mark{risk: i, key: true, x0: x0, y0: y0, x1: x1, y1: y1,
			label: "Key: " + f.in.Model.riskLabel(i), tip: f.riskTip(i)})
	}
}

// paint emits every paint opcode of the frame; the caller emits the canvas.
func (f *frame) paint(hovered int) {
	if f.in.State.Mode == ModeContinuous {
		f.paintContinuous()
	} else {
		f.paintBanded()
	}
	p := f.pal
	text(f.ml+f.pw/2, f.h-8, anchorMiddle, anchorBottom, impactAxisTitle(f.in.ImpactUnit), styletokens.CaptionPt, p.ink2)
	text(4, 4, anchorStart, anchorTop, "Likelihood per year", styletokens.CaptionPt, p.ink2)
	f.paintRisks(hovered)
	if f.key {
		f.paintKey(hovered)
	} else if f.outside > 0 {
		// With no key the diamonds are explained above the plot.
		s := appetiteCountText(f.outside, f.of)
		x, y := f.ml+f.pw-4, f.mt-12
		text(x, y, anchorEnd, anchorCenter, s, styletokens.CaptionPt, p.ink)
		f.paintDot(x-captionWidth(s)-10, y, 5, true)
	}
}

// impactAxisTitle is the impact axis's title, with the unit when one is known.
func impactAxisTitle(unit string) string {
	if unit == "" {
		return "Impact if it happens (range midpoint)"
	}
	return "Impact if it happens (" + unit + ", range midpoint)"
}

func (f *frame) paintBanded() {
	b, p := f.bands, f.pal
	nl, ni := len(b.LikelihoodEdges)-1, len(b.ImpactEdges)-1
	for li := range nl {
		for ii := range ni {
			c.PaintRectFilled(f.xs[ii]+1, f.ys[li+1]+1, f.xs[ii+1]-1, f.ys[li]-1, 3, p.ramp[b.cellShade(li, ii)]).Send()
		}
	}
	labL, labI := b.likelihoodLabels(), b.impactLabels(f.format)
	for li, l := range labL {
		mono(f.ml-axisLabelGap, (f.ys[li]+f.ys[li+1])/2, anchorEnd, anchorCenter, monoElide(l, f.ml-axisLabelGap-4), p.ink2)
	}
	if !f.impactLabelsFit(labI) && len(b.ImpactLabels) != ni {
		// Too narrow for the ranges: name the boundaries between them instead,
		// which say the same in half the width.
		for ii := 1; ii < ni; ii++ {
			mono(f.xs[ii], f.mt+f.ph+12, anchorMiddle, anchorTop, f.format(b.ImpactEdges[ii]), p.ink2)
		}
		return
	}
	for ii, l := range labI {
		mono((f.xs[ii]+f.xs[ii+1])/2, f.mt+f.ph+12, anchorMiddle, anchorTop, monoElide(l, f.xs[ii+1]-f.xs[ii]-4), p.ink2)
	}
}

// impactLabelsFit reports whether every impact band's label fits its column.
func (f *frame) impactLabelsFit(labels []string) bool {
	for ii, l := range labels {
		if monoWidth(l) > f.xs[ii+1]-f.xs[ii]-4 {
			return false
		}
	}
	return true
}

func (f *frame) paintContinuous() {
	p := f.pal
	x0, y0, x1, y1 := f.ml, f.mt, f.ml+f.pw, f.mt+f.ph
	c.PaintRectFilled(x0, y0, x1, y1, 0, p.area).Send()
	for v := f.xMin; v <= f.xMax*1.0001; v *= 10 {
		x := f.px(v)
		c.PaintLine(x, y0, x, y1, p.grid, 1).Send()
		mono(x, y1+12, anchorMiddle, anchorTop, f.format(v), p.ink2)
	}
	for v := f.yMin; v <= f.yMax*1.0001; v *= 10 {
		y := f.py(v)
		c.PaintLine(x0, y, x1, y, p.grid, 1).Send()
		mono(x0-8, y, anchorEnd, anchorCenter, returnPeriodText(v), p.ink2)
	}
	c.PaintClipPush(x0, y0, x1, y1).Send()
	// Lines of equal expected annual loss: p·I = e is a straight line of
	// slope -1 on log–log axes. Drawn at the decades the shade classes span.
	appetite, hasAppetite := f.in.Model.commonAppetite()
	isos := f.isoLosses()
	for _, e := range isos {
		c.PaintLine(f.px(e/f.yMax), f.py(f.yMax), f.px(e/f.yMin), f.py(f.yMin), p.axis, 1).Send()
	}
	m := f.in.Model
	for i := range m.Len() {
		bx0, bx1 := f.px(m.ImpactLo[i]), f.px(m.ImpactHi[i])
		by0, by1 := f.py(m.PHi[i]), f.py(m.PLo[i])
		c.PaintRectFilled(bx0, by0, bx1, by1, 2, p.markFill).Send()
		c.PaintRectStroke(bx0, by0, bx1, by1, 2, p.markStroke, styletokens.StrokeHair).Send()
	}
	if hasAppetite {
		c.PaintLine(f.px(appetite/f.yMax), f.py(f.yMax), f.px(appetite/f.yMin), f.py(f.yMin), p.mark, styletokens.StrokeStrong).Send()
	}
	c.PaintClipPop().Send()
	// The lines run through their own labels, so each stands on the plot's
	// colour.
	lineLabel := func(x, y float32, ah, av uint8, s string, ink color.Color) {
		f.paintTextBacking(x, y, ah, av, s, p.area)
		mono(x, y, ah, av, s, ink)
	}
	for _, e := range isos {
		if hasAppetite && math.Abs(e/appetite-1) < 1e-6 {
			continue // the appetite line is this one, and says so
		}
		if x, y, ah, av, ok := f.isoLabelAt(e); ok {
			lineLabel(x, y, ah, av, f.format(e)+"/yr", p.ink2)
		}
	}
	if x, y, ok := f.appetiteLabelAt(appetite); hasAppetite && ok {
		lineLabel(x, y, anchorStart, anchorTop, appetiteLineText(appetite, f.format), p.ink)
	}
	if !f.narrow {
		text(x1-4, y0-4, anchorEnd, anchorBottom, "Diagonal lines: equal expected annual loss", styletokens.CaptionPt, p.ink2)
	}
}

// isoLabelAt is where the line of expected annual loss e is labelled: where it
// leaves the plot, at the right edge when it reaches that, else at the top
// edge, else at the bottom one. ok is false for a line that does not cross the
// plot, or meets it in a corner only.
func (f *frame) isoLabelAt(e float64) (x, y float32, ah, av uint8, ok bool) {
	const eps = 1e-9 // the axes and the losses are decades, equal to rounding
	if e <= f.xMin*f.yMin*(1+eps) || e >= f.xMax*f.yMax*(1-eps) {
		return
	}
	if pr := e / f.xMax; pr >= f.yMin*(1-eps) {
		return f.ml + f.pw - 4, f.py(pr) - 4, anchorEnd, anchorBottom, true
	}
	if imp := e / f.yMax; imp >= f.xMin*(1-eps) {
		return f.px(imp) + 4, f.mt + 4, anchorStart, anchorTop, true
	}
	return f.px(e/f.yMin) + 4, f.mt + f.ph - 4, anchorStart, anchorBottom, true
}

// appetiteLineText is the label on the appetite's line.
func appetiteLineText(a float64, format func(float64) string) string {
	return "Appetite " + format(a) + "/yr"
}

// appetiteLabelAt is where the appetite's line is named: at its upper end,
// where the lines of equal loss name themselves only when they leave there.
// Below the top edge's own labels, and right of the line, moved down it past
// any dot it would cover; ok is false for a line that does not cross the plot.
func (f *frame) appetiteLabelAt(a float64) (x, y float32, ok bool) {
	if a <= f.xMin*f.yMin || a >= f.xMax*f.yMax {
		return
	}
	const drop = 20 // one label's height and a gap
	y = f.mt
	if a/f.yMax < f.xMin {
		y = f.py(a / f.xMin)
	}
	y0 := min(y+drop, f.mt+f.ph-drop)
	w := monoWidth(appetiteLineText(a, f.format))
	// The line's x at a height, by its slope on the canvas.
	perY := math.Log(f.yMax/f.yMin) / float64(f.ph)
	at := func(y float32) float32 {
		pr := f.yMax * math.Exp(-float64(y-f.mt)*perY)
		return max(min(f.px(a/pr)+10, f.ml+f.pw-w-4), f.ml+4)
	}
	for y = y0; y <= f.mt+f.ph-drop; y += drop / 2 {
		if x = at(y); f.clearOfDots(x, y, x+w, y+styletokens.CaptionPt+2) {
			return x, y, true
		}
	}
	return at(y0), y0, true // dots all along it: the label goes under them
}

// clearOfDots reports whether a box covers no risk's dot, nor an inherent
// position while those are drawn.
func (f *frame) clearOfDots(x0, y0, x1, y1 float32) bool {
	covers := func(p [2]float32, r float32) bool {
		return p[0] > x0-r && p[0] < x1+r && p[1] > y0-r && p[1] < y1+r
	}
	inherent := f.showInherent()
	for i := range f.res {
		if covers(f.res[i], f.markR(i)+2) || inherent && f.hasInh[i] && covers(f.inh[i], 8) {
			return false
		}
	}
	return true
}

// isoLosses are the decades of expected annual loss drawn as lines in the
// continuous reading: those from the first shade boundary to three times the
// last, so the lines and the banded shades describe the same losses.
func (f *frame) isoLosses() (out []float64) {
	s := f.bands.ShadeEdges
	lo, hi := s[0], s[len(s)-1]*3
	for e := decadeCeil(lo); e <= hi; e *= 10 {
		out = append(out, e)
	}
	return
}

// returnPeriodText labels a likelihood gridline: "1 in 100 yr", "every yr".
func returnPeriodText(p float64) string {
	switch {
	case p >= 0.9999 && p <= 1.0001:
		return "every yr"
	case p > 1:
		return num(roundSig2(p)) + " per yr"
	}
	return "1 in " + num(roundSig2(1/p)) + " yr"
}

// selRing is how far the selected dot's ring stands off its rim.
const selRing float32 = 4

// paintDot draws a risk's mark at radius r: a disc, or a diamond for a risk
// outside its appetite. The shape says it and not a colour, because the marks
// keep one ink on every cell shade (newPalette).
func (f *frame) paintDot(x, y, r float32, outside bool) {
	p := f.pal
	if !outside {
		c.PaintCircleFilled(x, y, r, p.mark).Send()
		c.PaintCircleStroke(x, y, r, p.bg, styletokens.StrokeStrong).Send()
		return
	}
	d := r * 1.3 // a diamond of about the disc's area
	xs, ys := []float32{x, x + d, x, x - d, x}, []float32{y - d, y, y + d, y, y - d}
	c.PaintPolygonFilled(xs[:4], ys[:4], p.mark).Send()
	c.PaintPolyline(xs, ys, p.bg, styletokens.StrokeRegular).Send()
}

func (f *frame) paintRisks(hovered int) {
	p := f.pal
	m := f.in.Model
	if f.showInherent() {
		for i := range m.Len() {
			if !f.hasInh[i] {
				continue
			}
			a, r := f.inh[i], f.res[i]
			dx, dy := r[0]-a[0], r[1]-a[1]
			d := float32(math.Hypot(float64(dx), float64(dy)))
			c.PaintCircleFilled(a[0], a[1], 5, p.bg).Send()
			// The mark's ink, which selectRamp keeps 3:1 from every class; the
			// secondary ink has no such floor and sinks into the high classes.
			c.PaintCircleStroke(a[0], a[1], 5, p.mark, styletokens.StrokeRegular).Send()
			if d > arrowMinLen {
				paintArrow(a[0], a[1], r[0], r[1], d, p.mark)
			}
		}
	}
	place, placed := f.layoutLabels()
	sel := f.in.State.Selected()
	chips := f.in.State.Mode != ModeContinuous
	lh := float32(styletokens.CaptionPt) + 2
	for i := range place {
		// Dotted, and in the secondary ink: the solid lines here are arrows.
		place[i].PaintLeaderDotted(p.ink2)
	}
	if chips {
		for i := range place {
			pl := &place[i]
			f.paintLabelChip(pl.X, pl.Y, pl.AnchorH, pl.AnchorV, m.Ids[pl.Index])
		}
	}
	for i := range m.Len() {
		x, y := f.res[i][0], f.res[i][1]
		if i == sel {
			c.PaintCircleStroke(x, y, dotR+selRing, p.ink, styletokens.StrokeStrong).Send()
		} else if i == hovered {
			c.PaintCircleStroke(x, y, dotR+3, p.ink2, styletokens.StrokeRegular).Send()
		}
		f.paintDot(x, y, dotR, m.OutsideAppetite(i))
	}
	for i := range place {
		pl := &place[i]
		if !chips {
			pl.PaintBacking(monoWidth(m.Ids[pl.Index]), lh, p.area)
		}
		mono(pl.X, pl.Y, pl.AnchorH, pl.AnchorV, m.Ids[pl.Index], p.ink)
	}
	// A dot whose label found no place shows it while it is selected or
	// under the pointer, where it would sit alone and over what is there.
	for _, i := range [2]int{sel, hovered} {
		if i < 0 || i >= m.Len() || placed[i] {
			continue
		}
		x, y, ah, av := f.labelHome(i)
		f.paintLabelChip(x, y, ah, av, m.Ids[i])
		mono(x, y, ah, av, m.Ids[i], p.ink)
		placed[i] = true // so a dot both selected and hovered is labelled once
	}
}

// labelLeaderMax is how far from its dot a label may be put, on a leader.
// Short: past a cell or so the id is easier found in the key.
const labelLeaderMax = 40

// labelGap is the room between a dot's rim and its label at home: what the
// layout's padding around a label and around a dot takes, and a pixel, so a
// label's own dot is never what keeps it from its home.
const labelGap float32 = 5

// markR is the radius risk i's mark takes from its label: the dot's rim, or
// the ring around the selected one.
func (f *frame) markR(i int) float32 {
	if i == f.in.State.Selected() {
		return dotR + selRing
	}
	return dotR
}

// labelHome is where risk i's label goes when nothing is in the way: right
// of its dot, or — with an arrow arriving from the inherent position — on
// the side facing away from it.
func (f *frame) labelHome(i int) (x, y float32, ah, av uint8) {
	if f.showInherent() && f.hasInh[i] {
		return labelAwayFromArrow(f.inh[i], f.res[i], f.markR(i))
	}
	return f.res[i][0] + f.markR(i) + labelGap, f.res[i][1], anchorStart, anchorCenter
}

// layoutLabels places the dots' labels (package pointlabel): each at its
// home where that is free, else at another place beside its dot or a short
// way off on a leader, clear of every dot, of the inherent rings and of the
// other labels, and off the arrows where it can. Dots that share a spot are
// then each named, where their labels used to be drawn over each other.
// placed says, per risk, whether its label has a place; one that has none
// is left to the key and the dot's tooltip.
//
// The layout is made from the frame alone, so the same register draws the
// same picture.
func (f *frame) layoutLabels() (place []pointlabel.Placement, placed []bool) {
	m := f.in.Model
	n := m.Len()
	placed = make([]bool, n)
	l := &f.in.State.labels
	l.Opts = pointlabel.Options{NoMemory: true, LeaderMax: labelLeaderMax}
	l.Begin(f.ml, f.mt, f.ml+f.pw, f.mt+f.ph, f.ml, f.mt)
	if a, ok := m.commonAppetite(); ok && f.in.State.Mode == ModeContinuous {
		if x, y, ok := f.appetiteLabelAt(a); ok {
			l.Block(x-2, y-1, x+monoWidth(appetiteLineText(a, f.format))+2, y+styletokens.CaptionPt+3)
		}
	}
	inherent := f.showInherent()
	for i := range n {
		l.Mark(f.res[i][0], f.res[i][1], f.markR(i))
		if !inherent || !f.hasInh[i] {
			continue
		}
		a, r := f.inh[i], f.res[i]
		l.Mark(a[0], a[1], 6)
		if ox, oy, bx, by, ok := arrowShaft(a[0], a[1], r[0], r[1]); ok {
			l.Segment(ox, oy, bx, by)
		}
	}
	lh := float32(styletokens.CaptionPt) + 2
	for i := range n {
		w := monoWidth(m.Ids[i])
		x, y, ah, av := f.labelHome(i)
		// The home as the centre of the text's box.
		cx := x + (1-float32(ah))*w/2
		cy := y + (1-float32(av))*lh/2
		l.AddAt(uint32(i), f.res[i][0], f.res[i][1], f.markR(i), w, lh, cx, cy)
	}
	place = l.Solve()
	for i := range place {
		placed[place[i].Index] = true
	}
	return
}

// paintLabelChip backs a risk's label with the canvas colour, as the dot's ring
// does the dot. The label is small text on whichever cell the dot fell in, and
// holding every class 4.5:1 from the ink would cost the ramp about a third of
// its lightness room, so the label does not rest on the ramp at all.
func (f *frame) paintLabelChip(x, y float32, ah, av uint8, s string) {
	f.paintTextBacking(x, y, ah, av, s, f.pal.bg)
}

// paintTextBacking fills the box s takes when mono draws it there.
func (f *frame) paintTextBacking(x, y float32, ah, av uint8, s string, col color.Color) {
	const padX, padY float32 = 2, 1
	w := monoWidth(s)
	h := float32(styletokens.CaptionPt) + 2
	x0, y0 := x, y
	switch ah {
	case anchorMiddle:
		x0 -= w / 2
	case anchorEnd:
		x0 -= w
	}
	switch av {
	case anchorCenter:
		y0 -= h / 2
	case anchorBottom:
		y0 -= h
	}
	c.PaintRectFilled(x0-padX, y0-padY, x0+w+padX, y0+h+padY, 2, col).Send()
}

// Arrow-head size in points, fixed: egui's own arrow scales its head with
// the arrow's length, so a risk that moved far got a head that covered
// its neighbours.
const (
	arrowHeadLen   float32 = 7
	arrowHeadHalfW float32 = 3.5
)

// arrowMinLen is the distance between the two marks below which no arrow is
// drawn, and arrowStart how far from the inherent ring's centre one starts.
const (
	arrowMinLen float32 = 14
	arrowStart  float32 = 6
)

// arrowShaft is the arrow paintArrow draws from a to r as one segment, start
// to tip; ok is false where the marks are too close for an arrow.
func arrowShaft(ax, ay, rx, ry float32) (ox, oy, tx, ty float32, ok bool) {
	d := float32(math.Hypot(float64(rx-ax), float64(ry-ay)))
	if !(d > arrowMinLen) {
		return
	}
	ux, uy := (rx-ax)/d, (ry-ay)/d
	return ax + ux*arrowStart, ay + uy*arrowStart, rx - ux*(dotR+3), ry - uy*(dotR+3), true
}

// paintArrow draws the inherent → residual arrow from the inherent ring at
// a to the residual dot at r, d apart: a shaft and a small filled head,
// both kept clear of the two marks.
func paintArrow(ax, ay, rx, ry, d float32, col color.Color) {
	ux, uy := (rx-ax)/d, (ry-ay)/d
	ox, oy := ax+ux*arrowStart, ay+uy*arrowStart
	tx, ty := rx-ux*(dotR+3), ry-uy*(dotR+3)
	bx, by := tx-ux*arrowHeadLen, ty-uy*arrowHeadLen
	c.PaintLine(ox, oy, bx, by, col, 1.5).Send()
	c.PaintPolygonFilled(
		[]float32{tx, bx - uy*arrowHeadHalfW, bx + uy*arrowHeadHalfW},
		[]float32{ty, by + ux*arrowHeadHalfW, by - ux*arrowHeadHalfW},
		col).Send()
}

// labelAwayFromArrow places a residual dot's label on the side facing away
// from its inherent position, so the arrow arriving at the dot never runs
// through the label: the label continues the arrow's direction past the
// dot, anchored so the text grows away from it.
func labelAwayFromArrow(inh, res [2]float32, r float32) (x, y float32, ah, av uint8) {
	dx, dy := res[0]-inh[0], res[1]-inh[1]
	d := float32(math.Hypot(float64(dx), float64(dy)))
	if d < 1e-3 {
		return res[0] + r + labelGap, res[1], anchorStart, anchorCenter
	}
	ux, uy := dx/d, dy/d
	x, y = res[0]+ux*(r+labelGap), res[1]+uy*(r+labelGap)
	switch {
	case ux > 0.38:
		ah = anchorStart
	case ux < -0.38:
		ah = anchorEnd
	default:
		ah = anchorMiddle
	}
	switch {
	case uy > 0.38:
		av = anchorTop
	case uy < -0.38:
		av = anchorBottom
	default:
		av = anchorCenter
	}
	return
}

// keyTop is the key's first text line; its rows start keyHeadH below.
func (f *frame) keyTop() float32 { return f.mt + 6 }

const keyHeadH float32 = 22

// layoutKey decides which risks the key lists, in keyOrder, and how wide its
// columns are: the ids as wide as the ones listed need, up to a share of the
// key, the losses likewise, and the names what is left. The key is as wide as
// its names ask, within bounds, so short names leave the room to the plot.
func (f *frame) layoutKey() {
	m := f.in.Model
	explain := float32(66)
	if f.in.State.Mode != ModeContinuous {
		explain = shadeHeadH + float32(len(f.pal.ramp))*shadeRowH
	}
	if f.of > 0 {
		explain += keyMarkH
	}
	room := int((f.h - f.keyTop() - keyHeadH - 14 - explain) / keyRowH)
	rows := m.Len()
	if rows > room {
		rows = max(room-1, 0)
	}
	f.keyRows, f.keyMore = m.keyOrder()[:rows], m.Len()-rows
	var idW, nameW, lossW float32
	for _, i := range f.keyRows {
		idW = max(idW, monoWidth(m.Ids[i]))
		lossW = max(lossW, monoWidth(lossText(m.ExpectedLoss(i), f.format)))
		if m.name(i) != m.Ids[i] {
			nameW = max(nameW, captionWidth(m.name(i)))
		}
	}
	lossW = max(lossW, captionWidth(keyLossHead))
	need := keyInset + f.keyMarkW() + idW + keyColGap + nameW + keyColGap + lossW + keyPadR
	f.keyW = min(max(keyMinW, need), keyMaxW, max(keyMinW, f.w*0.34))
	inner := f.keyW - keyInset - keyPadR
	f.keyIdW, f.keyLoss = min(idW, inner*0.45), lossW
}

const (
	// keyLossHead heads the key's column of expected losses.
	keyLossHead = "Loss / yr"
	// keyMarkH is the line that says what a diamond is.
	keyMarkH float32 = 26
	// shadeHeadH and shadeRowH lay out the shade classes under their caption.
	shadeHeadH float32 = 30
	shadeRowH  float32 = 16
)

// keyMarkW is the column the key repeats the diamond in; none when no risk is
// outside its appetite.
func (f *frame) keyMarkW() float32 {
	if f.outside > 0 {
		return 14
	}
	return 0
}

// keyRowRect is the box of the key's row k.
func (f *frame) keyRowRect(k int) (x0, y0, x1, y1 float32) {
	y := f.keyTop() + keyHeadH + float32(k)*keyRowH
	return f.w - f.keyW + keyInset - 4, y - keyRowH/2, f.w - keyPadR + 4, y + keyRowH/2
}

// paintKey lists the risks with their expected losses and explains the
// encoding, at the right of the plot. Rows past the room the canvas has
// collapse into a "+n more" line; keyOrder makes those the smallest ones.
func (f *frame) paintKey(hovered int) {
	p := f.pal
	m := f.in.Model
	kx, ky, kr := f.w-f.keyW+keyInset, f.keyTop(), f.w-keyPadR
	text(kx, ky, anchorStart, anchorCenter, "Residual risks", styletokens.BodyPt, p.ink)
	text(kr, ky, anchorEnd, anchorCenter, keyLossHead, styletokens.CaptionPt, p.ink2)
	idX := kx + f.keyMarkW()
	nameX := idX + f.keyIdW + keyColGap
	sel := f.in.State.Selected()
	for k, i := range f.keyRows {
		x0, y0, x1, y1 := f.keyRowRect(k)
		if i == sel {
			c.PaintRectFilled(x0, y0, x1, y1, 3, p.area).Send()
			c.PaintRectStroke(x0, y0, x1, y1, 3, p.ink2, styletokens.StrokeHair).Send()
		} else if i == hovered {
			c.PaintRectFilled(x0, y0, x1, y1, 3, p.area).Send()
		}
		y := (y0 + y1) / 2
		if m.OutsideAppetite(i) {
			f.paintDot(kx+4, y, 4, true)
		}
		mono(idX, y, anchorStart, anchorCenter, monoElide(m.Ids[i], f.keyIdW), p.ink)
		mono(kr, y, anchorEnd, anchorCenter, lossText(m.ExpectedLoss(i), f.format), p.ink)
		if name := m.name(i); name != m.Ids[i] {
			text(nameX, y, anchorStart, anchorCenter, captionElide(name, kr-f.keyLoss-keyColGap-nameX), styletokens.CaptionPt, p.ink2)
		}
	}
	y0 := ky + keyHeadH + float32(len(f.keyRows))*keyRowH
	if f.keyMore > 0 {
		more := keyMoreText(f.keyMore, max(f.outside-len(f.keyRows), 0), f.of)
		text(kx, y0, anchorStart, anchorCenter, more, styletokens.CaptionPt, p.ink2)
		y0 += keyRowH
	}
	y0 += 14
	if f.of > 0 {
		f.paintDot(kx+7, y0, 5, true)
		text(kx+22, y0, anchorStart, anchorCenter, appetiteCountText(f.outside, f.of), styletokens.CaptionPt, p.ink)
		y0 += keyMarkH
	}
	if f.in.State.Mode == ModeContinuous {
		text(kx, y0, anchorStart, anchorCenter, "Boxes", styletokens.BodyPt, p.ink)
		text(kx, y0+18, anchorStart, anchorCenter, "Ranges for likelihood and", styletokens.CaptionPt, p.ink2)
		text(kx, y0+34, anchorStart, anchorCenter, "impact. Dots mark the", styletokens.CaptionPt, p.ink2)
		text(kx, y0+50, anchorStart, anchorCenter, "geometric midpoint.", styletokens.CaptionPt, p.ink2)
		return
	}
	text(kx, y0, anchorStart, anchorCenter, "Cell shade", styletokens.BodyPt, p.ink)
	text(kx, y0+18, anchorStart, anchorCenter, "Expected loss / yr at its centre", styletokens.CaptionPt, p.ink2)
	for i, l := range f.bands.shadeLabels(f.format) {
		yy := y0 + shadeHeadH + float32(i)*shadeRowH
		c.PaintRectFilled(kx, yy, kx+14, yy+12, 2, p.ramp[i]).Send()
		c.PaintRectStroke(kx, yy, kx+14, yy+12, 2, p.border, styletokens.StrokeHair).Send()
		mono(kx+22, yy+6, anchorStart, anchorCenter, l, p.ink2)
	}
}

// keyMoreText is the key's last line when it has no room for n risks: how many
// of those are outside appetite, or, with no appetite stated by any (of 0),
// that they are the smaller ones.
func keyMoreText(n, outside, of int) string {
	s := "+" + num(float64(n)) + " more"
	switch {
	case outside > 0:
		return s + ", " + num(float64(outside)) + " outside appetite"
	case of > 0:
		return s + ", none outside appetite"
	}
	return s + ", smaller losses"
}

// appetiteCountText is the key's line on the diamonds.
func appetiteCountText(outside, of int) string {
	return "Outside appetite: " + num(float64(outside)) + " of " + num(float64(of))
}

func text(x, y float32, ah, av uint8, s string, fs float32, col color.Color) {
	c.PaintText(x, y, ah, av, s, fs, col).Send()
}

// mono is the face numbers are set in: axis ticks, ids, band labels.
func mono(x, y float32, ah, av uint8, s string, col color.Color) {
	c.PaintText(x, y, ah, av, s, styletokens.CaptionPt, col).Monospace().Send()
}

// monoWidth is the width of s as mono draws it (package textmetrics,
// ADR-0419), and monoElide cuts s to fit avail as mono draws it.
func monoWidth(s string) float32 {
	return textmetrics.Width(s, textmetrics.Monospace(styletokens.CaptionPt))
}

func monoElide(s string, avail float32) string {
	return textmetrics.Elide(s, avail, textmetrics.Monospace(styletokens.CaptionPt))
}

// captionWidth and captionElide are the same for text's caption size.
func captionWidth(s string) float32 {
	return textmetrics.Width(s, textmetrics.Proportional(styletokens.CaptionPt))
}

func captionElide(s string, avail float32) string {
	return textmetrics.Elide(s, avail, textmetrics.Proportional(styletokens.CaptionPt))
}
