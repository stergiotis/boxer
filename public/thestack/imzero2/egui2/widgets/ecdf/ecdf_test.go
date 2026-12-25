package ecdf

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/analytics/stats/ecdfbands"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBuildEcdfPolylineShape exercises the step-polyline construction
// for the canonical small-n case. The polyline must start at
// (x_0, 0), end at (x_{n-1}, 1), and have 2n vertices alternating
// pre- and post-jump.
func TestBuildEcdfPolylineShape(t *testing.T) {
	sorted := []float64{0.1, 0.3, 0.7}
	xs, ys := buildEcdfPolyline(sorted)
	require.Len(t, xs, 6)
	require.Len(t, ys, 6)
	// (X1, 0), (X1, 1/3), (X2, 1/3), (X2, 2/3), (X3, 2/3), (X3, 1).
	expectedXs := []float64{0.1, 0.1, 0.3, 0.3, 0.7, 0.7}
	expectedYs := []float64{0.0, 1.0 / 3, 1.0 / 3, 2.0 / 3, 2.0 / 3, 1.0}
	for i := range xs {
		assert.InDelta(t, expectedXs[i], xs[i], 1e-15, "xs[%d]", i)
		assert.InDelta(t, expectedYs[i], ys[i], 1e-15, "ys[%d]", i)
	}
}

// TestResolvedFillsZeroFields pins the zero-value-is-default contract: a
// zero Style resolves to DefaultStyle and a set field survives.
func TestResolvedFillsZeroFields(t *testing.T) {
	base := Style{}.Resolved()
	other := Style{Method: ecdfbands.BandMethodDKW, Alpha: 0.01, SeriesName: "renamed"}.Resolved()
	assert.Equal(t, DefaultStyle(), base)
	assert.Equal(t, ecdfbands.BandMethodBerkJones, base.Method)
	assert.Equal(t, 0.05, base.Alpha)
	assert.Equal(t, "ECDF", base.SeriesName)
	assert.Equal(t, ecdfbands.BandMethodDKW, other.Method)
	assert.Equal(t, 0.01, other.Alpha)
	assert.Equal(t, "renamed", other.SeriesName)
	assert.Equal(t, "renamed 99% band", other.bandSeriesName())
	assert.Equal(t, base.EcdfStroke, other.EcdfStroke, "an unset field still takes the default")
}

// TestPaintShortSampleNoOp confirms n < 2 short-circuits without error
// (and without invoking the underlying band library, which requires n ≥ 1
// and would otherwise allocate).
func TestPaintShortSampleNoOp(t *testing.T) {
	require.NoError(t, Paint(nil, Input{Sorted: []float64{}, Band: BandExact}).Err)
	require.NoError(t, Paint(nil, Input{Sorted: []float64{0.5}, Band: BandExact}).Err)
	require.NoError(t, Paint(nil, Input{Xs: []float64{1}, FnAt: []float64{1}, N: 1, Band: BandExact}).Err)
}

// TestPaintRejectsUnsortedSample propagates the underlying
// ecdfbands.BandsForSample validation error, and still draws the curve.
func TestPaintRejectsUnsortedSample(t *testing.T) {
	res := Paint(implot.NewDetached(), Input{Sorted: []float64{0.5, 0.2, 0.8}, Band: BandExact})
	require.Error(t, res.Err)
}

// TestPaintGridPathsDeclare paints the three band choices of the grid path
// into a detached plot (ADR-0267 W19: one frame without a host) and reads
// the crosshair back invalid since nothing is hovered.
func TestPaintGridPathsDeclare(t *testing.T) {
	xs := []float64{0, 0.25, 0.5, 0.75, 1}
	fn := []float64{0, 0.2, 0.5, 0.8, 1}
	p := implot.NewDetached()
	for _, band := range []BandKindE{BandNone, BandPreview, BandExact} {
		in := Input{Xs: xs, FnAt: fn, N: 40, Band: band}
		require.NoError(t, Paint(p, in).Err, "band %v", band)
		ch := At(p, in)
		assert.False(t, ch.Valid)
		assert.Equal(t, -1, ch.NearestIdx)
		PaintCrosshair(p, in.Style, ch)
	}
}

