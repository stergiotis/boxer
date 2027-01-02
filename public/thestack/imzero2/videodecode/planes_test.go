package videodecode

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bt709 is the conversion of one pixel as the standard writes it.
func bt709(luma, cb, cr uint8) (rgb [3]float64) {
	y, u, v := (float64(luma)-16)/219, (float64(cb)-128)/224, (float64(cr)-128)/224
	for i, f := range [3]float64{y + 1.5748*v, y - 0.18732*u - 0.46812*v, y + 1.8556*u} {
		rgb[i] = min(max(f*255, 0), 255)
	}
	return rgb
}

// Every sample ends in its own pixel with the colour the standard gives it, for
// even and odd sizes, and whether one core converts or several do.
func TestPlanesToPixels(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, codec := range []CodecE{CodecH264, CodecAV1Hi444} {
		for _, size := range [][2]int{{1, 1}, {2, 2}, {7, 5}, {8, 3}, {1201, 701}} {
			w, h := size[0], size[1]
			layout := planesOf(codec, w, h)
			raw := make([]byte, layout.bytes())
			for i := range raw {
				raw[i] = uint8(rng.Uint32())
			}
			px := make([]uint32, w*h)
			layout.toPixels(px, raw)
			cb := raw[w*h:]
			cr := cb[layout.cw*layout.ch:]
			require.Len(t, cr, layout.cw*layout.ch)
			for y := range h {
				for x := range w {
					c := y*w + x
					if !layout.full {
						c = y/2*layout.cw + x/2
					}
					got := px[y*w+x]
					for i, want := range bt709(raw[y*w+x], cb[c], cr[c]) {
						if v := float64(got >> (24 - 8*i) & 0xff); math.Abs(v-want) > 0.51 {
							t.Fatalf("%s %dx%d: channel %d at %d,%d is %v, not %v", codec, w, h, i, x, y, v, want)
						}
					}
					if got&0xff != 0xff {
						t.Fatalf("%s %dx%d: %d,%d is not opaque", codec, w, h, x, y)
					}
				}
			}
		}
	}
}

func TestPlanesKeepBlackAndWhite(t *testing.T) {
	layout := planesOf(CodecH264, 2, 2)
	px := make([]uint32, 4)
	layout.toPixels(px, []byte{16, 235, 0, 255, 128, 128})
	assert.Equal(t, []uint32{0x000000ff, 0xffffffff, 0x000000ff, 0xffffffff}, px)
}
