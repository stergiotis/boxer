package play

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stergiotis/boxer/public/analytics/timeseries/adscore"
	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// play_series_overlays.go is ADR-0163 M2: the score and span channels drawn,
// and the honesty apparatus that ships WITH them rather than after them.
//
// Three of those are not features a user turns on, and that is the decision
// (§SD5):
//
//   - The BASELINE is computed in-panel and drawn by default whenever a score
//     lane is. A detector's curve alone looks impressive; beside a moving
//     average's residual it has to earn the difference. Spelling it in SQL was
//     the rejected alternative precisely because a user who did not write it
//     would never see it.
//   - The WARM-UP region is shaded. A detector that has not trained yet
//     reports nothing, which reaches the plot as a flat zero — indistinguishable
//     from calm unless the picture says otherwise.
//   - CAUSALITY is labelled from the registry. A two-sided score drawn on the
//     same axes as a causal one, unlabelled, is the specific dishonesty S1
//     exists to prevent: it invites reading hindsight as what an alert would
//     have known.

const (
	// seriesBandAlpha is the span bands' fill alpha. Recessive by IDS
	// guidance: the series must stay legible through them, exactly as the
	// Timeline's own bands are drawn under its events.
	seriesBandAlpha = 0x30
	// seriesWarmAlpha shades the warm-up region a little more faintly still —
	// it marks the ABSENCE of a reading, so it must not read as data.
	seriesWarmAlpha = 0x22
)

// seriesScores is the folded score channel plus the baseline mandated beside
// it.
type seriesScores struct {
	t     []float64
	score []float64
	warm  []bool

	// baseline is adscore's moving-average residual over the SAME input and
	// window (§SD5 S3). Empty when the panel could not identify the input
	// column or the window — in which case the chrome says so rather than
	// drawing an unlabelled second curve.
	baseline []float64
	// baselineWhy explains an empty baseline, so its absence is a statement
	// rather than a gap.
	baselineWhy string

	// detector, causal and window come from the client node that produced
	// this channel, which is the only place they exist.
	detector string
	causal   bool
	window   int32
	// params is the detector's parameters as the caption prints them, each
	// with the name the function gives it ("warmup 60", "expectedRun 250,
	// lag 10"). window above is the one of them the baseline is matched to.
	params string

	// threshold is the level the method itself supplies, read from the
	// lane's optional `threshold` column, and thresholdNote the condition it
	// holds under (the registry's). thresholdNote is set only when both are
	// in hand: a level without its condition is the false precision the
	// survey's S4 forbids, and a condition without a level draws nothing.
	threshold     float64
	hasThreshold  bool
	thresholdNote string
}

// seriesSpan is one folded band from the span channel.
type seriesSpan struct {
	from, to float64 // Unix seconds, the plot's x unit
	label    string
	packed   uint32
}

// noteScoreCall records what the client node behind the score channel is, so
// the panel can label causality and compute the baseline at the same window.
// Called from the tab body, which is where the split and the resolved params
// both exist.
func (inst *SeriesDriver) noteScoreCall(call *tsCall, window int32, windowOK bool, params string) {
	inst.scoreCall = call
	inst.scoreWindow = window
	inst.scoreWindowOK = windowOK
	inst.scoreParams = params
}

// tsCallParams renders a call's non-column arguments as "name value" pairs,
// a slot shown as the value it is bound to.
func tsCallParams(call *tsCall, params map[string]string) string {
	parts := make([]string, 0, len(call.Args))
	for i, a := range call.Spec.Args {
		if a.Kind == tsArgColumn || i >= len(call.Args) {
			continue
		}
		text, _, err := tsArgText(call, i, params)
		if err != nil {
			text = call.Args[i]
		}
		parts = append(parts, a.Name+" "+text)
	}
	return strings.Join(parts, ", ")
}

// noteSpanCall records the client node behind the span channel, which is the
// only place it says what its bands are. Nil for a hand-written CTE.
func (inst *SeriesDriver) noteSpanCall(call *tsCall) {
	inst.spanCall = call
}

