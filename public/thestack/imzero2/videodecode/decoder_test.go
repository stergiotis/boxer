package videodecode

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/extbin"
)

var allCodecs = []CodecE{CodecH264, CodecVP9, CodecAV1, CodecAV1Hi444}

func TestCodecOf(t *testing.T) {
	for hello, want := range map[string]CodecE{
		"": CodecH264, "vp09.00.41.08": CodecVP9, "av01.0.08M.08": CodecAV1, "av01.1.08M.08": CodecAV1Hi444,
	} {
		got, err := CodecOf(hello)
		require.NoError(t, err, hello)
		assert.Equal(t, want, got, hello)
	}
	_, err := CodecOf("mesh")
	assert.ErrorIs(t, err, ErrNoVideo)
	_, err = CodecOf("hvc1.1")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNoVideo)
}

// The stored streams re-frame to the bytes they were read from, but for the
// header's frame count.
func TestIvfFraming(t *testing.T) {
	for _, codec := range allCodecs {
		units, err := fixture(codec)
		require.NoError(t, err)
		require.Len(t, units, 3, codec.String())
		out := appendIvfHeader(nil, codec, fixtureW, fixtureH)
		require.Len(t, out, ivfHeaderBytes)
		for i, au := range units {
			out = appendIvfFrame(out, uint64(i), au)
		}
		name := map[CodecE]string{CodecH264: "h264", CodecVP9: "vp9", CodecAV1: "av1", CodecAV1Hi444: "av1-444"}[codec]
		want, err := fixtureFS.ReadFile("fixtures/" + name + ".ivf")
		require.NoError(t, err)
		assert.Equal(t, want[:16], out[:16], codec.String())
		assert.Equal(t, want[ivfHeaderBytes:], out[ivfHeaderBytes:], codec.String())
	}
}

func TestOpenRefusesASizeNoHostSends(t *testing.T) {
	started := false
	opts := Options{Command: func(context.Context, ...string) (*exec.Cmd, error) { started = true; return nil, errors.New("no") }}
	for _, size := range [][2]int{{0, 10}, {10, -1}, {1 << 20, 10}, {maxSidePx, maxSidePx}} {
		_, err := Open(t.Context(), CodecH264, size[0], size[1], opts)
		require.Error(t, err)
	}
	assert.False(t, started)
}

