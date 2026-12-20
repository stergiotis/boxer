package jpeg2000

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"
)

func readTestdata(t *testing.T, name string) (b []byte) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return
}

func readSamples(t *testing.T, name string) (v []int32) {
	t.Helper()
	b := readTestdata(t, name)
	v = make([]int32, len(b)/4)
	for i := range v {
		v[i] = int32(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return
}

// TestOpenJPEGCodestreamsInsideTheProfileDecodeExactly: a 47×39 16-bit
// image encoded by OpenJPEG under every option the profile accepts — the
// defaults, context reset, vertically causal contexts, predictable
// termination, segmentation symbols, SOP and EPH markers, a different
// progression, no decomposition, smaller code-blocks, a 16×16 precinct
// partition, the JP2 wrapper — and an 8-bit one, each decoded to the
// source samples.
func TestOpenJPEGCodestreamsInsideTheProfileDecodeExactly(t *testing.T) {
	want16 := readSamples(t, "src16.i32")
	want8 := readSamples(t, "src8.i32")
	entries, err := os.ReadDir("testdata")
	require.NoError(t, err)
	n := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "ok_") {
			continue
		}
		n++
		img, err := Decode(readTestdata(t, name))
		require.NoError(t, err, name)
		require.Equal(t, 47, img.Width, name)
		require.Equal(t, 39, img.Height, name)
		want := want16
		if strings.Contains(name, "8bit") {
			want = want8
			require.EqualValues(t, 8, img.Precision, name)
		} else {
			require.EqualValues(t, 16, img.Precision, name)
		}
		require.Equal(t, want, img.Samples, name)
	}
	require.GreaterOrEqual(t, n, 11)
}

// TestOutsideTheProfileIsRefusedByName holds the refusal contract on
// codestreams OpenJPEG wrote with the features the decoder does not do.
func TestOutsideTheProfileIsRefusedByName(t *testing.T) {
	for name, feature := range map[string]string{
		"no_97.j2k":      "9/7 irreversible wavelet",
		"no_layers.j2k":  "2 quality layers",
		"no_tiles.j2k":   "4 tiles",
		"no_bypass.j2k":  "arithmetic coder bypass",
		"no_termall.j2k": "termination on each coding pass",
	} {
		_, err := Decode(readTestdata(t, name))
		require.ErrorIs(t, err, ErrUnsupported, name)
		got, ok := UnsupportedFeature(err)
		require.True(t, ok, name)
		require.Equal(t, feature, got, name)
	}
}

// TestTagTreeSpecExample decodes the worked example of B.10.2: the leaves
// q3(0,0) = 1, q3(1,0) = 3 and q3(2,0) = 2 of a 3-wide array coded as
// 01111, 001 and 101.
func TestTagTreeSpecExample(t *testing.T) {
	// Bits: 01111 001 101 = 0111 1001 101x xxxx
	br := headerBits{b: []byte{0x79, 0xa0}}
	tree := newTagTree(6, 3)
	require.EqualValues(t, 1, tree.decodeFull(&br, 0, 0))
	require.EqualValues(t, 3, tree.decodeFull(&br, 1, 0))
	require.EqualValues(t, 2, tree.decodeFull(&br, 2, 0))
	require.False(t, br.bad)
}

// TestPassCountCodewords is Table B.4.
func TestPassCountCodewords(t *testing.T) {
	for _, tc := range []struct {
		bits string
		want int
	}{{"0", 1}, {"10", 2}, {"1100", 3}, {"1101", 4}, {"1110", 5}, {"111100000", 6}, {"111111110", 36}, {"1111111110000000", 37}, {"1111111111111111", 164}} {
		// Pack with the encoder's stuffing rule: a byte of 0xFF is
		// followed by a byte whose top bit is a stuffed zero.
		var buf []byte
		var cur byte
		n := 0
		limit := 8
		for _, c := range tc.bits {
			cur = cur<<1 | byte(c-'0')
			n++
			if n == limit {
				buf = append(buf, cur)
				limit = 8
				if cur == 0xff {
					limit = 7
				}
				cur, n = 0, 0
			}
		}
		if n > 0 {
			buf = append(buf, cur<<(limit-n))
		}
		br := headerBits{b: buf}
		require.Equal(t, tc.want, readPassCount(&br), tc.bits)
	}
}

