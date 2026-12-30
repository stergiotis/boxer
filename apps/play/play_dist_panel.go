package play

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/analytics/stats/distsql"
	"github.com/stergiotis/boxer/public/analytics/stats/letterval"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/boxenplot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/ecdf"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// play_dist_panel.go is the ADR-0161 Distribution dock tab: a result set
// carrying the distribution contract rendered as comparison-first
// distribution views (ECDF + bands, shift function, letter-value boxen,
// histogram when supplied).
//
// The contract is named columns rather than detection (ADR-0122 §SD1 lineage):
// `series`, `n`, `ps`, `qs` required; moments, `hist_lo`/`hist_hi`/`hist_w`
// and `estimator` optional — the column names and the grid rules live in
// public/analytics/stats/distsql, shared with the descriptiveStatistics
// macro (M1). Acceptance is schema-only and cheap; the grid VALUES are
// validated at fold time, and a bad row rejects the whole result loudly
// (never a silently empty plot).
//
// The selected series is the shift view's baseline (ADR-0161 §SD5): a chip
// click publishes the ordinary row-cursor selection — this is a main-result
// panel, so the row IS a result row and Detail follows.

const (
	// distMaxSeries bounds the fold. Overlaid distribution plots stop being
	// readable long before this; the excess is counted in the status line
	// rather than silently dropped.
	distMaxSeries = 32
	// distBandAlpha is the simultaneous band level (1-α = 95%).
	distBandAlpha = 0.05
	// distMaxBandsAll: bands paint on every series up to this many series;
	// beyond, only the selected series carries its band (ADR-0161 §SD5). On
	// Shift, where the selected series is the baseline, it counts comparisons,
	// and beyond it the one whose chip is hovered carries its band.
	distMaxBandsAll = 3
	// distOpenBandAlpha is the fill alpha implot gives a shaded band, for the
	// segments of one that the pane paints itself.
	distOpenBandAlpha = 0x55
	// distPlotHeight is the PREFERRED plot-box height; both dimensions follow
	// the pane when the pane is smaller (one-frame lag on the probe, fine for
	// a stable dock).
	//
	// It was a FIXED height until 2026-08-06, and that was a bug — the same one
	// the Chart tab carried (ADR-0172): implot draws the x tick labels along
	// the BOTTOM of the plot box, so a box taller than its pane loses them, and
	// the part of the y range below the clip reads as missing data rather than
	// as a cropped view. In an applet window (~900×660, and not resizable out
	// of) a 420pt box had barely half a pane to sit in. The surrounding
	// ScrollArea does not rescue it: implot captures the wheel while the
	// pointer is over the plot (ADR-0140), so the reader has to move off the
	// chart before the labels can be scrolled to.
	distPlotHeight = 420
	distPlotMinW   = 320
	// distTitledPlotH is the height under which a plot goes without the titles
	// of its axes, which would take the room from the marks.
	distTitledPlotH = 130
	// distPaneSlack keeps the box off the pane's edge.
	distPaneSlack = 8
	// distReadoutH is the room under the plot for the line that reads it.
	distReadoutH = 26
	// distChipChrome is what a series chip takes beside its name, and
	// distChipMinText the least room the name keeps.
	distChipChrome  = 44
	distChipMinText = 60
	// distPickPx is how near a curve a click has to be to select its series.
	distPickPx = 12
)

// distPlotMinH floors the box at the height below which implot clips its own x
// tick labels: the gutters come out of the box, so a box under that leaves the
// layout taller than the canvas and the bottom gutter — the tick labels and
// the axis title under them — is what the canvas cuts. Read from the widget
// rather than guessed, because a floor under it clips while the pane still
// looks roomy.
//
// It is not a readability floor and must not be raised into one: a floor set
// where a view stops being COMFORTABLE would overshoot a small pane and clip
// the labels this sizing exists to keep. Three of the four views label both
// axes, which is the deeper gutter, so all four take that figure — 76pt at the
// time of writing.
var distPlotMinH = implot.MinBoxHeight(false, true, true, 1)

// distPaneProbeSalt namespaces the pane probe's r21 slot; threading it through
// the instance's id stack makes it window-unique, so two playgrounds size their
// own plot.
const distPaneProbeSalt uint64 = 0xd1570d15791b0001

// distClaim is the panel's channel claim: resolved column indices (-1 when
// an optional is absent) plus the row to highlight from the selection signal.
type distClaim struct {
	seriesCol, nCol, psCol, qsCol    int
	nNullCol                         int
	xMinCol, xMaxCol                 int
	meanCol, sdCol, skewCol, kurtCol int
	histLoCol, histHiCol, histWCol   int
	estimatorCol                     int
	selRow                           int64
}

// distSeries is one folded row of the contract.
type distSeries struct {
	label        string
	short        string // label without what all of them share (distShortLabels)
	n, nNull     int64
	ps, qs       []float64
	xMin, xMax   float64
	haveExtremes bool
	hist         [3][]float64 // lo, hi, w — all or none
	estimator    string
}

func (inst *distSeries) degenerate() bool {
	return len(inst.qs) == 0 || !(inst.qs[len(inst.qs)-1] > inst.qs[0])
}

