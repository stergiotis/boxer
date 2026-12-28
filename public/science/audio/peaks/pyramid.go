package peaks

import (
	"math"
	"sync/atomic"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/audio/pcm"
)

const (
	// MinBaseBin is the smallest base bin a pyramid accepts. Below this the
	// level-0 array stops being a summary.
	MinBaseBin int32 = 16
	// MaxBaseBin keeps the frames-per-bin arithmetic far inside int64 for
	// any frame count.
	MaxBaseBin int32 = 1 << 24
	// QuantFullScale is what a sample of magnitude 1 quantises to.
	QuantFullScale int16 = math.MaxInt16
	// valueBytes is what one minimum or maximum takes, in memory and in the
	// cache file.
	valueBytes = 2
	// MaxPyramidBytes caps the level arrays of one pyramid. It is also what
	// stops a corrupt cache header from asking for a petabyte.
	MaxPyramidBytes int64 = 1 << 32
)

// Pyramid is a multi-resolution min/max summary of one audio signal. Build it
// with [NewPyramid], [Build] or [ReadFrom]; the zero value carries no arrays
// and answers nothing useful.
//
// One goroutine builds while any number read; see the package
// documentation for the contract.
type Pyramid struct {
	format pcm.Format
	frames int64

	// backing holds every level array of every channel in serialisation
	// order, so the cache body is this slice, little-endian.
	backing []int16
	// mins and maxs index backing by level*channels+channel.
	mins [][]int16
	maxs [][]int16
	// binCounts and framesPerBin are per level; framesPerBin is
	// baseBin<<level, precomputed so no call site shifts.
	binCounts    []int64
	framesPerBin []int64

	// Builder-owned state. Only the building goroutine touches these.
	accMin     []float32
	accMax     []float32
	readBuf    []float32
	storedBins []int64
	folded     int64
	peak       int16
	binFill    int32

	baseBin int32
	levels  int32

	// Published state, read by any goroutine.
	built      atomic.Int64
	globalPeak atomic.Int32
	complete   atomic.Bool
}

// DefaultBaseBin is the base bin a caller with no opinion uses: 256 frames,
// about 5 ms at 48 kHz.
func DefaultBaseBin() (baseBin int32) {
	return 256
}

// NewPyramid preallocates every level of a pyramid over frames frames of
// format. Nothing is folded yet, so [Pyramid.Built] is 0. baseBin must be a
// power of two in [MinBaseBin, MaxBaseBin].
func NewPyramid(format pcm.Format, frames int64, baseBin int32) (inst *Pyramid, err error) {
	err = format.Validate()
	if err != nil {
		return nil, err
	}
	if frames < 0 {
		return nil, eb.Build().Int64("frames", frames).Errorf("negative frame count")
	}
	if baseBin < MinBaseBin || baseBin > MaxBaseBin || baseBin&(baseBin-1) != 0 {
		return nil, eb.Build().
			Int32("baseBin", baseBin).
			Int32("min", MinBaseBin).
			Int32("max", MaxBaseBin).
			Errorf("base bin is not a power of two in range")
	}

	channels := int(format.Channels)
	levels := levelsFor(frames, baseBin)
	binCounts := make([]int64, levels)
	framesPerBin := make([]int64, levels)
	maxBins := MaxPyramidBytes / (2 * valueBytes * int64(channels))
	totalBins := int64(0)
	fpb := int64(baseBin)
	for l := range int(levels) {
		if l > 0 {
			if fpb > math.MaxInt64/2 {
				return nil, eb.Build().
					Int64("frames", frames).
					Int32("baseBin", baseBin).
					Int("level", l).
					Errorf("frames per bin would overflow int64")
			}
			fpb <<= 1
		}
		framesPerBin[l] = fpb
		bc := ceilDiv(frames, fpb)
		if bc > maxBins-totalBins {
			return nil, eb.Build().
				Int64("max", MaxPyramidBytes).
				Int64("frames", frames).
				Uint16("channels", format.Channels).
				Errorf("pyramid would exceed the size cap")
		}
		binCounts[l] = bc
		totalBins += bc
	}
	values := totalBins * 2 * int64(channels)

	inst = &Pyramid{
		format:       format,
		frames:       frames,
		backing:      make([]int16, values),
		mins:         make([][]int16, int(levels)*channels),
		maxs:         make([][]int16, int(levels)*channels),
		binCounts:    binCounts,
		framesPerBin: framesPerBin,
		accMin:       make([]float32, channels),
		accMax:       make([]float32, channels),
		storedBins:   make([]int64, levels),
		baseBin:      baseBin,
		levels:       levels,
	}
	off := int64(0)
	for l := range int(levels) {
		n := binCounts[l]
		for c := range channels {
			inst.mins[l*channels+c] = inst.backing[off : off+n : off+n]
			off += n
			inst.maxs[l*channels+c] = inst.backing[off : off+n : off+n]
			off += n
		}
	}
	inst.resetAcc()
	return inst, nil
}

