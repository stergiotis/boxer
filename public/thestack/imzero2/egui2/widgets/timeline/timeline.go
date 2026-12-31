// Package timeline is a semi-retained widget (ADR-0267) for interval events
// on a calendar axis. It packs IntervalEvents into non-overlapping lanes
// (greedy left-to-right) and paints them as filled rectangles on a
// PaintCanvas, with a calendar-aware tick axis along the bottom and a row of
// dates under it.
//
// A drag pans, Ctrl+scroll zooms and a double-click takes the view back
// ([Timeline.ResetView]). A click selects a bar, a mark or a lane, and the
// arrow keys go on from there. Overlapping intervals of one lane share its
// height.
//
// Basic usage:
//
//	tl := timeline.New(ids, "ops-deploys", events, timeline.Options{NowLine: true})
//	tl.SetPoints(commits) // data: points, annotations, an explicit range
//	// every frame:
//	ev := tl.Render()
//	if ev.SelectionChanged { use(ev.Selection) }
//
// Options are a struct kept as the public [Timeline.Opts] and re-read every
// frame, so a toggle is an assignment. Data the host does not re-declare per
// frame goes through SetIntervals / SetPoints / SetAnnotations; what the user
// did comes back in [Events]. Visual tweaks start from DefaultVisuals and go
// in [Options.Visuals].
//
// All state lives on the receiver pointer and the caller holds *Timeline
// across frames. Multiple instances coexist safely — Render wraps its body in
// c.IdScope(scopeKey). All time on the wire is int64 epoch milliseconds in
// UTC; [Options.TimeZone] localises the tick axis.
//
// # Validation policy
//
// Every public symbol classifies its input handling as one of three tiers,
// stated on a `// Validation:` line in the symbol's godoc:
//
//   - Panic: programmer errors (nil where required, structurally
//     impossible input). Fails loudly at the call site so bugs surface
//     during development. Examples: New(nil ids, ...), SetRange(t1, t0)
//     with t1 <= t0.
//
//   - Nil clears / no-op: data-shaped inputs where a missing value has an
//     obvious semantic ("no data"). Never panics. Examples: SetPoints(nil),
//     a nil Options.BackgroundBands or Options.Visuals.
//
//   - Snapshot at boundary: methods returning state computed during the
//     most recent Render reflect *that* frame, not the live data — see
//     LaneCount, Selection, CursorTime.
package timeline

