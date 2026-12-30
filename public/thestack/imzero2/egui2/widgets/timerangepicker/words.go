package timerangepicker

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
)

// InputHint names the forms [ReadBound] takes, for a line beside a picker or
// under an error.
const InputHint = "2026-12-25 10:00, 10:00, now, now-15m, 2 hours ago, today or yesterday"

// ReadBound turns a time as a person writes it into the ClickHouse expression
// the evaluator runs. ok is false for anything else, which is then taken to be
// an expression already.
//
// The forms are:
//
//   - now, and now-15m, now+2h, now-1d/d in Grafana's spelling: the units are
//     s, m, h, d, w, M and y, and /d cuts to the day (or to the unit named);
//   - 15 minutes ago, 2h ago;
//   - today, yesterday, tomorrow;
//   - a date, a date and a time, a clock time today, an RFC 3339 instant.
//
// end says the bound is the range's end. A whole day (today, a date alone,
// anything cut with /d) then reads as the end of that day, so a range from one
// date to another includes both.
//
// None of the forms is an expression that yields a time in ClickHouse: a bare
// 2026-12-25 is one, but its value is the number 1989.
func ReadBound(text string, end bool) (expr string, ok bool) {
	text = strings.Join(strings.Fields(text), " ")
	switch strings.ToLower(text) {
	case "":
		return
	case "now":
		return anchorExpr, true
	case "today":
		text = "now/d"
	case "yesterday":
		text = "now-1d/d"
	case "tomorrow":
		text = "now+1d/d"
	}
	if rest, found := strings.CutPrefix(text, "now"); found {
		return readRelative(strings.ReplaceAll(rest, " ", ""), end)
	}
	if rest, found := strings.CutSuffix(text, " ago"); found {
		return readRelative("-"+strings.ReplaceAll(rest, " ", ""), end)
	}
	return readAbsolute(text, end)
}

const anchorExpr = "anchor_now"

// boundUnit is one unit of a relative bound: its SQL name, the function that
// cuts to it and the call that steps over one whole unit.
type boundUnit struct {
	names []string
	sql   string
	cut   string
	next  string
}

var boundUnits = []boundUnit{
	{names: []string{"s", "sec", "secs", "second", "seconds"}, sql: "SECOND", cut: "toStartOfSecond", next: "addSeconds(%s, 1)"},
	{names: []string{"m", "min", "mins", "minute", "minutes"}, sql: "MINUTE", cut: "toStartOfMinute", next: "addMinutes(%s, 1)"},
	{names: []string{"h", "hour", "hours"}, sql: "HOUR", cut: "toStartOfHour", next: "addHours(%s, 1)"},
	{names: []string{"d", "day", "days"}, sql: "DAY", cut: "toStartOfDay", next: "addDays(%s, 1)"},
	{names: []string{"w", "week", "weeks"}, sql: "WEEK", cut: "toStartOfWeek", next: "addDays(%s, 7)"},
	{names: []string{"M", "month", "months"}, sql: "MONTH", cut: "toStartOfMonth", next: "addMonths(%s, 1)"},
	{names: []string{"y", "year", "years"}, sql: "YEAR", cut: "toStartOfYear", next: "addYears(%s, 1)"},
}

// unitOf finds a unit by name. One letter is case-sensitive, since m is a
// minute and M a month; a word is not.
func unitOf(name string) (u boundUnit, ok bool) {
	if len(name) > 1 {
		name = strings.ToLower(name)
	}
	for _, u = range boundUnits {
		for _, n := range u.names {
			if n == name {
				return u, true
			}
		}
	}
	return boundUnit{}, false
}

