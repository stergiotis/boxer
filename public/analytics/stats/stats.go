// Package stats provides compensated streaming moments ([StreamStats]) with
// Pébay parallel merging and fourth-moment variance CI convergence detection
// ([ConvergenceDetector]).
package stats

import (
	"encoding/json/v2"
	"errors"
	"iter"
	"math"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

var (
	// ErrInvalidState is returned when unmarshaling a corrupt or inconsistent
	// StreamStats payload.
	ErrInvalidState = errors.New("stats: invalid state")
	// ErrInvalidConfig is returned when detector parameters are out of range.
	ErrInvalidConfig = errors.New("stats: invalid config")
)

// StreamStats computes Mean, Variance, Skewness, Kurtosis, Min, and Max
// using Compensated (Kahan) Welford's Algorithm.
type StreamStats struct {
	n int64

	min float64
	max float64

	// Mean
	mean  float64
	cMean float64

	// Sum of squares of differences from the current mean (M2)
	m2  float64
	cM2 float64

	// Sum of cubes of differences from the current mean (M3)
	m3  float64
	cM3 float64

	// Sum of fourth powers of differences from the current mean (M4)
	m4  float64
	cM4 float64
}

func NewStreamStats() (inst *StreamStats) {
	inst = &StreamStats{}
	return
}

func (inst *StreamStats) Reset() {
	inst.n = 0
	inst.min = 0.0
	inst.max = 0.0
	inst.mean = 0.0
	inst.cMean = 0.0
	inst.m2 = 0.0
	inst.cM2 = 0.0
	inst.m3 = 0.0
	inst.cM3 = 0.0
	inst.m4 = 0.0
	inst.cM4 = 0.0
}

// Push adds a single float64 value.
// Complexity: O(1).
func (inst *StreamStats) Push(x float64) {
	if inst.n == 0 {
		inst.min = x
		inst.max = x
	} else {
		if math.IsNaN(x) || x < inst.min {
			inst.min = x
		}
		if math.IsNaN(x) || x > inst.max {
			inst.max = x
		}
	}

	n1 := float64(inst.n)
	inst.n++
	n := float64(inst.n)

	delta := x - inst.mean
	deltaN := delta / n
	term1 := delta * deltaN * n1

	// Update M4 (uses OLD M2 and M3)
	valM4 := term1*deltaN*deltaN*(n*n-3*n+3) + 6*deltaN*deltaN*inst.m2 - 4*deltaN*inst.m3
	kahanAdd(&inst.m4, &inst.cM4, valM4)

	// Update M3 (uses OLD M2)
	valM3 := term1*deltaN*(n-2) - 3*deltaN*inst.m2
	kahanAdd(&inst.m3, &inst.cM3, valM3)

	// Update M2
	kahanAdd(&inst.m2, &inst.cM2, term1)

	// Update Mean
	kahanAdd(&inst.mean, &inst.cMean, deltaN)
}

// kahanAdd performs compensated summation: *sum += inc, with *comp
// carrying the rounding error so successive calls retain precision.
// Inlines to the same code the four hand-written helpers compiled to.
func kahanAdd(sum, comp *float64, inc float64) {
	y := inc - *comp
	t := *sum + y
	*comp = (t - *sum) - y
	*sum = t
}

// --- Bulk Helpers ---

func (inst *StreamStats) PushFloat32(x float32) {
	inst.Push(float64(x))
}

func (inst *StreamStats) PushSeq(seq iter.Seq[float64]) {
	for v := range seq {
		inst.Push(v)
	}
}

// --- Getters ---

func (inst *StreamStats) Min() float64 { return inst.min }
func (inst *StreamStats) Max() float64 { return inst.max }
func (inst *StreamStats) Mean() float64 {
	if inst.n == 0 {
		return 0.0
	}
	return inst.mean
}
func (inst *StreamStats) Count() int64 { return inst.n }

// Sum returns the Kahan-compensated sum of pushed values (0 when empty).
func (inst *StreamStats) Sum() float64 {
	if inst.n == 0 {
		return 0.0
	}
	return float64(inst.n) * (inst.mean - inst.cMean)
}

// Clone returns an independent copy of inst, or nil if inst is nil.
func (inst *StreamStats) Clone() *StreamStats {
	if inst == nil {
		return nil
	}
	cp := *inst
	return &cp
}

// Variance returns the unbiased sample variance (Bessel-corrected, 1/(n-1)).
func (inst *StreamStats) Variance() float64 {
	if inst.n < 2 {
		return 0.0
	}
	return inst.m2 / float64(inst.n-1)
}

// PopulationVariance returns the population variance (1/n scaling).
func (inst *StreamStats) PopulationVariance() float64 {
	if inst.n < 1 {
		return 0.0
	}
	return inst.m2 / float64(inst.n)
}

func (inst *StreamStats) StdDev() float64 {
	return math.Sqrt(inst.Variance())
}

// Skewness returns the sample moment coefficient of skewness g1 (1/n scaling).
// Returns 0 if variance is 0 or N < 3.
func (inst *StreamStats) Skewness() float64 {
	if inst.n < 3 || inst.m2 == 0 {
		return 0.0
	}
	return (math.Sqrt(float64(inst.n)) * (inst.m3 / inst.m2)) / math.Sqrt(inst.m2)
}

// UnbiasedSkewness returns the adjusted Fisher-Pearson sample skewness G1:
// sqrt(n*(n-1))/(n-2) * g1. Returns 0 if variance is 0 or N < 3.
func (inst *StreamStats) UnbiasedSkewness() float64 {
	if inst.n < 3 || inst.m2 == 0 {
		return 0.0
	}
	n := float64(inst.n)
	return (math.Sqrt(n*(n-1)) / (n - 2)) * inst.Skewness()
}

// Kurtosis returns the sample excess kurtosis g2 (Fisher, Normal = 0.0, 1/n scaling).
// Returns 0 if variance is 0 or N < 4.
func (inst *StreamStats) Kurtosis() float64 {
	if inst.n < 4 || inst.m2 == 0 {
		return 0.0
	}
	return (float64(inst.n)/inst.m2)*(inst.m4/inst.m2) - 3.0
}

// UnbiasedKurtosis returns the adjusted Fisher sample excess kurtosis G2:
// (n-1)/((n-2)*(n-3)) * ((n+1)*g2 + 6). Returns 0 if variance is 0 or N < 4.
func (inst *StreamStats) UnbiasedKurtosis() float64 {
	if inst.n < 4 || inst.m2 == 0 {
		return 0.0
	}
	n := float64(inst.n)
	return ((n - 1) / ((n - 2) * (n - 3))) * ((n+1)*inst.Kurtosis() + 6.0)
}

// --- Serialization ---

type stateDTO struct {
	N     int64   `json:"n"`
	Min   float64 `json:"min"`
	Max   float64 `json:"max"`
	Mean  float64 `json:"mean"`
	CMean float64 `json:"c_mean"`
	M2    float64 `json:"m2"`
	CM2   float64 `json:"c_m2"`
	M3    float64 `json:"m3"`
	CM3   float64 `json:"c_m3"`
	M4    float64 `json:"m4"`
	CM4   float64 `json:"c_m4"`
}

func (inst *StreamStats) MarshalJSON() (data []byte, err error) {
	data, err = json.Marshal(stateDTO{
		N: inst.n, Min: inst.min, Max: inst.max,
		Mean: inst.mean, CMean: inst.cMean,
		M2: inst.m2, CM2: inst.cM2,
		M3: inst.m3, CM3: inst.cM3,
		M4: inst.m4, CM4: inst.cM4,
	})
	return
}

func (inst *StreamStats) UnmarshalJSON(data []byte) (err error) {
	var dto stateDTO
	err = json.Unmarshal(data, &dto)
	if err != nil {
		return
	}
	if dto.N < 0 {
		return eb.Build().Int64("n", dto.N).Errorf("stats: negative count: %w", ErrInvalidState)
	}
	for _, f := range []float64{dto.Min, dto.Max, dto.Mean, dto.CMean, dto.M2, dto.CM2, dto.M3, dto.CM3, dto.M4, dto.CM4} {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return eb.Build().Float64("value", f).Errorf("stats: non-finite field in state: %w", ErrInvalidState)
		}
	}
	if dto.M2 < 0 || dto.M4 < 0 {
		return eb.Build().Float64("m2", dto.M2).Float64("m4", dto.M4).Errorf("stats: negative even central moment: %w", ErrInvalidState)
	}
	if dto.N == 0 {
		if dto.Min != 0 || dto.Max != 0 || dto.Mean != 0 || dto.M2 != 0 || dto.M3 != 0 || dto.M4 != 0 {
			return eb.Build().Errorf("stats: empty state must have zero moments: %w", ErrInvalidState)
		}
	} else if dto.Min > dto.Max {
		return eb.Build().Float64("min", dto.Min).Float64("max", dto.Max).Errorf("stats: min exceeds max: %w", ErrInvalidState)
	}
	inst.n = dto.N
	inst.min = dto.Min
	inst.max = dto.Max
	inst.mean = dto.Mean
	inst.cMean = dto.CMean
	inst.m2 = dto.M2
	inst.cM2 = dto.CM2
	inst.m3 = dto.M3
	inst.cM3 = dto.CM3
	inst.m4 = dto.M4
	inst.cM4 = dto.CM4
	return
}

