package recordtable

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

func TestRowActivationDoubleClickAndEnter(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager

	rec := groupRec(t, []int64{1, 1, 2}, []string{"/a", "/b", "/c"}, []float64{10, 20, 30})
	defer rec.Release()

	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "act", Record: rec,
		Columns: aggCols(AggNone), State: &st,
	}
	res := frame(in)
	require.NoError(t, res.Err)
	assert.Equal(t, int64(-1), res.Activated)

	// Double-click on row 2 col 1 selects and activates row 2.
	sm.ScriptResponse(CellHandle(in.Ids, in.ScopeKey, 2, 1), c.DoubleClickedResponseFlags)
	res = frame(in)
	assert.Equal(t, int64(2), res.Clicked)
	assert.Equal(t, int64(2), res.Activated)

	// Enter activates the selected visible leaf without synthesising a new click.
	in.Selected, in.HasSelection = 1, true
	kh := widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.Enter}})
	res = frame(in)
	assert.Equal(t, int64(-1), res.Clicked)
	assert.Equal(t, int64(1), res.Activated)

	// ArrowDown + Enter in one frame steps to row 2 and activates row 2.
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{
		{Code: keycodes.ArrowDown},
		{Code: keycodes.Enter},
	})
	res = frame(in)
	assert.Equal(t, int64(2), res.Clicked)
	assert.Equal(t, int64(2), res.Activated)

	// When the selected row is hidden inside a collapsed group, Enter does not activate it.
	var groups GroupState
	groups.SetLevels([]GroupLevel{{Arrow: colEnt}})
	groups.CollapseAll()
	in.Groups = &groups
	require.NoError(t, frame(in).Err)
	kh = widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.Enter}})
	res = frame(in)
	assert.Equal(t, int64(-1), res.Activated, "folded-away selection cannot be activated via Enter")
}

func TestFormatTSVAndClipboardCopy(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	t.Cleanup(reset)
	sm := c.CurrentApplicationState.StateManager

	rec := StringRecord(
		[]string{"name", "note", "hidden"},
		[][]string{
			{"alpha\t1", "line1\r\nline2", "x"},
			{"beta", "plain\nwrap\rhere", "y"},
			{"gamma", "ok", "z"},
		},
	)
	defer rec.Release()

	cols := []Column{
		{Arrow: 0},
		{Arrow: 1},
		{Arrow: 2, From: 800},
		{Arrow: -1, Header: "tag", Cell: func(row int64) Cell {
			return Cell{Text: "r" + strconv.FormatInt(row, 10)}
		}},
	}

	// Direct FormatTSV respects caller row slice, PaneWidth filtering, computed
	// columns, and whitespace sanitisation.
	tsv := FormatTSV(Input{Record: rec, Columns: cols, PaneWidth: 500}, []int64{2, 0, 99})
	assert.Equal(t, "gamma\tok\tr2\nalpha 1\tline1 line2\tr0", tsv)
	assert.Equal(t, "", FormatTSV(Input{Columns: cols}, []int64{0}))
	assert.Equal(t, "", FormatTSV(Input{Record: rec, Columns: cols}, nil))

	// Focused Command+C copies selected rows in current display order and reports Result.Copied.
	var sel SelectionState
	sel.Multi = true
	sel.SelectOnly(0)
	sel.Toggle(2)

	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "cp", Record: rec, Columns: cols,
		PaneWidth: 500, Order: []int64{2, 1, 0}, Selection: &sel, State: &st,
	}
	require.NoError(t, frame(in).Err)
	_ = take()

	kh := widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.KeyC, Mods: uint8(keycodes.ModCommand)}})
	res := frame(in)
	_ = take()
	assert.Equal(t, 2, res.Copied)
	assert.Equal(t, "gamma\tok\tr2\nalpha 1\tline1 line2\tr0", res.CopyRequest)

	// NoCopy suppresses Command+C capture and CopyRequest.
	in.NoCopy = true
	require.NoError(t, frame(in).Err)
	_ = take()
	kh = widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.KeyC, Mods: uint8(keycodes.ModCommand)}})
	res = frame(in)
	_ = take()
	assert.Equal(t, 0, res.Copied)
	assert.Empty(t, res.CopyRequest)
}

