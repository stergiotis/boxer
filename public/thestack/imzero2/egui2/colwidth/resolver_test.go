package colwidth

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// The in-memory facts store already implements the three methods StoreI
// needs, so the tests run against the real storage semantics — latest-wins
// per key, tombstones, app scoping — rather than a hand-rolled fake that
// could agree with the resolver and disagree with production.
func newResolver(t *testing.T) (r *Resolver, store *statestore.Memory) {
	t.Helper()
	store = statestore.NewMemory()
	r, err := New(t.Context(), store, Opts{AppId: "play"})
	require.NoError(t, err)
	return
}

var (
	colA = Column{Name: "name", Type: "String"}
	colB = Column{Name: "count", Type: "UInt64"}
)

// t0 is a fixed base time: the resolver takes `now` as a parameter
// precisely so its debounce can be tested without sleeping.
var t0 = time.Date(2026, 7, 31, 12, 0, 0, 0, time.UTC)

// settled drives a table past the reports the crate still owes the last
// re-seed, the way a render loop would: Resolve and Observe once per frame,
// with the crate handing back exactly what it was given. A test that wants
// to exercise a *drag* starts here, because until this returns a differing
// width is the crate finding its feet rather than a person moving anything.
//
// It returns the widths in force, which is what a following Observe should
// differ from.
func settled(t *testing.T, r *Resolver, tag string, cols []Column, defaults []float64) (widths []float64) {
	t.Helper()
	for range reseedSettleFrames {
		widths = r.Resolve(tag, cols, 12, defaults)
		r.Observe(tag, cols, widths, 12, false, t0)
	}
	return
}

func TestNew_Validation(t *testing.T) {
	store := statestore.NewMemory()
	_, err := New(t.Context(), nil, Opts{AppId: "play"})
	require.Error(t, err)
	_, err = New(t.Context(), store, Opts{})
	require.Error(t, err, "an empty AppId would scope overrides to nothing")
	_, err = New(t.Context(), store, Opts{AppId: "play", Debounce: -time.Second})
	require.Error(t, err)
	_, err = New(t.Context(), store, Opts{AppId: "play", MinPoints: 50, MaxPoints: 10})
	require.Error(t, err, "an inverted clamp range would make every width the max")
}

func TestColumnKey_TypeParticipates(t *testing.T) {
	a := Column{Name: "id", Type: "UInt64"}
	b := Column{Name: "id", Type: "String"}
	assert.NotEqual(t, a.Key(), b.Key(), "a type change must invalidate the override")
	assert.Equal(t, a.Key(), Column{Name: "id", Type: "UInt64"}.Key(), "the key must be stable")
}

// Length-prefixing, not delimiter-joining: these two columns would collide
// under any single-separator scheme.
func TestColumnKey_NoBoundaryCollision(t *testing.T) {
	a := Column{Name: "a", Type: "b|c"}
	b := Column{Name: "a|b", Type: "c"}
	assert.NotEqual(t, a.Key(), b.Key())
}

func TestShapeHash_OrderIndependentAndSetLike(t *testing.T) {
	assert.Equal(t, ShapeHash([]Column{colA, colB}), ShapeHash([]Column{colB, colA}),
		"reordering columns is the same logical table")
	assert.Equal(t, ShapeHash([]Column{colA}), ShapeHash([]Column{colA, colA}),
		"the shape is a set, so a repeated key contributes once")
	assert.NotEqual(t, ShapeHash([]Column{colA}), ShapeHash([]Column{colA, colB}))
}

func TestResolve_FallsBackToDefaults(t *testing.T) {
	r, _ := newResolver(t)
	got := r.Resolve("tbl", []Column{colA, colB}, 12, []float64{80, 40})
	assert.Equal(t, []float64{80, 40}, got)
}

// A short defaults slice is not an error: the missing entries resolve to
// 0, which is the call site's signal to let the crate autofit.
func TestResolve_MissingDefaultsAreZero(t *testing.T) {
	r, _ := newResolver(t)
	got := r.Resolve("tbl", []Column{colA, colB}, 12, []float64{80})
	assert.Equal(t, []float64{80, 0}, got)
}

