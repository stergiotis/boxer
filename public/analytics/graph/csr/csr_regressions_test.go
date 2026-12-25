package csr

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestComputeFingerprintLengthFramed(t *testing.T) {
	// Two graphs with different vertex/arc boundaries must not collide on fingerprint.
	g1, err := Build([]uint64{0, 1}, []uint64{1, 2}, nil, Options{Directed: true})
	require.NoError(t, err)
	g2, err := Build([]uint64{0}, []uint64{1}, nil, Options{Directed: true, Vertices: []uint64{0, 1, 2}})
	require.NoError(t, err)
	require.NotEqual(t, g1.Fingerprint(), g2.Fingerprint())

	// Directed vs undirected over the same arcs must differ.
	gu, err := Build([]uint64{0, 1}, []uint64{1, 2}, nil, Options{Directed: false})
	require.NoError(t, err)
	require.NotEqual(t, g1.Fingerprint(), gu.Fingerprint())
}
