package timeline

import (
	"strings"
	"testing"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

func ms(s string) int64 {
	t, err := time.Parse("2006-01-02 15:04:05.000", s)
	if err != nil {
		panic(err)
	}
	return t.UnixMilli()
}

// Every time a mark says is in the zone of the axis and names it, and a length
// is in words.
func TestMarkWordsUseTheAxisZone(t *testing.T) {
	zurich, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Skip("no zone database")
	}
	tl := newTestTimeline(t, nil, withOptions(func(o *Options) { o.TimeZone = zurich }))
	ev := &layout.IntervalEvent{FromMS: ms("2026-05-15 22:30:00.000"), ToMS: ms("2026-05-16 01:00:23.000"), LaneHint: "audit", Note: "12 rows"}
	if got, want := tl.intervalText(ev), (markText{"audit · 2 h 30 min", "2026-05-16 00:30:00 – 03:00:23 CEST\n12 rows"}); got != want {
		t.Errorf("interval: got %+v want %+v", got, want)
	}
	ev = &layout.IntervalEvent{FromMS: ms("2026-05-15 10:00:00.000"), ToMS: ms("2026-05-17 10:00:00.000")}
	if got, want := tl.intervalText(ev), (markText{"2 d", "2026-05-15 12:00:00 – 2026-05-17 12:00:00 CEST"}); got != want {
		t.Errorf("over two days: got %+v want %+v", got, want)
	}
	ev = &layout.IntervalEvent{FromMS: ev.FromMS, ToMS: ev.FromMS, LaneHint: "audit"}
	if got, want := tl.intervalText(ev), (markText{"audit", "2026-05-15 12:00:00 CEST"}); got != want {
		t.Errorf("an instant: got %+v want %+v", got, want)
	}
	a := &layout.Annotation{TMS: ms("2026-05-15 09:00:00.000"), Number: 3, Label: "deploy"}
	if got, want := tl.annotationText(a), (markText{"#3  deploy", "2026-05-15 11:00:00 CEST"}); got != want {
		t.Errorf("annotation: got %+v want %+v", got, want)
	}
	b := layout.Bucket{StartMS: ms("2026-05-15 09:00:00.000"), Count: 1}
	if got, want := tl.bucketText(b, 60_000), (markText{"1 event", "2026-05-15 11:00:00 – 11:01:00 CEST"}); got != want {
		t.Errorf("bucket: got %+v want %+v", got, want)
	}
	b.Count = 1204
	if got := tl.bucketText(b, 60_000).name; got != "1,204 events" {
		t.Errorf("bucket: got %q", got)
	}
}

// The words of an event changed in place are made again.
func TestTextCacheFollowsTheEvent(t *testing.T) {
	tl := newTestTimeline(t, nil)
	ev := &layout.IntervalEvent{ToMS: 1000, LaneHint: "a"}
	if got := tl.intervalWords.get(ev, tl.intervalText).name; got != "a · 1 s" {
		t.Fatalf("got %q", got)
	}
	ev.ToMS = 2000
	if got := tl.intervalWords.get(ev, tl.intervalText).name; got != "a · 2 s" {
		t.Errorf("after the change: got %q", got)
	}
}

func TestOverlapTracks(t *testing.T) {
	iv := func(from, to int64) *layout.IntervalEvent { return &layout.IntervalEvent{FromMS: from, ToMS: to} }
	for _, tc := range []struct {
		name  string
		items []*layout.IntervalEvent
		h     float32
		want  []barTrack
	}{
		{"nothing overlaps", []*layout.IntervalEvent{iv(0, 10), iv(10, 20), iv(30, 40)}, 28, nil},
		{"one run of two, then one alone", []*layout.IntervalEvent{iv(0, 10), iv(5, 20), iv(30, 40)}, 28, []barTrack{{0, 2}, {1, 2}, {}}},
		{"alone first", []*layout.IntervalEvent{iv(0, 5), iv(10, 20), iv(12, 14), iv(15, 18)}, 28, []barTrack{{}, {0, 2}, {1, 2}, {1, 2}}},
		{"no room for a third track", []*layout.IntervalEvent{iv(0, 10), iv(1, 10), iv(2, 10)}, 11, []barTrack{{0, 2}, {1, 2}, {1, 2}}},
		{"no room at all", []*layout.IntervalEvent{iv(0, 10), iv(1, 10)}, 8, []barTrack{{0, 1}, {0, 1}}},
	} {
		got := overlapTracks(tc.items, tc.h, nil)
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: bar %d on %v want %v", tc.name, i, got[i], tc.want[i])
			}
		}
	}
}

