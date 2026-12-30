package play

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/math/numerical/resample"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/trendsmooth"
)

// play_series_panel.go is the ADR-0163 Series dock tab (M0): the numeric
// series-over-time carrier play did not have. Timeline draws events and
// spans, Projection a scatter; nothing drew a value against a time axis.
//
// The claim is TYPED rather than named (§SD1): x is the first temporal
// column, every numeric column is a lane, anything else is ignored. This is
// the one place the named-columns doctrine (ADR-0122 §SD1) does not apply,
// because that doctrine answers same-typed ambiguity and a time axis plus
// numeric lanes has none — `SELECT t, v` is the most ordinary shape SQL
// produces, and asking it to carry ceremony would buy nothing.
//
// What the panel refuses to do is as load-bearing as what it draws. It never
// fills, interpolates or resamples: a null value breaks the line, a gap in
// the time grid breaks the line, and the fix is offered as SQL the user can
// read (§SD2) rather than applied silently. Fabricated samples are data a
// detector would then score.

const (
	// seriesPlotHeight is the PREFERRED plot-box height — or, when a score
	// plot shares the leaf (M2), of the two TOGETHER. Both dimensions follow
	// the pane when the pane is smaller, as in the Distribution and Chart
	// tabs. Lower than the Distribution tab's box because this one carries
	// more above it: a status line, the smoothing controls, and a grid finding
	// with its scaffold button.
	//
	// It was a FIXED height until 2026-08-06, and that was a bug — the same
	// one the Chart tab carried (ADR-0172): implot draws the x tick labels
	// along the BOTTOM of the plot box, so a box taller than its pane loses
	// them, and the part of the y range below the clip reads as missing data
	// rather than as a cropped view. Here the labels are the UTC time axis,
	// which is the one clipping that costs the reader something structural —
	// a series with no readable x axis is a shape with no when. The
	// surrounding ScrollArea does not rescue it: implot captures the wheel
	// while the pointer is over the plot (ADR-0140), so the reader has to move
	// off the chart before the labels can be scrolled to.
	seriesPlotHeight = 340
	// seriesScoreShare is the score plot's share of that budget when it shares
	// the leaf. A RATIO rather than a height of its own: two boxes stacked in
	// one leaf clip the moment their SUM exceeds the pane, so what the pane
	// answers is a budget to split, not a value either box may take. The
	// series keeps the larger share — a score is read for WHERE its peaks
	// fall, which needs less height than reading a shape does. 0.43 is the
	// share the two fixed heights (200 series / 150 score) used to have.
	seriesScoreShare = 0.43
	seriesPlotMinW   = 480
	// seriesPaneSlack keeps the last box off the pane's edge.
	seriesPaneSlack = 8
	// seriesMaxLanes bounds the overlay. Beyond a dozen lines a shared axis
	// stops being readable; the excess is counted in the status line rather
	// than silently dropped.
	seriesMaxLanes = 12
	// seriesJitterTol is §SD2's grid tolerance: a Δt deviating from the
	// median by more than this fraction opens a gap. An initial constant,
	// property-tested, not a measured one.
	seriesJitterTol = 0.20
	// seriesMinGridPoints is the shortest series a Δt classification says
	// anything about — two points give one interval, which has no spread.
	seriesMinGridPoints = 3
)

// seriesPlotMinH floors EACH box at the height below which implot clips its
// own x tick labels: the gutters come out of the box, so a box under that
// leaves the layout taller than the canvas and the bottom gutter — the time
// axis — is what the canvas cuts. Read from the widget rather than guessed,
// because a floor under it clips while the pane still looks roomy.
//
// It is not a readability floor and must not be raised into one. A floor set
// where a plot stops being COMFORTABLE would overshoot a small pane and clip
// the labels this sizing exists to keep; a cramped pair of plots honest about
// their axes beats a roomy pair with the lower one's axis under the fold. Both
// plots here label y only (`SetupAxes("", …)`), which is the cheapest gutter
// configuration — 60pt at the time of writing.
var seriesPlotMinH = implot.MinBoxHeight(false, false, true, 1)

// seriesPaneProbeSalt namespaces the pane probe's register slot; threading it
// through the instance id stack makes it window-unique, so two playgrounds
// size their own plot (the Distribution tab's lesson — never
// CaptureAvailableSize, which is one process-wide slot).
const seriesPaneProbeSalt uint64 = 0x5e21e50f1a7c0001

// The optional channels' node ids. Like the Sankey's `flows` / `nodes` these
// are CTE NAMES, not shapes: §SD1 rejects shape-matched auto-suggestion
// because two CTEs can both be (t, score, warm_up), which is exactly the
// ambiguity naming exists to settle.
const (
	seriesScoresNodeID NodeID = "scores"
	seriesSpansNodeID  NodeID = "spans"
)

// seriesClaim is the panel's channel claim: the resolved x column, the
// numeric lanes in schema order, and the row to highlight.
type seriesClaim struct {
	tCol   int
	vCols  []int
	selRow int64
}

// seriesGridE is §SD2's Δt classification.
type seriesGridE uint8

const (
	// seriesGridRegular: every Δt sits within tolerance of the median.
	seriesGridRegular seriesGridE = iota
	// seriesGridGapped: regular, but with holes — every out-of-tolerance Δt
	// is a near-integer multiple of the median, which is what a missing
	// sample looks like. Analysis segments at the holes.
	seriesGridGapped
	// seriesGridIrregular: the spacing is not a grid at all. Charted
	// time-true; analysis refuses and points at aggregation.
	seriesGridIrregular
	// seriesGridUnordered: time runs backwards somewhere. Every Δt reading
	// downstream of it is meaningless, so this is reported before the rest.
	seriesGridUnordered
	// seriesGridUnknown: too few points to say anything.
	seriesGridUnknown
)

func (inst seriesGridE) String() (name string) {
	switch inst {
	case seriesGridRegular:
		name = "regular"
	case seriesGridGapped:
		name = "regular with gaps"
	case seriesGridIrregular:
		name = "irregular"
	case seriesGridUnordered:
		name = "not ordered by time"
	default:
		name = "too short to classify"
	}
	return
}

// seriesGrid is the validator's finding (§SD2). It is a FINDING, not an
// error: an irregular series still charts, time-true. Only the analysis tier
// refuses, and the refusal carries the SQL that would fix it.
type seriesGrid struct {
	class seriesGridE
	// medianSec is the median Δt in seconds — the step a scaffold fills in.
	medianSec float64
	// gaps counts intervals beyond tolerance; breaks holds the index of the
	// sample STARTING each such interval, so a segment runs [prev, break).
	gaps   int
	breaks []int
}

// seriesLane is one numeric column folded for drawing.
type seriesLane struct {
	label string
	vals  []float64
	// valid is per-sample: a null value must break the line rather than be
	// interpolated across (§SD2 — fill is never applied client-side).
	valid []bool
	nulls int
	// segs are the contiguous runs to draw, split at nulls AND at grid gaps.
	// Smoothing runs per segment for the same reason analysis does: a kernel
	// spanning a hole smears across time that carries no samples.
	segs []seriesSegment
}