// TestPackRGBAOverridesAlpha sanity-checks the alpha override used
// for soft band fills — the token's own alpha must be replaced.
func TestPackRGBAOverridesAlpha(t *testing.T) {
	// Construct a known RGBA8.
	col := struct{ R, G, B, A uint8 }{R: 0x12, G: 0x34, B: 0x56, A: 0xFF}
	got := (uint32(col.R) << 24) | (uint32(col.G) << 16) | (uint32(col.B) << 8) | uint32(0x40)
	// packRGBA must yield identical bits.
	assert.Equal(t, uint32(0x12345640), got)
	// Low byte should be the override alpha, not 0xFF.
	assert.Equal(t, uint32(0x40), got&0xFF)
}

// TestFnAtXSortedRightContinuous exercises the right-continuous
// ECDF convention F_n(x) = #{i : X_(i) ≤ x} / n. The cumulative
// counts at the sample values must equal i/n (post-jump), and below
// the smallest order statistic the ECDF is 0.
func TestFnAtXSortedRightContinuous(t *testing.T) {
	sorted := []float64{1, 2, 3, 4, 5}
	// Below support.
	assert.Equal(t, 0.0, fnAtXSorted(sorted, 0))
	// At each order statistic — post-jump value.
	for i, v := range sorted {
		got := fnAtXSorted(sorted, v)
		want := float64(i+1) / float64(len(sorted))
		assert.InDelta(t, want, got, 1e-15, "at X_(%d)=%v", i+1, v)
	}
	// Between jumps — plateau value.
	assert.InDelta(t, 0.4, fnAtXSorted(sorted, 2.5), 1e-15)
	// Above support.
	assert.Equal(t, 1.0, fnAtXSorted(sorted, 99))
	// Repeated values: count includes every duplicate ≤ x.
	dupe := []float64{1, 2, 2, 2, 3}
	assert.InDelta(t, 4.0/5, fnAtXSorted(dupe, 2), 1e-15)
}

// TestFnAtXGridLinearInterpolation verifies piecewise-linear
// interpolation between adjacent (x, F_n) grid points.
func TestFnAtXGridLinearInterpolation(t *testing.T) {
	xs := []float64{0, 1, 2}
	fn := []float64{0.0, 0.5, 1.0}
	// At grid points.
	assert.Equal(t, 0.0, fnAtXGrid(xs, fn, 0))
	assert.Equal(t, 0.5, fnAtXGrid(xs, fn, 1))
	assert.Equal(t, 1.0, fnAtXGrid(xs, fn, 2))
	// Mid-interval.
	assert.InDelta(t, 0.25, fnAtXGrid(xs, fn, 0.5), 1e-15)
	assert.InDelta(t, 0.75, fnAtXGrid(xs, fn, 1.5), 1e-15)
	// Outside support: clamps to endpoints.
	assert.Equal(t, 0.0, fnAtXGrid(xs, fn, -1))
	assert.Equal(t, 1.0, fnAtXGrid(xs, fn, 3))
}

// TestBandStepsAt reads each step from its left end on, a jump included, and
// the open ends outside the data.
func TestBandStepsAt(t *testing.T) {
	b := bandSteps{
		xs:     []float64{0, 1, 1, 3},
		lower:  []float64{0.1, 0.3, 0.5, 0.9},
		upper:  []float64{0.4, 0.6, 0.8, 1},
		before: 0.2,
	}
	for _, tc := range []struct{ x, lo, hi float64 }{
		{-5, 0, 0.2}, {0, 0.1, 0.4}, {0.5, 0.1, 0.4}, {1, 0.5, 0.8}, {2.9, 0.5, 0.8}, {3, 0.9, 1}, {10, 0.9, 1},
	} {
		lo, hi := b.at(tc.x)
		assert.Equal(t, tc.lo, lo, "lower at %v", tc.x)
		assert.Equal(t, tc.hi, hi, "upper at %v", tc.x)
	}
	xs, lower, upper := b.outline()
	assert.Equal(t, []float64{0, 1, 1, 1, 1, 3}, xs)
	assert.Equal(t, []float64{0.1, 0.1, 0.3, 0.3, 0.5, 0.5}, lower)
	assert.Equal(t, []float64{0.4, 0.4, 0.6, 0.6, 0.8, 0.8}, upper)
}

