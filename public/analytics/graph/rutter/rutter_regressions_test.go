package rutter

import (
	"math"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFromRowsValidation(t *testing.T) {
	// Non-zero firstOut[0] rejected.
	_, err := FromRows([]int32{1, 1}, []int32{}, []int32{})
	require.Error(t, err)

	// Self-loop rejected.
	_, err = FromRows([]int32{0, 1, 1}, []int32{0}, []int32{0})
	require.Error(t, err)

	// Unsorted row rejected.
	_, err = FromRows([]int32{0, 2, 2, 2}, []int32{2, 1}, []int32{0, 1})
	require.Error(t, err)
}

func TestSpatialValidationPrecisionAndConcurrentSnapQuery(t *testing.T) {
	// Non-zero First[0] rejected.
	_, err := NewIndex(Polylines{First: []int32{1, 2}, X: []float32{0, 1}, Y: []float32{0, 0}}, 1)
	require.Error(t, err)

	// Non-finite cell or coordinates rejected.
	_, err = NewIndex(Polylines{First: []int32{0, 2}, X: []float32{0, 1}, Y: []float32{0, 0}}, math.Inf(1))
	require.Error(t, err)
	_, err = NewIndex(Polylines{First: []int32{0, 2}, X: []float32{0, float32(math.NaN())}, Y: []float32{0, 0}}, 1)
	require.Error(t, err)

	// Huge extent / tiny cell rejected before int32 overflow.
	_, err = NewIndex(Polylines{First: []int32{0, 2}, X: []float32{0, 1e12}, Y: []float32{0, 1e12}}, 1e-6)
	require.Error(t, err)

	// Negative radius and out-of-bbox queries return ok=false.
	idx, err := NewIndex(Polylines{First: []int32{0, 2, 4}, X: []float32{0, 10, 0, 10}, Y: []float32{0, 0, 5, 5}}, 5)
	require.NoError(t, err)
	sq := NewSnapQuery(idx)
	_, ok := sq.Nearest(5, 0, -1)
	require.False(t, ok)
	_, ok = sq.Nearest(5, 0, math.NaN())
	require.False(t, ok)
	_, ok = sq.Nearest(100, 100, 1)
	require.False(t, ok)

	// Concurrent SnapQuery instances sharing one immutable Index must be race-free.
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			q := NewSnapQuery(idx)
			var buf []Snap
			for iter := range 200 {
				x := float64((id+iter)%10) + 0.5
				y := float64(iter%2) * 5.0
				s, hit := q.Nearest(x, y, 2)
				require.True(t, hit)
				require.Equal(t, int32(iter%2), s.Polyline)
				buf = q.Candidates(x, y, 10, 2, nil, buf)
				require.Len(t, buf, 2)
			}
		}(g)
	}
	wg.Wait()

	// Large float32 span does not overflow float32 subtraction.
	pl := Polylines{First: []int32{0, 2}, X: []float32{-2e38, 2e38}, Y: []float32{0, 0}}
	l := pl.Length(0)
	require.False(t, math.IsInf(l, 0))
	require.InDelta(t, 4e38, l, 1e32)
}

func TestDijkstraOneToManyDuplicatesAndBounded(t *testing.T) {
	// Path 0 -> 1 -> 2 -> 3 -> 4, each arc weight 10.
	g, err := Build(5, []int32{0, 1, 2, 3}, []int32{1, 2, 3, 4}, []int32{0, 1, 2, 3})
	require.NoError(t, err)
	w := Metric{10, 10, 10, 10}
	d := NewDijkstra(g)

	// Duplicate targets must all receive their distance and stop early once settled.
	out := make([]uint32, 3)
	d.OneToMany(w, []Source{{Node: 0, Dist: 0}}, []int32{2, 2, 1}, out)
	require.Equal(t, []uint32{20, 20, 10}, out)
	require.Equal(t, []int32{0, 1, 2}, d.Settled(), "search must stop once all distinct targets settle")

	// Cutoff bounds the search.
	out2 := make([]uint32, 2)
	d.OneToManyBounded(w, []Source{{Node: 0, Dist: 0}}, []int32{2, 4}, 25, out2)
	require.Equal(t, []uint32{20, Inf}, out2)
}

