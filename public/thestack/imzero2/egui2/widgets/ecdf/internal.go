package ecdf

import (
	"math"
	"sort"
	"strconv"

	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/analytics/stats/ecdfbands"
)

// buildEcdfPolyline returns the (xs, ys) vertices of the ECDF step
// polyline given a sorted sample. The polyline starts at
// (sorted[0], 0) — the bottom of the first jump — and ascends in
// 1/n increments, ending at (sorted[n-1], 1). 2n vertices total.
func buildEcdfPolyline(sorted []float64) (xs, ys []float64) {
	n := len(sorted)
	xs = make([]float64, 0, 2*n)
	ys = make([]float64, 0, 2*n)
	inv := 1.0 / float64(n)
	for i := range n {
		// Pre-jump: (X_(i+1), i/n).
		xs = append(xs, sorted[i])
		ys = append(ys, float64(i)*inv)
		// Post-jump: (X_(i+1), (i+1)/n).
		xs = append(xs, sorted[i])
		ys = append(ys, float64(i+1)*inv)
	}
	return
}

// fnAtXSorted returns F_n(x) for a sorted iid sample, using the
// right-continuous definition F_n(x) = #{ i : X_(i) ≤ x } / n. Two
// binary searches give the same answer in O(log n): SearchFloat64s
// places idx at the first sorted[idx] ≥ x; advancing past the
// repeated-x plateau yields the count of values ≤ x.
func fnAtXSorted(sorted []float64, x float64) float64 {
	n := len(sorted)
	if n < 1 {
		return 0
	}
	idx := sort.SearchFloat64s(sorted, x)
	for idx < n && sorted[idx] == x {
		idx++
	}
	return float64(idx) / float64(n)
}

// fnAtXGrid evaluates the grid-form ECDF at x via piecewise-linear
// interpolation, mirroring what egui_plot's PlotLine draws between
// adjacent (xs[i], fnAt[i]) vertices. Returns clamped endpoints
// outside the grid support.
func fnAtXGrid(xs, fnAt []float64, x float64) float64 {
	n := len(xs)
	if n < 1 {
		return 0
	}
	if x <= xs[0] {
		return fnAt[0]
	}
	if x >= xs[n-1] {
		return fnAt[n-1]
	}
	idx := sort.SearchFloat64s(xs, x)
	x0, x1 := xs[idx-1], xs[idx]
	y0, y1 := fnAt[idx-1], fnAt[idx]
	if x1 == x0 {
		return y0
	}
	return y0 + (y1-y0)*(x-x0)/(x1-x0)
}

// bandSteps is a confidence band on F as the step function it is drawn as and
// read from: lower[i] ≤ F(x) ≤ upper[i] for every x in [xs[i], xs[i+1]), with
// the last step open to the right. Left of xs[0] the band is [0, before].
type bandSteps struct {
	xs, lower, upper []float64
	before           float64
}

// sampleBandSteps is the exact band of a sorted sample.
func (st Style) sampleBandSteps(sorted []float64) (b bandSteps, err error) {
	s, err := ecdfbands.BandsForSample(sorted, st.Alpha, st.Method)
	if err != nil {
		return
	}
	_, upper, err := ecdfbands.QuantileBoundaries(len(sorted), st.Alpha, st.Method)
	if err != nil {
		return
	}
	return bandSteps{xs: s.Xs, lower: s.LowerCDF, upper: s.UpperCDF, before: upper[0]}, nil
}

// gridBandSteps is the band over a grid of known F_n values: DKW's closed form
// for BandPreview, the style's method otherwise.
func (st Style) gridBandSteps(xs, fnAt []float64, n int, band BandKindE) (b bandSteps, err error) {
	var g ecdfbands.GridBand
	if band == BandPreview {
		g, err = ecdfbands.DkwBandForGrid(xs, fnAt, n, st.Alpha)
	} else {
		g, err = ecdfbands.BandsForGrid(xs, fnAt, n, st.Alpha, st.Method)
	}
	if err != nil || len(g.Xs) == 0 {
		return
	}
	return stepsBetweenGridPoints(g.Xs, g.LowerCDF, g.UpperCDF), nil
}