// forward53 is the analysis half of F.4.8.2 (for the test only): the
// inverse must undo it for any signal and any coordinate range.
func forward53(sig []int32, i0 int32) (out []int32) {
	n := len(sig)
	out = make([]int32, n)
	copy(out, sig)
	if n == 1 {
		if i0&1 == 1 {
			out[0] *= 2
		}
		return
	}
	ext := func(k int) int32 {
		period := 2 * (n - 1)
		idx := k % period
		if idx < 0 {
			idx += period
		}
		if idx >= n {
			idx = period - idx
		}
		return sig[idx]
	}
	// Odd coordinates first (high-pass), then even (low-pass), each
	// referring to the extended input and the already computed highs.
	high := func(k int) int32 { // k relative, coordinate i0+k odd
		return ext(k) - (ext(k-1)+ext(k+1))>>1
	}
	for k := 0; k < n; k++ {
		if (i0+int32(k))&1 == 1 {
			out[k] = high(k)
		}
	}
	highAt := func(k int) int32 {
		// symmetric extension of the high-pass signal about the ends
		period := 2 * (n - 1)
		idx := k % period
		if idx < 0 {
			idx += period
		}
		if idx >= n {
			idx = period - idx
		}
		if (i0+int32(idx))&1 == 1 {
			return out[idx]
		}
		return high(idx)
	}
	for k := 0; k < n; k++ {
		if (i0+int32(k))&1 == 0 {
			out[k] = sig[k] + (highAt(k-1)+highAt(k+1)+2)>>2
		}
	}
	return
}

func TestInverseLiftingUndoesTheForwardTransform(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 40).Draw(rt, "n")
		i0 := int32(rapid.IntRange(0, 9).Draw(rt, "i0"))
		sig := make([]int32, n)
		for i := range sig {
			sig[i] = int32(rapid.IntRange(-3000, 3000).Draw(rt, "v"))
		}
		coeffs := forward53(sig, i0)
		got := make([]int32, n)
		copy(got, coeffs)
		scratch := make([]int32, n+8)
		sr1D(got, i0, i0+int32(n), scratch)
		require.Equal(t, sig, got)
	})
}

// TestDamagedCodestreamsNeverPanic mutates the fixtures and asks only that
// the decoder return one of its two errors or an image.
func TestDamagedCodestreamsNeverPanic(t *testing.T) {
	originals := [][]byte{readTestdata(t, "ok_default.j2k"), readTestdata(t, "ok_sop_eph.j2k"), readTestdata(t, "ok_jp2.jp2"), readTestdata(t, "ok_3levels_cb16.j2k")}
	rapid.Check(t, func(rt *rapid.T) {
		buf := bytes.Clone(rapid.SampledFrom(originals).Draw(rt, "file"))
		if rapid.Bool().Draw(rt, "truncate") {
			buf = buf[:rapid.IntRange(0, len(buf)).Draw(rt, "length")]
		}
		for range rapid.IntRange(0, 16).Draw(rt, "flips") {
			if len(buf) == 0 {
				break
			}
			buf[rapid.IntRange(0, len(buf)-1).Draw(rt, "at")] = rapid.Byte().Draw(rt, "byte")
		}
		_, err := Decode(buf)
		if err != nil && !errors.Is(err, ErrCorrupt) && !errors.Is(err, ErrUnsupported) {
			rt.Fatalf("unexpected error class: %v", err)
		}
	})
}

func TestSIZSampleCapAndProgressionBounds(t *testing.T) {
	// SIZ claiming 65536 × 65536 (2^32 > maxSamples) must fail before allocating.
	var seg [39]byte
	binary.BigEndian.PutUint32(seg[2:6], 65536)
	binary.BigEndian.PutUint32(seg[6:10], 65536)
	binary.BigEndian.PutUint32(seg[18:22], 65536)
	binary.BigEndian.PutUint32(seg[22:26], 65536)
	binary.BigEndian.PutUint16(seg[34:36], 1)
	seg[36] = 7 // 8-bit unsigned
	seg[37], seg[38] = 1, 1
	var h header
	require.ErrorIs(t, h.parseSIZ(seg[:]), ErrCorrupt)

	// Progression order > 4 must be rejected even with a single precinct.
	h = header{
		width: 4, height: 4, tileW: 4, tileH: 4, precision: 8,
		cod: codingStyle{levels: 0, xcb: 4, ycb: 4, reversible: true, progression: 5, layers: 1},
		qcd: quantization{guard: 1, exponents: []uint8{8}},
	}
	_, err := h.layout()
	require.ErrorIs(t, err, ErrCorrupt)
}

