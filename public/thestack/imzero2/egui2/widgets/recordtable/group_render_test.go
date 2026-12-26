package recordtable

import (
	"bytes"
	"testing"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A grouped grid renders under the discard channel — two levels, a column
// and a path, aggregates on, the cells cache on — from a zero State, and
// reports no gesture; a toggle applied between frames re-flattens; a
// broken level is drawn as a message, not a panic.
func TestRenderGridGroupedHeadless(t *testing.T) {
	t.Cleanup(egui2test.Install())
	rec := groupRec(t, []int64{2, 1, 2, 1}, []string{"/m/a", "/m/a", "/m/b", "/x"}, []float64{1, 2, 3, 4})
	defer rec.Release()
	var st State
	var groups GroupState
	groups.SetLevels([]GroupLevel{{Arrow: colEnt, KeyIsRow: true}, {Segments: segments(rec)}})
	cols := aggCols(AggSum)
	cols[colVal].Agg = AggMean
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "g", Record: rec, Columns: cols,
		Groups: &groups, Selected: 2, HasSelection: true,
		SelectedKeyRow: 1, HasSelectedKeyRow: true,
		CellsKey: "same", State: &st,
	}
	res := frame(in)
	require.NoError(t, res.Err)
	assert.Equal(t, int64(-1), res.Clicked)
	assert.Equal(t, int32(-1), res.GroupToggled)
	assert.Equal(t, int64(-1), res.GroupClicked)
	assert.Equal(t, -1, res.GroupOrderClicked)
	lay := groups.Layout()
	assert.Equal(t, "v1 .vm ..1 .3 v2 .vm ..0 ..2", draw(lay))

	// A second frame with nothing changed; then a toggle, which the grid
	// does not apply itself.
	res = frame(in)
	require.NoError(t, res.Err)
	groups.Apply(Result{GroupToggled: lay.GroupAt(0), GroupOrderClicked: -1})
	res = frame(in)
	require.NoError(t, res.Err)
	assert.Equal(t, ">1 v2 .vm ..0 ..2", draw(groups.Layout()))

	// Paging windows the lines, group lines included.
	in.PageStart, in.PageEnd = 1, 3
	require.NoError(t, frame(in).Err)
	in.PageStart, in.PageEnd = 0, 0

	// A nil record draws the headers over no rows, grouped or not.
	in.Record = nil
	require.NoError(t, frame(in).Err)
	in.Record = rec

	// A level on a column the record lacks is drawn as a message.
	groups.SetLevels([]GroupLevel{{Arrow: 9}})
	assert.Error(t, frame(in).Err)
}

// Apply folds the toggled group and reverses the clicked level; a Result
// with nothing in it changes nothing.
func TestGroupStateApply(t *testing.T) {
	rec := groupRec(t, []int64{1, 2}, []string{"/a", "/b"}, []float64{1, 2})
	defer rec.Release()
	var st GroupState
	st.SetLevels([]GroupLevel{{Arrow: colEnt}})
	lay, err := st.LayoutFor(rec, nil, 2, aggCols(AggNone))
	require.NoError(t, err)
	gen := st.Gen()
	st.Apply(Result{GroupToggled: -1, GroupOrderClicked: -1})
	assert.Equal(t, gen, st.Gen())
	st.Apply(Result{GroupToggled: lay.GroupAt(0), GroupOrderClicked: -1})
	assert.False(t, st.IsOpen(lay.Groups[lay.GroupAt(0)]))
	assert.Equal(t, " ▲", st.Glyph(0))
	st.Apply(Result{GroupToggled: -1, GroupOrderClicked: 0})
	assert.True(t, st.Levels()[0].Order.Desc)
	assert.Equal(t, " ▼", st.Glyph(0))
	assert.Equal(t, "", st.Glyph(3), "no such level")
	lay, err = st.LayoutFor(rec, nil, 2, aggCols(AggNone))
	require.NoError(t, err)
	assert.Equal(t, "v2 .1 >1", draw(lay), "reversed, with the folded group still folded")
}

// The header of a grouped column reverses its level; a level with its own
// Key does not claim the column it reads.
func TestGroupLevelOf(t *testing.T) {
	var st GroupState
	st.SetLevels([]GroupLevel{{Arrow: 1}, {Arrow: 2, Key: func(int64) Key { return Key{} }}})
	in := Input{Groups: &st}
	assert.Equal(t, 0, in.groupLevelOf(1))
	assert.Equal(t, -1, in.groupLevelOf(2), "a Key of its own")
	assert.Equal(t, -1, in.groupLevelOf(0))
	assert.Equal(t, -1, (&Input{}).groupLevelOf(1))
}

func TestFormatAgg(t *testing.T) {
	var v AggValue
	v.addLeaf(1, true)
	v.addLeaf(2.5, true)
	v.addLeaf(0, false)
	assert.Equal(t, "3", FormatAgg(AggCount, v))
	assert.Equal(t, "3.5", FormatAgg(AggSum, v))
	assert.Equal(t, "1", FormatAgg(AggMin, v))
	assert.Equal(t, "2.5", FormatAgg(AggMax, v))
	assert.Equal(t, "1.75", FormatAgg(AggMean, v))
	assert.Equal(t, "", FormatAgg(AggNone, v))
	assert.Equal(t, "", FormatAgg(AggSum, AggValue{Count: 2}), "no numeric value")
	var third AggValue
	third.addLeaf(1, true)
	third.addLeaf(0, true)
	third.addLeaf(0, true)
	assert.Equal(t, "0.333", FormatAgg(AggMean, third))
}