func TestMatcherEdgeCasesAndLongTraceViterbi(t *testing.T) {
	// Reverse-only one-way polyline 0 (node 1 -> node 0, bwd arc only) plus forbidden polyline 1 (Inf weight).
	g, err := Build(3, []int32{1, 1}, []int32{0, 2}, []int32{0, 1})
	require.NoError(t, err)
	w := g.MetricFromInput([]uint32{100, Inf})
	lines := Polylines{
		First: []int32{0, 2, 4},
		X:     []float32{0, 100, 100, 200},
		Y:     []float32{0, 0, 0, 0},
	}
	idx, err := NewIndex(lines, 50)
	require.NoError(t, err)

	bwdArc0 := g.InputArc(0)
	fwdArc1 := g.InputArc(1)
	m := NewMatcher(g, idx, w,
		func(p int32) (int32, int32) {
			if p == 0 {
				return 0, 1
			}
			return 1, 2
		},
		func(p int32) (int32, int32) {
			if p == 0 {
				return -1, bwdArc0
			}
			return fwdArc1, -1
		},
		MatchOptions{Radius: 20, Sigma: 5, Beta: 10},
	)

	// Length mismatch panics clearly.
	require.Panics(t, func() { m.Match([]float64{1, 2}, []float64{0}, nil) })

	// Stationary point (delta == 0) on reverse-only one-way polyline 0 must be reachable with distance 0.
	dist, arcs, ok := m.routeDistance(Snap{Polyline: 0, Fraction: 0.5}, Snap{Polyline: 0, Fraction: 0.5}, 0)
	require.True(t, ok)
	require.Equal(t, 0.0, dist)
	require.Empty(t, arcs)

	// Same-polyline move on forbidden Inf arc must NOT be reachable.
	_, _, ok = m.routeDistance(Snap{Polyline: 1, Fraction: 0.2}, Snap{Polyline: 1, Fraction: 0.8}, 60)
	require.False(t, ok)

	// 10,000-step trace on a bidirectional corridor with a noisy disconnected parallel road:
	// relative Viterbi restart penalty must keep the continuous trace intact instead of jumping
	// to a fresh start once cumulative log-likelihood drops below -1e6.
	g2, err := Build(4, []int32{0, 1, 2, 3}, []int32{1, 0, 3, 2}, []int32{0, 0, 1, 1})
	require.NoError(t, err)
	w2 := g2.MetricFromInput([]uint32{100, 100, 100, 100})
	lines2 := Polylines{
		First: []int32{0, 2, 4},
		X:     []float32{0, 100, 0, 100},
		Y:     []float32{0, 0, 15, 15},
	}
	idx2, err := NewIndex(lines2, 50)
	require.NoError(t, err)
	m2 := NewMatcher(g2, idx2, w2,
		func(p int32) (int32, int32) {
			if p == 0 {
				return 0, 1
			}
			return 2, 3
		},
		func(p int32) (int32, int32) {
			if p == 0 {
				return g2.InputArc(0), g2.InputArc(1)
			}
			return g2.InputArc(2), g2.InputArc(3)
		},
		MatchOptions{Radius: 30, Sigma: 0.1, Beta: 10},
	)
	const steps = 10000
	xs := make([]float64, steps)
	ys := make([]float64, steps)
	for i := range steps {
		xs[i] = 50
		// Small offset (y=2) with tight Sigma=0.1 produces emit = -200 per step -> -2,000,000 total.
		ys[i] = 2
	}
	res := m2.Match(xs, ys, nil)
	require.Len(t, res, steps)
	for i, r := range res {
		require.Equal(t, int32(0), r.Polyline, "step %d shattered off polyline 0", i)
	}
}

func TestInertialFlowOrderValidationAndDeterminism(t *testing.T) {
	// Path of 40 nodes with identical coordinates to test tie-breaking determinism.
	const n = 40
	var tail, head, edge []int32
	for i := range int32(n - 1) {
		tail = append(tail, i, i+1)
		head = append(head, i+1, i)
		edge = append(edge, i, i)
	}
	g, err := Build(n, tail, head, edge)
	require.NoError(t, err)

	x := make([]float64, n)
	y := make([]float64, n)
	o1 := InertialFlowOrder(g, x, y, OrderOptions{Balance: math.NaN(), LeafSize: 4, Directions: [][2]float64{}})
	o2 := InertialFlowOrder(g, x, y, OrderOptions{Balance: math.NaN(), LeafSize: 4, Directions: [][2]float64{}})
	require.Equal(t, o1.Rank, o2.Rank)

	require.Panics(t, func() {
		InertialFlowOrder(g, x[:5], y[:5], OrderOptions{})
	})
}
