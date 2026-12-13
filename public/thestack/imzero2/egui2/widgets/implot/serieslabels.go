package implot

import (
	"slices"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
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
}

// SeriesLabelStats describes a frame's series labels: Shown names drawn,
// and Left series that are in the view and got no name of their own
// because the gutter has no more rows. The gutter says how many those are.
// Legend is set when the plot has more lines than its height has rows for
// names: it then names none at its line and draws its legend.
type SeriesLabelStats struct {
	Shown  int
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
)

// seriesLabel is one series named at its line: the rank of the items that
// are its line (seriesLabelRank), the text as drawn and its width, and —
// for a frame's kept labels — where the line was last seen and where the
// name went.
type seriesLabel struct {
	label  string
	text   string
	rank   uint8
	width  float32
	colHex uint32
	// ax, ay: where the line is last seen in the plot area. cy: the
	// name's centre line. shown: the name is drawn this frame.
	ax, ay, cy float32
	inView     bool
	shown      bool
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
// stroke in the line's colour joins each name to its line; a line that ends
// short of the right edge gets a dotted run from its end to the edge. A
// name is drawn in its line's colour, moved towards the text colour as far
// as it takes to be readable on the background.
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
func seriesLabelRank(k seriesKind) uint8 {
	switch k {
	case kindLine, kindStairs:
		return 2
	case kindShaded, kindShadedBetween:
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
	p.seriesLabelW = 0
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
			st.seriesLabels = append(st.seriesLabels, seriesLabel{label: s.label, rank: rank, colHex: colHex})
			continue
		}
		// The colour is that of the line the name is at — not of a band
		// under it — and, of a line drawn in several strokes, the most
		// opaque one's.
		if l := &st.seriesLabels[at]; rank > l.rank || (rank == l.rank && colHex&0xff > l.colHex&0xff) {
			l.rank, l.colHex = rank, colHex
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
	areaH := p.h - topGutterFor(p.titleShown != "", st.y.label != "") -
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
	return seriesLabelGap + seriesLabelRun + seriesLabelGap + p.seriesLabelW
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
		l.inView = false
		for si := len(p.series) - 1; si >= 0 && !l.inView; si-- {
			if s := &p.series[si]; s.label == l.label && seriesLabelRank(s.kind) == l.rank {
				l.ax, l.ay, l.inView = lineEnd(s, tr, areaX, areaY, x1, y1)
			}
		}
		if l.inView {
			inView++
		}
	}
	lo, hi := areaY-tickLabelLaneH/2, y1+tickLabelLaneH/2
	rows := seriesLabelRows(areaH)
	keep, left := seriesLabelKeep(inView, rows)
	st.seriesLabelStats = SeriesLabelStats{Shown: keep, Left: left}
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
		if !l.inView || k >= keep {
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
	textX := x1 + seriesLabelGap + seriesLabelRun + seriesLabelGap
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
		ay := clamp32(l.ay, areaY, y1)
		if l.ax < x1-2 && !hidden {
			// The line ends short of the edge: a dotted run carries the
			// eye from its end to the gutter.
			c.PaintDashedLine(l.ax+3, ay, x1, ay, 1.5, 2.5, color.Hex(l.colHex), 1).Send()
		}
		weight := float32(1.5)
		if l.label == st.legendHover {
			weight *= 2
		}
		c.PaintLine(x1+seriesLabelGap, ay, x1+seriesLabelGap+seriesLabelRun, l.cy, color.Hex(stroke), weight).Send()
		c.PaintText(textX, l.cy, 0, 1, l.text, PointLabelFontSize, color.Hex(ink)).Send()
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
	x0 := areaX + areaW + seriesLabelGap
	for i := range st.seriesLabels {
		l := &st.seriesLabels[i]
		if !l.shown {
			continue
		}
		w := seriesLabelRun + seriesLabelGap + l.width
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
// with nothing in the area.
//
// The walk goes from the end of the data backwards and stops at the first
// piece it sees, so a line that reaches the right edge costs a step or two;
// only a line wholly outside the view is walked whole.
func lineEnd(s *seriesFrame, tr transform, x0, y0, x1, y1 float32) (ax, ay float32, ok bool) {
	n := min(len(s.xs), len(s.ys))
	if s.kind == kindShadedBetween {
		n = min(n, len(s.ys2))
	}
	at := func(i int) (px, py float32, fin bool) {
		y := s.ys[i]
		if s.kind == kindShadedBetween {
			y = (y + s.ys2[i]) / 2
		}
		px, py = tr.pxX(s.xs[i]), tr.pxY(y)
		return px, py, isFinite32(px) && isFinite32(py)
	}
	const eps = 0.5
	inside := func(px, py float32) bool {
		return px >= x0-eps && px <= x1+eps && py >= y0-eps && py <= y1+eps
	}
	for i := n - 1; i >= 0; i-- {
		px, py, fin := at(i)
		if !fin {
			continue
		}
		if inside(px, py) {
			return px, py, true
		}
		if i == 0 {
			break
		}
		qx, qy, qfin := at(i - 1)
		if !qfin {
			continue
		}
		if s.kind == kindStairs {
			// A step holds the earlier value up to the later x, then rises:
			// the riser is the later piece.
			if ax, ay, ok = lastInRect(px, qy, px, py, x0, y0, x1, y1); ok {
				return
			}
			if ax, ay, ok = lastInRect(qx, qy, px, qy, x0, y0, x1, y1); ok {
				return
			}
			continue
		}
		if ax, ay, ok = lastInRect(qx, qy, px, py, x0, y0, x1, y1); ok {
			return
		}
	}
	return 0, 0, false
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