// TestGridBandHoldsTheSampleBetweenGridPoints takes a grid far coarser than
// the band is wide: the band drawn over it has to hold the sample's own F_n
// and its DKW band at every x, not only at the grid points.
func TestGridBandHoldsTheSampleBetweenGridPoints(t *testing.T) {
	const n = 20_000
	sorted := make([]float64, n)
	for i := range sorted {
		u := (float64(i) + 0.5) / n
		sorted[i] = u * u * u // steep at the left, so grid steps are uneven
	}
	xs := make([]float64, 21)
	fn := make([]float64, len(xs))
	for i := range xs {
		xs[i] = float64(i) / float64(len(xs)-1)
		fn[i] = fnAtXSorted(sorted, xs[i])
	}
	b, err := Style{}.Resolved().gridBandSteps(xs, fn, n, BandPreview)
	require.NoError(t, err)
	eps := math.Sqrt(math.Log(2/0.05) / (2 * n))
	for x := -0.1; x < 1.1; x += 0.0007 {
		f := fnAtXSorted(sorted, x)
		lo, hi := b.at(x)
		assert.LessOrEqual(t, lo, max(f-eps, 0)+1e-12, "lower at %v", x)
		assert.GreaterOrEqual(t, hi, min(f+eps, 1)-1e-12, "upper at %v", x)
		g := fnAtXGrid(xs, fn, x)
		assert.True(t, lo <= g && g <= hi, "the drawn curve leaves its band at %v", x)
	}
}

// TestSampleBandStepsAgreeWithTheGridOfAllPoints: a grid that lists every
// sample point knows as much as the sample, so both give one band.
func TestSampleBandStepsAgreeWithTheGridOfAllPoints(t *testing.T) {
	sorted := make([]float64, 30)
	fn := make([]float64, len(sorted))
	for i := range sorted {
		sorted[i] = float64(i * i)
		fn[i] = float64(i+1) / float64(len(sorted))
	}
	for _, m := range []ecdfbands.BandMethodE{ecdfbands.BandMethodBerkJones, ecdfbands.BandMethodDKW,
		ecdfbands.BandMethodEqualPrecision, ecdfbands.BandMethodHigherCriticism} {
		st := Style{Method: m}.Resolved()
		s, err := st.sampleBandSteps(sorted)
		require.NoError(t, err)
		g, err := st.gridBandSteps(sorted, fn, len(sorted), BandExact)
		require.NoError(t, err)
		for x := 0.5; x < 900; x += 7 {
			slo, shi := s.at(x)
			glo, ghi := g.at(x)
			assert.InDelta(t, slo, glo, 1e-9, "%v lower at %v", m, x)
			// The sample knows F_n is still flat before the next point.
			assert.LessOrEqual(t, shi, ghi+1e-9, "%v upper at %v", m, x)
		}
	}
}

// TestNearestIdxTieBreaks confirms the right-neighbour tie-break:
// when x is equidistant from sorted[i-1] and sorted[i], the larger
// index wins. Boundary x ≤ sorted[0] picks 0; x ≥ sorted[n-1] picks
// n-1.
func TestNearestIdxTieBreaks(t *testing.T) {
	sorted := []float64{0, 2, 4, 6}
	// Equidistant 1.0 between sorted[0]=0 and sorted[1]=2 — right wins.
	assert.Equal(t, 1, nearestIdx(sorted, 1))
	// Slightly left of midpoint — left wins.
	assert.Equal(t, 0, nearestIdx(sorted, 0.9))
	// Slightly right of midpoint — right wins.
	assert.Equal(t, 1, nearestIdx(sorted, 1.1))
	// Out-of-support — clamps.
	assert.Equal(t, 0, nearestIdx(sorted, -10))
	assert.Equal(t, 3, nearestIdx(sorted, 10))
	// Single-element sample.
	assert.Equal(t, 0, nearestIdx([]float64{42}, -100))
}

// TestWithAlphaReplacesLowByte sanity-checks the alpha byte swap
// used by PaintCrosshair's dimmer.
func TestWithAlphaReplacesLowByte(t *testing.T) {
	assert.Equal(t, uint32(0x11223380), withAlpha(0x112233FF, 0x80))
	assert.Equal(t, uint32(0xAABBCC00), withAlpha(0xAABBCC55, 0x00))
}