// Two overlapping bars of one lane are both seen and both can be hit.
func TestOverlappingBarsAreHitOnTheirTracks(t *testing.T) {
	a := &layout.IntervalEvent{FromMS: 0, ToMS: 600, LaneHint: "x"}
	b := &layout.IntervalEvent{FromMS: 400, ToMS: 1000, LaneHint: "x"}
	tl := newTestTimeline(t, []*layout.IntervalEvent{a, b})
	tl.laneAssn = layout.PackLanes(tl.intervals)
	tl.packTracks()
	vl := tl.computeVerticalLayout(0, 0, 0, 1000)
	tm := tl.computeTickMap(0, 1000, 0, 1000)
	if h := tl.hitAt(tm, flagLayout{}, vl, 500, vl.laneBaseY+3); h.interval != a {
		t.Errorf("upper half: got %+v", h)
	}
	if h := tl.hitAt(tm, flagLayout{}, vl, 500, vl.laneBaseY+tl.visuals.LaneHeight-3); h.interval != b {
		t.Errorf("lower half: got %+v", h)
	}
}

// A bar beside a dash can be pointed at; on the dash the annotation wins, and
// near it where nothing else is.
func TestHitAtBarsBesideADash(t *testing.T) {
	bar := &layout.IntervalEvent{FromMS: 0, ToMS: 600}
	a := &layout.Annotation{TMS: 500, Number: 1}
	tl := newTestTimeline(t, []*layout.IntervalEvent{bar}, withAnnotations([]*layout.Annotation{a}))
	tl.laneAssn = layout.PackLanes(tl.intervals)
	tl.packTracks()
	tm := tl.computeTickMap(0, 1000, 0, 1000)
	fl := tl.computeFlagLayout(tm, 0, 1000)
	vl := tl.computeVerticalLayout(0, fl.rowCount, 0, 1000)
	y := vl.laneBaseY + 5
	if h := tl.hitAt(tm, fl, vl, 508, y); h.interval != bar {
		t.Errorf("beside the dash: got %+v", h)
	}
	if h := tl.hitAt(tm, fl, vl, 502, y); h.annotation != a {
		t.Errorf("on the dash: got %+v", h)
	}
	if h := tl.hitAt(tm, fl, vl, 508, vl.axisBaselineY+2); h.annotation != a {
		t.Errorf("near the dash, off the bars: got %+v", h)
	}
}

func TestResetViewGoesHome(t *testing.T) {
	ev := &layout.IntervalEvent{FromMS: 0, ToMS: 1000}
	tl := newTestTimeline(t, []*layout.IntervalEvent{ev})
	fit0, fit1 := tl.computeViewRange()
	tl.panBy(100, 0, 1000)
	if !tl.ViewMoved() {
		t.Fatal("a pan moves the view")
	}
	tl.ResetView()
	if v0, v1 := tl.computeViewRange(); v0 != fit0 || v1 != fit1 || tl.ViewMoved() {
		t.Errorf("without a set range: [%d,%d] want the data's [%d,%d]", v0, v1, fit0, fit1)
	}
	tl.SetRangeUnits(200, 400)
	tl.applyZoomInput(c.CanvasWheelValue{Zoom: 2, HoverX: 500}, 0, 1000)
	if !tl.ViewMoved() {
		t.Fatal("a zoom moves the view")
	}
	tl.ResetView()
	if v0, v1 := tl.computeViewRange(); v0 != 200 || v1 != 400 || tl.ViewMoved() {
		t.Errorf("with a set range: [%d,%d] want [200,400]", v0, v1)
	}
	tl.SetRange(time.Time{}, time.Time{})
	tl.panBy(100, 0, 1000)
	tl.ResetView()
	if v0, v1 := tl.computeViewRange(); v0 != fit0 || v1 != fit1 {
		t.Errorf("after the range was dropped: [%d,%d] want [%d,%d]", v0, v1, fit0, fit1)
	}
	tl.panBy(100, 0, 1000)
	tl.SetIntervals([]*layout.IntervalEvent{ev})
	if tl.ViewMoved() {
		t.Error("new data drops the person's pan")
	}
}

