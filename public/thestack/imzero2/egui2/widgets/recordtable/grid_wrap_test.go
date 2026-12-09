package recordtable

import (
	"testing"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A wrapping grid keeps a height per record row, from the frame that drew
// it, and starts over on another record.
func TestRenderGridWrapKeepsRowHeights(t *testing.T) {
	t.Cleanup(egui2test.Install())
	rec := sortRec(t, []string{"a long sentence that wraps\nand a second line", "short"}, []bool{true, true}, []int64{2, 1})
	defer rec.Release()
	var st State
	in := Input{Ids: c.NewWidgetIdStack(), ScopeKey: "t", Record: rec, Columns: gridColumns(), State: &st, WrapText: true}
	require.NoError(t, frame(in).Err)
	require.NotNil(t, st.rowH, "a wrapping grid keeps row heights")
	assert.Same(t, rec, st.wrapRec)

	in.noteRowHeight(0, 60, DefaultRowHeight)
	in.noteRowHeight(1, 10, DefaultRowHeight)
	assert.Equal(t, 60+wrapRowSlack, st.rowH[0], "a row takes its tallest cell and some slack")
	assert.Equal(t, DefaultRowHeight, st.rowH[1], "never less than the row height")
	assert.False(t, st.rowCut[0])
	require.NoError(t, frame(in).Err)
	assert.Equal(t, 60+wrapRowSlack, st.rowH[0], "heights last across frames of the same record")

	other := sortRec(t, []string{"x", "y"}, []bool{true, true}, []int64{1, 2})
	defer other.Release()
	in.Record = other
	require.NoError(t, frame(in).Err)
	assert.Empty(t, st.rowH, "heights measured on another record are dropped")
}

// A row stops growing at the ceiling, is marked cut there, and a grid
// without WrapText keeps none.
func TestRenderGridWrapCeiling(t *testing.T) {
	t.Cleanup(egui2test.Install())
	rec := sortRec(t, []string{"a", "b"}, []bool{true, true}, []int64{2, 1})
	defer rec.Release()
	var st State
	in := Input{Ids: c.NewWidgetIdStack(), ScopeKey: "t", Record: rec, Columns: gridColumns(), State: &st, WrapText: true, WrapMaxLines: 3}
	require.NoError(t, frame(in).Err)
	in.noteRowHeight(0, 500, DefaultRowHeight)
	assert.Equal(t, 3*DefaultRowHeight, st.rowH[0])
	assert.True(t, st.rowCut[0], "a cell cut at the ceiling shows its text on hover")

	in.WrapText = false
	require.NoError(t, frame(in).Err)
	assert.Nil(t, st.rowH)
}