// DistDriver owns the Distribution tab state: the folded model, its cache
// key, and the panel-local view + baseline state.
type DistDriver struct {
	ids *c.WidgetIdStack
	// wheel is where the plots leave the plain wheel: zooming the plot in
	// play's tab, scrolling the page in a notebook cell.
	wheel plotWheel

	series     []distSeries
	foldErr    string // data-level reject (grid rules); whole-result, loud
	sharedGrid bool   // every series carries the identical ps grid
	haveHist   bool   // every series carries the histogram triplet
	truncated  int64
	// foldGen counts the folds, so get_dist's snapshot copies a fold once
	// (play_ops_dist.go).
	foldGen uint64

	forExecuted     time.Time
	forSchema       *arrow.Schema
	pendingExecuted time.Time

	// valueTitle is the value axis's title: the column the labels share.
	valueTitle string
	// fitted is what each view's axes were last fitted for, in distViewNames
	// order (fitAxes); cut says that fit left the far tails out.
	fitted [4]distFitKey
	cut    [4]bool
	// hot is the series whose chip the pointer is on, -1 for none; its curve
	// is drawn heavier, which is how a curve is found among many.
	hot int
	// readout is the line under the plot: what is at the pointer, or the
	// selected series in a sentence.
	readout string
	// readoutW is the width that line has.
	readoutW float32

	view     int // 0 ecdf, 1 shift, 2 boxen, 3 histogram
	selected int // selected series index = the shift baseline
	// onOptions routes the view buttons through set_dist_options; nil
	// applies them directly (play_ops_dist.go).
	onOptions func(in SetDistOptionsArgs)

	// paneW/paneH is the last good answer from the pane probe. The probe
	// reports nothing on the frame a hidden tab comes back — and this tab is
	// Lazy — so sizing off the miss would flash the plot to its floor every
	// time the reader switches to it. The last good answer is held instead.
	paneW, paneH float32

	// valueGloss is how the values are written, by the gloss of the `qs`
	// column, set before dispatch as the timestamp is; glossRes is the cache
	// it is resolved through.
	valueGloss amountGloss
	glossRes   glossResolution
	// static draws the chips as labels, for a page nothing can be clicked
	// on; bare leaves out the view buttons and the caption beside them.
	static bool
	bare   bool
}

func NewDistDriver(ids *c.WidgetIdStack) (inst *DistDriver) {
	return &DistDriver{ids: ids, hot: -1}
}

func (inst *DistDriver) noteExecuted(t time.Time) { inst.pendingExecuted = t }

// distPanel is the PanelI face. Acceptance is schema-only — the grid rules
// need the data and run in the fold (data-dependent work belongs in Render).
type distPanel struct {
	driver *DistDriver
}

func (inst distPanel) ID() PanelID { return "dist" }

func (inst distPanel) Channels() []ChannelSpec {
	return []ChannelSpec{{ID: chMain, Required: true, Label: "distributions"}}
}

func (inst distPanel) AcceptForChannel(ch ChannelID, schema *arrow.Schema, sig SignalEnvI) (claim ChannelClaim, reason string) {
	if schema == nil {
		reason = "Run a query to see distributions."
		return
	}
	k, reason := resolveDistColumns(schema)
	if reason != "" {
		return
	}
	k.selRow, _ = readSelection(sig)
	claim = k
	return
}

func (inst distPanel) Render(filled map[ChannelID]ChannelResult, emit SignalEmitterI) {
	main := filled[chMain]
	k, ok := main.Claim.(distClaim)
	if !ok {
		return
	}
	inst.driver.render(main.Rec, main.Rec.Schema(), k, emit)
}

// resolveDistColumns applies the ADR-0161 §SD1 contract to a schema. Pure and
// schema-only; every reject carries the reason the pane paints in place.
func resolveDistColumns(schema *arrow.Schema) (k distClaim, reason string) {
	k = distClaim{seriesCol: -1, nCol: -1, psCol: -1, qsCol: -1, nNullCol: -1,
		xMinCol: -1, xMaxCol: -1, meanCol: -1, sdCol: -1, skewCol: -1, kurtCol: -1,
		histLoCol: -1, histHiCol: -1, histWCol: -1, estimatorCol: -1, selRow: -1}
	grids := map[string]*int{distsql.ColPs: &k.psCol, distsql.ColQs: &k.qsCol,
		distsql.ColHistLo: &k.histLoCol, distsql.ColHistHi: &k.histHiCol, distsql.ColHistW: &k.histWCol}
	scalars := map[string]*int{distsql.ColXMin: &k.xMinCol, distsql.ColXMax: &k.xMaxCol,
		distsql.ColMean: &k.meanCol, distsql.ColSd: &k.sdCol, distsql.ColSkew: &k.skewCol, distsql.ColKurt: &k.kurtCol}
	for ci, f := range schema.Fields() {
		// Matched on the gloss label (pathColumnLabel), so a glossed column —
		// `qs@gloss/bytes` — is still the contract's `qs`.
		name := pathColumnLabel(f.Name)
		switch {
		case name == distsql.ColSeries:
			k.seriesCol = ci
		case name == distsql.ColN:
			if !isKanbanCountType(f.Type) {
				return k, fmt.Sprintf("Column `%s` must be an integer count; it is %s. count(col) yields one.", distsql.ColN, f.Type)
			}
			k.nCol = ci
		case name == distsql.ColNNull:
			if isKanbanCountType(f.Type) {
				k.nNullCol = ci
			}
		case name == distsql.ColEstimator:
			k.estimatorCol = ci
		default:
			if dst, isGrid := grids[name]; isGrid {
				if !isFloatListType(f.Type) {
					return k, fmt.Sprintf("Column `%s` must be Array(Float64); it is %s.", name, f.Type)
				}
				*dst = ci
				continue
			}
			if dst, isScalar := scalars[name]; isScalar {
				*dst = ci
			}
		}
	}
	if reason = distFormat.reject(chMain, schema); reason != "" {
		return k, reason
	}
	histPresent := 0
	for _, ci := range []int{k.histLoCol, k.histHiCol, k.histWCol} {
		if ci >= 0 {
			histPresent++
		}
	}
	if histPresent != 0 && histPresent != 3 {
		return k, fmt.Sprintf("The histogram triplet is all-or-none: name `%s`, `%s` and `%s` together.",
			distsql.ColHistLo, distsql.ColHistHi, distsql.ColHistW)
	}
	return k, ""
}

func isFloatListType(dt arrow.DataType) bool {
	switch t := dt.(type) {
	case *arrow.ListType:
		return isFloatScalarType(t.Elem())
	case *arrow.LargeListType:
		return isFloatScalarType(t.Elem())
	case *arrow.FixedSizeListType:
		return isFloatScalarType(t.Elem())
	}
	return false
}

func isFloatScalarType(dt arrow.DataType) bool {
	return dt.ID() == arrow.FLOAT64 || dt.ID() == arrow.FLOAT32
}