import (
	"fmt"
	"iter"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/math/numerical/timeticks"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/axisruler"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// BackgroundBandProducer yields layout.BackgroundBand values lazily for a
// given view range. Called once per frame with the current viewMinMS /
// viewMaxMS; only bands that would be visible need to be yielded. Returns
// an iter.Seq so producers can be a `for t := startOfDay(...); t < end;
// t += day` loop without materialising a slice — bands that scale with
// the view (weekends, office hours, repeating maintenance windows) avoid
// allocation entirely on most frames.
type BackgroundBandProducer func(viewMinMS, viewMaxMS int64) iter.Seq[layout.BackgroundBand]

// Visuals bundles every visual-styling knob the Timeline exposes. All
// pixel dimensions are in egui logical pixels (post-DPI). Callers start
// from DefaultVisuals and hand the result to Options.Visuals:
//
//	v := timeline.DefaultVisuals()
//	v.LaneHeight = 30
//	v.IntensityColormap = styletokens.SequentialMagma
//	tl.Opts.Visuals = &v
//
// The struct has no internal invariants and accepts any field values; the
// widget will render whatever it's given, including zeroes (which produce
// degenerate-but-valid output). Use DefaultVisuals() for sensible
// IDS-token-derived starting values; the mutator form ensures callers
// can only modify defaults, never accidentally replace them with a
// zero-valued struct literal.
type Visuals struct {
	// Layout (pixel dimensions)
	LaneHeight float32
	LaneGap    float32
	AxisHeight float32
	// RolloverRowH is the height of the date row under the ticks; 0 leaves it
	// out, for a strip whose host shows the date elsewhere.
	RolloverRowH float32
	// CornerRadius rounds the interval bars, and only those: the bands, the
	// rug marks and the annotation flags each carry their own (0, 0, and a
	// chip radius respectively). It defaults to RoundingNone — see
	// DefaultVisuals for why a data mark is not a chip.
	CornerRadius float32
	BarMinPx     float32
	RugStripH    float32
	RugGap       float32
	// BrushStripH is the height of the range-brush strip; BrushGap the space
	// between it and the widget above. Both are inert unless Options.Brush is
	// given (ADR-0043 §SD16).
	BrushStripH     float32
	BrushGap        float32
	AnnotationBandH float32
	AnnotationFlagW float32
	AnnotationFlagH float32

	// Colors
	BgColor              color.Color
	AxisColor            color.Color
	TickMarkColor        color.Color
	TickLabelColor       color.Color
	RolloverColor        color.Color
	TooltipBgColor       color.Color
	TooltipFgColor       color.Color
	SelectionStrokeColor color.Color
	NowLineColor         color.Color
	// PlayheadColor tints the caller-set instant marker. Deliberately not
	// NowLineColor: the two can be on screen together, and a replay parked
	// three hours back with both drawn in the same ink would read as one
	// event twice rather than as two different instants.
	PlayheadColor color.Color
	// AnnotationFgColor inks the number on a flag. The zero value picks, per
	// flag, whichever of the theme's two extremes reads better on its hue.
	AnnotationFgColor color.Color
	// LaneCursorColor tints the horizontal lane cursor — the rule marking
	// the click-selected lane. Defaults to the same faint border token the
	// vertical hover crosshair uses, because the cursor is a locator, not
	// an emphasis: it runs the full width of an already-dense canvas and
	// must not compete with the event glyphs it passes behind. Dial it up
	// (SelectionStrokeColor, an accent) for a sparse timeline where the
	// row needs to announce itself.
	LaneCursorColor color.Color

	// Range-brush colors (ADR-0043 §SD16). The track is the unselected
	// strip; the fill is a committed range and the pending fill the one
	// being dragged — distinct so the user can tell a range they are making
	// from one they made, which matters most at the moment they overlap.
	BrushTrackColor       color.Color
	BrushFillColor        color.Color
	BrushPendingFillColor color.Color
	BrushEdgeColor        color.Color
	// BrushHintColor inks the resting affordance — the rail, its end caps and
	// the caption drawn on an unbrushed strip (ADR-0043 §SD19). It is a
	// disabled-text tone on purpose: the hint has to be legible enough to be
	// read once and quiet enough to be ignored afterwards, on a row that sits
	// directly under the tick labels.
	BrushHintColor color.Color
	// BrushHoverColor washes the whole track while the pointer is over it.
	// Hover is the moment the strip has to answer "is this a control", so the
	// wash is a state change the eye catches rather than a legible tint.
	BrushHoverColor color.Color
	// BrushHintText is the caption on an unbrushed strip. Empty drops it —
	// the rail and caps still paint — as does a strip too short or an axis too
	// narrow to carry it (see computeBrushHintLayout). It lives here rather
	// than behind an Option because the only reasons to change it are
	// presentational: localising it, or shortening it for a cramped panel.
	BrushHintText string

	// Flat event fills — used for interval bars and raw rug marks when
	// intensity is NOT the encoded dimension (see Options.NoIntensityEncoding).
	// A sequential colormap is lightness-monotonic from its dark end, so an
	// all-zero-intensity dataset (the common case when the caller never
	// attached an intensity column) would otherwise paint every glyph at the
	// near-background dark end and vanish against BgColor. These flat,
	// legible accent fills keep events readable; they are ignored entirely
	// while intensity encoding is on.
	IntervalColor color.Color
	PointColor    color.Color

	// Categorical colormaps
	IntensityColormap styletokens.SequentialE
	RugColormap       styletokens.SequentialE
}

// DefaultVisuals is the look Options.Visuals == nil selects.
func DefaultVisuals() (v Visuals) {
	v = Visuals{
		LaneHeight:   28,
		LaneGap:      4,
		AxisHeight:   22,
		RolloverRowH: 16,
		// RoundingNone, not RoundingSm. The ladder reserves 2 px for
		// "buttons, badges, inline chips" (ADR-0032 §SD3) and makes sharp
		// corners the default; an interval bar is a data mark, not chrome,
		// and rounding one costs twice over. Bars in a lane abut with only
		// the data's own gap between them, so two rounded ends 2 px apart
		// read as one ribbon with a notch pinched into it rather than as two
		// intervals. And a bar narrower than 4×the radius has no straight
		// edge left: at BarMinPx-ish widths — a same-day interval on a
		// months-wide axis — it domes into a capsule that reads as a glyph
		// someone chose rather than as a short span.
		CornerRadius:      styletokens.RoundingNone,
		BarMinPx:          1,
		RugStripH:         24,
		RugGap:            4,
		BrushStripH:       14,
		BrushGap:          4,
		AnnotationBandH:   18,
		AnnotationFlagW:   26,
		AnnotationFlagH:   14,
		IntensityColormap: styletokens.SequentialBatlow,
		RugColormap:       styletokens.SequentialBatlow,
	}
	v.BgColor = color.Hex(styletokens.NeutralBgSurface.AsHex()).Keep()
	v.AxisColor = color.Hex(styletokens.NeutralBorderFaint.AsHex()).Keep()
	v.TickMarkColor = color.Hex(styletokens.NeutralBorderFaint.AsHex()).Keep()
	v.TickLabelColor = color.Hex(styletokens.NeutralTextSecondary.AsHex()).Keep()
	v.RolloverColor = color.Hex(styletokens.NeutralTextPrimary.AsHex()).Keep()
	v.TooltipBgColor = color.Hex(styletokens.NeutralBgFaint.AsHex()).Keep()
	v.TooltipFgColor = color.Hex(styletokens.NeutralTextExtreme.AsHex()).Keep()
	v.SelectionStrokeColor = color.Hex(styletokens.NeutralTextExtreme.AsHex()).Keep()
	v.NowLineColor = color.Hex(styletokens.NeutralTextExtreme.AsHex()).Keep()
	// Warning, for the same reason a replayed view is banner-warned: the
	// playhead marks a moment that is not now, and the palette should say so
	// before the axis has to be read.
	v.PlayheadColor = color.Hex(styletokens.WarningDefault.AsHex()).Keep()
	v.LaneCursorColor = color.Hex(styletokens.NeutralBorderFaint.AsHex()).Keep()
	// Brush palette. The track is the panel ground the strip sits on; the
	// committed fill is the selection accent at low alpha so the availability
	// and preview layers underneath it (ADR-0197 §SD9) stay readable through
	// it, and the pending fill is brighter because a gesture in flight is the
	// thing the eye should be following. The edges are opaque — they are the
	// bounds the user is placing, and a fuzzy bound is not one.
	v.BrushTrackColor = color.Hex(styletokens.NeutralBgPanel.AsHex()).Keep()
	v.BrushFillColor = brushAlpha(styletokens.InfoDefault.AsHex(), 0x40)
	v.BrushPendingFillColor = brushAlpha(styletokens.InfoDefault.AsHex(), 0x70)
	v.BrushEdgeColor = color.Hex(styletokens.InfoDefault.AsHex()).Keep()
	// The affordance layer (§SD19). Disabled-text for the resting hint, and a
	// low-alpha wash of the same accent the range uses for hover — hovering is
	// a promise about what a drag would paint, so it should be that colour and
	// nothing else.
	v.BrushHintColor = color.Hex(styletokens.NeutralTextDisabled.AsHex()).Keep()
	v.BrushHoverColor = brushAlpha(styletokens.InfoDefault.AsHex(), 0x1c)
	v.BrushHintText = defaultBrushHintText
	// Flat fills for the intensity-off path: the soft accent for the larger
	// bar areas, the brighter info hue for the thin 1-px rug marks that need
	// more punch to read. Both sit at IDS lightness ~0.80 — high contrast
	// against the ~0.24 NeutralBgSurface canvas.
	v.IntervalColor = color.Hex(styletokens.AccentDefault.AsHex()).Keep()
	v.PointColor = color.Hex(styletokens.InfoDefault.AsHex()).Keep()
	return
}

const (
	defaultContainerW        float32 = 1024
	defaultRawPointThreshold int32   = 500
	rangePaddingFraction     float64 = 0.02
	tickMarkHeight           float32 = 6
	tickLabelOffsetY         float32 = 8
	tickLabelFontSize        float32 = 11
	rolloverLabelFontSize    float32 = 10
	minZoomMul               float32 = 0.05
	maxZoomMul               float32 = 20.0
	rugMarkWidthPx           float32 = 1.0
	rugDensityMinPx          float32 = 1.0
	// rugDensityMinTint floors the density-mode rug colormap input so even
	// single-event buckets land at a mid-palette brightness instead of the
	// near-bg dark end. Without this, low-count cells visually vanish
	// against NeutralBgSurface — they're there but unreadable. Applies
	// only to density mode; raw mode preserves per-point Intensity intact.
	rugDensityMinTint float32 = 0.3
	labelPaddingX     float32 = 8
	labelBandMaxW     float32 = 200
	// labelBandMaxShare is the most of the canvas the lane names take: on a
	// narrow pane the axis is what the reader came for.
	labelBandMaxShare float32 = 0.35
	crosshairWidthPx  float32 = 1
	// laneCursorWidthPx is the stroke of the horizontal lane cursor. Held
	// at the vertical crosshair's weight on purpose: the two read as one
	// pair of orthogonal locators rather than as two competing marks.
	laneCursorWidthPx       float32 = 1
	selectionStrokeWidthPx  float32 = 2
	hoverStrokeWidthPx      float32 = 1
	annotationGap           float32 = 4
	annotationFlagPaddingY  float32 = 2
	annotationFlagCornerR   float32 = 2
	annotationDashLen       float32 = 4
	annotationGapLen        float32 = 4
	annotationStrokeW       float32 = 1
	annotationFlagFontSize  float32 = 10
	annotationHitCorridorPx float32 = 13
	// annotationSelectionInsetPx widens the back-fill rect drawn behind a
	// selected annotation flag — the visible margin between back-fill
	// and flag fill reads as the selection outline. Avoids PaintRectStroke
	// which would clip against the canvas top edge at y=0.
	annotationSelectionInsetPx float32 = 2
	// annotationMaxFlagRows caps the flag stagger: flags whose x-extents
	// collide drop to lower rows (growing the annotation band) up to this
	// many rows, beyond which layout.PackFlagRows degrades to least-overlap
	// placement within the last-resort row. Bounds the vertical space a
	// pathologically dense annotation set can claim. Promote to Visuals if
	// a caller needs to tune.
	annotationMaxFlagRows int32   = 3
	nowLineWidthPx        float32 = 1.5
	// The playhead's rule is heavier than the now line's and carries a caret,
	// because it is the mark the user is steering: it has to be findable on a
	// strip already carrying bands, a rug and a brush.
	playheadWidthPx float32 = 2
	playheadCaretW  float32 = 9
	playheadCaretH  float32 = 6
	emptyFallback           = 1 * time.Hour
	// maxViewSpanSeconds is the widest view zoom-out reaches: 1000 years,
	// held in seconds because it overflows time.Duration.
	maxViewSpanSeconds  float64 = 1000 * 365.25 * 24 * 3600
	maxViewSpanUnitsCap float64 = 1 << 60
	// canvasIdKey names the PaintCanvas this widget drains into. It is a
	// const because the id is derived twice per frame: once at the top of
	// renderBody to read last frame's response flags (the pan gate), and
	// once when the canvas is actually built at the end. Both derivations
	// run inside the same IdScope, and Derive is a pure hash XOR of the
	// stack top, so the two agree by construction.
	canvasIdKey = "canvas"
)

// SelectionKindE discriminates what a Timeline currently has selected.
// SelectionNone is the zero value; callers should always inspect Kind
// before reading Interval or Bucket.
type SelectionKindE uint8

const (
	SelectionNone SelectionKindE = iota
	SelectionInterval
	SelectionBucket
	SelectionAnnotation
	SelectionLane
)

// verticalLayout bundles the per-frame Y geometry of the timeline canvas
// plus the horizontal axis bounds. Computed once at the start of
// renderBody and threaded through every paint* / hitTest* method to
// eliminate the previous 5-position parameter list (topReserved,
// rugTopY, laneBaseY, axisBaselineY, axisStartPx, axisEndPx, ...) those
// methods used to take.
type verticalLayout struct {
	topReserved    float32 // top of any glyph; >0 when annotations reserved
	rugTopY        float32 // top of rug strip (== topReserved)
	laneBaseY      float32 // top of first lane row
	laneAreaH      float32 // total height of all lane rows + gaps
	axisBaselineY  float32 // 1-px axis baseline; lanes end here
	rolloverStartY float32 // first rollover row top
	totalH         float32 // canvas total height (max of content + effH)
	axisStartPx    float32 // == labelW; left edge of the time axis
	axisEndPx      float32 // == effW; right edge of the time axis
}

// clipToAxis returns the input rect-x-range clamped to [axisStartPx,
// axisEndPx], with ok=false when the range is entirely outside the axis
// (no need to paint).
func (vl verticalLayout) clipToAxis(x0, x1 float32) (cx0, cx1 float32, ok bool) {
	if x1 <= vl.axisStartPx || x0 >= vl.axisEndPx {
		return
	}
	cx0 = max(x0, vl.axisStartPx)
	cx1 = min(x1, vl.axisEndPx)
	ok = true
	return
}

// flagLayout bundles the per-frame annotation-flag arrangement: the
// on-screen annotations (input slice order preserved), their screen-x
// centers, and the stagger row each flag occupies so colliding flags
// never paint over one another (rows via layout.PackFlagRows, capped at
// annotationMaxFlagRows). Computed once per frame in renderBody — after
// the tick map (x positions need it) and before computeVerticalLayout
// (the band height needs rowCount) — then threaded to paintAnnotations
// and flagAt so paint and click geometry can't drift.
type flagLayout struct {
	anns []*layout.Annotation
	xs   []float32
	// flagXs are the flags' centers: xs, but for a flag the canvas would cut
	// at an end, which stands inside it with its dash still on the instant.
	flagXs   []float32
	rows     []int32
	rowCount int32
	// labels is empty until placeFlagLabels ran, and parallel to anns after.
	labels []flagLabel
}

// computeFlagLayout resolves screen-x for every annotation, filters to
// the ones inside the axis range, and packs their flags into stagger
// rows. axisStartPx/axisEndPx mirror the verticalLayout fields of the
// same name but arrive as parameters because this runs before
// computeVerticalLayout (which consumes the row count). Off-screen
// annotations don't participate at all: they neither consume a stagger
// row nor respond to clicks — an invisible flag must not steal a click
// from a visible one.
func (inst *Timeline) computeFlagLayout(tm layout.TickMap, axisStartPx, axisEndPx float32) (fl flagLayout) {
	if len(inst.annotations) == 0 {
		return
	}
	fl.anns = make([]*layout.Annotation, 0, len(inst.annotations))
	fl.xs = make([]float32, 0, len(inst.annotations))
	fl.flagXs = make([]float32, 0, len(inst.annotations))
	margin := inst.visuals.AnnotationFlagW/2 + annotationSelectionInsetPx
	centers := make([]float64, 0, len(inst.annotations))
	for _, a := range inst.annotations {
		if a == nil {
			continue
		}
		x := float32(tm.MapMSToX(a.TMS))
		if x < axisStartPx || x > axisEndPx {
			continue
		}
		fl.anns = append(fl.anns, a)
		flagX := max(min(x, axisEndPx-margin), margin)
		fl.xs = append(fl.xs, x)
		fl.flagXs = append(fl.flagXs, flagX)
		centers = append(centers, float64(flagX))
	}
	fl.rows, fl.rowCount = layout.PackFlagRows(centers, float64(inst.visuals.AnnotationFlagW), annotationMaxFlagRows)
	return
}

// flagRowY returns the top/bottom y of the flag rect in stagger row r.
// Row r owns the slab [r·AnnotationBandH, (r+1)·AnnotationBandH); the
// flag sits annotationSelectionInsetPx inside the slab top so the
// selection back-fill's margin stays visible (AnnotationBandH = FlagH +
// 2 × inset at the defaults — see DefaultVisuals).
func (inst *Timeline) flagRowY(row int32) (flagY0, flagY1 float32) {
	flagY0 = float32(row)*inst.visuals.AnnotationBandH + annotationSelectionInsetPx
	flagY1 = flagY0 + inst.visuals.AnnotationFlagH
	return
}

// SelectionInfo is the snapshot returned by Timeline.Selection. Interval,
// Bucket, Annotation, and Lane are all pointers — non-nil iff Kind matches
// the corresponding SelectionKindE value. The zero value (Kind ==
// SelectionNone, all pointers nil) is what callers see before any click.
//
// Lane addresses a copy of the lane as the most recent Render packed it,
// not the widget's live row: the assignment is rebuilt from scratch every
// frame (see laneRef), so a pointer into it would go stale after one
// frame. The copy is a stable snapshot — its Items are caller-owned
// *IntervalEvent pointers that stay valid — but it does not track later
// repacks. Re-read Selection each frame to follow them.
type SelectionInfo struct {
	Kind       SelectionKindE
	Interval   *layout.IntervalEvent
	Bucket     *layout.Bucket
	Annotation *layout.Annotation
	Lane       *layout.Lane
}

// laneRef identifies a click-selected lane by stable identity rather than
// by a *layout.Lane or a bare row index. renderBody reruns
// layout.PackLanes every frame, so the assignment (and therefore any
// pointer into it) is rebuilt from scratch each time.
//
// Hinted lanes re-resolve by hint — PackLanes emits exactly one lane per
// distinct LaneHint, so the name survives repacks, data swaps, and lane
// reordering. Unhinted auto lanes have no stable name and re-resolve by
// index, which holds as long as the interval set does; once the greedy
// packer reshuffles them the reference stops resolving and the selection
// reads as SelectionNone (see resolveLane).
//
// Only meaningful while selection.Kind == SelectionLane — every read site
// gates on that, so a stale ref left behind by another selection kind is
// unreachable rather than wrong.
type laneRef struct {
	hint  string
	index int32
}

// probeSeq is this instance's slot for one probe role, derived from the id
// stack at RENDER time rather than at New: windowhost pushes its per-window
// salt as an id scope around Frame, so a value minted in Mount would read an
// empty stack and two windows would share a slot (ADR-0267 W7). Called
// inside the Render scope, [c.WidgetIdStack.ProbeSeq] sees that scope.
func (inst *Timeline) probeSeq(role string) (seq uint64) {
	return inst.ids.ProbeSeq(role)
}

// defaultLODScales is the binning ladder used by Timeline when the caller
// does not set Options.LODScales. Spans 1 ms → 1 week so a single index can
// serve everything from sub-second log streams to multi-month dashboards.
var defaultLODScales = []time.Duration{
	1 * time.Millisecond,
	10 * time.Millisecond,
	100 * time.Millisecond,
	1 * time.Second,
	10 * time.Second,
	1 * time.Minute,
	5 * time.Minute,
	30 * time.Minute,
	1 * time.Hour,
	6 * time.Hour,
	24 * time.Hour,
	7 * 24 * time.Hour,
}

// Timeline is a calendar-axis interval-event visualization. It is constructed
// with New and reused across frames via Render. SetIntervals / SetRange
// mutate the widget between frames without losing identity (the scopeKey
// stays stable, so the drag-pan anchor and the pinned viewport survive data
// updates — though SetIntervals / SetPoints / SetAnnotations deliberately
// drop a user-driven pin so new data auto-fits; see dropInteractivePin).
type Timeline struct {
	// Opts is re-read at the top of every Render (see [Options]).
	Opts Options

	ids      *c.WidgetIdStack
	scopeKey string
	// events is the frame's scratch, returned by Render.
	events Events

	intervals   []*layout.IntervalEvent
	points      []*layout.PointEvent
	annotations []*layout.Annotation

	lodIndex          *layout.LODIndex
	lodScales         []time.Duration
	rawPointThreshold int32

	explicitRange  bool
	interactivePin bool
	viewMinMS      int64
	viewMaxMS      int64
	// home is the range the caller set, which ResetView goes back to; without
	// one that is the extent of the data. moved is true once a pan, a zoom or
	// an arrow key took the view off it.
	home                 bool
	homeMinMS, homeMaxMS int64
	moved                bool

	// tracks spreads the overlapping bars of each lane (see overlapTracks);
	// parallel to laneAssn.Lanes.
	tracks [][]barTrack
	// The words of the marks on screen, kept between frames.
	intervalWords   textCache[layout.IntervalEvent]
	annotationWords textCache[layout.Annotation]
	// keyFrameID is the frame that captures the canvas's keys, 0 while there
	// is none; keyAt is the interval the arrow keys went to last.
	keyFrameID uint64
	keyAt      *layout.IntervalEvent

	// Drag-pan state. dragging turns true on the frame a press lands on the
	// canvas and stays true until the button releases; lastPtrX is the global
	// pointer x that frame saw. The press frame only seeds the anchor, so a
	// plain click (press + release without motion) pans by nothing and still
	// selects — egui hands us `clicked()` only when the gesture stayed under
	// its drag threshold.
	dragging bool
	lastPtrX float32

	containerW float32

	visuals Visuals

	interactionEnabled bool

	backgroundBands BackgroundBandProducer
	nowLineEnabled  bool
	// playheadMS is the caller-set instant, valid only while playheadHas.
	// Zero is a real epoch millisecond, so presence needs its own flag rather
	// than a sentinel.
	playheadMS         int64
	playheadHas        bool
	intensityEncoded   bool
	fadeIntervalColors bool
	intervalColors     []color.Color // categorical interval palette (KindID-indexed); overrides intensity when non-empty

	selection SelectionInfo
	// selLane backs a SelectionLane selection. Read only while
	// selection.Kind == SelectionLane; see laneRef for why the lane cannot
	// be stored as a pointer.
	selLane laneRef

	cursorTimeMS    int64
	cursorTimeValid bool

	// Last-frame view snapshot, written at the end of renderBody and
	// read by SelectBucketAt to resolve a time → bucket lookup at the
	// scale the user is currently viewing. lastViewPxWidth == 0 means
	// "no render has happened yet"; callers get a silent no-op.
	lastViewMinMS   int64
	lastViewMaxMS   int64
	lastViewPxWidth int32

	// Range-brush state (ADR-0043 §SD16). All of it is inert unless
	// Options.Brush is set: brushEnabled gates the strip's canvas, its input
	// and its paint, so a timeline without a brush is byte-identical on the
	// wire to one from before the brush existed.
	brushEnabled bool
	// brushing is true between the press and the release of one gesture.
	// anchor/cur are the two ends as it is made; from/to/has are the
	// committed result. They are separate because a gesture in flight must
	// not overwrite the range the user last settled on until it finishes.
	//
	// Only the two ends in milliseconds are held. The gesture's pixel travel
	// used to be kept alongside them to decide click-vs-drag; egui decides
	// that now (see advanceBrush), so there is nothing left to measure in
	// screen space.
	brushing      bool
	brushAnchorMS int64
	brushCurMS    int64
	brushFromMS   int64
	brushToMS     int64
	brushHas      bool
	// Last strip-relative pointer x, held so a drag that leaves the strip
	// keeps tracking instead of freezing. See brushCursorX.
	brushLastX   float32
	brushLastXOK bool

	// loc localises the tick axis and the rollover rows. nil is UTC, which is
	// what the widget did before the option existed and stays the default: a
	// timeline of machine data is often read across boxes, and UTC is the only
	// zone that means the same thing on all of them.
	loc *time.Location

	laneAssn layout.LaneAssignment

	// Offset axis (ADR-0043 SD17, update 2026-08-28): when offsetAxis is set
	// every int64 value counts unit from a zero that is no calendar instant;
	// the calendar-only features are inert. unit == 0 is the millisecond.
	offsetAxis bool
	unit       time.Duration
	// lockedView leaves the view to the host: no wheel zoom, no drag pan.
	lockedView bool
}

// Options configures a Timeline. The zero value is the default widget: the
// calendar axis in UTC, interactive, intensity-coloured, no brush. Render
// re-reads every field each frame, so a toggle is an assignment on
// [Timeline.Opts]; the three marked "read at New" shape state the widget
// builds once and are not re-read.
type Options struct {
	// TimeZone localises the tick axis, the date row and every time a tooltip
	// says; nil is UTC.
	// Two readouts of one instant in different zones is a defect the user
	// has to decode, so match the zone of the controls beside the timeline.
	TimeZone *time.Location
	// ContainerWidth is the canvas width for the frames before the widget's
	// own pane probe answers; 0 is 1024. After that the widget fits its
	// width to its pane; its height is always content-driven.
	ContainerWidth float32
	// NotInteractive renders read-only: no pan, zoom, selection, keys or hover
	// tooltip.
	NotInteractive bool
	// NoFlagLabels leaves an annotation's label off its flag, for a host that
	// lists the labels beside the timeline. By default a label is drawn where
	// its row has room for it.
	NoFlagLabels bool
	// BackgroundBands, when set, yields shaded ranges (weekends, office
	// hours, maintenance windows) for the current view; they paint under
	// every other glyph. Called once per frame; yield only bands that
	// intersect the view.
	BackgroundBands BackgroundBandProducer
	// NowLine draws a vertical line at time.Now() while it falls inside the
	// view. Inert on an offset axis.
	NowLine bool
	// NoIntensityEncoding paints bars and raw rug marks in the flat
	// Visuals.IntervalColor / PointColor instead of deriving the fill from
	// each event's Intensity. Set it when the data carries no intensity: a
	// sequential colormap paints zero at its dark end, which vanishes
	// against the background. The density rug is unaffected.
	NoIntensityEncoding bool
	// IntervalColors, when non-empty, paints bars from this palette indexed
	// by IntervalEvent.KindID (modulo len); it outranks intensity and flat
	// colouring, unless FadeIntervalColors brings intensity back.
	IntervalColors []color.Color
	// FadeIntervalColors scales each IntervalColors entry's alpha by its
	// event's Intensity, so the hue says which kind and the opacity how much.
	// An Intensity of 0 paints nothing, so a caller whose smallest bar must
	// stay visible floors it. Inert without IntervalColors or under
	// NoIntensityEncoding.
	FadeIntervalColors bool
	// Visuals replaces DefaultVisuals when non-nil. Start from
	// DefaultVisuals and change the fields you care about.
	Visuals *Visuals
	// RawPointThreshold is the visible-item count above which the rug strip
	// switches from raw marks to density bins; 0 is 500.
	RawPointThreshold int32
	// LODScales overrides the rug's bin ladder, strictly ascending; nil is
	// the default 1 ms … 1 w ladder. A change rebuilds the LOD index.
	LODScales []time.Duration
	// Brush adds the range-brush strip under the axis. Off, no strip is
	// emitted and no row reserved. A completed gesture arrives in
	// [Events.BrushChanged]; [Timeline.Brush] reads the committed range.
	Brush bool
	// OffsetAxis makes the axis an offset from zero instead of the
	// calendar: every int64 value counts OffsetUnit (0 is the millisecond)
	// from a zero that is no calendar instant; ticks are offset labels and
	// the rollover rows, now line and time zone are inert. Read at New.
	OffsetAxis bool
	OffsetUnit time.Duration
	// LockedView leaves the view to the host: no wheel zoom, no drag pan,
	// while hover, click, selection and the brush still work — for a
	// timeline under a widget that owns the time axis and drives
	// SetRangeUnits every frame.
	LockedView bool
}

// Events is what one Render produced from the previous frame's input.
type Events struct {
	// SelectionChanged is true on a frame a primary click or a key changed the
	// selection — including one that cleared it — and Selection is the
	// new value. Programmatic selection (SelectAnnotationByNumber,
	// ClearSelection, SetIntervals, …) is the host's own doing and is not
	// reported.
	SelectionChanged bool
	Selection        SelectionInfo
	// BrushChanged is true on the frame a brush gesture completed; Brush is
	// the committed range and BrushOk false when the gesture cleared it.
	// SetBrush / ClearBrush are not reported.
	BrushChanged bool
	Brush        BrushRange
	BrushOk      bool
}

// New constructs a Timeline that paints the given intervals. ids and
// scopeKey are required (panic on nil / empty); intervals may be nil for
// an empty-state widget that still renders the axis. Points, annotations
// and an explicit range are data, set with SetPoints, SetAnnotations and
// SetRange after New.
func New(ids *c.WidgetIdStack, scopeKey string, intervals []*layout.IntervalEvent, opts Options) (inst *Timeline) {
	if ids == nil {
		panic("timeline: New requires a non-nil ids stack")
	}
	if scopeKey == "" {
		panic("timeline: New requires a non-empty scopeKey")
	}
	inst = &Timeline{
		ids:        ids,
		scopeKey:   scopeKey,
		intervals:  intervals,
		Opts:       opts,
		offsetAxis: opts.OffsetAxis,
		unit:       opts.OffsetUnit,
	}
	if inst.offsetAxis && inst.unit <= 0 {
		inst.unit = time.Millisecond
	}
	inst.applyOpts()
	inst.rebuildLOD()
	return
}

// applyOpts resolves Opts into the fields the renderer reads. Called from
// New and at the top of every Render; rebuilds the LOD index when the
// ladder changed.
func (inst *Timeline) applyOpts() {
	o := &inst.Opts
	if inst.loc != o.TimeZone {
		inst.loc = o.TimeZone
		inst.dropWords()
	}
	inst.containerW = o.ContainerWidth
	if inst.containerW <= 0 {
		inst.containerW = defaultContainerW
	}
	inst.interactionEnabled = !o.NotInteractive
	inst.backgroundBands = o.BackgroundBands
	inst.nowLineEnabled = o.NowLine
	inst.intensityEncoded = !o.NoIntensityEncoding
	inst.intervalColors = o.IntervalColors
	inst.fadeIntervalColors = o.FadeIntervalColors
	if o.Visuals != nil {
		inst.visuals = *o.Visuals
	} else {
		inst.visuals = DefaultVisuals()
	}
	inst.rawPointThreshold = o.RawPointThreshold
	if inst.rawPointThreshold <= 0 {
		inst.rawPointThreshold = defaultRawPointThreshold
	}
	scales := o.LODScales
	if len(scales) == 0 {
		scales = defaultLODScales
	}
	if !slices.Equal(scales, inst.lodScales) {
		inst.lodScales = scales
		if inst.lodIndex != nil {
			inst.rebuildLOD()
		}
	}
	inst.brushEnabled = o.Brush
	inst.lockedView = o.LockedView
}

// rugReserved returns true when the renderer must reserve vertical space
// for the rug strip — i.e. the caller attached points AND non-zero
// rugStripH. Suppressing one or the other lets callers without point data
// keep the legacy intervals-only layout.
func (inst *Timeline) rugReserved() (yes bool) {
	yes = len(inst.points) > 0 && inst.visuals.RugStripH > 0
	return
}

// annotationReserved returns true when the renderer must reserve vertical
// space at the top for the annotation flag band. Zero-annotation timelines
// keep their previous layout.
func (inst *Timeline) annotationReserved() (yes bool) {
	yes = len(inst.annotations) > 0
	return
}

// SetIntervals replaces the intervals shown by this timeline. Safe to call
// between frames; the next Render reflects the new data. Pass nil to clear.
// Any existing interval selection is cleared because the previously-held
// *IntervalEvent pointer may no longer appear in the new slice. Any
// user-driven viewport pin is dropped so new data auto-fits — callers
// who want their pinned range preserved across data swaps should re-pin
// via SetRange after.
//
// A lane selection is deliberately NOT cleared: it is held by stable
// identity, so a hinted lane keeps its cursor across the swap (the same
// actor's row, refilled with new events) while an unhinted auto lane
// degrades to SelectionNone once the packer reshuffles it. See laneRef.
func (inst *Timeline) SetIntervals(intervals []*layout.IntervalEvent) {
	inst.intervals = intervals
	inst.intervalWords.drop()
	inst.keyAt = nil
	if inst.selection.Kind == SelectionInterval {
		inst.selection = SelectionInfo{}
	}
	inst.dropInteractivePin()
}

// SetPoints replaces the point events shown by this timeline and rebuilds
// the LOD index. Safe to call between frames; pass nil to clear. Any
// existing bucket selection is cleared because the LOD index is rebuilt
// from scratch and bucket identity (StartMS) may not survive.
func (inst *Timeline) SetPoints(points []*layout.PointEvent) {
	inst.points = points
	inst.rebuildLOD()
	if inst.selection.Kind == SelectionBucket {
		inst.selection = SelectionInfo{}
	}
	inst.dropInteractivePin()
}

// SetPlayhead marks one instant on the canvas: a vertical rule with a caret
// at its head, at tMS (epoch milliseconds, UTC).
//
// It is for a caller that is *moving through* the timeline rather than looking
// at it — a replay transport marking where playback has got to, a scrubber,
// a step-debugger's current frame. The now line answers "where is the
// present"; this answers "where am I", and the two are different questions
// whenever the view is historical.
//
// There is no playhead option: an instant that never moves is an annotation, and
// annotations already carry the flag, the number and the selection a fixed
// marker wants. Set it per frame from whatever the caller is tracking.
//
// Like the now line, it paints only while tMS falls inside the view and
// vanishes silently otherwise — a mark clamped to the edge would claim a
// position it does not have.
//
// Validation: any int64 is accepted; an off-view value simply does not paint.
func (inst *Timeline) SetPlayhead(tMS int64) {
	inst.playheadMS, inst.playheadHas = tMS, true
}

// ClearPlayhead drops the instant marker. Call it when the caller has no
// position to report — before playback reaches its first frame, or after a
// seek has invalidated the last one — rather than leaving the previous mark
// standing, which would point at a moment nothing is showing.
func (inst *Timeline) ClearPlayhead() {
	inst.playheadMS, inst.playheadHas = 0, false
}

// Playhead returns the marked instant. ok is false when none is set.
//
// Validation: snapshot at boundary — the value is whatever the last
// SetPlayhead/ClearPlayhead left, not something the widget derives.
func (inst *Timeline) Playhead() (tMS int64, ok bool) {
	if !inst.playheadHas {
		return
	}
	tMS, ok = inst.playheadMS, true
	return
}

// SetAnnotations replaces the annotations shown by this timeline. Safe
// to call between frames; pass nil to clear. Any existing annotation
// selection is cleared because the previously-held *Annotation pointer
// may no longer appear in the new slice — callers wanting to preserve
// a selection across SetAnnotations should re-resolve via
// SelectAnnotationByNumber afterward.
func (inst *Timeline) SetAnnotations(annotations []*layout.Annotation) {
	inst.annotations = annotations
	inst.annotationWords.drop()
	if inst.selection.Kind == SelectionAnnotation {
		inst.selection = SelectionInfo{}
	}
	inst.dropInteractivePin()
}

// SelectAnnotationByNumber programmatically selects the annotation with
// the given Number. Used by sibling widgets to drive the same selection
// state — e.g. a detail panel that says "show details for annotation #3"
// calls SelectAnnotationByNumber(3) on the timeline. No-op when no
// annotation with that Number exists; never panics.
func (inst *Timeline) SelectAnnotationByNumber(number int32) {
	for _, a := range inst.annotations {
		if a == nil {
			continue
		}
		if a.Number == number {
			inst.selection = SelectionInfo{Kind: SelectionAnnotation, Annotation: a}
			return
		}
	}
}

// SelectIntervalByPointer programmatically selects the given interval
// event. Symmetric with SelectAnnotationByNumber for the cross-widget-
// linking pattern; a sibling widget holding the same *IntervalEvent
// (passed to New / SetIntervals) drives the timeline's
// selection by calling this method. No-op when ev is nil or not in the
// current intervals slice; never panics.
func (inst *Timeline) SelectIntervalByPointer(ev *layout.IntervalEvent) {
	if ev == nil {
		return
	}
	if slices.Contains(inst.intervals, ev) {
		inst.selection = SelectionInfo{Kind: SelectionInterval, Interval: ev}
	}
}

// SelectBucketAt programmatically selects the LOD bucket containing tMS
// at the scale of the most recent Render. Symmetric with
// SelectAnnotationByNumber / SelectIntervalByPointer for the cross-
// widget-linking pattern; a sibling histogram or table drives the
// timeline's rug selection by calling this method with the relevant
// epoch-ms.
//
// No-op when:
//   - No render has happened yet (the last-frame view snapshot is empty).
//   - The LOD index is empty (no points attached via SetPoints).
//   - tMS falls in a bucket that holds zero events at the picked scale.
//
// Selection resolution uses the SAME view + pxWidth the last Render saw,
// which is also what the user's current screen shows — the picked bucket
// is what would have been hit had the user clicked at tMS on the rug.
func (inst *Timeline) SelectBucketAt(tMS int64) {
	if inst.lodIndex == nil || inst.lastViewPxWidth == 0 {
		return
	}
	b, _, ok := inst.lodIndex.BucketAt(tMS, inst.lastViewMinMS, inst.lastViewMaxMS, inst.lastViewPxWidth)
	if !ok {
		return
	}
	bucket := b
	inst.selection = SelectionInfo{Kind: SelectionBucket, Bucket: &bucket}
}

// SelectLaneByHint programmatically selects the lane pinned to the given
// LaneHint — the lane counterpart of SelectAnnotationByNumber /
// SelectIntervalByPointer for the cross-widget-linking pattern. A sibling
// table listing the same actors ("which scope / provider / host is this
// row?") drives the timeline's lane cursor by calling this with the row's
// hint.
//
// No-op when:
//   - hint is empty (unhinted auto lanes have no stable name to address).
//   - No render has happened yet — Render is what runs the packer that
//     turns hints into lanes, so the assignment is empty before it.
//   - No lane carries that hint in the most recent assignment.
//
// Never panics; never clears an existing selection on a miss.
func (inst *Timeline) SelectLaneByHint(hint string) {
	if hint == "" {
		return
	}
	for i := range inst.laneAssn.Lanes {
		if inst.laneAssn.Lanes[i].Hint != hint {
			continue
		}
		inst.selection = SelectionInfo{Kind: SelectionLane}
		inst.selLane = laneRef{hint: hint, index: int32(i)}
		return
	}
}

// Selection returns the current click-driven selection. Kind ==
// SelectionNone before the first click and after any click-miss or
// click-same-to-clear gesture.
//
// A SelectionLane is re-resolved against the most recent Render's lane
// assignment on every call (the widget stores a stable laneRef, not a
// pointer) and materialises Lane as a snapshot copy. A lane reference that
// no longer resolves — an unhinted auto lane the packer reshuffled, a
// hinted lane whose events all vanished — degrades to SelectionNone rather
// than reporting SelectionLane with a nil Lane, so the "pointer non-nil iff
// Kind matches" invariant holds unconditionally.
func (inst *Timeline) Selection() (sel SelectionInfo) {
	sel = inst.selection
	if sel.Kind != SelectionLane {
		return
	}
	idx, ok := inst.resolveLane(inst.selLane)
	if !ok {
		sel = SelectionInfo{}
		return
	}
	lane := inst.laneAssn.Lanes[idx]
	sel.Lane = &lane
	return
}

// resolveLane maps a laneRef onto the most recent Render's lane
// assignment. Hinted refs match by name — surviving repacks, reordering,
// and data swaps. Unhinted refs match by index, and only while that index
// still holds an unhinted lane: once a hint claims the slot the auto lane
// the ref meant is gone, and reporting the newcomer would silently move
// the user's selection to a row they never clicked.
func (inst *Timeline) resolveLane(ref laneRef) (idx int32, ok bool) {
	if ref.hint != "" {
		for i := range inst.laneAssn.Lanes {
			if inst.laneAssn.Lanes[i].Hint == ref.hint {
				idx, ok = int32(i), true
				return
			}
		}
		return
	}
	if ref.index < 0 || ref.index >= inst.laneAssn.LaneCount() {
		return
	}
	if inst.laneAssn.Lanes[ref.index].Hint != "" {
		return
	}
	idx, ok = ref.index, true
	return
}

// sameLane reports whether ref designates the lane currently at idx —
// the comparison behind the click-the-selected-lane-again toggle. Uses the
// same identity rule as resolveLane: by hint when either side carries one,
// by index otherwise.
func (inst *Timeline) sameLane(ref laneRef, idx int32) (yes bool) {
	if idx < 0 || idx >= inst.laneAssn.LaneCount() {
		return
	}
	hint := inst.laneAssn.Lanes[idx].Hint
	if hint != "" || ref.hint != "" {
		yes = ref.hint == hint
		return
	}
	yes = ref.index == idx
	return
}

// ClearSelection unsets any current selection, equivalent to a click in
// empty canvas space. Use when the host UI provides its own "clear"
// affordance.
func (inst *Timeline) ClearSelection() {
	inst.selection = SelectionInfo{}
}

// CursorTime returns the calendar time under the cursor for the most
// recent Render call, or zero + false when the cursor is not over the
// data area (off canvas, over the label band, before first render, or
// interaction is disabled). Hosts can use this to render a live readout
// — e.g. paired with humanize.Time for a relative-time label.
func (inst *Timeline) CursorTime() (t time.Time, ok bool) {
	if !inst.cursorTimeValid {
		return
	}
	t = inst.unitsToTime(inst.cursorTimeMS)
	ok = true
	return
}

// rebuildLOD rebuilds the LOD index from the current points + scales. Called
// from New after options are applied and from SetPoints. Cheap when points
// is empty (allocates only the empty scale maps).
func (inst *Timeline) rebuildLOD() {
	inst.lodIndex = layout.BuildLODIndexUnit(asPointValues(inst.points), inst.lodScales, inst.unitOrMS())
}

// asPointValues unwraps a slice of *PointEvent pointers into a slice of
// PointEvent values for BuildLODIndex (which takes values for clean
// concurrent-read semantics). Nil entries are dropped.
func asPointValues(points []*layout.PointEvent) (out []layout.PointEvent) {
	if len(points) == 0 {
		return
	}
	out = make([]layout.PointEvent, 0, len(points))
	for _, p := range points {
		if p == nil {
			continue
		}
		out = append(out, *p)
	}
	return
}

// SetRange forces a caller-driven viewport range. Pass an empty time pair to
// revert to auto-fit. The
// resulting pin is treated as caller-driven (not interactive) so it
// survives subsequent SetIntervals / SetPoints / SetAnnotations calls.
func (inst *Timeline) SetRange(t0, t1 time.Time) {
	if t0.IsZero() && t1.IsZero() {
		inst.explicitRange = false
		inst.interactivePin = false
		inst.home, inst.moved = false, false
		return
	}
	if !t1.After(t0) {
		panic(fmt.Sprintf("timeline: SetRange requires t1 after t0 (got %v, %v)", t0, t1))
	}
	inst.setHome(inst.timeToUnits(t0), inst.timeToUnits(t1))
}

// setHome shows a range the caller set and remembers it for ResetView.
func (inst *Timeline) setHome(from, to int64) {
	inst.explicitRange = true
	inst.interactivePin = false
	inst.viewMinMS, inst.viewMaxMS = from, to
	inst.home, inst.homeMinMS, inst.homeMaxMS = true, from, to
	inst.moved = false
}

// ResetView undoes the pans and zooms of the person at the timeline: the view
// goes back to the range the caller set last, or to the extent of the data. A
// double-click on a moved view does the same, unless Options.LockedView.
func (inst *Timeline) ResetView() {
	if inst.home {
		inst.setHome(inst.homeMinMS, inst.homeMaxMS)
		return
	}
	inst.explicitRange = false
	inst.interactivePin = false
	inst.moved = false
}

// ViewMoved reports whether a pan or a zoom took the view off the range
// [Timeline.ResetView] goes back to.
func (inst *Timeline) ViewMoved() (yes bool) { return inst.moved }

// SetRangeUnits is [Timeline.SetRange] in the axis's own values — counts of
// the unit on an offset axis, epoch milliseconds on the calendar. A host that
// owns the time axis (a waveform player, ADR-0208 SD8) calls it every frame.
func (inst *Timeline) SetRangeUnits(from, to int64) {
	if to <= from {
		panic(fmt.Sprintf("timeline: SetRangeUnits requires to after from (got %d, %d)", from, to))
	}
	inst.setHome(from, to)
}

// ViewRangeUnits is [Timeline.ViewRange] in the axis's own values.
func (inst *Timeline) ViewRangeUnits() (from, to int64, ok bool) {
	if inst.lastViewPxWidth == 0 {
		return
	}
	return inst.lastViewMinMS, inst.lastViewMaxMS, true
}

// CursorValue is [Timeline.CursorTime] in the axis's own values.
func (inst *Timeline) CursorValue() (v int64, ok bool) {
	if !inst.cursorTimeValid {
		return
	}
	return inst.cursorTimeMS, true
}

// Unit is the duration one axis value counts: the millisecond on the
// calendar, Options.OffsetUnit otherwise.
func (inst *Timeline) Unit() (unit time.Duration) { return inst.unitOrMS() }

// IsOffsetAxis reports whether the axis counts offsets rather than the calendar.
func (inst *Timeline) IsOffsetAxis() (yes bool) { return inst.offsetAxis }

// computeVerticalLayout is the single source of truth for the timeline's
// per-frame Y geometry + horizontal axis bounds. Called once at the top
// of renderBody and passed to every paint* / hitTest* method downstream.
// Depends on inst.laneAssn being populated and the caller-supplied
// labelW + effW + rolloverRows int. flagRows is the annotation stagger
// row count from computeFlagLayout; values < 1 clamp to 1 so the band
// never collapses/reappears while panning flags off-view (it exists
// whenever annotations are attached, growing only when visible flags
// actually stagger). The canvas height is content-driven
// (sum of annotation band + rug + lanes + axis + rollover rows); the
// widget no longer pads to fill any available vertical space the parent
// happens to offer, so a 200-px-of-content timeline placed inside a
// 600-px-tall panel occupies 200 px and lets siblings render directly
// below it instead of staring at empty canvas.
func (inst *Timeline) computeVerticalLayout(rolloverRows int, flagRows int32, labelW, effW float32) (vl verticalLayout) {
	vl.axisStartPx = labelW
	vl.axisEndPx = effW
	if inst.annotationReserved() {
		vl.topReserved = float32(max(flagRows, 1))*inst.visuals.AnnotationBandH + annotationGap
	}
	vl.rugTopY = vl.topReserved
	vl.laneBaseY = vl.topReserved
	if inst.rugReserved() {
		vl.laneBaseY = vl.topReserved + inst.visuals.RugStripH + inst.visuals.RugGap
	}
	laneCount := inst.laneAssn.LaneCount()
	if laneCount > 0 {
		vl.laneAreaH = float32(laneCount)*(inst.visuals.LaneHeight+inst.visuals.LaneGap) - inst.visuals.LaneGap
	} else {
		vl.laneAreaH = inst.visuals.LaneHeight
	}
	vl.axisBaselineY = vl.laneBaseY + vl.laneAreaH + 1
	vl.rolloverStartY = vl.axisBaselineY + inst.visuals.AxisHeight
	vl.totalH = vl.rolloverStartY + float32(rolloverRows)*inst.visuals.RolloverRowH
	return
}

// ViewRange returns the time span the most recent Render drew — a snapshot of
// last frame's viewport, after any pan or zoom the user applied to it. ok is
// false before the first Render.
//
// It exists for consumers that fetch view-dependent data: a band producer is
// handed the range per frame, but anything that has to *query* for it needs to
// know when the range moved, and cannot ask from inside the producer without
// blocking a frame on it.
//
// Validation: snapshot at boundary — the values describe the last completed
// Render, not a pan in progress.
func (inst *Timeline) ViewRange() (from, to time.Time, ok bool) {
	if inst.lastViewPxWidth == 0 {
		return
	}
	from = inst.unitsToTime(inst.lastViewMinMS)
	to = inst.unitsToTime(inst.lastViewMaxMS)
	ok = true
	return
}

// LaneCount returns the number of lanes assigned by the most recent Render
// — i.e. a snapshot of last frame's PackLanes output, not the count of the
// currently-attached IntervalEvents. Returns 0 before the first Render.
// After SetIntervals (or any data swap) the value remains the *previous*
// frame's count until the next Render reruns the packer.
func (inst *Timeline) LaneCount() (n int32) {
	n = inst.laneAssn.LaneCount()
	return
}

// Render paints the timeline and returns what the frame's input produced.
// Call once per frame inside an active egui surface (panel or window).
func (inst *Timeline) Render() (ev Events) {
	inst.events = Events{}
	inst.applyOpts()
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		inst.keyed(inst.renderBody)
	}
	return inst.events
}

