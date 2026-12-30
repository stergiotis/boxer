package widgets

import (
	"fmt"
	"iter"
	"math/rand/v2"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/listrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker"
)

// =============================================================================
// Timeline demo — calendar-axis interval widget + rug strip of point events.
// Renders a synthetic three-day LLM-session log (one lane per provider) with
// ~150 synthetic git commits as the top rug strip. Below it: what is selected
// and brushed, and a list of the annotations that shares the selection.
// =============================================================================

type timelineDemoState struct {
	tl          *timeline.Timeline
	annotations []*layout.Annotation
}

func init() {
	registry.Register(registry.Demo{
		Name:        "timeline",
		Category:    "Layout & widgets",
		Title:       "timeline (interval lanes + rug)",
		Stage:       [2]float32{1200, 720},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindUX,
		Description: "Three days of synthetic LLM sessions as bars, one lane per provider, under a strip of ~150 git commits. Flags mark deploys and alerts, shaded bands office hours and the weekend, the amber rule an instant the caller sets (ADR-0043).",
		Init: func(ids *c.WidgetIdStack) (state any) {
			s := &timelineDemoState{}
			s.annotations = makeAnnotationFixture()
			s.tl = timeline.New(ids, "timeline-demo", makeTimelineFixture(), timeline.Options{
				ContainerWidth:  1180,
				BackgroundBands: composeBandProducers(weekendBands, officeHoursBands),
				NowLine:         true,
				// The range brush (ADR-0043 §SD16) on its own strip below the
				// axis, so pan and click on the canvas are unchanged.
				Brush: true,
			})
			s.tl.SetPoints(makeCommitFixture())
			s.tl.SetAnnotations(s.annotations)
			// The playhead: one instant a caller is stepping through, marked
			// with a caret. Pinned into the fixture rather than at time.Now(),
			// which is months past the fixture's three days and would put the
			// mark off-view — the same reason the now line never appears here.
			s.tl.SetPlayhead(timelineDemoPlayheadMS())
			state = s
			return
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			s := state.(*timelineDemoState)
			c.Label("Drag to move through time, Ctrl+scroll to zoom, double-click to go back. Click a bar, a mark or a lane to select it; the arrow keys go on from there. Drag the strip under the axis to pick a range.").Wrap().Send()
			s.tl.Render()
			renderStrongLabel("Selected")
			c.Label(formatSelectionCard(s.tl.Selection())).Send()
			renderStrongLabel("Range")
			c.Label(formatBrushCard(s.tl)).Send()
			renderStrongLabel("Annotations")
			renderSiblingAnnotationPanel(ids, s)
		},
	})
}

// renderStrongLabel paints a bold text label as a section header in the
// below-timeline info area. Uses Atoms+Strong rather than plain Label so
// the typography distinguishes section breaks from data rows.
func renderStrongLabel(text string) {
	atoms := c.Atoms()
	for rt := range atoms.StyledText(text) {
		rt.Strong()
	}
	c.LabelAtoms(atoms.Keep()).Send()
}

func formatSelectionCard(sel timeline.SelectionInfo) (text string) {
	switch sel.Kind {
	case timeline.SelectionInterval:
		ev := sel.Interval
		return fmt.Sprintf("Session with %s: %s", ev.LaneHint, formatDemoSpan(ev.FromMS, ev.ToMS))
	case timeline.SelectionBucket:
		b := sel.Bucket
		return fmt.Sprintf("Commits from %s: %d", time.UnixMilli(b.StartMS).UTC().Format("2006-01-02 15:04:05 MST"), b.Count)
	case timeline.SelectionAnnotation:
		a := sel.Annotation
		return fmt.Sprintf("#%d %s: %s", a.Number, a.Label, a.AsTime().Format("2006-01-02 15:04:05 MST"))
	case timeline.SelectionLane:
		return fmt.Sprintf("Lane %s: %d sessions", laneName(sel.Lane), len(sel.Lane.Items))
	}
	return "Nothing yet."
}

