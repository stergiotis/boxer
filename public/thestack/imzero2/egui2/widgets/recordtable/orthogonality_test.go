package recordtable

import (
	"context"
	"errors"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

type countingWidthStore struct {
	rows    []statestore.ColumnWidthRow
	listErr error
	lists   int
}

func (inst *countingWidthStore) ListColumnWidths(ctx context.Context, appId app.AppIdT) ([]statestore.ColumnWidthRow, error) {
	inst.lists++
	if inst.listErr != nil {
		return nil, inst.listErr
	}
	return inst.rows, nil
}

func (inst *countingWidthStore) WriteColumnWidth(ctx context.Context, row statestore.ColumnWidthRow) error {
	inst.rows = append(inst.rows, row)
	return nil
}

func (inst *countingWidthStore) DeleteColumnWidth(ctx context.Context, appId app.AppIdT, tier, scope, columnKey string) error {
	return nil
}

func frameCtxWithStore(id app.AppIdT, store colwidth.StoreI) *app.StaticFrameContext {
	mc := app.NewStaticMountContext(id, zerolog.Nop(), nil, nil, nil)
	ctx := app.NewStaticFrameContext(mc)
	if store != nil {
		ctx.SetMountValue(colwidth.StoreKey{}, store)
	}
	return ctx
}

func TestRenderMatchesRenderGrid(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	t.Cleanup(reset)

	rec := sortRec(t, []string{"pear", "apple"}, []bool{false, true}, []int64{20, 10})
	defer rec.Release()

	var s1, s2 SortState
	s1.Clicked(0)
	s2.Clicked(0)
	var st1, st2 State

	r1 := Render(Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "p", Record: rec, Columns: gridColumns(),
		Sort: &s1, Order: s1.Order(rec), Selected: 1, HasSelection: true, State: &st1,
	})
	c.CurrentApplicationState.StateManager.ScriptReset()
	b1 := take()

	r2 := RenderGrid(Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "p", Record: rec, Columns: gridColumns(),
		Sort: &s2, Order: s2.Order(rec), Selected: 1, HasSelection: true, State: &st2,
	})
	c.CurrentApplicationState.StateManager.ScriptReset()
	b2 := take()

	require.NoError(t, r1.Err)
	assert.Equal(t, r2, r1)
	assert.Equal(t, b2, b1)
}

