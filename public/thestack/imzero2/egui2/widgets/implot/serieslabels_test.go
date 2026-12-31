package implot

import (
	"math"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	"github.com/stretchr/testify/require"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// seriesLabelFrame renders one frame of a 500×300 plot over [0,10]×[0,10]
// with series labels on and returns the handle and its plot area.
func seriesLabelFrame(t *testing.T, opts SeriesLabelOptions, declare func(p *Plot)) (p *Plot, x, y, w, h float32) {
	t.Helper()
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	p = Begin(ids, "##series-label-test", 500, 300)
	p.SetupAxisLimits(AxisX1, 0, 10, CondAlways).SetupAxisLimits(AxisY1, 0, 10, CondAlways)
	p.SetupSeriesLabels(opts)
	declare(p)
	p.End()
	t.Cleanup(func() { Release(p.ScopeId()) })
	x, y, w, h, ok := p.PlotAreaPrev()
	require.True(t, ok)
	return
}

func labelOf(t *testing.T, p *Plot, label string) seriesLabel {
	t.Helper()
	for _, l := range p.st.seriesLabels {
		if l.label == label {
			return l
		}
	}
	t.Fatalf("no series label %q", label)
	return seriesLabel{}
}

var tenXs = []float64{0, 5, 10}

// The gutter is as wide as the widest name and comes out of the plot
// area's width; a name sits at the height its line reaches the right edge.
func TestSeriesLabelsTakeAGutterAsWideAsTheWidestName(t *testing.T) {
	_, _, _, w0, _ := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {})
	p, x, y, w, h := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("up", tenXs, []float64{0, 4, 8})
		p.Line("a much longer name", tenXs, []float64{9, 5, 2})
	})
	widest := EstimateTextWidth("a much longer name", PointLabelFontSize)
	require.InDelta(t, widest, p.seriesLabelW, 1e-3)
	require.InDelta(t, w0-p.seriesLabelReserve(), w, 1e-3)
	require.Equal(t, SeriesLabelStats{Shown: 2}, p.SeriesLabelStats())

	up, long := labelOf(t, p, "up"), labelOf(t, p, "a much longer name")
	require.True(t, up.shown && long.shown)
	require.InDelta(t, x+w, up.ax, 0.01, "the line reaches the right edge")
	require.InDelta(t, y+h*0.2, up.ay, 0.01, "at y = 8 of 10")
	require.InDelta(t, up.ay, up.cy, 0.01, "a name with room sits at its line's end")
	require.InDelta(t, y+h*0.8, long.cy, 0.01)
}

// Lines named at their ends leave the legend; series that are not lines
// stay in it, and KeepLegend or a legend table keeps every row.
func TestSeriesNamedAtTheirLinesLeaveTheLegend(t *testing.T) {
	declare := func(p *Plot) {
		p.Line("line", tenXs, []float64{1, 2, 3})
		p.Stairs("steps", tenXs, []float64{4, 5, 6})
		p.ShadedBetween("band", tenXs, []float64{6, 6, 6}, []float64{8, 8, 8})
		p.Scatter("marks", tenXs, []float64{7, 7, 7}, MarkerCircle, 3)
		p.Bars("bars", tenXs, []float64{1, 1, 1}, 0.5)
	}
	rows := func(p *Plot) (labels []string) {
		for _, it := range p.st.legendItems {
			labels = append(labels, it.Label)
		}
		return
	}
	p, _, _, _, _ := seriesLabelFrame(t, SeriesLabelOptions{}, declare)
	require.Equal(t, []string{"marks", "bars"}, rows(p))
	require.Len(t, p.st.seriesLabels, 3)

	p, _, _, _, _ = seriesLabelFrame(t, SeriesLabelOptions{KeepLegend: true}, declare)
	require.Len(t, rows(p), 5)
	require.Len(t, p.st.seriesLabels, 3, "and the names are drawn as well")

	// A legend table's cells are not repeated at the lines: it keeps its rows.
	p, _, _, _, _ = seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.SetupLegendTable("last")
		declare(p)
	})
	require.Len(t, rows(p), 5)
	require.Len(t, p.st.seriesLabels, 3)
}