// distListFloats reads one Array(Float*) cell as []float64.
func distListFloats(col arrow.Array, row int64) (out []float64, ok bool) {
	if row < 0 || int(row) >= col.Len() || col.IsNull(int(row)) {
		return nil, false
	}
	var vals arrow.Array
	var start, end int64
	switch a := col.(type) {
	case *array.List:
		start, end = a.ValueOffsets(int(row))
		vals = a.ListValues()
	case *array.LargeList:
		start, end = a.ValueOffsets(int(row))
		vals = a.ListValues()
	case *array.FixedSizeList:
		start, end = a.ValueOffsets(int(row))
		vals = a.ListValues()
	default:
		return nil, false
	}
	out = make([]float64, 0, end-start)
	switch v := vals.(type) {
	case *array.Float64:
		for i := start; i < end; i++ {
			out = append(out, v.Value(int(i)))
		}
	case *array.Float32:
		for i := start; i < end; i++ {
			out = append(out, float64(v.Value(int(i))))
		}
	default:
		return nil, false
	}
	return out, true
}

// render folds the result (cached), draws the honesty line, the view and
// series selectors, and the active view; publishes chip clicks as the shared
// selection.
func (inst *DistDriver) render(rec arrow.RecordBatch, schema *arrow.Schema, k distClaim, emit SignalEmitterI) {
	inst.rebuild(rec, schema, k)
	if inst.foldErr != "" {
		for rt := range c.RichTextLabel(inst.foldErr) {
			rt.Small().Weak()
		}
		return
	}
	if len(inst.series) == 0 {
		for rt := range c.RichTextLabel("The query returned no rows, so there is no distribution to draw.") {
			rt.Small().Weak()
		}
		return
	}
	// Follow the shared selection: the selected series is also the shift
	// baseline, so the rest of the dock and this panel agree on focus.
	if k.selRow >= 0 && k.selRow < int64(len(inst.series)) {
		inst.selected = int(k.selRow)
	}
	if inst.selected >= len(inst.series) {
		inst.selected = 0
	}

	dens := styletokens.ActiveDensity()
	for range c.HoverText(inst.statusHover()).KeepIter() {
		status := inst.statusLine()
		if inst.paneW > 0 && implot.Elide(status, inst.paneW, distStatusFont) != status {
			status = inst.statusLineShort()
		}
		c.Label(status).Send()
	}
	c.AddSpace(styletokens.GapInline(dens))
	inst.renderSelectors(emit, k)
	c.AddSpace(styletokens.GapItems(dens))

	// Seq-keyed pane probe, window-unique through the instance's id stack (one
	// frame behind). NOT CaptureAvailableSize: one process-wide slot the
	// frame's last capture wins, and play's Detail pane renders after every
	// body tab — so with a temporal row selected the plot was drawn at the
	// width of the narrow side column.
	//
	// Emitted HERE, after the chrome above the plot and before the plot
	// itself: the rect is the room left for the NEXT widget, so a probe placed
	// after the plot would size the plot against its own output.
	if availW, availH, ok := c.CapturePaneSize(inst.ids.PrepareHighEntropy(distPaneProbeSalt).Derive()); ok {
		inst.paneW, inst.paneH = availW, availH
	}
	w := float32(distPlotMinW)
	if inst.paneW > distPlotMinW {
		w = inst.paneW - inst.wheel.slack(distPaneSlack)
	}
	// One view is drawn at a time, so all four take the same box.
	h := inst.plotHeight()
	inst.readoutW = w
	if inst.paneW > 0 {
		inst.readoutW = min(w, inst.paneW)
	}
	inst.readout = inst.idleReadout()
	picked := -1
	switch inst.drawnView() {
	case 1:
		inst.renderShift(w, h)
	case 2:
		picked = inst.renderBoxen(w, h)
	case 3:
		inst.renderHistogram(w, h)
	default:
		picked = inst.renderEcdf(w, h)
	}
	// One line whatever it says, so that the plot above keeps its place.
	c.LabelAtoms(c.Atoms().BeginRichText(inst.readout).Small().End().Keep()).Truncate().Send()
	if picked >= 0 {
		inst.selectSeries(picked, emit, k)
	}
}

// selectSeries makes series i the selected one, through the shared selection.
func (inst *DistDriver) selectSeries(i int, emit SignalEmitterI, k distClaim) {
	inst.selected = i
	// deferred: the pane writes the selection from inside the frame as the
	// pane's writer, not through set_signal as the person's gesture
	// (ADR-0270, update of 2026-10-05).
	if int64(i) != k.selRow {
		emit.Emit(signalSelection, int64(i))
	}
}

// drawnView is the chosen view, or the ECDF while the fold does not admit
// that one. The choice itself is kept, so it is back with the next result
// that admits it.
func (inst *DistDriver) drawnView() (view int) {
	if len(inst.series) > 0 && !distViewAvailability(len(inst.series), inst.sharedGrid, inst.haveHist)[inst.view].Available {
		return 0
	}
	return inst.view
}

// plotHeight is the plot box's height: the preferred one, or the pane when the
// pane is shorter, less the line that reads it. A box taller than its pane is clipped at the bottom, taking
// the x tick labels with it (see distPlotHeight).
func (inst *DistDriver) plotHeight() (h float32) {
	h = distPlotHeight
	if inst.paneH > 0 {
		h = min(h, inst.paneH-distPaneSlack-distReadoutH)
	}
	return max(h, distPlotMinH)
}