func TestAlignPrecedenceWrapAndCellsCacheInvalidation(t *testing.T) {
	// Direct Cell.resolvedAlign precedence: Align > LeftAlign > RightAlign > fallback > AlignCenter.
	assert.Equal(t, AlignCenter, (&Cell{}).resolvedAlign(AlignAuto))
	assert.Equal(t, AlignRight, (&Cell{}).resolvedAlign(AlignRight))
	assert.Equal(t, AlignRight, (&Cell{RightAlign: true}).resolvedAlign(AlignLeft))
	assert.Equal(t, AlignLeft, (&Cell{LeftAlign: true, RightAlign: true}).resolvedAlign(AlignRight))
	assert.Equal(t, AlignCenter, (&Cell{Align: AlignCenter, LeftAlign: true, RightAlign: true}).resolvedAlign(AlignRight))

	take, reset := egui2test.InstallRecording()
	t.Cleanup(reset)

	rec := sortRec(t, []string{"alpha beta gamma", "delta"}, []bool{true, false}, []int64{100, 200})
	defer rec.Release()

	// Column.Align overrides schema defaults (centring an int64 column, right-aligning
	// a string column, left-aligning a computed column so WrapText probes it).
	cols := []Column{
		{Arrow: 0, Align: AlignRight},
		{Arrow: 1, Align: AlignCenter},
		{Arrow: -1, Header: "note", Align: AlignLeft, Cell: func(row int64) Cell {
			return Cell{Text: "wrapped computed text"}
		}},
	}
	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "al", Record: rec, Columns: cols,
		WrapText: true, State: &st,
	}
	// Frame 1 is the initial fit frame; frame 2 emits wrap probes for AlignLeft cells.
	require.NoError(t, frame(in).Err)
	_ = take()
	require.NoError(t, frame(in).Err)
	_ = take()
	assert.Equal(t, []AlignE{AlignRight, AlignCenter, AlignLeft}, st.align)
	assert.NotEmpty(t, st.wrapProbes, "Column.Align=AlignLeft enables WrapText probing on computed cells")

	// Under CellsKey, flipping Column.Align must invalidate the cells cache and emit new bytes.
	var cachedSt State
	cachedCols := []Column{
		{Arrow: 0},
		{Arrow: 1, Align: AlignRight},
	}
	cachedIn := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "ck", Record: rec, Columns: cachedCols,
		CellsKey: "v1", State: &cachedSt,
	}
	require.NoError(t, frame(cachedIn).Err) // fit frame
	_ = take()
	require.NoError(t, frame(cachedIn).Err) // steady capture
	rightBytes := take()
	hits, misses := cachedSt.cells.hits, cachedSt.cells.misses
	require.NoError(t, frame(cachedIn).Err) // replay hit
	_ = take()
	assert.Equal(t, hits+1, cachedSt.cells.hits)

	cachedCols[1].Align = AlignCenter
	require.NoError(t, frame(cachedIn).Err)
	centerBytes := take()
	assert.Equal(t, misses+1, cachedSt.cells.misses, "changing Column.Align invalidates the cells cache")
	assert.NotEqual(t, rightBytes, centerBytes)

	// Grouped AggCell explicit alignment is preserved rather than overwritten by column alignment.
	gRec := groupRec(t, []int64{1, 1}, []string{"/a", "/b"}, []float64{3, 7})
	defer gRec.Release()
	var groups GroupState
	groups.SetLevels([]GroupLevel{{Arrow: colEnt}})
	gCols := []Column{
		{Arrow: colEnt},
		{Arrow: colPath, AggCell: func(g Group) Cell {
			return Cell{Text: "custom", Align: AlignRight}
		}},
		{Arrow: colVal, Align: AlignCenter, Agg: AggSum},
	}
	var gSt State
	require.NoError(t, frame(Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "ga", Record: gRec, Columns: gCols,
		Groups: &groups, State: &gSt,
	}).Err)
	assert.Equal(t, []AlignE{AlignRight, AlignLeft, AlignCenter}, gSt.align)
}

func TestAcquireWidthsAndStateLatch(t *testing.T) {
	restoreDensity := styletokens.ActiveDensity()
	t.Cleanup(func() { styletokens.SetActiveDensity(restoreDensity) })
	styletokens.SetActiveDensity(styletokens.DensityStandard)

	// Nil context and context without capability both return (nil, nil).
	res, err := AcquireWidths(nil)
	assert.Nil(t, res)
	assert.NoError(t, err)

	res, err = AcquireWidths(frameCtxWithStore("test/app", nil))
	assert.Nil(t, res)
	assert.NoError(t, err)

	// Populated store loads overrides clamped to [DragMinWidth, MaxColumnWidth],
	// while AcquireInstanceWidths ignores column-tier overrides.
	colNarrow := colwidth.Column{Name: "narrow", Type: "utf8"}
	colWide := colwidth.Column{Name: "wide", Type: "utf8"}
	store := &countingWidthStore{
		rows: []statestore.ColumnWidthRow{
			{AppId: "test/app", Tier: statestore.ColWidthTierColumn, ColumnKey: colNarrow.Key(), Points: 5},
			{AppId: "test/app", Tier: statestore.ColWidthTierColumn, ColumnKey: colWide.Key(), Points: 5000},
		},
	}
	ctx := frameCtxWithStore("test/app", store)
	res, err = AcquireWidths(ctx)
	require.NoError(t, err)
	require.NotNil(t, res)
	got := res.Resolve("tbl", []colwidth.Column{colNarrow, colWide}, 0, []float64{120, 120})
	assert.Equal(t, []float64{
		float64(DragMinWidth(styletokens.DensityStandard)),
		float64(MaxColumnWidth),
	}, got)

	instRes, err := AcquireInstanceWidths(ctx)
	require.NoError(t, err)
	require.NotNil(t, instRes)
	assert.Equal(t, []float64{120, 120}, instRes.Resolve("tbl", []colwidth.Column{colNarrow, colWide}, 0, []float64{120, 120}),
		"AcquireInstanceWidths isolates the instance from column-tier overrides")

	// A failing Load still returns a non-nil session resolver alongside the error,
	// and State.AcquireWidths latches so subsequent frames do not hit the store again.
	failStore := &countingWidthStore{listErr: errors.New("db offline")}
	failCtx := frameCtxWithStore("test/app", failStore)
	var st State
	latched, lerr := st.AcquireWidths(failCtx)
	require.Error(t, lerr)
	require.NotNil(t, latched, "session resolver remains usable when initial Load fails")
	assert.Equal(t, 1, failStore.lists)

	latched2, lerr2 := st.AcquireWidths(failCtx)
	assert.NoError(t, lerr2)
	assert.Same(t, latched, latched2)
	assert.Same(t, latched, st.Widths(failCtx))
	assert.Equal(t, 1, failStore.lists, "State latches the first-frame acquisition")
}

