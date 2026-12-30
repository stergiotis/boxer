package matrixprofile

import "math"

// WindowStats returns the mean and population standard deviation of seg,
// computed in two passes with a Welford mean so constant non-dyadic values
// (such as repeated 0.1) yield exact zero standard deviation.
func WindowStats(seg []float64) (mean float64, std float64) {
	m := len(seg)
	if m == 0 {
		return
	}
	for i, v := range seg {
		mean += (v - mean) / float64(i+1)
	}
	var ss float64
	for _, v := range seg {
		d := v - mean
		ss += d * d
	}
	std = math.Sqrt(ss / float64(m))
	return
}

// Dot returns the raw inner product of equal-length slices a and b.
func Dot(a, b []float64) (dot float64) {
	for k := range a {
		dot += a[k] * b[k]
	}
	return
}

// DistanceFromDot converts a raw dot product between two length-m windows into
// their z-normalized Euclidean distance via d² = 2m(1−ρ). An invStd of 0 marks
// a constant window, which normalizes to the zero vector (0 when both are
// constant, sqrt(m) when exactly one is).
func DistanceFromDot(dot float64, m int32, meanI, invStdI, meanJ, invStdJ float64) (dist float64) {
	mf := float64(m)
	if invStdI == 0.0 || invStdJ == 0.0 {
		if invStdI == 0.0 && invStdJ == 0.0 {
			return 0.0
		}
		return math.Sqrt(mf)
	}
	corr := (dot - mf*meanI*meanJ) * invStdI * invStdJ / mf
	if corr > 1.0 {
		corr = 1.0
	} else if corr < -1.0 {
		corr = -1.0
	}
	return math.Sqrt(2.0 * mf * (1.0 - corr))
}

// ExactDistance computes the z-normalized Euclidean distance between
// equal-length windows a and b directly from their materialized z-normalized
// values, avoiding cancellation near ρ = 1. isConstA / isConstB mark windows
// whose standard deviation fell at or below the caller's floor.
func ExactDistance(a, b []float64, isConstA, isConstB bool) (dist float64) {
	if isConstA || isConstB {
		if isConstA && isConstB {
			return 0.0
		}
		return math.Sqrt(float64(len(a)))
	}
	meanA, stdA := WindowStats(a)
	meanB, stdB := WindowStats(b)
	invStdA := 1.0 / stdA
	invStdB := 1.0 / stdB
	var ss float64
	for k := range a {
		d := (a[k]-meanA)*invStdA - (b[k]-meanB)*invStdB
		ss += d * d
	}
	return math.Sqrt(ss)
}
