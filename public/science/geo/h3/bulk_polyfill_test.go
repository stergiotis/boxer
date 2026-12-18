package h3

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

type polyfillRecord struct {
	Name        string    `json:"name"`
	Res         uint8     `json:"res"`
	Mode        uint8     `json:"mode"`
	VertsLat    []float64 `json:"verts_lat"`
	VertsLng    []float64 `json:"verts_lng"`
	RingOffsets []int32   `json:"ring_offsets"`
	Cells       []uint64  `json:"cells"`
}

func TestPolygonToCells_Golden(t *testing.T) {
	recs := readNDJSON[polyfillRecord](t, "golden_polyfill.ndjson")
	require.NotEmpty(t, recs)

	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	for _, r := range recs {
		cells, err := h.PolygonToCells(ctx, ResolutionE(r.Res), ContainmentModeE(r.Mode),
			r.VertsLat, r.VertsLng, r.RingOffsets, nil)
		require.NoError(t, err, "name=%s res=%d mode=%d", r.Name, r.Res, r.Mode)

		got := append([]uint64(nil), cells...)
		want := append([]uint64(nil), r.Cells...)
		slices.Sort(got)
		slices.Sort(want)
		require.Equal(t, want, got, "name=%s res=%d mode=%d", r.Name, r.Res, r.Mode)
	}
}

func TestPolygonToCells_EmptyRingsRejected(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	_, err = h.PolygonToCells(ctx, ResolutionR5, ContainmentContainsCentroid,
		nil, nil, []int32{0}, nil)
	require.Error(t, err)
}

func TestPolygonToCells_BadMode(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	lats := []float64{0, 0, 1, 1, 0}
	lngs := []float64{0, 1, 1, 0, 0}
	_, err = h.PolygonToCells(ctx, ResolutionR5, ContainmentModeE(99),
		lats, lngs, []int32{0, 5}, nil)
	require.ErrorIs(t, err, ErrBadContainmentMode)
}

func TestPolygonToCells_BadResolution(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	lats := []float64{0, 0, 1, 1, 0}
	lngs := []float64{0, 1, 1, 0, 0}
	_, err = h.PolygonToCells(ctx, ResolutionE(16), ContainmentContainsCentroid,
		lats, lngs, []int32{0, 5}, nil)
	require.ErrorIs(t, err, ErrInvalidResolution)
	require.NotErrorIs(t, err, ErrBadContainmentMode)
}

func TestPolygonToCells_NaNAndInfRejected(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	lats := []float64{0, 0, math.NaN(), 1, 0}
	lngs := []float64{0, 1, 1, 0, 0}
	_, err = h.PolygonToCells(ctx, ResolutionR5, ContainmentContainsCentroid,
		lats, lngs, []int32{0, 5}, nil)
	require.ErrorIs(t, err, ErrBadPolygonGeometry)

	latsInf := []float64{0, 0, 1, 1, 0}
	lngsInf := []float64{0, math.Inf(1), 1, 0, 0}
	_, err = h.PolygonToCells(ctx, ResolutionR5, ContainmentContainsCentroid,
		latsInf, lngsInf, []int32{0, 5}, nil)
	require.ErrorIs(t, err, ErrBadPolygonGeometry)
}

func TestPolygonToCells_Antimeridian(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	// Small 2-degree box straddling the ±180° antimeridian: lng 179° -> -179°.
	lats := []float64{0, 0, 1, 1, 0}
	lngs := []float64{179, -179, -179, 179, 179}
	cells, err := h.PolygonToCells(ctx, ResolutionR5, ContainmentContainsCentroid,
		lats, lngs, []int32{0, 5}, nil)
	require.NoError(t, err)
	require.NotEmpty(t, cells)

	// Every returned cell centroid must lie near the antimeridian (|lng| >= 179°),
	// not across the 358° complement.
	cLats, cLngs, _, err := h.CellsToLatLngs(ctx, cells, nil, nil, nil)
	require.NoError(t, err)
	for i := range cells {
		require.GreaterOrEqual(t, cLats[i], 0.0)
		require.LessOrEqual(t, cLats[i], 1.0)
		require.GreaterOrEqual(t, math.Abs(cLngs[i]), 179.0, "cell %d lng=%g should be near ±180", i, cLngs[i])
	}
}

func TestPolygonToCells_WindingAgnostic(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	ccwLats := []float64{0, 0, 1, 1, 0}
	ccwLngs := []float64{0, 1, 1, 0, 0}
	cwLats := []float64{0, 1, 1, 0, 0}
	cwLngs := []float64{0, 0, 1, 1, 0}

	ccw, err := h.PolygonToCells(ctx, ResolutionR5, ContainmentContainsCentroid, ccwLats, ccwLngs, []int32{0, 5}, nil)
	require.NoError(t, err)
	cw, err := h.PolygonToCells(ctx, ResolutionR5, ContainmentContainsCentroid, cwLats, cwLngs, []int32{0, 5}, nil)
	require.NoError(t, err)
	slices.Sort(ccw)
	slices.Sort(cw)
	require.Equal(t, ccw, cw)
}

func TestPolygonToCells_GrowProtocol(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	lats := []float64{0, 0, 1, 1, 0}
	lngs := []float64{0, 1, 1, 0, 0}
	before := h.growRetries
	undersized := make([]uint64, 0, 1)
	cells, err := h.PolygonToCells(ctx, ResolutionR7, ContainmentCovers,
		lats, lngs, []int32{0, 5}, undersized)
	require.NoError(t, err)
	require.Equal(t, before+1, h.growRetries, "expected GROW_NEED_MORE retry")
	require.NotEmpty(t, cells)
}

func TestPolygonToCells_CentroidsInside(t *testing.T) {
	// Sampled-check the Centroid mode invariant: every returned cell's
	// center is inside the polygon. We use a convex polygon (unit square)
	// so point-in-polygon is a trivial axis-aligned check.
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	lats := []float64{0, 0, 1, 1, 0}
	lngs := []float64{0, 1, 1, 0, 0}
	cells, err := h.PolygonToCells(ctx, ResolutionR6,
		ContainmentContainsCentroid, lats, lngs, []int32{0, 5}, nil)
	require.NoError(t, err)
	require.NotEmpty(t, cells)

	centreLats, centreLngs, _, err := h.CellsToLatLngs(ctx, cells, nil, nil, nil)
	require.NoError(t, err)
	for i := range cells {
		require.GreaterOrEqual(t, centreLats[i], 0.0, "cell %d lat=%g", i, centreLats[i])
		require.LessOrEqual(t, centreLats[i], 1.0, "cell %d lat=%g", i, centreLats[i])
		require.GreaterOrEqual(t, centreLngs[i], 0.0, "cell %d lng=%g", i, centreLngs[i])
		require.LessOrEqual(t, centreLngs[i], 1.0, "cell %d lng=%g", i, centreLngs[i])
	}
}
