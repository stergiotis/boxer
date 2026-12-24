package density2d_test

import (
	"math"
	"math/rand"
	"testing"

	"github.com/stergiotis/boxer/public/math/numerical/density2d"
)

func BenchmarkDensity2dAggregateRasterize_500k(b *testing.B) {
	const n = 500_000
	rng := rand.New(rand.NewSource(42))
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := range n {
		xs[i] = rng.NormFloat64()
		ys[i] = rng.NormFloat64()
	}
	pal := make([]uint32, 256)
	for i := range pal {
		v := uint32(i)
		pal[i] = (v << 24) | (v << 16) | (v << 8) | 0xff
	}
	opts := density2d.Options{
		Width:        600,
		Height:       400,
		XMin:         -4,
		XMax:         4,
		YMin:         -4,
		YMax:         4,
		Transfer:     density2d.TransferEqHist,
		SpreadRadius: -1,
	}
	var g density2d.Grid
	var pix []uint32
	density2d.Aggregate(xs, ys, nil, opts, &g)
	pix, _ = density2d.Rasterize(&g, pal, opts, pix)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		density2d.Aggregate(xs, ys, nil, opts, &g)
		pix, _ = density2d.Rasterize(&g, pal, opts, pix)
	}
}

func BenchmarkDensity2dCategorical_300k(b *testing.B) {
	const n = 300_000
	rng := rand.New(rand.NewSource(99))
	xs := make([]float64, n)
	ys := make([]float64, n)
	cats := make([]uint8, n)
	for i := range n {
		xs[i] = rng.NormFloat64()
		ys[i] = rng.NormFloat64()
		cats[i] = uint8(i % 4)
	}
	pal := []uint32{0xe69f00ff, 0x56b4e9ff, 0x009e73ff, 0xcc79a7ff}
	opts := density2d.Options{
		Width:        600,
		Height:       400,
		XMin:         -4,
		XMax:         4,
		YMin:         -4,
		YMax:         4,
		Transfer:     density2d.TransferEqHist,
		SpreadRadius: -1,
	}
	var g density2d.Grid
	var pix []uint32
	pix, _ = g.AggregateCategorical(xs, ys, cats, pal, opts, pix)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pix, _ = g.AggregateCategorical(xs, ys, cats, pal, opts, pix)
	}
}

func FuzzDensity2d(f *testing.F) {
	f.Add(16, 12, -10.0, 10.0, -5.0, 5.0, uint8(0), uint8(0), -1, 0.14, 1.0, math.NaN())
	f.Add(1, 1, -1e308, 1e308, -1e308, 1e308, uint8(1), uint8(3), 2, 0.0, 1e308, -1e308)
	f.Add(8, 8, 1e-6, 1e6, -1e6, 1e6, uint8(2), uint8(1), 0, -0.5, math.Inf(1), 0.0)
	f.Fuzz(func(t *testing.T, w, h int, x0, x1, y0, y1 float64, redB, trB uint8, spread int, minT, zA, zB float64) {
		if w < -2 || w > 64 || h < -2 || h > 64 {
			return
		}
		if spread < -3 || spread > 8 {
			return
		}
		xs := []float64{x0, x1, 0, -1, 1, 0.5, math.NaN(), math.Inf(1)}
		ys := []float64{y0, y1, 0, 1, -1, 0.5, 0, math.Inf(-1)}
		zs := []float64{zA, zB, 0, -1, 1, 2, zA, zB}
		cats := []uint8{0, 1, 2, 0, 1, 2, 0, 1}
		pal := []uint32{0x112233ff, 0xaabbccff, 0xffeeddff}
		var fwdX func(float64) float64
		if trB&4 != 0 {
			fwdX = func(v float64) float64 {
				if !(v > 0) {
					return math.NaN()
				}
				return math.Log10(v)
			}
		}
		opts := density2d.Options{
			Width:        w,
			Height:       h,
			XMin:         x0,
			XMax:         x1,
			YMin:         y0,
			YMax:         y1,
			FwdX:         fwdX,
			InvertX:      redB&8 != 0,
			InvertY:      trB&8 != 0,
			Reduce:       density2d.ReduceE(redB % 5),
			Transfer:     density2d.TransferE(trB % 4),
			SpreadRadius: spread,
			MinPaletteT:  minT,
		}
		var g density2d.Grid
		density2d.Aggregate(xs, ys, zs, opts, &g)
		if g.Width > 0 && g.Height > 0 {
			if g.Stats.TotalPoints != g.Stats.VisiblePoints+g.Stats.InvalidPoints+g.Stats.OutOfViewPoints {
				t.Fatalf("point accounting mismatch: %+v", g.Stats)
			}
		}
		pix, _ := density2d.Rasterize(&g, pal, opts, nil)
		if g.Width > 0 && g.Height > 0 && len(pix) != g.Width*g.Height {
			t.Fatalf("pix len %d != %d", len(pix), g.Width*g.Height)
		}
		cpix, cst := g.AggregateCategorical(xs, ys, cats, pal, opts, pix)
		if g.Width > 0 && g.Height > 0 {
			if len(cpix) != g.Width*g.Height {
				t.Fatalf("cat pix len %d != %d", len(cpix), g.Width*g.Height)
			}
			if cst.TotalPoints != cst.VisiblePoints+cst.InvalidPoints+cst.OutOfViewPoints {
				t.Fatalf("cat accounting mismatch: %+v", cst)
			}
		}
	})
}
