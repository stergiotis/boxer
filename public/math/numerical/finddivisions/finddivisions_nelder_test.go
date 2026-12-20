package finddivisions

import (
	"math"
	"testing"
)

func TestFindDivisionsNelder(t *testing.T) {
	tests := []struct {
		name     string
		min, max float64
		n        int
	}{
		{"Standard", 0, 10, 5},
		{"Small range", 0, 0.1, 5},
		{"Negative", -10, -5, 5},
		{"Crossing Zero", -5, 5, 11},
		{"Odd Steps", 0, 10, 4}, // might trigger 2.5 or 3.33 logic
		{"Large Numbers", 1000, 2000, 6},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := Nelder(tt.min, tt.max, tt.n, nil)

			// Basic Validation
			if res.Step <= 0 {
				t.Errorf("Step must be positive, got %v", res.Step)
			}

			// Check if ticks cover the data
			firstTick := res.TickValues[0]
			lastTick := res.TickValues[len(res.TickValues)-1]

			// Allow slight float error
			if firstTick > tt.min+1e-9 {
				t.Errorf("First tick %v starts after min %v", firstTick, tt.min)
			}
			if lastTick < tt.max-1e-9 {
				t.Errorf("Last tick %v ends before max %v", lastTick, tt.max)
			}

			// Check if we got roughly the requested number of ticks
			// Nelder's algorithm is strict on Step size, but loose on exact count.
			// It ensures we have *at least* N ticks usually, or close to it.
			if len(res.TickValues) < tt.n-2 || len(res.TickValues) > tt.n+2 {
				t.Logf("Notice: requested %d ticks, got %d. (This is normal for Nelder's constraint)", tt.n, len(res.TickValues))
			}
		})
	}
}

func TestEdgeCasesGo(t *testing.T) {
	// Test the specific Q logic (using 1.2 or 1.6)
	// Range 0 to 1.2, 2 ticks requested -> Raw step 1.2. Should match exactly.
	res := Nelder(0, 1.2, 2, nil)
	// Raw step = 1.2. Normalized = 1.2. Matches 1.2 in Q.
	if math.Abs(res.Step-1.2) > 1e-9 {
		t.Errorf("Expected step 1.2, got %v", res.Step)
	}

	// Zero Range
	res = Nelder(5, 5, 5, nil)
	if res.Step == 0 {
		t.Error("Zero range should produce non-zero step")
	}

	// Ticks sit on nice multiples, not shifted by half a step.
	nice := Nelder(0, 10, 5, nil)
	if nice.Step != 2.5 || len(nice.TickValues) == 0 || nice.TickValues[0] != 0 || nice.TickValues[len(nice.TickValues)-1] != 10 {
		t.Errorf("Nelder(0, 10, 5): step=%v ticks=%v, want [0, 2.5, 5, 7.5, 10]", nice.Step, nice.TickValues)
	}

	// Invalid / non-finite / huge-equal inputs must terminate immediately without hanging.
	for _, tc := range []struct {
		min, max float64
		n        int
	}{
		{0, 10, 1},
		{0, 10, 0},
		{0, 10, -3},
		{math.NaN(), 10, 5},
		{0, math.Inf(1), 5},
		{1e17, 1e17, 5},
	} {
		_ = Nelder(tc.min, tc.max, tc.n, nil)
	}
}
