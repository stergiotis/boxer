package finddivisions

import (
	"math"
	"testing"
)

func BenchmarkViewportSymLog(b *testing.B) {
	opts := SymLogViewportOptions{
		ViewportOptions: ViewportOptions{
			AxisLengthPx:  600,
			SpacingPx:     60,
			Weights:       ViewportDensityOnly,
			LabelExtentPx: 14,
			LabelGapPx:    4,
		},
	}
	var layout SymLogAxisLayout
	layout = ViewportSymLog(-1e6, 1e6, 1.0, opts, layout)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		layout = ViewportSymLog(-1e6, 1e6, 1.0, opts, layout)
	}
}

func FuzzViewportSymLog(f *testing.F) {
	f.Add(-1e5, 1e5, 1.0, 500.0, 60.0)
	f.Add(-1e308, 1e308, 1e-5, 500.0, 60.0)
	f.Add(-math.MaxFloat64, math.MaxFloat64, 1e-5, 500.0, 60.0)
	f.Add(10.0, 5000.0, 10.0, 400.0, 90.0)
	f.Add(-1.5, 1.5, 1.0, 300.0, 50.0)
	f.Add(math.NaN(), 10.0, 0.0, 400.0, 60.0)
	f.Add(-1e-12, 1e-12, 1e-15, 500.0, 60.0)
	f.Fuzz(func(t *testing.T, lo, hi, linthresh, axisPx, spacingPx float64) {
		if axisPx > 1e5 || spacingPx > 1e5 {
			return
		}
		// SymLogForward must always be finite and monotonic on finite inputs
		// because |linthresh * asinh(v / linthresh)| <= |v|.
		loFin := !math.IsNaN(lo) && !math.IsInf(lo, 0)
		hiFin := !math.IsNaN(hi) && !math.IsInf(hi, 0)
		if loFin {
			fwd := SymLogForward(lo, linthresh)
			if math.IsNaN(fwd) || math.IsInf(fwd, 0) {
				t.Fatalf("SymLogForward(%v, %v) = %v (must be finite)", lo, linthresh, fwd)
			}
			if hiFin {
				fwdHi := SymLogForward(hi, linthresh)
				if math.IsNaN(fwdHi) || math.IsInf(fwdHi, 0) {
					t.Fatalf("SymLogForward(%v, %v) = %v (must be finite)", hi, linthresh, fwdHi)
				}
				if lo < hi && fwd > fwdHi {
					t.Fatalf("SymLogForward not monotonic: f(%v)=%v > f(%v)=%v (lt=%v)", lo, fwd, hi, fwdHi, linthresh)
				}
			}
		}
		opts := SymLogViewportOptions{
			ViewportOptions: ViewportOptions{
				AxisLengthPx:  axisPx,
				SpacingPx:     spacingPx,
				Weights:       ViewportDensityOnly,
				LabelExtentPx: 12,
				LabelGapPx:    4,
			},
		}
		layout := ViewportSymLog(lo, hi, linthresh, opts, SymLogAxisLayout{})
		if len(layout.TickValues) != len(layout.TickLabels) {
			t.Fatalf("mismatched tick values/labels: %d vs %d", len(layout.TickValues), len(layout.TickLabels))
		}
		for i, v := range layout.TickValues {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("non-finite tick %v for [%v, %v] lt=%v", v, lo, hi, linthresh)
			}
			if i > 0 && !(v > layout.TickValues[i-1]) {
				t.Fatalf("ticks not strictly ascending: %v", layout.TickValues)
			}
		}
		minors := layout.MinorTicks(axisPx, 14, 1.5, nil)
		for _, m := range minors {
			if math.IsNaN(m) || math.IsInf(m, 0) {
				t.Fatalf("non-finite minor tick %v", m)
			}
		}
	})
}