func TestResolve_TierPrecedence(t *testing.T) {
	tests := []struct {
		name  string
		write []statestore.ColumnWidthRow
		want  float64
	}{
		{
			name: "column tier only",
			write: []statestore.ColumnWidthRow{
				{AppId: "play", Tier: statestore.ColWidthTierColumn, ColumnKey: colA.Key(), Points: 30},
			},
			want: 30,
		},
		{
			name: "shape beats column",
			write: []statestore.ColumnWidthRow{
				{AppId: "play", Tier: statestore.ColWidthTierColumn, ColumnKey: colA.Key(), Points: 30},
				{AppId: "play", Tier: statestore.ColWidthTierShape, Scope: ShapeHash([]Column{colA}), ColumnKey: colA.Key(), Points: 60},
			},
			want: 60,
		},
		{
			name: "instance beats both",
			write: []statestore.ColumnWidthRow{
				{AppId: "play", Tier: statestore.ColWidthTierColumn, ColumnKey: colA.Key(), Points: 30},
				{AppId: "play", Tier: statestore.ColWidthTierShape, Scope: ShapeHash([]Column{colA}), ColumnKey: colA.Key(), Points: 60},
				{AppId: "play", Tier: statestore.ColWidthTierInstance, Scope: "tbl", ColumnKey: colA.Key(), Points: 90},
			},
			want: 90,
		},
		{
			name: "an instance override under another tag does not apply",
			write: []statestore.ColumnWidthRow{
				{AppId: "play", Tier: statestore.ColWidthTierInstance, Scope: "other", ColumnKey: colA.Key(), Points: 90},
			},
			want: 11,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, store := newResolver(t)
			for _, row := range tc.write {
				err := store.WriteColumnWidth(t.Context(), row)
				require.NoError(t, err)
			}
			require.NoError(t, r.Load())
			got := r.Resolve("tbl", []Column{colA}, 12, []float64{11})
			assert.Equal(t, tc.want, got[0])
		})
	}
}

// The shape tier is what lets a table inherit widths under a new tag —
// the point of having it at all.
func TestResolve_ShapeTierCrossesTableTags(t *testing.T) {
	r, store := newResolver(t)
	cols := []Column{colA, colB}
	err := store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
		AppId: "play", Tier: statestore.ColWidthTierShape,
		Scope: ShapeHash(cols), ColumnKey: colA.Key(), Points: 77,
	})
	require.NoError(t, err)
	require.NoError(t, r.Load())

	assert.Equal(t, 77.0, r.Resolve("tag-one", cols, 12, nil)[0])
	assert.Equal(t, 77.0, r.Resolve("tag-two", cols, 12, nil)[0])
}

func TestResolve_RescalesOnFontSizeChange(t *testing.T) {
	tests := []struct {
		name       string
		capturedAt float64
		current    float64
		want       float64
	}{
		{name: "same size is untouched", capturedAt: 12, current: 12, want: 100},
		{name: "larger font widens", capturedAt: 12, current: 18, want: 150},
		{name: "smaller font narrows", capturedAt: 12, current: 6, want: 50},
		{name: "no captured reference disables scaling", capturedAt: 0, current: 18, want: 100},
		{name: "no current reference disables scaling", capturedAt: 12, current: 0, want: 100},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, store := newResolver(t)
			err := store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
				AppId: "play", Tier: statestore.ColWidthTierColumn,
				ColumnKey: colA.Key(), Points: 100, FontSize: tc.capturedAt,
			})
			require.NoError(t, err)
			require.NoError(t, r.Load())
			got := r.Resolve("tbl", []Column{colA}, tc.current, nil)
			assert.InDelta(t, tc.want, got[0], 1e-9)
		})
	}
}

func TestResolve_Clamps(t *testing.T) {
	store := statestore.NewMemory()
	r, err := New(t.Context(), store, Opts{AppId: "play", MinPoints: 20, MaxPoints: 200})
	require.NoError(t, err)
	err = store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
		AppId: "play", Tier: statestore.ColWidthTierColumn, ColumnKey: colA.Key(), Points: 100000,
	})
	require.NoError(t, err)
	require.NoError(t, r.Load())
	assert.Equal(t, 200.0, r.Resolve("tbl", []Column{colA}, 12, nil)[0],
		"an absurd stored width must not render a table undraggable")
	assert.Equal(t, 20.0, r.Resolve("tbl2", []Column{colB}, 12, []float64{1})[0])
}

func TestEpoch_BumpsOnlyWhenResolvedWidthsChange(t *testing.T) {
	r, store := newResolver(t)
	cols := []Column{colA}

	e0 := r.Epoch("tbl")
	r.Resolve("tbl", cols, 12, []float64{50})
	e1 := r.Epoch("tbl")
	assert.Greater(t, e1, e0, "the first resolve is a change from nothing")

	r.Resolve("tbl", cols, 12, []float64{50})
	assert.Equal(t, e1, r.Epoch("tbl"), "an unchanged resolve must not bump")

	err := store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
		AppId: "play", Tier: statestore.ColWidthTierColumn, ColumnKey: colA.Key(), Points: 123,
	})
	require.NoError(t, err)
	require.NoError(t, r.Load())
	r.Resolve("tbl", cols, 12, []float64{50})
	assert.Greater(t, r.Epoch("tbl"), e1, "a newly loaded override is a change")
}