// seriesSegment is a half-open [lo, hi) run of samples.
type seriesSegment struct {
	lo, hi int
	// smoothed is the whole run through the kernel of half-width smoothedAt,
	// nil when the smoother declined it. It is kept until the half-width
	// changes or the result is folded again: a run can be as long as the
	// result, and only what is drawn of it depends on the frame.
	smoothed   []float64
	smoothedAt int32
}

// SeriesDriver owns the Series tab state: the folded series, its cache key,
// and the panel-local view state.
type SeriesDriver struct {
	ids *c.WidgetIdStack
	// wheel is where the plots leave the plain wheel: zooming the plot in
	// play's tab, scrolling the page in a notebook cell.
	wheel  plotWheel
	static bool
	// deliver writes a scaffold into the editor buffer (§SD2). It is the
	// public delivery seam, injected so the driver does not reach for the
	// app: play_delivery.go's ops are what a snippet-class pane uses.
	deliver func(sql string)

	// t is the x axis in Unix SECONDS — implot's ScaleTime unit. Timestamps
	// are read forced-UTC (§SD2); no local zone ever enters.
	t      []float64
	rows   []int64 // fold index → record row, for the selection cursor
	lanes  []seriesLane
	grid   seriesGrid
	tLabel string

	foldErr     string
	skippedRows int64
	droppedLane int
	// foldGen counts the folds, so get_series' snapshot copies a fold once
	// (play_ops_series.go).
	foldGen uint64

	forExecuted     time.Time
	forSchema       *arrow.Schema
	pendingExecuted time.Time

	// The M2 overlay channels, folded per result: the score lane with its
	// mandated baseline, and the flagged extents. Empty when the buffer names
	// no `scores` / `spans` CTE, which is the ordinary case.
	scores       seriesScores
	spans        []seriesSpan
	spansSkipped int
	// scoreCall is the client node behind the score channel, which is where
	// the detector's name, its causality and its window live. Nil when the
	// channel is filled by an ordinary CTE.
	scoreCall     *tsCall
	scoreWindow   int32
	scoreWindowOK bool
	scoreParams   string
	// spanCall is the client node behind the span channel, likewise.
	spanCall *tsCall
	// scoresGen counts the score lane's inputs (rebuildOverlays), so
	// get_series walks a score lane once (play_ops_series.go).
	scoresGen       uint64
	scoresFor       arrow.RecordBatch
	scoresForCall   *tsCall
	scoresForWindow int32
	scoresForParams string
	// The M3 adjudication state: the current input's identity, the verdicts
	// read back for it, and the measured comparison they make possible.
	inputHash string
	labels    map[tsLabelKey]tsVerdictE
	readout   tsScoreReadout
	haveRead  bool
	// The M4 fixture lab's driver-side state: which fixture the affordance
	// is set to, and the seam that publishes it.
	fixture           fixtureSpec
	fixtureSeeded     bool
	publishFixtures   func(fixtureSpec)
	fixturePublishing bool
	fixtureSummary    string
	fixtureErr        error

	// auxNotes are what the status line says about the optional `scores` /
	// `spans` lanes this frame: a query that failed or is still running. A
	// result the channel refuses is the dispatcher's to report, as for every
	// pane's optional channels.
	auxNotes []string

	// adjudicate writes one verdict. Injected like `deliver`, so the driver
	// reaches for a seam rather than for the app.
	adjudicate func(row tsLabelRow)
	// labelsErr mirrors the writer's last error (nil clears it).
	labelsErr error
	writing   bool

	// xLinkMin/xLinkMax are the shared x range of the series plot and the
	// score plot below it. A score is read AGAINST its series, so the two
	// panning independently would be a picture of nothing.
	xLinkMin, xLinkMax float64
	// refit and refitScores fit the plots to the data once.
	refit, refitScores bool

	// paneW/paneH is the last good answer from the pane probe. The probe
	// reports nothing on the frame a hidden tab comes back — and this tab is
	// Lazy — so sizing off the miss would flash the plots to their floor every
	// time the reader switches to it. The last good answer is held instead.
	paneW, paneH float32

	smooth *trendsmooth.State
	// onOptions routes the smoothing stepper through set_series_options;
	// nil applies it directly (play_ops_series.go).
	onOptions func(in SetSeriesOptionsArgs)
	// decimate is the §SD1 render-only envelope. Exposed as a toggle so the
	// claim it makes — that it cannot drop an extreme — is checkable by eye
	// against the undecimated draw, not only by its property test.
	decimate bool
	drawn    int
	sourced  int
}

func NewSeriesDriver(ids *c.WidgetIdStack, deliver func(sql string)) (inst *SeriesDriver) {
	return &SeriesDriver{ids: ids, deliver: deliver, smooth: trendsmooth.New(), decimate: true}
}

// noteSeriesLabels hands the driver this frame's adjudication context: which
// input the labels belong to, what has been decided so far, and the seam a
// verdict is written through.
func (inst *SeriesDriver) noteSeriesLabels(hash string, labels map[tsLabelKey]tsVerdictE,
	write func(row tsLabelRow), writing bool, err error) {
	inst.inputHash = hash
	inst.labels = labels
	inst.adjudicate = write
	inst.writing = writing
	inst.labelsErr = err
}

// refitAxes fits the axes to the data once; see ChartDriver.refit.
func (inst *SeriesDriver) refitAxes() { inst.refit, inst.refitScores = true, true }

func (inst *SeriesDriver) noteExecuted(t time.Time) { inst.pendingExecuted = t }

// seriesPanel is the PanelI face. Acceptance is schema-only and cheap — the
// Δt classification needs the data and runs in the fold.
type seriesPanel struct {
	driver *SeriesDriver
}

func (inst seriesPanel) ID() PanelID { return "series" }

func (inst seriesPanel) Channels() []ChannelSpec {
	// The optional channels carry the M2 overlays: a score lane on its own
	// linked plot, and flagged extents as bands behind both. Both fill BY
	// CTE NAME (§SD1) — `scores` and `spans` — the way the Sankey panel
	// takes its `flows` and `nodes`.
	return []ChannelSpec{
		{ID: chMain, Required: true, Label: "series"},
		{ID: chScores, Required: false, Label: "scores"},
		{ID: chSpans, Required: false, Label: "spans"},
	}
}

func (inst seriesPanel) AcceptForChannel(ch ChannelID, schema *arrow.Schema, sig SignalEnvI) (claim ChannelClaim, reason string) {
	if schema == nil {
		reason = "Run a query returning a time column and at least one number to draw a series."
		return
	}
	switch ch {
	case chScores:
		return acceptSeriesScores(schema)
	case chSpans:
		return acceptSeriesSpans(schema)
	}
	k, reason := resolveSeriesColumns(schema)
	if reason != "" {
		return
	}
	k.selRow, _ = readSelection(sig)
	claim = k
	return
}

