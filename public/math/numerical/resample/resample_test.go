package resample_test

import (
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/math/numerical/resample"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"
)

func TestM4PreservesEveryOneSampleSpike(t *testing.T) {
	const n = 200_000
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := range n {
		xs[i] = float64(i)
		ys[i] = math.Sin(float64(i) * 0.001)
	}
	// Plant sharp 1-sample positive and negative spikes across the series.
	spikes := []struct {
		idx int
		val float64
	}{
		{1234, 999.0},
		{50001, -777.0},
		{100000, 1234.5},
		{187654, -888.5},
	}
	for _, sp := range spikes {
		ys[sp.idx] = sp.val
	}

	outX, outY, st := resample.M4(xs, ys, resample.M4Options{
		ViewMin:      0,
		ViewMax:      float64(n - 1),
		WidthPx:      800,
		AssumeSorted: true,
	}, nil, nil)

	require.True(t, st.Resampled)
	require.LessOrEqual(t, len(outX), 4*800+4)
	require.Equal(t, len(outX), len(outY))

	for _, sp := range spikes {
		found := false
		for i := range outX {
			if outX[i] == float64(sp.idx) && outY[i] == sp.val {
				found = true
				break
			}
		}
		require.True(t, found, "spike at idx=%d val=%v was dropped by M4", sp.idx, sp.val)
	}
}

func TestM4PreservesNaNAndInfGapsInsideBucket(t *testing.T) {
	// 1000 points mapped to 20 pixels (50 points/pixel). Put a single NaN and
	// a single +Inf strictly in the middle of pixel buckets; neither may be
	// swallowed or poison min/max.
	const n = 1000
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := range n {
		xs[i] = float64(i)
		ys[i] = 10.0
	}
	ys[220] = 500.0       // spike just before NaN in same bucket
	ys[225] = math.NaN()  // gap inside bucket 4
	ys[230] = -400.0      // spike just after NaN in same bucket
	ys[625] = math.Inf(1) // +Inf inside bucket 12

	outX, outY, st := resample.M4(xs, ys, resample.M4Options{
		ViewMin:   0,
		ViewMax:   float64(n - 1),
		WidthPx:   20,
		MinPoints: 10,
	}, nil, nil)

	require.True(t, st.Resampled)

	// Count finite runs separated by NaN break sentinels: must be exactly 3 runs.
	runs := 0
	inRun := false
	foundPosSpike, foundNegSpike := false, false
	for i := range outX {
		if math.IsNaN(outX[i]) || math.IsNaN(outY[i]) {
			require.True(t, math.IsNaN(outX[i]) && math.IsNaN(outY[i]), "break sentinel must be (NaN, NaN)")
			inRun = false
			continue
		}
		require.False(t, math.IsInf(outY[i], 0), "Inf leaked into output")
		if !inRun {
			runs++
			inRun = true
		}
		if outX[i] == 220 && outY[i] == 500.0 {
			foundPosSpike = true
		}
		if outX[i] == 230 && outY[i] == -400.0 {
			foundNegSpike = true
		}
	}
	require.Equal(t, 3, runs, "two interior gaps must split output into 3 finite runs")
	require.True(t, foundPosSpike, "pre-gap spike inside same bucket lost")
	require.True(t, foundNegSpike, "post-gap spike inside same bucket lost")
}

func TestM4DoesNotLeakOffScreenSpikesIntoViewportEdge(t *testing.T) {
	// Zoomed into [400, 600] of a 1000-point flat series (y=1) with massive
	// off-screen spikes at x=100 (y=1e6) and x=900 (y=-1e6).
	const n = 1000
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := range n {
		xs[i] = float64(i)
		ys[i] = 1.0
	}
	ys[100] = 1e6
	ys[900] = -1e6

	for _, assumeSorted := range []bool{false, true} {
		outX, outY, st := resample.M4(xs, ys, resample.M4Options{
			ViewMin:      400,
			ViewMax:      600,
			WidthPx:      50,
			MinPoints:    10,
			AssumeSorted: assumeSorted,
		}, nil, nil)
		require.True(t, st.Resampled)
		require.Equal(t, 399.0, outX[0], "must bridge left edge with immediately preceding sample")
		require.Equal(t, 601.0, outX[len(outX)-1], "must bridge right edge with immediately following sample")
		for i, y := range outY {
			require.Equal(t, 1.0, y, "off-screen spike leaked at out[%d]=(%v,%v)", i, outX[i], y)
		}
	}
}

func TestM4PassesNonMonotonicParametricCurveThrough(t *testing.T) {
	// Unit circle: x reverses direction; M4 must leave it untouched.
	const n = 2000
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := range n {
		a := 2 * math.Pi * float64(i) / float64(n)
		xs[i] = math.Cos(a)
		ys[i] = math.Sin(a)
	}
	outX, outY, st := resample.M4(xs, ys, resample.M4Options{
		ViewMin:   -1,
		ViewMax:   1,
		WidthPx:   100,
		MinPoints: 10,
	}, nil, nil)
	require.True(t, st.NonMonotonic)
	require.False(t, st.Resampled)
	require.Equal(t, n, len(outX))
	require.Equal(t, n, len(outY))
}

func TestM4CrossViewportSingleSegmentSurvives(t *testing.T) {
	// Sparse series where no point lies inside [20, 80], only bridging endpoints.
	xs := []float64{0, 10, 100, 200, 300, 400}
	ys := []float64{0, 5, 15, 20, 25, 30}
	for _, assumeSorted := range []bool{false, true} {
		outX, outY, st := resample.M4(xs, ys, resample.M4Options{
			ViewMin:      20,
			ViewMax:      80,
			WidthPx:      10,
			MinPoints:    2,
			AssumeSorted: assumeSorted,
		}, nil, nil)
		require.True(t, st.Resampled)
		require.Equal(t, []float64{10, 100}, outX)
		require.Equal(t, []float64{5, 15}, outY)
	}
}

