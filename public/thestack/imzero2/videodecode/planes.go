package videodecode

import (
	"math"
	"runtime"
	"strconv"
	"sync"
)

// planes is the layout in which ffmpeg hands pictures over: luma, then both
// chroma planes, one byte per sample, BT.709 in limited range. It is a good
// half smaller than RGBA for 4:2:0, and the pipe is what limits large pictures.
type planes struct {
	w, h int
	// cw and ch are the size of a chroma plane.
	cw, ch int
	// full is 4:4:4, one chroma sample per pixel.
	full bool
}

func planesOf(codec CodecE, w int, h int) (inst planes) {
	if codec == CodecAV1Hi444 {
		return planes{w: w, h: h, cw: w, ch: h, full: true}
	}
	return planes{w: w, h: h, cw: (w + 1) / 2, ch: (h + 1) / 2}
}

func (inst planes) bytes() (n int) { return inst.w*inst.h + 2*inst.cw*inst.ch }

// pixFmt is ffmpeg's name for the layout.
func (inst planes) pixFmt() (name string) {
	if inst.full {
		return "yuv444p"
	}
	return "yuv420p"
}

// scale is the filter that brings a stream to the layout's size and colour
// space. It passes a stream on that has both already, as every host's has.
func (inst planes) scale() (filter string) {
	return "scale=" + strconv.Itoa(inst.w) + ":" + strconv.Itoa(inst.h) + ":out_color_matrix=bt709:out_range=tv"
}

const (
	// maxConverters bounds the cores that convert one picture.
	maxConverters = 8
	// converterPx is the least number of pixels worth a goroutine.
	converterPx = 128 << 10
)

// toPixels converts a picture to 0xRRGGBBAA. Chroma is not interpolated, which
// is what ffmpeg's own conversion does by default. Linear in the pixels, spread
// over several cores for a large picture.
func (inst planes) toPixels(dst []uint32, raw []byte) {
	workers := min(maxConverters, runtime.GOMAXPROCS(0), inst.w*inst.h/converterPx)
	if workers <= 1 {
		inst.rows(dst, raw, 0, inst.h)
		return
	}
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() { inst.rows(dst, raw, inst.h*i/workers, inst.h*(i+1)/workers) })
	}
	wg.Wait()
}

// A pixel is added up from three table entries, one per sample, with its
// channels side by side in one word: blue at bit 0, green at 21, red at 42. A
// channel has 10 bits of fraction below 11 of whole number, and is offset by
// laneBase so that it is never negative.
const (
	laneBits  = 21
	laneFrac  = 10
	laneBase  = 512
	laneValue = 1<<(laneBits-laneFrac) - 1
)

var (
	lumaLanes, cbLanes, crLanes = laneTables()
	clipLane                    = clipTable()
)

// laneTables holds BT.709 in limited range.
func laneTables() (luma [256]uint64, cb [256]uint64, cr [256]uint64) {
	const (
		kr, kb = 0.2126, 0.0722
		kg     = 1 - kr - kb
	)
	pack := func(r, g, b float64) (v uint64) {
		fixed := func(f float64) uint64 { return uint64(int64(math.RoundToEven(f * (1 << laneFrac)))) }
		return fixed(r)<<(2*laneBits) + fixed(g)<<laneBits + fixed(b)
	}
	for i := range 256 {
		y := float64(i-16)*255/219 + laneBase + 0.5
		c := float64(i-128) * 255 / 224
		luma[i] = pack(y, y, y)
		cb[i] = pack(0, -2*(1-kb)*kb/kg*c, 2*(1-kb)*c)
		cr[i] = pack(2*(1-kr)*c, -2*(1-kr)*kr/kg*c, 0)
	}
	return luma, cb, cr
}

func (inst planes) rows(dst []uint32, raw []byte, from int, to int) {
	w, cw := inst.w, inst.cw
	cbs := raw[w*inst.h:]
	crs := cbs[cw*inst.ch:]
	for y := from; y < to; y++ {
		out, luma := dst[y*w:][:w], raw[y*w:][:w]
		if inst.full {
			cb, cr := cbs[y*cw:][:len(out)], crs[y*cw:][:len(out)]
			luma = luma[:len(out)]
			for x := range out {
				out[x] = pixel(lumaLanes[luma[x]] + cbLanes[cb[x]] + crLanes[cr[x]])
			}
			continue
		}
		cb, cr := cbs[y/2*cw:][:cw], crs[y/2*cw:][:cw]
		cr = cr[:len(cb)]
		for x := range cb {
			c := cbLanes[cb[x]] + crLanes[cr[x]]
			if len(out) < 2 || len(luma) < 2 { // the last column of an odd width
				out[0] = pixel(lumaLanes[luma[0]] + c)
				break
			}
			out[0] = pixel(lumaLanes[luma[0]] + c)
			out[1] = pixel(lumaLanes[luma[1]] + c)
			out, luma = out[2:], luma[2:]
		}
	}
}

// clipTable takes the whole number of a channel to a byte. A table costs the
// same for every picture; a branch is slow on one with many colours out of range.
func clipTable() (clip [laneValue + 1]uint8) {
	for i := range clip {
		clip[i] = uint8(min(max(i-laneBase, 0), 255))
	}
	return clip
}

func pixel(sum uint64) (px uint32) {
	return uint32(clipLane[sum>>(2*laneBits+laneFrac)&laneValue])<<24 |
		uint32(clipLane[sum>>(laneBits+laneFrac)&laneValue])<<16 |
		uint32(clipLane[sum>>laneFrac&laneValue])<<8 | 0xff
}
