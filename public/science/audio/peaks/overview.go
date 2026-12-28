package peaks

import (
	"context"
	"errors"
	"io"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/audio/pcm"
)

// Overview is a whole recording reduced to a fixed number of min/max columns
// per channel — what a thumbnail of it draws. What it retains per recording is
// a few hundred bytes a channel whatever the recording's length.
type Overview struct {
	Format pcm.Format
	// Frames is the recording's length.
	Frames int64
	// Min and Max are indexed [channel][column], quantised like the
	// pyramid's bins: [QuantFullScale] is full scale. Every channel has the same
	// number of columns, which is at most what was asked for — a recording
	// shorter than that in frames has one column per frame.
	Min, Max [][]int16
	// Peak is the largest magnitude over every channel, for a caller that
	// normalises.
	Peak int16
}

// Columns is the number of columns per channel.
func (inst *Overview) Columns() int {
	if inst == nil || len(inst.Min) == 0 {
		return 0
	}
	return len(inst.Min[0])
}

// ComputeOverview reduces src to at most columns min/max columns per channel in
// one sequential streaming pass without allocating a full pyramid. The context
// is honoured between chunks, as in [Build].
func ComputeOverview(ctx context.Context, src pcm.SourceI, columns int) (inst *Overview, err error) {
	if src == nil {
		return nil, eb.Build().Errorf("nil source")
	}
	if columns <= 0 {
		return nil, eb.Build().Int("columns", columns).Errorf("overview needs at least one column")
	}
	format, frames := src.Format(), src.Frames()
	err = format.Validate()
	if err != nil {
		return nil, err
	}
	if frames < 0 {
		return nil, eb.Build().Int64("frames", frames).Errorf("negative frame count")
	}
	channels := int(format.Channels)
	inst = &Overview{
		Format: format,
		Frames: frames,
		Min:    make([][]int16, channels),
		Max:    make([][]int16, channels),
	}
	if frames == 0 {
		return inst, nil
	}

	cols := int(min(int64(columns), frames))
	for ch := range channels {
		inst.Min[ch] = make([]int16, cols)
		inst.Max[ch] = make([]int16, cols)
	}
	accMin := make([]float32, channels)
	accMax := make([]float32, channels)
	for ch := range channels {
		accMin[ch] = 1
		accMax[ch] = -1
	}

	chunkFrames := int(min(int64(defaultChunkFrames), frames))
	buf := make([]float32, chunkFrames*channels)
	pos := int64(0)
	col := 0
	colEnd := int64(mulDivUint64(uint64(frames), uint64(col+1), uint64(cols)))
	var peak int16

	for pos < frames {
		err = ctx.Err()
		if err != nil {
			return nil, err
		}
		want := min(int64(chunkFrames), frames-pos)
		var n int
		n, err = src.ReadFramesAt(ctx, pos, buf[:int(want)*channels])
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, eh.Errorf("unable to read frames for the overview: %w", err)
		}
		if n <= 0 {
			return nil, eb.Build().
				Int64("read", pos).
				Int64("frames", frames).
				Errorf("source ended before the declared frame count")
		}
		chunkEnd := pos + int64(n)
		f := pos
		for f < chunkEnd {
			spanEnd := min(chunkEnd, colEnd)
			startIdx := int(f-pos) * channels
			endIdx := int(spanEnd-pos) * channels
			for ch := range channels {
				lo := accMin[ch]
				hi := accMax[ch]
				for i := startIdx + ch; i < endIdx; i += channels {
					s := buf[i]
					if s != s {
						s = 0
					}
					if s < lo {
						lo = s
					}
					if s > hi {
						hi = s
					}
				}
				accMin[ch] = lo
				accMax[ch] = hi
			}
			f = spanEnd
			if f == colEnd {
				for ch := range channels {
					qLo, _ := quantise(accMin[ch])
					_, qHi := quantise(accMax[ch])
					lo, hi := int16(qLo), int16(qHi)
					inst.Min[ch][col] = lo
					inst.Max[ch][col] = hi
					if p := absPeak(lo); p > peak {
						peak = p
					}
					if p := absPeak(hi); p > peak {
						peak = p
					}
					accMin[ch] = 1
					accMax[ch] = -1
				}
				col++
				if col < cols {
					colEnd = int64(mulDivUint64(uint64(frames), uint64(col+1), uint64(cols)))
				}
			}
		}
		pos = chunkEnd
	}
	inst.Peak = peak
	return inst, nil
}
