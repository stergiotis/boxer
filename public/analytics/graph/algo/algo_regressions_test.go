package algo

import (
	"context"
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/analytics/graph/csr"
	"github.com/stergiotis/boxer/public/analytics/graph/engine"
	"github.com/stergiotis/boxer/public/analytics/limit"
	"github.com/stretchr/testify/require"
)

func TestBetweennessValidationOverflowAndCancelScale(t *testing.T) {
	ctx := context.Background()
	e := engine.New(1)

	gSmall, err := csr.Build([]uint64{0, 1}, []uint64{1, 2}, nil, csr.Options{})
	require.NoError(t, err)
	_, err = Betweenness(ctx, e, gSmall, BetweennessOptions{Pivots: -1})
	require.Error(t, err)

	// Deep diamond chain: 1030 levels => 2^1030 > MaxFloat64 shortest paths from 0 to sink.
	// Every internal diamond pair splits flow 50/50, so no NaN may appear.
	const levels = 1030
	var src, dst []uint64
	// Node layout: 0 is start; level l has nodes 3*l+1, 3*l+2 converging to 3*l+3.
	for l := range levels {
		base := uint64(3 * l)
		a, b, c := base+1, base+2, base+3
		src = append(src, base, base, a, b)
		dst = append(dst, a, b, c, c)
	}
	gDag, err := csr.Build(src, dst, nil, csr.Options{Directed: true})
	require.NoError(t, err)
	rDag, err := Betweenness(ctx, e, gDag, BetweennessOptions{
		Direction: engine.DirectionOut,
		Sources:   []int32{0},
	})
	require.NoError(t, err)
	for i, v := range rDag.Score {
		require.False(t, math.IsNaN(v), "vertex %d score is NaN", i)
		require.False(t, math.IsInf(v, 0), "vertex %d score is Inf", i)
	}
	// Each join vertex c = 3*(l+1) lies on 100% of shortest paths from 0 to every downstream node.
	// In particular, join vertex 3 has 3*(levels-1) downstream nodes.
	require.InDelta(t, float64(3*(levels-1)), rDag.Score[3], 1e-6)
	// And each diamond branch node a=1, b=2 carries 50% of paths to the remaining 3*levels-2 nodes (join 3 + downstream).
	require.InDelta(t, 0.5*float64(3*(levels-1)+1), rDag.Score[1], 1e-6)
}

func TestTrianglesParallelCancellation(t *testing.T) {
	g, err := csr.Build([]uint64{0, 1, 2}, []uint64{1, 2, 0}, nil, csr.Options{})
	require.NoError(t, err)
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := Triangles(cctx, engine.New(2), g, TriangleOptions{})
	require.True(t, r.Truncated)
	require.Equal(t, limit.LimitContext, r.By)
}