// foldSeriesScores reads the score channel. The contract is the one
// tsAnomalyScores emits — a temporal column, `score`, and optionally
// `warm_up` — but it is read by NAME here rather than assumed, because a
// hand-written CTE may legitimately fill this channel too.
func foldSeriesScores(rec arrow.RecordBatch) (out seriesScores, ok bool) {
	if rec == nil || rec.NumRows() == 0 {
		return
	}
	schema := rec.Schema()
	tCol := -1
	for ci, f := range schema.Fields() {
		if isSeriesTemporalType(f.Type) {
			tCol = ci
			break
		}
	}
	sIdx := schema.FieldIndices("score")
	if tCol < 0 || len(sIdx) == 0 {
		return
	}
	warmCol := -1
	if wi := schema.FieldIndices("warm_up"); len(wi) > 0 {
		warmCol = wi[0]
	}
	if hi := schema.FieldIndices("threshold"); len(hi) > 0 {
		// One level per lane: the methods that supply one supply a constant.
		out.threshold, out.hasThreshold = numericCellValue(rec.Column(hi[0]), 0)
	}
	tArr, sArr := rec.Column(tCol), rec.Column(sIdx[0])
	n := int(rec.NumRows())
	out.t = make([]float64, 0, n)
	out.score = make([]float64, 0, n)
	out.warm = make([]bool, 0, n)
	for row := range n {
		ms, got := temporalCellMS(tArr, row, false)
		if !got || tArr.IsNull(row) {
			continue
		}
		v, isNum := numericCellValue(sArr, int64(row))
		if !isNum {
			continue
		}
		out.t = append(out.t, float64(ms)/1000)
		out.score = append(out.score, v)
		warm := false
		if warmCol >= 0 {
			warm, _ = chrows.Bool(rec.Column(warmCol), row)
		}
		out.warm = append(out.warm, warm)
	}
	ok = len(out.t) > 0
	return
}

// foldSeriesSpans reads the span channel on the Timeline band contract, which
// is what tsAnomalySpans emits directly. A colour the band vocabulary cannot
// resolve is dropped and counted, matching the Timeline's own reader — the
// same rule in both places, so a spans CTE behaves identically wherever it is
// pointed.
func foldSeriesSpans(rec arrow.RecordBatch) (out []seriesSpan, skipped int) {
	if rec == nil || rec.NumRows() == 0 {
		return
	}
	schema := rec.Schema()
	fromIdx := schema.FieldIndices(timelineSlotBandFrom)
	toIdx := schema.FieldIndices(timelineSlotBandTo)
	colIdx := schema.FieldIndices(timelineSlotBandColor)
	if len(fromIdx) == 0 || len(toIdx) == 0 || len(colIdx) == 0 {
		return
	}
	labIdx := schema.FieldIndices(timelineSlotBandLabel)
	fromArr, toArr, colArr := rec.Column(fromIdx[0]), rec.Column(toIdx[0]), rec.Column(colIdx[0])
	n := int(rec.NumRows())
	out = make([]seriesSpan, 0, n)
	for row := range n {
		fromMS, okF := temporalCellMS(fromArr, row, false)
		toMS, okT := temporalCellMS(toArr, row, false)
		if !okF || !okT || toMS < fromMS {
			skipped++
			continue
		}
		packed, resolved := bandColorByName(readStringCell(colArr, row))
		if !resolved {
			skipped++
			continue
		}
		s := seriesSpan{from: float64(fromMS) / 1000, to: float64(toMS) / 1000, packed: packed}
		if len(labIdx) > 0 {
			s.label = readStringCell(rec.Column(labIdx[0]), row)
		}
		out = append(out, s)
	}
	return
}

// buildSeriesBaseline computes the mandated comparison (§SD5 S3) from the
// panel's OWN input: the lane the detector read, at the detector's window.
// Both are needed, and when either is missing the caller says so instead of
// drawing a curve it cannot describe.
func (inst *SeriesDriver) buildSeriesBaseline() (baseline []float64, why string) {
	switch {
	case inst.scoreCall == nil:
		return nil, "the score channel is not a ts* node, so its input and window are unknown — no baseline to compare against"
	case inst.scoreCall.Spec.NoBaseline != "":
		return nil, inst.scoreCall.Spec.NoBaseline
	case !inst.scoreWindowOK:
		return nil, "the detector's window is not a resolved number, so the baseline has no window to match"
	case len(inst.scoreCall.Args) < 2:
		return nil, "the detector names no value column, so the baseline cannot read the same input"
	}
	name := inst.scoreCall.Args[1]
	lane := -1
	for i := range inst.lanes {
		if inst.lanes[i].label == name {
			lane = i
			break
		}
	}
	if lane < 0 {
		return nil, "the charted result has no `" + name + "` column, so the baseline cannot read the same input the detector did"
	}
	// adscore over the panel's own values, at the detector's window. Same
	// input, same window — anything else would be a comparison of two
	// different questions.
	//
	// A null was folded to a zero, which nothing measured: it goes in as
	// missing, has no score, and leaves the average beside it alone.
	l := &inst.lanes[lane]
	vals := l.vals
	if l.nulls > 0 {
		vals = slices.Clone(vals)
		for i, valid := range l.valid {
			if !valid {
				vals[i] = math.NaN()
			}
		}
	}
	return adscore.BaselineScores(vals, adscore.BaselineMovingAverageResidual, inst.scoreWindow), ""
}