func (inst *Timeline) renderBody() {
	stateMgr := c.CurrentApplicationState.StateManager
	canvasH := widgethandle.Make(inst.ids.PrepareStr(canvasIdKey).Derive())
	// Pointer from the per-canvas R24 row (canvas-relative, NaN when not
	// over us) and the click edge from the canvas's r7 response flags —
	// not the single-slot R14 register, which is last-canvas-wins and went
	// blind whenever another canvas-bearing widget rendered in the same
	// frame. Same one-frame lag either way.
	cp := canvasPointer{HoverX: float32(math.NaN()), HoverY: float32(math.NaN())}
	if cur, ok := stateMgr.GetCanvasCursor(canvasH); ok {
		cp.HoverX, cp.HoverY = cur.PosX, cur.PosY
	}
	resp := stateMgr.GetResponse(canvasH)
	cp.Clicked = resp.HasPrimaryClicked()
	// ADR-0140: read the wheel scoped to THIS canvas (only non-identity when the
	// pointer was over us last frame), not the global zoom register that any
	// hovered canvas would also see.
	wheel := stateMgr.GetCanvasWheel(canvasH)
	// Width auto-fit reads THIS instance's own pane probe. Nothing has been
	// placed in this Ui yet, so the rect is the whole pane; arming it here also
	// keeps it clear of the canvas allocated further down (a probe after that
	// would report the strip below it). Per-seq for the same reason the pointer
	// moved off R14 above — the single-slot CaptureAvailableSize register is
	// last-capture-wins, and it made this strip render at the width of whatever
	// panel captured after it (play's Detail pane, in the case that surfaced
	// it). One-frame lag either way.
	availW, _, availOk := c.CapturePaneSize(inst.probeSeq("timeline-pane"))

	effW := inst.effectiveContainerW(availW, availOk)
	// Lane packing and the label band are view-independent (they read only
	// inst.intervals), and pan needs labelW to know the true axis width, so
	// both run before the input block rather than after it.
	inst.laneAssn = layout.PackLanes(inst.intervals)
	inst.packTracks()
	labelW := inst.computeLabelW(effW)
	// Width auto-fit is a layout concern, not an interaction one, which is why
	// the probe above is unconditional: a non-interactive timeline — e.g. the
	// Detail pane's read-only strip — would otherwise be stuck at the fallback
	// width and overspill a narrow pane, clipping its right edge (the newest
	// event). Only the pan/zoom input handling here is gated on interactivity.
	if inst.interactionEnabled && !inst.lockedView {
		if inst.moved && resp.HasDoubleClicked() {
			// The second click of the pair takes the view back and selects
			// nothing.
			inst.ResetView()
			cp.Clicked = false
		}
		inst.applyZoomInput(wheel, labelW, effW)
		inst.applyPanInput(stateMgr, labelW, effW)
	}
	if inst.interactionEnabled {
		if resp.HasPrimaryClicked() {
			inst.focusKeys()
		}
		inst.handleKeys(stateMgr)
	}

	viewMinMS, viewMaxMS := inst.computeViewRange()

	tm := inst.computeTickMap(viewMinMS, viewMaxMS, float64(labelW), float64(effW))
	fl := inst.computeFlagLayout(tm, labelW, effW)
	inst.placeFlagLabels(&fl, labelW, effW)
	dateRow := inst.dateRow(tm)
	rows := 0
	if dateRow != nil {
		rows = 1
	}
	vl := inst.computeVerticalLayout(rows, fl.rowCount, labelW, effW)

	hovering := inst.interactionEnabled && cursorInsideCanvas(cp, effW, vl.totalH)
	onAxis := hovering && cp.HoverX >= vl.axisStartPx
	var h hit
	if hovering {
		h = inst.hitAt(tm, fl, vl, cp.HoverX, cp.HoverY)
		// Left of the axis only the lane names are a target.
		if cp.Clicked && (onAxis || h.kind == hitKindLane) {
			inst.dispatchClick(tm, fl, vl, cp.HoverX, cp.HoverY)
		}
	}

	inst.paintBackgroundBands(tm, vl, viewMinMS, viewMaxMS)
	if inst.rugReserved() {
		inst.paintRug(tm, vl, viewMinMS, viewMaxMS)
	}
	inst.paintLaneCursor(vl)
	inst.paintLanes(tm, vl, h)
	inst.paintLaneLabels(vl, h)
	var chip axisChip
	inst.cursorTimeValid = onAxis
	if onAxis {
		inst.cursorTimeMS = tm.MapXToMS(float64(cp.HoverX))
		chip = inst.cursorChip(vl, cp.HoverX, viewMinMS, viewMaxMS)
	}
	inst.paintAxis(tm, vl, chip)
	inst.paintDateRow(dateRow, vl, viewMinMS, viewMaxMS)
	inst.paintAnnotations(fl, vl, h)
	inst.paintNowLine(tm, vl, viewMinMS, viewMaxMS)
	// After the now line: when a replay is parked at the present the two
	// coincide, and the mark the user is steering is the one that must stay
	// legible.
	inst.paintPlayhead(tm, vl, viewMinMS, viewMaxMS)
	inst.paintEmptyNote(vl, viewMinMS, viewMaxMS)

	if onAxis {
		c.PaintLine(cp.HoverX, vl.topReserved, cp.HoverX, vl.axisBaselineY, inst.visuals.AxisColor, crosshairWidthPx).Send()
		inst.paintCursorChip(vl, chip)
	}
	if inst.interactionEnabled {
		inst.declareRegions(tm, fl, vl, h, hovering, cp.HoverX)
	}

	canvas := c.PaintCanvas(inst.ids.PrepareStr(canvasIdKey), effW, vl.totalH).
		Background(inst.visuals.BgColor)
	if inst.interactionEnabled {
		// Drag sense feeds applyPanInput next frame. It also makes egui
		// arbitrate click vs drag for us: a gesture that travels past the
		// drag threshold stops reporting clicked(), so a pan never lands a
		// selection on the bar it started over.
		//
		// CaptureZoom (ADR-0140) scopes the zoom gesture to this canvas — the
		// wheel is read back per canvas id via GetCanvasWheel. Plain scroll is
		// deliberately NOT captured, so it stays free to scroll an enclosing
		// pane while the pointer is over the strip.
		canvas = canvas.Sense(true, true, true).CaptureZoom()
	}
	canvas.Send()

	// The brush strip is its own canvas, emitted after the main one so it
	// lands below it in the enclosing Ui and drains its own paint ops. It
	// shares the frame's tick map, so its x↔time mapping cannot drift from the
	// axis above it (ADR-0043 §SD16). Without Options.Brush this returns before
	// touching anything.
	if inst.brushReserved() {
		c.AddSpace(inst.visuals.BrushGap)
		inst.renderBrushStrip(tm, vl, viewMinMS, viewMaxMS)
	}

	inst.lastViewMinMS = viewMinMS
	inst.lastViewMaxMS = viewMaxMS
	inst.lastViewPxWidth = int32(vl.axisEndPx - vl.axisStartPx)
}