func TestStickyColumnsNoHeaderAndNoResize(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	t.Cleanup(reset)

	rec := groupRec(t, []int64{1, 2}, []string{"/a", "/b"}, []float64{1.5, 2.5})
	defer rec.Release()

	// 1. NoHeader omits header blocks while still resolving upfront column alignments.
	var st State
	cols := []Column{
		{Arrow: colEnt, NoResize: true, Width: 70},
		{Arrow: colPath},
		{Arrow: colVal},
	}
	widths, err := colwidth.New(t.Context(), &mapStore{}, colwidth.Opts{
		AppId: "org.test.caps", MinPoints: float64(DragMinWidth(0)), MaxPoints: float64(MaxColumnWidth),
	})
	require.NoError(t, err)

	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "sh", Record: rec, Columns: cols,
		Widths: widths, NoHeader: true, StickyColumns: 1, CellsKey: "k1", State: &st,
	}
	require.NoError(t, frame(in).Err)
	rawNoHdr := take()
	assert.Equal(t, []AlignE{AlignRight, AlignLeft, AlignRight}, st.align, "alignments resolve even with NoHeader")
	assert.False(t, st.fits[0], "NoResize column sits out auto-fit")
	assert.True(t, st.fits[1], "resizable column auto-fits on first frame")
	assert.NotContains(t, string(rawNoHdr), "Reset column width", "NoHeader emits no header menus")

	// Steady frame + CellsKey hit, then changing StickyColumns invalidates CellsKey and changes EndETable payload.
	require.NoError(t, frame(in).Err)
	steadySticky1 := take()
	hits, misses := st.cells.hits, st.cells.misses
	require.NoError(t, frame(in).Err)
	_ = take()
	assert.Equal(t, hits+1, st.cells.hits)

	in.StickyColumns = 2
	require.NoError(t, frame(in).Err)
	steadySticky2 := take()
	assert.Equal(t, misses+1, st.cells.misses, "changing StickyColumns invalidates CellsKey")
	et1, err := egui2test.FindOpcode(steadySticky1, c.FuncProcIdEndETable)
	require.NoError(t, err)
	et2, err := egui2test.FindOpcode(steadySticky2, c.FuncProcIdEndETable)
	require.NoError(t, err)
	assert.NotEqual(t, et1[0].Payload(steadySticky1), et2[0].Payload(steadySticky2))

	// Grouped grids clamp numStickyCols back to lead regardless of StickyColumns.
	var groups GroupState
	groups.SetLevels([]GroupLevel{{Arrow: colEnt}})
	var gStA, gStB State
	require.NoError(t, frame(Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "gs", Record: rec, Columns: cols,
		Groups: &groups, StickyColumns: 0, State: &gStA,
	}).Err)
	rawGroup0 := take()
	require.NoError(t, frame(Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "gs", Record: rec, Columns: cols,
		Groups: &groups, StickyColumns: 2, State: &gStB,
	}).Err)
	rawGroup2 := take()
	assert.Equal(t, rawGroup0, rawGroup2, "grouped grids keep numStickyCols at lead")

	// With headers enabled and one NoResize column among 3 data columns,
	// "Reset column width" is emitted only for the 2 resizable columns while
	// "Reset all column widths" is emitted for all 3.
	in.NoHeader = false
	in.CellsKey = nil
	require.NoError(t, frame(in).Err)
	rawWithHdr := take()
	assert.Equal(t, 2, strings.Count(string(rawWithHdr), "Reset column width"))
	assert.Equal(t, 3, strings.Count(string(rawWithHdr), "Reset all column widths"))
}