// Dropping a column must be seen as a change even when every surviving
// column keeps its width, or a table reusing the tag would compare against
// a stale applied set.
func TestEpoch_BumpsWhenColumnSetShrinks(t *testing.T) {
	r, _ := newResolver(t)
	r.Resolve("tbl", []Column{colA, colB}, 12, []float64{50, 60})
	e := r.Epoch("tbl")
	r.Resolve("tbl", []Column{colA}, 12, []float64{50})
	assert.Greater(t, r.Epoch("tbl"), e)
}

func TestObserve_CapturesDragOnInstanceAndColumnTiers(t *testing.T) {
	r, _ := newResolver(t)
	cols := []Column{colA}
	settled(t, r, "tbl", cols, []float64{50})

	r.Observe("tbl", cols, []float64{140}, 12, false, t0)

	assert.Equal(t, 2, r.PendingCount(), "a drag writes the instance and column tiers")
	// The shape tier is read-only in v1.
	assert.Equal(t, 2, r.Len())
}

// Echo suppression: the crate reporting back exactly what we applied is
// not a user adjustment, and a capture must not itself provoke a re-apply.
func TestObserve_EchoIsNotACapture(t *testing.T) {
	r, _ := newResolver(t)
	cols := []Column{colA}
	applied := r.Resolve("tbl", cols, 12, []float64{50})
	e := r.Epoch("tbl")

	r.Observe("tbl", cols, applied, 12, false, t0)
	assert.Zero(t, r.PendingCount())
	assert.Equal(t, e, r.Epoch("tbl"))
}

func TestObserve_CaptureDoesNotBumpEpoch(t *testing.T) {
	r, _ := newResolver(t)
	cols := []Column{colA}
	settled(t, r, "tbl", cols, []float64{50})
	e := r.Epoch("tbl")

	r.Observe("tbl", cols, []float64{140}, 12, false, t0)
	assert.Equal(t, e, r.Epoch("tbl"),
		"re-applying the width the user just dragged would fight the drag")

	// And the next resolve agrees with the captured value, so no bump
	// follows on the frame after either.
	got := r.Resolve("tbl", cols, 12, []float64{50})
	assert.Equal(t, 140.0, got[0])
	assert.Equal(t, e, r.Epoch("tbl"))
}

// First show is the crate's force-autofit, not the user's choice.
func TestObserve_FirstShowIsNotACapture(t *testing.T) {
	r, _ := newResolver(t)
	cols := []Column{colA}
	r.Resolve("tbl", cols, 12, []float64{50})
	r.Observe("tbl", cols, []float64{140}, 12, true, t0)
	assert.Zero(t, r.PendingCount())
}

// The frame *after* first show is where skipping used to leak: the width
// disowned on the first-show frame was still unlike the default, so the
// next frame read it as a change and captured it. Every column of a table
// nobody had touched then acquired a durable override.
func TestObserve_FirstShowSuppressesTheFollowingFrameToo(t *testing.T) {
	r, _ := newResolver(t)
	cols := []Column{colA}

	// The steady-state loop: the call site resolves and observes every
	// frame, and the crate keeps reporting the width it settled on.
	for frame := range 4 {
		r.Resolve("tbl", cols, 12, []float64{50})
		r.Observe("tbl", cols, []float64{140}, 12, frame == 0, t0)
	}
	assert.Zero(t, r.PendingCount(), "a width the user never touched must not be captured")

	_, err := r.Flush(t0.Add(2 * DefaultDebounce))
	require.NoError(t, err)
	assert.Zero(t, r.Len(), "and nothing must reach the store")
}