// dispatchClick selects what a primary click landed on (see hitAt), clears the
// selection when that is what was selected already, and clears it too on a
// click that hit nothing. cp.Clicked is edge-triggered by egui (true only on
// the frame the release lands), so callers don't need to debounce.
func (inst *Timeline) dispatchClick(tm layout.TickMap, fl flagLayout, vl verticalLayout, cursorX, cursorY float32) {
	was, h := inst.selection, inst.hitAt(tm, fl, vl, cursorX, cursorY)
	inst.selection = SelectionInfo{}
	switch h.kind {
	case hitKindAnnotation:
		if was.Kind != SelectionAnnotation || was.Annotation != h.annotation {
			inst.selection = SelectionInfo{Kind: SelectionAnnotation, Annotation: h.annotation}
		}
	case hitKindInterval:
		if was.Kind != SelectionInterval || was.Interval != h.interval {
			inst.selection = SelectionInfo{Kind: SelectionInterval, Interval: h.interval}
		}
	case hitKindBucket:
		if was.Kind != SelectionBucket || was.Bucket == nil || was.Bucket.StartMS != h.bucket.StartMS {
			bucket := h.bucket
			inst.selection = SelectionInfo{Kind: SelectionBucket, Bucket: &bucket}
		}
	case hitKindLane:
		if was.Kind != SelectionLane || !inst.sameLane(inst.selLane, h.lane) {
			inst.selection = SelectionInfo{Kind: SelectionLane}
			inst.selLane = laneRef{hint: inst.laneAssn.Lanes[h.lane].Hint, index: h.lane}
		}
	}
	inst.fireSelectionListener()
}