func TestSortOrderConvenienceAndDisplayPosExternalSlice(t *testing.T) {
	var nilSort *SortState
	assert.Nil(t, nilSort.Order(nil))

	rec := sortRec(t, []string{"pear", "apple", "fig", "banana"}, []bool{false, false, false, false}, []int64{4, 1, 3, 2})
	defer rec.Release()

	var s SortState
	assert.Nil(t, s.Order(nil))
	assert.Nil(t, s.Order(rec), "inactive sort returns nil")

	s.Clicked(0)
	order := s.Order(rec)
	assert.Equal(t, []int64{1, 3, 2, 0}, order)
	assert.Equal(t, int64(0), s.DisplayPos(order, 1))
	assert.Equal(t, int64(3), s.DisplayPos(order, 0))

	// Passing a filtered permutation distinct from s.order must scan that slice
	// instead of reading s.inv from the full sort.
	filtered := []int64{2, 0}
	assert.Equal(t, int64(0), s.DisplayPos(filtered, 2))
	assert.Equal(t, int64(1), s.DisplayPos(filtered, 0))
	assert.Equal(t, int64(-1), s.DisplayPos(filtered, 1), "filtered-out row reports -1")
}

func buildSeqRecord(t *testing.T, n int) arrow.RecordBatch {
	t.Helper()
	b := array.NewInt64Builder(memory.DefaultAllocator)
	defer b.Release()
	for i := range n {
		b.Append(int64(n - i))
	}
	arr := b.NewArray()
	defer arr.Release()
	schema := arrow.NewSchema([]arrow.Field{{Name: "v", Type: arrow.PrimitiveTypes.Int64}}, nil)
	return array.NewRecordBatch(schema, []arrow.Array{arr}, int64(n))
}

