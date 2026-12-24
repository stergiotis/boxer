package ecdfbands

// higherCriticismFamily implements the Donoho & Jin (2004)
// higher-criticism statistic, in the two-sided form a confidence band
// needs:
//
//	T_n^HC = sup_x √n · |F_n(x) - F(x)| / √(F_n(x)(1 - F_n(x)))
//
// The band at level c is
//
//	|F - p| ≤ c · √(p (1-p) / n)  for p = F_n ∈ (0, 1)
//
// and [0, 1] where F_n is 0 or 1 (excluded because the variance p(1-p)
// = 0 collapses the band to a point of measure zero — the maximum in the
// statistic itself omits the last rank for the same reason). Crucially
// HC keeps *every* interior p active; this is what distinguishes it
// from the Stepanova-Wang equal-precision band, which additionally
// trims ⌈log(n)⌉ ranks from each tail to bound the asymptotic weight.
//
// In finite samples the two methods produce visibly different bands:
// HC's tail bands are tight (narrowing toward p=0 and p=1 with the
// √(p(1-p)) factor), while EP's tails are unbounded. At α = 0.05
// the inversion correspondingly finds different critical values.
type higherCriticismFamily struct{}

func (higherCriticismFamily) name() string { return "highercriticism" }

// bandAtP evaluates the HC band edge for arbitrary p ∈ [0, 1].
// Variance-weighted ε-strip across the full open unit interval;
// collapses to [0, 1] only at the closed endpoints where the
// variance term hits zero.
func (higherCriticismFamily) bandAtP(n int, c, p float64) (lo, hi float64) {
	if p <= 0 || p >= 1 {
		lo = 0
		hi = 1
		return
	}
	lo, hi = varianceWeightedEdge(n, c, p)
	return
}

// criticalValueBracket: the HC asymptotic null grows like √(2 log log n)
// (Jaeschke-Eicker theorem). For n up to 10⁵ and α down to 10⁻⁴ the
// finite-sample critical value stays below ~5. (0.1, 30) brackets the
// observed range across the full parameter envelope of this library.
func (higherCriticismFamily) criticalValueBracket(n int, alpha float64) (lo, hi float64) {
	_ = n
	_ = alpha
	lo = 0.1
	hi = 30
	return
}