func TestM4LogScaleBucketingAndDomainBreak(t *testing.T) {
	// Series spanning 0.1..10000 with an invalid x<=0 sample in the middle.
	const n = 2000
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := range n {
		xs[i] = math.Pow(10, -1+5*float64(i)/float64(n-1))
		ys[i] = math.Sin(float64(i))
	}
	ys[50] = 42.0 // spike inside the low decade [0.1, 1]
	fwd := func(v float64) float64 {
		if v <= 0 {
			return math.NaN()
		}
		return math.Log10(v)
	}
	outX, outY, st := resample.M4(xs, ys, resample.M4Options{
		ViewMin:   0.1,
		ViewMax:   1e4,
		WidthPx:   100,
		FwdX:      fwd,
		MinPoints: 10,
	}, nil, nil)
	require.True(t, st.Resampled)
	found := false
	for i := range outX {
		if outX[i] == xs[50] && outY[i] == 42.0 {
			found = true
			break
		}
	}
	require.True(t, found, "spike in log-space lower decade must survive")
}

// Property test: for any monotonic finite series with arbitrary values and
// NaNs, M4 preserves the exact global min and max of every visible pixel
// column, never reverses x order, never fabricates points, and matches
// AssumeSorted=true vs AssumeSorted=false on finite xs.
func TestM4PropertyExtremaAndOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		widthPx := rapid.IntRange(4, 64).Draw(t, "widthPx")
		n := rapid.IntRange(widthPx*4+1, widthPx*12).Draw(t, "n")
		xs := make([]float64, n)
		ys := make([]float64, n)
		cur := rapid.Float64Range(-100, 100).Draw(t, "x0")
		for i := range n {
			cur += rapid.Float64Range(0, 2).Draw(t, "dx")
			xs[i] = cur
			if rapid.Float64Range(0, 1).Draw(t, "nanProb") < 0.05 {
				ys[i] = math.NaN()
			} else {
				ys[i] = rapid.Float64Range(-1000, 1000).Draw(t, "y")
			}
		}
		if xs[n-1] <= xs[0] {
			return
		}
		vMin := xs[0] + rapid.Float64Range(0, 0.3).Draw(t, "loFrac")*(xs[n-1]-xs[0])
		vMax := vMin + rapid.Float64Range(0.2, 0.7).Draw(t, "spanFrac")*(xs[n-1]-vMin)
		if !(vMax > vMin) {
			return
		}

		opts := resample.M4Options{ViewMin: vMin, ViewMax: vMax, WidthPx: widthPx, MinPoints: 4}
		outX, outY, st := resample.M4(xs, ys, opts, nil, nil)
		require.True(t, st.Resampled)
		require.Equal(t, len(outX), len(outY))

		// AssumeSorted must produce identical output on finite monotonic xs.
		optsSorted := opts
		optsSorted.AssumeSorted = true
		outXS, outYS, _ := resample.M4(xs, ys, optsSorted, nil, nil)
		require.Equal(t, len(outX), len(outXS))
		for i := range outX {
			if math.IsNaN(outX[i]) {
				require.True(t, math.IsNaN(outXS[i]) && math.IsNaN(outYS[i]))
			} else {
				require.Equal(t, outX[i], outXS[i])
				require.Equal(t, outY[i], outYS[i])
			}
		}

		// Monotonic non-decreasing finite x in output.
		prevX := math.Inf(-1)
		for i := range outX {
			if math.IsNaN(outX[i]) {
				continue
			}
			require.GreaterOrEqual(t, outX[i], prevX)
			prevX = outX[i]
		}

		// Every visible bucket's exact min and max y must appear in output.
		span := vMax - vMin
		bucketOf := func(x float64) int {
			b := int((x - vMin) / span * float64(widthPx))
			return min(max(b, 0), widthPx-1)
		}
		wantMin := make([]float64, widthPx)
		wantMax := make([]float64, widthPx)
		has := make([]bool, widthPx)
		for i := range n {
			if math.IsNaN(ys[i]) || xs[i] < vMin || xs[i] > vMax {
				continue
			}
			b := bucketOf(xs[i])
			if !has[b] {
				wantMin[b], wantMax[b], has[b] = ys[i], ys[i], true
			} else {
				wantMin[b] = min(wantMin[b], ys[i])
				wantMax[b] = max(wantMax[b], ys[i])
			}
		}
		gotMin := make([]float64, widthPx)
		gotMax := make([]float64, widthPx)
		gotHas := make([]bool, widthPx)
		for i := range outX {
			if math.IsNaN(outX[i]) || math.IsNaN(outY[i]) || outX[i] < vMin || outX[i] > vMax {
				continue
			}
			b := bucketOf(outX[i])
			if !gotHas[b] {
				gotMin[b], gotMax[b], gotHas[b] = outY[i], outY[i], true
			} else {
				gotMin[b] = min(gotMin[b], outY[i])
				gotMax[b] = max(gotMax[b], outY[i])
			}
		}
		for b := range widthPx {
			require.Equal(t, has[b], gotHas[b], "bucket %d occupancy mismatch", b)
			if has[b] {
				require.Equal(t, wantMin[b], gotMin[b], "bucket %d min lost", b)
				require.Equal(t, wantMax[b], gotMax[b], "bucket %d max lost", b)
			}
		}
	})
}
