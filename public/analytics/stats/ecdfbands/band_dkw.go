package ecdfbands

import (
	"math"
)

// dkwFamily implements the Dvoretzky-Kiefer-Wolfowitz (1956) band
// with Massart's (1990) tight constant. The statistic is
//
//	T_n^DKW = sup_x √n |F_n(x) - F(x)|
//
// and the simultaneous band at level α is the symmetric ε-strip
// around F_n with
//
//	ε(α, n) = √( ln(2/α) / (2n) )
//
// which is closed-form and tight: P(T_n^DKW > √n · ε) ≤ α.
//
// The critical value parameter c is ε itself (the half-width of the
// band), refined by the outer root-finder from the closed form down to
// the exact finite-sample value.
type dkwFamily struct{}

func (dkwFamily) name() string { return "dkw" }

// bandAtP evaluates the DKW band edge for arbitrary p ∈ [0, 1].
// Symmetric ε-strip clipped to the unit interval; closed form.
func (dkwFamily) bandAtP(n int, c, p float64) (lo, hi float64) {
	_ = n
	lo = math.Max(0, p-c)
	hi = math.Min(1, p+c)
	return
}

// criticalValueBracket spans every value the critical ε can take. From
// below, sup|F_n - F| is never less than 1/(2n), so a band that narrow
// holds no sample. From above, Massart's bound makes the closed-form ε
// cover at least 1-α at every n; past 1 the band is all of [0, 1]. The
// exact value lies below the closed form by an amount that grows as n
// shrinks — by 0.12 at n = 2, α = 0.05 — so no fixed distance from it
// brackets every n.
func (dkwFamily) criticalValueBracket(n int, alpha float64) (lo, hi float64) {
	lo = 1 / (2 * float64(n))
	hi = math.Min(1, dkwEpsilon(n, alpha)+0.05)
	return
}
