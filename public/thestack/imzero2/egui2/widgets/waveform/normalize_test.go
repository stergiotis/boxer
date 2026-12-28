package waveform

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/hmi/audiotrack"
	"github.com/stergiotis/boxer/public/science/audio/pcm"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// Normalize takes the loudest sample to full height, a quiet recording's as
// well, and leaves silence alone.
func TestGain(t *testing.T) {
	_, _, reset := egui2test.InstallCounting()
	defer reset()
	format := pcm.Format{SampleRate: 8000, Channels: 1}
	for _, x := range []struct {
		loudest   float32
		normalize bool
		want      float64
	}{{0.02, true, 50}, {0.02, false, 1}, {1, true, 1}, {0, true, 1}} {
		samples := make([]float32, 8000)
		samples[4000] = -x.loudest
		src, err := pcm.NewMemSource(format, samples)
		require.NoError(t, err)
		tr, err := audiotrack.Open(context.Background(), src, audiotrack.Options{NoCache: true})
		require.NoError(t, err)
		require.Eventually(t, tr.Peaks().IsComplete, 10*time.Second, time.Millisecond)
		p := New(c.NewWidgetIdStack(), "gain", tr, Options{Normalize: x.normalize})
		require.InDelta(t, x.want, float64(p.gain()), 0.1, "%+v", x)
		require.NoError(t, tr.Close())
	}
}
