// Package entropy provides numerically stable Shannon entropy computation.
package entropy

import (
	"iter"
	"math"
)

// Count is a numeric count or non-negative weight type accepted by
// ShannonFromCounts and ShannonNatsFromCounts.
type Count interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 |
		~float32 | ~float64
}

// neumaierAccum tracks a Neumaier compensated running sum. Unlike classical
// Kahan summation, it preserves low-order bits even when a later addend is
// larger in magnitude than the running sum.
type neumaierAccum struct {
	sum  float64
	comp float64
}

func (a *neumaierAccum) add(x float64) {
	t := a.sum + x
	if math.Abs(a.sum) >= math.Abs(x) {
		a.comp += (a.sum - t) + x
	} else {
		a.comp += (x - t) + a.sum
	}
	a.sum = t
}

func (a neumaierAccum) total() float64 {
	return a.sum + a.comp
}

func shannonProbs(p iter.Seq[float64], logFn func(float64) float64) float64 {
	var acc neumaierAccum
	for pi := range p {
		if pi == 0 {
			continue
		}
		if pi < 0 {
			return math.NaN()
		}
		acc.add(pi * logFn(pi))
	}
	h := -acc.total()
	if h == 0 {
		return 0
	}
	return h
}

func shannonCounts[T Count](counts iter.Seq[T], logFn func(float64) float64) float64 {
	var totalAcc, termAcc neumaierAccum
	for c := range counts {
		v := float64(c)
		if v == 0 {
			continue
		}
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return math.NaN()
		}
		totalAcc.add(v)
		termAcc.add(v * logFn(v))
	}
	n := totalAcc.total()
	if n == 0 {
		return 0
	}
	h := logFn(n) - termAcc.total()/n
	if h <= 0 {
		return 0
	}
	return h
}

// Shannon computes the Shannon entropy H(p) = -Σ pᵢ log₂(pᵢ) in bits from a
// probability distribution (pᵢ ≥ 0, Σ pᵢ = 1), using Neumaier compensated
// summation for numerical stability.
//
// Zero-probability entries are skipped (0·log(0) = 0). Negative entries return NaN.
func Shannon(p iter.Seq[float64]) float64 {
	return shannonProbs(p, math.Log2)
}

// ShannonNats computes the Shannon entropy H(p) = -Σ pᵢ ln(pᵢ) in nats from a
// probability distribution (pᵢ ≥ 0, Σ pᵢ = 1).
//
// Zero-probability entries are skipped (0·log(0) = 0). Negative entries return NaN.
func ShannonNats(p iter.Seq[float64]) float64 {
	return shannonProbs(p, math.Log)
}

// ShannonFromCounts computes the Shannon entropy in bits from non-negative
// unnormalized counts or weights in a single pass.
//
// Empty or all-zero sequences return 0. Negative, NaN, or infinite entries return NaN.
func ShannonFromCounts[T Count](counts iter.Seq[T]) float64 {
	return shannonCounts(counts, math.Log2)
}

// ShannonNatsFromCounts computes the Shannon entropy in nats from non-negative
// unnormalized counts or weights in a single pass.
//
// Empty or all-zero sequences return 0. Negative, NaN, or infinite entries return NaN.
func ShannonNatsFromCounts[T Count](counts iter.Seq[T]) float64 {
	return shannonCounts(counts, math.Log)
}

// ShannonFromLogProbs computes Shannon entropy in nats from natural
// log-probabilities (lpᵢ ≤ 0, Σ exp(lpᵢ) = 1).
//
// Entries equal to -Inf (p = 0) are skipped; +Inf returns NaN.
func ShannonFromLogProbs(logp iter.Seq[float64]) float64 {
	var acc neumaierAccum
	for lp := range logp {
		if math.IsInf(lp, -1) {
			continue // p=0, contribution is 0
		}
		if math.IsInf(lp, 1) {
			return math.NaN()
		}
		acc.add(math.Exp(lp) * lp)
	}
	h := -acc.total()
	if h == 0 {
		return 0
	}
	return h
}