// renderSelectors draws the view buttons with how the view is read, and the
// series chips, which are also the legend: a chip's dot is its curve's colour.
// A click on one publishes the row selection (the baseline follows it).
func (inst *DistDriver) renderSelectors(emit SignalEmitterI, k distClaim) {
	drawn := inst.drawnView()
	if !inst.bare {
		for range c.Horizontal().KeepIter() {
			view := drawn
			views := selector.Segmented(inst.ids, "view", &view)
			for i, opt := range distViewAvailability(len(inst.series), inst.sharedGrid, inst.haveHist) {
				if opt.Available {
					views = views.OptionIcon(i, "", distViewLabels[i], distViewCaptions[i])
				}
			}
			if views.SendResp() {
				// Through set_dist_options (ADR-0270 §SD6).
				inst.requestOptions(SetDistOptionsArgs{View: &distViewNames[view]})
			}
			c.LabelAtoms(c.Atoms().BeginRichText(inst.caption(drawn)).Small().Weak().End().Keep()).Truncate().Send()
		}
	}
	// Wrapped: a row of many series would otherwise widen the pane, and the
	// plot under it with it.
	inst.hot = -1
	chipW := float32(math.Inf(1))
	if inst.paneW > 0 {
		// Many long names would take the pane from the plot: past what two rows
		// hold, a name is cut and the chip's hover has the whole of it.
		chipW = max(2*inst.paneW/float32(len(inst.series))-distChipChrome, distChipMinText)
	}
	for range c.HorizontalWrapped().KeepIter() {
		if drawn == 1 {
			c.Label("Compare with").Send()
		}
		for i := range inst.series {
			s := &inst.series[i]
			if inst.static {
				c.LabelAtoms(c.Atoms().
					BeginRichTextColored(distSeriesColor(i), color.Transparent, "● ").Size(10).End().Text(implot.Elide(s.short, chipW, 13)).Keep()).Send()
				continue
			}
			for range c.IdScope(inst.ids.PrepareSeq(uint64(0xd200 + i))) {
				resp := c.Button(inst.ids.PrepareStr("chip"), c.Atoms().
					BeginRichTextColored(distSeriesColor(i), color.Transparent, "● ").Size(10).End().Text(implot.Elide(s.short, chipW, 13)).Keep()).
					Selected(i == inst.selected).FrameWhenInactive(false).Frame(true).
					HoverText(s.chipHover()).SendResp()
				if resp.HasHovered() {
					inst.hot = i
				}
				if resp.HasPrimaryClicked() {
					inst.selectSeries(i, emit, k)
				}
			}
		}
	}
}

// distViewLabels is the view buttons' text, in distViewNames order.
var distViewLabels = []string{"ECDF", "Shift", "Boxen", "Histogram"}

func (inst *distSeries) chipHover() string {
	n := humanize.Comma(inst.n) + " values"
	if inst.nNull > 0 {
		n += " and " + humanize.Comma(inst.nNull) + " nulls"
	}
	return inst.label + ": " + n + ".\nClick to select it. Shift compares the others with the selected series."
}

// distFitKey is what a view's axes are fitted for. A new result or another
// baseline is fitted anew; what the person zoomed to stays while neither
// changes.
type distFitKey struct {
	gen  uint64
	base int
}

// distWindow is the part of the value axis a view is fitted to, and all there
// is on it. cut says that the part is short enough of the whole for the rest
// to be left out.
type distWindow struct {
	lo, hi         float64
	fullLo, fullHi float64
	cut            bool
}

// fitAxes fits the axes of a view that shows something new. Where a few far
// values would take most of the value axis, it fits that axis to the window
// instead, and the caption says so until all is in view, which a double-click
// on the plot does. value is the axis the values are on, and olo and ohi the
// range of the other.
func (inst *DistDriver) fitAxes(p *implot.Plot, view int, value implot.AxisE, win distWindow, olo, ohi float64) {
	key := distFitKey{gen: inst.foldGen}
	if view == 1 {
		key.base = inst.selected
	}
	if inst.fitted[view] == key {
		if a, b, ok := p.AxisLimits(value); ok && a <= win.fullLo && b >= win.fullHi {
			inst.cut[view] = false
		}
		return
	}
	inst.fitted[view], inst.cut[view] = key, win.cut
	if !win.cut {
		p.FitNext()
		return
	}
	other := implot.AxisX1
	if value == implot.AxisX1 {
		other = implot.AxisY1
	}
	p.SetupAxisLimits(value, win.lo, win.hi, implot.CondAlways)
	p.SetupAxisLimits(other, olo, ohi, implot.CondAlways)
}

const (
	// distBodyMinShare is the share of the value axis the middle half of a
	// series has to take for its body to be readable.
	distBodyMinShare = 1.0 / 15
	// distCutMinGain is how much narrower the axis has to become for leaving
	// the tails out to be worth it.
	distCutMinGain = 2
)

// distTailLadder is what may be left out on each side of a long-tailed series,
// tried in turn until its body is readable.
var distTailLadder = []float64{0, 0.001, 0.01, 0.025, 0.05}

// distValueWindow is the window in which the body of every series can be read.
func distValueWindow(series []distSeries) (win distWindow) {
	win = distWindow{lo: math.Inf(1), hi: math.Inf(-1), fullLo: math.Inf(1), fullHi: math.Inf(-1)}
	for i := range series {
		s := &series[i]
		o, err := distsql.NewGridOracle(s.ps, s.qs, s.n)
		if err != nil {
			continue
		}
		body := o.Quantile(0.75) - o.Quantile(0.25)
		a, b := s.qs[0], s.qs[len(s.qs)-1]
		win.fullLo, win.fullHi = min(win.fullLo, a), max(win.fullHi, b)
		for _, p := range distTailLadder {
			a, b = o.Quantile(p), o.Quantile(1-p)
			if body <= 0 || body >= distBodyMinShare*(b-a) {
				break
			}
		}
		win.lo, win.hi = min(win.lo, a), max(win.hi, b)
	}
	return win.settled(0.02)
}

// distShiftWindow is the window of the differences and their bands over the
// middle 90% of the levels.
func distShiftWindow(curves []distShiftCurve) (win distWindow) {
	for k := range curves {
		cv := &curves[k]
		for j, p := range cv.ps {
			for _, v := range [3]float64{cv.delta[j], cv.lo[j], cv.hi[j]} {
				if math.IsNaN(v) {
					continue
				}
				win.fullLo, win.fullHi = min(win.fullLo, v), max(win.fullHi, v)
				if p >= 0.05 && p <= 0.95 {
					win.lo, win.hi = min(win.lo, v), max(win.hi, v)
				}
			}
		}
	}
	return win.settled(0.05)
}