// formatDemoSpan words a span the way the timeline's own tooltips do.
func formatDemoSpan(fromMS, toMS int64) (s string) {
	from, to := time.UnixMilli(fromMS).UTC(), time.UnixMilli(toMS).UTC()
	return timerangepicker.FormatRange(from, to) + " · " + humanfmt.Span(to.Sub(from))
}

// laneName labels a lane for the readouts. Auto-packed lanes carry no
// LaneHint, so they can only be described by what they are.
func laneName(lane *layout.Lane) (name string) {
	name = lane.Hint
	if name == "" {
		name = "(auto-packed lane)"
	}
	return
}

// renderSiblingAnnotationPanel demonstrates the cross-widget linking
// pattern. A row per annotation reflects the timeline's
// current selection (driven by Timeline.Selection() → SelectionAnnotation)
// and, on click, calls Timeline.SelectAnnotationByNumber to drive
// selection state in the OTHER direction. In a real app this panel would
// be a separate widget on a separate panel/window; here it lives in the
// demo for visual proximity.
func renderSiblingAnnotationPanel(ids *c.WidgetIdStack, s *timelineDemoState) {
	sel := s.tl.Selection()
	for _, a := range s.annotations {
		if a == nil {
			continue
		}
		isSelected := sel.Kind == timeline.SelectionAnnotation && sel.Annotation == a
		if listrow.New(ids.PrepareSeq(uint64(0xA1100+uint64(a.Number))), fmt.Sprintf("#%d  %s", a.Number, a.Label), isSelected).
			Right(a.AsTime().Format("01-02 15:04")).SendResp().HasPrimaryClicked() {
			s.tl.SelectAnnotationByNumber(a.Number)
		}
	}
}

// makeTimelineFixture returns a synthetic three-day LLM-session log used by
// the timeline demo. Three LaneHint categories ("claude", "gpt", "gemini")
// keep one row per provider; intentional within-row overlap exercises the
// hint-pin "caller-asserted invariant" rule (vs. greedy-auto packing).
// timelineDemoPlayheadMS is where the demo parks its playhead: mid-way through
// the fifth session, so the caret lands on data rather than in a gap and the
// rule visibly crosses a bar.
func timelineDemoPlayheadMS() (tMS int64) {
	tMS = timelineFixtureBaseMS() + int64(5*time.Hour/time.Millisecond) + int64(30*time.Minute/time.Millisecond)
	return
}

// timelineFixtureBaseMS is the fixture's anchor. Fixed rather than relative to
// now so the demo's captures are reproducible.
func timelineFixtureBaseMS() (ms int64) {
	ms = time.Date(2026, 5, 15, 9, 0, 0, 0, time.UTC).UnixMilli()
	return
}

func makeTimelineFixture() (events []*layout.IntervalEvent) {
	base := timelineFixtureBaseMS()
	day := int64(24 * time.Hour / time.Millisecond)
	hour := int64(time.Hour / time.Millisecond)
	minute := int64(time.Minute / time.Millisecond)

	type spec struct {
		offsetMS  int64
		durMS     int64
		hint      string
		intensity float32
	}
	specs := []spec{
		{0, 45 * minute, "claude", 0.30},
		{50 * minute, 30 * minute, "claude", 0.55},
		{2 * hour, 15 * minute, "gpt", 0.20},
		{2*hour + 30*minute, 90 * minute, "claude", 0.70},
		{4*hour + 30*minute, 20 * minute, "gemini", 0.40},
		{5 * hour, 75 * minute, "claude", 0.60},
		{6*hour + 30*minute, 25 * minute, "gpt", 0.80},
		{8 * hour, 40 * minute, "gemini", 0.50},

		{day + 4*hour, 60 * minute, "claude", 0.90},
		{day + 4*hour + 30*minute, 35 * minute, "gpt", 0.60},
		{day + 5*hour + 30*minute, 80 * minute, "claude", 0.40},
		{day + 7*hour, 25 * minute, "gemini", 0.30},
		{day + 7*hour + 30*minute, 50 * minute, "gpt", 0.70},
		{day + 9*hour, 110 * minute, "claude", 1.00},

		{2*day + hour, 30 * minute, "claude", 0.40},
		{2*day + 2*hour, 60 * minute, "claude", 0.55},
		{2*day + 4*hour, 20 * minute, "gpt", 0.20},
		{2*day + 5*hour, 45 * minute, "gemini", 0.65},
		{2*day + 6*hour, 90 * minute, "claude", 0.85},
		{2*day + 8*hour, 30 * minute, "gpt", 0.45},
	}

	events = make([]*layout.IntervalEvent, 0, len(specs))
	for _, s := range specs {
		events = append(events, &layout.IntervalEvent{
			FromMS:    base + s.offsetMS,
			ToMS:      base + s.offsetMS + s.durMS,
			LaneHint:  s.hint,
			Intensity: s.intensity,
		})
	}
	return
}