func TestKeyboardGroupDisclosure(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager

	// 2-level hierarchy: ent 1 -> dir "x" -> leaf "a" (row 0), ent 2 -> dir "y" -> leaf "b" (row 1).
	rec := groupRec(t, []int64{1, 2}, []string{"x/a", "y/b"}, []float64{10, 20})
	defer rec.Release()

	var groups GroupState
	groups.SetLevels([]GroupLevel{
		{Arrow: colEnt},
		{Segments: func(row int64) []Key {
			parts := strings.Split(rec.Column(colPath).(*array.String).Value(int(row)), "/")
			out := make([]Key, len(parts))
			for i, p := range parts {
				out[i] = Key{Value: p}
			}
			return out
		}},
	})

	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "gd", Record: rec,
		Columns: aggCols(AggNone), Groups: &groups,
		Selected: 0, HasSelection: true, State: &st,
	}
	require.NoError(t, frame(in).Err)
	assert.GreaterOrEqual(t, groups.Layout().PosOf(0), int64(0))
	kh := widgethandle.Make(st.keyFrame)

	// 1st ArrowLeft folds inner group "x".
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowLeft}})
	res := frame(in)
	require.Greater(t, res.GroupToggled, int32(0))
	groups.Apply(res)
	require.NoError(t, frame(in).Err)
	assert.Equal(t, int64(-1), groups.Layout().PosOf(0), "row 0 hidden after folding inner group")

	// 2nd ArrowLeft climbs and folds outer group "1".
	kh = widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowLeft}})
	res = frame(in)
	require.Greater(t, res.GroupToggled, int32(0))
	groups.Apply(res)
	require.NoError(t, frame(in).Err)

	// 3rd ArrowLeft at closed top-level group is a no-op.
	kh = widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowLeft}})
	res = frame(in)
	assert.Equal(t, int32(-1), res.GroupToggled)

	// 1st ArrowRight unfolds outer group "1"; row 0 is still hidden under closed inner group "x".
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowRight}})
	res = frame(in)
	require.Greater(t, res.GroupToggled, int32(0))
	groups.Apply(res)
	require.NoError(t, frame(in).Err)
	assert.Equal(t, int64(-1), groups.Layout().PosOf(0))

	// 2nd ArrowRight unfolds inner group "x", revealing row 0 again.
	kh = widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowRight}})
	res = frame(in)
	require.Greater(t, res.GroupToggled, int32(0))
	groups.Apply(res)
	require.NoError(t, frame(in).Err)
	assert.GreaterOrEqual(t, groups.Layout().PosOf(0), int64(0))

	// 3rd ArrowRight when row 0 is already visible is a no-op.
	kh = widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowRight}})
	assert.Equal(t, int32(-1), frame(in).GroupToggled)

	// KeyIsRow group selection folds and unfolds via SelectedKeyRow when no leaf is selected.
	var keyGroups GroupState
	keyGroups.SetLevels([]GroupLevel{{Arrow: colEnt, KeyIsRow: true}})
	inKey := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "gdk", Record: rec,
		Columns: aggCols(AggNone), Groups: &keyGroups,
		SelectedKeyRow: 1, HasSelectedKeyRow: true, State: &st,
	}
	require.NoError(t, frame(inKey).Err)
	kh = widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowLeft}})
	res = frame(inKey)
	require.Greater(t, res.GroupToggled, int32(0))
	keyGroups.Apply(res)
	require.NoError(t, frame(inKey).Err)

	kh = widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowRight}})
	res = frame(inKey)
	assert.Greater(t, res.GroupToggled, int32(0))
}

func TestSummaryFooterFlatAndGrouped(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	t.Cleanup(reset)

	rec := groupRec(t, []int64{1, 1, 2}, []string{"/a", "/b", "/c"}, []float64{10, 20, 30})
	defer rec.Release()

	var gotFooterAgg AggValue
	var gotFooterCount int64
	cols := []Column{
		{Arrow: colPath},
		{Arrow: colEnt, Agg: AggCount},
		{Arrow: colVal, FooterCell: func(v AggValue, count int64) Cell {
			gotFooterAgg = v
			gotFooterCount = count
			return Cell{Text: "sum=" + FormatAgg(AggSum, v)}
		}},
	}

	// 1. Flat footer with FooterLabel, built-in AggCount, custom FooterCell, and CellsKey replay.
	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "ft", Record: rec, Columns: cols,
		ShowFooter: true, FooterLabel: "Grand Total", CellsKey: "f1", State: &st,
	}
	require.NoError(t, frame(in).Err) // fit frame
	_ = take()
	valsPtr := &st.footerVals[0]

	require.NoError(t, frame(in).Err) // steady capture
	liveRaw := take()
	assert.Equal(t, int64(3), gotFooterCount)
	assert.Equal(t, float64(60), gotFooterAgg.Sum)
	assert.Same(t, valsPtr, &st.footerVals[0], "flat footer accumulators stay cached across frames")
	assert.Contains(t, string(liveRaw), "Grand Total")
	assert.Contains(t, string(liveRaw), "sum=60")

	// Next frame hits CellsKey replay (SendWithRawCells) and STILL splices the footer blocks!
	hits := st.cells.hits
	require.NoError(t, frame(in).Err)
	replayRaw := take()
	assert.Equal(t, hits+1, st.cells.hits)
	assert.Contains(t, string(replayRaw), "Grand Total")
	assert.Contains(t, string(replayRaw), "sum=60")

	// 2. Grouped footer reuses Layout.Total even when Column.Agg == AggNone on a FooterCell column.
	gotFooterAgg = AggValue{}
	gotFooterCount = 0
	var groups GroupState
	groups.SetLevels([]GroupLevel{{Arrow: colEnt}})
	var gSt State
	require.NoError(t, frame(Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "gft", Record: rec, Columns: cols,
		Groups: &groups, ShowFooter: true, FooterLabel: "All Groups", State: &gSt,
	}).Err)
	groupedRaw := take()
	assert.Equal(t, int64(3), gotFooterCount)
	assert.Equal(t, float64(60), gotFooterAgg.Sum)
	assert.Contains(t, string(groupedRaw), "All Groups")
	assert.Contains(t, string(groupedRaw), "sum=60")
}

