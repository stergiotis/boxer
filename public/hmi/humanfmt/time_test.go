package humanfmt

import (
	"testing"
	"time"
)

func TestSpanAndAway(t *testing.T) {
	now := time.Date(2026, 9, 15, 10, 0, 0, 0, time.UTC)
	for want, d := range map[string]time.Duration{
		"now": 0, "in 12 s": 12 * time.Second, "in 2 h 59 min": 3*time.Hour - time.Second, "in 2 d": 48 * time.Hour,
		"59 min ago": -time.Hour + time.Second, "1 d 2 h ago": -26 * time.Hour,
	} {
		if got := Away(now.Add(d), now); got != want {
			t.Errorf("Away(%s) = %q, want %q", d, got, want)
		}
	}
	if got := Away(time.Time{}, now); got != "at an unknown time" {
		t.Errorf("Away of no time = %q", got)
	}
	if got := Span(250 * time.Millisecond); got != "250 ms" {
		t.Errorf("Span = %q", got)
	}
}
