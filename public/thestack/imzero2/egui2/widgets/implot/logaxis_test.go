package implot

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func logMajors(ticks []tick) (labels []string) {
	for i := range ticks {
		if ticks[i].major {
			labels = append(labels, ticks[i].label)
		}
	}
	return
}

func TestLogAxisTicks(t *testing.T) {
	for _, c := range []struct {
		name   string
		rng    Range
		opts   tickOpts
		labels []string
	}{
		{"x, decades", Range{0.5, 2000}, tickOpts{sizePx: 500, pxPerMajor: tickPxPerMajorX, fit: true}, []string{"1", "10", "100", "1000"}},
		{"y, decades closer than asked for", Range{0.5, 20000}, tickOpts{sizePx: 160, pxPerMajor: tickPxPerMajorY}, []string{"1", "10", "100", "1000", "10k"}},
		{"y, every third", Range{0.5, 2e9}, tickOpts{sizePx: 120, pxPerMajor: tickPxPerMajorY}, []string{"1", "1000", "1M", "1G"}},
		{"y, one power of ten", Range{3, 40}, tickOpts{sizePx: 160, pxPerMajor: tickPxPerMajorY}, []string{"5", "10", "20"}},
		{"y, under a decade", Range{21, 95}, tickOpts{sizePx: 160, pxPerMajor: tickPxPerMajorY}, []string{"40", "60", "80"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ax := axisState{rng: c.rng, scale: ScaleLog10}
			ticks := ax.locateTicksScaled(c.opts, nil)
			require.Equal(t, c.labels, logMajors(ticks))
			for _, tk := range ticks {
				require.True(t, tk.value >= c.rng.Min && tk.value <= c.rng.Max)
			}
			require.Equal(t, ticks, ax.locateTicksScaled(c.opts, nil), "an axis at rest keeps its ticks")
		})
	}
}

// A range a log axis cannot show is confined before its ticks are located,
// and a very wide one on a short axis still has a tick.
func TestLogAxisTicksOfOddRanges(t *testing.T) {
	opts := tickOpts{sizePx: 80, pxPerMajor: tickPxPerMajorX, fit: true}
	for _, rng := range []Range{{-5, 100}, {-5, -1}, {1e-9, 1e9}, {1e-300, 1e300}} {
		ax := axisState{rng: rng, scale: ScaleLog10}
		require.NotEmpty(t, logMajors(ax.locateTicksFitted(opts, nil)), "%v", rng)
	}
}

// Labels of a y axis clear each other at every span, so that the band has
// none to move or drop.
func TestLogAxisLabelsNeedNoBand(t *testing.T) {
	for _, areaH := range []float32{100, 160, 420} {
		for span := 0.05; span < 20; span *= 1.1 {
			rng := Range{0.7, 0.7 * math.Pow(10, span)}
			ax := axisState{rng: rng, scale: ScaleLog10}
			ticks := ax.locateTicksScaled(tickOpts{sizePx: areaH, pxPerMajor: tickPxPerMajorY}, nil)
			tr := newTransform(Range{0, 1}, rng, ScaleLinear, ScaleLog10, 0, 0, 1, areaH)
			last := float32(math.Inf(1))
			for _, tk := range ticks {
				if !tk.major {
					continue
				}
				require.Less(t, tr.pxY(tk.value), last-tickLabelLaneH, "%v on %v px", rng, areaH)
				last = tr.pxY(tk.value)
			}
		}
	}
}

// A readout is in the unit of its own magnitude, and in the axis's where the
// view is narrower than a decade.
func TestLogAxisReadout(t *testing.T) {
	opts := tickOpts{sizePx: 400, pxPerMajor: tickPxPerMajorX, fit: true}
	ax := axisState{rng: Range{1, 1e8}, scale: ScaleLog10}
	ticks := ax.locateTicksScaled(opts, nil)
	require.Equal(t, "12.5", axisValueText(&ax, ticks, 12.5))
	require.Equal(t, "1.5M", axisValueText(&ax, ticks, 1.5e6))
	ax = axisState{rng: Range{8000, 60000}, scale: ScaleLog10}
	ticks = ax.locateTicksScaled(opts, nil)
	require.Equal(t, "9.5k", axisValueText(&ax, ticks, 9500))
}