// A call site that hands the crate authority for one frame — asking
// egui_table to auto-size — must not have the fit read back as a gesture.
// The fit's result arrives a report *after* the frame that asked for it, so a
// flag describing "this frame" cannot cover it; MarkReseed is how the call
// site says so in a way that survives the lag. Measured on play's per-DB-row
// grid before it existed: a re-fit on first show wrote eight override rows
// for a table nobody had touched.
func TestObserve_MarkReseedAdoptsTheFitAndTheReportAfterIt(t *testing.T) {
	r, _ := newResolver(t)
	cols := []Column{colA}

	// Steady state: the crate has settled on 140 and nothing is pending.
	for frame := range 3 {
		r.Resolve("tbl", cols, 12, []float64{50})
		r.Observe("tbl", cols, []float64{140}, 12, frame == 0, t0)
	}
	require.Zero(t, r.PendingCount())

	// The call site asks the crate to fit this frame.
	r.Resolve("tbl", cols, 12, []float64{50})
	r.MarkReseed("tbl")
	// The report for that frame still describes the pre-fit layout...
	r.Observe("tbl", cols, []float64{140}, 12, false, t0)
	// ...and the fit's own result only lands on the next one.
	r.Observe("tbl", cols, []float64{260}, 12, false, t0)
	assert.Zero(t, r.PendingCount(), "a fit the app asked for is not a user gesture")

	// The window is two reports wide and then closes, so a real drag after it
	// is still captured.
	r.Observe("tbl", cols, []float64{300}, 12, false, t0)
	assert.Equal(t, 2, r.PendingCount(), "instance and column tiers, for a genuine drag")
}

// Adopting the crate's width must not read back as "my resolved widths
// changed". If it did, the epoch would bump every frame and the binding
// would re-seed the crate against its own layout — the per-frame
// re-assertion that makes dragging impossible.
func TestObserve_FirstShowAdoptDoesNotBumpTheEpoch(t *testing.T) {
	r, _ := newResolver(t)
	cols := []Column{colA}
	r.Resolve("tbl", cols, 12, []float64{50})
	r.Observe("tbl", cols, []float64{140}, 12, true, t0)
	e := r.Epoch("tbl")

	for range 3 {
		r.Resolve("tbl", cols, 12, []float64{50})
		r.Observe("tbl", cols, []float64{140}, 12, false, t0)
	}
	assert.Equal(t, e, r.Epoch("tbl"), "the crate's own width is not a resolved-width change")
}

// The suppression is scoped to the crate's opening width, not to the table
// for good: a drag after it still captures.
func TestObserve_DragAfterFirstShowStillCaptures(t *testing.T) {
	r, store := newResolver(t)
	cols := []Column{colA}
	r.Resolve("tbl", cols, 12, []float64{50})
	r.Observe("tbl", cols, []float64{140}, 12, true, t0)
	settled(t, r, "tbl", cols, []float64{50})

	r.Observe("tbl", cols, []float64{220}, 12, false, t0)
	assert.Equal(t, 2, r.PendingCount(), "the instance and column tiers")

	n, err := r.Flush(t0.Add(DefaultDebounce))
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	rows, err := store.ListColumnWidths(t.Context(), "play")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, 220.0, rows[0].Points)
}

// A column the resolver never applied a width for cannot have been
// dragged away from one.
func TestObserve_UnknownColumnIsIgnored(t *testing.T) {
	r, _ := newResolver(t)
	r.Resolve("tbl", []Column{colA}, 12, []float64{50})
	r.Observe("tbl", []Column{colB}, []float64{140}, 12, false, t0)
	assert.Zero(t, r.PendingCount())
}

func TestFlush_DebouncesUntilMotionStops(t *testing.T) {
	r, store := newResolver(t)
	cols := []Column{colA}
	settled(t, r, "tbl", cols, []float64{50})

	r.Observe("tbl", cols, []float64{100}, 12, false, t0)
	n, err := r.Flush(t0.Add(100 * time.Millisecond))
	require.NoError(t, err)
	assert.Zero(t, n, "still moving")

	// The drag continues: the debounce restarts from the newer motion.
	r.Observe("tbl", cols, []float64{140}, 12, false, t0.Add(200*time.Millisecond))
	n, err = r.Flush(t0.Add(500 * time.Millisecond))
	require.NoError(t, err)
	assert.Zero(t, n, "the later motion restarts the debounce")

	n, err = r.Flush(t0.Add(200*time.Millisecond + DefaultDebounce))
	require.NoError(t, err)
	assert.Equal(t, 2, n, "one drag lands as one write per tier, not one per frame")

	rows, err := store.ListColumnWidths(t.Context(), "play")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, row := range rows {
		assert.Equal(t, 140.0, row.Points, "the final width is stored, not an intermediate one")
		assert.Equal(t, 12.0, row.FontSize)
	}

	n, err = r.Flush(t0.Add(time.Hour))
	require.NoError(t, err)
	assert.Zero(t, n, "a flushed entry is not written again")
}

