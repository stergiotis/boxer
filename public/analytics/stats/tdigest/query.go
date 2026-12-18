package tdigest

import (
	"math"
	"slices"
)

// Quantile returns the value at quantile q ∈ [0, 1].
//
// q ≤ 0 returns Min; q ≥ 1 returns Max; empty digest returns NaN.
// Accuracy improves toward the tails (Dunning's k1 scale property).
func (inst *TDigest) Quantile(q float64) float64 {
	inst.compress()
	return inst.quantileNoFlush(q)
}

func lerpSafe(a, b, t float64) float64 {
	d := b - a
	if math.IsInf(d, 0) {
		return a*(1-t) + b*t
	}
	return a + t*d
}

func fracSafe(x, a, b float64) float64 {
	rng := b - a
	if math.IsInf(rng, 0) {
		return (x*0.5 - a*0.5) / (b*0.5 - a*0.5)
	}
	return (x - a) / rng
}

func (inst *TDigest) quantileNoFlush(q float64) float64 {
	if inst.n == 0 || math.IsNaN(q) {
		return math.NaN()
	}
	if q <= 0 {
		return inst.min
	}
	if q >= 1 {
		return inst.max
	}
	n := len(inst.means)
	if n == 0 {
		return math.NaN()
	}

	target := q * inst.totalWeight

	if n == 1 {
		half := inst.totalWeight / 2.0
		if target < half {
			return lerpSafe(inst.min, inst.means[0], target/half)
		}
		return lerpSafe(inst.means[0], inst.max, (target-half)/half)
	}

	// Left tail: between (0, min) and (weights[0]/2, means[0]).
	left := inst.weights[0] * 0.5
	if target < left {
		return lerpSafe(inst.min, inst.means[0], target/left)
	}

	// Right tail: between (cumWeights[n-1] - weights[n-1]/2, means[n-1]) and (totalWeight, max).
	lastAnchor := inst.cumWeights[n-1] - inst.weights[n-1]*0.5
	if target >= lastAnchor {
		tailSpan := inst.weights[n-1] * 0.5
		if tailSpan <= 0 {
			return inst.max
		}
		t := (target - lastAnchor) / tailSpan
		if t < 0 {
			return inst.means[n-1]
		}
		if t > 1 {
			t = 1
		}
		return lerpSafe(inst.means[n-1], inst.max, t)
	}

	// Middle anchors: binary search for lo with anchor(lo) <= target < anchor(lo+1).
	lo, hi := 0, n-1
	for lo+1 < hi {
		mid := int(uint(lo+hi) >> 1)
		if inst.cumWeights[mid]-inst.weights[mid]*0.5 <= target {
			lo = mid
		} else {
			hi = mid
		}
	}
	ai := inst.cumWeights[lo] - inst.weights[lo]*0.5
	aj := inst.cumWeights[lo+1] - inst.weights[lo+1]*0.5
	span := aj - ai
	if span <= 0 {
		return inst.means[lo]
	}
	return lerpSafe(inst.means[lo], inst.means[lo+1], (target-ai)/span)
}

// Quantiles returns the values for the given quantile points.
// Equivalent to calling Quantile per element but flushes the buffer once.
func (inst *TDigest) Quantiles(qs []float64) (out []float64) {
	inst.compress()
	out = make([]float64, len(qs))
	for i, q := range qs {
		out[i] = inst.quantileNoFlush(q)
	}
	return
}

