package rutter

import (
	"math"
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

func TestSpatialValidationAndPrecision(t *testing.T) {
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
	idx, err := NewIndex(Polylines{First: []int32{0, 2}, X: []float32{0, 10}, Y: []float32{0, 0}}, 5)
	require.NoError(t, err)
	_, ok := idx.Nearest(5, 0, -1)
	require.False(t, ok)
	_, ok = idx.Nearest(5, 0, math.NaN())
	require.False(t, ok)
	_, ok = idx.Nearest(100, 100, 1)
	require.False(t, ok)

	// Large float32 span does not overflow float32 subtraction.
	pl := Polylines{First: []int32{0, 2}, X: []float32{-2e38, 2e38}, Y: []float32{0, 0}}
	l := pl.Length(0)
	require.False(t, math.IsInf(l, 0))
	require.InDelta(t, 4e38, l, 1e32)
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