func TestEmptyNote(t *testing.T) {
	tl := newTestTimeline(t, nil)
	if got := tl.emptyNote(0, 1000); got != "No events" {
		t.Errorf("no data: %q", got)
	}
	tl = newTestTimeline(t, []*layout.IntervalEvent{{FromMS: 0, ToMS: 1000}})
	if got := tl.emptyNote(500, 2000); got != "" {
		t.Errorf("an event in view: %q", got)
	}
	if got := tl.emptyNote(2000, 3000); got != "No events in this range" {
		t.Errorf("none in view: %q", got)
	}
	tl.panBy(-5000, 0, 1000)
	if got := tl.emptyNote(tl.viewMinMS, tl.viewMaxMS); !strings.HasSuffix(got, "double-click to go back") {
		t.Errorf("panned away: %q", got)
	}
}

func TestPlaceFlagLabels(t *testing.T) {
	font := textmetrics.Proportional(tickLabelFontSize)
	tl := newTestTimeline(t, nil)
	fl := flagLayout{
		anns: []*layout.Annotation{{Label: "one"}, {Label: strings.Repeat("too long to fit ", 4)}, {Label: "tight"},
			{Label: "last"}, {Label: "crossed by a dash"}},
		xs:       []float32{100, 700, 960, 990, 650},
		flagXs:   []float32{100, 700, 960, 990, 650},
		rows:     []int32{0, 0, 1, 0, 1},
		rowCount: 2,
	}
	tl.placeFlagLabels(&fl, 0, 1000)
	if got := fl.labels[0]; got.text != "one" || got.x <= 100 {
		t.Errorf("room to the right: %+v", got)
	}
	if got := fl.labels[1]; got.text != "" {
		t.Errorf("no room before the next flag: %+v", got)
	}
	if got := fl.labels[2]; got.text != "tight" || got.x+textmetrics.Width(got.text, font) >= 960 || got.x < 700 {
		t.Errorf("no room to the right, so to the left: %+v", got)
	}
	if got := fl.labels[3]; got.text != "last" || got.x >= 990 {
		t.Errorf("the last of its row, to the left: %+v", got)
	}
	if got := fl.labels[4]; got.text != "" {
		t.Errorf("a dash of the row above stands in the way: %+v", got)
	}
	tl.Opts.NoFlagLabels = true
	fl.labels = nil
	tl.placeFlagLabels(&fl, 0, 1000)
	if fl.labels != nil {
		t.Error("NoFlagLabels places none")
	}
}

// The number on a flag reads on every hue of the cycle.
func TestInkOnFlagsReads(t *testing.T) {
	for i := range 10 {
		fill := styletokens.QualitativeCycle(i)
		best := max(contrast(styletokens.NeutralTextExtreme, fill), contrast(styletokens.NeutralBgExtreme, fill))
		if best < 4.5 {
			t.Errorf("hue %d: contrast %.1f", i, best)
		}
	}
}

func TestLongLaneNamesAreCut(t *testing.T) {
	name := strings.Repeat("a long lane name ", 6)
	ivs := []*layout.IntervalEvent{{ToMS: 10, LaneHint: name}}
	tl := newTestTimeline(t, ivs)
	tl.laneAssn = layout.PackLanes(ivs)
	if w := tl.computeLabelW(2000); w != labelBandMaxW {
		t.Errorf("wide canvas: band %v want %v", w, labelBandMaxW)
	}
	if w := tl.computeLabelW(300); w != 300*labelBandMaxShare {
		t.Errorf("narrow canvas: band %v want %v", w, 300*labelBandMaxShare)
	}
	font := textmetrics.Proportional(tickLabelFontSize)
	if got := fitText(name, 100, font); textmetrics.Width(got, font) > 100 || got == name {
		t.Errorf("not cut: %q", got)
	}
}

