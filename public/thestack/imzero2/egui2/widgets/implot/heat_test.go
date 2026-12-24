package implot

import (
	"image/color"
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
)

// An infinite sample, or a finite range whose span overflows, once gave a
// NaN bin index and panicked on counts[MinInt64].
func TestBinSamples_NonFinite(t *testing.T) {
	counts, lo, width, n := binSamples([]float64{0, 1, math.Inf(1), math.Inf(-1)}, 4, false)
	if n != 2 || lo != 0 || math.Abs(width-0.25) > 1e-12 {
		t.Errorf("Inf samples not dropped: n=%d lo=%v width=%v", n, lo, width)
	}
	sum := 0.0
	for _, cn := range counts {
		sum += cn
	}
	if sum != 2 {
		t.Errorf("counts sum %v, want 2", sum)
	}
	if counts, _, _, n = binSamples([]float64{-1e308, 1e308}, 4, false); n != 0 || counts != nil {
		t.Errorf("overflowing span: got n=%d counts=%v, want empty", n, counts)
	}
}

func TestBin2D_NonFinite(t *testing.T) {
	values, _, _, _, _, ok := bin2D([]float64{0, 1, math.Inf(1)}, []float64{0, 1, 0.5}, 2, 2)
	if !ok {
		t.Fatal("bin2D failed on finite pairs beside an Inf")
	}
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	if sum != 2 {
		t.Errorf("values sum %v, want 2", sum)
	}
	if _, _, _, _, _, ok = bin2D([]float64{-1e308, 1e308}, []float64{0, 1}, 4, 4); ok {
		t.Error("overflowing x span: want ok=false")
	}
}

// Histogram2D auto-ranges a degenerate Config per frame on a copy: the
// caller's Config stays degenerate, so a later frame with larger counts
// re-ranges rather than saturating at the first frame's maximum.
func TestHistogram2D_AutoRangeDoesNotMutateConfig(t *testing.T) {
	cm := &colormap.Config{Palette: []uint32{0x000000ff, 0xffffffff}}
	p := newTestPlot()
	p.Histogram2D("h", []float64{0, 1, 1}, []float64{0, 1, 1}, 2, 2, cm)
	if cm.DataMin != 0 || cm.DataMax != 0 {
		t.Fatalf("caller Config mutated: [%v,%v]", cm.DataMin, cm.DataMax)
	}
	p.Histogram2D("h2", []float64{0, 1, 1, 1, 1}, []float64{0, 1, 1, 1, 1}, 2, 2, cm)
	last := p.series[len(p.series)-1].heat.cm
	if last.DataMax != 4 {
		t.Errorf("second frame range max: got %v want 4", last.DataMax)
	}
}

// The texture is coloured from the values, the shape and the colormap, so a
// change of any of them has to change the signature that guards the cache.
func TestHeatSignature_CoversWhatThePixelsDependOn(t *testing.T) {
	const rows, cols = 100, 50
	values := make([]float64, rows*cols)
	for i := range values {
		values[i] = float64(i + 1)
	}
	base := func() heatFrame {
		return heatFrame{values: values, rows: rows, cols: cols, cm: colormap.NewConfig([]uint32{0x000000ff, 0xffffffff}, 1, 5000)}
	}
	ref := base()
	want := ref.signature(rows*cols, false, false)
	if same := base(); same.signature(rows*cols, false, false) != want {
		t.Fatal("equal declarations differ in signature")
	}
	if ref.signature(rows*cols, true, false) == want {
		t.Error("invertX: the signature did not change")
	}
	if ref.signature(rows*cols, false, true) == want {
		t.Error("invertY: the signature did not change")
	}
	symBase := base()
	symBase.cm.Scale = colormap.ScaleSymLogE
	symBase.cm.LinThresh = 1
	symOther := base()
	symOther.cm.Scale = colormap.ScaleSymLogE
	symOther.cm.LinThresh = 10
	if symBase.signature(rows*cols, false, false) == symOther.signature(rows*cols, false, false) {
		t.Error("symlog linthresh: the signature did not change")
	}
	for name, change := range map[string]func(h *heatFrame){
		"scale":      func(h *heatFrame) { h.cm.Scale = colormap.ScaleLogE },
		"data min":   func(h *heatFrame) { h.cm.DataMin = 2 },
		"data max":   func(h *heatFrame) { h.cm.DataMax = 10000 },
		"palette":    func(h *heatFrame) { h.cm.Palette = []uint32{0x000000ff, 0xff00ffff} },
		"stops":      func(h *heatFrame) { h.cm.Palette = []uint32{0x000000ff, 0xffffffff, 0xffffffff} },
		"bad":        func(h *heatFrame) { h.cm.BadColor = color.NRGBA{R: 255, A: 255} },
		"underflow":  func(h *heatFrame) { h.cm.UnderflowColor = color.NRGBA{R: 255, A: 255} },
		"overflow":   func(h *heatFrame) { h.cm.OverflowColor = color.NRGBA{R: 255, A: 255} },
		"bins":       func(h *heatFrame) { h.cm.Bins = 7 },
		"boundaries": func(h *heatFrame) { h.cm.Boundaries = []float64{1, 100, 1000, 5000} },
		"shape":      func(h *heatFrame) { h.rows, h.cols = cols, rows },
		"value":      func(h *heatFrame) { h.values = append([]float64{7}, values[1:]...) },
		"negated": func(h *heatFrame) {
			neg := make([]float64, len(values))
			for i, v := range values {
				neg[i] = -v
			}
			h.values = neg
		},
	} {
		h := base()
		change(&h)
		if h.signature(rows*cols, false, false) == want {
			t.Errorf("%s: the signature did not change", name)
		}
	}
}

func TestHeatCells_RefusesShapesItCannotDraw(t *testing.T) {
	values := make([]float64, 10)
	for _, shape := range [][2]int{{-1, 10}, {10, -1}, {-2, -5}, {0, 10}, {10, 0}, {2, 6}, {math.MaxInt, 4}} {
		h := heatFrame{values: values, rows: shape[0], cols: shape[1]}
		if n, ok := h.cells(); ok {
			t.Errorf("%d×%d over 10 values: accepted as %d cells", shape[0], shape[1], n)
		}
	}
	h := heatFrame{values: values, rows: 2, cols: 5}
	if n, ok := h.cells(); !ok || n != 10 {
		t.Errorf("2×5 over 10 values: %d, %v", n, ok)
	}
}