// CDF returns the estimated cumulative density at x ∈ ℝ.
//
// x < Min returns 0; x ≥ Max returns 1; empty digest or NaN returns NaN.
// CDF is right-continuous at Min == Max (returning 1.0 for singleton or
// constant digests) and is the inverse of Quantile under the same linear
// interpolation: Quantile(CDF(x)) ≈ x within centroid resolution.
func (inst *TDigest) CDF(x float64) float64 {
	inst.compress()
	if inst.n == 0 || math.IsNaN(x) {
		return math.NaN()
	}
	if x < inst.min {
		return 0
	}
	if x >= inst.max {
		return 1
	}
	n := len(inst.means)
	if n == 0 {
		return math.NaN()
	}

	if n == 1 {
		half := inst.totalWeight / 2.0
		if x < inst.means[0] {
			if inst.means[0] <= inst.min {
				return 0.5
			}
			return fracSafe(x, inst.min, inst.means[0]) * half / inst.totalWeight
		}
		if inst.max <= inst.means[0] {
			return 0.5
		}
		return (half + fracSafe(x, inst.means[0], inst.max)*half) / inst.totalWeight
	}

	if x < inst.means[0] {
		left := inst.weights[0] * 0.5
		if inst.means[0] <= inst.min {
			return 0
		}
		rank := fracSafe(x, inst.min, inst.means[0]) * left
		return rank / inst.totalWeight
	}

	if x < inst.means[n-1] {
		// Binary search for largest lo with means[lo] <= x < means[lo+1]
		// (matching right-continuity on equal-mean plateaus).
		lo, hi := 0, n-1
		for lo+1 < hi {
			mid := int(uint(lo+hi) >> 1)
			if inst.means[mid] <= x {
				lo = mid
			} else {
				hi = mid
			}
		}
		ai := inst.cumWeights[lo] - inst.weights[lo]*0.5
		aj := inst.cumWeights[lo+1] - inst.weights[lo+1]*0.5
		t := fracSafe(x, inst.means[lo], inst.means[lo+1])
		rank := ai + t*(aj-ai)
		return rank / inst.totalWeight
	}

	lastAnchor := inst.cumWeights[n-1] - inst.weights[n-1]*0.5
	if x <= inst.means[n-1] {
		return lastAnchor / inst.totalWeight
	}
	if inst.max <= inst.means[n-1] {
		return 1
	}
	t := fracSafe(x, inst.means[n-1], inst.max)
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	rank := lastAnchor + t*(inst.weights[n-1]*0.5)
	return rank / inst.totalWeight
}

// Merge folds other into inst. Other is genuinely read-only: the merge
// runs against a non-mutating snapshot of other's centroids so neither
// other's canonical centroid array nor its unmerged buffer are touched.
//
// Centroids are staged through inst's buffer and re-compressed under
// inst's k1 constraint (so a fine-delta other merged into a coarse-delta
// inst respects inst's budget); min/max anchors and the exact observation
// count are propagated explicitly so n and extrema stay accurate.
//
// Self-merge (inst.Merge(inst)) is a no-op — without the guard it would
// double totalWeight and n, silently corrupting subsequent queries.
func (inst *TDigest) Merge(other *TDigest) {
	if other == nil || other == inst || other.n == 0 {
		return
	}
	otherMeans, otherWeights := other.snapshotCentroids()
	inst.compress()

	inst.bufMeans = slices.Grow(inst.bufMeans, len(otherMeans))
	inst.bufWeights = slices.Grow(inst.bufWeights, len(otherWeights))
	inst.bufMeans = append(inst.bufMeans, otherMeans...)
	inst.bufWeights = append(inst.bufWeights, otherWeights...)
	inst.totalWeight += other.totalWeight
	if other.min < inst.min {
		inst.min = other.min
	}
	if other.max > inst.max {
		inst.max = other.max
	}
	mergedN := inst.n + other.n
	inst.compress()
	inst.n = mergedN
}

// snapshotCentroids returns a stable copy of the effective compressed
// centroids without mutating the receiver. When the buffer is empty
// the returned slices alias the compressed centroid arrays (cheap path);
// when the buffer holds unflushed observations a temporary digest is
// built and compressed to produce the snapshot, leaving the receiver
// untouched. Callers must treat the returned slices as read-only.
func (inst *TDigest) snapshotCentroids() (means, weights []float64) {
	if len(inst.bufMeans) == 0 {
		means = inst.means
		weights = inst.weights
		return
	}
	tmp := TDigest{
		delta:       inst.delta,
		bufCap:      inst.bufCap,
		means:       slices.Clone(inst.means),
		weights:     slices.Clone(inst.weights),
		bufMeans:    slices.Clone(inst.bufMeans),
		bufWeights:  slices.Clone(inst.bufWeights),
		totalWeight: inst.totalWeight,
		min:         inst.min,
		max:         inst.max,
		n:           inst.n,
	}
	tmp.compress()
	means = tmp.means
	weights = tmp.weights
	return
}
