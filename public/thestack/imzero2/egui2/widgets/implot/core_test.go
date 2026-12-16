package implot

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTickStepIsTheNearestRoundNumber(t *testing.T) {
	cases := []struct {
		raw  float64
		want float64
	}{
		{1.0, 1}, {1.4, 1}, {1.5, 2}, {3.1, 2}, {3.2, 5}, {7.0, 5}, {7.1, 10},
		{0.13, 0.1}, {0.34, 0.5}, {26, 20}, {81, 100}, {620, 500}, {8.14, 10},
		{0.00016, 0.0002}, {4.4e9, 5e9},
	}
	for _, tc := range cases {
		lead, exp := tickStep(tc.raw)
		if got := tickStepValue(lead, exp); got != tc.want {
			t.Errorf("tickStep(%v) = %v, want %v", tc.raw, got, tc.want)
		}
	}
	// Each finer step is the next of 5, 2, 1 below, across decades.
	lead, exp := 1, 1
	for _, want := range []float64{5, 2, 1, 0.5, 0.2, 0.1, 0.05} {
		lead, exp = tickStepFiner(lead, exp)
		if got := tickStepValue(lead, exp); got != want {
			t.Errorf("finer step = %v, want %v", got, want)
		}
	}
}

// majorsOf returns the labels of the major ticks, in axis order.
func majorsOf(ticks []tick) (labels []string) {
	for _, tk := range ticks {
		if tk.major {
			labels = append(labels, tk.label)
		}
	}
	return
}

