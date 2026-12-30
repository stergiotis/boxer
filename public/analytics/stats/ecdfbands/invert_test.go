package ecdfbands

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInversionSelfConsistency verifies that for every band family,
// the c returned by the bisection produces a crossing probability
// within 1e-6 of the target 1 - α. This is the operative correctness
// statement of the inversion layer — independent of any external
// reference table.
func TestInversionSelfConsistency(t *testing.T) {
	methods := []BandMethodE{
		BandMethodBerkJones,
		BandMethodDKW,
		BandMethodEqualPrecision,
		BandMethodHigherCriticism,
	}
	for _, method := range methods {
		for _, n := range []int{10, 25, 50} {
			for _, alpha := range []float64{0.01, 0.05, 0.10} {
				c, lower, upper, err := criticalValueAndBands(n, alpha, method, CrossingAlgorithmMoscovich)
				require.NoError(t, err, "method=%d n=%d α=%v", method, n, alpha)
				p, err := CrossingProbability(lower, upper, CrossingAlgorithmMoscovich)
				require.NoError(t, err)
				assert.InDelta(t, 1-alpha, p, 1e-6,
					"method=%d n=%d α=%v: c=%v P=%v target=%v",
					method, n, alpha, c, p, 1-alpha)
			}
		}
	}
}

// TestKSReferenceCriticalValues verifies the DKW/KS family against
// classical published critical values. We compare to the
// Smirnov/Massey/Lilliefors tabulations of d_n at α = 0.05 and
// α = 0.01. Tolerance of 5e-3 absorbs the discretisation of the
// published tables (typically reported to 3 decimal places).
//
// References:
//
//   - Smirnov, N.V. (1948). "Table for estimating the goodness of fit
//     of empirical distributions." Ann. Math. Statist. 19, 279-281.
//   - Massey, F.J. (1951). "The Kolmogorov-Smirnov test for goodness
//     of fit." J. Amer. Statist. Assoc. 46, 68-78.
//   - Lilliefors, H.W. (1967). "On the Kolmogorov-Smirnov test for
//     normality with mean and variance unknown." JASA 62, 399-402.
func TestKSReferenceCriticalValues(t *testing.T) {
	type ref struct {
		n     int
		alpha float64
		d     float64
	}
	cases := []ref{
		{5, 0.05, 0.5633},
		{10, 0.05, 0.40925},
		{20, 0.05, 0.29408},
		{30, 0.05, 0.24170},
		{50, 0.05, 0.18841},
		{10, 0.01, 0.48893},
		{20, 0.01, 0.35241},
		{50, 0.01, 0.22657},
	}
	for _, r := range cases {
		c, _, _, err := criticalValueAndBands(r.n, r.alpha, BandMethodDKW, CrossingAlgorithmMoscovich)
		require.NoError(t, err, "n=%d α=%v", r.n, r.alpha)
		assert.InDelta(t, r.d, c, 5e-3,
			"KS critical value n=%d α=%v: want %v, got %v", r.n, r.alpha, r.d, c)
	}
}

// TestInversionCacheHit confirms repeated requests return identical
// results (no per-call recomputation visible in the c value) and that
// returned slices are independent copies — mutating one does not
// poison the cache.
func TestInversionCacheHit(t *testing.T) {
	c1, lo1, up1, err := criticalValueAndBands(20, 0.05, BandMethodBerkJones, CrossingAlgorithmMoscovich)
	require.NoError(t, err)
	c2, lo2, up2, err := criticalValueAndBands(20, 0.05, BandMethodBerkJones, CrossingAlgorithmMoscovich)
	require.NoError(t, err)
	assert.Equal(t, c1, c2, "cached c differs")
	assert.Equal(t, lo1, lo2)
	assert.Equal(t, up1, up2)

	// Mutate the first copy; the second must be untouched.
	lo1[0] = 999
	up1[5] = -999
	_, lo3, up3, err := criticalValueAndBands(20, 0.05, BandMethodBerkJones, CrossingAlgorithmMoscovich)
	require.NoError(t, err)
	assert.NotEqual(t, 999.0, lo3[0])
	assert.NotEqual(t, -999.0, up3[5])
}

// TestInversionAlphaQuantization shows that ε-differences in α below
// the 1e-9 quantization grid hit the same cache entry. Above the
// grid, distinct entries form.
func TestInversionAlphaQuantization(t *testing.T) {
	const n = 12
	c1, _, _, err := criticalValueAndBands(n, 0.05, BandMethodBerkJones, CrossingAlgorithmMoscovich)
	require.NoError(t, err)
	c2, _, _, err := criticalValueAndBands(n, 0.05+1e-12, BandMethodBerkJones, CrossingAlgorithmMoscovich)
	require.NoError(t, err)
	assert.Equal(t, c1, c2, "α + 1e-12 should hit the same cache entry")

	c3, _, _, err := criticalValueAndBands(n, 0.10, BandMethodBerkJones, CrossingAlgorithmMoscovich)
	require.NoError(t, err)
	assert.NotEqual(t, c1, c3, "α = 0.10 must be a distinct entry")
}