// A band under a line of the same label is one name, at the line and in
// the line's colour, whichever was declared first.
func TestALabelIsNamedAtItsLineNotItsBand(t *testing.T) {
	p, _, y, _, h := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.SetNextColor(0x11223340)
		p.ShadedBetween("demand", tenXs, []float64{0, 0, 0}, []float64{4, 4, 4})
		p.SetNextColor(0x112233ff)
		p.Line("demand", tenXs, []float64{5, 5, 5})
	})
	require.Len(t, p.st.seriesLabels, 1)
	l := labelOf(t, p, "demand")
	require.InDelta(t, y+h*0.5, l.ay, 0.01, "the line's height, not the band's middle")
	require.Equal(t, uint32(0x112233ff), l.colHex)

	// A line drawn as a faint trace, a strong stroke and a second run: one
	// name, in the strong colour, at the end of the last run.
	p, _, y, _, h = seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.SetNextColor(0x11223340)
		p.Line("s", tenXs, []float64{1, 1, 1})
		p.SetNextColor(0x112233ff)
		p.Line("s", []float64{0, 5}, []float64{2, 2})
		p.SetNextColor(0x11223380)
		p.Line("s", []float64{5, 10}, []float64{2, 3})
	})
	require.Len(t, p.st.seriesLabels, 1)
	l = labelOf(t, p, "s")
	require.Equal(t, uint32(0x112233ff), l.colHex)
	require.InDelta(t, y+h*0.7, l.ay, 0.01)

	// A band alone is named at its middle.
	p, _, y, _, h = seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.ShadedBetween("band", tenXs, []float64{2, 2, 2}, []float64{4, 4, 4})
	})
	require.InDelta(t, y+h*0.7, labelOf(t, p, "band").ay, 0.01)
}

// Names whose lines end at one height are moved apart by a row each, keep
// their order, and stay centred on where they wanted to be.
func TestNamesThatWouldOverlapMoveApartAndKeepTheirOrder(t *testing.T) {
	p, _, y, _, h := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("c", tenXs, []float64{0, 0, 4.9})
		p.Line("a", tenXs, []float64{0, 0, 5.1})
		p.Line("b", tenXs, []float64{0, 0, 5.0})
	})
	a, b, cc := labelOf(t, p, "a"), labelOf(t, p, "b"), labelOf(t, p, "c")
	pitch := float32(tickLabelLaneH + tickLabelGapY)
	require.InDelta(t, pitch, b.cy-a.cy, 0.01)
	require.InDelta(t, pitch, cc.cy-b.cy, 0.01)
	require.InDelta(t, y+h*0.5, b.cy, 0.01, "the middle name stays on its line")

	// The same frame again gives the same places.
	q, _, _, _, _ := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("c", tenXs, []float64{0, 0, 4.9})
		p.Line("a", tenXs, []float64{0, 0, 5.1})
		p.Line("b", tenXs, []float64{0, 0, 5.0})
	})
	require.Equal(t, a.cy, labelOf(t, q, "a").cy)
}

// Names stay inside the band at the area's edges: a line that ends at the
// top corner does not push its name off the canvas.
func TestNamesAtTheEdgesStayInTheBand(t *testing.T) {
	p, _, y, _, h := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("t1", tenXs, []float64{0, 0, 10})
		p.Line("t2", tenXs, []float64{0, 0, 9.99})
		p.Line("t3", tenXs, []float64{0, 0, 9.98})
	})
	for _, name := range []string{"t1", "t2", "t3"} {
		l := labelOf(t, p, name)
		require.GreaterOrEqual(t, l.cy, y-0.01, name)
		require.LessOrEqual(t, l.cy, y+h+0.01, name)
	}
	require.Less(t, labelOf(t, p, "t1").cy, labelOf(t, p, "t2").cy)
}