// hitTestLane returns the index of the lane row containing cursorY, or
// ok=false when the cursor is outside the lane area (annotation band, rug
// strip, axis, rollover rows) or no lanes are packed.
//
// Each lane owns its full row pitch — bar height plus the LaneGap below it
// — so the gutters between rows belong to the lane above rather than
// forming dead strips that would read as "click missed" and clear the
// selection. The area as a whole is still bounded by laneAreaH, which
// excludes the trailing gap after the last lane, so the row band ends where
// the lanes do.
//
// X is not consulted: the lane is a row, selectable anywhere along it and at
// its name.
func (inst *Timeline) hitTestLane(vl verticalLayout, cursorY float32) (idx int32, ok bool) {
	n := inst.laneAssn.LaneCount()
	if n == 0 {
		return
	}
	pitch := inst.visuals.LaneHeight + inst.visuals.LaneGap
	if pitch <= 0 {
		return
	}
	if cursorY < vl.laneBaseY || cursorY >= vl.laneBaseY+vl.laneAreaH {
		return
	}
	idx = int32((cursorY - vl.laneBaseY) / pitch)
	if idx < 0 || idx >= n {
		idx = 0
		return
	}
	ok = true
	return
}

// fireSelectionListener records a user-driven selection change in this
// frame's Events, with the same value Selection would return — not the raw
// selection field — so a SelectionLane arrives with its Lane snapshot
// already materialised.
func (inst *Timeline) fireSelectionListener() {
	inst.events.Selection = inst.Selection()
	inst.events.SelectionChanged = true
}

// hitTestBackgroundBand returns the first band (in producer-yield order)
// whose half-open [FromMS, ToMS) range contains the cursor's time, plus
// ok=true. Bands span the full data height so no Y check is needed.
// Used as the lowest-priority tooltip tier: annotation > interval > rug
// bucket > band — bands are a "context" tooltip, not an event one.
func (inst *Timeline) hitTestBackgroundBand(tm layout.TickMap, cursorX float32) (band layout.BackgroundBand, ok bool) {
	if inst.backgroundBands == nil {
		return
	}
	hoverMS := tm.MapXToMS(float64(cursorX))
	viewMinMS, viewMaxMS := tm.ViewBounds()
	for b := range inst.backgroundBands(viewMinMS, viewMaxMS) {
		if hoverMS >= b.FromMS && hoverMS < b.ToMS {
			band = b
			ok = true
			return
		}
	}
	return
}

// hitTestRugBucket returns the visible LOD bucket whose half-open
// time range contains the cursor's x coordinate (mapped to epoch-ms
// via the tick map), plus the picked scale-ms. Shared by the hover
// tooltip and the click dispatcher so both agree on what the rug strip
// exposes. Single-map-lookup via LODIndex.BucketAt — no per-call
// allocation of the visible-buckets slice.
func (inst *Timeline) hitTestRugBucket(tm layout.TickMap, cursorX float32) (bucket layout.Bucket, scaleMS int64, ok bool) {
	if inst.lodIndex == nil {
		return
	}
	axisWidth := tm.AxisEndPx - tm.AxisStartPx
	if axisWidth <= 0 {
		return
	}
	pxWidth := int32(axisWidth)
	hoverMS := tm.MapXToMS(float64(cursorX))
	viewMinMS, viewMaxMS := tm.ViewBounds()
	bucket, scaleMS, ok = inst.lodIndex.BucketAt(hoverMS, viewMinMS, viewMaxMS, pxWidth)
	return
}

// computeLabelW returns the pixel width to reserve on the left edge for
// lane labels — sized to the longest non-empty LaneHint. Returns 0 when
// no lane has a hint, so the time axis still extends edge-to-edge in the
// hintless case.
//
// A name wider than the band is cut there; its lane's hit region has it whole.
func (inst *Timeline) computeLabelW(effW float32) (w float32) {
	// The hints are measured in the face and size paintLaneLabels draws
	// them in (package textmetrics).
	var widest float32
	for _, lane := range inst.laneAssn.Lanes {
		if lane.Hint == "" {
			continue
		}
		widest = max(widest, textmetrics.Width(lane.Hint, textmetrics.Proportional(tickLabelFontSize)))
	}
	if widest == 0 {
		return
	}
	w = widest + 2*labelPaddingX
	w = min(w, labelBandMaxW, effW*labelBandMaxShare)
	return
}

