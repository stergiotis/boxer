package ecdfbands

import (
	"math"
)

// equalPrecisionFamily implements the Stepanova & Wang (2008)
// weighted-KS / equal-precision band. The statistic is
//
//	T_n^EP = sup_{t ∈ [η_n, 1-η_n]} √n |F_n(t) - F(t)| / √(F(t)(1-F(t)))
//
// where η_n > 0 trims a vanishing fraction of the tails to keep the
// weight √(F(1-F)) bounded away from zero. The band at level c, with
// the variance estimated at p = F_n, is
//
//	|F - p| ≤ c · √(p (1-p) / n)  for p ∈ [η_n, 1-η_n]
//
// and the trivial [0, 1] outside the trimmed central interval, where a
// rank keeps only the bound that sorting implies: the upper edge of the
// first active p, or the lower edge of the last. The square-root width
// gives uniform precision: same fractional miss tolerance at p = 0.5
// and p = 0.1.
//
// We use η_n = log(n)/n. This is the standard Stepanova-Wang trim
// rate — vanishing as n → ∞ (so the asymptotic envelope coincides
// with the un-trimmed weighted KS) but visibly non-zero at finite n,
// trimming ⌈log(n)⌉ ranks from each tail. For n = 80, log(80) ≈ 4.4
// → trim 5 ranks from each end; for n = 10⁴, log(10⁴) ≈ 9.2 → trim
// 10 from each. This is what distinguishes EP from HC at the
// boundary-geometry level (HC keeps every interior rank active).
type equalPrecisionFamily struct{}

func (equalPrecisionFamily) name() string { return "equalprecision" }

// bandAtP evaluates the EP band edge for arbitrary p ∈ [0, 1].
// Inside the central trimmed interval [η, 1-η] the band is the
// variance-weighted ε-strip; outside it reverts to the trivial
// [0, 1].
func (equalPrecisionFamily) bandAtP(n int, c, p float64) (lo, hi float64) {
	eta := epEta(n)
	if p < eta || p > 1-eta {
		lo = 0
		hi = 1
		return
	}
	lo, hi = varianceWeightedEdge(n, c, p)
	return
}

// epEta returns the per-n EP tail trim level: log(n)/n, capped at the
// middle rank's p so that at least one rank stays active. The cap binds
// at n = 3 only, where log(3)/3 would trim both 1/3 and 2/3. A sample of
// one has no active rank at any trim, and no band.
func epEta(n int) float64 {
	if n <= 1 {
		return 0.5
	}
	eta := math.Log(float64(n)) / float64(n)
	return math.Min(eta, float64(n/2)/float64(n))
}

// criticalValueBracket: the asymptotic null of T_n^EP is (Darling 1955)
// related to the supremum of the standardised Brownian bridge; for
// α = 0.05, c_∞ ≈ 2.8 — but for finite n the value is larger due to
// the discrete log-log envelope. (0.5, 30) is a defensive bracket.
func (equalPrecisionFamily) criticalValueBracket(n int, alpha float64) (lo, hi float64) {
	_ = n
	_ = alpha
	lo = 0.5
	hi = 30
	return
}