func (inst seriesPanel) Render(filled map[ChannelID]ChannelResult, emit SignalEmitterI) {
	main := filled[chMain]
	k, ok := main.Claim.(seriesClaim)
	if !ok {
		return
	}
	scores, _ := filled[chScores]
	spans, _ := filled[chSpans]
	inst.driver.render(main.Rec, main.Rec.Schema(), k, scores.Rec, spans.Rec, emit)
}

// resolveSeriesColumns applies §SD1's typed claim to a schema: x is the FIRST
// temporal column, the lanes are every numeric column. Pure and schema-only.
func resolveSeriesColumns(schema *arrow.Schema) (k seriesClaim, reason string) {
	k = seriesClaim{tCol: -1, selRow: -1}
	for ci, f := range schema.Fields() {
		switch {
		case k.tCol < 0 && isSeriesTemporalType(f.Type):
			k.tCol = ci
		case chrows.IsNumeric(f.Type):
			k.vCols = append(k.vCols, ci)
		}
	}
	if reason = seriesFormat.reject(chMain, schema); reason != "" {
		reason += ". " + seriesShapeHint(schema)
	}
	return
}

// seriesShapeHint names what the result actually carries, so the reject says
// what is wrong with THIS result rather than restating the contract.
func seriesShapeHint(schema *arrow.Schema) (hint string) {
	names := make([]string, 0, schema.NumFields())
	for _, f := range schema.Fields() {
		names = append(names, "`"+f.Name+"` "+f.Type.String())
	}
	if len(names) == 0 {
		return "This result has no columns."
	}
	return "This result has " + strings.Join(names, ", ") + "."
}

// acceptSeriesScores accepts the optional score channel: a temporal column
// plus a `score` column (ADR-0163 §SD3's tsAnomalyScores contract).
func acceptSeriesScores(schema *arrow.Schema) (claim ChannelClaim, reason string) {
	k := seriesClaim{tCol: -1, selRow: -1}
	for ci, f := range schema.Fields() {
		if k.tCol < 0 && isSeriesTemporalType(f.Type) {
			k.tCol = ci
			continue
		}
		if pathColumnLabel(f.Name) == "score" && chrows.IsNumeric(f.Type) {
			k.vCols = append(k.vCols, ci)
		}
	}
	if reason = seriesFormat.reject(chScores, schema); reason != "" {
		return
	}
	claim = k
	return
}

// acceptSeriesSpans accepts the optional span channel on the Timeline's band
// contract, which tsAnomalySpans emits directly (§SD3). Only the required
// three are checked here; the colour token vocabulary is the band reader's.
func acceptSeriesSpans(schema *arrow.Schema) (claim ChannelClaim, reason string) {
	var have int
	for _, f := range schema.Fields() {
		switch f.Name {
		case timelineSlotBandFrom, timelineSlotBandTo, timelineSlotBandColor:
			have++
		}
	}
	if have < 3 {
		if reason = seriesFormat.reject(chSpans, schema); reason == "" {
			reason = "The `spans` CTE names its columns without a gloss."
		}
		return
	}
	claim = struct{}{}
	return
}

// isSeriesTemporalType is the schema-only half of temporalCellMS: the types a
// time axis can be read from without looking at a value.
//
// A ClickHouse `DateTime` is deliberately NOT among them, and the omission is
// forced rather than chosen: it reaches Arrow as a bare uint32 of epoch
// seconds — under both the native and the non-native writer, with no field
// metadata naming the source type — so nothing distinguishes it from a count.
// Accepting uint32 would make `SELECT id, count()` draw an id as a time axis,
// which is the same-typed ambiguity §SD1 asserts a typed claim does not have.
// `DateTime64` and `Date` carry their types through, so the fix a reject names
// is a cast, not a rename (ADR-0163 Update 2026-08-05).
func isSeriesTemporalType(dt arrow.DataType) (ok bool) {
	switch dt.ID() {
	case arrow.TIMESTAMP, arrow.DATE32, arrow.DATE64:
		ok = true
	case arrow.DICTIONARY:
		if d, is := dt.(*arrow.DictionaryType); is {
			ok = isSeriesTemporalType(d.ValueType)
		}
	}
	return
}

// classifySeriesGrid computes §SD2's Δt distribution and sorts the series into
// one of the grid classes. Pure over the time axis, which is what makes it
// property-testable independently of Arrow and of rendering.
func classifySeriesGrid(t []float64) (g seriesGrid) {
	g.class = seriesGridUnknown
	if len(t) < seriesMinGridPoints {
		return
	}
	diffs := make([]float64, 0, len(t)-1)
	for i := 1; i < len(t); i++ {
		d := t[i] - t[i-1]
		if d < 0 {
			g.class = seriesGridUnordered
			return
		}
		diffs = append(diffs, d)
	}
	sorted := make([]float64, len(diffs))
	copy(sorted, diffs)
	sort.Float64s(sorted)
	g.medianSec = sorted[len(sorted)/2]
	if !(g.medianSec > 0) {
		// Every interval is zero: repeated timestamps, not a grid. Charting
		// still works (points stack); analysis has nothing to step by.
		g.class = seriesGridIrregular
		return
	}
	tol := g.medianSec * seriesJitterTol
	multiples := true
	for i, d := range diffs {
		if math.Abs(d-g.medianSec) <= tol {
			continue
		}
		g.gaps++
		g.breaks = append(g.breaks, i+1)
		// A hole is a whole number of missing samples: Δt lands on k·median
		// for some k ≥ 2. Anything else is spacing that was never a grid.
		k := math.Round(d / g.medianSec)
		if k < 2 || math.Abs(d-k*g.medianSec) > tol*k {
			multiples = false
		}
	}
	switch {
	case g.gaps == 0:
		g.class = seriesGridRegular
	case multiples:
		g.class = seriesGridGapped
	default:
		g.class = seriesGridIrregular
	}
	return
}

// buildSeriesSegments splits a lane into the runs that may be drawn — and
// smoothed — as one curve: contiguous in the value (no null) and in the grid
// (no gap). breaks are the shared grid breaks; both bounds are fold indices.
func buildSeriesSegments(valid []bool, breaks []int) (segs []seriesSegment) {
	isBreak := make(map[int]bool, len(breaks))
	for _, b := range breaks {
		isBreak[b] = true
	}
	lo := -1
	flush := func(hi int) {
		if lo >= 0 && hi-lo > 0 {
			segs = append(segs, seriesSegment{lo: lo, hi: hi})
		}
		lo = -1
	}
	for i := range valid {
		if !valid[i] {
			flush(i)
			continue
		}
		if isBreak[i] {
			flush(i)
		}
		if lo < 0 {
			lo = i
		}
	}
	flush(len(valid))
	return
}

