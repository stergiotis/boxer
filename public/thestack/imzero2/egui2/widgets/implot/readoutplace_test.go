package implot

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The hover readout stands bottom-right until an inside legend is in its way,
// and then in the next corner with room for it.
func TestReadoutKeepsClearOfTheLegend(t *testing.T) {
	const ax, ay, aw, ah = 50, 20, 400, 200
	for _, c := range []struct {
		name             string
		legend           legendCornerE
		legendW, legendH float32
		textW            float32
		want             legendCornerE
		clear            bool
	}{
		{"legend elsewhere", legendCornerTopLeft, 100, 60, 120, legendCornerBottomRight, true},
		{"legend in the corner", legendCornerBottomRight, 100, 60, 120, legendCornerBottomLeft, true},
		{"long text reaches the legend opposite", legendCornerBottomLeft, 100, 60, 320, legendCornerTopRight, true},
		{"no room beside it", legendCornerBottomRight, 200, 60, 250, legendCornerTopRight, true},
		{"a legend as tall as the area", legendCornerTopLeft, 100, 184, 350, legendCornerBottomRight, false},
		{"and a short text beside it", legendCornerTopRight, 100, 184, 120, legendCornerBottomLeft, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := &Plot{st: &plotState{legendCorner: c.legend}, legendW: c.legendW, legendH: c.legendH}
			got, clear := p.placeReadout(c.textW, ax, ay, aw, ah)
			require.Equal(t, c.want, got)
			require.Equal(t, c.clear, clear)
			p.legendPlace = LegendRight
			got, clear = p.placeReadout(c.textW, ax, ay, aw, ah)
			require.Equal(t, legendCornerBottomRight, got, "a legend outside the area is in nobody's way")
			require.True(t, clear)
		})
	}
}