func TestStepSelection(t *testing.T) {
	a1 := &layout.IntervalEvent{FromMS: 0, ToMS: 100, LaneHint: "a"}
	a2 := &layout.IntervalEvent{FromMS: 500, ToMS: 600, LaneHint: "a"}
	b1 := &layout.IntervalEvent{FromMS: 450, ToMS: 700, LaneHint: "b"}
	tl := newTestTimeline(t, []*layout.IntervalEvent{a1, a2, b1})
	tl.laneAssn = layout.PackLanes(tl.intervals)
	tl.lastViewMinMS, tl.lastViewMaxMS = 0, 1000
	for i, step := range []struct {
		key  keycodes.Code
		want *layout.IntervalEvent
	}{
		{keycodes.ArrowRight, a1}, {keycodes.ArrowRight, a2}, {keycodes.ArrowRight, a2}, {keycodes.ArrowDown, b1},
		{keycodes.ArrowDown, b1}, {keycodes.ArrowUp, a2}, {keycodes.Home, a1}, {keycodes.End, a2}, {keycodes.Escape, nil},
	} {
		tl.stepSelection(step.key)
		if got := tl.Selection().Interval; got != step.want {
			t.Fatalf("step %d: got %+v want %+v", i, got, step.want)
		}
	}
	// A view the person cannot move stays; one they can follows.
	tl.SetRangeUnits(0, 200)
	tl.stepSelection(keycodes.End)
	if v0, v1 := tl.computeViewRange(); v1-v0 != 200 || v0 > a2.FromMS || v1 < a2.ToMS {
		t.Errorf("view [%d,%d] does not show the selected event", v0, v1)
	}
	tl.lockedView = true
	tl.SetRangeUnits(0, 200)
	tl.stepSelection(keycodes.Home)
	tl.stepSelection(keycodes.End)
	if v0, _ := tl.computeViewRange(); v0 != 0 {
		t.Error("a locked view moved")
	}
}

func TestStepSelectionOverAnnotations(t *testing.T) {
	a, b := &layout.Annotation{TMS: 900, Number: 1}, &layout.Annotation{TMS: 100, Number: 2}
	tl := newTestTimeline(t, nil, withAnnotations([]*layout.Annotation{a, b}))
	tl.lastViewMaxMS = 1000
	for i, step := range []struct {
		key  keycodes.Code
		want *layout.Annotation
	}{{keycodes.ArrowRight, b}, {keycodes.ArrowRight, a}, {keycodes.Home, b}, {keycodes.End, a}, {keycodes.Escape, nil}} {
		tl.stepSelection(step.key)
		if got := tl.Selection().Annotation; got != step.want {
			t.Fatalf("step %d: got %+v want %+v", i, got, step.want)
		}
	}
}

// One row of dates is enough, the finest one with room for a label.
func TestDateRowIsTheFinestThatFits(t *testing.T) {
	tl := newTestTimeline(t, nil)
	from := time.Date(2026, 5, 15, 6, 0, 0, 0, time.UTC).UnixMilli()
	tm := tl.computeTickMap(from, from+12*3600*1000, 0, 900)
	row := tl.dateRow(tm)
	if row == nil || !strings.Contains(row.Runs[0].Label, "15") || !strings.Contains(row.Runs[0].Label, "2026") {
		t.Fatalf("row = %+v", row)
	}
	tl.visuals.RolloverRowH = 0
	if tl.dateRow(tm) != nil {
		t.Error("a height of 0 leaves the row out")
	}
}

