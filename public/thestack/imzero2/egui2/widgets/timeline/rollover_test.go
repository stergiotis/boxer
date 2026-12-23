package timeline

import (
	"testing"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// A RolloverRowH of 0 leaves the year and date rows out of the height; any
// other value makes room for each.
func TestNoRolloverRowsTakeNoHeight(t *testing.T) {
	inst := New(c.NewWidgetIdStack(), "rollover-test", nil, Options{ContainerWidth: 1200})
	height := func(rows int) float32 { return inst.computeVerticalLayout(rows, 0, 100, 1200).totalH }
	if with, without := height(2), height(0); with != without+2*inst.visuals.RolloverRowH || with == without {
		t.Fatalf("two rows make %v of %v at %v each", with, without, inst.visuals.RolloverRowH)
	}
	inst.visuals.RolloverRowH = 0
	if with, without := height(2), height(0); with != without {
		t.Fatalf("height %v with rows left out, want %v", with, without)
	}
}
