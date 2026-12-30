package compiletime

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrAccumulator(t *testing.T) {
	acc := NewErrAccumulator("")
	require.NoError(t, acc.Err())

	acc.Merge(nil)
	require.NoError(t, acc.Err())

	e1 := errors.New("boom1")
	e2 := errors.New("boom2")
	acc.Prefix = "nodeA"
	acc.Merge(e1)
	acc.Prefix = ""
	acc.Merge(e2)

	err := acc.Err()
	require.Error(t, err)
	assert.ErrorIs(t, err, e1)
	assert.ErrorIs(t, err, e2)
	assert.Contains(t, err.Error(), "nodeA: boom1")

	acc.Reset()
	require.NoError(t, acc.Err())
	assert.Empty(t, acc.Prefix)
}
