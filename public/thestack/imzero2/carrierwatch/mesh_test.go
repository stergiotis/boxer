package carrierwatch

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func le(kind byte, v ...uint32) (b []byte) {
	b = []byte{kind}
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	return b
}

func texMsg(key, fw, fh, x, y, w, h uint32, fill byte) (b []byte) {
	b = le(meshTexture, key, fw, fh, x, y, w, h)
	for range 4 * w * h {
		b = append(b, fill)
	}
	return b
}

func frameMsg(order []uint64, bodies map[uint64]string) (b []byte) {
	b = le(meshFrame, math.Float32bits(1), math.Float32bits(80), math.Float32bits(50), uint32(len(order)))
	for _, h := range order {
		b = binary.LittleEndian.AppendUint64(b, h)
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(bodies)))
	for h, body := range bodies {
		b = appendSized(binary.LittleEndian.AppendUint64(b, h), []byte(body))
	}
	return b
}

// split takes what Take returned apart again and applies it to renderer.
func split(t *testing.T, renderer *MeshScreen, data []byte) (messages int) {
	t.Helper()
	for len(data) > 0 {
		n := binary.LittleEndian.Uint32(data)
		_, err := renderer.apply(data[4 : 4+n])
		require.NoError(t, err)
		data = data[4+n:]
		messages++
	}
	return messages
}

// A renderer that takes now and then ends up with what the host drew, also
// after it lost an update.
func TestARendererCatchesUp(t *testing.T) {
	t.Parallel()
	host, renderer := newMeshScreen(), newMeshScreen()
	feed := func(msgs ...[]byte) {
		t.Helper()
		for _, m := range msgs {
			_, err := host.apply(m)
			require.NoError(t, err)
		}
	}
	same := func() {
		t.Helper()
		assert.Equal(t, host.order, renderer.order)
		assert.Equal(t, host.bodies, renderer.bodies)
		require.Len(t, renderer.textures, len(host.textures))
		for key, tex := range host.textures {
			assert.Equal(t, tex.msg, renderer.textures[key].msg)
		}
	}
	_, _, data := host.Take(false)
	require.Empty(t, data, "nothing before the first frame")
	feed(texMsg(0, 4, 4, 0, 0, 4, 4, 1), frameMsg([]uint64{1, 2, 1}, map[uint64]string{1: "one", 2: "two"}))
	base, first, data := host.Take(false)
	require.Zero(t, base)
	split(t, renderer, data)
	same()
	base, rev, data := host.Take(false)
	require.Empty(t, data)
	require.Equal(t, []uint64{first, first}, []uint64{base, rev}, "at rest")

	// Two frames between two takings: what only the first one drew is not sent.
	feed(texMsg(0, 4, 4, 1, 1, 2, 2, 9), frameMsg([]uint64{1, 3}, map[uint64]string{3: "three"}))
	feed(texMsg(5, 1, 1, 0, 0, 1, 1, 7), frameMsg([]uint64{1, 4}, map[uint64]string{4: "four"}))
	base, second, data := host.Take(false)
	require.Equal(t, first, base)
	require.NotContains(t, string(data), "three")
	require.NotContains(t, string(data), "one")
	split(t, renderer, data)
	same()

	feed(frameMsg([]uint64{6}, map[uint64]string{6: "six"}), le(meshRetire, 1, 0))
	_, _, _ = host.Take(false) // lost on the way
	base, third, data := host.Take(true)
	require.Zero(t, base)
	require.Greater(t, third, second)
	renderer = newMeshScreen()
	split(t, renderer, data)
	same()
}

func TestBrokenMeshesAreRefused(t *testing.T) {
	t.Parallel()
	good := frameMsg([]uint64{1}, map[uint64]string{1: "one"})
	for n := range good {
		_, err := newMeshScreen().apply(good[:n])
		require.Error(t, err, n)
	}
	for i, m := range [][]byte{
		frameMsg([]uint64{2}, map[uint64]string{1: "one"}),
		le(meshFrame, 0, 0, 0, 0, 0),
		le(meshFrame, 0, math.Float32bits(8), math.Float32bits(8), math.MaxUint32, 0),
		texMsg(0, 4, 4, 1, 1, 2, 2, 9),
		le(meshTexture, 0, math.MaxUint32, 1, 0, 0, 1, 1),
		le(meshRetire, 3, 1),
	} {
		_, err := newMeshScreen().apply(m)
		assert.Error(t, err, i)
	}
}

// Nobody takes while the window is hidden. What waits then stays within the
// size of the textures, and the next taking brings the whole screen.
func TestWhatWaitsIsBounded(t *testing.T) {
	t.Parallel()
	host, renderer := newMeshScreen(), newMeshScreen()
	feed := func(msg []byte) {
		t.Helper()
		_, err := host.apply(msg)
		require.NoError(t, err)
		require.LessOrEqual(t, host.changedBytes, host.textureBytes)
	}
	feed(texMsg(0, 8, 8, 0, 0, 8, 8, 1))
	feed(frameMsg([]uint64{1}, map[uint64]string{1: "one"}))
	_, _, data := host.Take(false)
	split(t, renderer, data)
	for i := range 100 {
		feed(texMsg(0, 8, 8, uint32(i%8), 0, 1, 1, byte(i)))
		feed(frameMsg([]uint64{1}, nil))
	}
	require.True(t, host.behind)
	base, _, data := host.Take(false)
	require.Zero(t, base, "the whole screen")
	split(t, renderer, data)
	assert.Equal(t, host.textures[0].msg, renderer.textures[0].msg)

	// A texture sent whole again and again counts once.
	for range 100 {
		feed(texMsg(0, 8, 8, 0, 0, 8, 8, 2))
	}
	require.Equal(t, len(host.textures[0].msg), host.textureBytes)
	feed(le(meshRetire, 0))
	require.Zero(t, host.textureBytes)
}
