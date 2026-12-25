package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/icicle"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

func indexOf(t *testing.T, lay *icicle.Layout, label string) int {
	t.Helper()
	for i := range lay.Nodes {
		if lay.Nodes[i].Label == label {
			return i
		}
	}
	t.Fatalf("no node %q", label)
	return -1
}

// TestLabelStaysInTheVisiblePart: zoomed to a frame, its ancestors start left
// of the plot area, and a label at their own edge would not be seen.
func TestLabelStaysInTheVisiblePart(t *testing.T) {
	lay := mustLayout(t, icicle.Options{})
	s := newState(t, lay, Opts{})
	eval := &lay.Nodes[indexOf(t, lay, "eval")]
	f := linFrame(eval.X0, eval.X1, -3, 0, 10, 0, 360, 54)
	text, x, _, ok := s.labelFor(f, &lay.Nodes[indexOf(t, lay, "main")])
	if !ok || text != "main" || x != 10+labelPadPx {
		t.Errorf("root label = %q at %v (ok=%v), want it at the area's edge", text, x, ok)
	}

	// What is visible decides the room, not the whole frame.
	f = linFrame(eval.X0-0.5, eval.X0+17.5, -3, 0, 0, 0, 360, 54)
	parse := &lay.Nodes[indexOf(t, lay, "parse")]
	if text, _, _, ok = s.labelFor(f, parse); ok {
		t.Errorf("a frame with 10 px left in view got the label %q", text)
	}
}

func TestFrameTip(t *testing.T) {
	lay := mustLayout(t, icicle.Options{Unit: "ms"})
	s := newState(t, lay, Opts{clickZooms: true})
	i := indexOf(t, lay, "parse")
	n := &lay.Nodes[i]
	want := "parse\nin main\n9 ms\n50% of the whole\n2 ms of it its own (22.2%)\nClick to fit it to the width."
	if got := s.frameTip(i, 0, 18); got != want {
		t.Errorf("tip:\n%s\nwant:\n%s", got, want)
	}
	if got := s.frameTip(i, n.X0, n.X1); !strings.HasSuffix(got, "Click to see the whole tree again.") {
		t.Errorf("the frame that fills the axis says %q", got)
	}
	if got := s.frameTip(indexOf(t, lay, "main"), 0, 18); strings.Contains(got, "Click") {
		t.Errorf("the root fills the axis already, yet: %q", got)
	}
	got := s.frameTip(indexOf(t, lay, "lex"), 0, 18)
	if !strings.Contains(got, "44.4% of parse · 22.2% of the whole") {
		t.Errorf("shares missing from %q", got)
	}

	// A host that drives implot itself decides what a click does.
	s = newState(t, lay, Opts{FormatValue: func(v float64) string { return fmt.Sprintf("<%g>", v) }})
	if got := s.frameTip(i, 0, 18); strings.Contains(got, "Click") || !strings.Contains(got, "<9>") {
		t.Errorf("tip: %q", got)
	}
}

func TestFillsToWithinAPixel(t *testing.T) {
	if !fills(1.00001, 3, 1, 3) {
		t.Error("a sub-pixel difference is not a zoom")
	}
	if fills(1.1, 3, 1, 3) || fills(0, 0, 0, 0) {
		t.Error("another window, or an empty span, does not fill the axis")
	}
}

func TestZoomedBeforeTheFirstShow(t *testing.T) {
	var r Renderer
	if r.Zoomed() {
		t.Error("nothing drawn, nothing to go back from")
	}
	r.Draw(implot.NewDetached(), mustLayout(t, icicle.Options{}), Opts{})
	if r.Zoomed() {
		t.Error("Draw alone does not track the zoom")
	}
}