// settled decides whether the window is worth cutting to, and gives it a margin.
func (inst distWindow) settled(margin float64) distWindow {
	inst.cut = inst.hi > inst.lo && inst.fullHi-inst.fullLo >= distCutMinGain*(inst.hi-inst.lo)
	m := margin * (inst.hi - inst.lo)
	inst.lo, inst.hi = inst.lo-m, inst.hi+m
	return inst
}

// caption says how the drawn view is read, or that it does not show all.
func (inst *DistDriver) caption(view int) string {
	if inst.cut[view] {
		return "The far tails are outside the view. Double-click the plot to see all values."
	}
	return distViewCaptions[view]
}

// valueAxisTitle is the title of the axis the values are on.
func (inst *DistDriver) valueAxisTitle() string {
	return cmp.Or(inst.valueTitle, "value")
}

// axisTitle is the title of an axis of a plot h high, if it has room for one.
func axisTitle(title string, h float32) string {
	if h < distTitledPlotH {
		return ""
	}
	return title
}

// drawOrder is the series back to front: the selected one and the one whose
// chip is hovered lie on top.
func (inst *DistDriver) drawOrder() (order []int) {
	order = make([]int, 0, len(inst.series))
	for i := range inst.series {
		if i != inst.selected && i != inst.hot {
			order = append(order, i)
		}
	}
	if inst.selected < len(inst.series) {
		order = append(order, inst.selected)
	}
	if inst.hot >= 0 && inst.hot != inst.selected {
		order = append(order, inst.hot)
	}
	return
}

// strokeWidth tells the selected and the hovered series from the others.
func (inst *DistDriver) strokeWidth(i int) float32 {
	if len(inst.series) > 1 && (i == inst.selected || i == inst.hot) {
		return 2.6
	}
	return 1.4
}

func (inst *DistDriver) renderEcdf(w float32, h float32) (picked int) {
	picked = -1
	for p := range implot.Scoped(inst.ids, "##play-dist-ecdf", w, h) {
		inst.wheel.apply(p)
		inst.fitAxes(p, 0, implot.AxisX1, distValueWindow(inst.series), 0, 1)
		p.SetupAxisNotation(implot.AxisX1, inst.valueGloss.notation())
		p.SetupAxisNotation(implot.AxisY1, finddivisions.NotatorFunc(distPercentTick))
		p.SetupAxes(axisTitle(inst.valueAxisTitle(), h), axisTitle("at or below", h), implot.AxisFlagsNone, implot.AxisFlagsNone)
		p.NoLegend().NoMouseText()
		p.IncludeY(0)
		p.IncludeY(1)
		for _, i := range inst.drawOrder() {
			s := &inst.series[i]
			if len(s.qs) == 0 {
				continue
			}
			if s.degenerate() {
				// All the values are one: the curve is a single step there.
				p.SetNextColor(distSeriesColor(i).Literal()).SetNextWeight(inst.strokeWidth(i))
				p.Line("", []float64{s.qs[0], s.qs[0]}, []float64{0, 1})
				continue
			}
			in := ecdf.Input{
				Style: ecdf.Style{SeriesName: s.label, EcdfStroke: distSeriesColor(i), EcdfStrokeWidth: inst.strokeWidth(i), Alpha: distBandAlpha},
				Xs:    s.qs, FnAt: s.ps, N: int(s.n),
				Band: ecdf.BandNone,
			}
			if len(inst.series) <= distMaxBandsAll || i == inst.selected {
				in.BandFill = distSeriesFill(i)
				in.Band = ecdf.BandPreview
			}
			_ = ecdf.Paint(p, in)
		}
		if x, y, ok := p.HoverPlotPos(); ok {
			inst.readout = inst.ecdfReadout(x, y)
			marks := make([]distMark, 0, len(inst.series))
			for i := range inst.series {
				if !inst.series[i].degenerate() {
					marks = append(marks, distMark{i, inst.series[i].shareAt(x)})
				}
			}
			drawDistGuide(p, x, marks)
		}
		if x, y, ok := p.Clicked(); ok {
			picked = inst.curveAt(p, x, y, w, h)
		}
	}
	return
}

// curveAt is the series whose ECDF passes within distPickPx of (x, y), or -1.
// The distance is taken along both axes, so that a steep stretch is as easy to
// hit as a flat one.
func (inst *DistDriver) curveAt(p *implot.Plot, x, y float64, w, h float32) (best int) {
	best = -1
	x0, x1, okX := p.AxisLimits(implot.AxisX1)
	y0, y1, okY := p.AxisLimits(implot.AxisY1)
	if !okX || !okY || x1 <= x0 || y1 <= y0 {
		return
	}
	least := float64(distPickPx)
	for i := range inst.series {
		s := &inst.series[i]
		o, err := distsql.NewGridOracle(s.ps, s.qs, s.n)
		if err != nil {
			continue
		}
		dy := math.Abs(o.CDF(x)-y) / (y1 - y0) * float64(h)
		dx := math.Abs(o.Quantile(y)-x) / (x1 - x0) * float64(w)
		if d := min(dx, dy); d < least {
			best, least = i, d
		}
	}
	return
}

// distMark is a point of a series at the guide.
type distMark struct {
	series int
	y      float64
}

// drawDistGuide draws the vertical line the readout is taken at, with a dot
// where it meets each curve.
func drawDistGuide(p *implot.Plot, x float64, marks []distMark) {
	p.Custom("", func(d implot.DrawCtx) {
		px := d.T.PxX(x)
		c.PaintLine(px, d.AreaY, px, d.AreaY+d.AreaH, color.Hex(styletokens.NeutralTextSecondary.AsHex()), styletokens.StrokeHair).Send()
		for _, m := range marks {
			if math.IsNaN(m.y) {
				continue
			}
			c.PaintCircleFilled(px, d.T.PxY(m.y), 4.5, color.Hex(styletokens.NeutralBgSurface.AsHex())).Send()
			c.PaintCircleFilled(px, d.T.PxY(m.y), 3.5, distSeriesColor(m.series)).Send()
		}
	})
}

