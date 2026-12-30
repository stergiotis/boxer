package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sankey"
)

// unitBox projects the unit box onto w×h pixels.
func unitBox(w, h float32) labelBox {
	return labelBox{
		pxX: func(v float64) float32 { return float32(v) * w },
		pxY: func(v float64) float32 { return h - float32(v)*h },
		x1:  w,
	}
}

func mustCompute(t *testing.T, d sankey.Diagram) *sankey.Layout {
	t.Helper()
	lay, err := sankey.Compute(d, sankey.Options{})
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}
	return lay
}

func labelNamed(s *state, prefix string) *nodeLabel {
	for i := range s.labels {
		if strings.HasPrefix(s.labels[i].name, prefix) {
			return &s.labels[i]
		}
	}
	return nil
}

func TestPlanLabelsCarryTheValueWhereItFits(t *testing.T) {
	lay := mustCompute(t, sankey.Diagram{
		Nodes: []sankey.Node{{ID: "coal"}, {ID: "power"}},
		Links: []sankey.Link{{Source: "coal", Target: "power", Value: 7}},
	})
	s := newState(lay, Opts{FormatValue: func(v float64) string { return fmt.Sprintf("%g TWh", v) }})
	s.planLabels(unitBox(600, 200))
	src, dst := labelNamed(s, "coal"), labelNamed(s, "power")
	if src == nil || dst == nil {
		t.Fatalf("labels: %+v", s.labels)
	}
	if src.value != "7 TWh" || dst.value != "7 TWh" {
		t.Errorf("values %q, %q", src.value, dst.value)
	}
	if src.x1 > dst.x0 {
		t.Errorf("labels from both sides of one gap overlap: %v > %v", src.x1, dst.x0)
	}
	// Less room: the value goes first, then the name is cut, never dropped
	// for being too long.
	s.planLabels(unitBox(120, 200))
	src = labelNamed(s, "c")
	if src == nil || src.value != "" {
		t.Fatalf("narrow: %+v", s.labels)
	}
	s.planLabels(unitBox(600, 200))
	if s = newState(lay, Opts{}); s.opts.FormatValue == nil {
		s.planLabels(unitBox(600, 200))
		if got := labelNamed(s, "coal"); got == nil || got.value != "" {
			t.Errorf("without a formatter a label is the name alone: %+v", got)
		}
	}
}

func TestPlanLabelsCutsLongNames(t *testing.T) {
	long := strings.Repeat("a long category name ", 10)
	lay := mustCompute(t, sankey.Diagram{
		Nodes: []sankey.Node{{ID: "a", Label: long}, {ID: "b"}, {ID: "c"}},
		Links: []sankey.Link{{Source: "a", Target: "b", Value: 1}, {Source: "b", Target: "c", Value: 1}},
	})
	s := newState(lay, Opts{})
	s.planLabels(unitBox(500, 200))
	got := labelNamed(s, "a long")
	if got == nil || !strings.HasSuffix(got.name, "…") {
		t.Fatalf("label: %+v", got)
	}
	if edge := float32(lay.Nodes[nodeIndex(lay, "b")].X0) * 500; got.x1 > edge {
		t.Errorf("the label ends at %v, past the next bars at %v", got.x1, edge)
	}
}

// TestPlanLabelsNeverOverlap: many small bars in one stage, where the largest
// keep their labels and the rest go without.
func TestPlanLabelsNeverOverlap(t *testing.T) {
	d := sankey.Diagram{Nodes: []sankey.Node{{ID: "src"}}}
	for i := range 40 {
		id := fmt.Sprintf("leaf%02d", i)
		d.Nodes = append(d.Nodes, sankey.Node{ID: id})
		d.Links = append(d.Links, sankey.Link{Source: "src", Target: id, Value: float64(1 + i)})
	}
	lay := mustCompute(t, d)
	s := newState(lay, Opts{})
	s.planLabels(unitBox(600, 300))
	if labelNamed(s, "leaf39") == nil {
		t.Error("the largest leaf has no label")
	}
	n := 0
	for i := range s.labels {
		if !strings.HasPrefix(s.labels[i].name, "leaf") {
			continue
		}
		n++
		for k := range i {
			if o := &s.labels[k]; strings.HasPrefix(o.name, "leaf") {
				if d := s.labels[i].y - o.y; d > -s.fontSize && d < s.fontSize {
					t.Errorf("%q and %q are %v px apart", s.labels[i].name, o.name, d)
				}
			}
		}
	}
	if n == 0 || n == 40 {
		t.Errorf("%d of 40 leaves labelled", n)
	}
}

// TestOneLabelOneHue: a category carried across stages keeps its colour.
func TestOneLabelOneHue(t *testing.T) {
	lay := mustCompute(t, sankey.Diagram{
		Mode: sankey.ModeAlluvial,
		Nodes: []sankey.Node{
			{ID: "free@0", Label: "free"}, {ID: "paid@0", Label: "paid", Order: 1},
			{ID: "paid@1", Label: "paid", Stage: 1}, {ID: "free@1", Label: "free", Stage: 1, Order: 1},
		},
		Links: []sankey.Link{
			{Source: "free@0", Target: "free@1", Value: 2}, {Source: "free@0", Target: "paid@1", Value: 1},
			{Source: "paid@0", Target: "paid@1", Value: 3},
		},
	})
	s := newState(lay, Opts{})
	col := func(id string) uint32 { return s.nodeCol[nodeIndex(lay, id)] }
	if col("free@0") != col("free@1") || col("paid@0") != col("paid@1") {
		t.Error("one label has two hues")
	}
	if col("free@0") == col("paid@0") {
		t.Error("two labels share a hue with the palette not used up")
	}
	if s.paletteRepeats != 0 || len(s.slots) != 2 || col("free@0") != styletokens.QualitativeCycle(0).AsHex() {
		t.Errorf("repeats %d, slots %v", s.paletteRepeats, s.slots)
	}
}

func TestTips(t *testing.T) {
	lay := mustCompute(t, sankey.Diagram{
		Unit:  "TWh",
		Nodes: []sankey.Node{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}},
		Links: []sankey.Link{
			{Source: "a", Target: "c", Value: 3}, {Source: "b", Target: "c", Value: 1},
			{Source: "c", Target: "d", Value: 2, Label: "losses not shown"},
		},
	})
	s := newState(lay, Opts{})
	for li := range lay.Links {
		if lay.Nodes[lay.Links[li].Source].ID != "a" {
			continue
		}
		want := "a → c\n3 TWh\n100% of what leaves a\n75% of what enters c\n75% of the total"
		if got := s.linkTip(li); got != want {
			t.Errorf("link tip:\n%s\nwant:\n%s", got, want)
		}
	}
	if got, want := s.nodeTip(nodeIndex(lay, "c")), "c\n4 TWh\n100% of the total\n4 TWh in, 2 TWh out"; got != want {
		t.Errorf("node tip:\n%s\nwant:\n%s", got, want)
	}
	if got := s.nodeTip(nodeIndex(lay, "a")); strings.Contains(got, " out") {
		t.Errorf("a source has one side: %q", got)
	}
}
