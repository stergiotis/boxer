package treemap

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap/layout"
)

func hoverTestMap(t *testing.T, opts Options) (tm *Treemap, root, dir *layout.Node) {
	t.Helper()
	root, dir = renderTestTree()
	tm = New(c.NewWidgetIdStack(), "t", root, opts)
	tm.Render(400, 300)
	return
}

func cellOf(t *testing.T, tm *Treemap, name string) *cellDesc {
	t.Helper()
	for i := range tm.cells {
		if tm.cells[i].node.Name == name {
			return &tm.cells[i]
		}
	}
	t.Fatalf("no cell for %q", name)
	return nil
}

func lines(v float64) string { return fmt.Sprintf("%g lines", v) }

func TestCellTip(t *testing.T) {
	t.Cleanup(egui2test.Install())
	tm, _, _ := hoverTestMap(t, Options{FormatValue: lines})

	got := tm.cellTip(cellOf(t, tm, "a"))
	want := "a\nin root › dir\n3 lines\n75% of dir · 50% of root\nClick to look inside dir."
	if got != want {
		t.Errorf("preview cell:\n%s\nwant:\n%s", got, want)
	}
	if got = tm.cellTip(cellOf(t, tm, "c")); strings.Contains(got, "Click") {
		t.Errorf("a leaf of the level in view opens nothing, yet: %q", got)
	}

	// Leaf clicks belong to the host, so the tip promises nothing about them.
	tm, _, _ = hoverTestMap(t, Options{LeafClickSensing: true})
	got = tm.cellTip(cellOf(t, tm, "a"))
	if strings.Contains(got, "Click") {
		t.Errorf("tip speaks for the host's leaf click: %q", got)
	}
	// Without a formatter or a cell label there is no unit to write.
	if strings.Contains(got, "3") {
		t.Errorf("tip guessed a unit: %q", got)
	}
}

// Over live data the figures of a tooltip change while the pointer rests on its
// cell; the tooltip has to stay the same one, or it fades out and in each time.
func TestTipKeyOutlivesItsFigures(t *testing.T) {
	t.Cleanup(egui2test.Install())
	tm, _, _ := hoverTestMap(t, Options{FormatValue: lines})
	d := cellOf(t, tm, "a")
	d.node.Size = 5
	wide := tm.cellTip(d)
	key := tm.tipKey(d, wide)
	d.node.Size = 3
	narrow := tm.cellTip(d)
	if len(narrow) >= len(wide) {
		t.Fatalf("the text did not become shorter: %q, %q", wide, narrow)
	}
	for _, tip := range []string{narrow, wide, narrow} {
		if got := tm.tipKey(d, tip); got != key {
			t.Errorf("%q moved the key from %q to %q", tip, key, got)
		}
	}
	if tm.tipKey(d, wide+" and a line longer than all of the others were") == key {
		t.Error("a longer text keeps the narrower tooltip")
	}
	if tm.tipKey(cellOf(t, tm, "c"), wide) == key {
		t.Error("two cells share a key")
	}
	if got := tm.tipKey(d, narrow); got == key {
		t.Error("a cell the pointer came back to keeps the width of its last visit")
	}
}

func TestSharesTextOfASelfCell(t *testing.T) {
	leaf := &layout.Node{Name: "leaf", Size: 6}
	box := &layout.Node{Name: "box", Size: 2, Children: []*layout.Node{leaf}}
	root := &layout.Node{Name: "root", Children: []*layout.Node{box, {Name: "rest", Size: 8}}}
	path := []*layout.Node{root, box}
	if got := sharesText(path, 2); got != "25% of box · 12.5% of root" {
		t.Errorf("own size: %q", got)
	}
	if got := sharesText(path, 8); got != "50% of root" {
		t.Errorf("total: %q", got)
	}
}

func TestPercentKeepsTheEndsApart(t *testing.T) {
	for share, want := range map[float64]string{
		0: "0%", 0.0001: "under 0.1%", 0.125: "12.5%", 0.5: "50%", 0.99999: "over 99.9%", 1: "100%",
	} {
		if got := percent(share); got != want {
			t.Errorf("percent(%v) = %q, want %q", share, got, want)
		}
	}
}

func TestStatusText(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager
	tm, _, dir := hoverTestMap(t, Options{FormatValue: lines})
	if got := tm.statusText(); got != "2 items, 6 lines in total · click a box to look inside" {
		t.Errorf("root: %q", got)
	}
	var flags c.ResponseFlagsE
	sm.ScriptResponse(widgethandle.WidgetHandle(cellOf(t, tm, "a").handle), flags.SetHovered())
	if got := tm.statusText(); got != "a — 3 lines · 75% of dir · 50% of root" {
		t.Errorf("hovered: %q", got)
	}
	sm.ScriptReset()
	if err := tm.DrillTo(dir); err != nil {
		t.Fatal(err)
	}
	if got := tm.statusText(); got != "2 items, 4 lines in total · click a name in the path to go back" {
		t.Errorf("drilled: %q", got)
	}
}

// TestTooSmallIsCounted: a cell under the smallest size leaves the picture,
// so the frame says how many did.
func TestTooSmallIsCounted(t *testing.T) {
	t.Cleanup(egui2test.Install())
	root := &layout.Node{Name: "root", Children: []*layout.Node{
		{Name: "big", Size: 1e9}, {Name: "x", Size: 1}, {Name: "y", Size: 1},
	}}
	tm := New(c.NewWidgetIdStack(), "t", root, Options{})
	if ev := tm.Render(400, 300); ev.TooSmall != 2 {
		t.Fatalf("TooSmall = %d, want 2", ev.TooSmall)
	}
	if got := tm.statusText(); !strings.Contains(got, "2 too small to draw") {
		t.Errorf("status: %q", got)
	}
}

func TestCrumbFold(t *testing.T) {
	var path []*layout.Node
	for i := range 6 {
		path = append(path, &layout.Node{Name: fmt.Sprintf("level-%d-name", i)})
	}
	if got := crumbFold(path, 5000, 14); got != -1 {
		t.Errorf("a path that fits folds at %d", got)
	}
	prev := 0
	for _, w := range []float32{800, 600, 400, 100} {
		got := crumbFold(path, w, 14)
		if got < prev || got < 1 || got > len(path)-2 {
			t.Errorf("width %v folds at %d after %d", w, got, prev)
		}
		prev = got
	}
	if prev != len(path)-2 {
		t.Errorf("the narrowest bar folds at %d, want everything between the ends", prev)
	}
	if got := crumbFold(path[:3], 10, 14); got != -1 {
		t.Errorf("three levels have one between the ends, which folding would not shorten: %d", got)
	}
}

func TestCutRunes(t *testing.T) {
	if got, cut := cutRunes("äöü", 3); got != "äöü" || cut {
		t.Errorf("got %q %v", got, cut)
	}
	if got, cut := cutRunes("äöüß", 3); got != "äö…" || !cut {
		t.Errorf("got %q %v", got, cut)
	}
}
