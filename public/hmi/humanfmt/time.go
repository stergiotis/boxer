package humanfmt

import (
	"strconv"
	"time"
)

// Span renders a duration in words, in at most two units: "250 ms", "12 s",
// "5 min", "2 h 59 min", "1 d 2 h". What is under the smaller unit is cut
// off, not rounded.
func Span(d time.Duration) (s string) {
	const day = 24 * time.Hour
	two := func(big int64, bigUnit string, small int64, smallUnit string) string {
		s := strconv.FormatInt(big, 10) + " " + bigUnit
		if small > 0 {
			s += " " + strconv.FormatInt(small, 10) + " " + smallUnit
		}
		return s
	}
	switch {
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	case d < time.Minute:
		return strconv.FormatInt(int64(d/time.Second), 10) + " s"
	case d < time.Hour:
		return strconv.FormatInt(int64(d/time.Minute), 10) + " min"
	case d < day:
		return two(int64(d/time.Hour), "h", int64(d%time.Hour/time.Minute), "min")
	}
	return two(int64(d/day), "d", int64(d%day/time.Hour), "h")
}

// Away renders t as seen from now: "in 5 min", "12 min ago", "now" within a
// second of it.
func Away(t, now time.Time) (s string) {
	switch d := t.Sub(now); {
	case t.IsZero():
		return "at an unknown time"
	case d > -time.Second && d < time.Second:
		return "now"
	case d > 0:
		return "in " + Span(d)
	default:
		return Span(-d) + " ago"
	}
}