// renderShift draws Δ(p) = Q_s(p) − Q_baseline(p) per non-baseline series,
// with the conservative α/2+α/2 combined band (ADR-0161 §SD5) built by
// inverting each series' DKW F-band through its grid oracle. Where that band
// has no bound the fill runs to the edge of the plot.
func (inst *DistDriver) renderShift(w float32, h float32) {
	base := &inst.series[inst.selected]
	curves := inst.shiftCurves()
	for p := range implot.Scoped(inst.ids, "##play-dist-shift", w, h) {
		inst.wheel.apply(p)
		inst.fitAxes(p, 1, implot.AxisY1, distShiftWindow(curves), 0, 1)
		p.SetupAxisNotation(implot.AxisX1, finddivisions.NotatorFunc(distPercentTick))
		p.SetupAxisNotation(implot.AxisY1, inst.valueGloss.notation())
		p.SetupAxes(axisTitle("quantile", h), axisTitle(implot.Elide("difference to "+base.short, 0.7*h, 13), h), implot.AxisFlagsNone, implot.AxisFlagsNone)
		p.NoLegend().NoMouseText()
		p.IncludeX(0)
		p.IncludeX(1)
		for k := range curves {
			cv := &curves[k]
			if len(curves) > distMaxBandsAll && cv.series != inst.hot {
				continue
			}
			col := distSeriesColor(cv.series).Literal()
			label := inst.series[cv.series].label
			// The missing bounds are NaN here, so the fill leaves their
			// segments out and the axis fits the bounds there are.
			p.SetNextColor(distBandFill(cv.series)).ShadedBetween(label, cv.ps, cv.lo, cv.hi)
			p.SetNextColor(col).Custom(label, func(d implot.DrawCtx) { drawOpenBand(d, cv.ps, cv.lo, cv.hi) })
		}
		// The selected series is the line at zero that the others are read
		// against, in its own colour and over the bands.
		p.SetNextColor(distSeriesColor(inst.selected).Literal()).SetNextWeight(inst.strokeWidth(inst.selected))
		p.InfLinesH(base.label, []float64{0})
		for k := range curves {
			cv := &curves[k]
			weight := float32(1.8)
			if cv.series == inst.hot {
				weight = 2.8
			}
			p.SetNextColor(distSeriesColor(cv.series).Literal()).SetNextWeight(weight)
			p.Line(inst.series[cv.series].label, cv.ps, cv.delta)
		}
		if x, y, ok := p.HoverPlotPos(); ok && len(curves) > 0 {
			level := min(max(x, base.ps[0]), base.ps[len(base.ps)-1])
			inst.readout = inst.shiftReadout(curves, level, y)
			marks := make([]distMark, 0, len(curves))
			for k := range curves {
				marks = append(marks, distMark{curves[k].series, curves[k].at(level)})
			}
			drawDistGuide(p, level, marks)
		}
	}
}

// distShiftCurve is one series against the baseline over the shared grid.
type distShiftCurve struct {
	series            int
	ps, delta, lo, hi []float64
	s, base           *distsql.GridOracle
	eps, epsBase      float64
}

// at is the difference at the level p, as the line is drawn there.
func (inst *distShiftCurve) at(p float64) float64 { return inst.s.Quantile(p) - inst.base.Quantile(p) }

// bandAt is the band at the level p; NaN where it is open.
func (inst *distShiftCurve) bandAt(p float64) (lo, hi float64) {
	return distShiftBound(p, inst.ps[0], inst.ps[len(inst.ps)-1], inst.s, inst.base, inst.eps, inst.epsBase)
}

// shiftCurves is every other series against the selected one. A constant
// series has a difference like any other, and is drawn.
func (inst *DistDriver) shiftCurves() (curves []distShiftCurve) {
	base := &inst.series[inst.selected]
	baseOracle, err := distsql.NewGridOracle(base.ps, base.qs, base.n)
	if err != nil {
		return
	}
	epsBase := distsql.DkwEpsilon(base.n, distBandAlpha/2)
	for i := range inst.series {
		s := &inst.series[i]
		if i == inst.selected {
			continue
		}
		o, oerr := distsql.NewGridOracle(s.ps, s.qs, s.n)
		if oerr != nil {
			continue
		}
		cv := distShiftCurve{series: i, ps: s.ps, delta: make([]float64, len(s.ps)), s: o, base: baseOracle,
			eps: distsql.DkwEpsilon(s.n, distBandAlpha/2), epsBase: epsBase}
		for j := range s.ps {
			cv.delta[j] = s.qs[j] - base.qs[j]
		}
		cv.lo, cv.hi = distShiftBand(s.ps, o, baseOracle, cv.eps, epsBase)
		curves = append(curves, cv)
	}
	return
}

// distShiftBand is the band on Q_s(p) − Q_base(p) at each level of ps.
func distShiftBand(ps []float64, s, base *distsql.GridOracle, eps, epsBase float64) (lo, hi []float64) {
	lo, hi = make([]float64, len(ps)), make([]float64, len(ps))
	for j, p := range ps {
		lo[j], hi[j] = distShiftBound(p, ps[0], ps[len(ps)-1], s, base, eps, epsBase)
	}
	return
}

// distShiftBound is the band on Q_s(p) − Q_base(p) at one level. A DKW band
// holds the quantile at p between the sample's at p−eps and at p+eps. At
// p−eps ≤ 0 or p+eps ≥ 1 the sample does not bound it at all, and past the ends
// of the grid, first and last, the bound is not known. Both are NaN here: the
// grid's end value in their place would draw the band narrowest where it is
// open.
func distShiftBound(p, first, last float64, s, base *distsql.GridOracle, eps, epsBase float64) (lo, hi float64) {
	at := func(o *distsql.GridOracle, q float64) float64 {
		if q < first || q > last {
			return math.NaN()
		}
		return o.Quantile(q)
	}
	return at(s, p-eps) - at(base, p+epsBase), at(s, p+eps) - at(base, p-epsBase)
}

