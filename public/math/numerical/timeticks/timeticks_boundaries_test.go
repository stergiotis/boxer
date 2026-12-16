package timeticks

import (
	"testing"
	"time"
)

func zone(t *testing.T, name string) (loc *time.Location) {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("no tz database: %v", err)
	}
	return
}

// TestTicksDoNotDependOnTheViewsStart: for every rung, the ticks of a view
// that starts later are the ticks of the first one that lie in it, across a
// year's end and both clock changes.
func TestTicksDoNotDependOnTheViewsStart(t *testing.T) {
	for _, name := range []string{"UTC", "Europe/Zurich", "Asia/Kathmandu", "America/New_York"} {
		loc := zone(t, name)
		for _, around := range []time.Time{
			time.Date(2026, 12, 31, 22, 0, 0, 0, loc),
			time.Date(2026, 10, 25, 1, 17, 0, 0, loc),
			time.Date(2026, 3, 29, 1, 17, 0, 0, loc),
			time.Date(2026, 11, 1, 0, 40, 0, 0, loc),
		} {
			for _, step := range uplotLadder {
				d := step.ApproxDuration()
				if step.Unit == TimeStepUnitYear && step.Count > 25 {
					continue // the span would pass time.Duration's bound
				}
				lo, hi := around.Add(-5*d), around.Add(5*d)
				all := generateTicks(lo, hi, step, loc)
				if len(all) < 8 || len(all) > 13 {
					t.Errorf("%s %v %+v: %d ticks over ten steps", name, around, step, len(all))
				}
				for k := 1; k <= 7; k++ {
					from := lo.Add(time.Duration(k) * d / 2)
					want := all
					for len(want) > 0 && want[0].Before(from) {
						want = want[1:]
					}
					got := generateTicks(from, hi, step, loc)
					if len(got) != len(want) {
						t.Errorf("%s %+v from %v: %v, want %v", name, step, from, got, want)
						continue
					}
					for i := range got {
						if !got[i].Equal(want[i]) {
							t.Errorf("%s %+v from %v: tick %d at %v, want %v", name, step, from, i, got[i], want[i])
						}
					}
				}
			}
		}
	}
}

// TestTicksAcrossTheRepeatedHour: no quarter hour is left out when a view
// starts in the first or the second pass of the hour the clocks repeat.
func TestTicksAcrossTheRepeatedHour(t *testing.T) {
	loc := zone(t, "Europe/Zurich")
	first := time.Date(2026, 10, 25, 0, 5, 0, 0, time.UTC) // 02:05 CEST
	for _, from := range []time.Time{first, first.Add(time.Hour)} {
		ticks := generateTicks(from, from.Add(2*time.Hour), TimeStep{TimeStepUnitMinute, 15}, loc)
		if len(ticks) != 8 || ticks[0].Sub(from) != 10*time.Minute {
			t.Errorf("from %v: %v", from, ticks)
		}
	}
}

func TestWeeksStartOnMondays(t *testing.T) {
	from := time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, n := range []int64{7, 14} {
		for _, at := range generateTicks(from, from.AddDate(20, 0, 0), TimeStep{TimeStepUnitDay, n}, time.UTC) {
			if at.Weekday() != time.Monday {
				t.Fatalf("%d days: %v is a %v", n, at, at.Weekday())
			}
		}
	}
}

// TestEveryViewHasATick: whatever the span and however short the axis.
func TestEveryViewHasATick(t *testing.T) {
	start := time.Date(2026, 2, 27, 23, 59, 59, 987e6, time.UTC)
	for ms := 10.0; ms < 3e12; ms *= 1.07 {
		for _, width := range []int32{20, 90, 170, 400} {
			for k := range 5 {
				from := start.Add(time.Duration(float64(k) * 0.37 * ms * float64(time.Millisecond)))
				if l := TimeTicks(from, from.Add(time.Duration(ms*float64(time.Millisecond))), TimeTickOptions{PanelWidthPx: width, TargetSpacingPx: 90}); len(l.TickValues) == 0 {
					t.Fatalf("no tick over %v ms on %d px with %+v", ms, width, l.Step)
				}
			}
		}
	}
}
