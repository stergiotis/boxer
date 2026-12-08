package implot

import (
	"testing"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// SeriesColor reserves a label's palette slot, so an item declared under
// the label afterwards shares it, and a label already declared keeps its
// own.
func TestSeriesColorReservesTheLabelsSlot(t *testing.T) {
	t.Cleanup(egui2test.Install())
	xs := []float64{0, 1}
	p := Begin(c.NewWidgetIdStack(), "##seriescolor-test", 400, 300)
	t.Cleanup(func() { Release(p.ScopeId()) })
	p.Line("a", xs, xs)
	if got := p.SeriesColor("a"); got != seriesColor(0) {
		t.Errorf("a declared first: color %08x, want slot 0's %08x", got, seriesColor(0))
	}
	if got := p.SeriesColor("b"); got != seriesColor(1) {
		t.Errorf("b reserved next: color %08x, want slot 1's %08x", got, seriesColor(1))
	}
	if got := p.SeriesColor(""); got != seriesColor(2) {
		t.Errorf("the empty label reads the next free slot: color %08x, want slot 2's %08x", got, seriesColor(2))
	}
	p.Line("b", xs, xs)
	p.Line("c", xs, xs)
	if got := p.SeriesColor("c"); got != seriesColor(2) {
		t.Errorf("c after a reserved b, the empty label taking none: color %08x, want slot 2's %08x", got, seriesColor(2))
	}
	p.End()
}