// A failed write must leave the entry pending: losing a width the user set
// because one insert failed is worse than writing a second row later.
func TestFlush_FailureLeavesEntryPending(t *testing.T) {
	store := &failingStore{Memory: statestore.NewMemory(), fail: true}
	r, err := New(t.Context(), store, Opts{AppId: "play"})
	require.NoError(t, err)
	cols := []Column{colA}
	settled(t, r, "tbl", cols, []float64{50})
	r.Observe("tbl", cols, []float64{140}, 12, false, t0)

	_, err = r.Flush(t0.Add(time.Hour))
	require.Error(t, err)
	assert.Equal(t, 2, r.PendingCount(), "the capture must survive to be retried")

	store.fail = false
	n, err := r.Flush(t0.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Zero(t, r.PendingCount())
}

func TestClear_RemovesOverrideAndRestoresDefault(t *testing.T) {
	r, store := newResolver(t)
	cols := []Column{colA}
	r.Resolve("tbl", cols, 12, []float64{50})
	r.Observe("tbl", cols, []float64{140}, 12, false, t0)
	_, err := r.Flush(t0.Add(time.Hour))
	require.NoError(t, err)

	require.NoError(t, r.Clear("tbl", colA))

	rows, err := store.ListColumnWidths(t.Context(), "play")
	require.NoError(t, err)
	assert.Empty(t, rows, "clearing must tombstone the stored rows, not just forget them")
	assert.Equal(t, 50.0, r.Resolve("tbl", cols, 12, []float64{50})[0])
}

// Clearing while a drag is still pending must not have the debounce write
// the value back a moment later.
func TestClear_DropsPendingCapture(t *testing.T) {
	r, store := newResolver(t)
	cols := []Column{colA}
	settled(t, r, "tbl", cols, []float64{50})
	r.Observe("tbl", cols, []float64{140}, 12, false, t0)
	require.Equal(t, 2, r.PendingCount())

	require.NoError(t, r.Clear("tbl", colA))
	assert.Zero(t, r.PendingCount())

	n, err := r.Flush(t0.Add(time.Hour))
	require.NoError(t, err)
	assert.Zero(t, n)
	rows, err := store.ListColumnWidths(t.Context(), "play")
	require.NoError(t, err)
	assert.Empty(t, rows)
}

// A reload racing an unflushed drag must not discard the user's
// adjustment in favour of the older stored value.
func TestLoad_KeepsPendingCaptures(t *testing.T) {
	r, store := newResolver(t)
	err := store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
		AppId: "play", Tier: statestore.ColWidthTierColumn, ColumnKey: colA.Key(), Points: 30,
	})
	require.NoError(t, err)
	require.NoError(t, r.Load())

	cols := []Column{colA}
	settled(t, r, "tbl", cols, nil)
	r.Observe("tbl", cols, []float64{140}, 12, false, t0)

	require.NoError(t, r.Load())
	assert.Equal(t, 2, r.PendingCount())
	assert.Equal(t, 140.0, r.Resolve("tbl", cols, 12, nil)[0])
}

func TestLoad_IgnoresOtherApps(t *testing.T) {
	r, store := newResolver(t)
	err := store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
		AppId: "imztop", Tier: statestore.ColWidthTierColumn, ColumnKey: colA.Key(), Points: 999,
	})
	require.NoError(t, err)
	require.NoError(t, r.Load())
	assert.Equal(t, 50.0, r.Resolve("tbl", []Column{colA}, 12, []float64{50})[0])
}

func TestEvict_BoundsMemoryAndSparesPendingCaptures(t *testing.T) {
	store := statestore.NewMemory()
	r, err := New(t.Context(), store, Opts{AppId: "play", MaxEntries: 4})
	require.NoError(t, err)

	// Six stored overrides, oldest first.
	for i := range 6 {
		werr := store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
			AppId: "play", Tier: statestore.ColWidthTierColumn,
			ColumnKey: Column{Name: string(rune('a' + i)), Type: "String"}.Key(),
			Points:    float64(10 + i),
			Ts:        t0.Add(time.Duration(i) * time.Minute),
		})
		require.NoError(t, werr)
	}
	require.NoError(t, r.Load())
	assert.LessOrEqual(t, r.Len(), 4, "the in-memory set is bounded")

	// A pending capture is never evicted, even past the cap.
	cols := []Column{colB}
	settled(t, r, "tbl", cols, []float64{50})
	r.Observe("tbl", cols, []float64{140}, 12, false, t0)
	require.NoError(t, r.Load())
	assert.Equal(t, 2, r.PendingCount(), "unsaved user adjustments must survive eviction")
}

// failingStore makes WriteColumnWidth fail on demand.
type failingStore struct {
	*statestore.Memory
	fail bool
}

func (inst *failingStore) WriteColumnWidth(ctx context.Context, row statestore.ColumnWidthRow) (err error) {
	if inst.fail {
		err = eh.Errorf("synthetic write failure")
		return
	}
	err = inst.Memory.WriteColumnWidth(context.Background(), row)
	return
}