// envelopeDecimate reduces a run to at most two samples per pixel column: the
// minimum and the maximum inside the column, emitted in time order so the
// polyline keeps its shape (§SD1 / Q9).
//
// This is the reason the automatic decimator is NOT LTTB. A selection-based
// decimator picks representative samples and can therefore drop a narrow
// extreme — the one sample a data-quality reader is looking for. An envelope
// keeps both extremes of every column BY CONSTRUCTION: whatever the source
// reaches inside a pixel, the drawing reaches too.
//
// It is render-only. Hover, selection and every analysis read the full series.
// widthPx is the axis's pixel width; xMin/xMax the visible range. Samples
// outside it collapse into one bucket per side, so the line still enters and
// leaves the viewport at the right slope.
func envelopeDecimate(t []float64, v []float64, xMin float64, xMax float64, widthPx int) (outT []float64, outV []float64) {
	n := min(len(t), len(v))
	if widthPx < 1 || !(xMax > xMin) || n <= 2*widthPx {
		return t, v
	}
	resT, resV, stats := resample.M4(t[:n], v[:n], resample.M4Options{
		ViewMin:   xMin,
		ViewMax:   xMax,
		WidthPx:   widthPx,
		MinPoints: 2 * widthPx,
	}, nil, nil)
	if !stats.Resampled {
		return t, v
	}
	// Preserve finite run endpoints outside the viewport so FitNext and the
	// trendsmooth Settled/Edge seam stay exact without pulling off-screen
	// spikes across the viewport boundary (M4 already emitted the exact
	// single entering/exiting neighbor next to [xMin, xMax]).
	//
	// When M4 did NOT emit an entering sample (< xMin) — because a NaN gap
	// preceded the visible run or the entire visible window was empty — insert
	// a (NaN, NaN) sentinel so prepending t[0] never draws a fake chord across
	// the gap; likewise on the right edge when M4 emitted no exiting sample
	// (> xMax).
	startFinite := !math.IsNaN(t[0]) && !math.IsInf(t[0], 0) && !math.IsNaN(v[0]) && !math.IsInf(v[0], 0)
	endFinite := !math.IsNaN(t[n-1]) && !math.IsInf(t[n-1], 0) && !math.IsNaN(v[n-1]) && !math.IsInf(v[n-1], 0)
	prependStart := startFinite && (len(resT) == 0 || (!math.IsNaN(resT[0]) && resT[0] > t[0]))
	appendEnd := endFinite &&
		(len(resT) == 0 || (!math.IsNaN(resT[len(resT)-1]) && resT[len(resT)-1] < t[n-1])) &&
		(!prependStart || len(resT) > 0 || t[n-1] > t[0])
	if !prependStart && !appendEnd {
		return resT, resV
	}
	// Break between t[0] and resT[0] if M4 left no entering point < xMin.
	breakAfterStart := prependStart && ((len(resT) > 0 && resT[0] >= xMin) || (len(resT) == 0 && appendEnd))
	// Break between resT[last] and t[n-1] if M4 left no exiting point > xMax.
	breakBeforeEnd := appendEnd && len(resT) > 0 && resT[len(resT)-1] <= xMax

	extra := 0
	if prependStart {
		extra++
	}
	if breakAfterStart {
		extra++
	}
	if breakBeforeEnd {
		extra++
	}
	if appendEnd {
		extra++
	}
	outT = make([]float64, 0, len(resT)+extra)
	outV = make([]float64, 0, len(resV)+extra)
	if prependStart {
		outT = append(outT, t[0])
		outV = append(outV, v[0])
		if breakAfterStart {
			outT = append(outT, math.NaN())
			outV = append(outV, math.NaN())
		}
	}
	outT = append(outT, resT...)
	outV = append(outV, resV...)
	if appendEnd {
		if breakBeforeEnd {
			outT = append(outT, math.NaN())
			outV = append(outV, math.NaN())
		}
		outT = append(outT, t[n-1])
		outV = append(outV, v[n-1])
	}
	return outT, outV
}

// render folds the result (cached), draws the status line, the grid finding
// and its scaffold, then the plot.
func (inst *SeriesDriver) render(rec arrow.RecordBatch, schema *arrow.Schema, k seriesClaim,
	scoreRec arrow.RecordBatch, spanRec arrow.RecordBatch, emit SignalEmitterI) {
	inst.rebuild(rec, schema, k)
	inst.rebuildOverlays(scoreRec, spanRec)
	if inst.foldErr != "" {
		for rt := range c.RichTextLabel(inst.foldErr) {
			rt.Small().Weak()
		}
		return
	}
	if len(inst.t) == 0 {
		for rt := range c.RichTextLabel("The query returned no timed rows, so there is no series to draw.") {
			rt.Small().Weak()
		}
		return
	}
	inst.smooth.BeginFrame()

	dens := styletokens.ActiveDensity()
	if inst.static {
		renderPictureNote(inst.statusNotes())
	} else {
		c.Label(inst.statusLine()).Send()
		c.AddSpace(styletokens.GapInline(dens))
	}
	inst.renderControls()
	inst.renderGridFinding()
	inst.renderSeriesOverlayChrome()
	inst.renderSeriesAdjudication()
	inst.renderFixtureLab()
	c.AddSpace(styletokens.GapItems(dens))

	// Emitted HERE, after the chrome above the plots and before the first of
	// them: the rect is the room left for the NEXT widget, so a probe placed
	// between the two plots would size the second against the first's output.
	if availW, availH, ok := c.CapturePaneSize(inst.ids.PrepareHighEntropy(seriesPaneProbeSalt).Derive()); ok {
		inst.paneW, inst.paneH = availW, availH
	}
	w := float32(seriesPlotMinW)
	if inst.paneW > seriesPlotMinW {
		w = inst.paneW - inst.wheel.slack(seriesPaneSlack)
	}
	seriesH, scoreH := inst.plotHeights()
	inst.renderPlot(w, seriesH, k, emit)
	if scoreH > 0 {
		inst.renderSeriesScorePlot(w, scoreH)
	}
}

// plotHeights splits the leaf's vertical budget between the series plot and —
// when a score channel is filled — the x-linked score plot below it. The pane
// is a BUDGET, not a value either box takes: two boxes stacked in one leaf
// clip as soon as their sum exceeds it, and the bottom edge is where implot
// draws the x tick labels of BOTH (see seriesPlotHeight).
//
// Neither box goes under seriesPlotMinH. Splitting past it would buy nothing
// — implot lays its gutters out at that size whatever height it is handed, so
// a smaller box does not get a smaller plot, it gets its time axis clipped by
// its own canvas. When the pane cannot hold two floored boxes the pair
// overflows and the leaf's ScrollArea takes over; that is the honest failure,
// since dropping the score plot to fit would hide data rather than cramp it.
//
// scoreH is zero when there is no score plot to draw, which is what the caller
// reads to decide whether to draw one.
func (inst *SeriesDriver) plotHeights() (seriesH float32, scoreH float32) {
	budget := float32(seriesPlotHeight)
	if inst.paneH > 0 && inst.paneH-seriesPaneSlack < budget {
		budget = inst.paneH - seriesPaneSlack
	}
	if len(inst.scores.t) == 0 {
		return max(budget, seriesPlotMinH), 0
	}
	scoreH = max(budget*seriesScoreShare, seriesPlotMinH)
	seriesH = max(budget-scoreH, seriesPlotMinH)
	return
}

