package implot

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Ticks in a zone fall on that zone's calendar boundaries, across a DST
// change: Europe/Zurich leaves summer time on 2026-10-25, a 25-hour day.
func TestTimeTicksInFollowsTheZone(t *testing.T) {
	zrh, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Skipf("no tz database: %v", err)
	}
	from := time.Date(2026, 10, 22, 12, 0, 0, 0, zrh)
	to := time.Date(2026, 10, 28, 12, 0, 0, 0, zrh)
	values, labels := TimeTicksIn(float64(from.Unix()), float64(to.Unix()), 600, zrh)
	if len(values) < 3 || len(values) != len(labels) {
		t.Fatalf("ticks %v labels %v", values, labels)
	}
	var sawLongDay bool
	for i, v := range values {
		at := time.Unix(int64(v), 0).In(zrh)
		if at.Hour() != 0 || at.Minute() != 0 {
			t.Errorf("tick %d (%q) at %v, want a Zurich midnight", i, labels[i], at)
		}
		if i > 0 && v-values[i-1] == 25*3600 {
			sawLongDay = true
		}
	}
	if !sawLongDay {
		t.Errorf("no 25-hour step across 2026-10-25 in %v", values)
	}
	utc, _ := TimeTicksIn(float64(from.Unix()), float64(to.Unix()), 600, nil)
	if len(utc) == 0 || time.Unix(int64(utc[0]), 0).UTC().Hour() != 0 {
		t.Errorf("a nil zone does not tick on UTC midnights: %v", utc)
	}
}

// locateTicksTime locates a time axis's ticks without a last step.
func locateTicksTime(rng Range, sizePx float32, loc *time.Location, dst []tick) []tick {
	return new(axisTime).locateTicks(rng, tickOpts{sizePx: sizePx, pxPerMajor: tickPxPerMajorX}, loc, dst)
}

func contextOf(ax *axisTime) (out []string) {
	for _, run := range ax.contextRuns() {
		out = append(out, run.Label)
	}
	return out
}

func labelsOf(ticks []tick) (out []string) {
	for _, tk := range ticks {
		out = append(out, tk.label)
	}
	return out
}

func TestTimeAxisContext(t *testing.T) {
	at := func(tm time.Time) float64 { return unixSeconds(tm) }
	opts := tickOpts{sizePx: 600, pxPerMajor: tickPxPerMajorX}
	noon := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name    string
		span    time.Duration
		context []string
		merged  []string
	}{
		{"a quarter second", 250 * time.Millisecond, []string{"Dec 30 2026"},
			[]string{"12:00:00.000", "12:00:00.050", "12:00:00.100", "12:00:00.150", "12:00:00.200", "12:00:00.250"}},
		{"ten seconds", 10 * time.Second, []string{"Dec 30 2026"},
			[]string{"12:00:00", "12:00:02", "12:00:04", "12:00:06", "12:00:08", "12:00:10"}},
		{"a day", 24 * time.Hour, []string{"Dec 30 2026", "Dec 31 2026"},
			[]string{"12:00", "16:00", "20:00", "Dec 31 2026", "04:00", "08:00", "12:00"}},
		{"five days", 5 * 24 * time.Hour, []string{"2026", "2027"},
			[]string{"Dec 31 2026", "2027", "Jan 2", "Jan 3", "Jan 4"}},
		{"ten months", 300 * 24 * time.Hour, []string{"2027"},
			[]string{"Jan 2027", "Mar", "May", "Jul", "Sep"}},
		{"ten years", 3650 * 24 * time.Hour, nil, []string{"2028", "2030", "2032", "2034", "2036"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var ax axisTime
			ticks := ax.locateTicks(Range{at(noon), at(noon.Add(c.span))}, opts, nil, nil)
			require.Equal(t, c.context, contextOf(&ax))
			ax.mergeContext(ticks)
			require.Equal(t, c.merged, labelsOf(ticks))
			// The merged texts are this frame's; the layout kept for the
			// next one is as it was.
			again := ax.locateTicks(Range{at(noon), at(noon.Add(c.span))}, opts, nil, nil)
			ax.mergeContext(again)
			require.Equal(t, c.merged, labelsOf(again))
		})
	}
}