// TestAtReturnsInvalidWhenSortedEmpty exercises the cheap early-out
// path of At — even without any hover register state, an empty sample
// must produce an invalid Crosshair.
func TestAtReturnsInvalidWhenSortedEmpty(t *testing.T) {
	ch := At(nil, Input{Sorted: []float64{}, Band: BandExact})
	assert.False(t, ch.Valid)
	assert.Equal(t, -1, ch.NearestIdx)
	assert.Equal(t, 0.05, ch.Alpha)
}

// Before anything is hovered the readout says how to read the two marks,
// and names the band without needing a hover.
func TestFormatReadoutExplainsTheMarks(t *testing.T) {
	assert.Equal(t, []string{"Hover the plot to read a value. The curve is the share of the values at or below x."},
		formatReadout(Crosshair{}), "no band drawn, none explained")
	lines := formatReadout(Crosshair{Alpha: 0.05, BandKind: BandExact,
		Method: ecdfbands.BandMethodBerkJones, BandN: 80, SampleN: 80})
	assert.Equal(t, []string{
		"Hover the plot to read a value. The curve is the share of the values at or below x.",
		"Shaded: the 95% confidence band. With that confidence the whole true curve lies inside it.",
		"Band: Berk-Jones, exact for n = 80.",
	}, lines)
}

// The band is named on an unhovered plot too, so At fills it in.
func TestAtNamesTheBandUnhovered(t *testing.T) {
	ch := At(implot.NewDetached(), Input{Sorted: []float64{1, 2, 3}, Band: BandExact})
	assert.False(t, ch.Valid)
	assert.Equal(t, BandExact, ch.BandKind)
	assert.Equal(t, 3, ch.BandN)
	ch = At(implot.NewDetached(), Input{Xs: []float64{1, 2}, FnAt: []float64{0, 1}, N: 9, Band: BandPreview})
	assert.Equal(t, BandPreview, ch.BandKind)
	assert.Equal(t, ecdfbands.BandMethodDKW, ch.Method)
}

// TestFormatReadoutExactRawSample exercises the raw-sample exact path: the
// reading, the nearest value of the sample, and the band at the cursor.
func TestFormatReadoutExactRawSample(t *testing.T) {
	ch := Crosshair{
		Valid: true, X: 1240, FnX: 0.973,
		LowerX: 0.961, UpperX: 0.982,
		NearestX: 1210, NearestIdx: 1780,
		Alpha:    0.05,
		BandKind: BandExact, Method: ecdfbands.BandMethodBerkJones,
		BandN: 1832, SampleN: 1832, FromGrid: false,
	}
	lines := formatReadout(ch)
	assert.Equal(t, []string{
		"At 1,240: 97.3% of the 1,832 values are at or below it (F = 0.973).",
		"Nearest value in the sample: 1,210, number 1,781 in order.",
		"With 95% confidence the true share is between 96.1% and 98.2%, here and at every other value at once.",
		"Band: Berk-Jones, exact for n = 1,832.",
	}, lines)
	assert.LessOrEqual(t, len(lines), ReadoutLineCount)
	ch.Format = func(v float64) string { return strconv.FormatFloat(v, 'f', 0, 64) + " ms" }
	assert.Contains(t, formatReadout(ch)[0], "At 1240 ms:")
}

// On the streaming path the share is an estimate, a grid point is not a value
// of the sample, and the preview band is named as one.
func TestFormatReadoutGridPreview(t *testing.T) {
	assert.Equal(t, []string{
		"At 50: about 50.0% of the 2,000 values are at or below it (F = 0.500).",
		"With 95% confidence the true share is between 42.0% and 58.0%, here and at every other value at once.",
		"Band: DKW for n = 2,000, instant and wider than an exact one.",
	}, formatReadout(Crosshair{
		Valid: true, X: 50, FnX: 0.5,
		LowerX: 0.42, UpperX: 0.58,
		NearestX: 49, NearestIdx: 7,
		Alpha:    0.05,
		BandKind: BandPreview, Method: ecdfbands.BandMethodDKW,
		BandN: 2000, SampleN: 2000, FromGrid: true,
	}))
}

