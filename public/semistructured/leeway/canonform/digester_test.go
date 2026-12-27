package canonform

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCShake256DigesterHashContract(t *testing.T) {
	d := NewCShake256Digester()
	require.Equal(t, "cshake256/v1", d.Name())
	require.Equal(t, CShake256DigestSize, d.Size())

	leaf := d.NewLeaf()
	rec := d.NewRecord()
	require.Equal(t, CShake256DigestSize, leaf.Size())
	require.Equal(t, 136, leaf.BlockSize())

	// Leaf and record domains are separated even on identical bytes.
	payload := []byte("canonform-test-payload")
	_, err := leaf.Write(payload)
	require.NoError(t, err)
	_, err = rec.Write(payload)
	require.NoError(t, err)
	leafSum := leaf.Sum(nil)
	recSum := rec.Sum(nil)
	require.Len(t, leafSum, CShake256DigestSize)
	require.Len(t, recSum, CShake256DigestSize)
	require.NotEqual(t, leafSum, recSum)

	// Sum must not mutate the absorbing state: repeated Sum returns the same
	// bytes, and Write-after-Sum matches a single uninterrupted Write.
	require.Equal(t, leafSum, leaf.Sum(nil))
	suffix := []byte("-more")
	_, err = leaf.Write(suffix)
	require.NoError(t, err)
	combined := leaf.Sum(nil)

	fresh := d.NewLeaf()
	_, err = fresh.Write(append(append([]byte(nil), payload...), suffix...))
	require.NoError(t, err)
	require.Equal(t, fresh.Sum(nil), combined)

	// Reset restores the exact initial customized sponge state.
	leaf.Reset()
	_, err = leaf.Write(payload)
	require.NoError(t, err)
	require.Equal(t, leafSum, leaf.Sum(nil))

	// Sum appends onto a non-empty prefix without clobbering it.
	prefixed := leaf.Sum([]byte("pre:"))
	require.Equal(t, "pre:"+string(leafSum), string(prefixed))

	// Pin the empty-input leaf and record digests so customization strings
	// cannot drift silently.
	emptyLeaf := d.NewLeaf().Sum(nil)
	emptyRec := d.NewRecord().Sum(nil)
	require.NotEqual(t, emptyLeaf, emptyRec)
	require.Equal(t, "c7422389ccac5d73a2364d917b65716021e311836e1395606a3b40d02c3f3fb7", hex.EncodeToString(emptyLeaf))
	require.Equal(t, "de25a77c386fdda964c445efa05bb2cb0c82780763543382d5d56cb55875fb49", hex.EncodeToString(emptyRec))
}
