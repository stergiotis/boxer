package implot

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
)

func percent(v float64, decimals int) string {
	return strconv.FormatFloat(100*v, 'f', max(decimals-2, 0), 64) + "%"
}

// Ticks, readout and tag of an axis are written in its notation.
func TestAxisNotation(t *testing.T) {
	for _, c := range []struct {
		name    string
		ax      axisState
		labels  []string
		at      float64
		readout string
	}{
		{"hertz", axisState{rng: Range{868e6, 870e6}, notator: finddivisions.UnitsSI("Hz")},
			[]string{"868.0 MHz", "868.5 MHz", "869.0 MHz", "869.5 MHz", "870.0 MHz"}, 868.1234e6, "868.123 MHz"},
		{"seconds", axisState{rng: Range{0, 0.4}, notator: finddivisions.UnitsSeconds},
			[]string{"0 ms", "100 ms", "200 ms", "300 ms", "400 ms"}, 0.0125, "12.5 ms"},
		{"far below the unit", axisState{rng: Range{0, 2e9}, notator: finddivisions.UnitsSI("Hz")},
			[]string{"0 GHz", "0.5 GHz", "1.0 GHz", "1.5 GHz", "2.0 GHz"}, 1200, "1.2 kHz"},
		{"bytes", axisState{rng: Range{0, 3 << 29}, notator: finddivisions.UnitsBinary("B")},
			[]string{"0 GiB", "0.2 GiB", "0.4 GiB", "0.6 GiB", "0.8 GiB", "1.0 GiB", "1.2 GiB", "1.4 GiB"}, 3 << 20, "3 MiB"},
		{"plain", axisState{rng: Range{0, 40000}, notator: finddivisions.UnitsNone},
			[]string{"0", "10000", "20000", "30000", "40000"}, 12345, "12345"},
		{"a function", axisState{rng: Range{0, 0.4}, notator: finddivisions.NotatorFunc(percent)},
			[]string{"0%", "10%", "20%", "30%", "40%"}, 0.1234, "12.3%"},
		{"log", axisState{rng: Range{1e-4, 2}, scale: ScaleLog10, notator: finddivisions.UnitsSeconds},
			[]string{"100 µs", "1 ms", "10 ms", "100 ms", "1 s"}, 0.0025, "2.5 ms"},
		{"log, a function", axisState{rng: Range{1e-3, 1}, scale: ScaleLog10, notator: finddivisions.NotatorFunc(percent)},
			[]string{"0.1%", "1%", "10%", "100%"}, 0.5, "50.00%"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ticks := c.ax.locateTicksFitted(tickOpts{sizePx: 420, pxPerMajor: tickPxPerMajorX}, nil)
			labels := make([]string, 0, len(ticks))
			for _, tk := range ticks {
				if tk.major {
					labels = append(labels, tk.label)
				}
			}
			require.Equal(t, c.labels, labels)
			require.Equal(t, c.readout, axisValueText(&c.ax, ticks, c.at))
		})
	}
}

// The notation holds for the frame that declares it, and an axis at rest that
// is given another one is labelled anew.
func TestAxisNotationIsPerFrame(t *testing.T) {
	st := &plotState{}
	p := &Plot{st: st}
	p.SetupAxisNotation(AxisY1, finddivisions.UnitsSeconds)
	st.y.rng = Range{0, 4}
	opts := tickOpts{sizePx: 300, pxPerMajor: tickPxPerMajorX}
	require.Equal(t, "1 s", st.y.locateTicksFitted(opts, nil)[majorAt(st, opts, 1)].label)
	st.beginFrame()
	require.Nil(t, st.y.notator)
	require.Equal(t, "1", st.y.locateTicksFitted(opts, nil)[majorAt(st, opts, 1)].label)
}

// majorAt is the index of the major tick at v.
func majorAt(st *plotState, opts tickOpts, v float64) (at int) {
	for i, tk := range st.y.locateTicksFitted(opts, nil) {
		if tk.major && tk.value == v {
			return i
		}
	}
	return -1
}

func TestSameNotator(t *testing.T) {
	fn := finddivisions.NotatorFunc(percent)
	require.True(t, sameNotator(nil, nil))
	require.True(t, sameNotator(finddivisions.UnitsSI("Hz"), finddivisions.UnitsSI("Hz")))
	require.False(t, sameNotator(finddivisions.UnitsSI("Hz"), finddivisions.UnitsSI("V")))
	require.False(t, sameNotator(finddivisions.UnitsSI("Hz"), nil))
	require.False(t, sameNotator(finddivisions.UnitsNone, fn))
	require.False(t, sameNotator(fn, fn), "functions cannot be compared")
}
