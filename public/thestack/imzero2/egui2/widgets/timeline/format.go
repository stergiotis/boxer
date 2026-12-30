package timeline

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/math/numerical/timeticks"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker"
)

// The words of the timeline: what a pointed-at mark is called, and how an
// instant or a span reads. Every time that can be read alone carries the zone
// of the axis (Options.TimeZone), and a length is in words (lengthWords).

// localTime is an axis value as a time in the axis's zone. Calendar axis only.
func (inst *Timeline) localTime(v int64) (t time.Time) {
	loc := inst.loc
	if loc == nil {
		loc = time.UTC
	}
	return time.UnixMilli(v).In(loc)
}

// formatOffset is a value of an offset axis, to the millisecond.
func (inst *Timeline) formatOffset(v int64) (s string) {
	return timeticks.FormatOffset(time.Duration(v)*inst.unitOrMS(), time.Millisecond)
}

// formatInstant is one axis value in full.
func (inst *Timeline) formatInstant(v int64) (s string) {
	if inst.offsetAxis {
		return inst.formatOffset(v)
	}
	t := inst.localTime(v)
	if t.Nanosecond() != 0 {
		return t.Format("2006-01-02 15:04:05.000 MST")
	}
	return t.Format("2006-01-02 15:04:05 MST")
}

// formatRange is a span of the axis in full; a span of no length is one
// instant.
func (inst *Timeline) formatRange(from, to int64) (s string) {
	switch {
	case from == to:
		return inst.formatInstant(from)
	case inst.offsetAxis:
		return inst.formatOffset(from) + " – " + inst.formatOffset(to)
	}
	return timerangepicker.FormatRange(inst.localTime(from), inst.localTime(to))
}

// formatLength is how long a span is, in words.
func (inst *Timeline) formatLength(from, to int64) (s string) {
	return lengthWords(inst.viewSpan(from, to))
}

// lengthWords is a length in at most two units, "250 ms", "1.5 s", "2 min
// 30 s", "1 h 35 min", "2 d 4 h", cut off under the smaller one. It is finer
// than humanfmt.Span, whose "1 s" and "2 min" these would be: bars are told
// apart by it. (That package is experimental, and a stable one may not import
// it.)
func lengthWords(d time.Duration) (s string) {
	two := func(big time.Duration, bigUnit string, small time.Duration, smallUnit string) string {
		s := strconv.FormatInt(int64(d/big), 10) + " " + bigUnit
		if n := d % big / small; n > 0 {
			s += " " + strconv.FormatInt(int64(n), 10) + " " + smallUnit
		}
		return s
	}
	const day = 24 * time.Hour
	switch {
	case d < time.Millisecond && d != 0:
		return d.String()
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	case d < 10*time.Second:
		return strconv.FormatFloat(math.Floor(d.Seconds()*10)/10, 'f', -1, 64) + " s"
	case d < time.Minute:
		return strconv.FormatInt(int64(d/time.Second), 10) + " s"
	case d < time.Hour:
		return two(time.Minute, "min", time.Second, "s")
	case d < day:
		return two(time.Hour, "h", time.Minute, "min")
	}
	return two(day, "d", time.Hour, "h")
}

// axisClock is the layout an instant is read off the axis with: as fine as a
// pixel resolves and no finer, with the day where the view holds several.
func axisClock(span time.Duration, axisPx float32) (layout string) {
	perPx := span / time.Duration(max(axisPx, 1))
	switch {
	case perPx >= 12*time.Hour:
		return "2006-01-02"
	case perPx >= 30*time.Second:
		layout = "15:04"
	case perPx >= 10*time.Millisecond:
		layout = "15:04:05"
	default:
		layout = "15:04:05.000"
	}
	if span > 24*time.Hour {
		layout = axisDay + layout
	}
	return
}

// viewSpan is the length of a view, held under what a Duration can say.
func (inst *Timeline) viewSpan(viewMin, viewMax int64) (d time.Duration) {
	const longest = time.Duration(1<<63 - 1)
	n := viewMax - viewMin
	if n > int64(longest/inst.unitOrMS()) {
		return longest
	}
	return time.Duration(n) * inst.unitOrMS()
}

// readAxis is an instant as the axis is read: short, without date or zone
// where the row under the ticks says them.
func (inst *Timeline) readAxis(v int64, span time.Duration, axisPx float32) (s string) {
	if inst.offsetAxis {
		return inst.formatOffset(v)
	}
	return inst.localTime(v).Format(axisClock(span, axisPx))
}

// readAxisRange is a span as the axis is read, with its length; the day is
// said once where both ends are on it.
func (inst *Timeline) readAxisRange(from, to int64, span time.Duration, axisPx float32) (s string) {
	end := inst.readAxis(to, span, axisPx)
	if !inst.offsetAxis {
		if day := inst.localTime(from).Format(axisDay); day == inst.localTime(to).Format(axisDay) {
			end = strings.TrimPrefix(end, day)
		}
	}
	return inst.readAxis(from, span, axisPx) + " – " + end + " · " + inst.formatLength(from, to)
}

// axisDay leads a clock time where the view holds several days.
const axisDay = "Jan 2 "

// markText is what a pointed-at mark is called and what its tooltip adds.
type markText struct {
	name, tip string
}

func (inst *Timeline) intervalText(ev *layout.IntervalEvent) (t markText) {
	t.name = ev.LaneHint
	if ev.ToMS != ev.FromMS || t.name == "" {
		if t.name != "" {
			t.name += " · "
		}
		t.name += inst.formatLength(ev.FromMS, ev.ToMS)
	}
	t.tip = inst.formatRange(ev.FromMS, ev.ToMS)
	if ev.Note != "" {
		t.tip += "\n" + ev.Note
	}
	return
}

func (inst *Timeline) annotationText(a *layout.Annotation) (t markText) {
	t.name = "#" + strconv.Itoa(int(a.Number))
	if a.Label != "" {
		t.name += "  " + a.Label
	}
	t.tip = inst.formatInstant(a.TMS)
	return
}

func (inst *Timeline) bandText(b layout.BackgroundBand) (t markText) {
	return markText{name: b.Label, tip: inst.formatRange(b.FromMS, b.ToMS) + "\n" + inst.formatLength(b.FromMS, b.ToMS)}
}

func (inst *Timeline) bucketText(b layout.Bucket, scale int64) (t markText) {
	return markText{name: countOf(int64(b.Count), "event"), tip: inst.formatRange(b.StartMS, b.StartMS+scale)}
}

func laneText(lane *layout.Lane) (t markText) {
	return markText{name: lane.Hint, tip: countOf(int64(len(lane.Items)), "interval")}
}

// countOf is "1 event", "1,204 events".
func countOf(n int64, noun string) (s string) {
	s = humanize.Comma(n) + " " + noun
	if n != 1 {
		s += "s"
	}
	return
}

// textCache keeps the words of the marks on screen, so a frame does not format
// some hundred strings it formatted the frame before. An entry holds a copy of
// the event it was made from: a caller may change one in place.
type textCache[E comparable] struct {
	m map[*E]cachedText[E]
}

type cachedText[E comparable] struct {
	of   E
	text markText
}

func (inst *textCache[E]) get(ev *E, words func(*E) markText) (t markText) {
	if have, ok := inst.m[ev]; ok && have.of == *ev {
		return have.text
	}
	t = words(ev)
	if inst.m == nil {
		inst.m = make(map[*E]cachedText[E])
	}
	inst.m[ev] = cachedText[E]{of: *ev, text: t}
	return
}

func (inst *textCache[E]) drop() { inst.m = nil }
