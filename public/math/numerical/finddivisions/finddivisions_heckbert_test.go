package finddivisions

import (
	"math"
	"testing"
)

func TestCalculateTicks(t *testing.T) {
	tests := []struct {
		name         string
		min, max     float64
		desiredTicks int
		wantSpacing  float64
	}{
		{"Standard range", 0, 10, 5, 2.0},
		{"0 to 1", 0, 1.0, 5, 0.2},
		{"Negative range", -10, 10, 5, 5.0},
		{"Small numbers", 0.0, 0.1, 5, 0.02},
		{"Large numbers", 0, 10000, 5, 2000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Heckbert(tt.min, tt.max, tt.desiredTicks)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}

			if got.Step != tt.wantSpacing {
				t.Errorf("Step = %v, want %v", got.Step, tt.wantSpacing)
			}
			if len(got.TickValues) < 2 {
				t.Errorf("Too few ticks generated: %d", len(got.TickValues))
			}
			if got.TickValues[0] > tt.min {
				t.Errorf("First tick %f is greater than min %f", got.TickValues[0], tt.min)
			}
			if got.TickValues[len(got.TickValues)-1] < tt.max {
				t.Errorf("Last tick %f is less than max %f", got.TickValues[len(got.TickValues)-1], tt.max)
			}
		})
	}
}

func TestEdgeCases(t *testing.T) {
	// Case: Min equals Max
	res, err := Heckbert(10, 10, 5)
	if err != nil {
		t.Fatalf("Error on equal min/max: %v", err)
	}
	if len(res.TickValues) != 1 || res.TickValues[0] != 10 {
		t.Error("Should return single tick for equal min/max")
	}

	// Case: Desired ticks too low
	_, err = Heckbert(0, 100, 1)
	if err == nil {
		t.Error("Should error if desiredTicks < 2")
	}

	// Non-finite inputs and range overflow return errors.
	for _, r := range [][2]float64{
		{math.NaN(), 1},
		{0, math.Inf(1)},
		{-math.MaxFloat64, math.MaxFloat64},
	} {
		if _, err := Heckbert(r[0], r[1], 5); err == nil {
			t.Errorf("Heckbert(%v, %v) expected error", r[0], r[1])
		}
	}

	// Exact decimal multiple should not overshoot down to an extra tick (0.3/0.1 = 2.9999999999999996).
	exact, err := Heckbert(0.3, 0.7, 5)
	if err != nil {
		t.Fatalf("Heckbert(0.3, 0.7): %v", err)
	}
	if exact.Step != 0.1 || exact.ViewMin != 0.3 || exact.ViewMax != 0.7 {
		t.Errorf("Heckbert(0.3, 0.7): got step=%v view=[%v, %v], want step=0.1 view=[0.3, 0.7]",
			exact.Step, exact.ViewMin, exact.ViewMax)
	}
}