// levelsFor counts the levels needed until the top one holds at most one
// bin. An empty signal still has a level 0, with no bins.
func levelsFor(frames int64, baseBin int32) (levels int32) {
	bins := ceilDiv(frames, int64(baseBin))
	levels = 1
	for bins > 1 {
		bins = ceilDiv(bins, 2)
		levels++
	}
	return levels
}

func ceilDiv(a int64, b int64) (q int64) {
	if a <= 0 || b <= 0 {
		return 0
	}
	return (a-1)/b + 1
}

func (inst *Pyramid) resetAcc() {
	for c := range inst.accMin {
		inst.accMin[c] = 1
		inst.accMax[c] = -1
	}
}

// Format returns the format of the summarised signal.
func (inst *Pyramid) Format() (format pcm.Format) {
	return inst.format
}

// Frames returns the frame count the pyramid was sized for.
func (inst *Pyramid) Frames() (frames int64) {
	return inst.frames
}

// BaseBin returns the frames per level-0 bin.
func (inst *Pyramid) BaseBin() (baseBin int32) {
	return inst.baseBin
}

// Levels returns the number of levels; the top level holds at most one bin.
func (inst *Pyramid) Levels() (levels int32) {
	return inst.levels
}

// FramesPerBin returns baseBin<<level. Levels outside [0, Levels()) are
// clamped into range. Returns 0 on a nil or zero-value Pyramid.
func (inst *Pyramid) FramesPerBin(level int32) (frames int64) {
	if inst == nil || len(inst.framesPerBin) == 0 {
		return 0
	}
	return inst.framesPerBin[inst.clampLevel(level)]
}

// Bins returns how many bins the level was allocated, which is
// ceil(Frames()/FramesPerBin(level)) — not how many are readable, for which
// see [Pyramid.Query]. Levels outside [0, Levels()) are clamped into range.
// Returns 0 on a nil or zero-value Pyramid.
func (inst *Pyramid) Bins(level int32) (bins int64) {
	if inst == nil || len(inst.binCounts) == 0 {
		return 0
	}
	return inst.binCounts[inst.clampLevel(level)]
}

// MemoryBytes returns the size of the level arrays, which is what a pyramid
// costs beyond a few hundred bytes of bookkeeping.
func (inst *Pyramid) MemoryBytes() (bytes int64) {
	return int64(len(inst.backing)) * valueBytes
}

func (inst *Pyramid) clampLevel(level int32) (idx int) {
	if level < 0 {
		return 0
	}
	if level >= inst.levels {
		return int(inst.levels) - 1
	}
	return int(level)
}

// Built returns how many frames have been folded in and published. Safe
// from any goroutine.
func (inst *Pyramid) Built() (frames int64) {
	return inst.built.Load()
}

// IsComplete reports whether [Pyramid.Finish] has run, after which every
// bin is readable and no further folding is accepted.
func (inst *Pyramid) IsComplete() (complete bool) {
	return inst.complete.Load()
}

// GlobalPeak returns max(|min|, |max|) over the bins built so far — the
// gain input for normalisation, which ADR-0208 §SD4 applies only once
// [Pyramid.IsComplete] holds. It grows monotonically during a build.
func (inst *Pyramid) GlobalPeak() (peak int16) {
	return int16(inst.globalPeak.Load())
}
