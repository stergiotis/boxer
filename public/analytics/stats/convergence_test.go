package stats

import (
	"errors"
	"math"
	"math/rand"
	"testing"
)

func TestConvergenceValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		min  int
		tol  float64
	}{
		{"minSamples too small", 3, 0.05},
		{"zero tolerance", 30, 0},
		{"negative tolerance", 30, -0.01},
		{"NaN tolerance", 30, math.NaN()},
		{"Inf tolerance", 30, math.Inf(1)},
	} {
		_, err := NewConvergenceDetector(tc.min, tc.tol)
		if !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("%s: expected ErrInvalidConfig, got %v", tc.name, err)
		}
	}
}

func TestConvergenceNormalStream(t *testing.T) {
	// For Normal(μ=50, σ=10), κ=3 so RelHalfWidth ≈ 1.96 * sqrt(2/n).
	// At tolerance 0.05, convergence is expected around n ≈ (2.77/0.05)^2 ≈ 3070.
	detector, err := NewConvergenceDetector(30, 0.05)
	if err != nil {
		t.Fatalf("NewConvergenceDetector: %v", err)
	}

	rnd := rand.New(rand.NewSource(42))
	const targetMean = 50.0
	const targetStdDev = 10.0

	var stabilizedAt int
	const maxIterations = 20000
	for i := 1; i <= maxIterations; i++ {
		val := rnd.NormFloat64()*targetStdDev + targetMean
		if detector.Push(val) {
			stabilizedAt = i
			break
		}
	}

	if stabilizedAt < 1000 || stabilizedAt > 10000 {
		t.Fatalf("expected convergence in [1000, 10000], got %d", stabilizedAt)
	}

	// IsConverged is strictly read-only: repeated calls yield the same result
	// without changing Stats or VarianceRelativeHalfWidth.
	hw1 := detector.VarianceRelativeHalfWidth()
	if !detector.IsConverged() || !detector.IsConverged() {
		t.Fatalf("IsConverged changed on repeated calls")
	}
	if detector.VarianceRelativeHalfWidth() != hw1 {
		t.Fatalf("VarianceRelativeHalfWidth changed on repeated calls")
	}

	// Verify accuracy of converged estimate.
	st := detector.Stats()
	if math.Abs(st.StdDev()-targetStdDev) > 0.5 {
		t.Fatalf("StdDev %.4f too far from target %.4f", st.StdDev(), targetStdDev)
	}

	// Mutating the returned Stats snapshot must not affect detector state.
	st.Push(1e9)
	if detector.Stats().Count() != int64(stabilizedAt) {
		t.Fatalf("Stats() snapshot mutation leaked into detector")
	}
}

func TestConvergenceRejectsConstantPrefixAndSlowDrift(t *testing.T) {
	// Constant stream has s² = 0 so relative variance precision is undefined:
	// must NEVER report convergence (unlike the old window-spread heuristic).
	detConst, err := NewConvergenceDetector(16, 0.05)
	if err != nil {
		t.Fatalf("NewConvergenceDetector: %v", err)
	}
	for range 500 {
		if detConst.Push(7.0) {
			t.Fatalf("constant stream must not report variance convergence")
		}
	}
	if !math.IsNaN(detConst.VarianceRelativeHalfWidth()) {
		t.Fatalf("expected NaN relative half-width on constant stream, got %v", detConst.VarianceRelativeHalfWidth())
	}

	// Slow linear drift over 300 samples: the old 16-sample sliding-window
	// spread heuristic falsely triggered convergence at tol=0.12 (spread/var ≈ 2*16/300 ≈ 0.107),
	// whereas the M4 variance CI half-width is ≈ 1.96 * sqrt(0.8/300) ≈ 0.101 — and
	// at tol=0.05 neither 100 nor 300 samples falsely trigger.
	detDrift, err := NewConvergenceDetector(16, 0.05)
	if err != nil {
		t.Fatalf("NewConvergenceDetector: %v", err)
	}
	for i := range 300 {
		if detDrift.Push(100.0 + 0.01*float64(i)) {
			t.Fatalf("slow drift falsely converged at step %d (hw=%v)", i+1, detDrift.VarianceRelativeHalfWidth())
		}
	}

	// Reset restores initial unconverged state.
	detDrift.Reset()
	if detDrift.Stats().Count() != 0 || detDrift.IsConverged() {
		t.Fatalf("Reset did not clear detector state")
	}
}