// TestInversionInvalidInputs asserts that out-of-range (n, α) reject.
func TestInversionInvalidInputs(t *testing.T) {
	cases := []struct {
		n     int
		alpha float64
		name  string
	}{
		{0, 0.05, "n=0"},
		{-5, 0.05, "negative n"},
		{20, 0, "alpha=0"},
		{20, 1, "alpha=1"},
		{20, -0.1, "negative alpha"},
		{20, 1.5, "alpha > 1"},
		{20, math.NaN(), "NaN alpha"},
	}
	for _, c := range cases {
		_, _, _, err := criticalValueAndBands(c.n, c.alpha, BandMethodBerkJones, CrossingAlgorithmMoscovich)
		assert.Error(t, err, c.name)
	}
}

// TestBJCriticalValueGrowsWithN walks BJ's critical value across n
// and verifies the asymptotic O(log log n) growth: not strictly
// monotone (tied or near-tied at adjacent n), but monotone in the
// asymptotic sense — c(100) > c(20) > c(5).
func TestBJCriticalValueGrowsWithN(t *testing.T) {
	cPrev := 0.0
	for _, n := range []int{5, 20, 100} {
		c, _, _, err := criticalValueAndBands(n, 0.05, BandMethodBerkJones, CrossingAlgorithmMoscovich)
		require.NoError(t, err)
		assert.Greater(t, c, cPrev, "BJ c non-monotone at n=%d", n)
		cPrev = c
	}
}

// TestMethodRanking probes the well-known relative tightness of the
// band families at a single configuration (n=50, α=0.05). All four
// families satisfy P(inside) ≈ 0.95 by construction; the bands
// themselves differ in shape. BJ and DKW are roughly comparable at
// p≈0.5; near the tails BJ is markedly tighter. We do not lock down
// a strict ordering — that would be brittle — but we verify the
// bands are within a sensible envelope of the DKW symmetric width.
func TestMethodRanking(t *testing.T) {
	const n = 50
	const alpha = 0.05

	widths := map[BandMethodE][]float64{}
	for _, method := range []BandMethodE{
		BandMethodBerkJones,
		BandMethodDKW,
		BandMethodEqualPrecision,
		BandMethodHigherCriticism,
	} {
		_, lower, upper, err := criticalValueAndBands(n, alpha, method, CrossingAlgorithmMoscovich)
		require.NoError(t, err)
		ws := make([]float64, n)
		for i := range n {
			ws[i] = upper[i] - lower[i]
		}
		widths[method] = ws
	}

	// At the centre p≈0.5 (i = n/2), all methods should give bands
	// of similar order of magnitude (within factor 3 of DKW).
	mid := n / 2
	dkwMid := widths[BandMethodDKW][mid]
	for method, ws := range widths {
		ratio := ws[mid] / dkwMid
		assert.Greater(t, ratio, 0.3, "method=%d too narrow at midpoint", method)
		assert.Less(t, ratio, 3.0, "method=%d too wide at midpoint", method)
	}
}

// TestInversionSmallSamples: every family has a band from the least n at
// which its statistic has a rank to look at. That is one for Berk-Jones and
// DKW, and two for the variance-weighted ones, whose last rank has no
// variance. DKW's bracket and the equal-precision trim both failed here.
func TestInversionSmallSamples(t *testing.T) {
	for method, least := range map[BandMethodE]int{
		BandMethodBerkJones: 1, BandMethodDKW: 1, BandMethodEqualPrecision: 2, BandMethodHigherCriticism: 2,
	} {
		for n := least; n <= 12; n++ {
			for _, alpha := range []float64{0.001, 0.01, 0.05, 0.10, 0.5} {
				_, lower, upper, err := criticalValueAndBands(n, alpha, method, CrossingAlgorithmAuto)
				if !assert.NoError(t, err, "%v n=%d α=%v", method, n, alpha) {
					continue
				}
				p, err := CrossingProbability(lower, upper, CrossingAlgorithmAuto)
				require.NoError(t, err)
				assert.InDelta(t, 1-alpha, p, 1e-6, "%v n=%d α=%v", method, n, alpha)
			}
		}
	}
}

// TestKSReferenceSmallSamples extends the KS table to the sizes the DKW
// bracket used to miss. At n = 1 the value is exact: 1 - α/2.
func TestKSReferenceSmallSamples(t *testing.T) {
	for _, r := range []struct {
		n        int
		alpha, d float64
	}{
		{1, 0.05, 0.975}, {2, 0.05, 0.84189}, {3, 0.05, 0.70760}, {4, 0.05, 0.62394},
		{1, 0.01, 0.995}, {2, 0.01, 0.92929}, {3, 0.01, 0.82900}, {4, 0.01, 0.73424}, {5, 0.01, 0.66853},
	} {
		c, _, _, err := criticalValueAndBands(r.n, r.alpha, BandMethodDKW, CrossingAlgorithmAuto)
		if assert.NoError(t, err, "n=%d α=%v", r.n, r.alpha) {
			assert.InDelta(t, r.d, c, 1e-4, "n=%d α=%v", r.n, r.alpha)
		}
	}
}

