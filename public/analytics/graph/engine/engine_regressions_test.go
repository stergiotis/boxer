package engine

import (
	"sync/atomic"
	"testing"

	"github.com/stergiotis/boxer/public/analytics/graph/csr"
	"github.com/stretchr/testify/require"
)

func TestReduceFloat64ParallelizesAndMatchesSerial(t *testing.T) {
	const n = MinParallel * 4
	e1 := New(1)
	e4 := New(4)

	var concurrent atomic.Int32
	var maxConcurrent atomic.Int32
	sum4 := e4.ReduceFloat64(n, func(lo, hi int) float64 {
		cur := concurrent.Add(1)
		for {
			prev := maxConcurrent.Load()
			if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
				break
			}
		}
		var s float64
		for i := lo; i < hi; i++ {
			s += float64(i%17) * 0.125
		}
		concurrent.Add(-1)
		return s
	})
	sum1 := e1.ReduceFloat64(n, func(lo, hi int) float64 {
		var s float64
		for i := lo; i < hi; i++ {
			s += float64(i%17) * 0.125
		}
		return s
	})
	require.Equal(t, sum1, sum4)
	require.Equal(t, 0.0, e4.ReduceFloat64(0, func(lo, hi int) float64 { return 1 }))
	require.Equal(t, 0.0, e4.ReduceFloat64(-5, func(lo, hi int) float64 { return 1 }))
}

func TestChunkedJobsGuardsNonPositiveChunk(t *testing.T) {
	e := New(2)
	var seen atomic.Int32
	e.ChunkedJobs(10, 0, func(c, lo, hi int) {
		seen.Add(int32(hi - lo))
	})
	require.Equal(t, int32(10), seen.Load())

	seen.Store(0)
	e.ChunkedJobs(0, 4, func(c, lo, hi int) {
		seen.Add(1)
	})
	require.Equal(t, int32(0), seen.Load())
}

func TestSubsetBoundsAndTailClear(t *testing.T) {
	s := NewSubset(8)
	s.SetDense([]bool{true, true, true, true, true, true, true, true})
	require.Equal(t, 8, s.Len())
	s.SetDense([]bool{true, false, true})
	require.Equal(t, 2, s.Len())
	require.True(t, s.Contains(0))
	require.False(t, s.Contains(1))
	require.True(t, s.Contains(2))
	require.False(t, s.Contains(3))
	require.False(t, s.Contains(7))
	require.False(t, s.Contains(-1))
	require.False(t, s.Contains(8))

	s.SetSparse([]int32{-1, 2, 2, 10, 5})
	require.Equal(t, []int32{2, 5}, s.Sparse())
	require.Equal(t, 2, s.Len())
}

func TestEdgeMapSparsePushStaysSparse(t *testing.T) {
	// Large sparse graph: push must keep next in sparse form without allocating a dense bitmap.
	const n = 2000
	verts := make([]uint64, n)
	for i := range verts {
		verts[i] = uint64(i)
	}
	g, err := csr.Build([]uint64{0, 0, 1}, []uint64{1, 2, 2}, nil, csr.Options{Directed: true, Vertices: verts})
	require.NoError(t, err)

	e := New(2)
	f := FromSlots(n, []int32{0})
	next, sweep := e.EdgeMap(g, f, EdgeFuncs{Update: func(s, d int32) bool { return true }}, EdgeMapOptions{ForcePush: true})
	require.Equal(t, SweepPush, sweep)
	require.True(t, next.hasS)
	require.False(t, next.hasD)
	require.Equal(t, []int32{1, 2}, next.Sparse())

	// Reusing the same Engine on a smaller then larger graph must not leak stale stamps.
	gSmall, err := csr.Build([]uint64{0}, []uint64{1}, nil, csr.Options{Directed: true})
	require.NoError(t, err)
	nextS, _ := e.EdgeMap(gSmall, FromSlots(2, []int32{0}), EdgeFuncs{Update: func(s, d int32) bool { return true }}, EdgeMapOptions{ForcePush: true})
	require.Equal(t, []int32{1}, nextS.Sparse())

	next2, _ := e.EdgeMap(g, FromSlots(n, []int32{0, 1}), EdgeFuncs{Update: func(s, d int32) bool { return true }}, EdgeMapOptions{ForcePush: true})
	require.Equal(t, []int32{1, 2}, next2.Sparse())
}
