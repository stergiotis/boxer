package peaks

import (
	"context"
	"testing"

	"github.com/stergiotis/boxer/public/science/audio/pcm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The reduced peaks of a known signal (ADR-0245 §Verification): a gated tone
// is loud where the gate is open and flat where it is shut, per channel.
func TestOverviewOfAKnownSignal(t *testing.T) {
	format := pcm.Format{SampleRate: 8000, Channels: 2}
	const frames = 8000
	// Left: a tone for the first half, then silence. Right: silence.
	left := pcm.Gate(pcm.Sine(format, 440, 0.5), frames/2, frames/2)
	src, err := pcm.NewSynthSource(format, frames, pcm.PerChannel(left, pcm.Silence()))
	require.NoError(t, err)

	ov, err := ComputeOverview(context.Background(), src, 100)
	require.NoError(t, err)
	require.Equal(t, 100, ov.Columns())
	assert.Equal(t, int64(frames), ov.Frames)
	require.Len(t, ov.Min, 2)

	for c := range 100 {
		lo, hi := ov.Min[0][c], ov.Max[0][c]
		if c < 45 {
			assert.Greater(t, hi, int16(14000), "column %d: the tone reaches its amplitude", c)
			assert.Less(t, lo, int16(-14000), "column %d", c)
		}
		if c > 55 {
			assert.Zero(t, hi, "column %d: the gate is shut", c)
			assert.Zero(t, lo, "column %d", c)
		}
		assert.Zero(t, ov.Min[1][c], "the right channel is silent")
		assert.Zero(t, ov.Max[1][c])
	}
	assert.InDelta(t, 16384, int(ov.Peak), 40, "half scale")
}

func TestOverviewEdges(t *testing.T) {
	format := pcm.Format{SampleRate: 8000, Channels: 1}
	empty, err := pcm.NewSynthSource(format, 0, nil)
	require.NoError(t, err)
	ov, err := ComputeOverview(context.Background(), empty, 64)
	require.NoError(t, err)
	assert.Zero(t, ov.Columns(), "nothing to draw is not an error")

	short, err := pcm.NewSynthSource(format, 10, pcm.Sine(format, 1000, 1))
	require.NoError(t, err)
	ov, err = ComputeOverview(context.Background(), short, 64)
	require.NoError(t, err)
	assert.Equal(t, 10, ov.Columns(), "never more columns than frames")

	_, err = ComputeOverview(context.Background(), short, 0)
	assert.Error(t, err)
	_, err = ComputeOverview(context.Background(), nil, 8)
	assert.Error(t, err)
	var none *Overview
	assert.Zero(t, none.Columns())
}

// invalidFormatSource returns an invalid pcm.Format with zero frames to verify
// ComputeOverview always validates the format even when frames <= 0.
type invalidFormatSource struct {
	format pcm.Format
	frames int64
}

func (inst invalidFormatSource) Format() pcm.Format { return inst.format }
func (inst invalidFormatSource) Frames() int64      { return inst.frames }
func (inst invalidFormatSource) ReadFramesAt(context.Context, int64, []float32) (int, error) {
	return 0, nil
}
func (inst invalidFormatSource) Close() error { return nil }

func TestOverviewValidatesFormatWhenEmpty(t *testing.T) {
	_, err := ComputeOverview(context.Background(), invalidFormatSource{}, 16)
	require.Error(t, err)
	_, err = ComputeOverview(context.Background(), invalidFormatSource{format: pcm.Format{SampleRate: 8000, Channels: 1}, frames: -5}, 16)
	require.Error(t, err)
}

func TestOverviewShortRecordingIsPerFrame(t *testing.T) {
	format := pcm.Format{SampleRate: 8000, Channels: 1}
	// 5 distinct frames (< 256 base bin): each column must reflect its own
	// frame rather than collapsing every column into one 256-frame bin.
	samples := []float32{-1.0, -0.5, 0.0, 0.5, 1.0}
	src, err := pcm.NewMemSource(format, samples)
	require.NoError(t, err)

	ov, err := ComputeOverview(context.Background(), src, 64)
	require.NoError(t, err)
	require.Equal(t, 5, ov.Columns())
	require.Equal(t, []int16{-32767, -16384, 0, 16383, 32767}, ov.Min[0])
	require.Equal(t, []int16{-32767, -16383, 0, 16384, 32767}, ov.Max[0])
	require.Equal(t, int16(32767), ov.Peak)
}

func TestOverviewHonoursCancellation(t *testing.T) {
	format := pcm.Format{SampleRate: 8000, Channels: 1}
	src, err := pcm.NewSynthSource(format, 10000, pcm.Silence())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ComputeOverview(ctx, src, 64)
	require.ErrorIs(t, err, context.Canceled)
}