// A hidden series keeps its name where its line would end, so a click can
// bring it back; a line out of view has none.
func TestAHiddenSeriesKeepsItsNameAndALineOutOfViewHasNone(t *testing.T) {
	p, _, _, _, _ := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.SetSeriesHidden("gone", true)
		p.Line("gone", tenXs, []float64{1, 2, 3})
		p.Line("above", tenXs, []float64{20, 30, 40})
		p.Line("here", tenXs, []float64{5, 5, 5})
	})
	require.True(t, labelOf(t, p, "gone").shown)
	require.False(t, labelOf(t, p, "above").shown)
	require.True(t, labelOf(t, p, "here").shown)
	require.Equal(t, SeriesLabelStats{Shown: 2}, p.SeriesLabelStats())
	require.Empty(t, p.st.legendItems, "the hidden series is reached by its name, not by a legend row")
}

// More lines than the plot's height has rows for names: the plot draws its
// legend and takes no gutter. So does a plot too narrow for one.
func TestMoreLinesThanRowsFallBackToTheLegend(t *testing.T) {
	many := func(p *Plot) {
		for k := range 40 {
			p.Line(strings.Repeat("s", k+1), tenXs, []float64{0, 1, float64(k) / 4})
		}
	}
	_, _, _, w0, _ := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {})
	p, _, _, w, _ := seriesLabelFrame(t, SeriesLabelOptions{}, many)
	require.Equal(t, SeriesLabelStats{Legend: true}, p.SeriesLabelStats())
	require.Empty(t, p.st.seriesLabels)
	require.Len(t, p.st.legendItems, 40)
	require.Equal(t, w0, w)

	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	narrow := Begin(ids, "##series-label-narrow", seriesLabelMinPlotW-1, 300)
	narrow.SetupSeriesLabels(SeriesLabelOptions{})
	narrow.Line("a", tenXs, tenXs)
	narrow.End()
	t.Cleanup(func() { Release(narrow.ScopeId()) })
	require.True(t, narrow.SeriesLabelStats().Legend)
	require.Len(t, narrow.st.legendItems, 1)
}

func TestTheCountTakesTheLastRow(t *testing.T) {
	for _, tc := range []struct{ inView, rows, keep, left int }{
		{3, 5, 3, 0}, {5, 5, 5, 0}, {6, 5, 4, 2}, {9, 1, 0, 9}, {2, 0, 0, 2},
	} {
		keep, left := seriesLabelKeep(tc.inView, tc.rows)
		require.Equal(t, [2]int{tc.keep, tc.left}, [2]int{keep, left}, "%d lines, %d rows", tc.inView, tc.rows)
	}
}

// A name wider than the cap is cut with an ellipsis, and the gutter is the
// cut name's width.
func TestALongNameIsCutToTheCap(t *testing.T) {
	long := "a series whose name goes on for rather longer than a gutter should"
	p, _, _, _, _ := seriesLabelFrame(t, SeriesLabelOptions{MaxWidth: 60}, func(p *Plot) {
		p.Line(long, tenXs, tenXs)
	})
	l := labelOf(t, p, long)
	require.NotEqual(t, long, l.text)
	require.True(t, strings.HasSuffix(l.text, "…"))
	require.LessOrEqual(t, l.width, float32(60))
	require.Equal(t, l.width, p.seriesLabelW)
}