// Under PaneWidth, hiding an earlier column via Column.From must neither break
// GroupOrder.AggColumn (indexed in the host's Columns) nor look up the wrong
// column's aggregate when drawing group cells.
func TestRenderGridGroupedPaneWidthKeepsHostColumns(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	t.Cleanup(reset)
	rec := groupRec(t, []int64{1, 1, 2}, []string{"/a", "/b", "/a"}, []float64{111, 222, 77})
	defer rec.Release()

	var groups GroupState
	groups.SetLevels([]GroupLevel{{
		Arrow: colEnt,
		Order: GroupOrder{ByAgg: true, AggColumn: colVal},
	}})

	cols := []Column{
		{Arrow: colEnt},
		{Arrow: colPath, From: 900}, // hidden at PaneWidth 400
		{Arrow: colVal, Agg: AggSum},
	}
	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "gp", Record: rec, Columns: cols,
		Groups: &groups, PaneWidth: 400, State: &st,
	}
	res := frame(in)
	require.NoError(t, res.Err)
	assert.Equal(t, "v2 .2 v1 .0 .1", draw(groups.Layout()), "ordered by host column 2 sums: 77 before 333")
	recording := take()
	assert.True(t, bytes.Contains(recording, []byte("333")), "drawn column 1 emits host column 2's built-in sum 333")
}

// Numeric headers and group aggregates align right on the very first frame,
// including when every group starts folded so no leaf cells render, and
// computed columns sample their Cell callback up front.
func TestRenderGridRightAlignsFromFirstFrameAndWhenCollapsed(t *testing.T) {
	t.Cleanup(egui2test.Install())
	rec := groupRec(t, []int64{1, 2}, []string{"/a", "/b"}, []float64{10, 20})
	defer rec.Release()

	var groups GroupState
	groups.SetLevels([]GroupLevel{{Arrow: colEnt}})
	groups.CollapseAll()

	cols := []Column{
		{Arrow: colEnt},
		{Arrow: colPath},
		{Arrow: colVal, Agg: AggSum},
		{Arrow: colVal, Header: "mid", Align: AlignCenter, Agg: AggMean},
		{Arrow: -1, Header: "calc", Cell: func(row int64) Cell { return Cell{Text: "99", RightAlign: true} }},
	}
	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "ra", Record: rec, Columns: cols,
		Groups: &groups, State: &st,
	}
	res := frame(in)
	require.NoError(t, res.Err)
	assert.Equal(t, []AlignE{AlignRight, AlignLeft, AlignRight, AlignCenter, AlignRight}, st.align)
}

func TestGroupStripeParityDensityAndBandHover(t *testing.T) {
	restoreDensity := styletokens.ActiveDensity()
	t.Cleanup(func() { styletokens.SetActiveDensity(restoreDensity) })

	assert.Equal(t, float32(16), RowHeight(styletokens.DensityTight))
	assert.Equal(t, DefaultRowHeight, RowHeight(styletokens.DensityStandard))
	assert.Equal(t, float32(22), RowHeight(styletokens.DensityRoomy))

	take, reset := egui2test.InstallRecording()
	t.Cleanup(reset)

	// ent 1 has 2 leaves (band at line 0, leaves at 1, 2);
	// ent 2 has 2 leaves (band at line 3 — odd line! — leaves at 4, 5).
	// Under per-group parity, the first leaf under BOTH bands (lines 1 and 4)
	// must be unstriped, and the second leaf (lines 2 and 5) striped.
	longSeg := "/very_long_nested_group_segment_name_that_clips/leaf"
	rec := groupRec(t, []int64{1, 1, 2, 2}, []string{longSeg, longSeg, "/b/x", "/b/y"}, []float64{1, 2, 3, 4})
	defer rec.Release()

	var groups GroupState
	groups.SetLevels([]GroupLevel{{Arrow: colEnt}, {Segments: segments(rec)}})
	lay, err := groups.LayoutFor(rec, nil, rec.NumRows(), nil)
	require.NoError(t, err)
	for i, ln := range lay.Lines {
		if ln.IsGroup() {
			assert.False(t, ln.striped, "group line %d is never striped", i)
		}
	}
	// Find the two leaf pairs under each subgroup and verify [false, true] parity.
	var leafStripes []bool
	for _, ln := range lay.Lines {
		if !ln.IsGroup() {
			leafStripes = append(leafStripes, ln.striped)
		}
	}
	assert.Equal(t, []bool{false, true, false, true}, leafStripes, "first leaf under every band starts unstriped")

	// Narrow column 0 with an aggregate on column 1 clips the nested band label
	// and emits a HoverText carrying the full ancestor path + leaf count.
	cols := []Column{
		{Arrow: colEnt, Width: 60, NoFit: true},
		{Arrow: colVal, Width: 80, NoFit: true, Agg: AggSum},
	}
	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "sh", Record: rec, Columns: cols,
		Groups: &groups, NoRowNumbers: true, State: &st,
	}

	styletokens.SetActiveDensity(styletokens.DensityStandard)
	require.NoError(t, frame(in).Err)
	stdBytes := take()
	assert.True(t, bytes.Contains(stdBytes, []byte("1 / very_long_nested_group_segment_name_that_clips (2)")),
		"clipped nested band carries full key path and count on hover")

	// Switching to Tight density suppresses leaf stripe row blocks (fewer bytes emitted).
	styletokens.SetActiveDensity(styletokens.DensityStandard)
	require.NoError(t, frame(in).Err)
	stdSteady := take()

	styletokens.SetActiveDensity(styletokens.DensityTight)
	require.NoError(t, frame(in).Err)
	tightSteady := take()
	assert.Less(t, len(tightSteady), len(stdSteady), "Tight density omits zebra stripe frames")
}