// rebuildOverlays folds the optional channels. Cheap enough to run per frame
// — a score lane is one pass over the rows and the baseline is a moving
// average — so it takes no cache of its own; the expensive fold is the series
// itself, which rebuild memoises.
func (inst *SeriesDriver) rebuildOverlays(scoreRec arrow.RecordBatch, spanRec arrow.RecordBatch) {
	// scoresGen moves when the score lane's input does: another record, or
	// another detector call or window. Holding the record keeps its address
	// from being reused; it is compared, never read.
	if scoreRec != inst.scoresFor || inst.scoreCall != inst.scoresForCall || inst.scoreWindow != inst.scoresForWindow ||
		inst.scoreParams != inst.scoresForParams {
		inst.scoresFor, inst.scoresForCall, inst.scoresForWindow = scoreRec, inst.scoreCall, inst.scoreWindow
		inst.scoresForParams = inst.scoreParams
		inst.scoresGen++
	}
	inst.scores = seriesScores{}
	inst.spans, inst.spansSkipped = nil, 0
	if spanRec != nil {
		inst.spans, inst.spansSkipped = foldSeriesSpans(spanRec)
	}
	if scoreRec == nil {
		return
	}
	sc, ok := foldSeriesScores(scoreRec)
	if !ok {
		return
	}
	if inst.scoreCall != nil {
		sc.detector = inst.scoreCall.Spec.Name
		sc.causal = inst.scoreCall.Spec.Causal
		sc.window = inst.scoreWindow
		sc.params = inst.scoreParams
		if sc.hasThreshold {
			sc.thresholdNote = inst.scoreCall.Spec.Threshold
		}
	}
	sc.baseline, sc.baselineWhy = inst.buildSeriesBaseline()
	inst.scores = sc
	// The measured comparison, whenever there is something to measure. It is
	// rebuilt from the labels every frame rather than cached: the labels
	// change under the user's own clicks, and a stale readout beside a fresh
	// verdict is worse than none.
	inst.readout, inst.haveRead = buildSeriesReadout(sc.score, sc.baseline, sc.t, inst.labels)
}

// renderControls is the smoothing segment plus the envelope toggle. The
// toggle carries a tooltip: the envelope is the one control here whose effect
// is meant to be invisible, so what it does — and what it promises not to do —
// has to be readable somewhere other than the footer's sample counts.
func (inst *SeriesDriver) renderControls() {
	if inst.static {
		return
	}
	for range c.HorizontalTop().KeepIter() {
		// The stepper moves the half-width inside the frame; the move is
		// taken back and made again through set_series_options (ADR-0270
		// §SD6). The checkbox binds State.On, which the write-back records.
		before := inst.smooth.HalfWidth()
		trendsmooth.Render(trendsmooth.Input{Ids: inst.ids, ScopeKey: "trendsmooth", State: inst.smooth})
		if after := inst.smooth.HalfWidth(); after != before {
			inst.smooth.SetHalfWidth(before)
			inst.requestOptions(SetSeriesOptionsArgs{HalfWidth: &after})
		}
		for range c.HoverText("Draws at most two samples per pixel column — the smallest and the largest value in it — so a long series stays cheap to draw. It cannot drop an extreme: whatever the data reaches inside a pixel, the line reaches too. Drawing only, and only when there is more than one sample per pixel; hover, selection and every analysis read the full series. Turn it off to check the drawing against the undecimated one.").KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("series-decimate"), inst.decimate, "envelope").
				SendRespVal(&inst.decimate)
		}
		inst.renderChangePointMenu()
	}
}

// renderGridFinding paints §SD2's classification when it is worth acting on,
// with the scaffold that would fix it. The chart is drawn either way — this
// is a data-quality finding, not an error path.
func (inst *SeriesDriver) renderGridFinding() {
	hint, action, sql := inst.gridFinding()
	if hint == "" {
		return
	}
	for rt := range c.RichTextLabel(hint) {
		rt.Small().Weak()
	}
	if inst.deliver == nil || sql == "" {
		return
	}
	if c.Button(inst.ids.PrepareStr("series-scaffold"), c.Atoms().Text(action).Keep()).
		SendResp().HasPrimaryClicked() {
		inst.deliver(sql)
	}
}

// gridFinding is §SD2's finding when it is worth acting on: the hint, the
// scaffold button's label and the scaffold. hint is empty for a regular or
// too-short series. get_series reads the same text (play_ops_series.go).
func (inst *SeriesDriver) gridFinding() (hint string, action string, sql string) {
	switch inst.grid.class {
	case seriesGridUnordered:
		hint = "Time runs backwards in this result, so every interval below is meaningless. " +
			"A series has to be ordered before it can be read as one."
		action = "Add ORDER BY"
		sql = inst.orderScaffold()
	case seriesGridGapped:
		hint = fmt.Sprintf("The grid is regular at %s but has %s gap(s). "+
			"Lines break at the holes and analysis runs per segment — nothing is filled in. "+
			"To make the holes explicit rows instead:",
			formatSeriesStep(inst.grid.medianSec), humanize.Comma(int64(inst.grid.gaps)))
		action = "Add WITH FILL"
		sql = inst.fillScaffold()
	case seriesGridIrregular:
		hint = "The spacing is not a grid, so this charts time-true but analysis has no step to work in. " +
			"Aggregate to a grid in SQL — never client-side, which would invent samples a detector then scores:"
		action = "Add GROUP BY"
		sql = inst.gridScaffold()
	}
	return
}

