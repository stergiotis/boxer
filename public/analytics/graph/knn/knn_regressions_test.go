package knn

import (
	"context"
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/analytics/graph/algo"
	"github.com/stergiotis/boxer/public/analytics/graph/engine"
	"github.com/stretchr/testify/require"
)

func TestKNNValidationAndIsolatedDistanceGraph(t *testing.T) {
	ctx := context.Background()
	e := engine.New(1)

	// Invalid options rejected.
	x := []float32{0, 0, 1, 0, 2, 0}
	ids := []uint64{10, 20, 30}
	_, err := Build(ctx, e, x, 2, ids, Options{K: 1, LocalConnectivity: -1})
	require.Error(t, err)
	_, err = Build(ctx, e, x, 2, ids, Options{K: 1, SetOpMixRatio: -0.1})
	require.Error(t, err)
	_, err = Build(ctx, e, x, 2, ids, Options{K: 1, SetOpMixRatio: 1.5})
	require.Error(t, err)
	_, err = Build(ctx, e, x, 2, ids, Options{K: 1, Metric: MetricE(99)})
	require.Error(t, err)

	// Duplicate IDs rejected before O(n²d) search.
	_, err = Build(ctx, e, x, 2, []uint64{10, 10, 30}, Options{K: 1})
	require.Error(t, err)

	// NaN coordinates rejected.
	xNaN := []float32{0, float32(math.NaN()), 1, 0, 2, 0}
	_, err = Build(ctx, e, xNaN, 2, ids, Options{K: 1})
	require.Error(t, err)

	// Large coordinates do not overflow float32 squared differences.
	xBig := []float32{1e20, 0, 2e20, 0, 3e20, 0}
	rBig, err := Build(ctx, e, xBig, 2, ids, Options{K: 1, Metric: MetricEuclidean})
	require.NoError(t, err)
	for _, d := range rBig.Dists {
		require.False(t, math.IsInf(float64(d), 0), "distance must not overflow")
		require.False(t, math.IsNaN(float64(d)))
	}

	// Cancelled context returns context error.
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	_, err = Build(cancelCtx, e, x, 2, ids, Options{K: 1})
	require.ErrorIs(t, err, context.Canceled)

	// DistanceGraph preserves isolated vertices (e.g. under fuzzy intersection
	// SetOpMixRatio=0 where an asymmetric neighbour loses all edges) and stays
	// aligned with CoreDist for HDBSCAN.
	xIso := []float32{0, 0, 1, 0, 100, 0}
	rIso, err := Build(ctx, e, xIso, 2, ids, Options{K: 1, SetOpMixRatio: 0, HasSetOpMixRatio: true})
	require.NoError(t, err)
	dg, err := rIso.DistanceGraph()
	require.NoError(t, err)
	require.Equal(t, len(ids), dg.NumVertices())
	_, err = algo.HDBSCAN(ctx, dg, rIso.CoreDist, algo.HDBSCANOptions{MinClusterSize: 2})
	require.NoError(t, err)
}