func TestLineEndIsWhereTheLineIsLastSeen(t *testing.T) {
	// 100×100 pixels over [0,10]×[0,10], y up.
	tr := newTransform(Range{0, 10}, Range{0, 10}, ScaleLinear, ScaleLinear, 0, 0, 100, 100)
	var how lineEndE
	end := func(s seriesFrame) (x, y float32, ok bool) {
		x, y, how = lineEnd(&s, tr, 0, 0, 100, 100)
		return x, y, how != lineEndNone
	}
	line := func(xs, ys []float64) seriesFrame { return seriesFrame{kind: seriesKindLine, xs: xs, ys: ys} }

	x, y, ok := end(line([]float64{0, 4}, []float64{0, 4}))
	require.True(t, ok)
	require.InDelta(t, 40, x, 0.01, "the data ends inside the view")
	require.InDelta(t, 60, y, 0.01)
	require.Equal(t, lineEndPoint, how)

	x, y, ok = end(line([]float64{0, 20}, []float64{0, 10}))
	require.True(t, ok)
	require.InDelta(t, 100, x, 0.01, "the line goes on past the right edge")
	require.InDelta(t, 50, y, 0.01)
	require.Equal(t, lineEndRight, how)

	x, y, ok = end(line([]float64{0, 10}, []float64{0, 20}))
	require.True(t, ok)
	require.InDelta(t, 50, x, 0.01, "the line leaves through the top")
	require.InDelta(t, 0, y, 0.01)
	require.Equal(t, lineEndOut, how)

	_, _, ok = end(line([]float64{0, 10}, []float64{20, 30}))
	require.False(t, ok, "wholly above the view")

	x, _, ok = end(line([]float64{0, 3, 6, 9}, []float64{1, 1, math.NaN(), math.NaN()}))
	require.True(t, ok)
	require.InDelta(t, 30, x, 0.01, "a gap at the end is not the end")

	// A step holds its value to the next x: the last piece in a view cut
	// at x = 10 is the flat run, at the earlier value.
	x, y, ok = end(seriesFrame{kind: seriesKindStairs, xs: []float64{0, 20}, ys: []float64{2, 9}})
	require.True(t, ok)
	require.InDelta(t, 100, x, 0.01)
	require.InDelta(t, 80, y, 0.01)

	// A line that enters and leaves between two samples outside the view.
	x, y, ok = end(line([]float64{-10, 20}, []float64{5, 5}))
	require.True(t, ok)
	require.InDelta(t, 100, x, 0.01)
	require.InDelta(t, 50, y, 0.01)
}

// A line whose data ends inside the plot area is named beside its end, and
// takes no row of the gutter; the gutter keeps its width.
func TestALineThatEndsInsideIsNamedBesideItsEnd(t *testing.T) {
	p, x, y, w, h := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("whole", tenXs, []float64{8, 8, 8})
		p.Line("short", []float64{0, 2, 4}, []float64{2, 2, 2})
	})
	require.Equal(t, SeriesLabelStats{Shown: 2, Beside: 1}, p.SeriesLabelStats())
	short, whole := labelOf(t, p, "short"), labelOf(t, p, "whole")
	require.True(t, short.beside)
	require.False(t, whole.beside)
	require.InDelta(t, x+0.4*w+seriesLabelBeside, short.tx, 0.01, "the name starts just past the line's end")
	require.InDelta(t, y+0.8*h, short.cy, 0.01, "at the line's height")
	require.LessOrEqual(t, short.tx+short.width, x+w)
	require.Equal(t, EstimateTextWidth("whole", PointLabelFontSize), p.seriesLabelW, "the gutter is sized by every name")
}

// A name beside its line's end must not be drawn through another line, nor
// past the area's edge: either sends it to the gutter, where a dotted run
// leads to it.
func TestANameBesideGivesWayToALineAndToTheEdge(t *testing.T) {
	p, _, _, _, _ := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("short", []float64{0, 2, 4}, []float64{2, 2, 2})
		// Runs through where the name would stand.
		p.Line("crossing", tenXs, []float64{2, 2, 2})
	})
	require.False(t, labelOf(t, p, "short").beside)
	require.Equal(t, SeriesLabelStats{Shown: 2}, p.SeriesLabelStats())

	p, _, _, _, _ = seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("whole", tenXs, []float64{8, 8, 8})
		p.Line("a name with no room left of the edge", []float64{0, 5, 9}, []float64{2, 2, 2})
	})
	require.False(t, labelOf(t, p, "a name with no room left of the edge").beside)

	// A band under the name does not send it away; a hidden line does not
	// either.
	p, _, _, _, _ = seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("short", []float64{0, 2, 4}, []float64{2, 2, 2})
		p.Shaded("band", tenXs, []float64{3, 3, 3}, 0)
		p.Line("crossing", tenXs, []float64{2, 2, 2})
		p.SetSeriesHidden("crossing", true)
	})
	require.True(t, labelOf(t, p, "short").beside)
}