// readRelative reads what follows "now": any number of signed amounts, then
// at most one cut.
func readRelative(rest string, end bool) (expr string, ok bool) {
	rest, cutName, hasCut := strings.Cut(rest, "/")
	expr = anchorExpr
	for rest != "" {
		sign := rest[0]
		if sign != '-' && sign != '+' {
			return "", false
		}
		rest = rest[1:]
		digits := len(rest) - len(strings.TrimLeft(rest, "0123456789"))
		n, err := strconv.ParseUint(rest[:digits], 10, 31)
		if err != nil {
			return "", false
		}
		rest = rest[digits:]
		stop := strings.IndexAny(rest, "+-")
		if stop < 0 {
			stop = len(rest)
		}
		u, found := unitOf(rest[:stop])
		if !found {
			return "", false
		}
		rest = rest[stop:]
		expr += fmt.Sprintf(" %c INTERVAL %d %s", sign, n, u.sql)
	}
	if !hasCut {
		return expr, true
	}
	u, found := unitOf(cutName)
	if !found {
		return "", false
	}
	expr = u.cut + "(" + expr + ")"
	if end {
		expr = fmt.Sprintf(u.next, expr)
	}
	return expr, true
}

var (
	boundDateTimes = []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02T15:04"}
	boundClocks    = []string{"15:04:05", "15:04"}
)

const (
	boundDay   = "2006-01-02"
	boundWire  = "2006-01-02 15:04:05.000"
	boundClock = "15:04:05.000"
)

// readAbsolute reads a date, a time or both. A form without a zone is left as
// text for the evaluator's cast, which reads it in the picker's zone.
func readAbsolute(text string, end bool) (expr string, ok bool) {
	if at, err := time.Parse(time.RFC3339, text); err == nil {
		return "fromUnixTimestamp64Milli(toInt64(" + strconv.FormatInt(at.UnixMilli(), 10) + "))", true
	}
	if at, err := time.Parse(boundDay, text); err == nil {
		if end {
			at = at.AddDate(0, 0, 1)
		}
		return "'" + at.Format(boundWire) + "'", true
	}
	for _, layout := range boundDateTimes {
		if at, err := time.Parse(layout, text); err == nil {
			return "'" + at.Format(boundWire) + "'", true
		}
	}
	for _, layout := range boundClocks {
		if at, err := time.Parse(layout, text); err == nil {
			return "concat(toString(toDate(" + anchorExpr + ")), ' " + at.Format(boundClock) + "')", true
		}
	}
	return
}

// FormatRange words a range in the zone of its bounds: "2026-12-25 09:15:00 –
// 10:15:00 CET". The second date is left out when it is the first one, and
// milliseconds appear only in a range shorter than a minute that has some.
func FormatRange(from, to time.Time) (s string) {
	clock := "15:04:05"
	hasMS := from.Nanosecond()/int(time.Millisecond) != 0 || to.Nanosecond()/int(time.Millisecond) != 0
	if hasMS && to.Sub(from).Abs() < time.Minute {
		clock = "15:04:05.000"
	}
	layout := clock
	if fy, fm, fd := from.Date(); !sameDate(to, fy, fm, fd) {
		layout = boundDay + " " + clock
	}
	fromZone, toZone := from.Format("MST"), to.Format("MST")
	s = from.Format(boundDay + " " + clock)
	if fromZone != toZone {
		// The clocks changed inside the range.
		s += " " + fromZone
	}
	return s + " – " + to.Format(layout) + " " + toZone
}

func sameDate(t time.Time, y int, m time.Month, d int) bool {
	ty, tm, td := t.Date()
	return ty == y && tm == m && td == d
}

// Words says the range and its length in the zone it was read in:
// "2026-12-25 09:15:00 – 10:15:00 CET · 1 h".
func (inst EvaluatedRange) Words() (s string) {
	from, to := inst.AsFromTime(), inst.AsToTime()
	if loc, err := LoadTzLocation(inst.TzID); err == nil {
		from, to = from.In(loc), to.In(loc)
	}
	s = FormatRange(from, to)
	if d := inst.Duration(); d >= 0 {
		s += " · " + humanfmt.Span(d)
	}
	return
}