func TestSelectionStateMultiAndRowKey(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager

	// Nil receiver safety.
	var nilSel *SelectionState
	assert.Equal(t, 0, nilSel.Count())
	assert.Equal(t, uint64(0), nilSel.Gen())
	assert.False(t, nilSel.Has(0))
	assert.Nil(t, nilSel.Rows())
	_, ok := nilSel.Primary()
	assert.False(t, ok)
	_, ok = nilSel.Anchor()
	assert.False(t, ok)

	// Sorted record: names ["delta", "alpha", "charlie", "bravo"] -> sorted display order [1, 3, 2, 0].
	rec := sortRec(
		t,
		[]string{"delta", "alpha", "charlie", "bravo"},
		[]bool{false, false, false, false},
		[]int64{40, 10, 30, 20},
	)
	defer rec.Release()

	var sort SortState
	sort.Clicked(0)
	var sel SelectionState
	sel.Multi = true
	var st State

	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "ms", Record: rec, Columns: gridColumns()[:2],
		Sort: &sort, Order: sort.Order(rec), Selection: &sel,
		RowKey: RowKeyColumn(rec, 0), CellsKey: "s1", State: &st,
	}
	require.NoError(t, frame(in).Err) // fit
	require.NoError(t, frame(in).Err) // steady

	// 1. Plain click on "bravo" (record row 3, display pos 1) via CellHandleForKey.
	sm.ScriptResponse(CellHandleForKey(in.Ids, in.ScopeKey, "bravo", 1), c.PrimaryClickedResponseFlags)
	res := frame(in)
	assert.Equal(t, int64(3), res.Clicked)
	sel.Apply(res)
	assert.Equal(t, []int64{3}, sel.Rows())

	// 2. Shift+Click on "delta" (record row 0, display pos 3) selects display positions 1..3 -> rows {0, 2, 3}.
	sm.ScriptModifiers(c.ModifiersValue{Shift: true})
	sm.ScriptResponse(CellHandleForKey(in.Ids, in.ScopeKey, "delta", 1), c.PrimaryClickedResponseFlags)
	res = frame(in)
	sel.Apply(res)
	assert.Equal(t, []int64{0, 2, 3}, sel.Rows(), "Shift+Click spans sorted display order between bravo and delta")
	anch, hasAnch := sel.Anchor()
	assert.True(t, hasAnch)
	assert.Equal(t, int64(3), anch, "anchor stays on bravo")

	// 3. Command+Click on "charlie" (record row 2) toggles it off, leaving {0, 3}.
	sm.ScriptModifiers(c.ModifiersValue{Command: true})
	sm.ScriptResponse(CellHandleForKey(in.Ids, in.ScopeKey, "charlie", 1), c.PrimaryClickedResponseFlags)
	res = frame(in)
	sel.Apply(res)
	assert.Equal(t, []int64{0, 3}, sel.Rows())

	// 4. Plain click on "alpha" (row 1, display pos 0), then Shift+ArrowDown twice -> display pos 0..2 -> {1, 2, 3}.
	sm.ScriptResponse(CellHandleForKey(in.Ids, in.ScopeKey, "alpha", 1), c.PrimaryClickedResponseFlags)
	res = frame(in)
	sel.Apply(res)
	assert.Equal(t, []int64{1}, sel.Rows())

	kh := widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{
		{Code: keycodes.ArrowDown, Mods: uint8(keycodes.ModShift)},
		{Code: keycodes.ArrowDown, Mods: uint8(keycodes.ModShift)},
	})
	res = frame(in)
	sel.Apply(res)
	assert.Equal(t, []int64{1, 2, 3}, sel.Rows())

	// Shift+ArrowUp shrinks the range back to display pos 0..1 -> {1, 3}.
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{
		{Code: keycodes.ArrowUp, Mods: uint8(keycodes.ModShift)},
	})
	res = frame(in)
	sel.Apply(res)
	assert.Equal(t, []int64{1, 3}, sel.Rows())

	// 5. Replace RecordBatch: insert "aaa" at row 0, remove "alpha", so "bravo" moves from row 3 -> row 2.
	rec2 := sortRec(
		t,
		[]string{"aaa", "delta", "bravo", "charlie"},
		[]bool{false, false, false, false},
		[]int64{5, 40, 20, 30},
	)
	defer rec2.Release()
	in.Record = rec2
	in.Order = sort.Order(rec2)
	in.RowKey = RowKeyColumn(rec2, 0)
	in.CellsKey = "s2"
	require.NoError(t, frame(in).Err)
	assert.Equal(t, []int64{2}, sel.Rows(), "alpha was pruned and bravo rebound from row 3 to row 2")
	prim, hasPrim := sel.Primary()
	assert.True(t, hasPrim)
	assert.Equal(t, int64(2), prim)

	// 6. Command+A selects all leaves in the active view.
	kh = widgethandle.Make(st.keyFrame)
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.KeyA, Mods: uint8(keycodes.ModCommand)}})
	res = frame(in)
	sel.Apply(res)
	assert.Equal(t, []int64{0, 1, 2, 3}, sel.Rows())
}

