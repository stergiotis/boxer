package resample_test

import (
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/math/numerical/resample"
)

func BenchmarkM4_1M_Sorted(b *testing.B) {
	const n = 1_000_000
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := range n {
		xs[i] = float64(i)
		ys[i] = math.Sin(float64(i) * 0.001)
	}
	opts := resample.M4Options{
		ViewMin:      0,
		ViewMax:      float64(n - 1),
		WidthPx:      1000,
		AssumeSorted: true,
	}
	var dstX, dstY []float64
	// Warm scratch buffers.
	dstX, dstY, _ = resample.M4(xs, ys, opts, dstX, dstY)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		dstX, dstY, _ = resample.M4(xs, ys, opts, dstX, dstY)
	}
}

func BenchmarkM4_1M_AutoDetect(b *testing.B) {
	const n = 1_000_000
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := range n {
		xs[i] = float64(i)
		ys[i] = math.Sin(float64(i) * 0.001)
	}
	opts := resample.M4Options{
		ViewMin: 0,
		ViewMax: float64(n - 1),
		WidthPx: 1000,
	}
	var dstX, dstY []float64
	dstX, dstY, _ = resample.M4(xs, ys, opts, dstX, dstY)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		dstX, dstY, _ = resample.M4(xs, ys, opts, dstX, dstY)
	}
}

func TestM4ZeroAllocsSteadyState(t *testing.T) {
	const n = 50_000
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := range n {
		xs[i] = float64(i)
		ys[i] = math.Sin(float64(i) * 0.01)
	}
	for _, assumeSorted := range []bool{false, true} {
		opts := resample.M4Options{
			ViewMin:      1000,
			ViewMax:      40_000,
			WidthPx:      400,
			AssumeSorted: assumeSorted,
		}
		var dstX, dstY []float64
		dstX, dstY, _ = resample.M4(xs, ys, opts, dstX, dstY)
		allocs := testing.AllocsPerRun(20, func() {
			dstX, dstY, _ = resample.M4(xs, ys, opts, dstX, dstY)
		})
		if allocs != 0 {
			t.Fatalf("assumeSorted=%v allocated %v times/op in steady state", assumeSorted, allocs)
		}
	}
}

func FuzzM4(f *testing.F) {
	f.Add(float64(0), float64(100), 10, uint8(0), float64(1), float64(-5))
	f.Add(float64(-1e308), float64(1e308), 32, uint8(1), math.NaN(), math.Inf(1))
	f.Add(float64(1e-300), float64(1e300), 1, uint8(2), math.Inf(-1), float64(0))
	f.Fuzz(func(t *testing.T, vMin, vMax float64, widthPx int, mode uint8, injectA, injectB float64) {
		if widthPx < -4 || widthPx > 256 {
			return
		}
		const n = 64
		xs := make([]float64, n)
		ys := make([]float64, n)
		for i := range n {
			switch mode % 3 {
			case 0:
				xs[i] = float64(i) * 2.0
			case 1:
				xs[i] = math.Pow(10, -2+float64(i)*0.1)
			default:
				xs[i] = math.Cos(float64(i) * 0.3)
			}
			ys[i] = math.Sin(float64(i)) * 10
		}
		ys[17] = injectA
		xs[31] = injectB

		var fwd func(float64) float64
		if mode%3 == 1 {
			fwd = func(v float64) float64 {
				if !(v > 0) {
					return math.NaN()
				}
				return math.Log10(v)
			}
		}
		outX, outY, st := resample.M4(xs, ys, resample.M4Options{
			ViewMin:   vMin,
			ViewMax:   vMax,
			WidthPx:   widthPx,
			FwdX:      fwd,
			MinPoints: 4,
		}, nil, nil)
		if len(outX) != len(outY) {
			t.Fatalf("mismatched lengths: %d vs %d", len(outX), len(outY))
		}
		if st.OutputPoints != len(outX) {
			t.Fatalf("stats.OutputPoints=%d != len=%d", st.OutputPoints, len(outX))
		}
		if st.Resampled && len(outX) > n {
			t.Fatalf("resampled grew output: %d > %d", len(outX), n)
		}
		if st.Resampled {
			for i := range outX {
				if math.IsInf(outX[i], 0) || math.IsInf(outY[i], 0) {
					t.Fatalf("non-finite Inf leaked at %d: (%v, %v)", i, outX[i], outY[i])
				}
				if math.IsNaN(outX[i]) != math.IsNaN(outY[i]) {
					t.Fatalf("half-NaN sentinel at %d: (%v, %v)", i, outX[i], outY[i])
				}
			}
		}
	})
}