// =============================================================================
// Background band producers — demonstrate the iter.Seq pattern. Each
// producer walks the view range once per frame and yields the bands that
// intersect it; no slice is materialised.
// =============================================================================

var (
	weekendBandColor     = styletokens.NeutralSubtle.AsHex()&^0xff | 0x50  // muted neutral, low alpha
	officeHoursBandColor = styletokens.WarningDefault.AsHex()&^0xff | 0x14 // warm tint, very low alpha
)

// weekendBands shades every Saturday + Sunday across the visible window.
// Walks day by UTC midnight, yielding one full-day band per weekend day.
func weekendBands(viewMinMS, viewMaxMS int64) iter.Seq[layout.BackgroundBand] {
	return func(yield func(layout.BackgroundBand) bool) {
		dayMS := int64(24 * time.Hour / time.Millisecond)
		t0 := time.UnixMilli(viewMinMS).UTC()
		startMS := time.Date(t0.Year(), t0.Month(), t0.Day(), 0, 0, 0, 0, time.UTC).UnixMilli()
		for t := startMS; t < viewMaxMS; t += dayMS {
			wd := time.UnixMilli(t).UTC().Weekday()
			if wd == time.Saturday || wd == time.Sunday {
				if !yield(layout.BackgroundBand{
					FromMS: t,
					ToMS:   t + dayMS,
					Color:  weekendBandColor,
					Label:  wd.String(),
				}) {
					return
				}
			}
		}
	}
}

// officeHoursBands shades 09:00–17:00 UTC on every weekday inside the
// visible window. Walks day by day; emits nothing for weekends (which
// weekendBands already covers).
func officeHoursBands(viewMinMS, viewMaxMS int64) iter.Seq[layout.BackgroundBand] {
	return func(yield func(layout.BackgroundBand) bool) {
		dayMS := int64(24 * time.Hour / time.Millisecond)
		hourMS := int64(time.Hour / time.Millisecond)
		t0 := time.UnixMilli(viewMinMS).UTC()
		startMS := time.Date(t0.Year(), t0.Month(), t0.Day(), 0, 0, 0, 0, time.UTC).UnixMilli()
		for t := startMS; t < viewMaxMS; t += dayMS {
			wd := time.UnixMilli(t).UTC().Weekday()
			if wd == time.Saturday || wd == time.Sunday {
				continue
			}
			if !yield(layout.BackgroundBand{
				FromMS: t + 9*hourMS,
				ToMS:   t + 17*hourMS,
				Color:  officeHoursBandColor,
				Label:  "office hours",
			}) {
				return
			}
		}
	}
}

