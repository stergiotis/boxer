package ecdfbands

import (
	"math"
	"strconv"
)

// BandMethodE selects the test statistic whose acceptance region
// defines the simultaneous confidence band. Each value names a
// peer-reviewed band family; the inversion machinery in invert.go
// turns the family's critical-value parametrisation into finite-sample
// exact bands at the target confidence level.
//
// Adding a new family is a four-step rite:
//
//  1. Define a new constant in this enum.
//  2. Add a bandFamily implementation in band_<key>.go.
//  3. Register the implementation in bandFamilyDispatch.
//  4. Cover it in the reference-value tests.
type BandMethodE uint8

const (
	// BandMethodBerkJones picks the Berk & Jones (1979) statistic.
	//
	//	T_n^BJ = sup_x n · D(F_n(x) ‖ F(x))
	//
	// where D is the binomial Kullback-Leibler divergence. Tail-tight
	// — dominates the Kolmogorov-Smirnov statistic in the Bahadur
	// sense. Default for general-purpose use.
	BandMethodBerkJones BandMethodE = iota + 1
	// BandMethodDKW picks the Dvoretzky-Kiefer-Wolfowitz statistic.
	//
	//	T_n^DKW = sup_x √n |F_n(x) - F(x)|
	//
	// with Massart's (1990) tight constant. Bands are symmetric
	// ε-strips around i/n; ε has the closed form
	// √(ln(2/α) / (2n)).
	BandMethodDKW
	// BandMethodEqualPrecision picks the Stepanova & Wang (2008)
	// weighted KS statistic.
	//
	//	T_n^EP = sup_t |√n (F_n(t)-F(t))| / √(F(t)(1-F(t)))
	//
	// restricted to a central interval t ∈ [η, 1-η]. Uniform
	// precision across F; better in tails than DKW but less
	// aggressive than BJ.
	BandMethodEqualPrecision
	// BandMethodHigherCriticism picks the Donoho & Jin (2004)
	// higher-criticism statistic.
	//
	//	T_n^HC = sup_x √n |F_n(x) - F(x)| / √(F_n(x)(1 - F_n(x)))
	//
	// Adaptive in the tails — extremely sensitive to sparse
	// heterogeneous departures at small or large i/n.
	BandMethodHigherCriticism
)

// String returns a human-readable display name for the band family,
// suitable for status lines and legends — distinct from the internal
// lowercase name() each family uses for cache keys and error messages.
// An unrecognised value renders as "unknown(<d>)" rather than panicking
// so a status line never blanks on a stray enum.
func (m BandMethodE) String() string {
	switch m {
	case BandMethodBerkJones:
		return "Berk-Jones"
	case BandMethodDKW:
		return "DKW"
	case BandMethodEqualPrecision:
		return "equal-precision"
	case BandMethodHigherCriticism:
		return "higher-criticism"
	default:
		return "unknown(" + strconv.Itoa(int(m)) + ")"
	}
}

// bandFamilyI is the internal contract every band family implements.
// External callers do not see this interface; they select a family by
// BandMethodE value and the dispatcher hands the right
// implementation to the inversion routine.
type bandFamilyI interface {
	// name returns a stable identifier, used in error messages and
	// cache keys.
	name() string

	// bandAtP returns the family's band (lo, hi) on F wherever F_n = p, at
	// critical value c. It is the one statement of the band's shape: the
	// edges the critical value is calibrated for come from it through
	// rankBoundaries, and BandsForGrid reads it at any p ∈ [0, 1]. Both
	// edges must be non-decreasing in p except where one is trivial (0 or
	// 1), which clampMonotone resolves.
	bandAtP(n int, c, p float64) (lo, hi float64)

	// criticalValueBracket returns an initial (lo, hi) interval on c
	// known to bracket the target alpha critical value for the given
	// n. The outer root-finder bisects within this range; the bracket
	// is best-effort generous — a band family that cannot guarantee
	// containment must return a wide (lo, hi) and accept some
	// initial bisection waste.
	criticalValueBracket(n int, alpha float64) (lo, hi float64)
}

// rankBoundaries fills lower/upper (each length n) with the edges the i-th
// order statistic of n uniform draws has to keep for the family's band to hold
// the CDF at every x. From U_{(i)} on F_n is i/n, so the lower edge is the
// band's at i/n. Up to U_{(i)} F_n is still (i-1)/n while the CDF rises to
// U_{(i)}, so the upper edge is the band's at (i-1)/n. Taking both at i/n
// calibrates a band that holds at the sample points only.
//
// The result satisfies 0 ≤ lower[i] ≤ upper[i] ≤ 1 and is non-decreasing in i,
// the postcondition the crossing-probability engines require.
func rankBoundaries(family bandFamilyI, n int, c float64, lower, upper []float64) {
	for k := range n + 1 {
		lo, hi := family.bandAtP(n, c, float64(k)/float64(n))
		if k > 0 {
			lower[k-1] = lo
		}
		if k < n {
			upper[k] = hi
		}
	}
	clampMonotone(lower, upper)
}

// bandFamilyDispatch maps a BandMethodE to its implementation. Lookup
// failure (unknown method) returns nil — callers must guard.
func bandFamilyDispatch(method BandMethodE) bandFamilyI {
	switch method {
	case BandMethodBerkJones:
		return berkJonesFamily{}
	case BandMethodDKW:
		return dkwFamily{}
	case BandMethodEqualPrecision:
		return equalPrecisionFamily{}
	case BandMethodHigherCriticism:
		return higherCriticismFamily{}
	default:
		return nil
	}
}

// varianceWeightedEdge: ε-strip weighted by √(p(1-p)/n), used by both
// the Stepanova-Wang equal-precision band and the Donoho-Jin higher-
// criticism band. Both families differ only in which p-values they
// apply this edge to (EP trims [η, 1-η]; HC applies it everywhere
// except the degenerate p ∈ {0, 1} endpoints).
func varianceWeightedEdge(n int, c, p float64) (lo, hi float64) {
	w := c * math.Sqrt(p*(1-p)) / math.Sqrt(float64(n))
	lo = math.Max(0, p-w)
	hi = math.Min(1, p+w)
	return
}
