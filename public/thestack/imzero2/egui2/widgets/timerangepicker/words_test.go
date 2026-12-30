package timerangepicker

import (
	"testing"
	"time"
)

func TestReadBound(t *testing.T) {
	for _, tc := range []struct {
		text string
		end  bool
		want string
	}{
		{"now", false, "anchor_now"},
		{" Now ", true, "anchor_now"},
		{"now-15m", false, "anchor_now - INTERVAL 15 MINUTE"},
		{"now - 15 minutes", false, "anchor_now - INTERVAL 15 MINUTE"},
		{"now-1M", false, "anchor_now - INTERVAL 1 MONTH"},
		{"now-1d+2h", false, "anchor_now - INTERVAL 1 DAY + INTERVAL 2 HOUR"},
		{"15 minutes ago", false, "anchor_now - INTERVAL 15 MINUTE"},
		{"2h ago", true, "anchor_now - INTERVAL 2 HOUR"},
		{"now/d", false, "toStartOfDay(anchor_now)"},
		{"now/d", true, "addDays(toStartOfDay(anchor_now), 1)"},
		{"today", true, "addDays(toStartOfDay(anchor_now), 1)"},
		{"Yesterday", false, "toStartOfDay(anchor_now - INTERVAL 1 DAY)"},
		{"now/w", true, "addDays(toStartOfWeek(anchor_now), 7)"},
		{"2026-12-25", false, "'2026-12-25 00:00:00.000'"},
		{"2026-12-31", true, "'2027-01-01 00:00:00.000'"},
		{"2026-12-25 9:05", false, "'2026-12-25 09:05:00.000'"},
		{"2026-12-25T10:00:30", true, "'2026-12-25 10:00:30.000'"},
		{"2026-12-25 10:00:30.25", true, "'2026-12-25 10:00:30.250'"},
		{"2026-12-25T10:00:00+01:00", false, "fromUnixTimestamp64Milli(toInt64(1798189200000))"},
		{"10:00", false, "concat(toString(toDate(anchor_now)), ' 10:00:00.000')"},
	} {
		got, ok := ReadBound(tc.text, tc.end)
		if !ok || got != tc.want {
			t.Errorf("ReadBound(%q, %v) = %q, %v; want %q", tc.text, tc.end, got, ok, tc.want)
		}
	}
}

// What is not one of the forms is left to ClickHouse.
func TestReadBoundLeavesExpressions(t *testing.T) {
	for _, text := range []string{
		"", "anchor_now", "anchor_now - INTERVAL 1 HOUR", "toStartOfDay(anchor_now)", "now()", "now() - 3600",
		"now-", "now-15", "now-15x", "now/q", "now-m", "'2026-12-25 10:00:00'", "2026", "25:00", "2026-13-01", "ago", "soon",
	} {
		if got, ok := ReadBound(text, false); ok {
			t.Errorf("ReadBound(%q) = %q; want it left alone", text, got)
		}
	}
}

func TestFormatRange(t *testing.T) {
	zurich, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Skip("no zone database")
	}
	at := func(s string, loc *time.Location) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04:05.000", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		from, to string
		loc      *time.Location
		want     string
	}{
		{"2026-12-25 09:15:00.000", "2026-12-25 10:15:00.000", zurich, "2026-12-25 09:15:00 – 10:15:00 CET"},
		{"2026-12-25 23:00:00.000", "2026-12-26 01:00:00.000", time.UTC, "2026-12-25 23:00:00 – 2026-12-26 01:00:00 UTC"},
		{"2026-12-25 09:15:00.250", "2026-12-25 09:15:01.000", time.UTC, "2026-12-25 09:15:00.250 – 09:15:01.000 UTC"},
		{"2026-12-25 09:15:00.250", "2026-12-25 10:15:00.250", time.UTC, "2026-12-25 09:15:00 – 10:15:00 UTC"},
		{"2026-10-25 01:00:00.000", "2026-10-25 04:00:00.000", zurich, "2026-10-25 01:00:00 CEST – 04:00:00 CET"},
	} {
		if got := FormatRange(at(tc.from, tc.loc), at(tc.to, tc.loc)); got != tc.want {
			t.Errorf("FormatRange = %q; want %q", got, tc.want)
		}
	}
}

func TestEvaluatedRangeWordsUsesItsZone(t *testing.T) {
	id, err := LookupTz("Asia/Tokyo")
	if err != nil {
		t.Skip("no zone database")
	}
	from := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC).UnixMilli()
	r := EvaluatedRange{FromEpochMS: from, ToEpochMS: from + 90*60*1000, TzID: id}
	if got, want := r.Words(), "2026-12-25 10:00:00 – 11:30:00 JST · 1 h 30 min"; got != want {
		t.Errorf("Words = %q; want %q", got, want)
	}
}