// renderSeriesSpans paints the span bands behind whatever is on the plot. The
// y extent comes from the axis's PREVIOUS range (one frame behind, like every
// readback), which is what lets a band span the full height without the panel
// having to know the data's range.
func (inst *SeriesDriver) renderSeriesSpans(p *implot.Plot) {
	if len(inst.spans) == 0 {
		return
	}
	yMin, yMax, ok := p.AxisRangePrev(implot.AxisY1)
	if !ok {
		return
	}
	for i := range inst.spans {
		s := &inst.spans[i]
		label := s.label
		if label == "" {
			label = "span"
		}
		xs := []float64{s.from, s.to}
		lo := []float64{yMin, yMin}
		hi := []float64{yMax, yMax}
		p.SetNextColor(s.packed&^uint32(0xff) | seriesBandAlpha)
		p.ShadedBetween(label, xs, lo, hi)
	}
}

// renderSeriesScorePlot draws the score lane, its baseline and the warm-up
// shading, on a plot whose x axis is LINKED to the series above — so panning
// or zooming either keeps the two readable against each other, which is the
// only way a score is read at all.
//
// The box is shorter than the series above it (seriesScoreShare) — a score is
// read for WHERE its peaks are, against a time axis the series already
// established — and it is passed in rather than fixed, because the two boxes
// share one pane and clip together.
func (inst *SeriesDriver) renderSeriesScorePlot(w float32, h float32) {
	sc := &inst.scores
	refit := inst.refitScores
	inst.refitScores = false
	for p := range implot.Scoped(inst.ids, "##play-series-scores", w, h) {
		inst.wheel.apply(p)
		if refit {
			p.FitNext()
		}
		p.SetupAxisScale(implot.AxisX1, implot.ScaleTime)
		p.SetupAxisLinks(implot.AxisX1, &inst.xLinkMin, &inst.xLinkMax)
		p.SetupAxes("", "score", implot.AxisFlagsNone, implot.AxisFlagsNone)

		inst.renderSeriesSpans(p)
		inst.renderSeriesWarmUp(p)

		if len(sc.baseline) == len(inst.t) && len(sc.baseline) > 0 {
			// Drawn FIRST so the detector's curve sits on top: the baseline is
			// the thing being beaten, not the thing being read.
			p.SetNextColor(color.Hex(styletokens.NeutralDefault.AsHex()).Literal()).SetNextWeight(1.2)
			p.Line("baseline (moving-average residual)", inst.t, sc.baseline)
		}
		label := sc.detector
		if label == "" {
			label = "score"
		}
		p.SetNextColor(color.Hex(styletokens.QualitativeCycle(3).AsHex()).Literal()).SetNextWeight(1.6)
		p.Line(label, sc.t, sc.score)
		if sc.thresholdNote != "" {
			p.SetNextColor(color.Hex(styletokens.NeutralStrong.AsHex()).Literal()).SetNextWeight(1)
			p.InfLinesH("the method's threshold", []float64{sc.threshold})
		}
	}
}

// renderSeriesWarmUp shades every stretch carrying no score. Without it the
// detector's zeros there are indistinguishable from a quiet period, which is
// the reading the shading exists to prevent (§SD5 S1/S2).
func (inst *SeriesDriver) renderSeriesWarmUp(p *implot.Plot) {
	sc := &inst.scores
	if len(sc.warm) == 0 {
		return
	}
	yMin, yMax, ok := p.AxisRangePrev(implot.AxisY1)
	if !ok {
		return
	}
	packed := styletokens.NeutralSubtle.AsHex()&^uint32(0xff) | seriesWarmAlpha
	for _, run := range warmUpRuns(sc.warm) {
		xs := []float64{sc.t[run[0]], sc.t[run[1]]}
		lo := []float64{yMin, yMin}
		hi := []float64{yMax, yMax}
		p.SetNextColor(packed)
		p.ShadedBetween("no score (warm-up)", xs, lo, hi)
	}
}

