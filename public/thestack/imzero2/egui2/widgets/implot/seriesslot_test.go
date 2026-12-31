package implot

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/legend"
)

func TestSetupSeriesSlotFixesAColorAndTheOthersGoRoundIt(t *testing.T) {
	p := &Plot{}
	p.SetupSeriesSlot("best", 0).SetupSeriesSlot("frontier", 0).SetupSeriesSlot("near", 2)
	assert.Equal(t, seriesColor(0), p.SeriesColor("best"))
	assert.Equal(t, seriesColor(0), p.SeriesColor("frontier"), "labels may share a slot")
	assert.Equal(t, seriesColor(1), p.SeriesColor("a"))
	assert.Equal(t, seriesColor(3), p.SeriesColor("b"), "slot 2 is given out")
	assert.Equal(t, seriesColor(2), p.SeriesColor("near"))
	for i := range 4 {
		p.assignSlot(string(rune('c' + i)))
	}
	assert.Equal(t, seriesColor(3), p.SeriesColor("g"), "past the end the cycle skips the same slots")
}

func TestSetupSeriesSlotWithEveryColorGivenOut(t *testing.T) {
	p := &Plot{}
	for i := range SeriesPaletteLen() {
		p.SetupSeriesSlot(string(rune('a'+i)), i)
	}
	assert.NotPanics(t, func() { p.SeriesColor("z") })
	// Neither an empty label nor a negative slot is a setting.
	q := &Plot{}
	q.SetupSeriesSlot("", 1).SetupSeriesSlot("a", -1)
	assert.Equal(t, seriesColor(0), q.SeriesColor("a"))
}

func TestLegendGlyphFollowsTheMark(t *testing.T) {
	series := []seriesFrame{
		{kind: seriesKindScatter, label: "points", marker: MarkerDiamond},
		{kind: seriesKindStairs, label: "best"},
		{kind: seriesKindBars, label: "bars"},
		{kind: seriesKindErrV, label: "range"},
		{kind: seriesKindScatter, label: "range", marker: MarkerCircle},
		{kind: seriesKindLine, label: "line"},
		{kind: seriesKindScatter, label: "line", marker: MarkerCross},
	}
	for label, want := range map[string]legend.GlyphE{
		"points": legend.GlyphMarker, "best": legend.GlyphLine, "bars": legend.GlyphSwatch,
		"range": legend.GlyphMarker, "line": legend.GlyphLine,
	} {
		got, _ := legendGlyph(series, label)
		assert.Equal(t, want, got, label)
	}
	_, m := legendGlyph(series, "points")
	assert.Equal(t, MarkerDiamond, m)
}
