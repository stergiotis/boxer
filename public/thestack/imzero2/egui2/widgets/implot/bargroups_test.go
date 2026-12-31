package implot

import (
	"math"
	"testing"
)

func TestBarGroupsSideBySideSplitsTheGroup(t *testing.T) {
	p := newTestPlot()
	p.BarGroups([]string{"a", "b"}, [][]float64{{1, 2}, {3, 4}}, []float64{0, 1}, 0.8, 0)
	if len(p.series) != 2 {
		t.Fatalf("series = %d, want 2", len(p.series))
	}
	a, b := p.series[0], p.series[1]
	if a.kind != seriesKindBars || a.width != 0.4 || b.width != 0.4 {
		t.Errorf("kind %v widths %v %v, want seriesKindBars 0.4 0.4", a.kind, a.width, b.width)
	}
	if !near(a.xs[0], -0.2) || !near(b.xs[0], 0.2) || !near(a.xs[1], 0.8) || !near(b.xs[1], 1.2) {
		t.Errorf("positions a=%v b=%v, want a=[-0.2 0.8] b=[0.2 1.2]", a.xs, b.xs)
	}
	if !near(p.dataXMin, -0.4) || !near(p.dataXMax, 1.4) || p.dataYMin != 0 || p.dataYMax != 4 {
		t.Errorf("fit = x[%v, %v] y[%v, %v], want x[-0.4, 1.4] y[0, 4]", p.dataXMin, p.dataXMax, p.dataYMin, p.dataYMax)
	}
}

func TestBarGroupsStackedSplitsSigns(t *testing.T) {
	p := newTestPlot()
	p.BarGroups([]string{"a", "b", "c"},
		[][]float64{{1, -1}, {2, math.NaN()}, {-3, -2}}, []float64{0, 1}, 0.6, BarGroupsStacked)
	want := []struct{ base, top []float64 }{
		{[]float64{0, 0}, []float64{1, -1}},
		{[]float64{1, math.NaN()}, []float64{3, math.NaN()}},
		{[]float64{0, -1}, []float64{-3, -3}},
	}
	for i, w := range want {
		s := p.series[i]
		if s.width != 0.6 {
			t.Errorf("series %d width %v, want the whole group 0.6", i, s.width)
		}
		if !sameFloats(s.refs, w.base) || !sameFloats(s.ys, w.top) {
			t.Errorf("series %d base %v top %v, want %v %v", i, s.refs, s.ys, w.base, w.top)
		}
	}
	if p.dataYMin != -3 || p.dataYMax != 3 {
		t.Errorf("fit y = [%v, %v], want [-3, 3]", p.dataYMin, p.dataYMax)
	}
}

func TestBarGroupsStackedSkipsHiddenLayer(t *testing.T) {
	p := newTestPlot()
	p.SetSeriesHidden("a", true)
	p.BarGroups([]string{"a", "b"}, [][]float64{{5}, {2}}, []float64{0}, 1, BarGroupsStacked)
	if b := p.series[1]; b.refs[0] != 0 || b.ys[0] != 2 {
		t.Errorf("layer above a hidden one spans [%v, %v], want [0, 2]", b.refs[0], b.ys[0])
	}
	if p.dataYMax != 2 {
		t.Errorf("fit y max = %v, want 2 (the hidden layer does not fit)", p.dataYMax)
	}
}

func TestBarGroupsStackedHorizontalRects(t *testing.T) {
	p := newTestPlot()
	p.BarGroups([]string{"a", "b"}, [][]float64{{2}, {3}}, []float64{5}, 1, BarGroupsStacked|BarGroupsHorizontal)
	s := p.series[1]
	if s.kind != seriesKindBarsH {
		t.Fatalf("kind = %v, want seriesKindBarsH", s.kind)
	}
	minXs, minYs, maxXs, maxYs, _ := barRects(&s, barsTransform(), 0)
	got := rectsOf(minXs, minYs, maxXs, maxYs)
	// Layer b runs x 2 → 5 (20 → 50 px) on the band y 4.5 → 5.5 (55 → 45 px).
	if want := []rect{{20, 45, 50, 55}}; len(got) != 1 || got[0] != want[0] {
		t.Errorf("rects = %+v, want %+v", got, want)
	}
}

func TestBarGroupsRenderOneOpcodePerSeries(t *testing.T) {
	none := renderBarsFrame(t, func(*Plot) {})
	stacked := renderBarsFrame(t, func(p *Plot) {
		p.BarGroups([]string{"a", "b", "c"}, [][]float64{{1, 2}, {3, 4}, {-1, 2}}, []float64{0, 1}, 0.7, BarGroupsStacked)
	})
	if stacked != none+3 {
		t.Errorf("three stacked series sent %d messages over an empty plot's %d, want three more", stacked, none)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

func sameFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !(a[i] == b[i] || math.IsNaN(a[i]) && math.IsNaN(b[i])) {
			return false
		}
	}
	return true
}