// An axis carries the labels it has room for. The step used to be sized for
// the range rounded up to a round number, which left the axis of the first
// case with the one label "50".
func TestLocateTicksFillsTheAxis(t *testing.T) {
	cases := []struct {
		name       string
		rng        Range
		sizePx     float32
		pxPerMajor float32
		want       string
	}{
		{"a value axis from 5 to 62", Range{5, 62}, 335, tickPxPerMajorY, "10 20 30 40 50 60"},
		{"the same axis, short", Range{5, 62}, 120, tickPxPerMajorY, "20 40 60"},
		{"a unit range", Range{0, 1}, 300, tickPxPerMajorY, "0 0.2 0.4 0.6 0.8 1.0"},
		{"an x axis keeps wider slots", Range{2014, 2026}, 900, tickPxPerMajorX, "2014 2015 2016 2017 2018 2019 2020 2021 2022 2023 2024 2025 2026"},
		{"a narrow x axis", Range{2014, 2026}, 300, tickPxPerMajorX, "2015 2020 2025"},
		{"large values", Range{0, 44000}, 300, tickPxPerMajorY, "0 10k 20k 30k 40k"},
	}
	for _, tc := range cases {
		got := strings.Join(majorsOf(locateTicks(tc.rng, tc.sizePx, tc.pxPerMajor, nil)), " ")
		if got != tc.want {
			t.Errorf("%s: majors %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Whatever the range and however short the axis, two labels are kept where
// a finer step has them: one label does not say how far apart two values are.
func TestLocateTicksKeepsTwoLabels(t *testing.T) {
	for _, rng := range []Range{{5, 62}, {0.31, 0.47}, {-3, 4}, {98, 131}, {1e6 + 1, 1e6 + 9}, {-0.004, 0.011}} {
		for _, sizePx := range []float32{16, 40, 70, 150, 400, 1600} {
			for _, per := range []float32{tickPxPerMajorX, tickPxPerMajorY} {
				if n := len(majorsOf(locateTicks(rng, sizePx, per, nil))); n < 2 {
					t.Errorf("%v at %gpx (%g per major): %d labelled ticks, want at least 2", rng, sizePx, per, n)
				}
			}
		}
	}
}

// The step depends on the range's size and the axis's length, not on where
// the range starts: a pan moves the ticks with the data and changes none.
func TestLocateTicksStepHoldsUnderPan(t *testing.T) {
	stepOf := func(rng Range) float64 {
		var prev float64
		var have bool
		for _, tk := range locateTicks(rng, 335, tickPxPerMajorY, nil) {
			if !tk.major {
				continue
			}
			if have {
				return tk.value - prev
			}
			prev, have = tk.value, true
		}
		t.Fatalf("%v: fewer than two majors", rng)
		return 0
	}
	want := stepOf(Range{5, 62})
	for off := -40.0; off <= 40; off += 0.7 {
		if got := stepOf(Range{5 + off, 62 + off}); math.Abs(got-want) > 1e-9 {
			t.Fatalf("panned by %v: step %v, want %v", off, got, want)
		}
	}
}

// Minor ticks fall on round values and keep their distance.
func TestTickMinorsPer(t *testing.T) {
	cases := []struct {
		lead   int
		stepPx float32
		want   int
	}{
		{1, 90, 5}, {1, 52, 2}, {1, 20, 1},
		{2, 90, 4}, {2, 40, 2}, {2, 20, 1},
		{5, 90, 5}, {5, 60, 1},
	}
	for _, tc := range cases {
		if got := tickMinorsPer(tc.lead, tc.stepPx); got != tc.want {
			t.Errorf("tickMinorsPer(%d, %g) = %d, want %d", tc.lead, tc.stepPx, got, tc.want)
		}
	}
}

func TestLocateTicksBasics(t *testing.T) {
	ticks := locateTicks(Range{0, 10}, 500, tickPxPerMajorX, nil)
	if len(ticks) == 0 {
		t.Fatal("no ticks located")
	}
	majors := 0
	for _, tk := range ticks {
		if tk.value < 0 || tk.value > 10 {
			t.Errorf("tick %v outside range", tk.value)
		}
		if tk.major {
			majors++
			if tk.label == "" {
				t.Errorf("major tick %v without label", tk.value)
			}
		}
	}
	if majors < 2 {
		t.Errorf("expected ≥2 major ticks, got %d", majors)
	}
}

func TestTickLabelsExact(t *testing.T) {
	// Accumulated float walk must not leak into labels (0.30000000000000004).
	ticks := locateTicks(Range{0, 1}, 400, tickPxPerMajorX, nil)
	for _, tk := range ticks {
		if !tk.major {
			continue
		}
		if strings.Contains(tk.label, "0000") || len(tk.label) > 8 {
			t.Errorf("suspicious tick label %q", tk.label)
		}
	}
}

func TestLocateTicksZeroCrossing(t *testing.T) {
	// The major that lands on the crossing must be exactly zero. It used to
	// arrive as the walk's own drift — -5.551115123125783e-17 for [-0.5, 0.5] at
	// 450 px — which formatTick's scientific branch printed verbatim, so a
	// boxenplot's argument axis read "-0.4 -0.2 -5.551e-17 0.2 0.4".
	cases := []struct {
		rng    Range
		sizePx float32
	}{
		{Range{-0.5, 0.5}, 450}, {Range{-0.5, 0.5}, 600}, {Range{-0.45, 0.45}, 450},
		{Range{-0.3, 0.3}, 450}, {Range{-0.6, 0.6}, 900}, {Range{-1, 1}, 900},
		{Range{-7.3, 2.9}, 600}, {Range{-5e-5, 5e-5}, 600}, {Range{-1e6, 1e6}, 1200},
	}
	for _, tc := range cases {
		zeros := 0
		for _, tk := range locateTicks(tc.rng, tc.sizePx, tickPxPerMajorX, nil) {
			if !tk.major {
				continue
			}
			if tk.value == 0 {
				zeros++
				if tk.label != "0" {
					t.Errorf("%v at %gpx: zero major labelled %q", tc.rng, tc.sizePx, tk.label)
				}
				continue
			}
			// Any other major this close to zero is drift wearing a tick's label.
			if math.Abs(tk.value) < 1e-9*tc.rng.Size() {
				t.Errorf("%v at %gpx: major %g labelled %q is drift, not a tick",
					tc.rng, tc.sizePx, tk.value, tk.label)
			}
		}
		if zeros != 1 {
			t.Errorf("%v at %gpx: %d majors at zero, want exactly 1", tc.rng, tc.sizePx, zeros)
		}
	}
}

func TestLocateTicksEndpointTick(t *testing.T) {
	// The accumulating walk overshot Max by its own drift, so rng.Contains
	// dropped the endpoint major; the indexed walk lands on it.
	found := false
	for _, tk := range locateTicks(Range{0.5, 1.5}, 900, tickPxPerMajorX, nil) {
		if tk.major && tk.label == "1.5" {
			found = true
		}
	}
	if !found {
		t.Error("major tick at the range maximum missing")
	}
}

func TestSnapTickDecimal(t *testing.T) {
	cases := []struct {
		name          string
		v, step, want float64
	}{
		{"drift at the zero crossing", -5.551115123125783e-17, 0.2, 0},
		{"one rounding of i*step", 1.2000000000000002, 0.4, 1.2},
		{"walk noise below the step", 0.30000000000000004, 0.1, 0.3},
		{"exact zero", 0, 0.2, 0},
		// A genuinely tiny tick is not drift: it must survive to be labelled
		// with the exponent it has earned.
		{"legitimately small tick", -2e-7, 1e-7, -2e-7},
		// Below 1e-12 the power-of-ten scale factor stops being exact, so the
		// value is left as it came rather than snapped onto an inexact grid.
		{"scale factor out of range", -2e-15, 1e-15, -2e-15},
	}
	for _, tc := range cases {
		if got := snapTickDecimal(tc.v, tc.step); got != tc.want {
			t.Errorf("%s: snapTickDecimal(%g, %g) = %.20g, want %.20g",
				tc.name, tc.v, tc.step, got, tc.want)
		}
	}
}

func TestTransformRoundTrip(t *testing.T) {
	tr := newTransform(Range{-3, 7}, Range{10, 250}, ScaleLinear, ScaleLinear, 40, 20, 500, 300)
	for _, v := range []float64{-3, 0, 3.21, 7} {
		back := tr.plotX(tr.pxX(v))
		if math.Abs(back-v) > 1e-4 {
			t.Errorf("x round-trip %v -> %v", v, back)
		}
	}
	for _, v := range []float64{10, 42.5, 250} {
		back := tr.plotY(tr.pxY(v))
		if math.Abs(back-v) > 1e-3 {
			t.Errorf("y round-trip %v -> %v", v, back)
		}
	}
	// y inversion: larger plot value = smaller pixel y.
	if tr.pxY(250) >= tr.pxY(10) {
		t.Error("y axis not inverted")
	}
}

func TestLogTransformRoundTrip(t *testing.T) {
	tr := newTransform(Range{0.1, 1000}, Range{1, 100}, ScaleLog10, ScaleLog10, 40, 20, 500, 300)
	for _, v := range []float64{0.1, 1, 32.5, 1000} {
		back := tr.plotX(tr.pxX(v))
		if math.Abs(back-v)/v > 1e-4 {
			t.Errorf("log x round-trip %v -> %v", v, back)
		}
	}
	// Equal pixel spacing per decade: 1→10 and 10→100 must span the same px.
	d1 := tr.pxX(10) - tr.pxX(1)
	d2 := tr.pxX(100) - tr.pxX(10)
	if math.Abs(float64(d1-d2)) > 0.01 {
		t.Errorf("decades not equally spaced: %v vs %v", d1, d2)
	}
}

func TestSymLogRoundTrip(t *testing.T) {
	tr := newTransform(Range{-1000, 1000}, Range{0, 1}, ScaleSymLog, ScaleLinear, 0, 0, 600, 100)
	for _, v := range []float64{-1000, -1, 0, 2.5, 1000} {
		back := tr.plotX(tr.pxX(v))
		if math.Abs(back-v) > math.Max(1e-3, math.Abs(v)*1e-3) {
			t.Errorf("symlog round-trip %v -> %v", v, back)
		}
	}
	// Symmetry: ±v sit mirrored about the center.
	if math.Abs(float64(tr.pxX(0)-300)) > 0.01 {
		t.Errorf("symlog zero not centered: %v", tr.pxX(0))
	}
}

func TestLog10Ticks(t *testing.T) {
	ticks := locateTicksLog10(Range{0.5, 2000}, nil)
	var majors []float64
	for _, tk := range ticks {
		if tk.major {
			majors = append(majors, tk.value)
		}
	}
	want := []float64{1, 10, 100, 1000}
	if len(majors) != len(want) {
		t.Fatalf("majors = %v, want %v", majors, want)
	}
	for i := range want {
		if math.Abs(majors[i]-want[i]) > 1e-9 {
			t.Errorf("major[%d] = %v, want %v", i, majors[i], want[i])
		}
	}
}

func TestTimeTicks(t *testing.T) {
	// 48 h window starting mid-hour: ticks must snap to unit boundaries.
	t0 := float64(1_780_000_000) // fixed epoch, keeps the test deterministic
	ticks := locateTicksTime(Range{t0, t0 + 48*3600}, 500, nil, nil)
	if len(ticks) < 2 {
		t.Fatalf("too few time ticks: %d", len(ticks))
	}
	if len(ticks) > 8 {
		t.Errorf("too many time ticks for the density: %d", len(ticks))
	}
	step := ticks[1].value - ticks[0].value
	for i := 1; i < len(ticks); i++ {
		if d := ticks[i].value - ticks[i-1].value; math.Abs(d-step) > 1 {
			t.Errorf("uneven time step: %v vs %v", d, step)
		}
	}
	for _, tk := range ticks {
		if tk.label == "" {
			t.Errorf("time tick %v without label", tk.value)
		}
		if int64(tk.value)%3600 != 0 {
			t.Errorf("time tick %v not on an hour boundary", tk.value)
		}
	}
}

func TestSanitizeScaledLog(t *testing.T) {
	r := sanitizeScaled(Range{-5, 100}, ScaleLog10)
	if r.Min <= 0 {
		t.Errorf("log sanitize left non-positive min: %+v", r)
	}
	r = sanitizeScaled(Range{-5, -1}, ScaleLog10)
	if r.Min <= 0 || r.Max <= 0 {
		t.Errorf("log sanitize of all-negative range: %+v", r)
	}
}

func TestSanitize(t *testing.T) {
	r := Range{5, 5}.sanitize()
	if r.Size() <= 0 {
		t.Error("degenerate range not widened")
	}
	r = Range{math.NaN(), 3}.sanitize()
	if r != (Range{0, 1}) {
		t.Errorf("NaN range not reset: %+v", r)
	}
	r = Range{4, 1}.sanitize()
	if r.Min != 1 || r.Max != 4 {
		t.Errorf("inverted range not swapped: %+v", r)
	}
}

func TestBinSamples(t *testing.T) {
	samples := []float64{0, 0.1, 0.2, 0.5, 0.9, 1.0, math.NaN()}
	counts, lo, width, n := binSamples(samples, 4, false)
	if n != 6 {
		t.Fatalf("n = %d, want 6", n)
	}
	if lo != 0 || math.Abs(width-0.25) > 1e-12 {
		t.Errorf("lo=%v width=%v", lo, width)
	}
	sum := 0.0
	for _, cn := range counts {
		sum += cn
	}
	if sum != 6 {
		t.Errorf("counts sum %v, want 6 (max sample must clamp into last bin)", sum)
	}
	// Density integrates to one.
	dcounts, _, dw, _ := binSamples(samples, 4, true)
	integ := 0.0
	for _, cn := range dcounts {
		integ += cn * dw
	}
	if math.Abs(integ-1) > 1e-9 {
		t.Errorf("density integral %v, want 1", integ)
	}
	// Sturges default: n=6 → ceil(log2 6)+1 = 4 bins.
	sc, _, _, _ := binSamples(samples, 0, false)
	if len(sc) != 4 {
		t.Errorf("sturges bins = %d, want 4", len(sc))
	}
}

func TestBin2DOrientation(t *testing.T) {
	// One point at max-y must land in row 0 (top), one at min-y in the last row.
	xs := []float64{0, 1}
	ys := []float64{0, 1}
	values, _, _, _, _, ok := bin2D(xs, ys, 2, 2)
	if !ok {
		t.Fatal("bin2D failed")
	}
	// (x=1, y=1) → top-right = row 0, col 1; (x=0, y=0) → bottom-left = row 1, col 0.
	if values[0*2+1] != 1 || values[1*2+0] != 1 {
		t.Errorf("orientation wrong: %v", values)
	}
}

func TestHashF64s(t *testing.T) {
	a := []float64{1, 2, 3}
	b := []float64{1, 2, 3}
	cc := []float64{1, 2, 3.0000001}
	if hashF64s(a) != hashF64s(b) {
		t.Error("hash not stable")
	}
	if hashF64s(a) == hashF64s(cc) {
		t.Error("hash not sensitive")
	}
}

func TestAxisLinkAdoption(t *testing.T) {
	// Two axes sharing pointers: an external write is adopted; own writes
	// are not re-adopted (the gesture wins).
	lo, hi := 0.0, 10.0
	var a, b axisState
	adopt := func(ax *axisState) {
		if lo != ax.lastLinkMin || hi != ax.lastLinkMax {
			ax.rng = Range{lo, hi}
		}
		ax.linkMin, ax.linkMax = &lo, &hi
	}
	write := func(ax *axisState) {
		*ax.linkMin = ax.rng.Min
		*ax.linkMax = ax.rng.Max
		ax.lastLinkMin, ax.lastLinkMax = ax.rng.Min, ax.rng.Max
	}
	adopt(&a)
	write(&a) // a settles 0..10
	adopt(&b)
	write(&b)
	// b pans to 5..15 and writes.
	b.rng = Range{5, 15}
	write(&b)
	// a's next frame: values moved externally → adopt.
	adopt(&a)
	if a.rng != (Range{5, 15}) {
		t.Errorf("a did not adopt external move: %+v", a.rng)
	}
	write(&a)
	// a pans itself to 2..12; on adopt it must KEEP its own gesture.
	a.rng = Range{2, 12}
	adopt(&a)
	if a.rng != (Range{2, 12}) {
		t.Errorf("a re-adopted its own values over its gesture: %+v", a.rng)
	}
}

// An axis that reaches five digits is written in one unit, taken from its
// largest label, with the decimals its step needs in that unit; zero carries
// no letter; and an axis below five digits is written as before.
func TestLocateTicksWritesLargeValuesInOneUnit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rng    Range
		sizePx float32
		want   string
	}{
		{"thousands", Range{0, 44000}, 335, "0 10k 20k 30k 40k"},
		{"a step below the unit", Range{0, 12500}, 335, "0 2k 4k 6k 8k 10k 12k"},
		{"millions, with the decimal the step needs", Range{0, 1.3e6}, 335, "0 0.2M 0.4M 0.6M 0.8M 1.0M 1.2M"},
		{"across zero", Range{-2.5e9, 2.5e9}, 300, "-2G -1G 0 1G 2G"},
		{"four digits stay digits", Range{0, 9000}, 240, "0 2000 4000 6000 8000"},
		{"past the letters, an exponent", Range{0, 4e15}, 240, "0 1e+15 2e+15 3e+15 4e+15"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, tk := range locateTicks(tc.rng, tc.sizePx, tickPxPerMajorY, nil) {
				if tk.major {
					got = append(got, tk.label)
				}
			}
			require.Equal(t, tc.want, strings.Join(got, " "))
		})
	}
}

// A value that stands alone takes the unit of its own magnitude, and one
// that rounding carries into the next unit takes that one.
func TestFormatTickUnits(t *testing.T) {
	require.Equal(t, "99999.50", formatTick(99999.5, 2), "below six figures the decimals asked for")
	require.Equal(t, "123.5k", formatTick(123456, 2))
	require.Equal(t, "-1.5M", formatTick(-1.5e6, 2))
	require.Equal(t, "1M", formatTick(999960, 2), "999.96k rounds to a thousand thousands")
	require.Equal(t, "2.5e+15", formatTick(2.5e15, 2))
	require.Equal(t, "2e-05", formatTick(2e-5, 2))
	require.Equal(t, "10k", formatLogTick(1e4))
	require.Equal(t, "1000", formatLogTick(1e3))
	require.Equal(t, "100M", formatLogTick(1e8))
}