// renderPlot draws the lanes over a UTC time axis, decimating per pixel.
func (inst *SeriesDriver) renderPlot(w float32, h float32, k seriesClaim, emit SignalEmitterI) {
	inst.drawn, inst.sourced = 0, 0
	refit := inst.refit
	inst.refit = false
	for p := range implot.Scoped(inst.ids, "##play-series", w, h) {
		inst.wheel.apply(p)
		if refit {
			p.FitNext()
		}
		p.SetupAxisScale(implot.AxisX1, implot.ScaleTime)
		if !inst.decimate {
			p.SetupLineResampling(implot.ResampleModeOff)
		}
		if len(inst.scores.t) > 0 {
			// Linked only when a score plot is below to link WITH: an
			// unlinked single plot must keep its own autofit.
			p.SetupAxisLinks(implot.AxisX1, &inst.xLinkMin, &inst.xLinkMax)
		}
		p.SetupAxes("", inst.yLabel(), implot.AxisFlagsNone, implot.AxisFlagsNone)
		// A series is named where it ends, which on a time axis is at its
		// latest value, written after the name; with more series than rows
		// for names the legend stays.
		p.SetupSeriesLabels(implot.SeriesLabelOptions{Values: true})
		// Bands first: they are the background the series is read against,
		// and implot draws in declaration order.
		inst.renderSeriesSpans(p)

		xMin, xMax, haveRange := p.AxisRangePrev(implot.AxisX1)
		areaW := int(w)
		if _, _, pw, _, ok := p.PlotAreaPrev(); ok && pw > 1 {
			areaW = int(pw)
		}
		thin := func(r trendsmooth.Run) trendsmooth.Run { return r }
		if inst.decimate && haveRange {
			thin = func(r trendsmooth.Run) trendsmooth.Run {
				r.T, r.V = envelopeDecimate(r.T, r.V, xMin, xMax, areaW)
				return r
			}
		}
		for li := range inst.lanes {
			lane := &inst.lanes[li]
			cl := color.Hex(styletokens.QualitativeCycle(li).AsHex())
			for si, s := range lane.segs {
				l := inst.laneLayers(lane, si, thin)
				inst.sourced += s.hi - s.lo
				inst.drawn += len(l.Raw.T)
				inst.smooth.DrawLayers(p, lane.label, l, cl, 1.6)
			}
		}
		if x, _, ok := p.Clicked(); ok {
			inst.publishNearest(x, k, emit)
		}
	}
}

// laneLayers is what is drawn of one run: the raw values and, with smoothing
// on, the smoothed curve, each reduced by thin. The full run is smoothed and
// the result thinned, never the reverse (see [trendsmooth.Layers]).
//
// Only the run that ends the series carries a live edge: it is the only place
// the smoother's boundary extrapolation meets data that has not arrived yet.
func (inst *SeriesDriver) laneLayers(lane *seriesLane, si int, thin func(r trendsmooth.Run) trendsmooth.Run) (l trendsmooth.Layers) {
	s := &lane.segs[si]
	ts, vs := inst.t[s.lo:s.hi], lane.vals[s.lo:s.hi]
	l.Raw = thin(trendsmooth.Run{T: ts, V: vs})
	if !inst.smooth.On {
		return
	}
	if hw := inst.smooth.HalfWidth(); s.smoothedAt != hw {
		s.smoothed, _ = inst.smooth.Smoothed(vs, nil)
		s.smoothedAt = hw
	}
	if len(s.smoothed) == 0 {
		return
	}
	settled, edge := trendsmooth.Run{T: ts, V: s.smoothed}, trendsmooth.Run{}
	if s.hi == len(inst.t) {
		settled, edge = inst.smooth.SplitEdge(settled)
	}
	l.Settled = thin(settled)
	if len(edge.V) > 0 {
		l.Edge = thin(edge)
	}
	return
}

// publishNearest maps a click in plot space back to a RESULT ROW and writes
// the ordinary selection cursor — the panel's rows are result rows, so Detail
// and the rest of the dock follow (§SD1). The lookup reads the full series,
// never the decimated draw (Q9).
func (inst *SeriesDriver) publishNearest(x float64, k seriesClaim, emit SignalEmitterI) {
	if len(inst.t) == 0 {
		return
	}
	i := sort.SearchFloat64s(inst.t, x)
	switch {
	case i >= len(inst.t):
		i = len(inst.t) - 1
	case i > 0 && x-inst.t[i-1] < inst.t[i]-x:
		i--
	}
	row := inst.rows[i]
	if row != k.selRow {
		emit.Emit(signalSelection, row)
	}
}

// rebuild folds the result into the time axis and its lanes, keyed on
// (executed, schema) like every other panel's fold.
func (inst *SeriesDriver) rebuild(rec arrow.RecordBatch, schema *arrow.Schema, k seriesClaim) {
	if inst.t != nil && schema == inst.forSchema && inst.pendingExecuted.Equal(inst.forExecuted) {
		return
	}
	inst.forSchema = schema
	inst.forExecuted = inst.pendingExecuted
	inst.foldGen++
	inst.foldErr = ""
	inst.skippedRows = 0
	inst.droppedLane = 0
	inst.tLabel = pathColumnLabel(schema.Field(k.tCol).Name)

	vCols := k.vCols
	if len(vCols) > seriesMaxLanes {
		inst.droppedLane = len(vCols) - seriesMaxLanes
		vCols = vCols[:seriesMaxLanes]
	}
	n := rec.NumRows()
	tArr := rec.Column(k.tCol)
	inst.t = make([]float64, 0, n)
	inst.rows = make([]int64, 0, n)
	lanes := make([]seriesLane, len(vCols))
	for i, ci := range vCols {
		lanes[i] = seriesLane{
			label: pathColumnLabel(schema.Field(ci).Name),
			vals:  make([]float64, 0, n),
			valid: make([]bool, 0, n),
		}
	}
	for row := range n {
		if tArr.IsNull(int(row)) {
			inst.skippedRows++
			continue
		}
		ms, ok := temporalCellMS(tArr, int(row), false)
		if !ok {
			inst.skippedRows++
			continue
		}
		// Unix seconds: ScaleTime's unit, and UTC by construction — epoch
		// milliseconds carry no zone for a local one to leak into (§SD2).
		inst.t = append(inst.t, float64(ms)/1000)
		inst.rows = append(inst.rows, row)
		for i, ci := range vCols {
			v, got := numericCellValue(rec.Column(ci), row)
			if !got {
				lanes[i].nulls++
			}
			lanes[i].vals = append(lanes[i].vals, v)
			lanes[i].valid = append(lanes[i].valid, got)
		}
	}
	inst.grid = classifySeriesGrid(inst.t)
	for i := range lanes {
		lanes[i].segs = buildSeriesSegments(lanes[i].valid, inst.grid.breaks)
	}
	inst.lanes = lanes
}

func (inst *SeriesDriver) yLabel() (label string) {
	if len(inst.lanes) == 1 {
		return inst.lanes[0].label
	}
	return ""
}

func (inst *SeriesDriver) statusLine() (line string) {
	return inst.statusCounts() + inst.statusNotes()
}

// statusCounts is the shape that is drawn.
func (inst *SeriesDriver) statusCounts() string {
	var b strings.Builder
	// The readout register: this line is read AFTER the fact, where the digits
	// are the point (ADR-0097 Update 2026-08-05). The lane, column and
	// half-width counts stay plain — each is bounded by a cap, and Comma on a
	// one-digit number is noise. The gap count in the grid hint is NOT bounded
	// and takes the register; leave it grouped.
	fmt.Fprintf(&b, "%s points · %d lane(s) · x %s (UTC)", humanize.Comma(int64(len(inst.t))), len(inst.lanes), inst.tLabel)
	if len(inst.t) > 1 {
		fmt.Fprintf(&b, " · %s → %s",
			formatEpochMS(int64(inst.t[0]*1000)), formatEpochMS(int64(inst.t[len(inst.t)-1]*1000)))
	}
	fmt.Fprintf(&b, " · Δt %s", inst.grid.class)
	if inst.grid.medianSec > 0 {
		fmt.Fprintf(&b, " at %s", formatSeriesStep(inst.grid.medianSec))
	}
	if inst.decimate && inst.sourced > inst.drawn && inst.drawn > 0 {
		fmt.Fprintf(&b, " · drawing %s of %s (per-pixel min/max envelope; extremes kept)",
			humanize.Comma(int64(inst.drawn)), humanize.Comma(int64(inst.sourced)))
	}
	return b.String()
}