// Two lines that end at the same place: the first is named beside its end,
// the second finds the place taken and goes to the gutter.
func TestTwoNamesBesideDoNotOverlap(t *testing.T) {
	p, _, _, _, _ := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("whole", tenXs, []float64{9, 9, 9})
		p.Line("first", []float64{0, 2, 4}, []float64{2, 2, 2})
		p.Line("second", []float64{0, 2, 4}, []float64{4, 3, 2.1})
	})
	first, second := labelOf(t, p, "first"), labelOf(t, p, "second")
	require.False(t, first.beside && second.beside)
	require.Equal(t, 3, p.SeriesLabelStats().Shown)
}

// Lines that all stop at one place short of the edge keep their names in the
// gutter: a name beside is for the line that stops while others go on. And
// a name beside does not stand in the dotted run of a line named in the
// gutter.
func TestNamesBesideAreForLinesThatStopEarly(t *testing.T) {
	p, _, _, _, _ := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("one", []float64{0, 2, 4}, []float64{2, 2, 2})
		p.Line("two", []float64{0, 2, 4}, []float64{7, 7, 7})
	})
	require.Equal(t, SeriesLabelStats{Shown: 2}, p.SeriesLabelStats())

	p, _, _, _, _ = seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("whole", tenXs, []float64{9, 9, 9})
		// Ends first, at the height the next one ends at further right:
		// its name beside would stand where that one's is, and that one's
		// in its run.
		p.Line("early", []float64{0, 1, 2}, []float64{5, 5, 5})
		p.Line("later", []float64{0, 1.3, 2.6}, []float64{1, 3, 5})
	})
	early, later := labelOf(t, p, "early"), labelOf(t, p, "later")
	require.False(t, early.beside, "the later line ends in the name's box")
	require.False(t, later.beside, "the name would stand in the run that leads to the early line's")
	require.True(t, labelOf(t, p, "whole").shown)
}

// With Values each line's name is followed by the value at which the line
// is last seen, in a column whose width comes from the axis and not from
// the values drawn.
func TestValuesFollowTheNames(t *testing.T) {
	p, _, _, w, _ := seriesLabelFrame(t, SeriesLabelOptions{Values: true}, func(p *Plot) {
		p.Line("ends at the edge", tenXs, []float64{0, 4, 8.3})
		p.Line("runs past it", []float64{0, 20}, []float64{0, 10})
		p.Line("leaves through the top", []float64{0, 5}, []float64{0, 20})
		p.Line("short", []float64{0, 2, 4}, []float64{6.5, 6.5, 6.5})
		p.Shaded("band", tenXs, []float64{1, 1, 1}, 0)
	})
	require.Equal(t, "8.3", labelOf(t, p, "ends at the edge").value, "one digit past the ticks, which step by 2")
	require.Equal(t, "5.0", labelOf(t, p, "runs past it").value, "the value at the right edge")
	require.Empty(t, labelOf(t, p, "leaves through the top").value, "the line is not last seen at a value of its own")
	require.Empty(t, labelOf(t, p, "band").value)
	short := labelOf(t, p, "short")
	require.True(t, short.beside)
	require.Equal(t, "6.5", short.value)

	// The column is as wide as the range's ends print, and comes out of the
	// plot area with the names' gutter.
	require.Equal(t, monoTextWidth(p.seriesValueText(10), PointLabelFontSize), p.seriesValueW)
	q, _, _, w0, _ := seriesLabelFrame(t, SeriesLabelOptions{}, func(p *Plot) {
		p.Line("ends at the edge", tenXs, []float64{0, 4, 8.3})
		p.Line("runs past it", []float64{0, 20}, []float64{0, 10})
		p.Line("leaves through the top", []float64{0, 5}, []float64{0, 20})
		p.Line("short", []float64{0, 2, 4}, []float64{6.5, 6.5, 6.5})
		p.Shaded("band", tenXs, []float64{1, 1, 1}, 0)
	})
	require.Zero(t, q.seriesValueW)
	require.InDelta(t, w0-seriesLabelValueGap-p.seriesValueW, w, 1e-3)
}