// Merge combines another StreamStats into this one using Pébay's formulas.
// A nil or empty other is a no-op.
func (inst *StreamStats) Merge(other *StreamStats) {
	if other == nil || other.n == 0 {
		return
	}

	if inst.n == 0 {
		*inst = *other
		return
	}

	if math.IsNaN(other.min) || other.min < inst.min {
		inst.min = other.min
	}
	if math.IsNaN(other.max) || other.max > inst.max {
		inst.max = other.max
	}

	n1 := float64(inst.n)
	n2 := float64(other.n)
	n := n1 + n2
	r1 := n1 / n
	r2 := n2 / n

	delta := (other.mean - other.cMean) - (inst.mean - inst.cMean)
	delta2 := delta * delta
	delta3 := delta2 * delta
	delta4 := delta2 * delta2

	// Funnel each Pébay increment through kahanAdd (including other's Kahan
	// compensation terms) so repeated merges retain the drift bound of serial Push.
	incM4 := (other.m4 - other.cM4) +
		delta4*(n1*r2*(r1*r1-r1*r2+r2*r2)) +
		6.0*delta2*(r1*r1*other.m2+r2*r2*inst.m2) +
		4.0*delta*(r1*other.m3-r2*inst.m3)
	kahanAdd(&inst.m4, &inst.cM4, incM4)

	incM3 := (other.m3 - other.cM3) +
		delta3*(n1*r2*(r1-r2)) +
		3.0*delta*(r1*other.m2-r2*inst.m2)
	kahanAdd(&inst.m3, &inst.cM3, incM3)

	kahanAdd(&inst.m2, &inst.cM2, (other.m2-other.cM2)+delta2*(n1*r2))

	kahanAdd(&inst.mean, &inst.cMean, delta*r2)

	inst.n += other.n
}