// warmUpRuns collapses the per-position flags into inclusive [lo, hi] runs, so
// a stretch with no score shades as ONE band rather than as a picket fence of
// per-sample slivers. Split out from the drawing because that is the part with
// an off-by-one worth testing — particularly the run that ends the series.
func warmUpRuns(warm []bool) (runs [][2]int) {
	for i := 0; i < len(warm); {
		if !warm[i] {
			i++
			continue
		}
		j := i
		for j < len(warm) && warm[j] {
			j++
		}
		runs = append(runs, [2]int{i, j - 1})
		i = j
	}
	return
}

// renderSeriesAdjudication is the M3 affordance: one row per flagged extent,
// with the two verdicts and whatever has already been decided about it.
//
// Deliberately minimal. It is the labels BOOTSTRAP — the thing that turns
// "beats the one-liners" from an argument into a measurement — and the design
// question it does not answer (are adjudications facts, and if so what is
// their identity) is deferred to its own dialogue rather than guessed at here.
func (inst *SeriesDriver) renderSeriesAdjudication() {
	if len(inst.spans) == 0 || inst.adjudicate == nil || seriesBandKind(inst.spanCall) == tsBandSegment {
		// Segments tile the series: none of them is a detection a person
		// could confirm or call a false alarm.
		return
	}
	if inst.haveRead {
		// The readout goes ABOVE the buttons: a person about to adjudicate
		// should see what the last verdicts already implied.
		for rt := range c.RichTextLabel(seriesReadoutLine(inst.readout)) {
			rt.Small().Weak()
		}
	}
	for i := range inst.spans {
		s := &inst.spans[i]
		key := tsLabelKey{fromMS: int64(s.from * 1000), toMS: int64(s.to * 1000)}
		current := inst.labels[key]
		for range c.IdScope(inst.ids.PrepareSeq(uint64(0x5e21e5ad00 + i))) {
			for range c.Horizontal().KeepIter() {
				label := s.label
				if label == "" {
					label = "extent " + fmt.Sprint(i+1)
				}
				for rt := range c.RichTextLabel(label + " · " + formatEpochMS(int64(s.from*1000))) {
					rt.Small().Weak()
				}
				// The extent's number rides ON the buttons, not only on the
				// row: their ids are per-span scoped, but their accessible
				// NAMES would otherwise be three identical "Confirm"s, which
				// is ambiguous to anything reading the control rather than
				// looking at the row it sits in.
				n := fmt.Sprint(i + 1)
				inst.renderVerdictButton("Confirm #"+n, tsVerdictConfirmed, current, key, s)
				inst.renderVerdictButton("False alarm #"+n, tsVerdictFalseAlarm, current, key, s)
				if current != tsVerdictNone {
					for rt := range c.RichTextLabel("· recorded: " + current.String()) {
						rt.Small().Weak()
					}
				}
			}
		}
	}
	if inst.labelsErr != nil {
		for rt := range c.RichTextLabel("The last verdict did not save: " + inst.labelsErr.Error()) {
			rt.Small().Weak()
		}
	}
}

// renderVerdictButton draws one verdict, selected when it is what the record
// currently says. Clicking the verdict already recorded is allowed and writes
// again — the table is append-only, so re-affirming is a real act with its own
// timestamp rather than a no-op.
func (inst *SeriesDriver) renderVerdictButton(label string, verdict tsVerdictE,
	current tsVerdictE, key tsLabelKey, s *seriesSpan) {
	if c.Button(inst.ids.PrepareStr("verdict-"+verdict.String()),
		c.Atoms().Text(label).Keep()).
		Selected(current == verdict).Small().FrameWhenInactive(false).Frame(true).
		SendResp().HasPrimaryClicked() && !inst.writing {
		inst.adjudicate(tsLabelRow{
			InputHash: inst.inputHash,
			SpanFrom:  formatSeriesLabelTime(key.fromMS),
			SpanTo:    formatSeriesLabelTime(key.toMS),
			Verdict:   verdict.String(),
			Detector:  inst.scores.detector,
			Window:    uint32(inst.scores.window),
			Note:      s.label,
		})
	}
}