var _ StoreI = (*failingStore)(nil)
var _ StoreI = (*statestore.Memory)(nil)
var _ StoreI = (statestore.ColumnWidthStoreI)(nil)

func TestClearAll_ResetsEveryColumn(t *testing.T) {
	r, store := newResolver(t)
	cols := []Column{colA, colB}
	settled(t, r, "tbl", cols, []float64{50, 60})
	r.Observe("tbl", cols, []float64{140, 160}, 12, false, t0)
	_, err := r.Flush(t0.Add(time.Hour))
	require.NoError(t, err)
	rows, err := store.ListColumnWidths(t.Context(), "play")
	require.NoError(t, err)
	require.NotEmpty(t, rows)

	require.NoError(t, r.ClearAll("tbl", cols))

	rows, err = store.ListColumnWidths(t.Context(), "play")
	require.NoError(t, err)
	assert.Empty(t, rows)
	assert.Equal(t, []float64{50, 60}, r.Resolve("tbl", cols, 12, []float64{50, 60}))
}

// A partial clear is the worst outcome for this gesture, so a failure on
// one column must not abandon the rest.
func TestClearAll_ContinuesPastAFailure(t *testing.T) {
	store := &failingDeleteStore{Memory: statestore.NewMemory(), failFor: colA.Key()}
	r, err := New(t.Context(), store, Opts{AppId: "play"})
	require.NoError(t, err)
	cols := []Column{colA, colB}
	r.Resolve("tbl", cols, 12, []float64{50, 60})
	r.Observe("tbl", cols, []float64{140, 160}, 12, false, t0)
	_, err = r.Flush(t0.Add(time.Hour))
	require.NoError(t, err)

	err = r.ClearAll("tbl", cols)
	require.Error(t, err, "the failure must be reported")

	rows, lerr := store.ListColumnWidths(t.Context(), "play")
	require.NoError(t, lerr)
	for _, row := range rows {
		assert.Equal(t, colA.Key(), row.ColumnKey,
			"only the column whose delete failed may survive")
	}
}

func TestClearAll_EmptyColumnSetIsNoop(t *testing.T) {
	r, _ := newResolver(t)
	require.NoError(t, r.ClearAll("tbl", nil))
}

// failingDeleteStore fails DeleteColumnWidth for one column key.
type failingDeleteStore struct {
	*statestore.Memory
	failFor string
}

func (inst *failingDeleteStore) DeleteColumnWidth(ctx context.Context, appId app.AppIdT, tier string, scope string, columnKey string) (err error) {
	if columnKey == inst.failFor {
		err = eh.Errorf("synthetic delete failure")
		return
	}
	return inst.Memory.DeleteColumnWidth(context.Background(), appId, tier, scope, columnKey)
}

var _ StoreI = (*failingDeleteStore)(nil)

// The read-back lags a frame, so the report arriving just after a table's
// columns change was produced under the *previous* set. Lined up by
// position against the new one, it hands each column whatever its
// predecessor in that slot was wearing — and the column tier makes that
// stick app-wide, for every later result carrying the same column.
func TestObserve_StaleReportAfterAColumnSetChangeIsNotACapture(t *testing.T) {
	r, store := newResolver(t)
	wide, narrow := Column{Name: "text", Type: "String"}, Column{Name: "n", Type: "UInt64"}

	// A settled two-column table: 300pt of text beside a 40pt count.
	before := []Column{wide, narrow}
	settled(t, r, "tbl", before, []float64{300, 40})

	// The query changes and the columns swap places. This frame's report is
	// still the previous frame's, so fetched[0] is the wide column's 300 and
	// fetched[1] the narrow one's 40 — now against the opposite columns.
	after := []Column{narrow, wide}
	r.Resolve("tbl", after, 12, []float64{40, 300})
	r.Observe("tbl", after, []float64{300, 40}, 12, false, t0)

	assert.Zero(t, r.PendingCount(), "a stale report is not somebody dragging")
	n, err := r.Flush(t0.Add(2 * DefaultDebounce))
	require.NoError(t, err)
	assert.Zero(t, n)
	rows, err := store.ListColumnWidths(t.Context(), "play")
	require.NoError(t, err)
	assert.Empty(t, rows, "and nothing may reach the store")
}

