package logging

import (
	"github.com/fxamacker/cbor/v2"
	"github.com/stretchr/testify/require"
	"testing"
)

func Test_embedAsCbor(t *testing.T) {
	encMode, err := cbor.CanonicalEncOptions().EncMode()
	require.NoError(t, err)
	var decMode cbor.DecMode
	decMode, err = cbor.DecOptions{}.DecMode()
	require.NoError(t, err)
	a := []any{1.0, true, "test", []byte{0, 1, 2}}
	b, err := embedAsCbor(encMode, &a)
	require.NoError(t, err)
	require.True(t, containsEmbeddedCborJson(b))
	require.False(t, containsEmbeddedCborJson(b[:len(b)-1]))
	raw, err := unpackEmbeddedCborJson(b)
	require.NoError(t, err)
	var aa any
	require.NoError(t, decMode.Unmarshal(raw, &aa))
	require.Equalf(t, a, aa, "not equal")
}