func TestHDBSCANValidationSingleClusterNoiseAndProbabilities(t *testing.T) {
	ctx := context.Background()

	// Reject negative and NaN edge weights and core distances.
	gNeg, err := csr.Build([]uint64{0}, []uint64{1}, []float32{-1}, csr.Options{})
	require.NoError(t, err)
	_, err = HDBSCAN(ctx, gNeg, nil, HDBSCANOptions{MinClusterSize: 2})
	require.Error(t, err)

	gNaN, err := csr.Build([]uint64{0}, []uint64{1}, []float32{float32(math.NaN())}, csr.Options{})
	require.NoError(t, err)
	_, err = HDBSCAN(ctx, gNaN, nil, HDBSCANOptions{MinClusterSize: 2})
	require.Error(t, err)

	gPos, err := csr.Build([]uint64{0}, []uint64{1}, []float32{1}, csr.Options{})
	require.NoError(t, err)
	_, err = HDBSCAN(ctx, gPos, []float32{-0.5, 0}, HDBSCANOptions{MinClusterSize: 2})
	require.Error(t, err)

	// Subnormal float32 distances must not produce NaN in stability or probabilities
	// (old float32 1/h overflowed to +Inf, yielding +Inf/+Inf = NaN).
	gSub, err := csr.Build([]uint64{0, 1, 2}, []uint64{1, 2, 0}, []float32{1e-42, 1e-42, 1e-42}, csr.Options{})
	require.NoError(t, err)
	rSub, err := HDBSCAN(ctx, gSub, nil, HDBSCANOptions{MinClusterSize: 2, AllowSingleCluster: true})
	require.NoError(t, err)
	require.Equal(t, 1, rSub.NumClusters)
	for _, st := range rSub.Stability {
		require.False(t, math.IsNaN(float64(st)))
	}
	for _, pr := range rSub.Probability {
		require.InDelta(t, 1.0, float64(pr), 1e-6)
	}

	// One connected component (size 4) + 1 isolated noise vertex (size 1):
	// AllowSingleCluster=false must NOT select the sole qualifying root component.
	gNoise, err := csr.Build(
		[]uint64{0, 1, 2},
		[]uint64{1, 2, 3},
		[]float32{1, 1, 1},
		csr.Options{Vertices: []uint64{0, 1, 2, 3, 4}},
	)
	require.NoError(t, err)
	rNoSingle, err := HDBSCAN(ctx, gNoise, nil, HDBSCANOptions{MinClusterSize: 4, AllowSingleCluster: false})
	require.NoError(t, err)
	require.Equal(t, 0, rNoSingle.NumClusters)

	// Cluster-local max_lambda: when a parent cluster beats its dense children,
	// child-cluster points clamp to probability 1.0 and direct points are normalized
	// by the parent's own max lambda (not the children's extreme internal density).
	// Build a parent cluster of 6 points (MinClusterSize=2):
	//   - two dense pairs {0,1} (d=0.001) and {2,3} (d=0.001) joined at d=1.0
	//   - two direct points 4 (d=2.0) and 5 (d=4.0) attached to the parent
	// Wait: make parent win stability by giving direct points or parent birth > child stability:
	//   Two child pairs {0,1} (d=0.5, lam=2) and {2,3} (d=0.5, lam=2) split at d=0.51 (lam≈1.96)
	//   Wait: child stability is 2*(2 - 1.96) = 0.08 each (sum 0.16).
	//   Parent has birth 0, children leave at lam=1.96 (mass 4*1.96 = 7.84), plus direct points 4 (d=1.0, lam=1.0) and 5 (d=2.0, lam=0.5).
	//   Parent stability = 7.84 + 1.0 + 0.5 = 9.34 >> 0.16, so parent wins!
	//   Even if child internal distance is 0.001 (wait, then child stability = 2*(1000-1.96)=1996 > parent).
	//   Instead make 20 direct points at d=1.0 (lam=1.0, mass 20) + 1 child pair {0,1} at d=0.1 (lam=10) & {2,3} at d=0.1 (lam=10) joining at d=0.5 (lam=2):
	//   Child stability: 2*(10-2) = 16 each (sum 32).
	//   Parent stability: 4*2 + 40*1.0 = 48 > 32 => parent wins!
	//   Parent's max_lambda is max(direct=1.0, childBirth=2.0) = 2.0 (NOT 10.0).
	//   So direct points at lam=1.0 get prob = 1.0/2.0 = 0.5 (old code gave 1.0/10.0 = 0.1),
	//   and child points {0,1,2,3} at lam=10.0 clamp to 1.0!
	var sProb, dProb []uint64
	var wProb []float32
	sProb = append(sProb, 0, 2, 1)
	dProb = append(dProb, 1, 3, 2)
	wProb = append(wProb, 0.1, 0.1, 0.5)
	for v := uint64(4); v < 44; v++ {
		sProb = append(sProb, 0)
		dProb = append(dProb, v)
		wProb = append(wProb, 1.0)
	}
	gProb, err := csr.Build(sProb, dProb, wProb, csr.Options{})
	require.NoError(t, err)
	rProb, err := HDBSCAN(ctx, gProb, nil, HDBSCANOptions{MinClusterSize: 2, AllowSingleCluster: true})
	require.NoError(t, err)
	require.Equal(t, 1, rProb.NumClusters)
	require.InDelta(t, 1.0, float64(rProb.Probability[0]), 1e-5)
	require.InDelta(t, 0.5, float64(rProb.Probability[4]), 1e-5)
}

func TestPageRankAndMetricGuards(t *testing.T) {
	ctx := context.Background()
	g, err := csr.Build([]uint64{0, 1}, []uint64{1, 2}, nil, csr.Options{Directed: true})
	require.NoError(t, err)

	// Invalid damping/iterations fall back safely.
	r := PageRank(ctx, engine.New(1), g, PageRankOptions{Damping: -2, Iterations: -5, Tolerance: math.NaN()})
	require.Equal(t, 20, r.Iterations)
	for _, v := range r.Rank {
		require.False(t, math.IsNaN(v))
	}

	// MetricRelevance rejects out-of-range sources.
	_, err = Compute(ctx, engine.New(1), g, MetricRelevance, ComputeOptions{Sources: []int32{99}})
	require.Error(t, err)

	// MetricSCC maps cancelled -1 slots to NaN; ComponentSizes ignores -1.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	col, err := Compute(cctx, engine.New(1), g, MetricSCC, ComputeOptions{})
	require.NoError(t, err)
	require.True(t, col.Truncated)
	require.True(t, math.IsNaN(col.Values[0]))

	sizes := ComponentSizes([]int32{-1, -1, 0, 0, 1})
	require.Equal(t, []int32{0, 0, 2, 2, 1}, sizes)
}

func TestMaximalCliquesMinSizePruningAndCancel(t *testing.T) {
	ctx := context.Background()
	// K4 on {0,1,2,3} attached to a K3 {3,4,5} and a bridge {5,6}.
	src := []uint64{0, 0, 0, 1, 1, 2, 3, 3, 4, 5}
	dst := []uint64{1, 2, 3, 2, 3, 3, 4, 5, 5, 6}
	g, err := csr.Build(src, dst, nil, csr.Options{})
	require.NoError(t, err)

	rAll := MaximalCliques(ctx, g, CliqueOptions{MinSize: 2})
	require.False(t, rAll.Truncated)
	require.Equal(t, 3, rAll.Count)

	r3 := MaximalCliques(ctx, g, CliqueOptions{MinSize: 3})
	require.False(t, r3.Truncated)
	require.Equal(t, 2, r3.Count)

	r4 := MaximalCliques(ctx, g, CliqueOptions{MinSize: 4})
	require.False(t, r4.Truncated)
	require.Equal(t, 1, r4.Count)
	require.Equal(t, []int32{0, 1, 2, 3}, r4.Members[r4.Start[0]:r4.Start[1]])

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	rCan := MaximalCliques(cctx, g, CliqueOptions{})
	require.True(t, rCan.Truncated)
	require.Equal(t, limit.LimitContext, rCan.By)
}
