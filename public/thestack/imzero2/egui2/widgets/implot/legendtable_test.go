package implot

import (
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// tableFrame renders one frame of a plot whose legend is a table with the
// series' last value as its one column, and returns the rows' order.
func tableFrame(t *testing.T, ids *c.WidgetIdStack, place LegendPlacementE, n int, set func(p *Plot)) (order []string, p *Plot) {
	t.Helper()
	p = Begin(ids, "##legend-table-test", 400, 300)
	p.SetupAxisLimits(AxisX1, 0, 1, CondAlways).SetupAxisLimits(AxisY1, 0, 1, CondAlways).
		SetupLegend(place).SetupLegendTable("Last")
	set(p)
	for i := range n {
		l := "s" + strconv.Itoa(i)
		v := float64((i * 7) % n)
		if i == 1 {
			v = math.NaN()
		}
		p.LegendCells(l, MakeLegendCell(strconv.FormatFloat(v, 'f', 0, 64), v))
		p.Line(l, []float64{0, 1}, []float64{0, 1})
	}
	p.End()
	for _, it := range p.st.legendItems {
		order = append(order, it.Label)
	}
	return
}

// The rows follow the declaration order until a sort is set; SetLegendSort
// is retained across frames, NaN sorts last, and column 0 restores the
// declaration order.
func TestLegendTableSorts(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	order, p := tableFrame(t, ids, LegendRight, 4, func(*Plot) {})
	t.Cleanup(func() { Release(p.ScopeId()) })
	assert.Equal(t, []string{"s0", "s1", "s2", "s3"}, order)

	// Values: s0 0, s1 NaN, s2 2, s3 1.
	order, _ = tableFrame(t, ids, LegendRight, 4, func(p *Plot) { p.SetLegendSort(1, true) })
	assert.Equal(t, []string{"s2", "s3", "s0", "s1"}, order)
	order, p = tableFrame(t, ids, LegendRight, 4, func(*Plot) {})
	assert.Equal(t, []string{"s2", "s3", "s0", "s1"}, order, "the sort is retained")
	col, desc := p.LegendSort()
	assert.Equal(t, [2]any{1, true}, [2]any{col, desc})
	order, _ = tableFrame(t, ids, LegendRight, 4, func(p *Plot) { p.SetLegendSort(0, true) })
	assert.Equal(t, []string{"s0", "s1", "s2", "s3"}, order)
	col, desc = p.LegendSort()
	assert.Equal(t, [2]any{0, false}, [2]any{col, desc}, "no column is never descending")
}

// A table below the plot takes at most a third of the canvas height, and
// to the right at most half its width, however many series there are.
func TestLegendTableIsBounded(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	_, p := tableFrame(t, ids, LegendBelow, 60, func(*Plot) {})
	t.Cleanup(func() { Release(p.ScopeId()) })
	assert.LessOrEqual(t, p.legendH, float32(300)/3)
	x, y, w, h, ok := p.PlotAreaPrev()
	require.True(t, ok)
	_, ly := p.legendOrigin(x, y, w, h)
	assert.Greater(t, ly, y+h, "the table overlaps the plot area")

	_, p = tableFrame(t, ids, LegendRight, 60, func(*Plot) {})
	assert.LessOrEqual(t, p.legendW, float32(400)/2)
}