// paintLaneLabels renders each lane's LaneHint in the left-edge band, cut to
// it. Lanes without a hint contribute no text; the band itself is not painted
// (transparent over canvas background). The name of the lane under the pointer
// and of the selected one take the stronger ink.
func (inst *Timeline) paintLaneLabels(vl verticalLayout, h hit) {
	if vl.axisStartPx <= 0 {
		return
	}
	strong := int32(-1)
	if inst.selection.Kind == SelectionLane {
		if idx, ok := inst.resolveLane(inst.selLane); ok {
			strong = idx
		}
	}
	font := textmetrics.Proportional(tickLabelFontSize)
	room := vl.axisStartPx - 2*labelPaddingX
	for laneIdx, lane := range inst.laneAssn.Lanes {
		if lane.Hint == "" {
			continue
		}
		col := inst.visuals.TickLabelColor
		if int32(laneIdx) == strong || h.kind == hitKindLane && int32(laneIdx) == h.lane {
			col = inst.visuals.RolloverColor
		}
		y := vl.laneBaseY + float32(laneIdx)*(inst.visuals.LaneHeight+inst.visuals.LaneGap) + inst.visuals.LaneHeight/2
		c.PaintText(labelPaddingX, y, anchorLeft, anchorCenter, fitText(lane.Hint, room, font), tickLabelFontSize, col).Send()
	}
}

// fitText cuts a text to its room.
func fitText(text string, room float32, font textmetrics.Font) (s string) {
	if textmetrics.Width(text, font) <= room+0.5 {
		return text
	}
	return textmetrics.Elide(text, room, font)
}

// effectiveContainerW returns the parent's available width as this instance's
// own pane probe reported it last frame. Falls back to containerW when no
// capture has landed yet (first frame after construction, or the probe ran
// outside a Ui). Options.ContainerWidth sets the fallback, not a pin — auto-fit
// always wins when a valid probe is available.
func (inst *Timeline) effectiveContainerW(availW float32, ok bool) (w float32) {
	w = inst.containerW
	if ok && !math.IsNaN(float64(availW)) && availW > 0 {
		w = availW
	}
	return
}

// applyZoomInput mutates the viewport from egui's combined zoom gesture
// detection (Ctrl+scroll, touchpad pinch, +/- keyboard). Zoom is anchored
// at the cursor X so the time under the cursor stays fixed across the
// gesture. zoom.Zoom is a multiplicative factor: 1.0 = no change,
// >1.0 = zoom in (smaller span), <1.0 = zoom out (larger span).
// applyZoomInput zooms the viewport about the cursor from THIS canvas's wheel
// capture (ADR-0140). Both the zoom factor and the anchor (wheel.HoverX, the
// pointer relative to the canvas) come from the per-canvas R23 register, so the
// gesture is owned by whichever canvas the pointer was actually over — a scroll
// over a neighbouring etable or a sibling canvas no longer zooms this strip, and
// the anchor no longer depends on the single-slot global canvas pointer.
//
// The anchor fraction is taken over the time axis, [labelW, effW], the same
// span panBy and ComputeTickMap use; measuring it over the whole canvas would
// drift the instant under the cursor whenever the lane-label band is present.
func (inst *Timeline) applyZoomInput(wheel c.CanvasWheelValue, labelW, effW float32) {
	if wheel.Zoom == 1.0 || wheel.Zoom <= 0 {
		return
	}
	axisW := effW - labelW
	if math.IsNaN(float64(wheel.HoverX)) || axisW <= 0 {
		return
	}
	if !inst.pinToCurrentView() {
		return
	}
	spanMS := inst.viewMaxMS - inst.viewMinMS
	if spanMS <= 0 {
		return
	}
	anchorFrac := clamp01((wheel.HoverX - labelW) / axisW)
	anchorMS := inst.viewMinMS + int64(float64(anchorFrac)*float64(spanMS))
	// zoom > 1 → smaller span; zoom < 1 → larger span. Invert + clamp.
	mul := clamp01ToRange(1.0/wheel.Zoom, minZoomMul, maxZoomMul)
	// The product is formed in float64 and bounded before the int64
	// conversion: past 2^63 the conversion yields MinInt64, which max(…, 1)
	// would turn into a 1-unit view.
	newSpan := int64(max(min(float64(spanMS)*float64(mul), inst.maxViewSpanUnits()), 1))
	inst.viewMinMS = anchorMS - int64(float64(anchorFrac)*float64(newSpan))
	inst.viewMaxMS = inst.viewMinMS + newSpan
	inst.moved = true
}

// maxViewSpanUnits bounds how far zoom-out can widen the view: maxViewSpanSeconds in
// axis units, and never past maxViewSpanUnitsCap so viewMin±span stays clear
// of int64 overflow on a fine offset-axis unit.
func (inst *Timeline) maxViewSpanUnits() (units float64) {
	units = maxViewSpanSeconds * float64(time.Second) / float64(inst.unitOrMS())
	return min(units, maxViewSpanUnitsCap)
}

// applyPanInput mutates the viewport from a pointer drag over the canvas:
// grab-and-drag semantics, so whatever moment sits under the pointer stays
// under it and the data appears to follow the cursor.
//
// Three deliberate choices, mirroring widgets/layeredgraph/view — the other
// PaintCanvas widget with user pan:
//
//   - The gate is HasIsPointerButtonDown on THIS canvas's response, not the
//     global canvas-pointer register. It stays true once the cursor leaves the
//     rect, so a pan doesn't stall at the edge, and it can't be clobbered by
//     another canvas drained later in the same frame.
//   - The delta comes from the GLOBAL pointer (GetPointer / egui's
//     latest_pos), because the per-canvas hover x goes NaN the moment the
//     cursor leaves the canvas — exactly when a pan is most likely mid-flight.
//   - The press frame only seeds the anchor; panning starts on the next frame
//     with motion. That keeps a click (press + release in place) a pure
//     selection.
//
// Horizontal only: the widget's height is content-driven (every lane always
// renders), so there is no vertical viewport to move.
func (inst *Timeline) applyPanInput(stateMgr *c.StateManager, labelW, effW float32) {
	resp := stateMgr.GetResponse(widgethandle.Make(inst.ids.PrepareStr(canvasIdKey).Derive()))
	gp := stateMgr.GetPointer()
	if !resp.HasIsPointerButtonDown() || !gp.Valid {
		inst.dragging = false
		return
	}
	if inst.dragging {
		inst.panBy(gp.X-inst.lastPtrX, labelW, effW)
	}
	inst.dragging = true
	inst.lastPtrX = gp.X
}

// panBy shifts the viewport by dx screen pixels of pointer travel, converting
// through the same px↔ms scale ComputeTickMap uses — the axis spans
// [labelW, effW], so the lane-label band must come off the width or the pan
// would drift against the ticks it moves. Positive dx (dragging right) walks
// the view backwards in time, so content tracks the cursor.
//
// Unbounded by intent: the viewport is free to leave the data extent entirely,
// matching the pan in widgets/layeredgraph/view. A double-click brings it back
// (see ResetView).
func (inst *Timeline) panBy(dx, labelW, effW float32) {
	if dx == 0 {
		return
	}
	axisW := effW - labelW
	if axisW <= 0 {
		return
	}
	if !inst.pinToCurrentView() {
		return
	}
	spanMS := inst.viewMaxMS - inst.viewMinMS
	if spanMS <= 0 {
		return
	}
	deltaMS := int64(-float64(dx) * float64(spanMS) / float64(axisW))
	inst.viewMinMS += deltaMS
	inst.viewMaxMS += deltaMS
	inst.moved = true
}

// pinToCurrentView materializes the auto-fit viewport into explicit
// viewMinMS/MaxMS on the first user interaction so subsequent pans/zooms
// build on the same baseline the user saw, not on a moving auto-fit
// target that data updates would shift underneath them. The interactivePin
// flag distinguishes user-driven pins from caller-driven SetRange
// pins so SetIntervals/Points/Annotations can revert to auto-fit on data
// swap (user pan over stale data would silently hide events otherwise).
//
// Returns false when there is no pin-able state (auto-fit range is
// degenerate — empty data or single-instant collapse) without mutating
// anything. Callers should bail rather than operate on a half-pinned
// state.
func (inst *Timeline) pinToCurrentView() (ok bool) {
	if inst.explicitRange {
		ok = true
		return
	}
	v0, v1 := inst.computeViewRange()
	if v1 <= v0 {
		return
	}
	inst.viewMinMS = v0
	inst.viewMaxMS = v1
	inst.explicitRange = true
	inst.interactivePin = true
	ok = true
	return
}

// dropInteractivePin reverts to auto-fit if the current pin came from
// user interaction (pan/zoom). Caller-driven pins (SetRange)
// are preserved on the assumption the caller meant the absolute window.
// Called from SetIntervals / SetPoints / SetAnnotations.
func (inst *Timeline) dropInteractivePin() {
	if inst.interactivePin {
		inst.explicitRange = false
		inst.interactivePin = false
		inst.moved = false
	}
}

// canvasPointer is this widget's view of its own canvas pointer for the
// frame: the position from the per-canvas r24 row and the click edge from
// the canvas's r7 response. It used to be c.CanvasPointerValue, the payload
// of the single-slot r14 register — the widget stopped READING that register
// when r24 landed, and r14 itself is now retired, so the carrier is local.
type canvasPointer struct {
	HoverX  float32
	HoverY  float32
	Clicked bool
}

// cursorInsideCanvas reports whether the cached pointer position lies
// within the current canvas bounds. NaN coordinates (canvas not hovered
// last frame) read as outside.
func cursorInsideCanvas(cp canvasPointer, effW, totalH float32) (yes bool) {
	if math.IsNaN(float64(cp.HoverX)) || math.IsNaN(float64(cp.HoverY)) {
		return
	}
	yes = cp.HoverX >= 0 && cp.HoverX <= effW && cp.HoverY >= 0 && cp.HoverY <= totalH
	return
}

func clamp01ToRange(v, lo, hi float32) (out float32) {
	switch {
	case v < lo:
		out = lo
	case v > hi:
		out = hi
	default:
		out = v
	}
	return
}

// paintLaneCursor draws the horizontal lane cursor: a hairline down the
// vertical center of the click-selected lane, spanning the full time axis.
// It is the horizontal twin of the vertical hover crosshair — same weight,
// same faint border token — so the pair reads as one locator idiom rather
// than as new chrome.
//
// Painted BEFORE paintLanes, which is what keeps it unobtrusive on a dense
// canvas: every bar in the lane occludes the segment behind it, so the rule
// survives only in the gaps and never strikes through an event glyph. On a
// lane of degenerate 1-px marks — a per-actor event stream rather than a
// span chart — that reads as a guide threading the marks together and out
// to the lane's label; on a lane packed with wide bars it recedes to almost
// nothing, which is the correct emphasis for a row the user can already see.
func (inst *Timeline) paintLaneCursor(vl verticalLayout) {
	if inst.selection.Kind != SelectionLane {
		return
	}
	idx, ok := inst.resolveLane(inst.selLane)
	if !ok {
		return
	}
	y := vl.laneBaseY + float32(idx)*(inst.visuals.LaneHeight+inst.visuals.LaneGap) + inst.visuals.LaneHeight/2
	c.PaintLine(vl.axisStartPx, y, vl.axisEndPx, y, inst.visuals.LaneCursorColor, laneCursorWidthPx).Send()
}

// barExtent is the horizontal extent an interval's bar is drawn at: clipped
// to the axis and at least BarMinPx wide. ok is false when none of it is on
// the axis. paintLanes and hitTestInterval both take it from here, so a bar
// can be hit where it is seen.
func (inst *Timeline) barExtent(tm layout.TickMap, vl verticalLayout, ev *layout.IntervalEvent) (x0, x1 float32, ok bool) {
	x0, x1, ok = vl.clipToAxis(float32(tm.MapMSToX(ev.FromMS)), float32(tm.MapMSToX(ev.ToMS)))
	if ok && x1-x0 < inst.visuals.BarMinPx {
		x1 = min(x0+inst.visuals.BarMinPx, vl.axisEndPx)
	}
	return
}

// paintLanes draws the bars, then the outlines of the pointed-at and the
// selected one, so no neighbour covers them.
func (inst *Timeline) paintLanes(tm layout.TickMap, vl verticalLayout, h hit) {
	type outline struct{ x0, y0, x1, y1 float32 }
	var hovered, selected outline
	for laneIdx, lane := range inst.laneAssn.Lanes {
		for i, ev := range lane.Items {
			x0, x1, ok := inst.barExtent(tm, vl, ev)
			if !ok {
				continue
			}
			y0, y1 := inst.barY(vl, laneIdx, i)
			c.PaintRectFilled(x0, y0, x1, y1, inst.visuals.CornerRadius, inst.intervalFill(ev)).Send()
			switch {
			case inst.selection.Kind == SelectionInterval && inst.selection.Interval == ev:
				selected = outline{x0, y0, x1, y1}
			case h.kind == hitKindInterval && h.interval == ev:
				hovered = outline{x0, y0, x1, y1}
			}
		}
	}
	if o := hovered; o != (outline{}) {
		c.PaintRectStroke(o.x0, o.y0, o.x1, o.y1, inst.visuals.CornerRadius, inst.visuals.SelectionStrokeColor, hoverStrokeWidthPx).Send()
	}
	if o := selected; o != (outline{}) {
		c.PaintRectStroke(o.x0, o.y0, o.x1, o.y1, inst.visuals.CornerRadius, inst.visuals.SelectionStrokeColor, selectionStrokeWidthPx).Send()
	}
}

