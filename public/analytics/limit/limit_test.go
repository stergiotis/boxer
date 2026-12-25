package limit

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTruncatedByAndString(t *testing.T) {
	tr := TruncatedBy(LimitContext)
	require.True(t, tr.Truncated)
	require.Equal(t, LimitContext, tr.By)
	require.Equal(t, "context", LimitContext.String())
	require.Equal(t, "none", LimitNone.String())
	require.Equal(t, "iterations", LimitIterations.String())
	require.Equal(t, "pivots", LimitPivots.String())
	require.Equal(t, "output", LimitOutput.String())
	require.Equal(t, "rows", LimitRows.String())
	require.Equal(t, "unknown", LimitE(99).String())
}