func TestBrushCaption(t *testing.T) {
	tl := newTestTimeline(t, nil, withOptions(func(o *Options) { o.Brush = true }))
	day := ms("2026-05-15 00:00:00.000")
	const hour = 3600 * 1000
	tm := tl.computeTickMap(day, day+24*hour, 0, 960)
	vl := tl.computeVerticalLayout(1, 0, 0, 960)
	at := func(from, to int64) brushCaption {
		tl.SetBrush(day+from, day+to)
		return tl.brushCaption(tm, vl, day, day+24*hour)
	}
	if got := at(6*hour, 18*hour); got.text != "06:00 – 18:00 · 12 h" || got.x0 < 240 || got.x1 > 720 {
		t.Errorf("inside: %+v", got)
	}
	if got := at(6*hour, 7*hour); got.x0 <= 280 {
		t.Errorf("a narrow range has it to the right: %+v", got)
	}
	if got := at(23*hour, 24*hour); got.text == "" || got.x1 >= 920 {
		t.Errorf("at the end it goes to the left: %+v", got)
	}
	wide := tl.computeTickMap(day, day+72*hour, 0, 960)
	tl.SetBrush(day+6*hour, day+18*hour)
	if got := tl.brushCaption(wide, vl, day, day+72*hour); got.text != "May 15 06:00 – 18:00 · 12 h" {
		t.Errorf("one day of several: %+v", got)
	}
	tl.SetBrush(day+6*hour, day+30*hour)
	if got := tl.brushCaption(wide, vl, day, day+72*hour); got.text != "May 15 06:00 – May 16 06:00 · 1 d" {
		t.Errorf("over midnight: %+v", got)
	}
	tl.ClearBrush()
	if got := tl.brushCaption(tm, vl, day, day+24*hour); got.text != "" {
		t.Errorf("no range: %+v", got)
	}
}

func TestLengthWords(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                                   "0 ms",
		1500 * time.Nanosecond:              "1.5µs",
		250 * time.Millisecond:              "250 ms",
		1550 * time.Millisecond:             "1.5 s",
		2 * time.Second:                     "2 s",
		42 * time.Second:                    "42 s",
		2 * time.Minute:                     "2 min",
		150 * time.Second:                   "2 min 30 s",
		2*time.Hour + 30*time.Minute + 23e9: "2 h 30 min",
	} {
		if got := lengthWords(d); got != want {
			t.Errorf("%v: got %q want %q", d, got, want)
		}
	}
}

// Only a label the canvas would cut turns inward; one over the lane names is
// left on its tick.
func TestSplitTicks(t *testing.T) {
	tm := layout.TickMap{Ticks: []layout.TickAtX{{X: 100, Label: "09:00"}, {X: 500, Label: "12:00"}, {X: 995, Label: "15:00"}}}
	centred, edge := splitTicks(tm, verticalLayout{axisStartPx: 100, axisEndPx: 1000}, axisChip{})
	if len(centred) != 2 || len(edge) != 1 || edge[0].Label != "15:00" {
		t.Errorf("with a label band: centred %+v edge %+v", centred, edge)
	}
	tm.Ticks[0].X = 2
	centred, edge = splitTicks(tm, verticalLayout{axisEndPx: 1000}, axisChip{text: "12:03", x: 505, half: 20})
	if len(centred) != 1 || centred[0].Label != "" || len(edge) != 2 {
		t.Errorf("without one, pointer at 12:03: centred %+v edge %+v", centred, edge)
	}
}

// A flag at either end stands whole inside the canvas; its dash stays put.
func TestFlagsStayInside(t *testing.T) {
	first, last := &layout.Annotation{TMS: 0, Number: 1}, &layout.Annotation{TMS: 1000, Number: 2}
	tl := newTestTimeline(t, nil, withAnnotations([]*layout.Annotation{first, last}))
	tm := tl.computeTickMap(0, 1000, 0, 400)
	fl := tl.computeFlagLayout(tm, 0, 400)
	halfW := tl.visuals.AnnotationFlagW / 2
	if x0, _ := fl.extent(0, halfW); x0 < 0 || fl.xs[0] != 0 {
		t.Errorf("first flag from %v, dash at %v", x0, fl.xs[0])
	}
	if _, x1 := fl.extent(1, halfW); x1 > 400 || fl.xs[1] != 400 {
		t.Errorf("last flag to %v, dash at %v", x1, fl.xs[1])
	}
}