// intervalFill is one interval bar's colour: the categorical palette when
// there is one, faded by intensity if asked; otherwise the intensity colormap
// or the flat colour.
func (inst *Timeline) intervalFill(ev *layout.IntervalEvent) (fill color.Color) {
	if n := len(inst.intervalColors); n > 0 {
		fill = inst.intervalColors[((int(ev.KindID)%n)+n)%n] // categorical, negative-KindID-safe
		if inst.fadeIntervalColors && inst.intensityEncoded {
			fill = fadeAlpha(fill, ev.Intensity)
		}
		return
	}
	fill = inst.visuals.IntervalColor
	if inst.intensityEncoded {
		rgba := styletokens.Sequential(inst.visuals.IntensityColormap, clamp01(ev.Intensity))
		fill = color.Hex(rgba.AsHex())
	}
	return
}

// fadeAlpha scales col's alpha by f, in [0,1]. A retained colour adopted
// without its literal has no alpha to scale and is returned as it is.
func fadeAlpha(col color.Color, f float32) (out color.Color) {
	rgba := col.Literal()
	if rgba == 0 {
		return col
	}
	a := uint32(float32(rgba&0xff)*clamp01(f) + 0.5)
	return color.Hex(rgba&0xffffff00 | a)
}

// paintAxis draws the bottom tick axis (baseline + tick marks + labels) through
// the shared axisruler renderer, the same renderer the spectrumdisplay gutters
// use. The geometry is unchanged from the hand-rolled version: baseline across
// [axisStartPx, axisEndPx]; tick marks of tickMarkHeight; labels at
// tickLabelOffsetY (= tickMarkHeight + LabelGap), centered but for one that
// would run past an end of the axis, where the canvas cuts it: that one turns
// inward. The date row is a separate, time-specific concern (paintDateRow).
func (inst *Timeline) paintAxis(tm layout.TickMap, vl verticalLayout, chip axisChip) {
	centred, edge := splitTicks(tm, vl, chip)
	style := axisruler.Style{
		AxisColor:   inst.visuals.AxisColor,
		TickColor:   inst.visuals.TickMarkColor,
		LabelColor:  inst.visuals.TickLabelColor,
		FontSize:    tickLabelFontSize,
		TickLen:     tickMarkHeight,
		LabelGap:    tickLabelOffsetY - tickMarkHeight,
		StrokeWidth: 1.0,
		Baseline:    true,
	}
	axisruler.Paint(axisruler.SideBottom, vl.axisBaselineY, vl.axisStartPx, vl.axisEndPx, centred, style)
	if len(edge) > 0 {
		style.Baseline = false
		style.EdgeAnchor = true
		for _, tick := range edge {
			style.EdgePad = max(style.EdgePad, textmetrics.Width(tick.Label, textmetrics.Proportional(tickLabelFontSize)))
		}
		axisruler.Paint(axisruler.SideBottom, vl.axisBaselineY, vl.axisStartPx, vl.axisEndPx, edge, style)
	}
}

// splitTicks parts the ticks whose centred label the canvas holds from those
// it would cut at an end. Left of the axis the label band is room, too. The
// label under the pointer's instant is left out.
func splitTicks(tm layout.TickMap, vl verticalLayout, chip axisChip) (centred, edge []axisruler.Tick) {
	centred = make([]axisruler.Tick, 0, len(tm.Ticks))
	for _, t := range tm.Ticks {
		tick := axisruler.Tick{Pos: float32(t.X), Label: t.Label}
		half := textmetrics.Width(t.Label, textmetrics.Proportional(tickLabelFontSize)) / 2
		if chip.text != "" && max(chip.x-tick.Pos, tick.Pos-chip.x) < chip.half+2*half {
			tick.Label = "" // the instant under the pointer stands there
		}
		if tick.Label != "" && (tick.Pos < half || tick.Pos+half > vl.axisEndPx) {
			edge = append(edge, tick)
		} else {
			centred = append(centred, tick)
		}
	}
	return
}

// dateRow picks the row of dates drawn under the ticks, or nil for none. Every
// row of the tick map says its period in full, so one is enough: the finest
// with a label that fits its run, or else the coarsest.
func (inst *Timeline) dateRow(tm layout.TickMap) (row *layout.RolloverRowAtX) {
	if inst.visuals.RolloverRowH <= 0 || len(tm.RolloverRows) == 0 {
		return
	}
	for i := len(tm.RolloverRows) - 1; i > 0; i-- {
		for _, run := range tm.RolloverRows[i].Runs {
			if dateLabelFits(run) {
				return &tm.RolloverRows[i]
			}
		}
	}
	return &tm.RolloverRows[0]
}

func dateLabelFits(run layout.RolloverRunAtX) (yes bool) {
	return textmetrics.Width(run.Label, textmetrics.Proportional(rolloverLabelFontSize))+4 <= float32(run.EndX-run.StartX)
}

// paintDateRow draws the dates under the ticks, a rule where one period ends
// and the next begins, and once the zone the axis is read in.
func (inst *Timeline) paintDateRow(row *layout.RolloverRowAtX, vl verticalLayout, viewMinMS, viewMaxMS int64) {
	if row == nil {
		return
	}
	font := textmetrics.Proportional(rolloverLabelFontSize)
	var lastX float32
	for i, run := range row.Runs {
		if i > 0 {
			x := float32(run.StartX)
			c.PaintLine(x, vl.rolloverStartY, x, vl.rolloverStartY+inst.visuals.RolloverRowH, inst.visuals.AxisColor, 1).Send()
		}
		if len(row.Runs) > 1 && !dateLabelFits(run) {
			continue
		}
		cx := float32(run.StartX + (run.EndX-run.StartX)/2)
		c.PaintText(cx, vl.rolloverStartY, anchorCenter, anchorTop, run.Label, rolloverLabelFontSize, inst.visuals.RolloverColor).Send()
		lastX = cx + textmetrics.Width(run.Label, font)/2
	}
	zone := inst.localTime(viewMinMS).Format("MST")
	if to := inst.localTime(viewMaxMS).Format("MST"); to != zone {
		zone += "/" + to
	}
	w := textmetrics.Width(zone, font)
	switch {
	case w+2*labelPaddingX <= vl.axisStartPx:
		c.PaintText(labelPaddingX, vl.rolloverStartY, anchorLeft, anchorTop, zone, rolloverLabelFontSize, inst.visuals.TickLabelColor).Send()
	case lastX+2*labelPaddingX+w <= vl.axisEndPx:
		c.PaintText(vl.axisEndPx-labelPaddingX/2-w, vl.rolloverStartY, anchorLeft, anchorTop, zone, rolloverLabelFontSize, inst.visuals.TickLabelColor).Send()
	}
}

// axisChip is the instant under the pointer as written on the axis: its text,
// its centre and half its width. The zero value is none.
type axisChip struct {
	text    string
	x, half float32
}

// cursorChip words the instant under the pointer and places it on the axis.
func (inst *Timeline) cursorChip(vl verticalLayout, x float32, viewMinMS, viewMaxMS int64) (chip axisChip) {
	axisPx := vl.axisEndPx - vl.axisStartPx
	text := inst.readAxis(inst.cursorTimeMS, inst.viewSpan(viewMinMS, viewMaxMS), axisPx)
	half := textmetrics.Width(text, textmetrics.Proportional(tickLabelFontSize))/2 + 4
	if axisPx < 2*half {
		return
	}
	return axisChip{text: text, half: half, x: min(max(x, vl.axisStartPx+half), vl.axisEndPx-half)}
}

func (inst *Timeline) paintCursorChip(vl verticalLayout, chip axisChip) {
	if chip.text == "" {
		return
	}
	y := vl.axisBaselineY + tickLabelOffsetY
	c.PaintRectFilled(chip.x-chip.half, y-1, chip.x+chip.half, y+tickLabelFontSize+3, 0, inst.visuals.TooltipBgColor).Send()
	c.PaintText(chip.x, y, anchorCenter, anchorTop, chip.text, tickLabelFontSize, inst.visuals.TooltipFgColor).Send()
}

// paintEmptyNote says so where the view holds no event, and how to get back
// where the person moved it there.
func (inst *Timeline) paintEmptyNote(vl verticalLayout, viewMinMS, viewMaxMS int64) {
	text := inst.emptyNote(viewMinMS, viewMaxMS)
	half := textmetrics.Width(text, textmetrics.Proportional(tickLabelFontSize))/2 + labelPaddingX
	if text == "" || vl.laneAreaH < tickLabelFontSize+3 || 2*half > vl.axisEndPx-vl.axisStartPx {
		return
	}
	x, y := (vl.axisStartPx+vl.axisEndPx)/2, vl.laneBaseY+vl.laneAreaH/2
	// On its own ground: the lane cursor may run behind it.
	c.PaintRectFilled(x-half, y-tickLabelFontSize/2-2, x+half, y+tickLabelFontSize/2+2, 0, inst.visuals.BgColor).Send()
	c.PaintText(x, y, anchorCenter, anchorCenter, text, tickLabelFontSize, inst.visuals.TickLabelColor).Send()
}

func (inst *Timeline) emptyNote(viewMinMS, viewMaxMS int64) (text string) {
	if len(inst.intervals) == 0 && len(inst.points) == 0 && len(inst.annotations) == 0 {
		if inst.backgroundBands != nil {
			for range inst.backgroundBands(viewMinMS, viewMaxMS) {
				return // the bands are what it shows
			}
		}
		return "No events"
	}
	for _, ev := range inst.intervals {
		if ev != nil && ev.ToMS >= viewMinMS && ev.FromMS <= viewMaxMS {
			return
		}
	}
	for _, a := range inst.annotations {
		if a != nil && a.TMS >= viewMinMS && a.TMS <= viewMaxMS {
			return
		}
	}
	for _, p := range inst.points {
		if p != nil && p.TMS >= viewMinMS && p.TMS <= viewMaxMS {
			return
		}
	}
	text = "No events in this range"
	if inst.moved && inst.interactionEnabled && !inst.lockedView {
		text += " — double-click to go back"
	}
	return
}

// paintBackgroundBands iterates the registered BackgroundBandProducer
// (if any) over the current view range and paints each yielded band as
// a filled rect spanning from vl.topReserved to vl.axisBaselineY. Off-
// axis bands are clipped silently via vl.clipToAxis. Drawn FIRST so
// every other glyph layers on top; producers are expected to choose
// low-alpha colours so the foreground stays legible.
func (inst *Timeline) paintBackgroundBands(tm layout.TickMap, vl verticalLayout, viewMinMS, viewMaxMS int64) {
	if inst.backgroundBands == nil {
		return
	}
	for band := range inst.backgroundBands(viewMinMS, viewMaxMS) {
		x0, x1, ok := vl.clipToAxis(float32(tm.MapMSToX(band.FromMS)), float32(tm.MapMSToX(band.ToMS)))
		if !ok {
			continue
		}
		c.PaintRectFilled(x0, vl.topReserved, x1, vl.axisBaselineY, 0, color.Hex(band.Color)).Send()
	}
}

// paintNowLine paints a vertical line at the current wall-clock moment
// when Options.NowLine is set AND time.Now() falls inside the view.
// Skipped silently for historical / future-only views — no "off-screen
// now" indicator is rendered, by design (Grafana convention).
func (inst *Timeline) paintNowLine(tm layout.TickMap, vl verticalLayout, viewMinMS, viewMaxMS int64) {
	if !inst.nowLineEnabled || inst.offsetAxis {
		return
	}
	nowMS := time.Now().UnixMilli()
	if nowMS < viewMinMS || nowMS > viewMaxMS {
		return
	}
	x := float32(tm.MapMSToX(nowMS))
	if x < vl.axisStartPx || x > vl.axisEndPx {
		return
	}
	c.PaintLine(x, vl.topReserved, x, vl.axisBaselineY, inst.visuals.NowLineColor, nowLineWidthPx).Send()
}

// paintPlayhead renders the caller-set instant marker: a rule down the data
// area with a downward caret at its head.
//
// The caret is what separates it from every other vertical line on the canvas
// — the now line, the hover crosshair, an annotation's dash. A rule alone
// would be a fourth one to tell apart by colour, and colour is already
// carrying the availability bands and the rug underneath it.
func (inst *Timeline) paintPlayhead(tm layout.TickMap, vl verticalLayout, viewMinMS, viewMaxMS int64) {
	if !inst.playheadHas {
		return
	}
	if inst.playheadMS < viewMinMS || inst.playheadMS > viewMaxMS {
		return
	}
	x := float32(tm.MapMSToX(inst.playheadMS))
	if x < vl.axisStartPx || x > vl.axisEndPx {
		return
	}
	col := inst.visuals.PlayheadColor
	c.PaintLine(x, vl.topReserved, x, vl.axisBaselineY, col, playheadWidthPx).Send()
	// The caret is clipped to the axis rather than centred blindly: at either
	// end of the view half of it would otherwise be drawn over the lane labels
	// or past the canvas edge, which reads as a different glyph.
	half := playheadCaretW / 2
	x0, x1, ok := vl.clipToAxis(x-half, x+half)
	if !ok {
		return
	}
	y := vl.topReserved
	c.PaintPolygonFilled(
		[]float32{x0, x1, x},
		[]float32{y, y, y + playheadCaretH},
		col).Send()
}

