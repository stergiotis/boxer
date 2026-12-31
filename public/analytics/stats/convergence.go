package stats

import (
	"math"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// MinConvergenceSamples is the minimum sample count required before the
// fourth-moment variance CI criterion is mathematically defined.
const MinConvergenceSamples = 4

// ConvergenceDetector monitors a scalar stream via an internal [StreamStats]
// and reports convergence once the 95% confidence interval relative half-width
// of the sample variance s² drops below a caller-specified relative tolerance:
//
//	Var(s²) ≈ (1/n) · (μ̂₄ − ((n−3)/(n−1)) · s⁴)
//	RelHalfWidth = t_{n−1, 0.975} · sqrt(Var(s²)) / s²
//
// Unlike a fixed-window spread heuristic, [ConvergenceDetector.IsConverged] is strictly read-only,
// never mutates state, and never declares convergence on a constant/zero-variance
// prefix (where the relative uncertainty of s² is undefined).
type ConvergenceDetector struct {
	stats      StreamStats
	minSamples int64
	tolerance  float64
}

// NewConvergenceDetector constructs a variance-CI convergence detector.
// minSamples must be at least [MinConvergenceSamples] (4) and
// relativeTolerance must be finite and strictly positive (e.g. 0.05 for a
// 5% relative 95% CI half-width on the sample variance).
func NewConvergenceDetector(minSamples int, relativeTolerance float64) (inst *ConvergenceDetector, err error) {
	if minSamples < MinConvergenceSamples {
		err = eb.Build().Int("minSamples", minSamples).Int("min", MinConvergenceSamples).
			Errorf("minSamples must be at least %w", ErrInvalidConfig)
		return
	}
	if !(relativeTolerance > 0) || math.IsInf(relativeTolerance, 0) {
		err = eb.Build().Float64("relativeTolerance", relativeTolerance).
			Errorf("relativeTolerance must be finite and positive: %w", ErrInvalidConfig)
		return
	}
	inst = &ConvergenceDetector{
		minSamples: int64(minSamples),
		tolerance:  relativeTolerance,
	}
	return
}

// Stats returns a snapshot copy of the accumulated [StreamStats]. Mutating the
// returned copy does not affect the detector.
func (inst *ConvergenceDetector) Stats() *StreamStats {
	return inst.stats.Clone()
}

// VarianceRelativeHalfWidth returns the 95% two-sided confidence interval
// half-width of the sample variance s² divided by s², estimated from the
// fourth central moment M4. Returns NaN when fewer than [MinConvergenceSamples]
// observations have been pushed, when variance is zero, or when moments are
// non-finite. This method is read-only.
func (inst *ConvergenceDetector) VarianceRelativeHalfWidth() float64 {
	if inst.stats.n < MinConvergenceSamples {
		return math.NaN()
	}
	m2 := inst.stats.m2
	m4 := inst.stats.m4
	if math.IsNaN(m2) || math.IsInf(m2, 0) || m2 <= 0 || math.IsNaN(m4) || math.IsInf(m4, 0) {
		return math.NaN()
	}
	n := float64(inst.stats.n)
	// Overflow-safe form of (M4/n) / (M2/(n-1))² = ((n-1)/n) * ((n-1)/M2) * (M4/M2).
	ratio := ((n - 1.0) / n) * ((n - 1.0) / m2) * (m4 / m2)
	relVar := (ratio - (n-3.0)/(n-1.0)) / n
	if relVar < 0 {
		relVar = 0
	}
	return studentT975(n-1.0) * math.Sqrt(relVar)
}

// IsConverged reports whether at least minSamples observations have been pushed
// and the sample variance's 95% relative half-width is strictly below the
// configured tolerance. Strictly read-only: repeated calls without Push return
// the same result and never mutate internal state.
func (inst *ConvergenceDetector) IsConverged() bool {
	if inst.stats.n < inst.minSamples {
		return false
	}
	hw := inst.VarianceRelativeHalfWidth()
	if math.IsNaN(hw) || math.IsInf(hw, 0) {
		return false
	}
	return hw < inst.tolerance
}

// Reset clears the accumulated statistics.
func (inst *ConvergenceDetector) Reset() {
	inst.stats.Reset()
}

// Push records x and returns [ConvergenceDetector.IsConverged].
func (inst *ConvergenceDetector) Push(x float64) bool {
	inst.stats.Push(x)
	return inst.IsConverged()
}
