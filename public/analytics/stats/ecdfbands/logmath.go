package ecdfbands

import (
	"math"
	"sync"
	"sync/atomic"
)

// negInf is the IEEE-754 negative infinity, stored once so callers can
// compare against it without recomputing math.Inf(-1) at every site.
var negInf = math.Inf(-1)

// logSumExpPair returns log(exp(a) + exp(b)) without overflowing
// intermediate exp() calls. Handles -Inf inputs (which represent
// "probability 0" in log-space): two -Inf inputs return -Inf; a single
// -Inf returns the other operand.
func logSumExpPair(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	if math.IsInf(a, 1) || math.IsInf(b, 1) {
		return math.Inf(1)
	}
	if a == negInf {
		return b
	}
	if b == negInf {
		return a
	}
	if a > b {
		return a + math.Log1p(math.Exp(b-a))
	}
	return b + math.Log1p(math.Exp(a-b))
}

// logSumExpSlice returns log(Σ exp(xs[i])) using the max-shift trick.
// Empty input returns -Inf (additive identity for log-space sums).
// Entries equal to -Inf are skipped; if all entries are -Inf the
// result is -Inf. NaN propagates; +Inf returns +Inf (unless NaN is present).
func logSumExpSlice(xs []float64) float64 {
	if len(xs) == 0 {
		return negInf
	}
	m := negInf
	for _, x := range xs {
		if math.IsNaN(x) {
			return math.NaN()
		}
		if x > m {
			m = x
		}
	}
	if m == negInf {
		return negInf
	}
	if math.IsInf(m, 1) {
		return m
	}
	var s float64
	for _, x := range xs {
		if x == negInf {
			continue
		}
		s += math.Exp(x - m)
	}
	return m + math.Log(s)
}

// logFactTable memoises log(k!) for k ∈ [0, len-1]. Reads are
// lock-free via an atomic load of an immutable slice; growth happens
// under logFactMu by copy-extend-swap, so a concurrent reader always
// observes a complete, still-valid slice (either the old one or the
// new one). The Moscovich DP calls logFactorial O(n²) times per
// crossing-probability evaluation and the bisection runs ~60 of those,
// so turning each call from a math.Lgamma into an array read removes
// the dominant transcendental cost (≈40% of the solve in CPU profiles)
// with zero change to the returned values.
var (
	logFactTable atomic.Pointer[[]float64]
	logFactMu    sync.Mutex
)

// ensureLogFactorials grows the memo table so logFactorial(k) is a
// table hit for every k ≤ n. Idempotent and safe for concurrent
// callers; the O(n) Lgamma fill runs once per high-water n, off the
// O(n²) inner loop. Crossing-probability routines call this once at
// entry where n is known.
func ensureLogFactorials(n int) {
	if n < 0 {
		return
	}
	if t := logFactTable.Load(); t != nil && len(*t) > n {
		return
	}
	logFactMu.Lock()
	defer logFactMu.Unlock()
	cur := logFactTable.Load()
	have := 0
	if cur != nil {
		have = len(*cur)
	}
	if have > n {
		return
	}
	next := make([]float64, n+1)
	if cur != nil {
		copy(next, *cur)
	}
	for k := have; k <= n; k++ {
		if k < 2 {
			next[k] = 0
			continue
		}
		lg, _ := math.Lgamma(float64(k + 1))
		next[k] = lg
	}
	logFactTable.Store(&next)
}

// logFactorial returns log(n!) for n ≥ 0. Hits the memoised table
// (see ensureLogFactorials) when populated, falling back to math.Lgamma
// (Γ(n+1) = n!, accurate to ~14 digits over the needed range) for
// entries past the table's high-water mark. n < 0 returns NaN.
func logFactorial(n int) float64 {
	if n < 0 {
		return math.NaN()
	}
	if n < 2 {
		return 0
	}
	if t := logFactTable.Load(); t != nil && n < len(*t) {
		return (*t)[n]
	}
	lg, _ := math.Lgamma(float64(n + 1))
	return lg
}

// logPoissonPMF returns log P(N(t) = k) for a unit-rate Poisson process
// observed for duration t (equivalently, Poisson distribution with
// mean t). t must be ≥ 0.
//
// Edge cases:
//
//   - t == 0, k == 0: returns 0 (probability 1).
//   - t == 0, k > 0:  returns -Inf.
//   - t == +Inf:      returns -Inf (for any finite k ≥ 0).
//   - t > 0, k == 0:  returns -t.
//   - t > 0, k > 0:   returns k·log t - t - logΓ(k+1).
//
// Returns NaN for negative t or k.
func logPoissonPMF(k int, t float64) float64 {
	if k < 0 || t < 0 || math.IsNaN(t) {
		return math.NaN()
	}
	if math.IsInf(t, 1) {
		return negInf
	}
	if t == 0 {
		if k == 0 {
			return 0
		}
		return negInf
	}
	if k == 0 {
		return -t
	}
	return float64(k)*math.Log(t) - t - logFactorial(k)
}

// binomKL returns the binomial KL divergence D(p ‖ q) directly without
// subtractive cancellation near p ≈ q, using the strictly non-negative
// Bregman decomposition D(p ‖ q) = q·φ((p-q)/q) + (1-q)·φ((q-p)/(1-q))
// where φ(u) = (1+u)·log(1+u) - u ≥ 0.
//
// Returns:
//
//   - 0   when p == q (any q ∈ [0, 1]).
//   - +Inf when q ∈ {0, 1} and p is in the open interval not containing q
//     (e.g. q = 0, p > 0 ⇒ D = +Inf).
//   - NaN if p or q lies outside [0, 1] or is NaN.
func binomKL(p, q float64) float64 {
	if math.IsNaN(p) || math.IsNaN(q) || p < 0 || p > 1 || q < 0 || q > 1 {
		return math.NaN()
	}
	if p == q {
		return 0
	}
	if q == 0 || q == 1 {
		return math.Inf(1)
	}
	if p == 0 {
		return -math.Log1p(-q)
	}
	if p == 1 {
		return -math.Log(q)
	}
	return q*klBregman((p-q)/q) + (1-q)*klBregman((q-p)/(1-q))
}

// klBregman evaluates φ(u) = (1+u)·log(1+u) - u ≥ 0 for u > -1 without
// catastrophic cancellation near u = 0.
func klBregman(u float64) float64 {
	if math.Abs(u) <= 1e-4 {
		return u * u * (0.5 - u*(1.0/6.0-u*(1.0/12.0-u*(1.0/20.0-u*(1.0/30.0)))))
	}
	return (1+u)*math.Log1p(u) - u
}