// needsDecoder skips where the machine's ffmpeg lacks the codec: that says
// something about the machine.
func needsDecoder(t *testing.T, codec CodecE) {
	t.Helper()
	if _, ok := extbin.Ffmpeg.Resolve(); !ok {
		t.Skip("no ffmpeg on this machine")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := Trial(ctx, codec, nil); err != nil {
		t.Skipf("this ffmpeg does not decode %s: %v", codec, err)
	}
}

func waitForPicture(t *testing.T, dec *Decoder, seq uint64) (pic *Picture) {
	t.Helper()
	require.Eventually(t, func() bool {
		var ok bool
		pic, ok = dec.Newest()
		return ok && pic.Seq >= seq
	}, 10*time.Second, time.Millisecond)
	return pic
}

// Every picture arrives before the next access unit is handed over, in its
// own colour.
func TestDecodeShowsEachPictureWithoutTheNext(t *testing.T) {
	for _, codec := range allCodecs {
		t.Run(codec.String(), func(t *testing.T) {
			t.Parallel()
			needsDecoder(t, codec)
			units, err := fixture(codec)
			require.NoError(t, err)
			dec, err := Open(t.Context(), codec, fixtureW, fixtureH, Options{})
			require.NoError(t, err)
			defer dec.Close()
			var first *Picture
			for i, au := range units {
				require.NoError(t, dec.Decode(au))
				pic := waitForPicture(t, dec, uint64(i+1))
				px := pic.Pixels[fixtureH/2*fixtureW+fixtureW/2]
				for ch, shift := range []int{24, 16, 8} {
					v := px >> shift & 0xff
					if ch == i {
						assert.Greaterf(t, v, uint32(200), "picture %d is %08x", i, px)
					} else {
						assert.Lessf(t, v, uint32(60), "picture %d is %08x", i, px)
					}
				}
				assert.Equal(t, uint32(0xff), px&0xff)
				if first == nil {
					first = pic
				}
			}
			assert.Greater(t, first.Pixels[0]>>24, uint32(200), "a picture a caller has is not written over")
		})
	}
}

// A stream of another size than announced arrives scaled: every picture keeps
// the announced number of pixels, so none is torn. An odd size has a chroma
// sample more than half its pixels.
func TestAnotherSizeThanAnnouncedIsScaled(t *testing.T) {
	needsDecoder(t, CodecH264)
	units, err := fixture(CodecH264)
	require.NoError(t, err)
	for _, size := range [][2]int{{100, 50}, {101, 51}} {
		w, h := size[0], size[1]
		dec, err := Open(t.Context(), CodecH264, w, h, Options{})
		require.NoError(t, err)
		defer dec.Close()
		for n := range 2 {
			require.NoError(t, dec.Decode(units[n]))
			pic := waitForPicture(t, dec, uint64(n+1))
			require.Len(t, pic.Pixels, w*h)
			for _, i := range []int{0, w - 1, h/2*w + w/2, w*h - 1} {
				assert.Greaterf(t, pic.Pixels[i]>>(24-8*n)&0xff, uint32(200), "%v picture %d pixel %d is %08x", size, n, i, pic.Pixels[i])
			}
		}
	}
}

// Damage ends the decoder with ffmpeg's own words; it does not go on with
// broken pictures.
func TestDamageEndsTheDecoder(t *testing.T) {
	for _, codec := range allCodecs {
		t.Run(codec.String(), func(t *testing.T) {
			t.Parallel()
			needsDecoder(t, codec)
			units, err := fixture(codec)
			require.NoError(t, err)
			dec, err := Open(t.Context(), codec, fixtureW, fixtureH, Options{})
			require.NoError(t, err)
			defer dec.Close()
			require.NoError(t, dec.Decode(units[0]))
			waitForPicture(t, dec, 1)
			// The first unit is gone: what follows refers to nothing.
			bad := make([]byte, 200)
			for i := range bad {
				bad[i] = 0xff
			}
			_ = dec.Decode(bad)
			select {
			case <-dec.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("the decoder runs on")
			}
			// ffmpeg names the decoder that complains, as in "[vp9 @ 0x…]".
			assert.ErrorContains(t, dec.Err(), "the decoder stopped: [")
			require.Error(t, dec.Decode(units[1]))
		})
	}
}

func TestCloseIsNotAFailure(t *testing.T) {
	needsDecoder(t, CodecH264)
	dec, err := Open(t.Context(), CodecH264, fixtureW, fixtureH, Options{})
	require.NoError(t, err)
	dec.Close()
	assert.NoError(t, dec.Err())
}

func TestTrialNamesAProgramThatCannotDecode(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	missing := func(context.Context, ...string) (*exec.Cmd, error) { return nil, errors.New("not installed") }
	assert.ErrorContains(t, Trial(ctx, CodecVP9, missing), "not installed")
}

func BenchmarkPublish(b *testing.B) {
	const w, h = 1280, 800
	inst := &Decoder{layout: planesOf(CodecH264, w, h)}
	raw := make([]byte, inst.layout.bytes())
	b.SetBytes(w * h * 4)
	for b.Loop() {
		inst.publish(raw)
	}
}

func TestCodecNames(t *testing.T) {
	for _, codec := range Codecs() {
		got, ok := CodecNamed(codec.Name())
		require.True(t, ok)
		assert.Equal(t, codec, got)
		got, err := CodecOf(codec.WebCodec())
		require.NoError(t, err)
		assert.Equal(t, codec, got)
	}
	_, ok := CodecNamed("")
	assert.False(t, ok)
}
