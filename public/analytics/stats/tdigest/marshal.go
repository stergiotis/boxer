package tdigest

import (
	"encoding/json/v2"
	"errors"
	"math"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ErrInvalidState is returned when unmarshaling a corrupt or inconsistent
// TDigest payload.
var ErrInvalidState = errors.New("tdigest: invalid state")

type stateDTO struct {
	Delta       float64   `json:"delta"`
	N           int64     `json:"n"`
	TotalWeight float64   `json:"total_weight"`
	Min         float64   `json:"min"`
	Max         float64   `json:"max"`
	Means       []float64 `json:"means"`
	Weights     []float64 `json:"weights"`
}

func (inst *TDigest) MarshalJSON() (data []byte, err error) {
	inst.compress()
	dto := stateDTO{
		Delta:       inst.delta,
		N:           inst.n,
		TotalWeight: inst.totalWeight,
		Means:       inst.means,
		Weights:     inst.weights,
	}
	if inst.n > 0 {
		dto.Min = inst.min
		dto.Max = inst.max
	}
	data, err = json.Marshal(dto)
	return
}

func (inst *TDigest) UnmarshalJSON(data []byte) (err error) {
	var dto stateDTO
	err = json.Unmarshal(data, &dto)
	if err != nil {
		err = eh.Errorf("tdigest: unmarshal: %w", err)
		return
	}
	if dto.N < 0 {
		err = eb.Build().Int64("n", dto.N).Errorf("tdigest: negative count: %w", ErrInvalidState)
		return
	}
	if len(dto.Means) != len(dto.Weights) {
		err = eb.Build().Int("means", len(dto.Means)).Int("weights", len(dto.Weights)).Errorf("tdigest: means/weights length mismatch: %w", ErrInvalidState)
		return
	}
	if dto.N == 0 {
		if len(dto.Means) > 0 || dto.TotalWeight != 0 {
			err = eb.Build().Int("centroids", len(dto.Means)).Float64("totalWeight", dto.TotalWeight).Errorf("tdigest: empty digest must have no centroids and zero weight: %w", ErrInvalidState)
			return
		}
	} else {
		if len(dto.Means) == 0 {
			err = eb.Build().Int64("n", dto.N).Errorf("tdigest: non-empty digest has no centroids: %w", ErrInvalidState)
			return
		}
		if math.IsNaN(dto.TotalWeight) || math.IsInf(dto.TotalWeight, 0) || dto.TotalWeight <= 0 {
			err = eb.Build().Float64("totalWeight", dto.TotalWeight).Errorf("tdigest: invalid total weight: %w", ErrInvalidState)
			return
		}
		if math.IsNaN(dto.Min) || math.IsInf(dto.Min, 0) || math.IsNaN(dto.Max) || math.IsInf(dto.Max, 0) || dto.Min > dto.Max {
			err = eb.Build().Float64("min", dto.Min).Float64("max", dto.Max).Errorf("tdigest: invalid min/max bounds: %w", ErrInvalidState)
			return
		}
	}
	// Reject NaN/Inf means before the order check: any comparison
	// against NaN evaluates to false, so a smuggled NaN would slip
	// past `Means[i] < Means[i-1]` and poison every future quantile.
	for i, m := range dto.Means {
		if math.IsNaN(m) || math.IsInf(m, 0) {
			err = eb.Build().Int("index", i).Float64("mean", m).Errorf("tdigest: invalid mean: %w", ErrInvalidState)
			return
		}
	}
	for i := 1; i < len(dto.Means); i++ {
		if dto.Means[i] < dto.Means[i-1] {
			err = eb.Build().Int("index", i).Float64("value", dto.Means[i]).Float64("previous", dto.Means[i-1]).
				Errorf("tdigest: means not ascending: %w", ErrInvalidState)
			return
		}
	}
	var sumW float64
	for i, w := range dto.Weights {
		if w <= 0 || math.IsNaN(w) || math.IsInf(w, 0) {
			err = eb.Build().Int("index", i).Float64("weight", w).Errorf("tdigest: invalid weight: %w", ErrInvalidState)
			return
		}
		sumW += w
	}
	if dto.N > 0 {
		if math.Abs(sumW-dto.TotalWeight) > 1e-6*math.Max(1.0, dto.TotalWeight) {
			err = eb.Build().Float64("sumWeights", sumW).Float64("totalWeight", dto.TotalWeight).Errorf("tdigest: weight sum disagrees with total_weight: %w", ErrInvalidState)
			return
		}
		if dto.Min > dto.Means[0] || dto.Max < dto.Means[len(dto.Means)-1] {
			err = eb.Build().Float64("min", dto.Min).Float64("max", dto.Max).
				Float64("firstMean", dto.Means[0]).Float64("lastMean", dto.Means[len(dto.Means)-1]).
				Errorf("tdigest: centroid means outside [min, max]: %w", ErrInvalidState)
			return
		}
	}
	delta := dto.Delta
	if math.IsNaN(delta) || delta < minDelta {
		delta = defaultDelta
	} else if delta > maxDelta {
		delta = maxDelta
	}
	bufCap := int32(bufMultiple * delta)
	inst.delta = delta
	inst.bufCap = bufCap
	inst.n = dto.N
	inst.totalWeight = dto.TotalWeight
	inst.means = append(inst.means[:0], dto.Means...)
	inst.weights = append(inst.weights[:0], dto.Weights...)
	inst.bufMeans = inst.bufMeans[:0]
	inst.bufWeights = inst.bufWeights[:0]
	if cap(inst.bufMeans) < int(bufCap) {
		inst.bufMeans = make([]float64, 0, bufCap)
		inst.bufWeights = make([]float64, 0, bufCap)
	}
	if inst.n == 0 {
		inst.min = math.Inf(1)
		inst.max = math.Inf(-1)
	} else {
		inst.min = dto.Min
		inst.max = dto.Max
	}
	inst.reverse = false
	inst.rebuildCumWeights()
	return
}