// statusNotes is the half of the status line a picture keeps: what it leaves
// out of the result, or could not follow.
func (inst *SeriesDriver) statusNotes() string {
	var b strings.Builder
	var nulls int
	for i := range inst.lanes {
		nulls += inst.lanes[i].nulls
	}
	if nulls > 0 {
		fmt.Fprintf(&b, " · %s null value(s), drawn as breaks", humanize.Comma(int64(nulls)))
	}
	if inst.skippedRows > 0 {
		fmt.Fprintf(&b, " · %s row(s) without a time", humanize.Comma(inst.skippedRows))
	}
	if inst.droppedLane > 0 {
		fmt.Fprintf(&b, " · %d more numeric column(s) not drawn (cap %d)", inst.droppedLane, seriesMaxLanes)
	}
	if inst.smooth.On {
		fmt.Fprintf(&b, " · smoothed ±%d, faded tail is extrapolated", inst.smooth.HalfWidth())
	}
	for _, n := range inst.auxNotes {
		b.WriteString(" · ")
		b.WriteString(n)
	}
	return b.String()
}

// formatSeriesStep renders a Δt in the coarsest unit that stays exact, which
// is also the unit a scaffold's INTERVAL should be written in. Prose spelling
// here — the SQL keeps ClickHouse's singular INTERVAL unit.
func formatSeriesStep(sec float64) (out string) {
	n, unit := seriesInterval(sec)
	out = fmt.Sprintf("%d %s", n, strings.ToLower(unit))
	if n != 1 {
		out += "s"
	}
	return
}

// seriesInterval picks the ClickHouse INTERVAL a measured Δt is spelled with.
// Exactness first: a step that divides evenly into a coarser unit is written
// there, so a 5-minute grid reads INTERVAL 5 MINUTE rather than 300 SECOND.
func seriesInterval(sec float64) (n int64, unit string) {
	s := int64(math.Round(sec))
	if s < 1 {
		return 1, "SECOND"
	}
	for _, step := range []struct {
		div  int64
		unit string
	}{{86400, "DAY"}, {3600, "HOUR"}, {60, "MINUTE"}} {
		if s%step.div == 0 {
			return s / step.div, step.unit
		}
	}
	return s, "SECOND"
}

// orderScaffold, fillScaffold and gridScaffold are §SD2's one-click SQL. Each
// is written to be READ: the measured step is substituted, and the query the
// user already has becomes the subquery, so nothing is silently rewritten.
func (inst *SeriesDriver) orderScaffold() (sql string) {
	return fmt.Sprintf("-- ADR-0163: a series has to be ordered before it can be read as one.\n"+
		"SELECT *\nFROM (\n  -- your query here\n)\nORDER BY %s\n", inst.tLabel)
}

func (inst *SeriesDriver) fillScaffold() (sql string) {
	n, unit := seriesInterval(inst.grid.medianSec)
	return fmt.Sprintf("-- ADR-0163: make the gaps explicit NULL rows at the measured step.\n"+
		"SELECT *\nFROM (\n  -- your query here\n)\nORDER BY %s WITH FILL STEP INTERVAL %d %s\n",
		inst.tLabel, n, unit)
}

func (inst *SeriesDriver) gridScaffold() (sql string) {
	n, unit := seriesInterval(inst.grid.medianSec)
	v := "value"
	if len(inst.lanes) > 0 {
		v = inst.lanes[0].label
	}
	// toDateTime64: toStartOfInterval yields a DateTime, which reaches Arrow as
	// a bare UInt32 indistinguishable from a count — so the cast is what keeps
	// the scaffold's own output claimable by this panel.
	return fmt.Sprintf("-- ADR-0163: aggregate to a grid in SQL, so the samples stay real.\n"+
		"SELECT toDateTime64(toStartOfInterval(%s, INTERVAL %d %s), 3) AS %s, avg(%s) AS %s\n"+
		"FROM (\n  -- your query here\n)\nGROUP BY %s\nORDER BY %s\n",
		inst.tLabel, n, unit, inst.tLabel, v, v, inst.tLabel, inst.tLabel)
}

// renderSeriesTab is the dock-tab entry (spec.Render): frame plumbing around
// the PanelI dispatch, mirroring the Distribution tab.
func (inst *PlayApp) renderSeriesTab(rec arrow.RecordBatch, schema *arrow.Schema, loading bool, err error, executed time.Time) {
	inst.renderGuideReturn(seriesPaneId)
	if loading && rec == nil {
		inst.renderResultsLoading()
		return
	}
	if err != nil && rec == nil {
		inst.renderResultsFailed()
		return
	}
	panel := seriesPanel{driver: inst.seriesDriver}
	if rec == nil {
		inst.noteFixtureLab()
		inst.renderPaneGuide(panel, "", nil, nil, inst.seriesDriver.renderFixtureLab)
		return
	}

	inst.seriesDriver.noteExecuted(executed)
	// What the score channel's node IS — a client call or an ordinary CTE —
	// is resolved here, where the split and the resolved params both exist.
	// The panel needs it for two things it cannot get from the score rows:
	// the detector's causality, and the window to compute the mandated
	// baseline at (§SD5 S3).
	inst.noteSeriesScoreCall()
	inst.noteSeriesSpanCall()
	inst.noteSeriesAdjudication()
	inst.noteFixtureLab()
	inputs := map[ChannelID]channelInput{
		chMain: {node: inst.resolvedTabNode("series"), rec: rec, schema: schema, sig: inst.frameSig},
	}
	// The optional channels are the `scores` / `spans` CTEs BY NAME (§SD1),
	// each on its own lane like the Sankey's second input. Offered only when
	// the split has them, so a buffer without them reads as "no overlay"
	// rather than as pending.
	var notes []string
	if r, s := inst.demandSeriesAux(seriesScoresNodeID, &inst.seriesScoresLane, &notes); r != nil || s != nil {
		inputs[chScores] = channelInput{node: seriesScoresNodeID, rec: r, schema: s, sig: inst.frameSig}
		if r != nil {
			defer r.Release()
		}
	}
	if r, s := inst.demandSeriesAux(seriesSpansNodeID, &inst.seriesSpansLane, &notes); r != nil || s != nil {
		inputs[chSpans] = channelInput{node: seriesSpansNodeID, rec: r, schema: s, sig: inst.frameSig}
		if r != nil {
			defer r.Release()
		}
	}
	inst.seriesDriver.auxNotes = notes
	if reject := dispatchPanel(panel, inputs, inst.sigEmit); reject != "" {
		inst.renderPaneGuide(panel, reject, inputs, schema, inst.seriesDriver.renderFixtureLab)
	}
}