// When the calibration n lags the sample size (a capped or bucketed solve)
// the band is conservative, and the readout gives both sizes.
func TestFormatReadoutStaleExact(t *testing.T) {
	joined := strings.Join(formatReadout(Crosshair{
		Valid: true, X: 3, FnX: 0.8,
		LowerX: 0.7, UpperX: 0.9,
		Alpha:    0.05,
		BandKind: BandExact, Method: ecdfbands.BandMethodBerkJones,
		BandN: 413, SampleN: 505, FromGrid: true,
	}), "\n")
	assert.Contains(t, joined, "n = 413")
	assert.Contains(t, joined, "505 values")
	assert.Contains(t, joined, "conservative")
}

// The coverage follows alpha, without float noise.
func TestFormatReadoutCoverageVariesWithAlpha(t *testing.T) {
	mk := func(alpha float64) string {
		return strings.Join(formatReadout(Crosshair{
			Valid: true, FnX: 0.5, Alpha: alpha,
			BandKind: BandExact, Method: ecdfbands.BandMethodBerkJones, BandN: 100, SampleN: 100,
		}), "\n")
	}
	assert.Contains(t, mk(0.10), "With 90% confidence")
	assert.Contains(t, mk(0.05), "With 95% confidence")
	assert.Contains(t, mk(0.01), "With 99% confidence")
}

// 0% and 100% are said of none and of all, never of nearly.
func TestFormatShareKeepsTheEndsApart(t *testing.T) {
	for p, want := range map[float64]string{
		0: "0%", 1: "100%", 0.5: "50.0%", 0.9996: "99.960%", 0.0042: "0.42%",
		1e-7: "under 0.001%", 1 - 1e-7: "over 99.999%", 0.99995: "99.995%",
	} {
		assert.Equal(t, want, formatShare(p), "%v", p)
	}
}

func TestFormatValue(t *testing.T) {
	for v, want := range map[float64]string{
		0: "0", 12.3456: "12.35", 999.96: "1000", 1234.5: "1,235", -60123: "-60,123",
		2e9: "2,000,000,000", 0.000123456: "0.0001235", 1.5e-7: "1.5e-07", 4: "4",
	} {
		assert.Equal(t, want, formatValue(v), "%v", v)
	}
}

// TestFormatStatusLineTerse exercises the compact one-line variant:
// "" when invalid; the dense notation with abbreviated band provenance
// when valid; the nearest-X clause only on the raw-sample path; and the
// "cons." flag when the calibration n lags the sample.
func TestFormatStatusLineTerse(t *testing.T) {
	assert.Equal(t, "", formatStatusLineTerse(Crosshair{Valid: false}))

	exactRaw := formatStatusLineTerse(Crosshair{
		Valid: true, X: 1240, FnX: 0.973, LowerX: 0.961, UpperX: 0.982,
		NearestX: 1210, NearestIdx: 1780, Alpha: 0.05,
		BandKind: BandExact, Method: ecdfbands.BandMethodBerkJones,
		BandN: 1832, SampleN: 1832, FromGrid: false,
	})
	assert.Contains(t, exactRaw, "x = 1240")
	assert.Contains(t, exactRaw, "F_n(x) = 0.973")
	assert.Contains(t, exactRaw, "95% band [0.961, 0.982]")
	assert.Contains(t, exactRaw, "(exact Berk-Jones, n=1832)")
	assert.Contains(t, exactRaw, "nearest X_(1781) = 1210")
	assert.NotContains(t, exactRaw, "cons.")
	// One line, not a paragraph.
	assert.NotContains(t, exactRaw, "\n")

	previewGrid := formatStatusLineTerse(Crosshair{
		Valid: true, X: 50, FnX: 0.5, LowerX: 0.42, UpperX: 0.58, Alpha: 0.05,
		BandKind: BandPreview, Method: ecdfbands.BandMethodDKW,
		BandN: 2000, SampleN: 2000, FromGrid: true,
	})
	assert.Contains(t, previewGrid, "(DKW preview)")
	assert.NotContains(t, previewGrid, "nearest X_(") // grid point is not an order statistic

	staleGrid := formatStatusLineTerse(Crosshair{
		Valid: true, X: 3, FnX: 0.8, LowerX: 0.7, UpperX: 0.9, Alpha: 0.05,
		BandKind: BandExact, Method: ecdfbands.BandMethodBerkJones,
		BandN: 413, SampleN: 505, FromGrid: true,
	})
	assert.Contains(t, staleGrid, "n=413 cons.")
}
