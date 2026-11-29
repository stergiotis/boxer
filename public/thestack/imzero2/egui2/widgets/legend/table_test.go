package legend

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

func tableItems(n int) (items []Item) {
	for i := range n {
		items = append(items, Item{Label: "series " + strings.Repeat("x", i), Cells: []Cell{MakeCell("1.0", 1), MakeCell("2.0", 2)}})
	}
	return
}

// A table is a header plus one row per item, wide enough for its widest
// cell; past MaxHeight the rows end in a "+N more" line, never fewer than
// minTableRows lines of items.
func TestTableLayoutCapsRows(t *testing.T) {
	st := Style{Columns: []string{"Min", "Max"}}.withDefaults()
	g := tableLayout(tableItems(4), st)
	assert.Equal(t, 4, g.shown)
	assert.InDelta(t, st.Padding*2+5*st.RowHeight, g.h, 0.01)
	assert.Greater(t, g.colX[1], g.colX[0])

	st.MaxHeight = st.Padding*2 + 6*st.RowHeight
	g = tableLayout(tableItems(20), st)
	assert.Equal(t, 4, g.shown, "a header, four rows and the +N line in six lines")
	assert.LessOrEqual(t, g.h, st.MaxHeight)

	st.MaxHeight = 1
	g = tableLayout(tableItems(20), st)
	assert.Equal(t, minTableRows-1, g.shown, "a tiny bound still shows a few rows")
}

// Labels shorten to keep the box within MaxWidth; the value columns keep
// their width.
func TestTableShortensLabels(t *testing.T) {
	st := Style{Columns: []string{"Last"}}.withDefaults()
	items := []Item{{Label: strings.Repeat("long label ", 20), Cells: []Cell{MakeCell("12.5 ms", 12.5)}}}
	wide := tableLayout(items, st)
	st.MaxWidth = 200
	narrow := tableLayout(items, st)
	assert.LessOrEqual(t, narrow.w, float32(200))
	assert.Less(t, narrow.labelW, wide.labelW)
	assert.Equal(t, wide.colW, narrow.colW)
	s := shorten(items[0].Label, narrow.labelW, st)
	assert.True(t, strings.HasSuffix(s, "…"))
	assert.LessOrEqual(t, st.TextWidth(s, st.FontSize), narrow.labelW)
}

// SortItems is stable and puts NaN and a missing cell last, ascending or
// descending; NextSort cycles a column ascending, descending, off.
func TestSortItems(t *testing.T) {
	items := []Item{
		{Label: "a", Cells: []Cell{MakeCell("", 2)}},
		{Label: "b", Cells: []Cell{MakeCell("", math.NaN())}},
		{Label: "c"},
		{Label: "d", Cells: []Cell{MakeCell("", 1)}},
		{Label: "e", Cells: []Cell{MakeCell("", 2)}},
	}
	order := func() (s string) {
		for _, it := range items {
			s += it.Label
		}
		return
	}
	SortItems(items, 1, false)
	assert.Equal(t, "daebc", order())
	SortItems(items, 1, true)
	assert.Equal(t, "aedbc", order())
	SortItems(items, 0, false)
	assert.Equal(t, "aedbc", order(), "column 0 leaves the order alone")

	col, desc := NextSort(0, false, 2)
	assert.Equal(t, [2]any{2, false}, [2]any{col, desc})
	col, desc = NextSort(col, desc, 2)
	assert.Equal(t, [2]any{2, true}, [2]any{col, desc})
	col, desc = NextSort(col, desc, 2)
	assert.Equal(t, [2]any{0, false}, [2]any{col, desc})
	col, desc = NextSort(2, true, 1)
	assert.Equal(t, [2]any{1, false}, [2]any{col, desc}, "another column starts ascending")
}

// A click on a header is read back as its column; the table draws without
// error, with its header regions after its rows.
func TestReadColumnAndPaint(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager
	ids := c.NewWidgetIdStack()
	st := Style{Columns: []string{"Min", "Max"}, SortColumn: 2, SortDesc: true}
	items := tableItems(3)
	Paint(items, 0, 0, st)
	EmitSense(ids, "legend-", items, 0, 0, st)
	assert.Equal(t, -1, ReadColumn(sm, ids, "legend-", 2))
	sm.ScriptReset()
	sm.ScriptResponse(widgethandle.Make(ids.PrepareStr(columnKey("legend-", 1)).Derive()), c.PrimaryClickedResponseFlags)
	require.Equal(t, 1, ReadColumn(sm, ids, "legend-", 2))
	assert.Equal(t, "Min 1.0 · Max 2.0. ", cellsTip(st.Columns, items[0].Cells))
}