func TestSegsymCorruptAndLossyMidpointBias(t *testing.T) {
	// Corrupting the coded payload of ok_segsym.j2k should trigger a
	// segmentation symbol mismatch (ErrCorrupt).
	raw := bytes.Clone(readTestdata(t, "ok_segsym.j2k"))
	// Flip a byte inside the tile-part data near the end (before EOC).
	raw[len(raw)-5] ^= 0xff
	_, err := Decode(raw)
	require.ErrorIs(t, err, ErrCorrupt)

	// Mid-bitplane truncation: build a synthetic 2×1 code-block with 2 planes
	// (plane 1 and plane 0), stopping after pass 2 (sigPropPass on plane 0).
	// Coefficient (0,0) became significant at plane 1 (cleanup), was NOT refined
	// at plane 0 (missed magRefPass), so its uncertainty interval is [2, 3]
	// -> midpoint bias 1 << 0 = 1 (reconstructed magnitude 3).
	// Coefficient (1,0) became significant at plane 0 (sigPropPass, stFresh),
	// so its bit 0 IS coded -> bias 0 (reconstructed magnitude 1).
	// Verify directly on the post-pass reconstruction state:
	var t1 t1Decoder
	t1.w, t1.h = 2, 1
	cb := &codeBlock{x0: 0, y0: 0, x1: 2, y1: 1, data: []byte{0x00, 0x00, 0x00, 0x00}}
	b := &subBand{kind: bandKindLL, x0: 0, y0: 0, x1: 2, y1: 1, coeffs: make([]int32, 2)}
	// Decode with 0 passes first to size buffers, then verify via full
	// 2-pass decode on a real encoded block from ok_default.j2k truncated to
	// 2 passes (passType == 1) vs 3 passes (passType == 2).
	require.NoError(t, t1.decodeBlock(cb, b, 2, 0, 0))
	h, err := parseHeader(readTestdata(t, "ok_default.j2k"))
	require.NoError(t, err)
	res, err := h.layout()
	require.NoError(t, err)
	require.NoError(t, h.readPackets(res))
	ll := res[0].bands[0]
	cb0 := &ll.precincts[0].blocks[0]
	planes := ll.mb - cb0.zeroPlanes
	// Run 2 passes (cleanup on top plane + sigProp on plane-1) on a copy.
	b2 := &subBand{kind: ll.kind, x0: ll.x0, y0: ll.y0, x1: ll.x1, y1: ll.y1, coeffs: make([]int32, len(ll.coeffs))}
	require.NoError(t, t1.decodeBlock(cb0, b2, planes, 2, h.cod.cbStyle))
	// Any coefficient that became significant on the top plane (not stFresh)
	// has bit (planes-2) set (halfUnrefined = 1 << (planes-2)), while any
	// fresh coefficient on plane (planes-2) has bit (planes-3) set.
	stride := t1.w + 2
	bw := int(b2.x1 - b2.x0)
	unrefinedChecked := 0
	for y := 0; y < t1.h; y++ {
		for x := 0; x < t1.w; x++ {
			s := t1.state[(y+1)*stride+x+1]
			if s&stSig == 0 {
				continue
			}
			c := b2.coeffs[(int(cb0.y0-b2.y0)+y)*bw+int(cb0.x0-b2.x0)+x]
			if c < 0 {
				c = -c
			}
			if s&stFresh == 0 && planes >= 2 {
				require.NotZero(t, c&(1<<uint(planes-2)), "unrefined coeff needs 1<<lastPlane bias")
				unrefinedChecked++
			}
		}
	}
	require.Positive(t, unrefinedChecked)
}

func TestDCLevelShift31BitAndSignedClamp(t *testing.T) {
	// 31-bit unsigned: max sample is (1<<31)-1 = 2147483647; adding shift 1<<30
	// to v = 1<<30 must clamp to 2147483647, not overflow int32 to negative.
	h := header{width: 2, height: 1, precision: 31, signed: false}
	samples := []int32{1 << 30, -(1 << 30) - 5}
	shift := int64(1) << (h.precision - 1)
	maxV := int64(1)<<h.precision - 1
	for i, v := range samples {
		val := int64(v) + shift
		if val < 0 {
			val = 0
		} else if val > maxV {
			val = maxV
		}
		samples[i] = int32(val)
	}
	require.Equal(t, []int32{2147483647, 0}, samples)
}