// drawOpenBand fills the segments of a band that lack a bound at either end,
// up to the plot's edge on that side.
func drawOpenBand(d implot.DrawCtx, xs, lo, hi []float64) {
	fill := color.Hex((d.Color &^ 0xff) | distOpenBandAlpha)
	edge := func(a, b float64, open float32) (ya, yb float32) {
		if math.IsNaN(a) || math.IsNaN(b) {
			return open, open
		}
		return d.T.PxY(a), d.T.PxY(b)
	}
	for j := 1; j < len(xs); j++ {
		if !math.IsNaN(lo[j-1] + lo[j] + hi[j-1] + hi[j]) {
			continue
		}
		x0, x1 := d.T.PxX(xs[j-1]), d.T.PxX(xs[j])
		if x0 == x1 {
			continue // less than a pixel's worth: the painter cannot fill it
		}
		l0, l1 := edge(lo[j-1], lo[j], d.AreaY+d.AreaH)
		h0, h1 := edge(hi[j-1], hi[j], d.AreaY)
		c.PaintPolygonFilled([]float32{x0, x1, x1, x0}, []float32{l0, l1, h1, h0}, fill).Send()
	}
}

func (inst *DistDriver) renderBoxen(w float32, h float32) (picked int) {
	picked = -1
	n := len(inst.series)
	var ch boxenplot.Crosshair
	for p := range implot.Scoped(inst.ids, "##play-dist-boxen", w, h) {
		inst.wheel.apply(p)
		// Setup before the first item, or the plot locks it out and drops both
		// calls at log level — which leaves the categorical argument axis to the
		// default numeric locator, labelling the gaps between the columns.
		positions := make([]float64, 0, n)
		labels := make([]string, 0, n)
		// Room for the first and the last column, and for one or two of them
		// not to grow as wide as the pane.
		half := 0.5*float64(max(n, 3)) + 0.1
		center := 0.5 * float64(n-1)
		column := 0.8 * w / float32(2*half)
		for i := range inst.series {
			positions = append(positions, float64(i))
			labels = append(labels, implot.Elide(inst.series[i].short, column, 12))
		}
		if slices.Contains(labels, "") || hasDuplicate(labels) {
			// Cut to where they no longer tell the columns apart. The chips
			// have the columns' colours and order, and a hover names one.
			clear(labels)
		}
		inst.fitAxes(p, 2, implot.AxisY1, distValueWindow(inst.series), center-half, center+half)
		p.SetupAxisTicks(implot.AxisX1, positions, labels)
		p.SetupAxisNotation(implot.AxisY1, inst.valueGloss.notation())
		p.SetupAxes("", axisTitle(inst.valueAxisTitle(), h), implot.AxisFlagsNone, implot.AxisFlagsNone)
		p.NoLegend().NoMouseText()
		p.IncludeX(center - half)
		p.IncludeX(center + half)
		for i := range inst.series {
			s := &inst.series[i]
			if len(s.qs) == 0 {
				continue
			}
			if s.degenerate() {
				drawConstantColumn(p, float64(i), s.qs[0], distSeriesColor(i))
				continue
			}
			o, err := distsql.NewGridOracle(s.ps, s.qs, s.n)
			if err != nil {
				continue
			}
			levels := letterval.Levels(o, distsql.GridMaxDepth(s.ps, s.n))
			var extremes []float64
			if s.haveExtremes {
				extremes = []float64{s.xMin, s.xMax}
			}
			in := boxenplot.Input{
				Style: boxenplot.Style{SeriesName: s.label, Hue: distSeriesColor(i)}, Argument: float64(i), Levels: levels, Extremes: extremes,
				TailCount: letterval.BudgetFor(levels).Each, TailCountKnown: true,
				Name: s.short, N: s.n, Format: inst.valueGloss.text,
			}
			boxenplot.Paint(p, in)
			if at := boxenplot.At(p, in); at.Valid {
				ch = at
			}
		}
		boxenplot.PaintCrosshair(p, boxenplot.Style{}, ch)
		if x, _, ok := p.HoverPlotPos(); ok {
			if i := int(math.Round(x)); ch.Valid {
				inst.readout = ch.Sentence()
			} else if i >= 0 && i < n {
				inst.readout = inst.series[i].summaryText(inst.valueGloss.text, inst.readoutW)
			}
		}
		if x, _, ok := p.Clicked(); ok {
			if i := int(math.Round(x)); i >= 0 && i < n {
				picked = i
			}
		}
	}
	return
}

func hasDuplicate(labels []string) bool {
	seen := make(map[string]struct{}, len(labels))
	for _, l := range labels {
		seen[l] = struct{}{}
	}
	return len(seen) < len(labels)
}

// drawConstantColumn stands for a series all of whose quantiles are one value:
// a median with no boxes round it.
func drawConstantColumn(p *implot.Plot, x, y float64, col color.Color) {
	p.IncludeY(y)
	p.Custom("", func(d implot.DrawCtx) {
		c.PaintLine(d.T.PxX(x-0.3), d.T.PxY(y), d.T.PxX(x+0.3), d.T.PxY(y), col, 3).Send()
	})
}

// renderHistogram draws the optional server-side histogram triplet as a
// density step: the height is the bin's share of the weight over its width, so
// that bins of unequal width and series of unequal size compare by area
// (ADR-0161 §SD5).
func (inst *DistDriver) renderHistogram(w float32, h float32) {
	for p := range implot.Scoped(inst.ids, "##play-dist-hist", w, h) {
		inst.wheel.apply(p)
		inst.fitAxes(p, 3, implot.AxisX1, distWindow{}, 0, 0)
		p.SetupAxisNotation(implot.AxisX1, inst.valueGloss.notation())
		p.SetupAxes(axisTitle(inst.valueAxisTitle(), h), axisTitle("density", h), implot.AxisFlagsNone, implot.AxisFlagsNone)
		p.NoLegend().NoMouseText()
		for _, i := range inst.drawOrder() {
			s := &inst.series[i]
			lo, hi, wt := s.hist[0], s.hist[1], s.hist[2]
			total := distSum(wt)
			if len(lo) == 0 || !(total > 0) {
				continue
			}
			xs := make([]float64, 0, 2*len(lo))
			ys := make([]float64, 0, 2*len(lo))
			for b := range lo {
				d := wt[b] / total / (hi[b] - lo[b])
				xs = append(xs, lo[b], hi[b])
				ys = append(ys, d, d)
			}
			p.IncludeY(1.05 * slices.Max(ys)) // the tallest bin's outline is not the frame
			col := distSeriesColor(i).Literal()
			p.SetNextColor(distBandFill(i)).Shaded(s.label, xs, ys, 0)
			p.SetNextColor(col).SetNextWeight(inst.strokeWidth(i)).Line(s.label, xs, ys)
		}
		if x, _, ok := p.HoverPlotPos(); ok {
			inst.readout = inst.histReadout(x)
			drawDistGuide(p, x, nil)
		}
	}
}