func TestRowKeyColumnNullSafety(t *testing.T) {
	b := array.NewStringBuilder(memory.DefaultAllocator)
	defer b.Release()
	b.AppendNull()
	b.Append("k1")
	b.AppendNull()
	arr := b.NewArray()
	defer arr.Release()
	rec := array.NewRecordBatch(
		arrow.NewSchema([]arrow.Field{{Name: "k", Type: arrow.BinaryTypes.String, Nullable: true}}, nil),
		[]arrow.Array{arr},
		3,
	)
	defer rec.Release()

	assert.Nil(t, RowKeyColumn(nil, 0))
	assert.Nil(t, RowKeyColumn(rec, -1))
	assert.Nil(t, RowKeyColumn(rec, 1))
	rk := RowKeyColumn(rec, 0)
	require.NotNil(t, rk)
	assert.Equal(t, "k1", rk(1))
	assert.NotEqual(t, rk(0), rk(2), "distinct null rows receive distinct sentinel keys")
}

type faceAwareMeasurer struct{}

func (faceAwareMeasurer) Line(text string, f textmetrics.Font, into *textmetrics.Line) bool {
	var x float32
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		adv := f.Size * 0.62
		if f.Face == textmetrics.FaceProportional {
			switch r {
			case 'i', 'l', '.', ':':
				adv = f.Size * 0.28
			default:
				adv = f.Size * 0.52
			}
		}
		into.Clusters = append(into.Clusters, textmetrics.Cluster{Start: i, End: i + n, X: x, Advance: adv})
		x += adv
		i += n
	}
	into.Width = x
	return true
}

func (faceAwareMeasurer) Font(f textmetrics.Font) (textmetrics.FontMetrics, bool) {
	return textmetrics.FontMetrics{Ascent: f.Size * 0.9, Descent: f.Size * 0.3, LineHeight: f.Size * 1.2}, true
}