// formatSeriesLabelTime renders an epoch-ms moment as the UTC literal
// ClickHouse parses into a DateTime64(3,'UTC'). Forced UTC, like every other
// timestamp this feature reads or writes — a label whose meaning depended on
// the writer's timezone would be worthless to the next reader.
func formatSeriesLabelTime(ms int64) string {
	return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04:05.000")
}

// seriesOverlayCaption is the honesty line the overlays carry. It states the
// three things a reader cannot get from the curves: which engine produced the
// score, whether it is causal, and what the second curve is.
func (inst *SeriesDriver) seriesOverlayCaption() (line string) {
	sc := &inst.scores
	var b strings.Builder
	if sc.detector != "" {
		params := sc.params
		if params == "" {
			params = fmt.Sprintf("window %d", sc.window)
		}
		fmt.Fprintf(&b, "%s, %s — ", sc.detector, params)
	}
	if sc.causal {
		b.WriteString("causal: each value uses only what came before it, so replaying this IS the backtest.")
	} else {
		b.WriteString("two-sided: every value sees the whole series, so this is NOT what an alert would have known at the time.")
	}
	switch {
	case sc.baselineWhy != "":
		b.WriteString(" No baseline — ")
		b.WriteString(sc.baselineWhy)
		b.WriteString(".")
	case len(sc.baseline) > 0:
		b.WriteString(" The grey curve is a moving-average residual at the same window: the one-liner this has to beat to be worth its cost.")
	}
	if sc.thresholdNote != "" {
		fmt.Fprintf(&b, " The horizontal line at %s is %s.", formatTsScore(sc.threshold), sc.thresholdNote)
	}
	var warm int
	for _, w := range sc.warm {
		if w {
			warm++
		}
	}
	if warm > 0 {
		fmt.Fprintf(&b, " %d position(s) carry no score at all (shaded) — the detector had too little history, or too little room at the end.", warm)
	}
	return b.String()
}

// seriesBandKind is what the span channel's rows stand for. A `spans` CTE
// written by hand is read as flagged extents, which is what the channel
// carried before any other kind existed.
func seriesBandKind(call *tsCall) tsBandKindE {
	if call == nil || call.Spec.Bands == tsBandNone {
		return tsBandExtent
	}
	return call.Spec.Bands
}

// seriesSpanInventory is the line that says what the bands are. It differs by
// kind because the reading does: an extent is a finding, a segment is not, and
// an alarm's width is a delay rather than a duration.
func seriesSpanInventory(call *tsCall, count int) (line string) {
	switch seriesBandKind(call) {
	case tsBandSegment:
		line = fmt.Sprintf("%d segment(s), so %d change(s), by %s", count, max(count-1, 0), call.Spec.Name) +
			" — each band is one segment and each boundary a change; warm bands sit above the segment before, cool ones below." +
			" Two-sided: a boundary is placed with hindsight, good to a few samples at best, and carries no confidence of its own."
	case tsBandAlarm:
		line = fmt.Sprintf("%d alarm(s), by %s", count, call.Spec.Name) +
			" — each band runs from where the chart places the change to where it raised the alarm, so its width is the detection delay."
	default:
		line = fmt.Sprintf("%d flagged extent(s)", count) +
			" — plateaus, not peaks: the band is how long the run lasted, and its label carries the peak score."
	}
	return
}

// renderSeriesOverlayChrome paints the caption plus the span inventory.
func (inst *SeriesDriver) renderSeriesOverlayChrome() {
	if len(inst.scores.t) > 0 {
		for rt := range c.RichTextLabel(inst.seriesOverlayCaption()) {
			rt.Small().Weak()
		}
	}
	if len(inst.spans) == 0 && inst.spansSkipped == 0 {
		return
	}
	var b strings.Builder
	b.WriteString(seriesSpanInventory(inst.spanCall, len(inst.spans)))
	if inst.spansSkipped > 0 {
		fmt.Fprintf(&b, " %d row(s) skipped (an unknown colour token, or an end before its start).", inst.spansSkipped)
	}
	for rt := range c.RichTextLabel(b.String()) {
		rt.Small().Weak()
	}
}
