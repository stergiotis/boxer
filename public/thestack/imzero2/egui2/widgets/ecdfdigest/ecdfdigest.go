// Package ecdfdigest bridges a boxer tdigest.TDigest to the ecdf painter
// helper (ADR-0267, ADR-0430 §SD5). The helper itself accepts an explicit
// (Xs, FnAt, N) grid on its Input; this package builds that grid from a
// streaming sketch in one call.
//
// Sketch-bias caveat: a t-digest is a lossy quantile sketch whose interior
// interpolation error is not accounted for by finite-sample i.i.d. ECDF
// confidence bands. Bands painted from a digest therefore quantify sampling
// variability at the reported count N, not sketch approximation error, and do
// not carry exact finite-sample simultaneous coverage guarantees.
//
// Kept in its own package so the ecdf widget remains import-free of
// the tdigest dependency. Callers that already pull in tdigest for
// other purposes can opt into the bridge by importing this package;
// callers that build the grid from a different sketch (Greenwald-
// Khanna, HDR histogram, anything with a CDF accessor) can compose
// the equivalent themselves in a few lines.
package ecdfdigest

import (
	"github.com/stergiotis/boxer/public/analytics/stats/tdigest"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/ecdf"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// PaintDigest paints the ECDF and the confidence band in.Band names for
// the data summarised by digest, with in.Style; in's own sample fields are
// ignored. The visualisation grid is uniform across [digest.Min(),
// digest.Max()] with gridN samples (gridN ≥ 2). The band's calibration
// depends on the total observation count digest.Count(), not on gridN.
// Because digest is a lossy sketch, the band reflects sampling variability
// at N rather than exact finite-sample coverage (see package doc).
//
// The caller passes its open *implot.Plot (between Begin and End).
// Result.Err reports gridN < 2, a nil or empty digest, or a collapsed
// support (Min ≥ Max — every observation identical), and nothing is
// painted then.
func PaintDigest(p *implot.Plot, in ecdf.Input, digest *tdigest.TDigest, gridN int) (res ecdf.Result) {
	if digest == nil {
		res.Err = eh.Errorf("nil digest")
		return
	}
	if gridN < 2 {
		res.Err = eb.Build().Int("gridN", gridN).Errorf("gridN must be at least 2")
		return
	}
	n := digest.Count()
	if n <= 0 {
		res.Err = eh.Errorf("digest is empty (Count == 0)")
		return
	}
	xmin := digest.Min()
	xmax := digest.Max()
	if !(xmax > xmin) {
		res.Err = eb.Build().Float64("min", xmin).Float64("max", xmax).Errorf("digest support collapsed; the band is degenerate")
		return
	}
	in.Sorted = nil
	in.Xs, in.FnAt = BuildDigestGrid(digest, gridN)
	in.N = int(n)
	return ecdf.Paint(p, in)
}

// BuildDigestGrid samples a uniform x-grid over [digest.Min(),
// digest.Max()] of length gridN and evaluates the digest's CDF at
// each point. Returned slices are freshly allocated and aligned by
// index. Useful when the caller wants the grid in hand (e.g. for a
// custom paint path) rather than going through PaintDigest.
//
// gridN < 2 is clamped to 2 to keep the API total without an error
// path; callers worried about edge cases should validate gridN
// upstream. For skewed or heavy-tailed distributions prefer
// [BuildDigestQuantileGrid] so vertices concentrate where the mass lives.
func BuildDigestGrid(digest *tdigest.TDigest, gridN int) (xs, fn []float64) {
	if digest == nil || digest.Count() == 0 {
		return nil, nil
	}
	return BuildDigestGridRange(digest, gridN, digest.Min(), digest.Max())
}

// BuildDigestGridRange is BuildDigestGrid restricted to an explicit
// x-window [lo, hi]: it samples a uniform grid of length gridN across
// [lo, hi] (not the digest's full support) and evaluates the digest's
// CDF at each point. This is how a caller concentrates grid resolution
// in a visible body after clipping a long tail (ADR-0093) — the uniform
// full-range grid wastes most of its points in a flat tail, leaving the
// informative body coarse. The CDF values still come from the whole digest, so
// F_n(hi) reflects the true fraction at or below the cutoff (≈ the cutoff
// quantile) rather than 1; the band's calibration likewise depends on the
// total observation count, not on this window.
//
// lo / hi are used as given (caller computes them, e.g. from quantiles);
// when hi ≤ lo the window collapses and every grid point lands at lo
// (step 0) — callers should pass a non-degenerate window. gridN < 2 is
// clamped to 2.
func BuildDigestGridRange(digest *tdigest.TDigest, gridN int, lo, hi float64) (xs, fn []float64) {
	if digest == nil || digest.Count() == 0 {
		return nil, nil
	}
	if gridN < 2 {
		gridN = 2
	}
	xs = make([]float64, gridN)
	fn = make([]float64, gridN)
	if !(hi > lo) {
		f := digest.CDF(lo)
		for i := range xs {
			xs[i] = lo
			fn[i] = f
		}
		return
	}
	// Divide before subtracting so extreme opposite-sign bounds (e.g. [-1e308, 1e308])
	// cannot overflow hi - lo to +Inf; pin endpoints explicitly to avoid rounding past hi.
	denom := float64(gridN - 1)
	step := hi/denom - lo/denom
	for i := range xs {
		var x float64
		switch i {
		case 0:
			x = lo
		case gridN - 1:
			x = hi
		default:
			x = lo + step*float64(i)
			if x < xs[i-1] {
				x = xs[i-1]
			}
			if x > hi {
				x = hi
			}
		}
		xs[i] = x
		fn[i] = digest.CDF(x)
	}
	return
}

// BuildDigestQuantileGrid samples a quantile-spaced grid of length gridN
// across [digest.Min(), digest.Max()] by querying digest.Quantile at uniform
// probabilities q ∈ [0, 1] and evaluating digest.CDF at each resulting x.
// Unlike [BuildDigestGrid], vertices follow the probability mass rather than
// wasting points across empty tails of skewed or heavy-tailed distributions.
//
// Returns nil slices when digest is nil or empty. gridN < 2 is clamped to 2.
// Returned xs and fn are guaranteed non-decreasing. Note the package-level
// sketch-bias caveat when forwarding this grid to ecdfbands.
func BuildDigestQuantileGrid(digest *tdigest.TDigest, gridN int) (xs, fn []float64) {
	if digest == nil || digest.Count() == 0 {
		return nil, nil
	}
	if gridN < 2 {
		gridN = 2
	}
	xs = make([]float64, gridN)
	fn = make([]float64, gridN)
	xmin := digest.Min()
	xmax := digest.Max()
	denom := float64(gridN - 1)
	for i := range xs {
		var x float64
		switch i {
		case 0:
			x = xmin
		case gridN - 1:
			x = xmax
		default:
			x = digest.Quantile(float64(i) / denom)
			if x < xs[i-1] {
				x = xs[i-1]
			}
			if x > xmax {
				x = xmax
			}
		}
		xs[i] = x
		fn[i] = digest.CDF(x)
		if i > 0 && fn[i] < fn[i-1] {
			fn[i] = fn[i-1]
		}
	}
	return
}
