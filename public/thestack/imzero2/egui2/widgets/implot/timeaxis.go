package implot

import (
	"math"
	"time"

	"github.com/stergiotis/boxer/public/math/numerical/timeticks"
)

// TimeTicksLocal computes calendar-aware tick positions and labels in the
// machine's local time for a Unix-seconds axis spanning [minUnix, maxUnix]
// at the given pixel width, shaped for SetupAxisTicks. It exists for the
// monitoring panels (imztop, imzrt), which read wall-clock history — a
// house extension, not upstream API: upstream's time locator (ScaleTime
// here) labels in UTC and knows no locale calendar. It is TimeTicksIn with
// time.Local.
func TimeTicksLocal(minUnix float64, maxUnix float64, widthPx float32) (values []float64, labels []string) {
	return TimeTicksIn(minUnix, maxUnix, widthPx, time.Local)
}

// TimeTicksIn is TimeTicksLocal in the zone loc: the ticks fall on loc's
// calendar boundaries and are labelled in its wall-clock time. A nil loc is
// UTC. A house extension, for a caller that keeps its own ticks.
func TimeTicksIn(minUnix float64, maxUnix float64, widthPx float32, loc *time.Location) (values []float64, labels []string) {
	if loc == nil {
		loc = time.UTC
	}
	minT, maxT := unixTime(minUnix).In(loc), unixTime(maxUnix).In(loc)
	if !maxT.After(minT) {
		return nil, nil
	}
	layout := timeticks.TimeTicks(minT, maxT, timeticks.TimeTickOptions{
		PanelWidthPx:    int32(widthPx),
		TargetSpacingPx: int32(tickPxPerMajorX),
		Location:        loc,
	})
	values = make([]float64, 0, len(layout.TickValues))
	labels = make([]string, 0, len(layout.TickValues))
	for i, tv := range layout.TickValues {
		values = append(values, unixSeconds(tv))
		labels = append(labels, layout.TickLabels[i])
	}
	return values, labels
}

// timeHysteresis is how far past the distance asked for a step is kept while
// a view zooms. The labels of the finest steps are twelve characters wide and
// still clear each other there.
const timeHysteresis = 0.05

// contextMinAreaH is the least height the plot area keeps beside a row of
// context labels. A box that leaves less has no such row, and the context
// goes into the tick labels.
const contextMinAreaH = 4 * tickLabelLaneH

// The bounds of the instants a time axis labels: years of four digits. An
// axis that a zoom takes beyond them has its ticks inside them.
var (
	timeAxisMin = float64(time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC).Unix())
	timeAxisMax = float64(time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC).Unix())
)

func unixTime(v float64) time.Time {
	s := math.Floor(v)
	return time.Unix(int64(s), int64((v-s)*1e9))
}

func unixSeconds(t time.Time) float64 { return float64(t.UnixMilli()) / 1000 }

// axisTime is what the time locator keeps of one axis between calls, as
// axisTicks is for the linear one.
type axisTime struct {
	layout timeticks.TimeAxisLayout
	rng    Range
	opts   tickOpts
	loc    *time.Location
}

// locateTicks places labelled ticks on the boundaries of loc's calendar (nil
// is UTC) by the ladder of package timeticks, at least opts.pxPerMajor apart
// except on an axis too short for two. The labels leave out the date or the
// year that neighbours share; contextRuns has those. The ladder ends at a
// millisecond, and a view narrower than that has no ticks.
func (inst *axisTime) locateTicks(rng Range, opts tickOpts, loc *time.Location, dst []tick) []tick {
	dst = dst[:0]
	rng = rng.sanitize()
	if !(opts.pxPerMajor > 0) || !(opts.sizePx > 0) {
		return dst
	}
	if rng != inst.rng || opts != inst.opts || loc != inst.loc || len(inst.layout.TickValues) == 0 {
		in := timeticks.TimeTickOptions{
			PanelWidthPx:    int32(opts.sizePx),
			TargetSpacingPx: int32(opts.pxPerMajor),
			Location:        loc,
			PrevStep:        inst.layout.Step,
			HysteresisFrac:  timeHysteresis,
		}
		bounds := Range{timeAxisMin, timeAxisMax}
		inst.layout = timeticks.TimeTicks(unixTime(bounds.Clamp(rng.Min)), unixTime(bounds.Clamp(rng.Max)), in)
		inst.rng, inst.opts, inst.loc = rng, opts, loc
	}
	for i, t := range inst.layout.TickValues {
		dst = append(dst, tick{value: unixSeconds(t), major: true, label: inst.layout.TickLabels[i]})
	}
	return dst
}

// contextRuns are the runs of ticks that share what their labels leave out:
// a date where the step is shorter than a day, a year where it is days or
// months, nothing where it is years. The indices are those of the ticks
// locateTicks returned.
func (inst *axisTime) contextRuns() []timeticks.ContextLabel {
	rows := inst.layout.RolloverRows
	for i := len(rows) - 1; i >= 0; i-- {
		// The finer rows repeat the hour and the minute, which the tick
		// labels of those steps already show.
		if rows[i].Boundary >= timeticks.BoundaryDay {
			return rows[i].Labels
		}
	}
	return nil
}

// mergeContext writes the context into the labels themselves, for an axis
// with no row for it: the first tick of a new date or year shows that in
// place of its own label, as "00:00" and "Jan" say no more than it does. The
// run the view opens in has no such tick. A year is added to its first label;
// a date is left out, since it would double the label's width.
func (inst *axisTime) mergeContext(ticks []tick) {
	for i, run := range inst.contextRuns() {
		at := int(run.StartIdx)
		if at >= len(ticks) {
			return
		}
		switch unit := inst.layout.Step.Unit; {
		case i > 0:
			ticks[at].label = run.Label
		case unit == timeticks.TimeStepUnitDay || unit == timeticks.TimeStepUnitMonth:
			ticks[at].label += " " + run.Label
		}
	}
}

// contextPlacement is one context label of the row under the tick labels.
type contextPlacement struct {
	center float32
	label  string
}

// placeContext puts each run's label under the run's first tick, within
// [lo, hi]. A label that would touch the one after it is left out: the view
// opened shortly before a boundary, and the boundary's label is the one that
// says where the date changed.
func (inst *axisTime) placeContext(ticks []tick, pxX func(float64) float32, lo, hi float32, dst []contextPlacement) []contextPlacement {
	dst = dst[:0]
	runs := inst.contextRuns()
	next := float32(math.Inf(1))
	for i := len(runs) - 1; i >= 0; i-- {
		if int(runs[i].StartIdx) >= len(ticks) {
			continue
		}
		half := monoTextWidth(runs[i].Label, tickFontSize) / 2
		center := max(min(pxX(ticks[runs[i].StartIdx].value), hi-half), lo+half)
		if center+half+tickLabelGap > next {
			continue
		}
		next = center - half
		dst = append(dst, contextPlacement{center: center, label: runs[i].Label})
	}
	return dst
}