// A value is printed one digit past the ticks and in their unit, a value
// that rounds to zero has no sign, and an axis whose values run over
// magnitudes takes four significant digits.
func TestSeriesValueText(t *testing.T) {
	form := func(grain int, most float64) finddivisions.Notation {
		n, _ := finddivisions.UnitsCount.Notation(grain, most)
		return n
	}
	p := &Plot{seriesValueForm: form(-1, 60)}
	require.Equal(t, "54.60", p.seriesValueText(54.6))
	require.Equal(t, "-0.25", p.seriesValueText(-0.25))
	require.Equal(t, "0.00", p.seriesValueText(-0.0004))
	p.seriesValueForm = form(1, 60)
	require.Equal(t, "0", p.seriesValueText(0))
	require.Equal(t, "-3.4", p.seriesValueText(-3.4))
	p.seriesValueForm = form(6, 2e6)
	require.Equal(t, "1.2M", p.seriesValueText(1234567))
	require.Equal(t, "0.0M", p.seriesValueText(-400))
	p.seriesValueForm = finddivisions.UnitsCount.Each(4)
	require.Equal(t, "1.235M", p.seriesValueText(1234567))
	require.Equal(t, "0.001235", p.seriesValueText(0.0012346))
}

// On an axis written in thousands the values beside the names are too, one
// digit past the ticks.
func TestValuesTakeTheAxisUnit(t *testing.T) {
	p, _, _, _, _ := seriesLabelFrame(t, SeriesLabelOptions{Values: true}, func(p *Plot) {
		p.SetupAxisLimits(AxisY1, 0, 50000, CondAlways)
		p.Line("visits", tenXs, []float64{0, 21000, 43260})
		p.Line("orders", tenXs, []float64{0, 4000, 9000})
	})
	require.Equal(t, "k", p.seriesValueForm.Suffix)
	require.Equal(t, "43.3k", labelOf(t, p, "visits").value, "the ticks step by 10k, so one decimal")
	require.Equal(t, "9.0k", labelOf(t, p, "orders").value)
}

// A pale colour is darkened on a light background until it reads, keeping
// its hue; a colour that reads is left alone; on a dark background the
// move is towards white.
func TestANameKeepsItsHueAndGivesUpLightness(t *testing.T) {
	const white, black, ink = 0xffffffff, 0x101010ff, 0x555555ff
	const yellow = 0xf0e442ff
	got := readableInk(yellow, white, ink)
	require.GreaterOrEqual(t, ContrastRatio(got, white), float64(seriesLabelContrast))
	r, g, b := got>>24&0xff, got>>16&0xff, got>>8&0xff
	require.Greater(t, r, b, "still yellow")
	require.Greater(t, g, b)
	require.NotEqual(t, uint32(ink), got)

	const navy = 0x0b2a6bff
	require.Equal(t, uint32(navy), readableInk(navy, white, ink), "a colour that reads is drawn as it is")
	lit := readableInk(navy, black, ink)
	require.GreaterOrEqual(t, ContrastRatio(lit, black), float64(seriesLabelContrast))
	require.Greater(t, RelativeLuminance(lit), RelativeLuminance(navy))
}