// noteSeriesScoreCall tells the driver what produced the score channel. A
// `scores` CTE that is an ordinary query is perfectly legal — the channel is
// filled by NAME, not by provenance — and then the panel simply has no
// detector to label and no window to match a baseline to, which the chrome
// says rather than guesses.
func (inst *PlayApp) noteSeriesScoreCall() {
	node, ok := findSplitNode(inst.currentSplit, seriesScoresNodeID)
	if !ok || node.Client == nil {
		inst.seriesDriver.noteScoreCall(nil, 0, false, "")
		return
	}
	call := node.Client
	// A slot resolves through the same params the lane sends, so a parameter
	// driven by a live signal moves the caption and the baseline with it.
	params := tsNodeParams(inst.currentSplit, node, inst.lastRunBound, inst.frameSig)
	shown := tsCallParams(call, params)
	// The window is the third argument of every scoring function in the
	// roster, but the roster is meant to grow — so the position is CHECKED
	// rather than assumed, and a future function shaped differently loses
	// its baseline instead of panicking.
	if len(call.Args) < 3 || call.Spec.Args[2].Kind != tsArgInt {
		inst.seriesDriver.noteScoreCall(call, 0, false, shown)
		return
	}
	window, wErr := tsIntArg(call, 2, params)
	inst.seriesDriver.noteScoreCall(call, window, wErr == nil, shown)
}

// noteSeriesSpanCall tells the driver what produced the span channel, so the
// pane can say whether its bands are flagged extents, segments or alarms.
func (inst *PlayApp) noteSeriesSpanCall() {
	node, ok := findSplitNode(inst.currentSplit, seriesSpansNodeID)
	if !ok {
		inst.seriesDriver.noteSpanCall(nil)
		return
	}
	inst.seriesDriver.noteSpanCall(node.Client)
}

// noteSeriesAdjudication resolves what is being adjudicated and reads back
// what has been decided about it (ADR-0163 §SD6).
//
// The identity is the INPUT — the compiled SQL and params behind the score
// channel — not the buffer text. Two buffers that fuse to the same input over
// the same data are the same series, so a verdict taken on one is honest
// about the other; a buffer whose input changed is a different series, and
// its old labels correctly stop applying rather than following the user
// somewhere they no longer mean anything.
func (inst *PlayApp) noteSeriesAdjudication() {
	node, ok := findSplitNode(inst.currentSplit, seriesScoresNodeID)
	if !ok || node.Client == nil {
		inst.seriesDriver.noteSeriesLabels("", nil, nil, false, nil)
		return
	}
	hash := tsInputHash(compileNodeFor(inst.currentSplit, node, inst.lastRunBound, inst.frameSig))
	labels := inst.readSeriesLabels(hash)
	writing, wrote, wErr := inst.seriesLabels.status()
	// A completed write must show up without the user re-running anything, so
	// the read lane forgets its memo once per write. The counter — rather than
	// a flag — is what keeps that to exactly one forget per write.
	if wrote != inst.seriesLabelsSeen {
		inst.seriesLabelsSeen = wrote
		if inst.seriesLabelsLane != nil {
			inst.seriesLabelsLane.forget()
		}
	}
	inst.seriesDriver.noteSeriesLabels(hash, labels, inst.seriesLabels.write, writing, wErr)
}

// noteFixtureLab hands the driver the lab's state and applies a completed
// publish: the aliases bind and the scaffold lands in the buffer, once.
func (inst *PlayApp) noteFixtureLab() {
	if inst.fixtures == nil || inst.bus == nil {
		// No bus, no ad-hoc capability, no lab. It disappears rather than
		// offering a button that could never work.
		inst.seriesDriver.noteFixtures(fixtureSpec{}, nil, false, "", nil)
		return
	}
	inst.syncFixtures()
	publishing, summary, _, err := inst.fixtures.status()
	inst.seriesDriver.noteFixtures(inst.fixtureSpec, inst.publishFixture, publishing, summary, err)
}

// forgetSeriesLanes drops the optional lanes' memos on Run, for the reason
// every other named-CTE panel does: the memo key is the SQL, which a re-Run
// leaves unchanged, so a lane that failed transiently would stay stuck on the
// stored error while the rest of the query recovered.
func (inst *PlayApp) forgetSeriesLanes() {
	if inst.seriesScoresLane != nil {
		inst.seriesScoresLane.forget()
	}
	if inst.seriesSpansLane != nil {
		inst.seriesSpansLane.forget()
	}
}

// demandSeriesAux drives one optional CTE on its own lane, the Sankey's
// demandSankeyNodes shape with the node id as a parameter. A failed or still
// running lane is appended to notes for the status line.
func (inst *PlayApp) demandSeriesAux(nodeID NodeID, lane **nodeLane, notes *[]string) (rec arrow.RecordBatch, schema *arrow.Schema) {
	return inst.demandOptionalNode("series-", nodeID, lane, notes)
}

// demandOptionalNode is demandSeriesAux for any panel: prefix names the
// lane's executions after the panel that owns it.
func (inst *PlayApp) demandOptionalNode(prefix string, nodeID NodeID, lane **nodeLane, notes *[]string) (rec arrow.RecordBatch, schema *arrow.Schema) {
	node, ok := findSplitNode(inst.currentSplit, nodeID)
	if !ok {
		return
	}
	if *lane == nil {
		*lane = newNodeLane(clientExecutor{client: inst.client, opts: newExecOptions(prefix + string(nodeID))},
			memory.NewGoAllocator(), 0)
	}
	// compileNodeFor, not a bare fuse: `scores` and `spans` are USUALLY client
	// nodes, whose SQL is their input CTE and whose transform rides on the
	// compiled node (ADR-0163 §SD4). Fusing the body instead would send
	// `SELECT tsAnomalyScores(…)` to a server that has never heard of it —
	// which is exactly what this did until M2 wired the overlays and the
	// channels came back empty.
	v := (*lane).demand(compileNodeFor(inst.currentSplit, node, inst.lastRunBound, inst.frameSig))
	*notes = append(*notes, seriesAuxNote(nodeID, v.err, v.loading, v.schema)...)
	return v.rec, v.schema
}

// seriesAuxNote is the status-line wording for one overlay lane. Pure, so the
// outcomes are testable without a lane: an error outranks everything, and a
// lane still loading with nothing served says so.
func seriesAuxNote(nodeID NodeID, err error, loading bool, schema *arrow.Schema) (out []string) {
	switch {
	case err != nil:
		out = append(out, "`"+string(nodeID)+"` query failed: "+firstLine(err.Error()))
	case loading && schema == nil:
		out = append(out, "`"+string(nodeID)+"` …")
	}
	return
}