// paintAnnotations renders the Grafana-style annotation markers: one
// dashed vertical line per on-screen annotation spanning from below its
// flag to vl.axisBaselineY, plus a numbered flag rect tinted by the
// annotation's PaletteIdx. Flags whose x-extents collide occupy distinct
// stagger rows (fl.rows) instead of painting over each other — up to
// annotationMaxFlagRows, past which the fallback row may overlap again
// (see layout.PackFlagRows). Two passes — every dash, then every flag —
// because an upper-row flag's dash crosses the lower rows' slab space on
// its way down and must not strike through a flag there. The selection
// stroke wraps the flag when the annotation is currently selected. Drawn
// after lanes + axis so flags and dashes layer over the data, matching
// Grafana convention.
func (inst *Timeline) paintAnnotations(fl flagLayout, vl verticalLayout, h hit) {
	for i, a := range fl.anns {
		x := fl.xs[i]
		rgba := styletokens.QualitativeCycle(int(a.PaletteIdx))
		// The flag sits annotationSelectionInsetPx below its slab top (so
		// the selection back-fill can paint a visible top margin — at row 0
		// without clipping against the canvas at y=0) and the dash starts
		// annotationFlagPaddingY below the flag for the same clearance.
		_, flagY1 := inst.flagRowY(fl.rows[i])
		c.PaintDashedLine(x, flagY1+annotationFlagPaddingY, x, vl.axisBaselineY,
			annotationDashLen, annotationGapLen, color.Hex(rgba.AsHex()), annotationStrokeW).Send()
	}
	for i, a := range fl.anns {
		x := fl.flagXs[i]
		rgba := styletokens.QualitativeCycle(int(a.PaletteIdx))
		col := color.Hex(rgba.AsHex())
		flagY0, flagY1 := inst.flagRowY(fl.rows[i])
		flagX0 := x - inst.visuals.AnnotationFlagW/2
		flagX1 := x + inst.visuals.AnnotationFlagW/2
		var margin float32
		switch {
		case inst.selection.Kind == SelectionAnnotation && inst.selection.Annotation == a:
			margin = annotationSelectionInsetPx
		case h.kind == hitKindAnnotation && h.annotation == a:
			margin = hoverStrokeWidthPx
		}
		if margin > 0 {
			// Selection "stroke" via a back-fill rect underneath the flag.
			// PaintRectStroke would paint with StrokeKind::Outside which
			// clips against the canvas top edge. Two-fill emulation: paint
			// a slightly larger rect in the stroke colour first, then the
			// flag fill on top — the visible margin reads as the outline.
			c.PaintRectFilled(flagX0-margin, flagY0-margin, flagX1+margin, flagY1+margin,
				annotationFlagCornerR, inst.visuals.SelectionStrokeColor).Send()
		}
		c.PaintRectFilled(flagX0, flagY0, flagX1, flagY1, annotationFlagCornerR, col).Send()
		ink := inst.visuals.AnnotationFgColor
		if ink == (color.Color{}) {
			ink = inkOn(rgba)
		}
		c.PaintText(x, (flagY0+flagY1)/2, anchorCenter, anchorCenter,
			strconv.Itoa(int(a.Number)), annotationFlagFontSize, ink).Send()
		if i < len(fl.labels) && fl.labels[i].text != "" {
			c.PaintText(fl.labels[i].x, (flagY0+flagY1)/2, anchorLeft, anchorCenter,
				fl.labels[i].text, tickLabelFontSize, inst.visuals.TickLabelColor).Send()
		}
	}
}

// thinBarHitPx is how near a bar the pointer still takes it when it is on none:
// an event of no length is drawn one point wide.
const thinBarHitPx float32 = 3

// hitTestInterval returns the bar under (cursorX, cursorY) or, where there is
// none, the nearest of the row within thinBarHitPx, and the owning lane's
// Hint; nil + "" is a miss.
func (inst *Timeline) hitTestInterval(tm layout.TickMap, vl verticalLayout, cursorX, cursorY float32) (ev *layout.IntervalEvent, hint string) {
	if cursorX < vl.axisStartPx || cursorX > vl.axisEndPx {
		return
	}
	nearest := thinBarHitPx
	for laneIdx, lane := range inst.laneAssn.Lanes {
		y0 := vl.laneBaseY + float32(laneIdx)*(inst.visuals.LaneHeight+inst.visuals.LaneGap)
		if cursorY < y0 || cursorY > y0+inst.visuals.LaneHeight {
			continue
		}
		for i, item := range lane.Items {
			x0, x1, visible := inst.barExtent(tm, vl, item)
			if !visible {
				continue
			}
			if y0, y1 := inst.barY(vl, laneIdx, i); cursorY < y0 || cursorY > y1 {
				continue
			}
			away := max(x0-cursorX, cursorX-x1, 0)
			if away == 0 {
				return item, lane.Hint
			}
			if away <= nearest {
				nearest, ev, hint = away, item, lane.Hint
			}
		}
	}
	return
}

// flagAt returns the annotation whose flag, or the label beside it, is under
// the cursor. Flags stagger into rows, so near-coincident ones resolve to the
// flag actually pointed at; of two on one spot it is the later, painted on top.
func (inst *Timeline) flagAt(fl flagLayout, cursorX, cursorY float32) (a *layout.Annotation) {
	halfW := inst.visuals.AnnotationFlagW / 2
	for i, candidate := range fl.anns {
		slabY0 := float32(fl.rows[i]) * inst.visuals.AnnotationBandH
		if cursorY < slabY0 || cursorY > slabY0+inst.visuals.AnnotationBandH {
			continue
		}
		x0, x1 := fl.extent(i, halfW)
		if cursorX >= x0 && cursorX <= x1 {
			a = candidate
		}
	}
	return
}

// extent is the horizontal extent of a flag with the label beside it.
func (inst flagLayout) extent(i int, halfW float32) (x0, x1 float32) {
	x0, x1 = inst.flagXs[i]-halfW, inst.flagXs[i]+halfW
	if i < len(inst.labels) && inst.labels[i].text != "" {
		l := inst.labels[i]
		x0 = min(x0, l.x)
		x1 = max(x1, l.x+textmetrics.Width(l.text, textmetrics.Proportional(tickLabelFontSize)))
	}
	return
}

// dashNear returns the annotation whose dash is nearest to the cursor within
// reach, at any height. Only annotations on screen take part (fl holds the
// filtered set); ties go to the later one, painted on top.
func dashNear(fl flagLayout, cursorX, reach float32) (a *layout.Annotation) {
	for i, candidate := range fl.anns {
		if dist := max(cursorX-fl.xs[i], fl.xs[i]-cursorX); dist <= reach {
			reach = dist
			a = candidate
		}
	}
	return
}

// paintRug renders the top point-event band. Chooses raw vs density mode
// from the visible event count at the LOD index's picked scale.
func (inst *Timeline) paintRug(tm layout.TickMap, vl verticalLayout, viewMinMS, viewMaxMS int64) {
	if inst.lodIndex == nil {
		return
	}
	pxWidth := int32(vl.axisEndPx - vl.axisStartPx)
	if pxWidth <= 0 {
		return
	}
	rugY1 := vl.rugTopY + inst.visuals.RugStripH
	buckets := inst.lodIndex.BucketsForRange(viewMinMS, viewMaxMS, pxWidth)
	var totalVisible int32
	var maxCount int32
	for _, b := range buckets {
		totalVisible += b.Count
		maxCount = max(maxCount, b.Count)
	}
	if totalVisible == 0 {
		return
	}
	if totalVisible <= inst.rawPointThreshold {
		inst.paintRugRaw(tm, vl, vl.rugTopY, rugY1, viewMinMS, viewMaxMS)
		return
	}
	scaleMS := inst.lodIndex.ScaleMSForRange(viewMinMS, viewMaxMS, pxWidth)
	inst.paintRugDensity(tm, vl, vl.rugTopY, rugY1, buckets, scaleMS, maxCount)
}

// paintRugRaw draws one vertical mark per visible PointEvent. Tinted by
// per-point Intensity via the rug colormap; off-screen events are skipped.
func (inst *Timeline) paintRugRaw(tm layout.TickMap, vl verticalLayout, rugY0, rugY1 float32, viewMinMS, viewMaxMS int64) {
	for _, p := range inst.points {
		if p == nil {
			continue
		}
		if p.TMS < viewMinMS || p.TMS > viewMaxMS {
			continue
		}
		x := float32(tm.MapMSToX(p.TMS))
		if x < vl.axisStartPx || x > vl.axisEndPx {
			continue
		}
		mark := inst.visuals.PointColor
		if inst.intensityEncoded {
			rgba := styletokens.Sequential(inst.visuals.RugColormap, clamp01(p.Intensity))
			mark = color.Hex(rgba.AsHex())
		}
		c.PaintLine(x, rugY0, x, rugY1, mark, rugMarkWidthPx).Send()
	}
}

// paintRugDensity draws one rect per visible LOD bucket. Tinted by
// (bucket.Count / maxCount) via the rug colormap so the visually-densest
// region in the current view always saturates at the palette's hot end.
func (inst *Timeline) paintRugDensity(tm layout.TickMap, vl verticalLayout, rugY0, rugY1 float32, buckets []layout.Bucket, scaleMS int64, maxCount int32) {
	if scaleMS <= 0 || maxCount <= 0 {
		return
	}
	inv := 1.0 / float32(maxCount)
	for _, b := range buckets {
		x0, x1, ok := vl.clipToAxis(float32(tm.MapMSToX(b.StartMS)), float32(tm.MapMSToX(b.StartMS+scaleMS)))
		if !ok {
			continue
		}
		if x1-x0 < rugDensityMinPx {
			x1 = min(x0+rugDensityMinPx, vl.axisEndPx)
		}
		tint := clamp01(float32(b.Count) * inv)
		tint = rugDensityMinTint + tint*(1-rugDensityMinTint)
		rgba := styletokens.Sequential(inst.visuals.RugColormap, tint)
		c.PaintRectFilled(x0, rugY0, x1, rugY1, 0, color.Hex(rgba.AsHex())).Send()
		if inst.selection.Kind == SelectionBucket && inst.selection.Bucket != nil && inst.selection.Bucket.StartMS == b.StartMS {
			c.PaintRectStroke(x0, rugY0, x1, rugY1, 0, inst.visuals.SelectionStrokeColor, selectionStrokeWidthPx).Send()
		}
	}
}

func (inst *Timeline) dropWords() {
	inst.intervalWords.drop()
	inst.annotationWords.drop()
}

func (inst *Timeline) computeViewRange() (v0, v1 int64) {
	if inst.explicitRange {
		return inst.viewMinMS, inst.viewMaxMS
	}
	minMS := int64(math.MaxInt64)
	maxMS := int64(math.MinInt64)
	for _, ev := range inst.intervals {
		if ev == nil || ev.Validate() != nil {
			continue // PackLanes draws neither
		}
		minMS = min(minMS, ev.FromMS)
		maxMS = max(maxMS, ev.ToMS)
	}
	// Points and annotations count toward the extent too: a timeline fed
	// only a rug or only markers must fit to them, not to the last hour.
	for _, p := range inst.points {
		if p == nil {
			continue
		}
		minMS = min(minMS, p.TMS)
		maxMS = max(maxMS, p.TMS)
	}
	for _, a := range inst.annotations {
		if a == nil {
			continue
		}
		minMS = min(minMS, a.TMS)
		maxMS = max(maxMS, a.TMS)
	}
	if minMS == int64(math.MaxInt64) {
		if inst.offsetAxis {
			// No events on an offset axis: the first stretch from zero.
			return 0, max(int64(emptyFallback/inst.unitOrMS()), 1)
		}
		now := time.Now().UTC()
		return now.Add(-emptyFallback).UnixMilli(), now.UnixMilli()
	}
	span := float64(maxMS - minMS)
	if span <= 0 {
		span = float64(max(int64(time.Second/inst.unitOrMS()), 1))
	}
	padMS := max(int64(span*rangePaddingFraction), 1)
	return minMS - padMS, maxMS + padMS
}

const (
	anchorLeft   uint8 = 0
	anchorCenter uint8 = 1
	anchorTop    uint8 = 0
)

func clamp01(v float32) (out float32) {
	if v != v {
		return
	}
	switch {
	case v <= 0:
		out = 0
	case v >= 1:
		out = 1
	default:
		out = v
	}
	return
}

func (inst *Timeline) unitOrMS() (unit time.Duration) {
	if inst.unit > 0 {
		return inst.unit
	}
	return time.Millisecond
}

// unitsToTime maps an axis value to the time.Time surface: epoch
// milliseconds on the calendar; on an offset axis, through the Unix epoch.
func (inst *Timeline) unitsToTime(v int64) (t time.Time) {
	if inst.offsetAxis {
		return time.Unix(0, 0).UTC().Add(time.Duration(v) * inst.unitOrMS())
	}
	return time.UnixMilli(v).UTC()
}

func (inst *Timeline) timeToUnits(t time.Time) (v int64) {
	if inst.offsetAxis {
		return int64(t.Sub(time.Unix(0, 0).UTC()) / inst.unitOrMS())
	}
	return t.UnixMilli()
}

// computeTickMap builds the frame's tick map for either axis.
func (inst *Timeline) computeTickMap(v0, v1 int64, axisStartPx, axisEndPx float64) (tm layout.TickMap) {
	if inst.offsetAxis {
		return layout.ComputeOffsetTickMap(v0, v1, inst.unitOrMS(), axisStartPx, axisEndPx)
	}
	return layout.ComputeTickMap(inst.unitsToTime(v0), inst.unitsToTime(v1), axisStartPx, axisEndPx, inst.loc, timeticks.TimeStep{})
}