// studentT975Table holds exact two-sided 95% Student-t critical values
// t_{df, 0.975} for integer df = 1..29 (index 0 unused).
var studentT975Table = [30]float64{
	0,
	12.706204736432095, 4.302652729911275, 3.182446305284263, 2.7764451051977987, 2.5705818366147395,
	2.4469118487916806, 2.3646242510102993, 2.3060041350333704, 2.2621571627409915, 2.2281388519649385,
	2.200985160082949, 2.1788128296634177, 2.1603686564610127, 2.1447866879169273, 2.131449545559323,
	2.1199052992210112, 2.1098155778331806, 2.10092204024096, 2.093024054408263, 2.0859634472658364,
	2.079613844727662, 2.0738730679040147, 2.0686576104190406, 2.0638985616280205, 2.059538552753294,
	2.055529438642871, 2.0518305164802833, 2.048407141795244, 2.045229642132703,
}

// studentT975 returns the two-sided 95% Student-t critical value t_{df, 0.975}.
// Uses exact tabulated values for integer df ∈ [1, 29] and the Cornish-Fisher
// expansion (accurate to < 1e-4) for df ≥ 30.
func studentT975(df float64) float64 {
	if df >= 1 && df < 30 {
		return studentT975Table[int(df)]
	}
	const z = 1.959963984540054
	const c1 = 2.372271369725464 // (z^3 + z) / 4
	const c2 = 2.822498947755447 // (5*z^5 + 16*z^3 + 3*z) / 96
	inv := 1.0 / df
	return z + inv*(c1+inv*c2)
}

// IsMeanPrecise returns true if the 95% confidence interval half-width of the
// mean (margin of error = t_{n-1, 0.975} * SE) is smaller than
// relativePrecision * |mean|. Requires n ≥ 30 and positive relativePrecision.
func (inst *StreamStats) IsMeanPrecise(relativePrecision float64) (precise bool) {
	if inst.n < 30 || !(relativePrecision > 0) {
		return false
	}

	mean := inst.Mean()
	if mean == 0 || math.IsNaN(mean) {
		return false
	}

	sem := inst.StdDev() / math.Sqrt(float64(inst.n))
	marginOfError := studentT975(float64(inst.n-1)) * sem

	precise = (marginOfError / math.Abs(mean)) < relativePrecision
	return
}