// TestBJCriticalValueOfOne: one draw is in the band with probability
// 1 - 2·exp(-c), so the critical value is ln(2/α).
func TestBJCriticalValueOfOne(t *testing.T) {
	for _, alpha := range []float64{0.01, 0.05, 0.5} {
		c, _, _, err := criticalValueAndBands(1, alpha, BandMethodBerkJones, CrossingAlgorithmAuto)
		require.NoError(t, err)
		assert.InDelta(t, math.Log(2/alpha), c, 1e-9, "α=%v", alpha)
	}
}

// TestInversionExtremeAlpha verifies adaptive bracketing across small n and
// extreme α levels (1e-12, 0.95).
func TestInversionExtremeAlpha(t *testing.T) {
	for _, method := range []BandMethodE{BandMethodDKW, BandMethodBerkJones} {
		for _, n := range []int{1, 2, 3, 4, 5} {
			for _, alpha := range []float64{1e-12, 0.05, 0.95} {
				_, lo, hi, err := criticalValueAndBands(n, alpha, method, CrossingAlgorithmMoscovich)
				require.NoError(t, err, "method=%s n=%d α=%v", method, n, alpha)
				p, err := CrossingProbability(lo, hi, CrossingAlgorithmMoscovich)
				require.NoError(t, err)
				assert.InDelta(t, 1-alpha, p, 1e-6, "method=%s n=%d α=%v", method, n, alpha)
			}
		}
	}
	for _, method := range []BandMethodE{BandMethodHigherCriticism, BandMethodEqualPrecision} {
		_, _, _, err := criticalValueAndBands(1, 0.05, method, CrossingAlgorithmMoscovich)
		assert.Error(t, err, "%s should fail at n=1", method)
		for _, n := range []int{2, 3, 5} {
			for _, alpha := range []float64{1e-6, 0.05, 0.95} {
				_, lo, hi, err := criticalValueAndBands(n, alpha, method, CrossingAlgorithmMoscovich)
				require.NoError(t, err, "%s n=%d α=%v", method, n, alpha)
				p, err := CrossingProbability(lo, hi, CrossingAlgorithmMoscovich)
				require.NoError(t, err)
				assert.InDelta(t, 1-alpha, p, 1e-6, "%s n=%d α=%v", method, n, alpha)
			}
		}
	}
}

// TestQuantizeAlphaTinyNoCollision ensures tiny Bonferroni-scale alphas
// do not collapse to 0 and collide in the cache.
func TestQuantizeAlphaTinyNoCollision(t *testing.T) {
	assert.NotEqual(t, quantizeAlpha(1e-12), quantizeAlpha(2e-12))
	assert.NotEqual(t, quantizeAlpha(1e-12), quantizeAlpha(1e-15))
	c1, _, _, err := criticalValueAndBands(10, 1e-12, BandMethodDKW, CrossingAlgorithmMoscovich)
	require.NoError(t, err)
	c2, _, _, err := criticalValueAndBands(10, 1e-15, BandMethodDKW, CrossingAlgorithmMoscovich)
	require.NoError(t, err)
	assert.Greater(t, c2, c1)
}

// TestLogMathEdgeCases checks NaN/+Inf propagation and binomKL precision near p ≈ q.
func TestLogMathEdgeCases(t *testing.T) {
	assert.True(t, math.IsNaN(logSumExpSlice([]float64{math.NaN()})))
	assert.True(t, math.IsNaN(logSumExpSlice([]float64{1.0, math.NaN()})))
	assert.True(t, math.IsInf(logSumExpSlice([]float64{1.0, math.Inf(1)}), 1))
	assert.True(t, math.IsNaN(logSumExpSlice([]float64{math.Inf(1), math.NaN()})))
	assert.True(t, math.IsInf(logSumExpPair(math.Inf(1), math.Inf(1)), 1))
	assert.True(t, math.IsNaN(logSumExpPair(math.NaN(), 0)))
	assert.True(t, math.IsInf(logPoissonPMF(5, math.Inf(1)), -1))

	// binomKL near p ≈ q must stay non-negative and match (p-q)^2 / (2*q*(1-q)).
	p := 0.5
	q := 0.5 + 1e-10
	got := binomKL(p, q)
	want := (p - q) * (p - q) / (2 * q * (1 - q))
	assert.GreaterOrEqual(t, got, 0.0)
	assert.InDelta(t, want, got, want*1e-6)
}
