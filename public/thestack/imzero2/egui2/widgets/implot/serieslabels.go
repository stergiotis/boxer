package implot

import (
	"math"
	"slices"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// Series labels — a line named where it ends, in place of a legend row. A
// house extension: upstream has the legend only. The idiom is Wolfram's
// PlotLabels and ggplot's directlabels: the name sits at the line, so the
// reader does not carry a colour from a key to the curve and back.
//
// The names go in a gutter right of the plot area, each at the height at
// which its line is last seen in the view. The gutter is as wide as the
// widest name, which is why this waited for measured text (package
// textmetrics): with an estimated width the gutter was either too wide or
// cut the names it was made for.

// SeriesLabelOptions tunes SetupSeriesLabels; the zero value is the default.
type SeriesLabelOptions struct {
	// MaxWidth bounds a name's width in pixels; a longer one is cut with an
	// ellipsis and keeps its full text in its tooltip. 0 is a third of the
	// plot's width.
	MaxWidth float32
	// KeepLegend leaves the legend as it is without series labels. By
	// default the series named at their lines leave it, so no name is
	// drawn twice.
	KeepLegend bool
	// Values writes after each line's name the value at which the line is
	// last seen: its last value, or the one it has at the area's right
	// edge. A line that leaves the view through the top or the bottom has
	// none, and neither has a band.
	Values bool
}

// SeriesLabelStats describes a frame's series labels: Shown names drawn,
// Beside those of them that stand beside their line's end inside the plot
// area, and Left series that are in the view and got no name of their own
// because the gutter has no more rows. The gutter says how many those are.
// Legend is set when the plot has more lines than its height has rows for
// names: it then names none at its line and draws its legend.
type SeriesLabelStats struct {
	Shown  int
	Beside int
	Left   int
	Legend bool
}

const (
	// seriesLabelGap is the room between the plot area's border and the
	// stroke that leads to a name, and between that stroke and the name.
	seriesLabelGap = 3.0
	// seriesLabelRun is the length of that stroke: long enough to read as
	// a piece of the line, in the line's colour, and to give a name that
	// was moved a direction to be read in.
	seriesLabelRun = 12.0
	// seriesLabelMinPlotW is the plot width under which the names are not
	// drawn and the legend is as it would be without them: a gutter takes
	// up to a third of the width, and a narrower plot has none to give.
	seriesLabelMinPlotW = 160.0
	// seriesLabelContrast is the contrast a name keeps against the
	// background: WCAG's figure for text of this size.
	seriesLabelContrast = 4.5
	// seriesLabelPrefix keys the names' sense regions under the plot's ids.
	seriesLabelPrefix = "serieslabel-"
	// seriesLabelBeside is the room between the end of a line that stops
	// inside the plot area and the name beside it.
	seriesLabelBeside = 5.0
	// seriesLabelValueGap is the room between a name and its value.
	seriesLabelValueGap = 6.0
)

// lineEndE says how a line is last seen in the plot area.
type lineEndE uint8

const (
	// lineEndNone: nothing of the line is in the area.
	lineEndNone lineEndE = iota
	// lineEndPoint: the line's last point is in the area; its data ends
	// there.
	lineEndPoint
	// lineEndRight: the line runs out through the area's right edge.
	lineEndRight
	// lineEndOut: the line leaves through another edge.
	lineEndOut
)

// seriesLabel is one series named at its line: the rank of the items that
// are its line (seriesLabelRank), the text as drawn and its width, and —
// for a frame's kept labels — where the line was last seen and where the
// name went.
type seriesLabel struct {
	label  string
	text   string
	rank   uint8
	yAxis  AxisE
	width  float32
	colHex uint32
	// ax, ay: where the line is last seen in the plot area, and end how.
	// cy: the name's centre line. shown: the name is drawn this frame.
	ax, ay, cy float32
	end        lineEndE
	inView     bool
	shown      bool
	// beside: the name stands beside its line's end inside the plot area,
	// its text starting at tx, and takes no row of the gutter.
	beside bool
	tx     float32
	// value is the text of the line's value where it is last seen, valueW
	// its width; empty without SeriesLabelOptions.Values.
	value  string
	valueW float32
}

// SetupSeriesLabels names the frame's lines where they end, in a gutter
// right of the plot area, in place of their legend rows. A Setup call like
// the others: it goes before the first item.
//
// A series is named this way when it has a Line or Stairs item, or failing
// that a Shaded or ShadedBetween one (named at the band's middle). Every
// other series — scatter, bars and the rest — keeps its legend row, and a
// plot with only such series draws its legend as before. Items sharing a
// label share a name, as they share a legend row: a line declared in
// several runs, or as a faint trace under a smoothed one, is named once,
// at the end of the last run in the view and in the strongest of its
// colours.
//
// It is for lines that run across the plot. Lines that run up it end at
// one height, and their names would stack in a corner.
//
// A name sits at the height at which its line is last seen in the view:
// where the line crosses the area's right edge, where it leaves through
// the top or bottom, or where its data ends. Names that would overlap are
// moved apart as little as that takes, keeping their order, and a short
// stroke in the line's colour joins each name to its line. A name is drawn
// in its line's colour, darkened or lightened as far as it takes to be
// readable on the background.
//
// A line whose data ends inside the plot area while another goes on is
// named beside its end, where the name has room up to the area's edge and
// crosses no other line. Where it has not, the name goes to the gutter with
// the others and a dotted run leads from the line's end to it. Lines that
// all stop at one place short of the edge keep their names in the gutter's
// column.
//
// A line that is not in the view has no name: there is nothing there to
// name.
//
// Names at the lines are for a handful of lines. A plot with more of them
// than its height has rows for names is drawn as if this had not been
// called, with its legend, and so is a plot too narrow for a gutter
// (SeriesLabelStats.Legend). That is decided from the plot's size and its
// series, not from the view, so a pan or a zoom does not swap one for the
// other. Where the rows still run short — the x axis's labels stacked and
// took height — the lines declared first are named and a last row counts
// the rest; the per-series readout (HoverSeries) still names them.
//
// The names act as the legend rows they replace: a click hides or shows
// the series, and the pointer over a name thickens its line. A hidden
// series keeps its name, greyed, at the place its line would end, so it
// can be clicked back. With a legend table (SetupLegendTable) the legend
// keeps every row, since its cells are not repeated at the lines.
//
// The picture is a function of the frame: the same view and series give
// the same names in the same places.
func (p *Plot) SetupSeriesLabels(opts SeriesLabelOptions) *Plot {
	if p.warnIfLocked("SetupSeriesLabels") {
		return p
	}
	p.seriesLabelsOn = true
	p.seriesLabelOpts = opts
	return p
}

// SeriesLabelStats describes the plot's series labels: after End this
// frame's, before it the last frame's.
func (p *Plot) SeriesLabelStats() SeriesLabelStats {
	return p.st.seriesLabelStats
}

// seriesLabelRank says whether an item of kind k gives a series a name at
// its line, and how good a line it is to name by: 0 is none.
func seriesLabelRank(k seriesKindE) uint8 {
	switch k {
	case seriesKindLine, seriesKindStairs:
		return 2
	case seriesKindShaded, seriesKindShadedBetween:
		return 1
	}
	return 0
}

// collectSeriesLabels gathers the frame's series that are named at their
// lines, measures the names, and applies last frame's clicks and hovers on
// them. It runs before the layout, which the gutter takes its room from;
// p.seriesLabelW is the widest name, 0 when the frame has none.
func (p *Plot) collectSeriesLabels() {
	st := p.st
	st.seriesLabels = st.seriesLabels[:0]
	st.seriesLabelStats = SeriesLabelStats{}
	p.seriesLabelW, p.seriesValueW = 0, 0
	if !p.seriesLabelsOn {
		return
	}
	maxW := p.seriesLabelOpts.MaxWidth
	if maxW <= 0 {
		maxW = p.w / 3
	}
	for si := range p.series {
		s := &p.series[si]
		rank := seriesLabelRank(s.kind)
		if s.label == "" || rank == 0 {
			continue
		}
		colHex := seriesColor(s.slot)
		if s.colOk {
			colHex = s.colHex
		}
		at := slices.IndexFunc(st.seriesLabels, func(l seriesLabel) bool { return l.label == s.label })
		if at < 0 {
			st.seriesLabels = append(st.seriesLabels, seriesLabel{
				label: s.label, rank: rank, yAxis: s.effectiveYAxis(), colHex: colHex,
			})
			continue
		}
		// The colour is that of the line the name is at — not of a band
		// under it — and, of a line drawn in several strokes, the most
		// opaque one's.
		if l := &st.seriesLabels[at]; rank > l.rank || (rank == l.rank && colHex&0xff > l.colHex&0xff) {
			l.rank, l.yAxis, l.colHex = rank, s.effectiveYAxis(), colHex
		}
	}
	if len(st.seriesLabels) == 0 {
		return
	}
	if p.w < seriesLabelMinPlotW || len(st.seriesLabels) > p.seriesLabelRowsMost() {
		st.seriesLabels = st.seriesLabels[:0]
		st.seriesLabelStats.Legend = true
		return
	}
	sm := c.CurrentApplicationState.StateManager
	for i := range st.seriesLabels {
		l := &st.seriesLabels[i]
		l.text = l.label
		l.width = EstimateTextWidth(l.text, PointLabelFontSize)
		if l.width > maxW {
			l.text = Elide(l.label, maxW, PointLabelFontSize)
			l.width = EstimateTextWidth(l.text, PointLabelFontSize)
		}
		p.seriesLabelW = max(p.seriesLabelW, l.width)
		if p.noInputs {
			continue
		}
		f := sm.GetResponse(widgethandle.Make(p.ids.PrepareStr(seriesLabelPrefix + l.label).Derive()))
		if f.HasPrimaryClicked() {
			p.SetSeriesHidden(l.label, !st.hidden[l.label])
		}
		if f.HasHovered() {
			st.legendHover = l.label
		}
	}
}

// seriesLabelRowsMost is the number of names the gutter has rows for at the
// plot's height, before the layout: the most the plot area can be tall.
// The layout may leave fewer — an x band that stacks, a legend below.
func (p *Plot) seriesLabelRowsMost() int {
	st := p.st
	areaH := p.h - topGutterFor(p.titleShown != "") - p.x2TopReserve() -
		bottomGutterFor(st.x.label != "", st.x.flags&AxisFlagsNoTickLabels == 0, 1)
	return seriesLabelRows(max(areaH, minPlotAreaH))
}

// seriesLabelRows is the number of names a plot area areaH tall has rows
// for. The band runs half a row past the area at each end, as the y tick
// band does, so a name on a line that leaves at a corner is centred on it.
// A row is the tick font's line box.
func seriesLabelRows(areaH float32) int {
	return int((areaH + tickLabelLaneH + tickLabelGapY) / (tickLabelLaneH + tickLabelGapY))
}

// namedAtLine reports whether the series under label is named at its line
// this frame.
func (p *Plot) namedAtLine(label string) bool {
	return slices.ContainsFunc(p.st.seriesLabels, func(l seriesLabel) bool { return l.label == label })
}

// legendWithoutNamed drops from leg, the legend's rows by series index, the
// series named at their lines.
func (p *Plot) legendWithoutNamed(leg []int) []int {
	if len(p.st.seriesLabels) == 0 || p.seriesLabelOpts.KeepLegend || len(p.legendColumns) > 0 {
		return leg
	}
	return slices.DeleteFunc(leg, func(si int) bool { return p.namedAtLine(p.series[si].label) })
}

// seriesLabelReserve is the room the names' gutter takes from the plot
// area's width; zero without names.
func (p *Plot) seriesLabelReserve() float32 {
	if p.seriesLabelW <= 0 {
		return 0
	}
	w := seriesLabelGap + seriesLabelRun + seriesLabelGap + p.seriesLabelW
	if p.seriesValueW > 0 {
		w += seriesLabelValueGap + p.seriesValueW
	}
	return w
}

func sizeAxisValueCol(ax *axisState, ticks []tick) (form finddivisions.Notation, w float32) {
	if ax.scale == ScaleTime {
		return finddivisions.Notation{}, 0
	}
	rng := ax.rng
	form = ax.valueForm(ticks, 4)
	lo, hi := formatSeriesValue(form, rng.Min), formatSeriesValue(form, rng.Max)
	if form.Kind == finddivisions.NotationKindEach {
		// Each value has a unit of its own, so the ends do not bound the
		// width: four digits, a point, and a letter or an exponent do.
		lo, hi = "9.999e-99", "9.999e-99"
		if units, ok := ax.notation().(finddivisions.Units); ok && units.Symbol != "" {
			lo += units.Sep + units.Symbol
			hi = lo
		}
		if rng.Min < 0 {
			lo = "-" + lo
		}
	}
	return form, max(monoTextWidth(lo, PointLabelFontSize), monoTextWidth(hi, PointLabelFontSize))
}

// sizeSeriesLabelValues sets the width of the gutter's value column and the
// precision the values are printed at. It runs in the layout once the y
// ticks are located, since the precision follows theirs, and before the
// plot area gets its width, which the column is taken from.
//
// The width is that of the y range's two ends printed as a value would be,
// not of the values drawn: those change as the view pans, and the plot area
// must not change width with them. No value in the range prints longer than
// both ends at one precision.
func (p *Plot) sizeSeriesLabelValues() {
	st := p.st
	p.seriesValueW = 0
	if !p.seriesLabelOpts.Values || len(st.seriesLabels) == 0 {
		return
	}
	hasY1, hasY2 := false, false
	for i := range st.seriesLabels {
		l := &st.seriesLabels[i]
		if l.rank != 2 {
			continue
		}
		if l.yAxis == AxisY2 && st.y2Active {
			hasY2 = true
		} else {
			hasY1 = true
		}
	}
	if hasY1 {
		var w1 float32
		p.seriesValueForm, w1 = sizeAxisValueCol(&st.y, st.ticksY)
		p.seriesValueW = max(p.seriesValueW, w1)
	}
	if hasY2 {
		var w2 float32
		p.seriesValueFormY2, w2 = sizeAxisValueCol(&st.y2, st.ticksY2)
		p.seriesValueW = max(p.seriesValueW, w2)
	}
}

func formatSeriesValue(form finddivisions.Notation, v float64) string {
	if form.Kind == finddivisions.NotationKindEach {
		return form.Value(v, 0, 4)
	}
	return form.TextMore(v, 1)
}

// seriesValueText prints a primary-axis line's value for its name.
func (p *Plot) seriesValueText(v float64) string {
	return p.seriesValueTextFor(AxisY1, v)
}

// seriesValueTextFor prints a line's value for its name on axis: as the axis's
// ticks are written, with one decimal more — a value between two ticks is told
// from its neighbours — or with four significant digits on an axis whose
// values run over magnitudes.
func (p *Plot) seriesValueTextFor(axis AxisE, v float64) string {
	if axis == AxisY2 && p.st.y2Active {
		return formatSeriesValue(p.seriesValueFormY2, v)
	}
	return formatSeriesValue(p.seriesValueForm, v)
}

// layoutSeriesLabels finds where each named line is last seen and gives
// the names their rows. It paints nothing.
func (p *Plot) layoutSeriesLabels(tr transform, areaX, areaY, areaW, areaH float32) {
	st := p.st
	if len(st.seriesLabels) == 0 {
		return
	}
	x1, y1 := areaX+areaW, areaY+areaH
	inView := 0
	for i := range st.seriesLabels {
		l := &st.seriesLabels[i]
		l.shown = false
		// The label's line may be declared in several runs: the last one
		// with something in the view has the end.
		l.inView, l.beside, l.end = false, false, lineEndNone
		l.value, l.valueW = "", 0
		var endTr transform
		for si := len(p.series) - 1; si >= 0 && !l.inView; si-- {
			if s := &p.series[si]; s.label == l.label && seriesLabelRank(s.kind) == l.rank {
				sTr := p.seriesTransform(s, tr, areaX, areaY, areaW, areaH)
				l.ax, l.ay, l.end = lineEnd(s, sTr, areaX, areaY, x1, y1)
				if l.end != lineEndNone {
					l.inView = true
					l.yAxis = s.effectiveYAxis()
					endTr = sTr
				}
			}
		}
		if !l.inView {
			continue
		}
		if p.seriesValueW > 0 && l.rank == 2 && l.end != lineEndOut && !st.hidden[l.label] && st.axis(l.yAxis).scale != ScaleTime {
			l.value = p.seriesValueTextFor(l.yAxis, endTr.plotY(l.ay))
			l.valueW = monoTextWidth(l.value, PointLabelFontSize)
		}
	}
	// Names beside their lines' ends first, in declaration order: they take
	// no row, and a later one keeps clear of an earlier one. A name beside
	// is for a line that stops while others go on: where every line stops
	// at one place short of the edge, the names stay in their column.
	reach := float32(math.Inf(-1))
	for i := range st.seriesLabels {
		if l := &st.seriesLabels[i]; l.inView {
			reach = max(reach, l.ax)
		}
	}
	for i := range st.seriesLabels {
		if l := &st.seriesLabels[i]; l.inView && l.ax < reach-seriesLabelRun {
			l.beside = p.placeSeriesLabelBeside(i, tr, areaX, areaY, areaW, areaH)
		}
	}
	// A line that stops inside the area and is named in the gutter gets a
	// dotted run to the edge, and a name beside must not stand in one. A
	// name that gives way gets a run of its own, so this repeats until
	// nothing moves; each round only takes names away.
	for again := true; again; {
		again = false
		for i := range st.seriesLabels {
			l := &st.seriesLabels[i]
			if !l.beside {
				continue
			}
			for k := range st.seriesLabels {
				o := &st.seriesLabels[k]
				if k == i || !o.inView || o.beside || o.end != lineEndPoint || st.hidden[o.label] {
					continue
				}
				if o.ax < l.tx+l.besideWidth() && o.ay > l.cy-tickLabelLaneH/2-1 && o.ay < l.cy+tickLabelLaneH/2+1 {
					l.beside, again = false, true
					break
				}
			}
		}
	}
	beside := 0
	for i := range st.seriesLabels {
		l := &st.seriesLabels[i]
		if !l.inView {
			continue
		}
		if l.beside {
			l.shown = true
			beside++
			continue
		}
		inView++
	}
	lo, hi := areaY-tickLabelLaneH/2, y1+tickLabelLaneH/2
	rows := seriesLabelRows(areaH)
	keep, left := seriesLabelKeep(inView, rows)
	st.seriesLabelStats = SeriesLabelStats{Shown: keep + beside, Beside: beside, Left: left}
	st.seriesLabelMore = ""
	n := keep
	if left > 0 && rows > 0 {
		st.seriesLabelMore = "+" + strconv.Itoa(left) + " more"
		n++
	}
	b := &st.seriesBand
	cand := b.begin(n)
	k := 0
	for i := range st.seriesLabels {
		l := &st.seriesLabels[i]
		if !l.inView || l.beside || k >= keep {
			continue
		}
		l.shown = true
		cand[k] = labelCand{tick: i, pos: clamp32(l.ay, areaY, y1), width: tickLabelLaneH}
		k++
	}
	if n > keep {
		// The count goes under every name.
		cand[keep] = labelCand{tick: -1, pos: hi, width: tickLabelLaneH}
	}
	// Stable, so two lines that end at one height keep their declaration
	// order from one frame to the next.
	slices.SortStableFunc(cand, byBandPos)
	b.gap = tickLabelGapY
	b.member = b.member[:0]
	for i := range cand {
		b.member = append(b.member, i)
	}
	b.pack(lo-b.gap/2, hi+b.gap/2)
	st.seriesLabelMoreY = 0
	for m, cd := range cand {
		cy := b.start[m] + (cd.width+b.gap)/2
		if cd.tick < 0 {
			st.seriesLabelMoreY = cy
			continue
		}
		st.seriesLabels[cd.tick].cy = cy
	}
}

// besideWidth is the width of the name with its value, as drawn beside a
// line's end.
func (l *seriesLabel) besideWidth() float32 {
	if l.value == "" {
		return l.width
	}
	return l.width + seriesLabelValueGap + l.valueW
}

// placeSeriesLabelBeside tries to give the i-th label its place beside its
// line's end, inside the plot area, and reports whether it has one. The
// line's data must end in the area; the name, with its value, must have
// room from there to the area's right edge; and its box must be crossed by
// no other line that is drawn and by no name placed this way before it.
//
// What is asked of the other series is whether a line runs through the box.
// Marks and fills do not send a name to the gutter: a name over a band
// reads, a name through which a line runs does not.
func (p *Plot) placeSeriesLabelBeside(i int, tr transform, areaX, areaY, areaW, areaH float32) bool {
	st := p.st
	l := &st.seriesLabels[i]
	if l.end != lineEndPoint {
		return false
	}
	x1, y1 := areaX+areaW, areaY+areaH
	w := l.besideWidth()
	const pad = 2
	tx := l.ax + seriesLabelBeside
	if tx+w+pad > x1 || y1-areaY < tickLabelLaneH {
		return false
	}
	cy := clamp32(l.ay, areaY+tickLabelLaneH/2, y1-tickLabelLaneH/2)
	bx0, by0, bx1, by1 := tx-pad, cy-tickLabelLaneH/2-1, tx+w+pad, cy+tickLabelLaneH/2+1
	for k := range i {
		o := &st.seriesLabels[k]
		if !o.beside {
			continue
		}
		ow := o.besideWidth()
		if o.tx-pad < bx1 && o.tx+ow+pad > bx0 && o.cy-tickLabelLaneH/2-1 < by1 && o.cy+tickLabelLaneH/2+1 > by0 {
			return false
		}
	}
	for si := range p.series {
		s := &p.series[si]
		if s.label == l.label || st.hidden[s.label] || (s.kind != seriesKindLine && s.kind != seriesKindStairs) {
			continue
		}
		sTr := p.seriesTransform(s, tr, areaX, areaY, areaW, areaH)
		if lineCrossesRect(s, sTr, bx0, by0, bx1, by1) {
			return false
		}
	}
	l.tx, l.cy = tx, cy
	return true
}

// lineCrossesRect reports whether a piece of the line or step line s runs
// through the rectangle, in pixels.
func lineCrossesRect(s *seriesFrame, tr transform, x0, y0, x1, y1 float32) bool {
	n := min(len(s.xs), len(s.ys))
	crosses := func(ax, ay, bx, by float32) bool {
		if (ax < x0 && bx < x0) || (ax > x1 && bx > x1) || (ay < y0 && by < y0) || (ay > y1 && by > y1) {
			return false
		}
		_, _, ok := lastInRect(ax, ay, bx, by, x0, y0, x1, y1)
		return ok
	}
	var qx, qy float32
	have := false
	for i := range n {
		if !tr.validPoint(s.xs[i], s.ys[i]) {
			have = false
			continue
		}
		px, py := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
		if !isFinite32(px) || !isFinite32(py) {
			have = false
			continue
		}
		if have {
			if s.kind == seriesKindStairs {
				if crosses(qx, qy, px, qy) || crosses(px, qy, px, py) {
					return true
				}
			} else if crosses(qx, qy, px, py) {
				return true
			}
		} else if px >= x0 && px <= x1 && py >= y0 && py <= y1 {
			return true
		}
		qx, qy, have = px, py, true
	}
	return false
}

// seriesLabelKeep splits the lines in view into those named and those left
// to the count, for a gutter of rows rows: the count takes the last row.
func seriesLabelKeep(inView, rows int) (keep, left int) {
	if inView <= rows {
		return inView, 0
	}
	keep = max(rows-1, 0)
	return keep, inView - keep
}

// emitSeriesLabels draws the names laid out by layoutSeriesLabels: the
// dotted runs inside the plot area, the strokes into the gutter and the
// texts. It runs outside the area's clip.
func (p *Plot) emitSeriesLabels(areaX, areaY, areaW, areaH float32) {
	st := p.st
	if len(st.seriesLabels) == 0 {
		return
	}
	x1, y1 := areaX+areaW, areaY+areaH
	gutterX := x1 + p.y2LegendOffset()
	textX := gutterX + seriesLabelGap + seriesLabelRun + seriesLabelGap
	for i := range st.seriesLabels {
		l := &st.seriesLabels[i]
		if !l.shown {
			continue
		}
		hidden := st.hidden[l.label]
		stroke, ink := l.colHex, readableInk(l.colHex, colPlotBg, colTickLabel)
		if hidden {
			stroke, ink = l.colHex&^0xff|0x40, colLegendHidden
		}
		if l.beside {
			// The name follows its line where the line stops; nothing leads
			// to it.
			c.PaintText(l.tx, l.cy, 0, 1, l.text, PointLabelFontSize, color.Hex(ink)).Send()
			if l.value != "" {
				c.PaintText(l.tx+l.width+seriesLabelValueGap, l.cy, 0, 1, l.value, PointLabelFontSize, color.Hex(ink)).
					Monospace().Send()
			}
			continue
		}
		ay := clamp32(l.ay, areaY, y1)
		if l.ax < x1-2 && !hidden {
			// The line ends short of the edge: a dotted run carries the
			// eye from its end to the edge.
			c.PaintDashedLine(l.ax+3, ay, x1, ay, 1.5, 2.5, color.Hex(l.colHex), 1).Send()
		}
		weight := float32(1.5)
		if l.label == st.legendHover {
			weight *= 2
		}
		c.PaintLine(gutterX+seriesLabelGap, ay, gutterX+seriesLabelGap+seriesLabelRun, l.cy, color.Hex(stroke), weight).Send()
		c.PaintText(textX, l.cy, 0, 1, l.text, PointLabelFontSize, color.Hex(ink)).Send()
		if l.value != "" {
			// The values stand in a column of their own, flush right, so
			// their digits line up from one name to the next.
			c.PaintText(textX+p.seriesLabelW+seriesLabelValueGap+p.seriesValueW, l.cy, 2, 1, l.value,
				PointLabelFontSize, color.Hex(ink)).Monospace().Send()
		}
	}
	if st.seriesLabelMore != "" {
		c.PaintText(textX, st.seriesLabelMoreY, 0, 1, st.seriesLabelMore, PointLabelFontSize, color.Hex(colLegendHidden)).Send()
	}
}

// emitSeriesLabelSense stamps a sense region over each name, read back by
// collectSeriesLabels next frame, and a hit region that gives the name an
// accessibility node and a tooltip saying what a click does (the legend's
// rows do the same; legend.EmitSense has the reasoning).
func (p *Plot) emitSeriesLabelSense(areaX, areaW float32) {
	st := p.st
	x0 := areaX + areaW + p.y2LegendOffset() + seriesLabelGap
	for i := range st.seriesLabels {
		l := &st.seriesLabels[i]
		if !l.shown {
			continue
		}
		x0, w := x0, seriesLabelRun+seriesLabelGap+l.width
		if p.seriesValueW > 0 {
			w = seriesLabelRun + seriesLabelGap + p.seriesLabelW + seriesLabelValueGap + p.seriesValueW
		}
		if l.beside {
			x0, w = l.tx-2, l.besideWidth()+4
		}
		y0 := l.cy - tickLabelLaneH/2
		c.PaintSenseRegion(p.ids.PrepareStr(seriesLabelPrefix+l.label), x0, y0, w, tickLabelLaneH).Send()
		tip := "Click to hide."
		if st.hidden[l.label] {
			tip = "Hidden. Click to show."
		}
		if l.text != l.label {
			tip = l.label + ". " + tip
		}
		c.PaintHitRect(p.ids.PrepareStr(seriesLabelPrefix+l.label+"\x1fname"), x0, y0, x0+w, y0+tickLabelLaneH).
			Label(l.label).Tooltip(tip).Send()
	}
}

// lineEnd is where the series' line is last seen in the plot area
// [x0,x1]×[y0,y1], in pixels: its last point that lies in the area, or the
// point at which its last visible piece leaves it. ok is false for a line
// with nothing in the area; end says which of the two it was, and through
// which edge.
//
// The walk goes from the end of the data backwards and stops at the first
// piece it sees, so a line that reaches the right edge costs a step or two;
// only a line wholly outside the view is walked whole.
func lineEnd(s *seriesFrame, tr transform, x0, y0, x1, y1 float32) (ax, ay float32, end lineEndE) {
	n := min(len(s.xs), len(s.ys))
	if s.kind == seriesKindShadedBetween {
		n = min(n, len(s.ys2))
	}
	at := func(i int) (px, py float32, fin bool) {
		y := s.ys[i]
		if s.kind == seriesKindShadedBetween {
			if !tr.validY(y) || !tr.validY(s.ys2[i]) {
				return 0, 0, false
			}
			y = (y + s.ys2[i]) / 2
		}
		if !tr.validPoint(s.xs[i], y) {
			return 0, 0, false
		}
		px, py = tr.pxX(s.xs[i]), tr.pxY(y)
		return px, py, isFinite32(px) && isFinite32(py)
	}
	const eps = 0.5
	inside := func(px, py float32) bool {
		return px >= x0-eps && px <= x1+eps && py >= y0-eps && py <= y1+eps
	}
	// left says how a clipped piece ends: through the right edge or another.
	left := func(px float32) lineEndE {
		if px >= x1-eps {
			return lineEndRight
		}
		return lineEndOut
	}
	var ok bool
	for i := n - 1; i >= 0; i-- {
		px, py, fin := at(i)
		if !fin {
			continue
		}
		if inside(px, py) {
			return px, py, lineEndPoint
		}
		if i == 0 {
			break
		}
		qx, qy, qfin := at(i - 1)
		if !qfin {
			continue
		}
		if s.kind == seriesKindStairs {
			// A step holds the earlier value up to the later x, then rises:
			// the riser is the later piece.
			if ax, ay, ok = lastInRect(px, qy, px, py, x0, y0, x1, y1); ok {
				return ax, ay, left(ax)
			}
			if ax, ay, ok = lastInRect(qx, qy, px, qy, x0, y0, x1, y1); ok {
				return ax, ay, left(ax)
			}
			continue
		}
		if ax, ay, ok = lastInRect(qx, qy, px, py, x0, y0, x1, y1); ok {
			return ax, ay, left(ax)
		}
	}
	return 0, 0, lineEndNone
}

// lastInRect clips the segment a→b to the rectangle and returns the end of
// its visible part nearer b (Liang–Barsky). ok is false when no part of it
// is in the rectangle.
func lastInRect(ax, ay, bx, by, x0, y0, x1, y1 float32) (x, y float32, ok bool) {
	dx, dy := bx-ax, by-ay
	t0, t1 := float32(0), float32(1)
	clip := func(p, q float32) bool {
		switch {
		case p == 0:
			return q >= 0
		case p < 0:
			if r := q / p; r > t1 {
				return false
			} else if r > t0 {
				t0 = r
			}
		default:
			if r := q / p; r < t0 {
				return false
			} else if r < t1 {
				t1 = r
			}
		}
		return true
	}
	if !clip(-dx, ax-x0) || !clip(dx, x1-ax) || !clip(-dy, ay-y0) || !clip(dy, y1-ay) {
		return 0, 0, false
	}
	return ax + t1*dx, ay + t1*dy, true
}

// readableInk is col as a text colour on bg: col itself where it reaches
// seriesLabelContrast, else col darkened on a light background, or
// lightened on a dark one, by eighths as far as that takes. A name keeps
// its line's hue and gives up only lightness; a grey ink would name every
// pale line alike. ink is the answer where no step short of black or white
// reads.
func readableInk(col, bg, ink uint32) uint32 {
	pole := uint32(0xffffffff)
	if ContrastRatio(bg, 0x000000ff) > ContrastRatio(bg, 0xffffffff) {
		pole = 0x000000ff
	}
	for step := uint32(0); step < 8; step++ {
		mixed := mixHex(col, pole, step)
		if ContrastRatio(mixed, bg) >= seriesLabelContrast {
			return mixed
		}
	}
	return ink
}

// mixHex is a blended with b by eighths/8, channel by channel, opaque.
func mixHex(a, b uint32, eighths uint32) uint32 {
	ch := func(shift uint) uint32 {
		va, vb := a>>shift&0xff, b>>shift&0xff
		return (va*(8-eighths) + vb*eighths + 4) / 8
	}
	return ch(24)<<24 | ch(16)<<16 | ch(8)<<8 | 0xff
}
