package ecdfbands

import (
	"math"
	"math/rand"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBandMethodString pins the human-readable display names used in
// status lines/legends, and the unknown-value fallback (never blanks).
func TestBandMethodString(t *testing.T) {
	assert.Equal(t, "Berk-Jones", BandMethodBerkJones.String())
	assert.Equal(t, "DKW", BandMethodDKW.String())
	assert.Equal(t, "equal-precision", BandMethodEqualPrecision.String())
	assert.Equal(t, "higher-criticism", BandMethodHigherCriticism.String())
	assert.Contains(t, BandMethodE(250).String(), "unknown")
}

var allMethods = []BandMethodE{BandMethodBerkJones, BandMethodDKW, BandMethodEqualPrecision, BandMethodHigherCriticism}

// TestBJBoundariesContainCentre verifies the structural invariant
// L_i ≤ i/n and H_i ≥ (i-1)/n: the band holds F_n on either side of the
// i-th order statistic.
func TestBJBoundariesContainCentre(t *testing.T) {
	for _, n := range []int{5, 20, 100} {
		lower := make([]float64, n)
		upper := make([]float64, n)
		rankBoundaries(berkJonesFamily{}, n, 2.5, lower, upper)
		for i := range n {
			p := float64(i+1) / float64(n)
			assert.LessOrEqual(t, lower[i], p, "n=%d i=%d", n, i)
			assert.GreaterOrEqual(t, upper[i], float64(i)/float64(n), "n=%d i=%d", n, i)
		}
	}
}

// TestBJBoundariesAreKLContours confirms that the bisection-derived
// edges lie exactly on the c/n KL level set: n · D(i/n ‖ q_l) = c
// and n · D((i-1)/n ‖ q_u) = c to ulp-level tolerance.
func TestBJBoundariesAreKLContours(t *testing.T) {
	for _, n := range []int{10, 50, 200} {
		for _, c := range []float64{0.5, 2.0, 5.0} {
			lower := make([]float64, n)
			upper := make([]float64, n)
			rankBoundaries(berkJonesFamily{}, n, c, lower, upper)
			target := c / float64(n)
			for i := range n {
				p := float64(i+1) / float64(n)
				if lower[i] > 0 {
					got := binomKL(p, lower[i])
					assert.InDelta(t, target, got, 1e-12,
						"lower n=%d i=%d c=%v: D(p ‖ q_l)=%v target=%v",
						n, i, c, got, target)
				}
				if upper[i] < 1 {
					got := binomKL(float64(i)/float64(n), upper[i])
					assert.InDelta(t, target, got, 1e-12,
						"upper n=%d i=%d c=%v: D(p ‖ q_u)=%v target=%v",
						n, i, c, got, target)
				}
			}
		}
	}
}

// TestBJBoundariesAreMonotone validates that lower and upper edges
// non-decrease in i — required by the Steck/Moscovich engines.
func TestBJBoundariesAreMonotone(t *testing.T) {
	for _, n := range []int{5, 20, 100, 500} {
		for _, c := range []float64{0.5, 2.0, 5.0} {
			lower := make([]float64, n)
			upper := make([]float64, n)
			rankBoundaries(berkJonesFamily{}, n, c, lower, upper)
			for i := 1; i < n; i++ {
				assert.LessOrEqual(t, lower[i-1], lower[i],
					"lower non-monotone n=%d c=%v at i=%d", n, c, i)
				assert.LessOrEqual(t, upper[i-1], upper[i],
					"upper non-monotone n=%d c=%v at i=%d", n, c, i)
			}
		}
	}
}

// TestBJBoundariesShrinkWithSmallerC ensures the band width is
// monotone-decreasing in c (smaller c → tighter band).
func TestBJBoundariesShrinkWithSmallerC(t *testing.T) {
	const n = 50
	lowerA := make([]float64, n)
	upperA := make([]float64, n)
	lowerB := make([]float64, n)
	upperB := make([]float64, n)
	rankBoundaries(berkJonesFamily{}, n, 5.0, lowerA, upperA)
	rankBoundaries(berkJonesFamily{}, n, 1.0, lowerB, upperB)
	for i := range n {
		assert.GreaterOrEqual(t, lowerB[i], lowerA[i],
			"smaller c should lift lower edge at i=%d", i)
		assert.LessOrEqual(t, upperB[i], upperA[i],
			"smaller c should drop upper edge at i=%d", i)
	}
}

// TestDKWBoundariesClosedForm checks the closed-form ε against
// the boundary positions emitted by dkwFamily.
func TestDKWBoundariesClosedForm(t *testing.T) {
	const n = 20
	const eps = 0.15
	lower := make([]float64, n)
	upper := make([]float64, n)
	rankBoundaries(dkwFamily{}, n, eps, lower, upper)
	for i := range n {
		p := float64(i+1) / float64(n)
		wantLo := math.Max(0, p-eps)
		wantHi := math.Min(1, p-1.0/float64(n)+eps)
		assert.InDelta(t, wantLo, lower[i], 1e-15, "DKW lower at i=%d", i)
		assert.InDelta(t, wantHi, upper[i], 1e-15, "DKW upper at i=%d", i)
	}
}

// TestBandFamilyDispatch routes every BandMethodE value to the right
// implementation, and rejects unknown values.
func TestBandFamilyDispatch(t *testing.T) {
	cases := map[BandMethodE]string{
		BandMethodBerkJones:       "berkjones",
		BandMethodDKW:             "dkw",
		BandMethodEqualPrecision:  "equalprecision",
		BandMethodHigherCriticism: "highercriticism",
	}
	for m, want := range cases {
		f := bandFamilyDispatch(m)
		require.NotNil(t, f, "method %d", m)
		assert.Equal(t, want, f.name())
	}
	assert.Nil(t, bandFamilyDispatch(BandMethodE(99)))
}

// TestEPBandIsTwoSided: the trimmed ranks carry no bound of their own, and
// must not take the bound from the ranks between them. The first rank's
// trivial upper edge used to spread over all of them.
func TestEPBandIsTwoSided(t *testing.T) {
	for _, n := range []int{3, 10, 100} {
		_, lower, upper, err := criticalValueAndBands(n, 0.05, BandMethodEqualPrecision, CrossingAlgorithmAuto)
		if !assert.NoError(t, err, "n=%d", n) {
			continue
		}
		assert.Less(t, upper[0], 1.0, "n=%d: no upper edge", n)
		assert.Greater(t, lower[n-1], 0.0, "n=%d: no lower edge", n)
		for i := 1; i < n; i++ {
			assert.LessOrEqual(t, lower[i-1], lower[i], "n=%d lower at %d", n, i)
			assert.LessOrEqual(t, upper[i-1], upper[i], "n=%d upper at %d", n, i)
		}
	}
}

// TestClampMonotoneKeepsTheAcceptanceRegion: for sorted values, passing the
// clamped edges has to mean the same as passing the edges given.
func TestClampMonotoneKeepsTheAcceptanceRegion(t *testing.T) {
	lower := []float64{0, 0.2, 0.1, 0.4, 0}
	upper := []float64{1, 0.6, 0.7, 0.65, 1}
	lo, hi := append([]float64(nil), lower...), append([]float64(nil), upper...)
	clampMonotone(lo, hi)
	inside := func(u, lo, hi []float64) bool {
		for i := range u {
			if u[i] < lo[i] || u[i] > hi[i] {
				return false
			}
		}
		return true
	}
	rnd := rand.New(rand.NewSource(1))
	accepted := 0
	for range 200_000 {
		u := make([]float64, len(lower))
		for i := range u {
			u[i] = rnd.Float64()
		}
		slices.Sort(u)
		want := inside(u, lower, upper)
		require.Equal(t, want, inside(u, lo, hi), "%v", u)
		if want {
			accepted++
		}
	}
	require.Greater(t, accepted, 1000)
}

// TestBandsCoverEveryX draws uniform samples and asks how often each entry
// point's band holds the CDF over the whole line: 1-α, within four standard
// errors. Just before an order statistic F_n still has the value it took at the
// one before, so the upper edge there has to reach the next one; looking at the
// sample points alone does not see that.
func TestBandsCoverEveryX(t *testing.T) {
	const n, k, alpha = 40, 20_000, 0.05
	xs, fnAt := make([]float64, n+1), make([]float64, n+1)
	for i := range xs {
		xs[i], fnAt[i] = float64(i), float64(i)/n
	}
	for _, method := range allMethods {
		grid, err := BandsForGrid(xs, fnAt, n, alpha, method)
		require.NoError(t, err)
		sample, err := BandsForSample(xs[1:], alpha, method)
		require.NoError(t, err)

		rnd := rand.New(rand.NewSource(7))
		u := make([]float64, n+2) // u[i] is the i-th order statistic
		u[n+1] = 1
		inGrid, inSample := 0, 0
		for range k {
			for i := 1; i <= n; i++ {
				u[i] = rnd.Float64()
			}
			slices.Sort(u[1 : n+1])
			okGrid, okSample := true, true
			for i := 0; i <= n; i++ { // the CDF runs from u[i] to u[i+1] while F_n = i/n
				okGrid = okGrid && grid.LowerCDF[i] <= u[i] && u[i+1] <= grid.UpperCDF[i]
				// The sample band has nothing to say left of the first value.
				okSample = okSample && (i == 0 || sample.LowerCDF[i-1] <= u[i] && u[i+1] <= sample.UpperCDF[i-1])
			}
			if okGrid {
				inGrid++
			}
			if okSample {
				inSample++
			}
		}
		tol := 4 * math.Sqrt(alpha*(1-alpha)/k)
		assert.InDelta(t, 1-alpha, float64(inGrid)/k, tol, "%v, grid", method)
		// Leaving out the first stretch can only raise the coverage.
		assert.GreaterOrEqual(t, float64(inSample)/k, 1-alpha-tol, "%v, sample", method)
		assert.LessOrEqual(t, float64(inSample)/k, 1-alpha+0.025, "%v, sample", method)
	}
}

// TestBandsAreMirrored: reversing the axis turns F_n = p into 1-p and the band
// upside down, for the calibrated edges as for the closed form.
func TestBandsAreMirrored(t *testing.T) {
	const n = 40
	for _, method := range allMethods {
		_, lower, upper, err := criticalValueAndBands(n, 0.05, method, CrossingAlgorithmAuto)
		require.NoError(t, err)
		for i := range n {
			assert.InDelta(t, 1-lower[n-1-i], upper[i], 1e-9, "%v rank %d", method, i+1)
		}
	}
}