func TestProportionalTypographyBarAndSparklineCells(t *testing.T) {
	restoreDensity := styletokens.ActiveDensity()
	t.Cleanup(func() { styletokens.SetActiveDensity(restoreDensity) })
	styletokens.SetActiveDensity(styletokens.DensityStandard)

	textmetrics.SetMeasurer(faceAwareMeasurer{})
	t.Cleanup(func() { textmetrics.SetMeasurer(nil) })

	// Narrow glyphs ("i") are narrower in proportional Body than in monospace Body.Mono.
	narrowText := strings.Repeat("i", 20)
	assert.True(t, isCutFace(narrowText, 95, false), "monospace 20 chars exceeds 95 pt")
	assert.False(t, isCutFace(narrowText, 95, true), "proportional 20 'i' glyphs fit inside 95 pt")
	assert.NotEqual(t, elideFace(narrowText, 80, ElideEnd, false), elideFace(narrowText, 80, ElideEnd, true))

	take, reset := egui2test.InstallTracing()
	t.Cleanup(reset)
	sm := c.CurrentApplicationState.StateManager

	rec := sortRec(t, []string{"s0", "s1", "s2"}, []bool{false, false, false}, []int64{10, 50, 90})
	defer rec.Release()

	series := [][]float32{
		{1, 4, 2, 8},
		{float32(math.NaN()), 5, 5}, // flat + NaN resilience (2 valid points -> polyline)
		{3},                         // single-point series -> terminal dot only
	}
	cols := []Column{
		{Arrow: 0, Proportional: true},
		{Arrow: 1, Header: "load", Cell: func(row int64) Cell {
			return Cell{
				Text:   strconv.FormatInt((row+1)*30, 10) + "%",
				Bar:    float32(row+1) * 0.4, // row 2 tests >1.0 clamp
				HasBar: true,
			}
		}},
		{Arrow: -1, Header: "trend", Cell: func(row int64) Cell {
			return Cell{Sparkline: series[row]}
		}},
		{Arrow: -1, Header: "combo", Cell: func(row int64) Cell {
			return Cell{
				Text:      "ok",
				Sparkline: series[row],
				Toned:     true,
				Tone:      color.Hex(styletokens.SuccessDefault.AsHex()),
			}
		}},
	}

	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "vis", Record: rec, Columns: cols,
		NoRowNumbers: true, CellsKey: "v1", State: &st,
	}
	require.NoError(t, frame(in).Err) // fit
	_ = take()
	require.NoError(t, frame(in).Err) // steady capture
	steadySent := take()

	// Verify sparkline drawing opcodes were emitted inside deferred cell blocks:
	// rows 0 & 1 have >=2 valid points (2 columns * 2 rows = 4 polylines + 4 polygons),
	// and all 3 rows * 2 sparkline columns = 6 terminal circles and 6 PaintCanvas calls.
	assert.Equal(t, 4, egui2test.CountSent(steadySent, c.FuncProcIdPaintPolyline))
	assert.Equal(t, 4, egui2test.CountSent(steadySent, c.FuncProcIdPaintPolygonFilled))
	assert.Equal(t, 6, egui2test.CountSent(steadySent, c.FuncProcIdPaintCircleFilled))
	assert.Equal(t, 6, egui2test.CountSent(steadySent, c.FuncProcIdPaintCanvas), "3 sparkline-only cells + 3 sparkline+text cells")

	// 3 rows * (col0 button + col1 button + col2 sparkline + col3 sparkline&button) = 15 wire IDs noted!
	assert.Len(t, st.cells.ids, 15)

	// Clicking or double-clicking a sparkline-only cell via CellHandle works identically to a text cell
	// and breaks through CellsKey replay!
	hits, misses := st.cells.hits, st.cells.misses
	require.NoError(t, frame(in).Err)
	_ = take()
	assert.Equal(t, hits+1, st.cells.hits)

	sparkHandle := CellHandle(in.Ids, in.ScopeKey, 1, 2)
	sm.ScriptResponse(sparkHandle, c.DoubleClickedResponseFlags|c.SecondaryClickedResponseFlags)
	res := frame(in)
	_ = take()
	assert.Equal(t, misses+1, st.cells.misses, "sparkline response forces live rebuild")
	assert.Equal(t, int64(1), res.Clicked)
	assert.Equal(t, int64(1), res.Activated)
	assert.Equal(t, int64(1), res.MenuRow)
	assert.Equal(t, 2, res.MenuColumn)

	// Flipping Column.Proportional invalidates CellsKey.
	misses = st.cells.misses
	cols[0].Proportional = false
	require.NoError(t, frame(in).Err)
	_ = take()
	assert.Equal(t, misses+1, st.cells.misses, "changing Column.Proportional invalidates CellsKey")
}