// The date of a view that opens shortly before midnight gives way to the
// date that midnight starts; with room for both, both are shown.
func TestTimeAxisContextPlacement(t *testing.T) {
	day := time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		before time.Duration
		want   []string
	}{
		{time.Hour, []string{"May 4 2026"}},
		{12 * time.Hour, []string{"May 4 2026", "May 3 2026"}},
	} {
		rng := Range{unixSeconds(day.Add(-c.before)), unixSeconds(day.Add(24*time.Hour - c.before - time.Second))}
		var ax axisTime
		ticks := ax.locateTicks(rng, tickOpts{sizePx: 900, pxPerMajor: 30}, nil, nil)
		pxX := func(v float64) float32 { return 40 + float32((v-rng.Min)/rng.Size()*900) }
		var got []string
		for _, pl := range ax.placeContext(ticks, pxX, 1, 949, nil) {
			got = append(got, pl.label)
			half := monoTextWidth(pl.label, tickFontSize) / 2
			require.GreaterOrEqual(t, pl.center-half, float32(1))
			require.LessOrEqual(t, pl.center+half, float32(949))
		}
		require.Equal(t, c.want, got)
	}
}

// The distance asked for holds the widest label, also where a last step is
// kept past it.
func TestTimeAxisLabelsFit(t *testing.T) {
	widest := monoTextWidth("00:00:00.000", tickFontSize) + tickLabelGap
	require.Less(t, widest, tickPxPerMajorX/(1+timeHysteresis))
	var ax axisTime
	start := unixSeconds(time.Date(2026, 8, 1, 3, 4, 5, 0, time.UTC))
	for span := 0.02; span < 1e10; span *= 1.01 {
		ticks := ax.locateTicks(Range{start, start + span}, tickOpts{sizePx: 500, pxPerMajor: tickPxPerMajorX}, nil, nil)
		require.NotEmpty(t, ticks, "span %v", span)
		for i := 1; i < len(ticks); i++ {
			px := float32((ticks[i].value - ticks[i-1].value) / span * 500)
			w := (monoTextWidth(ticks[i].label, tickFontSize) + monoTextWidth(ticks[i-1].label, tickFontSize)) / 2
			require.GreaterOrEqual(t, px, w, "span %v: %q %q", span, ticks[i-1].label, ticks[i].label)
		}
	}
}

// A zoom far out, an empty range and a view below a millisecond end and do
// not panic.
func TestTimeAxisExtremeRanges(t *testing.T) {
	for _, rng := range []Range{{-1e300, 1e300}, {1e200, 2e200}, {-1e18, 1e18}, {5, 5}, {0, 1e-6}, {math.NaN(), 1}, {-7e10, 3e11}} {
		ticks := locateTicksTime(rng, 600, nil, nil)
		require.LessOrEqual(t, len(ticks), 128, "%v", rng)
	}
}

// A box with the height for it has the row, a short one does not; either way
// the axis is drawn inside the box.
func TestTimeAxisContextRowTakesItsHeight(t *testing.T) {
	area := func(h float32, scale ScaleE) (float32, int) {
		p := newTestPlot()
		p.w, p.h = 600, h
		p.st.x.scale = scale
		p.st.x.rng = Range{1_780_000_000, 1_780_000_000 + 48*3600}
		p.st.y.rng = Range{0, 1}
		_, _, _, areaH := p.layoutFrame(1, p.maxBandLanes())
		return areaH, len(p.st.xContext)
	}
	plain, _ := area(300, ScaleLinear)
	tall, n := area(300, ScaleTime)
	require.Equal(t, plain-tickLabelLaneH, tall)
	require.NotZero(t, n)
	plain, _ = area(80, ScaleLinear)
	short, n := area(80, ScaleTime)
	require.Equal(t, plain, short)
	require.Zero(t, n)
}