// The wire is positional throughout — the EtColumn sequence, the seed and
// the read-back all go by slot — so a reorder changes what every slot means
// and the crate has to be re-seeded even though the set and the widths are
// identical.
func TestResolve_ReorderBumpsTheEpoch(t *testing.T) {
	r, _ := newResolver(t)
	r.Resolve("tbl", []Column{colA, colB}, 12, []float64{50, 50})
	e := r.Epoch("tbl")

	r.Resolve("tbl", []Column{colB, colA}, 12, []float64{50, 50})
	assert.Greater(t, r.Epoch("tbl"), e, "the same widths in another order are not the same table")
}

// A report of a different length cannot describe these columns, whatever
// produced it — another column set, or a payload the state manager
// truncated. Matching the overlap up anyway is the same mis-attribution by
// another route.
func TestObserve_ReportOfAnotherLengthIsDropped(t *testing.T) {
	r, _ := newResolver(t)
	cols := []Column{colA, colB}
	settled(t, r, "tbl", cols, []float64{50, 60})

	r.Observe("tbl", cols, []float64{140}, 12, false, t0)
	assert.Zero(t, r.PendingCount(), "a short report is evidence of a mismatch, not a drag")

	r.Observe("tbl", cols, []float64{140, 160, 180}, 12, false, t0)
	assert.Zero(t, r.PendingCount(), "nor is a long one")
}

// A dropped report must not spend the table's settle window: the report
// being waited for has not arrived yet. If it did, the stale one that
// follows would be read as a drag.
func TestObserve_DroppedReportDoesNotSpendTheSettleWindow(t *testing.T) {
	r, _ := newResolver(t)
	one, two := []Column{colA}, []Column{colA, colB}
	settled(t, r, "tbl", one, []float64{50})

	// The column set grows. The crate is still reporting one width for a
	// frame, then reports two — the first of which is the pre-seed frame.
	r.Resolve("tbl", two, 12, []float64{50, 60})
	r.Observe("tbl", two, []float64{999}, 12, false, t0)
	r.Resolve("tbl", two, 12, []float64{50, 60})
	r.Observe("tbl", two, []float64{140, 160}, 12, false, t0)
	r.Resolve("tbl", two, 12, []float64{50, 60})
	r.Observe("tbl", two, []float64{140, 160}, 12, false, t0)

	assert.Zero(t, r.PendingCount(), "none of that is a user gesture")
}

// Under InstanceOnly a drag stays in its table: another table showing the
// same column keeps its default, and nothing is written to the column tier.
func TestInstanceOnly_ADragDoesNotReachAnotherTable(t *testing.T) {
	store := statestore.NewMemory()
	r, err := New(t.Context(), store, Opts{AppId: "play", InstanceOnly: true})
	require.NoError(t, err)
	cols := []Column{colA}
	settled(t, r, "one", cols, []float64{50})
	settled(t, r, "two", cols, []float64{50})

	r.Observe("one", cols, []float64{140}, 12, false, t0)
	assert.Equal(t, 1, r.PendingCount(), "only the instance tier is written")
	assert.Equal(t, 140.0, r.Resolve("one", cols, 12, []float64{50})[0])
	assert.Equal(t, 50.0, r.Resolve("two", cols, 12, []float64{50})[0])

	require.NoError(t, store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{AppId: "play", Tier: statestore.ColWidthTierColumn, ColumnKey: colA.Key(), Points: 99}))
	require.NoError(t, r.Load())
	assert.Equal(t, 50.0, r.Resolve("two", cols, 12, []float64{50})[0], "a stored column-tier row is not read")
}

func TestNew_RejectsNaNInfAndNegativeBounds(t *testing.T) {
	store := statestore.NewMemory()
	for _, tc := range []Opts{
		{AppId: "play", MinPoints: math.NaN()},
		{AppId: "play", MaxPoints: math.NaN()},
		{AppId: "play", MinPoints: math.Inf(1)},
		{AppId: "play", MaxPoints: math.Inf(1)},
		{AppId: "play", MinPoints: -1},
		{AppId: "play", MaxPoints: -1},
	} {
		_, err := New(t.Context(), store, tc)
		require.Error(t, err, "opts %+v must be rejected", tc)
	}
}

func TestResolve_PreservesAutofitZeroWithMinPoints(t *testing.T) {
	store := statestore.NewMemory()
	r, err := New(t.Context(), store, Opts{AppId: "play", MinPoints: 24, MaxPoints: 200})
	require.NoError(t, err)
	got := r.Resolve("tbl", []Column{colA, colB}, 12, []float64{0, 10})
	assert.Equal(t, []float64{0, 24}, got, "0 autofit sentinel must survive MinPoints clamping")
}