func TestLocalOfInverseCacheMutationAndShrink(t *testing.T) {
	const bigN = 5000
	bigRec := buildSeqRecord(t, bigN)
	defer bigRec.Release()

	// 1. With SortState.Order, localOf uses SortState.inv directly without allocating State.orderInv.
	var sort SortState
	sort.Clicked(0)
	sortedOrder := sort.Order(bigRec)
	var stSort State
	inSort := Input{Record: bigRec, Sort: &sort, Order: sortedOrder, State: &stSort}
	local, ok := inSort.localOf(bigN-1, 0, 50)
	assert.True(t, ok)
	assert.Equal(t, int64(0), local, "smallest value (last row) sorts to position 0")
	assert.Empty(t, stSort.orderInv, "SortState.inv satisfies localOf with zero State allocation")

	// 2. With a custom permutation, State caches orderInv across lookups, handles paging
	// and filtered-out rows, and detects even interior in-place slice mutations.
	custom := make([]int64, bigN-1) // leave row 0 filtered out
	for i := range custom {
		custom[i] = int64(bigN - 1 - i)
	}
	var stCustom State
	inCustom := Input{Record: bigRec, Order: custom, State: &stCustom}

	_, ok = inCustom.localOf(0, 0, int64(len(custom)))
	assert.False(t, ok, "filtered-out row 0 is absent")
	local, ok = inCustom.localOf(10, 4980, 20)
	assert.True(t, ok)
	assert.Equal(t, int64(9), local)
	invBacking := &stCustom.orderInv[0]

	// Stationary lookup reuses the same inverse buffer.
	local, ok = inCustom.localOf(11, 4980, 20)
	assert.True(t, ok)
	assert.Equal(t, int64(8), local)
	assert.Same(t, invBacking, &stCustom.orderInv[0])

	// Swap two interior elements (indices 100 and 101) without changing slice address,
	// length, or [0, mid, last] sample points: spot check catches the stale slot and rebuilds.
	rA, rB := custom[100], custom[101]
	custom[100], custom[101] = rB, rA
	localA, okA := inCustom.localOf(rA, 0, int64(len(custom)))
	localB, okB := inCustom.localOf(rB, 0, int64(len(custom)))
	assert.True(t, okA)
	assert.True(t, okB)
	assert.Equal(t, int64(101), localA)
	assert.Equal(t, int64(100), localB)

	// Nil State fallback still works.
	inNoState := Input{Record: bigRec, Order: custom}
	localNoSt, okNoSt := inNoState.localOf(rA, 100, 10)
	assert.True(t, okNoSt)
	assert.Equal(t, int64(1), localNoSt)

	// Switching from 5,000 rows down to 10 rows shrinks the high-water inverse buffer.
	assert.Greater(t, cap(stCustom.orderInv), 4096)
	smallRec := buildSeqRecord(t, 10)
	defer smallRec.Release()
	smallOrder := []int64{9, 8, 7, 6, 5, 4, 3, 2, 1, 0}
	inSmall := Input{Record: smallRec, Order: smallOrder, State: &stCustom}
	local, ok = inSmall.localOf(9, 0, 10)
	assert.True(t, ok)
	assert.Equal(t, int64(0), local)
	assert.LessOrEqual(t, cap(stCustom.orderInv), 256, "high-water orderInv shrinks on small records")
}

func TestCellsCacheRightSizingAndDropShrink(t *testing.T) {
	var cc cellsCache
	cc.beginCapture(cellsKey{rowLo: 0, rowHi: 4}, 3)
	for id := range uint64(12) {
		cc.note(id + 1)
	}
	cc.endCapture([]byte("small"))
	assert.Len(t, cc.ids, 12)

	// Grow past cellsIdsHighWater (1024), then capture a small window (<= 256) and drop.
	cc.beginCapture(cellsKey{rowLo: 0, rowHi: 200}, 10)
	for id := range uint64(1500) {
		cc.note(id + 1)
	}
	cc.endCapture([]byte("large"))
	assert.Len(t, cc.ids, 1500)

	cc.beginCapture(cellsKey{rowLo: 0, rowHi: 5}, 2)
	assert.Empty(t, cc.ids)
	for id := range uint64(10) {
		cc.note(id + 1)
	}
	cc.endCapture([]byte("small-again"))
	assert.Len(t, cc.ids, 10)

	// Grow past shrink threshold again and verify drop releases the map reference.
	cc.beginCapture(cellsKey{rowLo: 0, rowHi: 100}, 5)
	for id := range uint64(400) {
		cc.note(id + 1)
	}
	cc.drop()
	assert.Nil(t, cc.ids, "drop releases high-water wire-id maps")
}