// rebuild folds the result into the series model, keyed on (executed,
// schema). A row violating the grid rules rejects the whole result with the
// row named — the ADR's loud-reject contract at the data level.
func (inst *DistDriver) rebuild(rec arrow.RecordBatch, schema *arrow.Schema, k distClaim) {
	if inst.series != nil && schema == inst.forSchema && inst.pendingExecuted.Equal(inst.forExecuted) {
		return
	}
	inst.forSchema = schema
	inst.forExecuted = inst.pendingExecuted
	inst.foldGen++
	inst.foldErr = ""
	inst.truncated = 0

	rows := rec.NumRows()
	if rows > distMaxSeries {
		inst.truncated = rows - distMaxSeries
		rows = distMaxSeries
	}
	series := make([]distSeries, 0, rows)
	for row := int64(0); row < rows; row++ {
		s := distSeries{label: formatCell(rec, k.seriesCol, row)}
		if nv, ok := numericCellValue(rec.Column(k.nCol), row); ok {
			s.n = int64(nv)
		}
		var okPs, okQs bool
		s.ps, okPs = distListFloats(rec.Column(k.psCol), row)
		s.qs, okQs = distListFloats(rec.Column(k.qsCol), row)
		if !okPs || !okQs {
			inst.reject(row, s.label, "ps/qs cell is NULL or not a float array")
			return
		}
		if err := distsql.ValidateSeries(s.ps, s.qs); err != nil {
			inst.reject(row, s.label, err.Error())
			return
		}
		if k.nNullCol >= 0 {
			if nv, ok := numericCellValue(rec.Column(k.nNullCol), row); ok {
				s.nNull = int64(nv)
			}
		}
		if k.xMinCol >= 0 && k.xMaxCol >= 0 {
			lo, okLo := numericCellValue(rec.Column(k.xMinCol), row)
			hi, okHi := numericCellValue(rec.Column(k.xMaxCol), row)
			if okLo && okHi {
				s.xMin, s.xMax, s.haveExtremes = lo, hi, true
			}
		}
		if k.histLoCol >= 0 {
			lo, ok1 := distListFloats(rec.Column(k.histLoCol), row)
			hi, ok2 := distListFloats(rec.Column(k.histHiCol), row)
			wt, ok3 := distListFloats(rec.Column(k.histWCol), row)
			if ok1 && ok2 && ok3 {
				if err := distsql.ValidateHist(lo, hi, wt); err != nil {
					inst.reject(row, s.label, err.Error())
					return
				}
				s.hist = [3][]float64{lo, hi, wt}
			}
		}
		if k.estimatorCol >= 0 {
			s.estimator = formatCell(rec, k.estimatorCol, row)
		}
		series = append(series, s)
	}
	labels := make([]string, len(series))
	for i := range series {
		labels[i] = series[i].label
	}
	inst.valueTitle, labels = distShortLabels(labels)
	for i := range series {
		series[i].short = labels[i]
	}
	inst.series = series
	inst.sharedGrid = true
	inst.haveHist = len(series) > 0
	for i := range series {
		if !slices.Equal(series[i].ps, series[0].ps) {
			inst.sharedGrid = false
		}
		if len(series[i].hist[0]) == 0 {
			inst.haveHist = false
		}
	}
}

// reject records a data-level fold rejection; series stays non-nil so the
// cache key holds and the message does not re-fold every frame.
func (inst *DistDriver) reject(row int64, label, why string) {
	inst.series = []distSeries{}
	inst.foldErr = fmt.Sprintf("Row %s (series %q) violates the distribution contract: %s. The panel draws nothing until every row is valid.",
		humanize.Comma(int64(row)), label, why)
}

func distSeriesColor(i int) color.Color {
	return color.Hex(styletokens.QualitativeCycle(i).AsHex())
}

// distBandFill is the series colour as translucent as implot shades by itself,
// which an override replaces.
func distBandFill(i int) uint32 {
	return distSeriesColor(i).Literal()&^0xff | distOpenBandAlpha
}

// distSeriesFill is the band fill: the series colour at low alpha.
func distSeriesFill(i int) color.Color {
	return color.Hex((styletokens.QualitativeCycle(i).AsHex() &^ 0xff) | 0x30)
}

// renderDistTab is the dock-tab entry (spec.Render): frame plumbing around
// the PanelI dispatch, mirroring the Kanban tab minus its lanes channel.
func (inst *PlayApp) renderDistTab(rec arrow.RecordBatch, schema *arrow.Schema, loading bool, err error, executed time.Time) {
	inst.renderGuideReturn(distPaneId)
	if loading && rec == nil {
		inst.renderResultsLoading()
		return
	}
	if err != nil && rec == nil {
		inst.renderResultsFailed()
		return
	}
	panel := distPanel{driver: inst.distDriver}
	if rec == nil {
		inst.renderPaneReject(panel, "", nil, nil)
		return
	}

	d := inst.distDriver
	d.noteExecuted(executed)
	d.valueGloss = inst.amountGlossOf(&d.glossRes, schema, distsql.ColQs)
	inputs := map[ChannelID]channelInput{
		chMain: {node: inst.resolvedTabNode("dist"), rec: rec, schema: schema, sig: inst.frameSig},
	}
	if reject := dispatchPanel(panel, inputs, inst.sigEmit); reject != "" {
		inst.renderPaneReject(panel, reject, inputs, schema)
	}
}
