package waveform

import (
	"context"
	"math"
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

// Silence is drawn, wherever the canvas lies: as a line of two pixels, or three
// between the usual places, by the client's rule for a rectangle this narrow and by its rule for a wider one.
func TestASilentColumnIsDrawn(t *testing.T) {
	centre := func(v float32) float64 { return math.Round(float64(v)-0.5) + 0.5 }
	for _, origin := range []float32{0, 0.25, 0.5, 0.75} {
		for y := range 200 {
			for _, half := range []float32{0, 0.3, 0.5, 0.7} {
				m := origin + float32(y)
				top, bottom := atLeastHairline(m-half, m+half)
				ends := centre(bottom-0.25) - centre(top+0.25)
				require.GreaterOrEqual(t, ends, 1.0, "middle %v half %v", m, half)
				if origin == 0 || origin == 0.5 {
					require.InDelta(t, 1, ends, 0, "middle %v half %v", m, half)
				}
				edges := math.Round(float64(bottom)) - math.Round(float64(top))
				require.GreaterOrEqual(t, edges, 1.0, "middle %v half %v", m, half)
			}
		}
	}
	top, bottom := atLeastHairline(3, 9)
	require.Equal(t, [2]float32{3, 9}, [2]float32{top, bottom})
}