func TestResolve_DuplicateColumnsDoNotBumpEpochForever(t *testing.T) {
	r, _ := newResolver(t)
	dupCols := []Column{colA, colA}
	got1 := r.Resolve("tbl", dupCols, 12, []float64{50, 90})
	assert.Equal(t, []float64{50, 90}, got1)
	e1 := r.Epoch("tbl")

	got2 := r.Resolve("tbl", dupCols, 12, []float64{50, 90})
	assert.Equal(t, []float64{50, 90}, got2)
	assert.Equal(t, e1, r.Epoch("tbl"), "duplicate column names must not continuously bump epoch")
}

func TestClear_EvictsShapeTierAndIsAtomicOnStoreError(t *testing.T) {
	mem := statestore.NewMemory()
	fstore := &failingDeleteStore{Memory: mem, failFor: colA.Key()}
	r, err := New(t.Context(), fstore, Opts{AppId: "play"})
	require.NoError(t, err)

	cols := []Column{colA, colB}
	require.NoError(t, mem.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
		AppId: "play", Tier: statestore.ColWidthTierShape, Scope: ShapeHash(cols), ColumnKey: colA.Key(), Points: 120,
	}))
	require.NoError(t, mem.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
		AppId: "play", Tier: statestore.ColWidthTierShape, Scope: ShapeHash(cols), ColumnKey: colB.Key(), Points: 80,
	}))
	require.NoError(t, r.Load())

	// Store failure must leave in-memory entry intact.
	require.Error(t, r.Clear("tbl", colA))
	assert.Equal(t, 120.0, r.Resolve("tbl", cols, 12, []float64{40, 40})[0])

	// Succeeding delete must evict the shape tier too.
	require.NoError(t, r.Clear("tbl", colB))
	assert.Equal(t, 40.0, r.Resolve("tbl", cols, 12, []float64{40, 40})[1])
}

func TestDeleteTableAndTablesLRUCap(t *testing.T) {
	store := statestore.NewMemory()
	r, err := New(t.Context(), store, Opts{AppId: "play", MaxEntries: 64})
	require.NoError(t, err)

	for i := range 80 {
		tag := fmt.Sprintf("tbl-%03d", i)
		r.Resolve(tag, []Column{colA}, 12, []float64{50})
	}
	assert.LessOrEqual(t, len(r.tables), 64, "Resolver.tables must stay bounded by LRU cap")

	assert.Contains(t, r.tables, "tbl-079", "the table asked for last must be tracked")
	assert.NotContains(t, r.tables, "tbl-000", "the one used longest ago goes")

	before := r.Epoch("tbl-079")
	r.DeleteTable("tbl-079")
	_, exists := r.tables["tbl-079"]
	assert.False(t, exists, "DeleteTable must remove the table entry")

	// The client holds the last epoch it applied, so a table that comes back
	// with other widths must not show the same one.
	r.Resolve("tbl-079", []Column{colA}, 12, []float64{99})
	assert.Greater(t, r.Epoch("tbl-079"), before)
}

func TestLookup_SideEffectFreePrecedenceAndClamp(t *testing.T) {
	store := statestore.NewMemory()
	r, err := New(t.Context(), store, Opts{AppId: "play", MinPoints: 30, MaxPoints: 300})
	require.NoError(t, err)
	cols := []Column{colA, colB, {Name: "c", Type: "String"}}

	ws, has := r.Lookup("tbl", cols, 12)
	assert.Equal(t, []float64{0, 0, 0}, ws)
	assert.Equal(t, []bool{false, false, false}, has)
	assert.NotContains(t, r.tables, "tbl", "Lookup must not allocate per-table baseline state")
	assert.Zero(t, r.Epoch("tbl"))

	require.NoError(t, store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
		AppId: "play", Tier: statestore.ColWidthTierColumn, ColumnKey: colA.Key(), Points: 500, FontSize: 12,
	}))
	require.NoError(t, store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
		AppId: "play", Tier: statestore.ColWidthTierShape, Scope: ShapeHash(cols), ColumnKey: colB.Key(), Points: 100, FontSize: 10,
	}))
	require.NoError(t, r.Load())

	ws, has = r.Lookup("tbl", cols, 15)
	assert.Equal(t, []bool{true, true, false}, has)
	assert.Equal(t, 300.0, ws[0], "clamped to MaxPoints")
	assert.InDelta(t, 150.0, ws[1], 1e-9, "rescaled from FontSize 10 to 15")
	assert.Zero(t, ws[2])
	assert.Zero(t, r.Epoch("tbl"), "Lookup must not bump the table epoch")

	var nilResolver *Resolver
	nws, nhas := nilResolver.Lookup("tbl", cols, 12)
	assert.Equal(t, []float64{0, 0, 0}, nws)
	assert.Equal(t, []bool{false, false, false}, nhas)
}