// composeBandProducers concatenates N producers into one. Bands paint in
// the order they're yielded, so earlier producers paint *below* later ones
// (weekend behind office-hours, in the demo's setup).
func composeBandProducers(producers ...timeline.BackgroundBandProducer) timeline.BackgroundBandProducer {
	return func(viewMinMS, viewMaxMS int64) iter.Seq[layout.BackgroundBand] {
		return func(yield func(layout.BackgroundBand) bool) {
			for _, p := range producers {
				for band := range p(viewMinMS, viewMaxMS) {
					if !yield(band) {
						return
					}
				}
			}
		}
	}
}

// makeAnnotationFixture returns six Grafana-style annotations spread
// across the three-day window: one deploy, one alert, one hotfix, one
// release, one incident-resolve, one config-change. PaletteIdx values fan
// across the IDS qualitative palette so the flags read as visually
// distinct. The hotfix lands 30 minutes after the alert — too close for
// side-by-side flags at the demo's default zoom — so the pair exercises
// the flag-row stagger (zoom in to watch them rejoin one row).
func makeAnnotationFixture() (out []*layout.Annotation) {
	base := time.Date(2026, 5, 15, 0, 0, 0, 0, time.UTC).UnixMilli()
	day := int64(24 * time.Hour / time.Millisecond)
	hour := int64(time.Hour / time.Millisecond)
	minute := int64(time.Minute / time.Millisecond)

	type spec struct {
		offsetMS int64
		palette  int32
		label    string
	}
	specs := []spec{
		{8 * hour, 0, "Deploy v2.4.1"},
		{day + 3*hour, 2, "Alert: API latency spike"},
		{day + 3*hour + 30*minute, 5, "Hotfix v2.4.2 rollout"},
		{day + 8*hour, 4, "Release notes published"},
		{2*day + 2*hour, 6, "Incident resolved"},
		{2*day + 10*hour, 8, "Config change: rate limit"},
	}
	out = make([]*layout.Annotation, 0, len(specs))
	for i, sp := range specs {
		out = append(out, &layout.Annotation{
			TMS:        base + sp.offsetMS,
			Number:     int32(i + 1),
			PaletteIdx: sp.palette,
			Label:      sp.label,
		})
	}
	return
}

// makeCommitFixture returns ~150 synthetic git-commit timestamps spread
// across the same three-day window the LLM sessions cover. Burstier in
// working hours (9–12, 14–18 UTC) so the rug strip has visible density
// peaks; quiet at night. Deterministic via a fixed PCG seed.
func makeCommitFixture() (points []*layout.PointEvent) {
	const (
		nCommits     = 150
		dayCount     = 3
		workHourFrom = 9
		workHourTo   = 18
		lunchHour    = 13
	)
	base := time.Date(2026, 5, 15, 0, 0, 0, 0, time.UTC).UnixMilli()
	day := int64(24 * time.Hour / time.Millisecond)
	hour := int64(time.Hour / time.Millisecond)

	rng := rand.New(rand.NewPCG(0xC0FFEE, 0xB16B00B5))
	points = make([]*layout.PointEvent, 0, nCommits)
	for range nCommits {
		dayIdx := int64(rng.IntN(dayCount))
		hr := workHourFrom + rng.IntN(workHourTo-workHourFrom)
		if hr == lunchHour && rng.IntN(3) == 0 {
			hr = workHourFrom + rng.IntN(workHourTo-workHourFrom)
		}
		minOffset := int64(rng.IntN(60 * 60 * 1000))
		tms := base + dayIdx*day + int64(hr)*hour + minOffset
		points = append(points, &layout.PointEvent{
			TMS:       tms,
			Intensity: 0.4 + rng.Float32()*0.5,
		})
	}
	return
}

// formatBrushCard renders the timeline's committed brush range, or says there
// is none. Read from the widget rather than from a copy the demo kept, so the
// card shows what the widget actually holds.
func formatBrushCard(tl *timeline.Timeline) (s string) {
	r, ok := tl.Brush()
	if !ok {
		return "None yet."
	}
	return formatDemoSpan(r.FromMS, r.ToMS)
}