// stepsBetweenGridPoints extends a band known at the grid points to every x.
// The grid does not say where between two points F_n rises, but F is monotone:
// it stays above the bound at the point on the left and below the one at the
// point on the right. Holding the left point's upper bound instead draws a band
// that the curve leaves once the band is narrower than the grid is coarse.
func stepsBetweenGridPoints(xs, lower, upper []float64) (b bandSteps) {
	n := len(xs)
	return bandSteps{xs: xs, lower: lower, upper: append(upper[1:n:n], 1), before: upper[0]}
}

// at returns the band at x.
func (b bandSteps) at(x float64) (lo, hi float64) {
	// The last step starting at or before x: at a jump F_n has its new value.
	i := sort.Search(len(b.xs), func(i int) bool { return b.xs[i] > x }) - 1
	if i < 0 {
		return 0, b.before
	}
	return b.lower[i], b.upper[i]
}

// outline returns the corners of the steps between the first and the last x,
// two per step, for a fill or a line through them.
func (b bandSteps) outline() (xs, lower, upper []float64) {
	n := max(len(b.xs)-1, 0)
	xs, lower, upper = make([]float64, 0, 2*n), make([]float64, 0, 2*n), make([]float64, 0, 2*n)
	for i := range n {
		xs = append(xs, b.xs[i], b.xs[i+1])
		lower = append(lower, b.lower[i], b.lower[i])
		upper = append(upper, b.upper[i], b.upper[i])
	}
	return
}

// nearestIdx returns the 0-based index of the order statistic
// closest to x in absolute value. Ties prefer the larger index
// (the right-hand neighbour). Caller must guarantee n ≥ 1.
func nearestIdx(sorted []float64, x float64) int {
	n := len(sorted)
	if n == 1 {
		return 0
	}
	idx := sort.SearchFloat64s(sorted, x)
	if idx == 0 {
		return 0
	}
	if idx >= n {
		return n - 1
	}
	if x-sorted[idx-1] < sorted[idx]-x {
		return idx - 1
	}
	return idx
}

// withAlpha replaces the alpha byte (low 8 bits) of an RGBA-packed
// uint32. Used to dim the ECDF stroke for the crosshair line so it
// reads as a secondary affordance rather than competing with the
// curve.
func withAlpha(packed uint32, alpha uint8) uint32 {
	return (packed &^ 0xFF) | uint32(alpha)
}

// formatShare prints a share of the values as a percentage with enough
// decimals to tell it from 0 and from 100: "100%" is every value.
func formatShare(p float64) string {
	switch d := min(p, 1-p); {
	case p <= 0:
		return "0%"
	case p >= 1:
		return "100%"
	case d >= 1e-2:
		return strconv.FormatFloat(p*100, 'f', 1, 64) + "%"
	case d >= 1e-3:
		return strconv.FormatFloat(p*100, 'f', 2, 64) + "%"
	case d >= 1e-5:
		return strconv.FormatFloat(p*100, 'f', 3, 64) + "%"
	case p < 0.5:
		return "under 0.001%"
	}
	return "over 99.999%"
}

// formatValue prints v with about four significant digits, whole from 1000
// up and with thousands separated; magnitudes a reader would count zeros of
// are left to the exponent form.
func formatValue(v float64) string {
	a := math.Abs(v)
	switch {
	case a >= 1e3 && a < 1e12:
		return humanize.Comma(int64(math.Round(v)))
	case a >= 1e-4 && a < 1e3:
		decimals := 3 - int(math.Floor(math.Log10(a)))
		s := strconv.FormatFloat(v, 'f', decimals, 64)
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			s = strconv.FormatFloat(f, 'f', -1, 64)
		}
		return s
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}
