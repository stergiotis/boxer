package play

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/math/numerical/density2d"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colorscale"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// play_chart_panel.go is the ADR-0172 Chart dock tab: the plain chart play had
// no carrier for. Series draws a value against a TIME axis, Distribution a
// quantile contract, Projection an embedding — none of them draws a category
// against a count, or a number against a number, or a two-key grid against a
// third value, which is what an ordinary GROUP BY produces.
//
// The claim is NAMED columns (ADR-0122 §SD1), bare, and it has two readings
// discriminated by whether a numeric `z` is present (§SD1):
//
//   - LANES — `x` plus every other numeric column, each one a series whose
//     legend label IS its column name; an optional `series` column splits the
//     rows into groups. Both the wide idiom (a GROUP BY with several
//     aggregates) and the long one (a GROUP BY with a grouping key) reach a
//     result directly, and neither converts to the other in a line of SQL.
//     `x` is OPTIONAL here: with no `x` column the rows are numbered 1, 2, 3 …
//     in the order the query returned them (§SD2), which is the one order a
//     result always has.
//   - GRID — `x`, `y` and `z`: one row per cell, drawn as a heatmap over the
//     distinct keys. Both keys must be real columns — a row number cannot
//     stand in for one, since it would put every row in its own column.
//
// The names are claimed BY NAME, not by type: `series` is never a lane even
// when it is numeric, and neither is `x`. A column named `y` is an ordinary
// lane in the lanes reading, which is what makes `SELECT a AS x, b AS y` draw
// with no ceremony at all.
//
// What the panel refuses to do carries as much weight as what it draws. It
// never fills a hole: a NULL becomes NaN, and the port already breaks the
// polyline at NaN, skips the marker and skips the bar (ADR-0163 §SD2's rule,
// inherited). It never invents a cell: a repeated (x, y) pair rejects the
// whole result rather than letting last-write-wins fabricate a matrix. And it
// never sorts a categorical axis: the query's row order is the only order a
// string has (§SD2).

// The claimed column names (§SD1). Everything else numeric is a lane.
const (
	chartColX      = "x"
	chartColY      = "y"
	chartColZ      = "z"
	chartColSeries = "series"
	// chartColLabel names each point of the lanes reading: under Line and
	// Scatter the text is drawn beside the point and shown on hover.
	chartColLabel = "label"
	// chartColTip adds text to each point's hover, below its values.
	chartColTip = "tip"
	// chartColLo and chartColHi bound each point's range under the Range
	// mark: a whisker from lo to hi through the point's value.
	chartColLo = "lo"
	chartColHi = "hi"
)

const (
	// chartMaxRows bounds the fold. Rows past it are counted in the status
	// line rather than silently dropped — this panel truncates where the
	// Series tab decimates (ADR-0172 §SD6).
	chartMaxRows = 100_000
	// chartMaxSeries bounds the drawn (group × lane) pairs. Past two dozen
	// overlaid series a shared axis stops being readable, and the qualitative
	// palette has wrapped twice over.
	chartMaxSeries = 24
	// chartMaxCells bounds the grid. Unlike the row cap this one REJECTS
	// rather than truncates: half a heatmap is not a smaller heatmap.
	chartMaxCells = 40_000
	// chartMaxTickLabels is the most categorical ticks worth labelling; past
	// it the labels overplot into an unreadable band, so they are dropped and
	// the status line says so.
	chartMaxTickLabels = 40
	// chartClickTol is the selection radius as a fraction of the viewport,
	// measured in axis-normalised space so it means the same at any zoom.
	chartClickTol = 0.05
	// chartFitMargin pads the auto-fit by this fraction of each axis's data
	// span. The port fits tight, as upstream does, which puts the extreme
	// sample exactly ON the plot border — a scatter marker there is drawn
	// half outside, and the tallest bar merges into the frame. The margin
	// goes through IncludeX/IncludeY rather than pinned limits, so a
	// double-click refit and a legend toggle still take the ordinary path.
	chartFitMargin = 0.05
	// chartPlotHeight is the PREFERRED plot-box height; both dimensions follow
	// the pane when the pane is smaller.
	//
	// It used to be fixed, as it is in the Distribution and Series tabs, and
	// that is a bug those tabs share: a box taller than its pane is clipped at
	// the BOTTOM, which is exactly where implot draws the x tick labels. In an
	// applet window (~900×660, and not resizable out of) a 380pt box in a
	// ~255pt pane lost every category label, and the part of the y range below
	// the clip read as missing bars — a top-N ranking looked like it had
	// dropped two thirds of its rows and moved its baseline. The pane's
	// ScrollArea does not save it either: implot captures the wheel while the
	// pointer is over the plot (ADR-0140), so the labels cannot be scrolled to
	// without first moving the pointer off the chart.
	chartPlotHeight = 380
	// chartCategoryRowH is the room a horizontal chart gives each category
	// down its left, so every tick label is drawn.
	chartCategoryRowH = 18
	chartPlotMinW     = 480
	// chartPaneSlack keeps the box off the pane's edge.
	chartPaneSlack = 8
	// chartColorbarH is the colorscale legend's box under a heatmap, tall
	// enough for the gradient AND its tick labels. The grid reading takes it
	// out of the plot rather than adding it below, so both readings occupy the
	// same vertical budget and the legend does not land under the fold.
	chartColorbarH = 44
	// chartColorbarMaxW keeps the legend visibly shorter than the plot it
	// annotates — a gradient the full width of a wide pane reads as a second
	// chart rather than as a key.
	chartColorbarMaxW = 640
)

// chartPlotMinH floors the box at the height below which implot clips its own
// x tick labels. There are TWO ways a pane-sized plot loses them and this is
// the second: a box taller than its pane is cut by the pane, and a box shorter
// than this is cut by its own canvas, because the gutters come out of the box
// height rather than sitting outside it. The original 80 was picked as "far
// below comfortable" without knowing where that second bound was; it happened
// to clear it. Reading it from the widget removes the coincidence.
//
// It is not a readability floor and must not be raised into one — a floor set
// where a chart stops being COMFORTABLE would overshoot a small pane and clip
// the labels this sizing exists to keep. Both axes are labelled here, the
// deeper gutter configuration: 76pt at the time of writing.
var chartPlotMinH = implot.MinBoxHeight(false, true, true, 1)

// chartPaneProbeSalt namespaces the pane probe's register slot; threading it
// through the instance id stack makes it window-unique, so two playgrounds
// size their own plot. NOT CaptureAvailableSize — that is one process-wide
// slot the frame's last capture wins (the Distribution tab's lesson).
const chartPaneProbeSalt uint64 = 0xc4a271e0b3d50001

// chartReadingE is which of §SD1's two readings a schema satisfied.
type chartReadingE uint8

const (
	chartReadingLanes chartReadingE = iota
	chartReadingGrid
)

// chartAxisE is how a key column projects onto an axis (§SD2).
type chartAxisE uint8

const (
	// chartAxisCategorical: distinct values in FIRST-APPEARANCE order take
	// positions 0, 1, 2, … A string has no intrinsic order, so the query's
	// ORDER BY is the only order it has and sorting would override the author.
	chartAxisCategorical chartAxisE = iota
	chartAxisNumeric
	chartAxisTemporal
	// chartAxisRow: there is NO `x` column, so the rows are numbered 1, 2, 3 …
	// ascending in the order the query returned them — the one order every
	// result has. It is 1-based because Detail names the same row `row 1 / N`,
	// so the number on the axis is the number a click leads to. When a `series`
	// column splits the rows the numbering restarts inside each group, which is
	// what makes the groups overlay on a shared abscissa the way a real key
	// would; the status line says so, because that alignment is positional and
	// not something the result measured.
	chartAxisRow
)

// chartMarkE is the drawn mark (§SD3). Which are offered is decided by the
// resolved types; which is picked is the reader's, seeded by the same types.
type chartMarkE uint8

const (
	chartMarkLine chartMarkE = iota
	chartMarkBar
	chartMarkScatter
	chartMarkHeatmap
	// chartMarkStacked draws one bar per x with the series stacked on it
	// (§SD4's update of 2026-12-07); offered from two series on.
	chartMarkStacked
	// chartMarkRange draws each point as a dot on a whisker from its `lo` to
	// its `hi`; offered, and the default, when the result carries both.
	chartMarkRange
	// chartMarkDensity renders numeric (x, y) clouds through viewport-adaptive
	// 2D histogram-equalized density shading (implot.DensityScatter), preventing
	// overplotting on large scatter results.
	chartMarkDensity
)

func (inst chartMarkE) String() (name string) {
	switch inst {
	case chartMarkBar:
		name = "Bar"
	case chartMarkScatter:
		name = "Scatter"
	case chartMarkHeatmap:
		name = "Heatmap"
	case chartMarkStacked:
		name = "Stacked"
	case chartMarkRange:
		name = "Range"
	case chartMarkDensity:
		name = "Density"
	default:
		name = "Line"
	}
	return
}

// chartClaim is the panel's channel claim: the reading, the resolved column
// indices (-1 when absent) and their axis kinds, plus the row to highlight
// from the selection signal.
type chartClaim struct {
	reading   chartReadingE
	xCol      int
	xAxis     chartAxisE
	yCol      int // grid reading only
	yAxis     chartAxisE
	zCol      int // grid reading only
	seriesCol int // lanes reading only; -1 when the result carries none
	labelCol  int // lanes reading only; -1 when the result carries none
	tipCol    int // lanes reading only; -1 when the result carries none
	loCol     int // lanes reading only; -1 when the result carries none
	hiCol     int // lanes reading only; -1 when the result carries none
	laneCols  []int
	selRow    int64
}

// chartLane is one drawn series of the lanes reading. barXs is xs shifted by
// the series' dodge offset, precomputed at fold time so a 100k-point bar chart
// does not reallocate every frame.
type chartLane struct {
	label string
	// name is the lane's column, which `chart_opts.step` may name in place
	// of its label.
	name      string
	xs, barXs []float64
	ys        []float64
	rows      []int64
	// rangeXs, rangeYs, rangeNeg and rangePos are the whiskers the Range
	// mark draws, one per point with a value, a `lo` and a `hi`: the
	// position, the value, and the reach below and above it. rangeHPos is
	// rangeXs, and hXs is xs, as a horizontal chart draws them.
	rangeXs, rangeYs, rangeNeg, rangePos, rangeHPos []float64
	hXs                                             []float64
	// rangeLo and rangeHi are each point's `lo` and `hi`, NaN where absent;
	// nil when the result carries no range.
	rangeLo, rangeHi []float64
	// labels is each point's `label` cell, "" for NULL; nil when the result
	// carries no `label` column. tipTexts is each point's `tip` cell, nil
	// without a `tip` column. tips is the hover text of each point with a
	// hover, built from tipXs, its `x` as the axis shows it; tipXs is built
	// once per fold, tips again when the axis titles change.
	labels   []string
	tipTexts []string
	tipXs    []string
	tips     []string
	// stackYs is the top of each point's segment under the Stacked mark, for
	// the hit test and the selection echo; NaN where the point draws nothing.
	stackYs []float64
	// hBarPos is barXs as a horizontal chart draws them (hpos): negated on a
	// categorical axis, the same slice otherwise.
	hBarPos []float64
	nulls   int
	// minY is what gates the log chip: +Inf when the lane carries no value at
	// all, which leaves the gate alone — there is nothing for a log axis to
	// drop.
	minY float64
	// stepXs and stepYs are the step line `chart_opts.step` draws, built on
	// first use: the points with a value, in x order, and the last value
	// again at the chart's last x.
	stepXs, stepYs []float64
	stepBuilt      bool
}

// chartGrid is the folded grid reading. values and rows are row-major in
// DISPLAY order — row 0 is the TOP, which is implot's Heatmap orientation
// contract, so the LAST y key is row 0. A hole is NaN in values and -1 in rows.
type chartGrid struct {
	xLabels, yLabels []string
	values           []float64
	rows             []int64
	nRows, nCols     int
	vmin, vmax       float64
	holes            int
}

// ChartDriver owns the Chart tab state: the folded model, its cache key, and
// the panel-local mark and scale choices.
type ChartDriver struct {
	ids *c.WidgetIdStack
	// wheel is where the plots leave the plain wheel: zooming the plot in
	// play's tab, scrolling the page in a notebook cell.
	wheel plotWheel

	reading   chartReadingE
	lanes     []chartLane
	grid      chartGrid
	catLabels []string // the categorical x axis's ticks, in position order
	// labelOrder is every labelled point in the result's row order, the
	// order labels are placed in; labelsCapped says there were more than
	// chartMaxLabelled, and none is drawn.
	labelOrder   []chartLabelRef
	labelsCapped bool
	// labelXs, labelYs and labelTexts are the frame's labels as PointLabels
	// takes them, refilled each frame: the legend's hidden set and the
	// orientation decide what is in them.
	labelXs, labelYs []float64
	labelTexts       []string
	// labelsLeft is the number of labelled points in view whose label the
	// last drawn frame had no room for; the status line says it.
	labelsLeft int32
	// hasRange says the result carries `lo` and `hi`, which offers Range;
	// hasLabels that it carries `label`.
	hasRange, hasLabels bool
	xName               string
	yName               string
	zName               string
	xAxis               chartAxisE
	xPerSeries          bool    // the implicit abscissa restarts inside each `series`
	barSlot             float64 // the x-slot width a grouped bar chart divides (§SD4)
	// The Stacked mark's layout: the distinct x values, and per lane its value
	// at each of them (NaN where it has none), as implot's BarGroups takes
	// them. stackLo and stackHi are the lowest and highest stack ends, which
	// the fit is computed from in place of the single values.
	stackPos         []float64
	hStackPos        []float64 // stackPos as a horizontal chart draws them (hpos)
	stackVals        [][]float64
	stackLo, stackHi float64
	logOK            bool // every value is strictly positive
	logXOK           bool // numeric x axis and every x is strictly positive
	// rangeLo and rangeHi are the lowest and highest whisker ends, which the
	// fit takes in only under the Range mark; rangeLogOK says every whisker
	// end is strictly positive, which a log axis then needs as well.
	// rangeSwapped counts the whiskers whose `lo` is above their `hi`.
	rangeLo, rangeHi float64
	rangeLogOK       bool
	rangeSwapped     int
	// The folded extents across every lane, which the fit margin is computed
	// from. Held on the driver rather than per lane because the margin is a
	// property of the plot, not of one series.
	xMin, xMax, yMin, yMax float64

	foldErr       string // data-level reject; whole-result, loud
	truncated     int64
	droppedSeries int
	points        int
	foldedOnce    bool
	// foldGen counts the folds, so get_chart's snapshot copies a fold once
	// (play_ops_chart.go).
	foldGen uint64

	forExecuted     time.Time
	forSchema       *arrow.Schema
	pendingExecuted time.Time

	mark    chartMarkE
	markSet bool // the reader picked; otherwise the default follows the data
	// optsMark is the mark the query's `chart_opts` names: the default in
	// place of the data's while the reader has not picked one. optsNotes say
	// why a value `chart_opts` names is not used.
	optsMark    chartMarkE
	optsMarkSet bool
	optsNotes   []string
	// horizontal lays the bar marks on their side: the x values down the
	// left, the values along the bottom. horizontalSet marks the reader's
	// pick (the box or set_chart_options); until then `chart_opts.orientation`
	// decides, and without it the bars stand upright.
	horizontal        bool
	horizontalSet     bool
	optsHorizontal    bool
	optsHorizontalSet bool
	// hzBox is the horizontal box's binding and hzShown the value it was
	// drawn with: the binding lands a frame later, so a difference between
	// the two is the person's click.
	hzBox, hzShown bool
	// refit fits the axes to the data once, for a host in which another
	// result is another picture, and the range a person zoomed the last one
	// to says nothing of it. Play keeps the range over a rerun.
	refit bool
	// drawnShape is the shape the plot last drew; a change refits the axes.
	drawnShape   chartShape
	drawnShapeOk bool
	// laneNotes is what the `chart_opts` lane reports in play's Chart tab: a
	// failure, or that it is still running.
	laneNotes []string
	// logScale is the reader's log pick and logSet marks that one was made
	// (the box or set_chart_options); until then `chart_opts.log` decides.
	// logBox and logShown are the box's binding and the value it was drawn
	// with, as hzBox and hzShown are. optsLogX enables a log position axis
	// when `chart_opts.log` names `x` or `xy`.
	logScale, logSet    bool
	optsLog, optsLogSet bool
	optsLogX            bool
	logBox, logShown    bool
	// optsStep is the series `chart_opts.step` names, drawn as step lines
	// under Line and Scatter; optsStepColor maps a stepped series name to
	// another series whose palette color it shares (`step = 'a=b'`).
	optsStep      []string
	optsStepColor map[string]string
	optsStepRaw   string
	// optsColors are the palette colors `chart_opts.colors` gives to series,
	// and optsColorNotes the entries of it that say no color.
	optsColors     []chartColorPick
	optsColorNotes []string
	optsColorsRaw  string
	// optsXTitle and optsYTitle are the axis titles `chart_opts.x_title` and
	// `chart_opts.y_title` name in place of the ones taken from the columns;
	// empty keeps those.
	optsXTitle, optsYTitle string
	// Explicit axis and colour bounds from chart_opts.
	optsXMin, optsXMax       float64
	optsXMinSet, optsXMaxSet bool
	optsYMin, optsYMax       float64
	optsYMinSet, optsYMaxSet bool
	optsZMin, optsZMax       float64
	optsZMinSet, optsZMaxSet bool
	// optsLegend overrides automatic legend placement when set.
	optsLegend     implot.LegendPlacementE
	optsLegendNone bool
	optsLegendSet  bool
	// optsYInt restricts the linear value axis to whole-number ticks.
	optsYInt bool
	// static omits the toolbar chips and the diagnostic status text: the
	// chart alone, as a notebook's page and its HTML export have it.
	static bool
	// tipsTitles are the axis titles the hover texts were last built with.
	tipsTitles [2]string
	// onOptions routes the mark chips through set_chart_options; nil applies
	// them directly (play_ops_chart.go).
	onOptions func(in SetChartOptionsArgs)

	// paneW/paneH is the last good answer from the pane probe. The probe
	// reports nothing on the frame a hidden tab comes back — and this tab is
	// Lazy — so sizing off the miss would flash the plot to its floor every
	// time the reader switches to it. The last good answer is held instead.
	paneW, paneH float32

	// cm is the heatmap's colormap, kept across folds so the colorscale legend
	// beside it stays bound to one Config (the widget's documented idiom); the
	// fold mutates its range in place.
	cm    *colormap.Config
	cbar  *colorscale.ColorScale
	cmLog bool

	// Flattened multi-lane density buffers cached by (foldGen, hiddenMask) so
	// chartMarkDensity stays zero-alloc across steady frames.
	densXs         []float64
	densYs         []float64
	densCats       []uint8
	densCatCols    []uint32
	densGen        uint64
	densHiddenMask uint64
	densVer        uint64
}

func NewChartDriver(ids *c.WidgetIdStack) (inst *ChartDriver) {
	return &ChartDriver{ids: ids, cm: colormap.NewConfig(colormap.Viridis8, 0, 1)}
}

func (inst *ChartDriver) noteExecuted(t time.Time) { inst.pendingExecuted = t }

// chartPanel is the PanelI face. Acceptance is schema-only and cheap — the
// duplicate-cell rule and the key interning need the data and run in the fold.
type chartPanel struct {
	driver *ChartDriver
}

func (inst chartPanel) ID() PanelID { return "chart" }

// chChartOpts is the chart's settings row: a member or CTE named chart_opts,
// with optional columns: `mark`, `orientation`, `log` (`true`/`y`/`x`/`xy`/`false`/`none`),
// `step` (comma-separated series, optional `name=color_source`), `x_title`, `y_title`,
// `x_min`, `x_max`, `y_min`, `y_max`, `z_min`, `z_max`, `legend` (`auto`/`inside`/`below`/`right`/`none`),
// `y_int`, and `colors` (comma-separated `series=n`, n a palette color from 1).
const chChartOpts ChannelID = "chart_opts"

// chartOptsNodeID is the CTE the channel binds to in play's Chart tab.
const chartOptsNodeID NodeID = "chart_opts"

// chartOptsClaim is the settings row's claim: the index of each column it
// reads, -1 when it has none.
type chartOptsClaim struct {
	markCol   int
	orientCol int
	logCol    int
	stepCol   int
	xTitleCol int
	yTitleCol int
	xMinCol   int
	xMaxCol   int
	yMinCol   int
	yMaxCol   int
	zMinCol   int
	zMaxCol   int
	legendCol int
	yIntCol   int
	colorsCol int
}

func noChartOptsClaim() chartOptsClaim {
	return chartOptsClaim{
		markCol: -1, orientCol: -1, logCol: -1, stepCol: -1, xTitleCol: -1, yTitleCol: -1,
		xMinCol: -1, xMaxCol: -1, yMinCol: -1, yMaxCol: -1, zMinCol: -1, zMaxCol: -1,
		legendCol: -1, yIntCol: -1, colorsCol: -1,
	}
}

func (inst chartPanel) Channels() []ChannelSpec {
	return []ChannelSpec{
		{ID: chMain, Required: true, Label: "chart"},
		{ID: chChartOpts, Required: false, Label: "chart_opts"},
	}
}

func (inst chartPanel) AcceptForChannel(ch ChannelID, schema *arrow.Schema, sig SignalEnvI) (claim ChannelClaim, reason string) {
	if ch == chChartOpts {
		// As graph_opts: the settings row is never refused for its shape; a
		// row without `mark` leaves the defaults alone.
		if schema == nil {
			return nil, "no chart_opts result"
		}
		oc := noChartOptsClaim()
		optCol := func(name string) int {
			if idx := schema.FieldIndices(name); len(idx) > 0 {
				return idx[0]
			}
			return -1
		}
		oc.markCol = optCol("mark")
		oc.orientCol = optCol("orientation")
		oc.logCol = optCol("log")
		oc.stepCol = optCol("step")
		oc.xTitleCol = optCol("x_title")
		oc.yTitleCol = optCol("y_title")
		oc.xMinCol = optCol("x_min")
		oc.xMaxCol = optCol("x_max")
		oc.yMinCol = optCol("y_min")
		oc.yMaxCol = optCol("y_max")
		oc.zMinCol = optCol("z_min")
		oc.zMaxCol = optCol("z_max")
		oc.legendCol = optCol("legend")
		oc.yIntCol = optCol("y_int")
		oc.colorsCol = optCol("colors")
		return oc, ""
	}
	if schema == nil {
		reason = "Run a query with at least one numeric column to draw a chart."
		return
	}
	k, reason := resolveChartColumns(schema)
	if reason != "" {
		return
	}
	k.selRow, _ = readSelection(sig)
	claim = k
	return
}

func (inst chartPanel) Render(filled map[ChannelID]ChannelResult, emit SignalEmitterI) {
	main := filled[chMain]
	k, ok := main.Claim.(chartClaim)
	if !ok {
		return
	}
	opts := filled[chChartOpts]
	oc, hasOpts := opts.Claim.(chartOptsClaim)
	if !hasOpts {
		oc = noChartOptsClaim()
	}
	inst.driver.readOpts(opts.Rec, oc)
	inst.driver.render(main.Rec, main.Rec.Schema(), k, emit)
}

// readOpts takes the defaults from the settings row's first row. A value
// outside a column's vocabulary is kept as a note for the status line, and the
// default stays in charge.
func (inst *ChartDriver) readOpts(rec arrow.RecordBatch, oc chartOptsClaim) {
	inst.optsMarkSet, inst.optsHorizontalSet, inst.optsLogSet, inst.optsNotes = false, false, false, nil
	inst.optsLog, inst.optsLogX = false, false
	inst.optsXTitle, inst.optsYTitle = "", ""
	inst.optsXMinSet, inst.optsXMaxSet = false, false
	inst.optsYMinSet, inst.optsYMaxSet = false, false
	inst.optsZMinSet, inst.optsZMaxSet = false, false
	inst.optsLegend, inst.optsLegendNone, inst.optsLegendSet = implot.LegendInside, false, false
	inst.optsYInt = false
	if rec == nil || rec.NumRows() == 0 || oc.stepCol < 0 {
		inst.optsStep, inst.optsStepColor, inst.optsStepRaw = nil, nil, ""
	}
	if rec == nil || rec.NumRows() == 0 || oc.colorsCol < 0 {
		inst.optsColors, inst.optsColorNotes, inst.optsColorsRaw = nil, nil, ""
	}
	if rec == nil || rec.NumRows() == 0 {
		return
	}
	if oc.colorsCol >= 0 {
		if raw := chartKeyLabel(rec, oc.colorsCol, 0); raw != inst.optsColorsRaw {
			inst.optsColorsRaw = raw
			inst.optsColors, inst.optsColorNotes = parseChartColors(raw)
		}
		inst.optsNotes = append(inst.optsNotes, inst.optsColorNotes...)
	}
	if oc.xTitleCol >= 0 {
		inst.optsXTitle = strings.TrimSpace(chartKeyLabel(rec, oc.xTitleCol, 0))
	}
	if oc.yTitleCol >= 0 {
		inst.optsYTitle = strings.TrimSpace(chartKeyLabel(rec, oc.yTitleCol, 0))
	}
	if oc.stepCol >= 0 {
		if raw := chartKeyLabel(rec, oc.stepCol, 0); raw != inst.optsStepRaw || inst.optsStep == nil {
			inst.optsStepRaw, inst.optsStep, inst.optsStepColor = raw, []string{}, nil
			for n := range strings.SplitSeq(raw, ",") {
				if n = strings.TrimSpace(n); n != "" {
					if lhs, rhs, hasEq := strings.Cut(n, "="); hasEq {
						lhs, rhs = strings.TrimSpace(lhs), strings.TrimSpace(rhs)
						if lhs != "" {
							inst.optsStep = append(inst.optsStep, lhs)
							if rhs != "" {
								if inst.optsStepColor == nil {
									inst.optsStepColor = make(map[string]string, 4)
								}
								inst.optsStepColor[lhs] = rhs
							}
						}
					} else {
						inst.optsStep = append(inst.optsStep, n)
					}
				}
			}
		}
	}
	if oc.markCol >= 0 {
		name := chartKeyLabel(rec, oc.markCol, 0)
		if m, ok := chartMarkByName(name); ok {
			inst.optsMark, inst.optsMarkSet = m, true
		} else {
			inst.optsNotes = append(inst.optsNotes, fmt.Sprintf("`chart_opts.mark` %q is not a mark", name))
		}
	}
	if oc.orientCol >= 0 {
		name := chartKeyLabel(rec, oc.orientCol, 0)
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "vertical":
			inst.optsHorizontal, inst.optsHorizontalSet = false, true
		case "horizontal":
			inst.optsHorizontal, inst.optsHorizontalSet = true, true
		default:
			inst.optsNotes = append(inst.optsNotes,
				fmt.Sprintf("`chart_opts.orientation` %q is neither vertical nor horizontal", name))
		}
	}
	if oc.logCol >= 0 {
		name := chartKeyLabel(rec, oc.logCol, 0)
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "true", "1", "y":
			inst.optsLog, inst.optsLogSet = true, true
		case "x":
			inst.optsLogX, inst.optsLogSet = true, true
		case "xy":
			inst.optsLog, inst.optsLogX, inst.optsLogSet = true, true, true
		case "false", "0", "none":
			inst.optsLog, inst.optsLogSet = false, true
		default:
			inst.optsNotes = append(inst.optsNotes,
				fmt.Sprintf("`chart_opts.log` %q is not true, false, x, y, xy or none", name))
		}
	}
	readNum := func(col int, name string, dst *float64, set *bool) {
		if col < 0 {
			return
		}
		if rec.Column(col).IsNull(0) {
			return
		}
		if v, ok := numericCellValue(rec.Column(col), 0); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
			*dst, *set = v, true
		} else {
			inst.optsNotes = append(inst.optsNotes,
				fmt.Sprintf("`chart_opts.%s` is not a finite number", name))
		}
	}
	readNum(oc.xMinCol, "x_min", &inst.optsXMin, &inst.optsXMinSet)
	readNum(oc.xMaxCol, "x_max", &inst.optsXMax, &inst.optsXMaxSet)
	readNum(oc.yMinCol, "y_min", &inst.optsYMin, &inst.optsYMinSet)
	readNum(oc.yMaxCol, "y_max", &inst.optsYMax, &inst.optsYMaxSet)
	readNum(oc.zMinCol, "z_min", &inst.optsZMin, &inst.optsZMinSet)
	readNum(oc.zMaxCol, "z_max", &inst.optsZMax, &inst.optsZMaxSet)
	checkBounds := func(axis string, lo float64, loSet *bool, hi float64, hiSet *bool) {
		if *loSet && *hiSet && !(hi > lo) {
			inst.optsNotes = append(inst.optsNotes,
				fmt.Sprintf("`chart_opts.%s_max` is not above `%s_min`", axis, axis))
			*loSet, *hiSet = false, false
		}
	}
	checkBounds("x", inst.optsXMin, &inst.optsXMinSet, inst.optsXMax, &inst.optsXMaxSet)
	checkBounds("y", inst.optsYMin, &inst.optsYMinSet, inst.optsYMax, &inst.optsYMaxSet)
	checkBounds("z", inst.optsZMin, &inst.optsZMinSet, inst.optsZMax, &inst.optsZMaxSet)
	if oc.legendCol >= 0 {
		name := chartKeyLabel(rec, oc.legendCol, 0)
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "", "auto":
		case "inside":
			inst.optsLegend, inst.optsLegendSet = implot.LegendInside, true
		case "below":
			inst.optsLegend, inst.optsLegendSet = implot.LegendBelow, true
		case "right":
			inst.optsLegend, inst.optsLegendSet = implot.LegendRight, true
		case "none":
			inst.optsLegendNone, inst.optsLegendSet = true, true
		default:
			inst.optsNotes = append(inst.optsNotes,
				fmt.Sprintf("`chart_opts.legend` %q is not auto, inside, below, right or none", name))
		}
	}
	if oc.yIntCol >= 0 {
		name := chartKeyLabel(rec, oc.yIntCol, 0)
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "true", "1":
			inst.optsYInt = true
		case "false", "0", "":
		default:
			inst.optsNotes = append(inst.optsNotes,
				fmt.Sprintf("`chart_opts.y_int` %q is neither true nor false", name))
		}
	}
}

// axisTitles are the titles the x and y axes are drawn with: the ones
// `chart_opts` names, else the `x` column's name and the single lane's label
// (the `y` column's name in a heatmap). They name the data's axes, so a
// horizontal chart draws the x title down the left.
func (inst *ChartDriver) axisTitles() (x string, y string) {
	x, y = inst.xName, inst.yName
	if inst.optsXTitle != "" {
		x = inst.optsXTitle
	}
	if inst.optsYTitle != "" {
		y = inst.optsYTitle
	}
	return
}

// drawnAxisTitles are [ChartDriver.axisTitles] as the plot shows them: a
// column named for its channel (`t AS x`) says nothing of what is on the
// axis, so it is no title there.
func (inst *ChartDriver) drawnAxisTitles() (x string, y string) {
	x, y = inst.axisTitles()
	if x == "x" {
		x = ""
	}
	if y == "y" {
		y = ""
	}
	return
}

// logWanted is the log scale asked for: the reader's pick, else the query's
// `chart_opts.log`, else linear.
func (inst *ChartDriver) logWanted() bool {
	if inst.logSet {
		return inst.logScale
	}
	return inst.optsLogSet && inst.optsLog
}

// horizontalWanted is the orientation asked for: the reader's pick, else the
// query's `chart_opts.orientation`, else upright.
func (inst *ChartDriver) horizontalWanted() bool {
	if inst.horizontalSet {
		return inst.horizontal
	}
	return inst.optsHorizontalSet && inst.optsHorizontal
}

// horizontalActive is whether the chart lies on its side under a mark: Bar,
// Stacked and Range have an orientation; a line or scatter keeps x along the
// bottom whatever was asked.
func (inst *ChartDriver) horizontalActive(mark chartMarkE) bool {
	return (mark == chartMarkBar || mark == chartMarkStacked || mark == chartMarkRange) && inst.horizontalWanted()
}

// hpos maps a position on the x axis to where it is drawn on a horizontal
// chart's vertical axis. A categorical axis is negated so the first category
// is at the top, as a list reads; a numeric or time axis keeps its values,
// rising upward as a vertical axis does.
func (inst *ChartDriver) hpos(x float64) float64 {
	if inst.xAxis == chartAxisCategorical {
		return -x
	}
	return x
}

// stepMark is whether a mark draws the series `chart_opts.step` names as
// step lines: Line and Scatter do; the bar and range marks draw them as
// they draw every series.
func stepMark(mark chartMarkE) bool { return mark == chartMarkLine || mark == chartMarkScatter }

// laneStepped is whether lane i is drawn as a step line under mark: the
// mark draws step lines, and `chart_opts.step` names the lane's column or
// its legend label.
func (inst *ChartDriver) laneStepped(i int, mark chartMarkE) bool {
	if len(inst.optsStep) == 0 || !stepMark(mark) || inst.reading != chartReadingLanes {
		return false
	}
	l := &inst.lanes[i]
	for _, n := range inst.optsStep {
		if n == l.name || n == l.label {
			return true
		}
	}
	return false
}

// stepColorSource returns the series label whose palette color a stepped lane
// inherits when declared as `step = 'a=b'`.
func (inst *ChartDriver) stepColorSource(l *chartLane) (src string, ok bool) {
	if len(inst.optsStepColor) == 0 {
		return "", false
	}
	if src, ok = inst.optsStepColor[l.name]; ok {
		return src, true
	}
	src, ok = inst.optsStepColor[l.label]
	return src, ok
}

// stepUnmatched is the names in `chart_opts.step` that name no series.
func (inst *ChartDriver) stepUnmatched() (names []string) {
	for _, n := range inst.optsStep {
		found := false
		for i := range inst.lanes {
			if n == inst.lanes[i].name || n == inst.lanes[i].label {
				found = true
				break
			}
		}
		if !found {
			names = append(names, n)
		}
	}
	return
}

// chartColorPick is one entry of `chart_opts.colors`: the series by its
// column or its legend label, and its palette slot from 0.
type chartColorPick struct {
	name string
	slot int
}

// parseChartColors reads `chart_opts.colors`: entries `series=n` separated by
// commas, n counting the palette's colors from 1. The last `=` splits, so a
// series may have one in its name. An entry of another shape is a note.
func parseChartColors(raw string) (picks []chartColorPick, notes []string) {
	n := implot.SeriesPaletteLen()
	for e := range strings.SplitSeq(raw, ",") {
		if e = strings.TrimSpace(e); e == "" {
			continue
		}
		k := strings.LastIndexByte(e, '=')
		if k > 0 {
			name := strings.TrimSpace(e[:k])
			if v, err := strconv.Atoi(strings.TrimSpace(e[k+1:])); err == nil && name != "" && v >= 1 && v <= n {
				picks = append(picks, chartColorPick{name: name, slot: v - 1})
				continue
			}
		}
		notes = append(notes, fmt.Sprintf("`chart_opts.colors` %q is not a series and a color from 1 to %d, as in `cost=2`", e, n))
	}
	return
}

// colorOf is the palette slot `chart_opts.colors` gives a lane.
func (inst *ChartDriver) colorOf(l *chartLane) (slot int, ok bool) {
	for _, e := range inst.optsColors {
		if e.name == l.name || e.name == l.label {
			return e.slot, true
		}
	}
	return 0, false
}

// colorsUnmatched is the names in `chart_opts.colors` that name no series.
func (inst *ChartDriver) colorsUnmatched() (names []string) {
	for _, e := range inst.optsColors {
		if !slices.ContainsFunc(inst.lanes, func(l chartLane) bool { return e.name == l.name || e.name == l.label }) {
			names = append(names, e.name)
		}
	}
	return
}

// stepLine is a lane's step line, built on first use: its points with a
// value in x order — a null holds the value before it — and the last value
// carried on to the chart's last x, so the line reaches the end of the
// result as a running best or a level in force does.
func (inst *ChartDriver) stepLine(l *chartLane) (xs []float64, ys []float64) {
	if l.stepBuilt {
		return l.stepXs, l.stepYs
	}
	l.stepBuilt = true
	idx := make([]int, 0, len(l.xs))
	for j := range l.xs {
		if !math.IsNaN(l.xs[j]) && !math.IsNaN(l.ys[j]) {
			idx = append(idx, j)
		}
	}
	slices.SortStableFunc(idx, func(a, b int) int { return cmp.Compare(l.xs[a], l.xs[b]) })
	l.stepXs, l.stepYs = make([]float64, 0, len(idx)+1), make([]float64, 0, len(idx)+1)
	for _, j := range idx {
		l.stepXs, l.stepYs = append(l.stepXs, l.xs[j]), append(l.stepYs, l.ys[j])
	}
	if n := len(l.stepXs); n > 0 && l.stepXs[n-1] < inst.xMax {
		l.stepXs, l.stepYs = append(l.stepXs, inst.xMax), append(l.stepYs, l.stepYs[n-1])
	}
	return l.stepXs, l.stepYs
}

// resolveChartColumns applies the §SD1 contract to a schema. Pure and
// schema-only; every reject names what THIS result carries, so the message
// says what is wrong here rather than restating the contract.
func resolveChartColumns(schema *arrow.Schema) (k chartClaim, reason string) {
	k = chartClaim{xCol: -1, yCol: -1, zCol: -1, seriesCol: -1, labelCol: -1, tipCol: -1, loCol: -1, hiCol: -1, selRow: -1}
	for ci, f := range schema.Fields() {
		// Matched on the gloss label (pathColumnLabel), so `z@gloss/bytes` is
		// still the grid's cell value.
		switch pathColumnLabel(f.Name) {
		case chartColX:
			k.xCol = ci
		case chartColY:
			k.yCol = ci
		case chartColZ:
			k.zCol = ci
		case chartColSeries:
			k.seriesCol = ci
		case chartColLabel:
			k.labelCol = ci
		case chartColTip:
			k.tipCol = ci
		case chartColLo:
			k.loCol = ci
		case chartColHi:
			k.hiCol = ci
		}
	}
	// A `z` column is the grid discriminator: with it, `x` and `y` are the
	// cell keys and `z` is the value. It is claimed by name, so a `z` that
	// cannot BE a cell value is a mistake worth naming rather than ignoring.
	if k.zCol >= 0 {
		// Both keys must be real columns as well. The lanes reading numbers the
		// rows when `x` is absent, and that substitution is wrong here: one
		// cell key per row puts every row in a column of its own, which is a
		// diagonal, not a grid.
		if reason = chartFormat.reject(chMain, schema); reason != "" {
			reason += ". " + chartShapeHint(schema)
			return
		}
		k.reading = chartReadingGrid
		k.xAxis = chartAxisFor(schema.Field(k.xCol).Type)
		k.yAxis = chartAxisFor(schema.Field(k.yCol).Type)
		return
	}

	// The lanes reading. `x` is optional: with no column claiming it the rows
	// are numbered in the order the query returned them (§SD2), so an ordinary
	// `SELECT count() AS n … ORDER BY n DESC` draws as the ranking it is.
	if k.xCol >= 0 {
		k.xAxis = chartAxisFor(schema.Field(k.xCol).Type)
	} else {
		k.xAxis = chartAxisRow
	}
	for ci, f := range schema.Fields() {
		if ci == k.xCol || ci == k.seriesCol || ci == k.labelCol || ci == k.tipCol || ci == k.loCol || ci == k.hiCol {
			continue // claimed by name — never a lane, whatever its type
		}
		if chrows.IsNumeric(f.Type) {
			k.laneCols = append(k.laneCols, ci)
		}
	}
	if k.loCol >= 0 || k.hiCol >= 0 {
		// Claimed by name, so a range that cannot be drawn is a mistake worth
		// naming rather than a column silently left out.
		if k.loCol < 0 || k.hiCol < 0 {
			has := chartColHi
			if k.loCol >= 0 {
				has = chartColLo
			}
			reason = "Columns `lo` and `hi` bound each point's range, and come together; this result has only `" +
				has + "`. Add the other, or rename it."
			return
		}
		for _, ci := range []int{k.loCol, k.hiCol} {
			if !chrows.IsNumeric(schema.Field(ci).Type) {
				reason = fmt.Sprintf("Column `%s` bounds a point's range and must be numeric; it is %s.",
					pathColumnLabel(schema.Field(ci).Name), schema.Field(ci).Type)
				return
			}
		}
	}
	if len(k.laneCols) == 0 && k.loCol >= 0 {
		reason = "Columns `lo` and `hi` bound the range of a value, and this result has no value column for them " +
			"to bound. Add one, e.g. `avg(v) AS score`, or rename `lo` and `hi` to draw them as series of their own."
		return
	}
	if len(k.laneCols) == 0 {
		reason = chartFormat.reject(chMain, schema) + ". " + chartShapeHint(schema)
		return
	}
	k.reading = chartReadingLanes
	return
}

// chartShapeHint names what the result actually carries (the Series tab's
// idiom), so a reject is about this query rather than about the contract.
func chartShapeHint(schema *arrow.Schema) (hint string) {
	names := make([]string, 0, schema.NumFields())
	for _, f := range schema.Fields() {
		names = append(names, "`"+f.Name+"` "+f.Type.String())
	}
	if len(names) == 0 {
		return "This result has no columns."
	}
	return "This result has " + strings.Join(names, ", ") + "."
}

// chartAxisFor decides how a key column projects onto an axis (§SD2). The
// temporal test comes first: a timestamp is numeric underneath, and stringifying
// one into a category would sort by its text.
func chartAxisFor(dt arrow.DataType) (axis chartAxisE) {
	switch {
	case isSeriesTemporalType(dt):
		axis = chartAxisTemporal
	case chrows.IsNumeric(dt):
		axis = chartAxisNumeric
	default:
		axis = chartAxisCategorical
	}
	return
}

// chartKeyer interns the distinct values of a key column. Slots are handed out
// in first-appearance order; finish then applies §SD2's ordering rule and
// returns the provisional→final remap.
type chartKeyer struct {
	axis    chartAxisE
	index   map[string]int
	labels  []string
	sortKey []float64
}

func newChartKeyer(axis chartAxisE) (inst *chartKeyer) {
	return &chartKeyer{axis: axis, index: make(map[string]int, 32)}
}

func (inst *chartKeyer) add(label string, num float64) (slot int) {
	if s, seen := inst.index[label]; seen {
		return s
	}
	slot = len(inst.labels)
	inst.index[label] = slot
	inst.labels = append(inst.labels, label)
	inst.sortKey = append(inst.sortKey, num)
	return
}

// finish orders the keys: ascending for a numeric or temporal key, which has an
// intrinsic order and arrives shuffled from a GROUP BY without an ORDER BY;
// first-appearance for anything else, which does not.
func (inst *chartKeyer) finish() (labels []string, remap []int) {
	n := len(inst.labels)
	ord := make([]int, n)
	for i := range ord {
		ord[i] = i
	}
	if inst.axis != chartAxisCategorical {
		sort.SliceStable(ord, func(a, b int) bool { return inst.sortKey[ord[a]] < inst.sortKey[ord[b]] })
	}
	labels = make([]string, n)
	remap = make([]int, n)
	for final, prov := range ord {
		labels[final] = inst.labels[prov]
		remap[prov] = final
	}
	return
}

// chartKeyLabel is a key cell as its axis label. NULL reads as ∅ rather than
// as the empty string, so an absent key is a visible tick and not a blank one.
func chartKeyLabel(rec arrow.RecordBatch, col int, row int64) (label string) {
	label = formatCell(rec, col, row)
	if label == "" {
		label = "∅"
	}
	return
}

// chartKeySort is the ordering value behind a key label: the number itself for
// a numeric key, epoch seconds for a temporal one, and an ignored zero for a
// categorical one (which finish leaves in first-appearance order).
func chartKeySort(rec arrow.RecordBatch, col int, row int64, axis chartAxisE) (v float64) {
	switch axis {
	case chartAxisNumeric:
		v, _ = numericCellValue(rec.Column(col), row)
	case chartAxisTemporal:
		if ms, ok := temporalCellMS(rec.Column(col), int(row), false); ok {
			v = float64(ms) / 1000
		}
	}
	return
}

// render folds the result (cached on the Distribution tab's key), draws the
// status line, the mark chips and the plot, and publishes a click as the
// ordinary row cursor.
func (inst *ChartDriver) render(rec arrow.RecordBatch, schema *arrow.Schema, k chartClaim, emit SignalEmitterI) {
	inst.rebuild(rec, schema, k)
	if inst.foldErr != "" {
		for rt := range c.RichTextLabel(inst.foldErr) {
			rt.Small().Weak()
		}
		return
	}
	if inst.points == 0 {
		for rt := range c.RichTextLabel("The query returned no rows, so there is nothing to chart.") {
			rt.Small().Weak()
		}
		return
	}

	dens := styletokens.ActiveDensity()
	if !inst.static {
		c.Label(inst.statusLine()).Send()
		c.AddSpace(styletokens.GapInline(dens))
		inst.renderChips()
		c.AddSpace(styletokens.GapItems(dens))
	} else if warn := inst.staticWarning(); warn != "" {
		for rt := range c.RichTextLabel(warn) {
			rt.Small().Weak()
		}
		c.AddSpace(styletokens.GapInline(dens))
	}

	// Seq-keyed pane probe, window-unique through the instance id stack (one
	// frame behind). Emitted HERE, after the chrome above the plot and before
	// the plot itself: the rect is the room left for the NEXT widget, so a
	// probe placed after the plot would size the plot against its own output.
	if availW, availH, ok := c.CapturePaneSize(inst.ids.PrepareHighEntropy(chartPaneProbeSalt).Derive()); ok {
		inst.paneW, inst.paneH = availW, availH
	}
	w := float32(chartPlotMinW)
	if inst.paneW > chartPlotMinW {
		w = inst.paneW - inst.wheel.slack(chartPaneSlack)
	}
	if inst.reading == chartReadingGrid {
		inst.renderGrid(w, inst.plotHeight(), k, emit)
		return
	}
	inst.renderLanes(w, inst.plotHeight(), k, emit)
}

// activeMark resolves the mark to draw: the reader's pick when it is still
// available for this result, the type-seeded default otherwise (§SD3).
func (inst *ChartDriver) activeMark() (mark chartMarkE) {
	avail := inst.availableMarks()
	if inst.markSet && slices.Contains(avail, inst.mark) {
		return inst.mark
	}
	if inst.optsMarkSet && slices.Contains(avail, inst.optsMark) {
		return inst.optsMark
	}
	return avail[0]
}

// availableMarks is the chip row, most-appropriate first — the head of the
// slice is also the default (§SD3).
func (inst *ChartDriver) availableMarks() (marks []chartMarkE) {
	if inst.reading == chartReadingGrid {
		return []chartMarkE{chartMarkHeatmap}
	}
	defer func() {
		if inst.hasRange {
			// A result that names a range asks for it: Range leads.
			marks = append([]chartMarkE{chartMarkRange}, marks...)
		}
	}()
	if inst.xAxis == chartAxisCategorical {
		// Bars answer "how big is each category"; Line and Scatter stay
		// available because with the ticks labelled a line across categories
		// is exactly as meaningful as the row order it follows.
		return inst.withStacked([]chartMarkE{chartMarkBar, chartMarkLine, chartMarkScatter})
	}
	if inst.xAxis == chartAxisNumeric || inst.xAxis == chartAxisTemporal {
		// Numeric and temporal (x, y) results also offer viewport-adaptive 2D
		// density shading (Density) to prevent overplotting on large scatter clouds.
		return inst.withStacked([]chartMarkE{chartMarkLine, chartMarkBar, chartMarkScatter, chartMarkDensity})
	}
	// The implicit row number takes the continuous default with the numeric
	// axis, which is Line: with no key to label them, what a numbered result
	// shows is the SHAPE of an ordered sequence — a ranking curve, most often —
	// and a hundred thousand bars one pixel apart is a filled rectangle.
	return inst.withStacked([]chartMarkE{chartMarkLine, chartMarkBar, chartMarkScatter})
}

// withStacked offers Stacked after Bar once there are two series to stack.
func (inst *ChartDriver) withStacked(marks []chartMarkE) []chartMarkE {
	if len(inst.lanes) < 2 {
		return marks
	}
	i := slices.Index(marks, chartMarkBar)
	return slices.Insert(marks, i+1, chartMarkStacked)
}

// renderChips draws the mark selector and the log toggle. The log control is
// absent — not disabled — when a non-positive value is present: a log axis over
// a zero draws a picture of nothing, and an absent affordance is cheaper to
// understand than a plot that silently drops points.
//
// The marks are chips because they are a mutually-exclusive set, and the log
// scale is a CHECKBOX because it is an independent boolean. A pressed-button
// state is too weak a signal to read a boolean off — the control looked inert
// even while it worked, which is the report that moved it.
func (inst *ChartDriver) renderChips() {
	active := inst.activeMark()
	for range c.Horizontal().KeepIter() {
		for i, m := range inst.availableMarks() {
			if c.Button(inst.ids.PrepareSeq(uint64(0xc4a0+i)), c.Atoms().Text(m.String()).Keep()).
				Selected(m == active).FrameWhenInactive(false).Frame(true).SendResp().HasPrimaryClicked() {
				// Through set_chart_options (ADR-0270 §SD6): the pick is the
				// person's, and a task that read the chart pauses.
				name := chartMarkName(m)
				inst.requestOptions(SetChartOptionsArgs{Mark: &name})
			}
		}
		if active == chartMarkBar || active == chartMarkStacked || active == chartMarkRange {
			// Through set_chart_options as the chips are: the pick is the
			// person's, and outranks the query's chart_opts from then on.
			if inst.hzBox != inst.hzShown {
				v := inst.hzBox
				inst.requestOptions(SetChartOptionsArgs{Horizontal: &v})
			}
			inst.hzShown = inst.horizontalWanted()
			inst.hzBox = inst.hzShown
			c.Checkbox(inst.ids.PrepareStr("chart-horizontal"), inst.hzBox, "horizontal").
				SendRespVal(&inst.hzBox)
		}
		if inst.logAvailableFor(active) && active != chartMarkStacked {
			label := "log y"
			if inst.reading == chartReadingGrid {
				label = "log colour"
			}
			if inst.logBox != inst.logShown {
				v := inst.logBox
				inst.requestOptions(SetChartOptionsArgs{Log: &v})
			}
			inst.logShown = inst.logWanted()
			inst.logBox = inst.logShown
			c.Checkbox(inst.ids.PrepareStr("chart-log"), inst.logBox, label).
				SendRespVal(&inst.logBox)
		}
	}
}

// logActive is whether a log scale is in force: the reader's choice AND this
// result still admitting one. The two can disagree, because the choice outlives
// the result it was made on — a query whose values reach zero withdraws the
// control (renderChips) without discarding what the reader asked for, so a
// later positive result comes back the way they left it.
//
// Every consumer asks THIS rather than the flag. Reading the flag alone draws a
// log axis for a result that has no control on screen to turn it off, and over
// values a log axis cannot place: applyFitMargin's multiplicative pad leans on
// the same guarantee.
//
// A stack has no log reading: its segments are differences between sums, and
// on a log axis their heights stop adding up.
func (inst *ChartDriver) logActive() bool {
	return inst.logWanted() && inst.logAvailable() && inst.activeMark() != chartMarkStacked
}

// logXActive is whether a log scale is in force on the position (x) axis:
// asked for via `chart_opts.log` (`x` or `xy`), numeric x with every value
// positive, and under a continuous mark (not bars or stacked bars).
func (inst *ChartDriver) logXActive() bool {
	mark := inst.activeMark()
	return inst.optsLogX && inst.logXOK && inst.xAxis == chartAxisNumeric &&
		mark != chartMarkBar && mark != chartMarkStacked
}

// valueBounds returns the value-axis span [lo, hi] for mark, incorporating
// explicit chart_opts.y_min / y_max when set.
func (inst *ChartDriver) valueBounds(mark chartMarkE) (lo float64, hi float64) {
	lo, hi = inst.yMin, inst.yMax
	if mark == chartMarkRange {
		lo, hi = math.Min(lo, inst.rangeLo), math.Max(hi, inst.rangeHi)
	}
	if mark == chartMarkStacked {
		lo, hi = inst.stackLo, inst.stackHi
	}
	if mark == chartMarkBar || mark == chartMarkStacked {
		lo = math.Min(lo, 0)
	}
	if inst.optsYMinSet {
		lo = inst.optsYMin
	}
	if inst.optsYMaxSet {
		hi = inst.optsYMax
	}
	return lo, hi
}

// applyFitMargin widens the auto-fit so an extreme sample is drawn inside the
// plot rather than on its border. Lines named at their ends are the
// exception at the far end of the position axis (chartPosFit). Two
// carve-outs, both about not asserting something the data does not:
//
//   - a bar chart keeps its BASELINE. Bars grow from zero and the port already
//     fits it, so padding below would float the bars above the axis and read
//     as a truncated scale. Only the free end is padded.
//   - a log axis pads MULTIPLICATIVELY, by the margin's share of the span
//     in decades. Subtracting a linear margin from the minimum of a log
//     axis walks toward — or past — zero, which has no position on it.
//     logAvailable guarantees every value is positive, so dividing keeps it
//     there.
func (inst *ChartDriver) applyFitMargin(p *implot.Plot, mark chartMarkE) {
	if math.IsInf(inst.xMin, 0) || math.IsInf(inst.yMin, 0) {
		return // nothing numeric was folded
	}
	bars := mark == chartMarkBar || mark == chartMarkStacked
	includeY, includePos := p.IncludeY, p.IncludeX
	posLo, posHi := inst.xMin, inst.xMax
	if inst.xAxis != chartAxisCategorical {
		if inst.optsXMinSet {
			posLo = inst.optsXMin
		}
		if inst.optsXMaxSet {
			posHi = inst.optsXMax
		}
	}
	if inst.horizontalActive(mark) {
		// On its side the values run along x and the positions down y.
		includeY, includePos = p.IncludeX, p.IncludeY
		posLo, posHi = min(inst.hpos(posLo), inst.hpos(posHi)), max(inst.hpos(posLo), inst.hpos(posHi))
	}
	if !bars {
		if inst.logXActive() && posLo > 0 && posHi > 0 {
			f := max(math.Pow(posHi/posLo, chartFitMargin), 1+chartFitMargin)
			includePos(posHi * f)
			includePos(posLo / f)
		} else {
			// Bars already extend the position fit by half a bar either side.
			fitLo, fitHi := chartPosFit(posLo, posHi, inst.namesLines(mark))
			includePos(fitLo)
			includePos(fitHi)
		}
	}
	lo, hi := inst.valueBounds(mark)
	if inst.logActive() && lo > 0 && hi > 0 {
		// The same share of the span as a linear axis gets, taken in
		// decades: a flat factor is a sliver of an axis spanning several.
		f := max(math.Pow(hi/lo, chartFitMargin), 1+chartFitMargin)
		includeY(hi * f)
		includeY(lo / f)
		return
	}
	padY := chartAxisPad(lo, hi)
	includeY(hi + padY)
	if !bars || lo < 0 {
		includeY(lo - padY)
	} else {
		includeY(lo)
	}
}

// namesLines reports whether the chart names its lines where they end
// (implot.SetupSeriesLabels): under the Line mark, with the lines running
// across.
func (inst *ChartDriver) namesLines(mark chartMarkE) bool {
	return mark == chartMarkLine && !inst.horizontalActive(mark)
}

// chartPosFit is the range the position axis is fitted to for marks that
// are not bars: the positions padded at both ends, or — flushEnd — at the
// start only. A chart that names its lines at their ends lets them run to
// the plot's edge, where the names are; a margin there would put a gap
// between each line and its name.
func chartPosFit(lo float64, hi float64, flushEnd bool) (fitLo float64, fitHi float64) {
	pad := chartAxisPad(lo, hi)
	if flushEnd {
		return lo - pad, hi
	}
	return lo - pad, hi + pad
}

// chartAxisPad is one axis's margin: a fraction of the span, falling back to a
// value derived from the magnitude when the span is degenerate — a constant
// series would otherwise be fitted into a zero-height range.
func chartAxisPad(lo float64, hi float64) (pad float64) {
	if span := hi - lo; span > 0 {
		return span * chartFitMargin
	}
	return math.Max(math.Abs(hi)*chartFitMargin, 1)
}

// legendPlacement resolves the legend mode for a lanes chart: explicit
// chart_opts.legend wins; otherwise single-series bars/lines with an explicit
// y title suppress the redundant legend, and multi-series horizontal bars/stacks
// place the legend below the plot so it never overlaps long bar ends.
func (inst *ChartDriver) legendPlacement(mark chartMarkE, hz bool, yTitle string) (place implot.LegendPlacementE, hide bool) {
	if inst.optsLegendSet {
		return inst.optsLegend, inst.optsLegendNone
	}
	if len(inst.lanes) == 1 && (mark == chartMarkBar || mark == chartMarkLine) && yTitle != "" {
		return implot.LegendInside, true
	}
	if len(inst.lanes) > 1 && hz && (mark == chartMarkBar || mark == chartMarkStacked) {
		return implot.LegendBelow, false
	}
	return implot.LegendInside, false
}

// plotHeight is the plot box's height: the preferred one, grown on a
// horizontal categorical chart or heatmap to a row per category, or the pane
// when the pane is shorter. A box taller than its pane is clipped at the
// bottom, taking the x tick labels with it (see chartPlotHeight).
func (inst *ChartDriver) plotHeight() (h float32) {
	h = chartPlotHeight
	if inst.reading == chartReadingGrid {
		if n := len(inst.grid.yLabels); n <= chartMaxTickLabels {
			h = max(h, float32(n)*chartCategoryRowH+chartPlotMinH+chartColorbarH)
		}
	} else if n := len(inst.catLabels); inst.xAxis == chartAxisCategorical &&
		n <= chartMaxTickLabels && inst.horizontalActive(inst.activeMark()) {
		// Categories down the left each need a row for their tick label, or
		// implot thins them and every other one goes unnamed.
		extra := float32(0)
		mark := inst.activeMark()
		_, yTitle := inst.axisTitles()
		if place, hide := inst.legendPlacement(mark, true, yTitle); !hide && place == implot.LegendBelow {
			extra = 28
		}
		h = max(h, float32(n)*chartCategoryRowH+chartPlotMinH+extra)
	}
	if inst.paneH > 0 && inst.paneH-chartPaneSlack < h {
		h = inst.paneH - chartPaneSlack
	}
	return max(h, chartPlotMinH)
}

// chartShape is what the axes of a lanes chart are fitted to beyond the
// data: whether the values are stacked, which way the bars run, whether an
// axis is log-scaled, and any explicit axis bounds. Line and Scatter share
// Bar's shape, so switching among them keeps the reader's zoom.
type chartShape struct {
	stacked, horizontal, log, logX bool
	// bars says the marks take room of their own along the positions, and
	// start at zero; xAxis is what the positions are counted in.
	bars             bool
	xAxis            chartAxisE
	xMinSet, xMaxSet bool
	xMin, xMax       float64
	yMinSet, yMaxSet bool
	yMin, yMax       float64
}

// chartIntTicks builds clean whole-number tick positions and labels covering
// [lo, hi] with step >= 1 in the 1-2-5 ladder.
func chartIntTicks(lo float64, hi float64) (vals []float64, labels []string) {
	if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) || hi < lo {
		return nil, nil
	}
	const maxExactInt = float64(1 << 53)
	if math.Abs(lo) >= maxExactInt || math.Abs(hi) >= maxExactInt {
		return nil, nil
	}
	span := hi - lo
	if math.IsInf(span, 0) {
		return nil, nil
	}
	step := 1.0
	if span > 10 {
		raw := span / 8.0
		exp := math.Pow(10, math.Floor(math.Log10(raw)))
		norm := raw / exp
		switch {
		case norm <= 1:
			step = 1 * exp
		case norm <= 2:
			step = 2 * exp
		case norm <= 5:
			step = 5 * exp
		default:
			step = 10 * exp
		}
		if step < 1 {
			step = 1
		}
	}
	start := math.Ceil(lo/step) * step
	end := math.Floor(hi/step) * step
	for v := start; v <= end+step*1e-6; v += step {
		if len(vals) >= 64 {
			break
		}
		iv := math.Round(v)
		vals = append(vals, iv)
		labels = append(labels, humanize.Comma(int64(iv)))
		if v+step == v {
			break
		}
	}
	return vals, labels
}

// renderLanes draws the lanes reading under the active mark. Every Setup call
// precedes the first item, which is where the port stops accepting them.
func (inst *ChartDriver) renderLanes(w float32, h float32, k chartClaim, emit SignalEmitterI) {
	mark := inst.activeMark()
	hz := inst.horizontalActive(mark)
	// The x column's axis and the values' axis trade places on a horizontal
	// chart.
	posAxis, valAxis := implot.AxisX1, implot.AxisY1
	if hz {
		posAxis, valAxis = implot.AxisY1, implot.AxisX1
	}
	shape := chartShape{
		stacked: mark == chartMarkStacked, bars: mark == chartMarkBar || mark == chartMarkStacked, xAxis: inst.xAxis, horizontal: hz, log: inst.logActive(), logX: inst.logXActive(),
		xMinSet: inst.optsXMinSet, xMaxSet: inst.optsXMaxSet, xMin: inst.optsXMin, xMax: inst.optsXMax,
		yMinSet: inst.optsYMinSet, yMaxSet: inst.optsYMaxSet, yMin: inst.optsYMin, yMax: inst.optsYMax,
	}
	refit := inst.drawnShapeOk && shape != inst.drawnShape || inst.refit
	inst.refit = false
	inst.drawnShape, inst.drawnShapeOk = shape, true
	var plot *implot.Plot
	labelled := false
	for p := range implot.Scoped(inst.ids, "##play-chart-lanes", w, h) {
		plot = p
		inst.wheel.apply(p)
		if refit {
			// The axes trade places, a stack's ends replace the single
			// values, or an axis scale/bound changes: the ranges fitted to
			// the old shape do not hold the new.
			p.FitNext()
		}
		if inst.xAxis == chartAxisTemporal {
			p.SetupAxisScale(posAxis, implot.ScaleTime)
		}
		if inst.logXActive() {
			p.SetupAxisScale(posAxis, implot.ScaleLog10)
		}
		if inst.logActive() {
			p.SetupAxisScale(valAxis, implot.ScaleLog10)
		}
		if inst.xAxis == chartAxisCategorical && len(inst.catLabels) <= chartMaxTickLabels {
			pos := make([]float64, len(inst.catLabels))
			for i := range pos {
				pos[i] = float64(i)
				if hz {
					pos[i] = inst.hpos(pos[i])
				}
			}
			p.SetupAxisTicks(posAxis, pos, inst.catLabels)
		}
		if inst.optsYInt && !inst.logActive() {
			lo, hi := inst.valueBounds(mark)
			if vals, labels := chartIntTicks(lo, hi); len(vals) > 0 {
				p.SetupAxisTicks(valAxis, vals, labels)
			}
		}
		xTitle, yTitle := inst.drawnAxisTitles()
		if hz {
			p.SetupAxes(yTitle, xTitle, implot.AxisFlagsNone, implot.AxisFlagsNone)
		} else {
			p.SetupAxes(xTitle, yTitle, implot.AxisFlagsNone, implot.AxisFlagsNone)
		}
		if place, hide := inst.legendPlacement(mark, hz, yTitle); hide {
			p.NoLegend()
		} else {
			p.SetupLegend(place)
		}

		for i := range inst.lanes {
			if slot, ok := inst.colorOf(&inst.lanes[i]); ok {
				p.SetupSeriesSlot(inst.lanes[i].label, slot)
			}
		}

		if inst.namesLines(mark) {
			// Lines are named where they end, in place of the legend: the
			// reader does not carry a colour from a key to a curve. A
			// chart with more lines than rows for names keeps its legend.
			// Each name carries the value its line ends at, the number a
			// line chart is most often read for.
			p.SetupSeriesLabels(implot.SeriesLabelOptions{Values: true})
		}

		if mark == chartMarkStacked {
			labels := make([]string, len(inst.lanes))
			for i := range inst.lanes {
				labels[i] = inst.lanes[i].label
			}
			if hz {
				p.BarGroups(labels, inst.stackVals, inst.hStackPos, inst.barSlot*0.8,
					implot.BarGroupsStacked|implot.BarGroupsHorizontal)
			} else {
				p.BarGroups(labels, inst.stackVals, inst.stackPos, inst.barSlot*0.8, implot.BarGroupsStacked)
			}
		}
		if mark == chartMarkDensity {
			inst.drawDensity(p)
		}
		for i := range inst.lanes {
			if mark == chartMarkDensity {
				break
			}
			l := &inst.lanes[i]
			if inst.laneStepped(i, mark) {
				xs, ys := inst.stepLine(l)
				if _, own := inst.colorOf(l); own {
					// `colors` names the step line itself.
				} else if src, ok := inst.stepColorSource(l); ok {
					p.SetNextColor(p.SeriesColor(src))
				}
				p.Stairs(l.label, xs, ys)
				continue
			}
			switch mark {
			case chartMarkStacked:
			case chartMarkBar:
				if hz {
					p.BarsH(l.label, l.ys, l.hBarPos, inst.barWidth())
				} else {
					p.Bars(l.label, l.barXs, l.ys, inst.barWidth())
				}
			case chartMarkScatter:
				if inst.scatterRinged() {
					p.SetNextOutline(chartScatterRing)
				}
				p.Scatter(l.label, l.xs, l.ys, implot.MarkerCircle, inst.scatterRadius())
			case chartMarkRange:
				inst.drawRange(p, l, hz)
			default:
				p.Line(l.label, l.xs, l.ys)
			}
		}
		if mark == chartMarkScatter || mark == chartMarkLine || mark == chartMarkRange || mark == chartMarkDensity {
			inst.paintPointLabels(p, hz)
			labelled = len(inst.labelOrder) > 0
		}
		inst.applyFitMargin(p, mark)
		inst.echoSelection(p, k, mark)
		inst.publishClick(p, k, emit)
	}
	// The plot has laid its labels out by now. The status line is drawn
	// before the plot, so it says the count a frame late: ask for that
	// frame, which an idle window would not draw.
	var left int32
	if labelled && plot != nil {
		left = plot.PointLabelStats().Left
	}
	if left != inst.labelsLeft {
		inst.labelsLeft = left
		c.RequestRepaint()
	}
}

// drawDensity renders numeric lanes via implot.DensityScatter: a single lane
// uses perceptually uniform histogram-equalized Batlow density shading; multi-
// lane results blend overlapping categories unbiasedly in linear RGB while
// keeping per-lane legend toggles active.
func (inst *ChartDriver) drawDensity(p *implot.Plot) {
	if len(inst.lanes) == 0 {
		return
	}
	if len(inst.lanes) == 1 {
		l := &inst.lanes[0]
		p.DensityScatter(l.label, l.xs, l.ys, implot.DensityOptions{
			Palette:     colormap.FromSequential(styletokens.SequentialBatlow),
			Transfer:    density2d.TransferEqHist,
			DataVersion: inst.foldGen,
		})
		return
	}
	// Multi-lane: register one legend row per lane via zero-point Scatter so
	// legend swatches and visibility toggles stay functional, then blend all
	// visible lanes unbiasedly in linear RGB.
	hiddenHash := uint64(14695981039346656037) ^ uint64(len(inst.lanes))
	inst.densCatCols = inst.densCatCols[:0]
	for i := range inst.lanes {
		l := &inst.lanes[i]
		p.Scatter(l.label, nil, nil, implot.MarkerCircle, 0)
		if len(inst.densCatCols) < 256 {
			inst.densCatCols = append(inst.densCatCols, p.SeriesColor(l.label))
		}
		hiddenHash *= 1099511628211
		if p.SeriesHidden(l.label) {
			hiddenHash ^= 1
		}
	}
	if inst.densGen != inst.foldGen || inst.densHiddenMask != hiddenHash {
		inst.densGen = inst.foldGen
		inst.densHiddenMask = hiddenHash
		inst.densVer++
		inst.densXs = inst.densXs[:0]
		inst.densYs = inst.densYs[:0]
		inst.densCats = inst.densCats[:0]
		nColors := max(len(inst.densCatCols), 1)
		for i := range inst.lanes {
			l := &inst.lanes[i]
			if p.SeriesHidden(l.label) {
				continue
			}
			n := min(len(l.xs), len(l.ys))
			cat := uint8(i % nColors)
			for j := range n {
				inst.densXs = append(inst.densXs, l.xs[j])
				inst.densYs = append(inst.densYs, l.ys[j])
				inst.densCats = append(inst.densCats, cat)
			}
		}
	}
	if len(inst.densXs) == 0 {
		return
	}
	p.DensityScatter("", inst.densXs, inst.densYs, implot.DensityOptions{
		Categories:     inst.densCats,
		CategoryColors: inst.densCatCols,
		Transfer:       density2d.TransferEqHist,
		DataVersion:    inst.densVer,
	})
}

// drawRange draws one lane under the Range mark: the whiskers in the
// series' color, then a dot over every value, a value without a range
// included.
func (inst *ChartDriver) drawRange(p *implot.Plot, l *chartLane, hz bool) {
	p.SetNextColor(p.SeriesColor(l.label)).SetNextWeight(chartRangeWeight)
	if hz {
		p.ErrorBarsH(l.label, l.rangeYs, l.rangeHPos, l.rangeNeg, l.rangePos)
		p.Scatter(l.label, l.ys, l.hXs, implot.MarkerCircle, chartRangeRadius)
		return
	}
	p.ErrorBars(l.label, l.rangeXs, l.rangeYs, l.rangeNeg, l.rangePos)
	p.Scatter(l.label, l.xs, l.ys, implot.MarkerCircle, chartRangeRadius)
}

// chartRangeWeight is the Range mark's whisker stroke, in pixels.
const chartRangeWeight = float32(2)

// echoSelection marks the point the shared row cursor names, so the selection
// reads in both directions: a click here moves Detail, and a row selected
// anywhere else is findable in the plot.
func (inst *ChartDriver) echoSelection(p *implot.Plot, k chartClaim, mark chartMarkE) {
	if k.selRow < 0 {
		return
	}
	// A step line repeats values held from other rows, so a point of its
	// own row is marked only when no other series has one.
	for pass := range 2 {
		if inst.echoRow(p, k, mark, pass == 1) {
			return
		}
	}
}

// echoRow marks the selected row's point in the first lane that has one,
// passing over step lines unless stepped is set; ok says it marked one.
func (inst *ChartDriver) echoRow(p *implot.Plot, k chartClaim, mark chartMarkE, stepped bool) (ok bool) {
	for i := range inst.lanes {
		if inst.laneStepped(i, mark) != stepped {
			continue
		}
		l := &inst.lanes[i]
		for j, row := range l.rows {
			if row != k.selRow || math.IsNaN(l.ys[j]) {
				continue
			}
			x, y := l.pointAt(j, mark)
			if inst.horizontalActive(mark) {
				x, y = y, inst.hpos(x)
			}
			// A label the legend already carries merges into that series'
			// entry and palette slot rather than adding a row of its own.
			p.Scatter(l.label, []float64{x}, []float64{y}, implot.MarkerCross, 7)
			return true
		}
	}
	return false
}

// chartMaxLabelled bounds the labelled points a chart draws labels and hover
// regions for; past it none is drawn, since the labels could not be read and
// the regions would cost every frame.
const chartMaxLabelled = 2000

// chartLabelRef is one labelled point: its lane and its index there.
type chartLabelRef struct{ lane, point int32 }

// The radii of the marks the Scatter and Range marks draw a point with. A
// scatter of few enough points to tell apart draws them larger, each with a
// ring in the background's color (chartScatterRing, its width) that keeps
// overlapping points and a line under them apart; one of more points draws
// small plain dots.
const (
	chartScatterRadius      = float32(3.5)
	chartScatterDenseRadius = float32(2.5)
	chartScatterRing        = float32(1)
	chartRangeRadius        = float32(4)
	// chartScatterRingMax is the most points a scatter draws ringed.
	chartScatterRingMax = 500
)

// scatterRinged is whether the Scatter mark draws its points large and
// ringed.
func (inst *ChartDriver) scatterRinged() bool { return inst.points <= chartScatterRingMax }

// scatterRadius is the radius the Scatter mark draws its points with.
func (inst *ChartDriver) scatterRadius() float32 {
	if inst.scatterRinged() {
		return chartScatterRadius
	}
	return chartScatterDenseRadius
}

// markRadius is the radius a labelled point is seen with under mark — a
// ringed one's is short of its drawn radius by the half of the ring that
// lies on it — and 0 where the points are not drawn as marks: what a label keeps
// clear of at its own point.
func (inst *ChartDriver) markRadius(mark chartMarkE) float32 {
	switch mark {
	case chartMarkScatter:
		if inst.scatterRinged() {
			return chartScatterRadius - chartScatterRing/2
		}
		return chartScatterDenseRadius
	case chartMarkRange:
		return chartRangeRadius
	}
	return 0
}

// paintPointLabels names each point by its `label`, through implot's
// PointLabels: beside the point where there is room, moved to free space on
// a leader line in a crowd, and left out where there is none. The result's
// row order is the labels' priority. Every labelled point in the plot area
// also gets a hover region that names it and reads its values, so a label
// left out is still found. A series hidden from the legend draws neither,
// and nor does a step line, whose points repeat values held from other rows.
func (inst *ChartDriver) paintPointLabels(p *implot.Plot, hz bool) {
	if len(inst.labelOrder) == 0 {
		return
	}
	if xTitle, yTitle := inst.axisTitles(); inst.tipsTitles != [2]string{xTitle, yTitle} {
		// `chart_opts` arrives on its own lane, often after the fold.
		inst.composeTips()
	}
	mark := inst.activeMark()
	hidden := make([]bool, len(inst.lanes))
	for i := range inst.lanes {
		hidden[i] = p.SeriesHidden(inst.lanes[i].label) || inst.laneStepped(i, mark)
	}
	inst.labelXs, inst.labelYs, inst.labelTexts = inst.labelXs[:0], inst.labelYs[:0], inst.labelTexts[:0]
	for _, r := range inst.labelOrder {
		l := &inst.lanes[r.lane]
		if hidden[r.lane] || l.labels == nil || l.labels[r.point] == "" {
			continue
		}
		x, y := l.xs[r.point], l.ys[r.point]
		if hz {
			x, y = y, inst.hpos(x)
		}
		inst.labelXs = append(inst.labelXs, x)
		inst.labelYs = append(inst.labelYs, y)
		inst.labelTexts = append(inst.labelTexts, l.labels[r.point])
	}
	p.PointLabels(inst.labelXs, inst.labelYs, inst.labelTexts, inst.markRadius(mark))
	p.Custom("", func(dc implot.DrawCtx) {
		for _, r := range inst.labelOrder {
			if hidden[r.lane] {
				continue
			}
			l := &inst.lanes[r.lane]
			j := r.point
			px, py := dc.T.PxX(l.xs[j]), dc.T.PxY(l.ys[j])
			if hz {
				px, py = dc.T.PxX(l.ys[j]), dc.T.PxY(inst.hpos(l.xs[j]))
			}
			if px < dc.AreaX || px > dc.AreaX+dc.AreaW || py < dc.AreaY || py > dc.AreaY+dc.AreaH {
				continue
			}
			name := l.label
			if l.labels != nil && l.labels[j] != "" {
				name = l.labels[j]
			}
			c.PaintHitCircle(dc.Ids.PrepareSeq(uint64(r.lane)<<32|uint64(r.point)), px, py, 6).
				Label(name).
				Tooltip(l.tips[j]).
				Send()
		}
	})
}

// gridColorRange is the value range the grid's colormap spans: the cells' own,
// or the chart_opts bounds where given. On a log scale both ends are above
// zero, which the colormap needs to divide the range at all; a bound that is
// not is left out.
func (inst *ChartDriver) gridColorRange() (lo float64, hi float64) {
	g := &inst.grid
	log := inst.logActive()
	lo, hi = g.vmin, g.vmax
	if inst.optsZMinSet && (!log || inst.optsZMin > 0) {
		lo = inst.optsZMin
	}
	if inst.optsZMaxSet && (!log || inst.optsZMax > 0) {
		hi = inst.optsZMax
	}
	if hi > lo {
		return
	}
	// One distinct value across every cell: widen so the colormap has a range
	// to normalise into rather than dividing by zero. Half a decade to either
	// side is the log scale's reading of half a unit.
	if log {
		return g.vmin / math.Sqrt(10), g.vmin * math.Sqrt(10)
	}
	pad := max(0.5, math.Abs(g.vmin)*1e-9)
	return g.vmin - pad, g.vmin + pad
}

// renderGrid draws the grid reading as a heatmap plus the colorscale legend
// bound to the same Config — without it the cells carry no readable magnitude.
func (inst *ChartDriver) renderGrid(w float32, h float32, k chartClaim, emit SignalEmitterI) {
	g := &inst.grid
	inst.cm.DataMin, inst.cm.DataMax = inst.gridColorRange()
	inst.cm.Scale = colormap.ScaleLinearE
	if inst.logActive() {
		inst.cm.Scale = colormap.ScaleLogE
	}
	// The colorbar comes out of the same budget as the plot, so the pair
	// occupies exactly what the lanes reading does and the legend never lands
	// under the pane's fold.
	refit := inst.refit
	inst.refit = false
	for p := range implot.Scoped(inst.ids, "##play-chart-grid", w, max(h-chartColorbarH, chartPlotMinH)) {
		inst.wheel.apply(p)
		if refit {
			p.FitNext()
		}
		p.NoLegend()
		if len(g.xLabels) <= chartMaxTickLabels {
			p.SetupAxisTicks(implot.AxisX1, chartCellCenters(len(g.xLabels)), g.xLabels)
		}
		if len(g.yLabels) <= chartMaxTickLabels {
			p.SetupAxisTicks(implot.AxisY1, chartCellCenters(len(g.yLabels)), g.yLabels)
		}
		xTitle, yTitle := inst.drawnAxisTitles()
		p.SetupAxes(xTitle, yTitle, implot.AxisFlagsNone, implot.AxisFlagsNone)
		p.Heatmap(inst.zName, g.values, g.nRows, g.nCols, inst.cm,
			0, 0, float64(g.nCols), float64(g.nRows))
		// Declared AFTER the heatmap so it paints over it — Custom items keep
		// upstream's call-order z-model.
		inst.renderGridHover(p)
		inst.publishClick(p, k, emit)
	}
	if inst.cbar == nil || inst.cmLog != inst.cm.IsLog() {
		// The ticker is chosen at construction from the Config's scale, so a
		// scale change needs a fresh legend rather than a re-render.
		inst.cbar = colorscale.New(inst.ids, "play-chart-cbar", inst.cm,
			colorscale.Options{Width: min(w, chartColorbarMaxW), Height: chartColorbarH})
		inst.cmLog = inst.cm.IsLog()
	}
	inst.cbar.Render()
}

// renderGridHover outlines the cell under the pointer and annotates it with
// both keys and the value.
//
// A heatmap gets no useful highlight from the built-in one, and the reason is
// structural rather than an oversight: the port expresses legend hover as a
// stroke-weight multiplier, and a heatmap has no stroke to thicken — it is one
// legend entry standing for the whole grid, so there is nothing for hovering it
// to single out. The unit a reader is actually pointing at is the CELL, so that
// is what answers.
//
// A cell no row filled says so rather than reporting a value, which is the same
// distinction its transparent fill makes: "nothing was observed here" is not a
// measurement of zero.
func (inst *ChartDriver) renderGridHover(p *implot.Plot) {
	hx, hy, ok := p.HoverPlotPos()
	if !ok {
		return
	}
	g := &inst.grid
	col, key := int(math.Floor(hx)), int(math.Floor(hy))
	if col < 0 || col >= g.nCols || key < 0 || key >= g.nRows {
		return
	}
	v := g.values[(g.nRows-1-key)*g.nCols+col]
	x0, y0 := float64(col), float64(key)
	accent := styletokens.AccentStrong.AsHex()
	// Anonymous (label ""): the outline is chrome, not a series, so it takes
	// no legend row and no palette slot. Custom items do not contribute to
	// auto-fit, so a hover cannot move the axes.
	p.Custom("", func(dc implot.DrawCtx) {
		c.PaintRectStroke(dc.T.PxX(x0), dc.T.PxY(y0+1), dc.T.PxX(x0+1), dc.T.PxY(y0),
			0, color.Hex(accent), styletokens.StrokeRegular).Send()
	})
	xTitle, yTitle := inst.axisTitles()
	readout := fmt.Sprintf("%s = %s · %s = %s · %s = %s",
		xTitle, g.xLabels[col], yTitle, g.yLabels[key], inst.zName, chartNum(v))
	if math.IsNaN(v) {
		readout = fmt.Sprintf("%s = %s · %s = %s · no row",
			xTitle, g.xLabels[col], yTitle, g.yLabels[key])
	}
	p.Annotation(x0+0.5, y0+1, 0, -4, accent, true, readout)
}

// chartCellCenters places one tick at the middle of each ordinal cell.
func chartCellCenters(n int) (pos []float64) {
	pos = make([]float64, n)
	for i := range pos {
		pos[i] = float64(i) + 0.5
	}
	return
}

// barWidth is one series' bar width inside its x slot (§SD4): the slot keeps a
// fifth of itself as the gap between neighbouring groups.
func (inst *ChartDriver) barWidth() (w float64) {
	n := len(inst.lanes)
	if n == 0 {
		return 0
	}
	return inst.barSlot * 0.8 / float64(n)
}

// publishClick turns a click into the ordinary row cursor (§SD5). The rows of
// this panel ARE result rows, so Detail follows the same selection the Table
// tab writes.
func (inst *ChartDriver) publishClick(p *implot.Plot, k chartClaim, emit SignalEmitterI) {
	cx, cy, ok := p.Clicked()
	if !ok {
		return
	}
	row, found := inst.rowAt(p, cx, cy)
	if !found || row == k.selRow {
		return
	}
	emit.Emit(signalSelection, row)
}

// rowAt resolves a plot-space click to a result row, reading the axis spans the
// click was made against off the plot. The two readings' geometry lives in
// cellRowAt / nearestRow, which are pure and testable without a rendered plot.
func (inst *ChartDriver) rowAt(p *implot.Plot, cx float64, cy float64) (row int64, ok bool) {
	if inst.reading == chartReadingGrid {
		return inst.cellRowAt(cx, cy)
	}
	x0, x1, okX := p.AxisRangePrev(implot.AxisX1)
	y0, y1, okY := p.AxisRangePrev(implot.AxisY1)
	if !okX || !okY {
		return 0, false
	}
	return inst.lanesRowAt(cx, cy, x1-x0, y1-y0)
}

// lanesRowAt is the lanes reading's hit test on the drawn axes: a click on a
// horizontal chart is turned back into the x and value the points carry
// before nearestRow measures it.
func (inst *ChartDriver) lanesRowAt(cx float64, cy float64, spanX float64, spanY float64) (row int64, ok bool) {
	if inst.horizontalActive(inst.activeMark()) {
		return inst.nearestRow(inst.hpos(cy), cx, spanY, spanX)
	}
	return inst.nearestRow(cx, cy, spanX, spanY)
}

// cellRowAt is the grid reading's hit test: simply the cell under the pointer,
// undoing the display flip (row 0 is the top; key index 0 is the bottom).
func (inst *ChartDriver) cellRowAt(cx float64, cy float64) (row int64, ok bool) {
	g := &inst.grid
	col, key := int(math.Floor(cx)), int(math.Floor(cy))
	if col < 0 || col >= g.nCols || key < 0 || key >= g.nRows {
		return 0, false
	}
	row = g.rows[(g.nRows-1-key)*g.nCols+col]
	return row, row >= 0
}

// nearestRow is the lanes reading's hit test: the nearest declared point with
// each axis divided by its visible span, so "nearest" means nearest ON SCREEN
// at any zoom and on any aspect ratio — a raw plot-space distance would snap to
// whichever axis happens to carry the larger numbers. Past chartClickTol of the
// viewport nothing is picked: a click on empty space must not drag the whole
// dock's row cursor to some far-off point.
func (inst *ChartDriver) nearestRow(cx float64, cy float64, spanX float64, spanY float64) (row int64, ok bool) {
	if !(spanX > 0) || !(spanY > 0) {
		return 0, false
	}
	mark := inst.activeMark()
	best := math.Inf(1)
	for i := range inst.lanes {
		l := &inst.lanes[i]
		for j := range l.xs {
			x, y := l.pointAt(j, mark)
			if math.IsNaN(x) || math.IsNaN(y) {
				continue
			}
			dx, dy := (x-cx)/spanX, (y-cy)/spanY
			if d := dx*dx + dy*dy; d < best {
				best, row, ok = d, l.rows[j], true
			}
		}
	}
	if best > chartClickTol*chartClickTol {
		return 0, false
	}
	return row, ok
}

// pointAt is where a lane's point j is drawn under a mark: dodged for grouped
// bars, at the top of its segment for a stack.
func (inst *chartLane) pointAt(j int, mark chartMarkE) (x float64, y float64) {
	x, y = inst.xs[j], inst.ys[j]
	switch mark {
	case chartMarkBar:
		x = inst.barXs[j]
	case chartMarkStacked:
		if inst.stackYs != nil {
			y = inst.stackYs[j]
		}
	}
	return
}

// rebuild folds the result into the drawing model, keyed on (executed, schema
// pointer). A contract violation in the DATA rejects the whole result with the
// offending row named — never a silently partial picture.
func (inst *ChartDriver) rebuild(rec arrow.RecordBatch, schema *arrow.Schema, k chartClaim) {
	if inst.foldedOnce && inst.forSchema == schema && inst.pendingExecuted.Equal(inst.forExecuted) {
		return
	}
	inst.forSchema = schema
	inst.forExecuted = inst.pendingExecuted
	inst.foldedOnce = true
	inst.foldGen++
	inst.foldErr = ""
	inst.truncated = 0
	inst.droppedSeries = 0
	inst.points = 0
	inst.lanes = nil
	inst.catLabels = nil
	inst.labelOrder, inst.labelsCapped = nil, false
	inst.hasRange = k.reading == chartReadingLanes && k.loCol >= 0 && k.hiCol >= 0
	inst.hasLabels = k.reading == chartReadingLanes && k.labelCol >= 0
	inst.rangeLo, inst.rangeHi, inst.rangeLogOK, inst.rangeSwapped = math.Inf(1), math.Inf(-1), true, 0
	inst.grid = chartGrid{}
	inst.xMin, inst.yMin = math.Inf(1), math.Inf(1)
	inst.xMax, inst.yMax = math.Inf(-1), math.Inf(-1)
	inst.reading = k.reading
	inst.xAxis = k.xAxis
	inst.xPerSeries = k.xCol < 0 && k.seriesCol >= 0
	// With no `x` the axis title says what the numbers on it are. It is not
	// backticked anywhere it is printed as a column name would be, because
	// there is no such column to look for in the result.
	switch {
	case k.xCol >= 0:
		inst.xName = pathColumnLabel(schema.Field(k.xCol).Name)
	case inst.xPerSeries:
		inst.xName = "row in series"
	default:
		inst.xName = "row"
	}

	rows := rec.NumRows()
	if rows > chartMaxRows {
		inst.truncated = rows - chartMaxRows
		rows = chartMaxRows
	}
	if k.reading == chartReadingGrid {
		inst.foldGrid(rec, schema, k, rows)
		return
	}
	inst.foldLanes(rec, schema, k, rows)
}

// foldLanes builds one chartLane per (group, lane) pair. The group order is the
// groups' first appearance, so the legend reads in the order the query emitted.
func (inst *ChartDriver) foldLanes(rec arrow.RecordBatch, schema *arrow.Schema, k chartClaim, rows int64) {
	groups := []string{""}
	groupIdx := map[string]int{"": 0}
	if k.seriesCol >= 0 {
		groups, groupIdx = groups[:0], make(map[string]int, 8)
		for row := range rows {
			g := chartKeyLabel(rec, k.seriesCol, row)
			if _, seen := groupIdx[g]; !seen {
				groupIdx[g] = len(groups)
				groups = append(groups, g)
			}
		}
	}

	type slot struct {
		group int
		col   int
	}
	slots := make([]slot, 0, len(groups)*len(k.laneCols))
	for gi := range groups {
		for _, col := range k.laneCols {
			slots = append(slots, slot{group: gi, col: col})
		}
	}
	if len(slots) > chartMaxSeries {
		inst.droppedSeries = len(slots) - chartMaxSeries
		slots = slots[:chartMaxSeries]
	}

	// One legend entry per label: the port merges same-label items into one
	// palette slot, so a duplicate column name must be disambiguated or two
	// distinct lanes would silently become one.
	taken := make(map[string]bool, len(slots))
	inst.lanes = make([]chartLane, len(slots))
	slotsOfGroup := make([][]int, len(groups))
	for si, s := range slots {
		name := pathColumnLabel(schema.Field(s.col).Name)
		label := name
		switch {
		case k.seriesCol < 0:
		case len(k.laneCols) == 1:
			label = groups[s.group]
		default:
			label = groups[s.group] + " · " + name
		}
		for n := 2; taken[label]; n++ {
			label = fmt.Sprintf("%s (%d)", name, n)
		}
		taken[label] = true
		inst.lanes[si] = chartLane{label: label, name: name, minY: math.Inf(1)}
		slotsOfGroup[s.group] = append(slotsOfGroup[s.group], si)
	}
	inst.yName = ""
	if len(inst.lanes) == 1 {
		inst.yName = inst.lanes[0].label
	}

	var keyer *chartKeyer
	if k.xAxis == chartAxisCategorical {
		keyer = newChartKeyer(chartAxisCategorical)
	}
	// One ordinal counter per group, for the implicit abscissa of a result with
	// no `x` (§SD2). Numbering restarts inside each `series` rather than running
	// once over the whole result, so the groups OVERLAY the way they would on a
	// real key — a single global counter would lay them out end to end, which is
	// a picture of the row order rather than of the groups. It costs one
	// int64 per group, so it is allocated whether or not the axis needs it.
	ordinals := make([]int64, len(groups))
	group := 0
	for row := range rows {
		if k.seriesCol >= 0 {
			group = groupIdx[chartKeyLabel(rec, k.seriesCol, row)]
		}
		if len(slotsOfGroup[group]) == 0 {
			// A series past the cap: not drawn, so its rows neither widen the
			// axis nor name a category on it.
			continue
		}
		ordinals[group]++
		x := inst.foldX(rec, k, row, keyer, ordinals[group])
		if !math.IsNaN(x) {
			inst.xMin, inst.xMax = math.Min(inst.xMin, x), math.Max(inst.xMax, x)
		}
		for _, si := range slotsOfGroup[group] {
			l := &inst.lanes[si]
			y, ok := numericCellValue(rec.Column(slots[si].col), row)
			if !ok {
				y, l.nulls = math.NaN(), l.nulls+1
			} else {
				l.minY = math.Min(l.minY, y)
				inst.yMin, inst.yMax = math.Min(inst.yMin, y), math.Max(inst.yMax, y)
			}
			l.xs = append(l.xs, x)
			l.ys = append(l.ys, y)
			l.rows = append(l.rows, row)
			if inst.hasRange {
				inst.foldRange(l, rec, k, row, x, y)
			}
			if k.labelCol >= 0 {
				l.labels = append(l.labels, formatCell(rec, k.labelCol, row))
			}
			if k.tipCol >= 0 {
				l.tipTexts = append(l.tipTexts, formatCell(rec, k.tipCol, row))
			}
			inst.points++
		}
	}
	if keyer != nil {
		// Categorical keys never remap: finish leaves them in the
		// first-appearance order the fold already assigned positions from.
		inst.catLabels, _ = keyer.finish()
	}

	inst.logOK = len(inst.lanes) > 0
	for i := range inst.lanes {
		if !(inst.lanes[i].minY > 0) {
			inst.logOK = false
		}
	}
	inst.logXOK = inst.xAxis == chartAxisNumeric && !math.IsInf(inst.xMin, 0) && inst.xMin > 0
	inst.barSlot = inst.computeBarSlot()
	inst.applyBarOffsets()
	inst.foldStack()
	inst.foldHorizontal()
	if k.labelCol >= 0 || k.tipCol >= 0 || inst.hasRange {
		inst.foldLabels(rec, k)
	}
}

// foldRange keeps one point's `lo` and `hi`, and the Range mark's whisker
// where the point has a value and both bounds: from the smaller bound to the
// larger, whether or not the value lies between them. The whisker ends are
// kept apart from the values, for the fit and the log axis under Range
// alone.
func (inst *ChartDriver) foldRange(l *chartLane, rec arrow.RecordBatch, k chartClaim, row int64, x float64, y float64) {
	lo, okLo := numericCellValue(rec.Column(k.loCol), row)
	hi, okHi := numericCellValue(rec.Column(k.hiCol), row)
	if !okLo {
		lo = math.NaN()
	}
	if !okHi {
		hi = math.NaN()
	}
	l.rangeLo = append(l.rangeLo, lo)
	l.rangeHi = append(l.rangeHi, hi)
	if !okLo || !okHi || math.IsNaN(x) || math.IsNaN(y) {
		return
	}
	if lo > hi {
		inst.rangeSwapped++
	}
	low, high := min(lo, hi), max(lo, hi)
	// Unclamped: a value outside its range keeps its dot apart from the
	// whisker, which spans exactly the bounds.
	l.rangeXs = append(l.rangeXs, x)
	l.rangeYs = append(l.rangeYs, y)
	l.rangeNeg = append(l.rangeNeg, y-low)
	l.rangePos = append(l.rangePos, high-y)
	inst.rangeLo, inst.rangeHi = math.Min(inst.rangeLo, low), math.Max(inst.rangeHi, high)
	if !(low > 0) {
		inst.rangeLogOK = false
	}
}

// logAvailable is whether this result admits a log axis under the active
// mark: every value positive, and under Range every whisker end as well.
func (inst *ChartDriver) logAvailable() bool {
	return inst.logAvailableFor(inst.activeMark())
}

func (inst *ChartDriver) logAvailableFor(mark chartMarkE) bool {
	return inst.logOK && (mark != chartMarkRange || inst.rangeLogOK)
}

// foldLabels builds, once per fold, the hover of each point that has a
// label or a tip, or of every point when the result carries a range, and
// the row order labels are placed in. Past chartMaxLabelled such points
// none is kept, and the status says so.
func (inst *ChartDriver) foldLabels(rec arrow.RecordBatch, k chartClaim) {
	var order []chartLabelRef
	for i := range inst.lanes {
		l := &inst.lanes[i]
		for j := range l.xs {
			if math.IsNaN(l.xs[j]) || math.IsNaN(l.ys[j]) {
				continue
			}
			// Under a range every value gets a hover, which reads its bounds
			// where it has them.
			named := l.labels != nil && l.labels[j] != ""
			tipped := l.tipTexts != nil && l.tipTexts[j] != ""
			if named || tipped || l.rangeLo != nil {
				order = append(order, chartLabelRef{lane: int32(i), point: int32(j)})
			}
		}
	}
	if len(order) > chartMaxLabelled {
		inst.labelsCapped = true
		return
	}
	slices.SortStableFunc(order, func(a, b chartLabelRef) int {
		return cmp.Compare(inst.lanes[a.lane].rows[a.point], inst.lanes[b.lane].rows[b.point])
	})
	for i := range inst.lanes {
		l := &inst.lanes[i]
		l.tips = make([]string, len(l.xs))
		l.tipXs = make([]string, len(l.xs))
	}
	for _, r := range order {
		l := &inst.lanes[r.lane]
		j := r.point
		l.tipXs[j] = chartNum(l.xs[j])
		if k.xCol >= 0 {
			l.tipXs[j] = chartKeyLabel(rec, k.xCol, l.rows[j])
		}
	}
	inst.labelOrder = order
	inst.composeTips()
}

// composeTips builds each hovered point's text, one fact a line: its `x`
// and its value under the axis titles, its range, and its tip. The label
// is the hover's title, drawn above it. A chart of one lane names the
// value by the y axis's title, one of several by the lane's label.
func (inst *ChartDriver) composeTips() {
	xTitle, yTitle := inst.axisTitles()
	inst.tipsTitles = [2]string{xTitle, yTitle}
	for _, r := range inst.labelOrder {
		l := &inst.lanes[r.lane]
		j := r.point
		valueName := l.label
		if len(inst.lanes) == 1 && yTitle != "" {
			valueName = yTitle
		}
		var b strings.Builder
		b.WriteString(xTitle + ": " + l.tipXs[j] + "\n" + valueName + ": " + chartNum(l.ys[j]))
		if l.rangeLo != nil && !math.IsNaN(l.rangeLo[j]) && !math.IsNaN(l.rangeHi[j]) {
			b.WriteString("\nrange " + chartNum(l.rangeLo[j]) + " – " + chartNum(l.rangeHi[j]))
		}
		if l.tipTexts != nil && l.tipTexts[j] != "" {
			b.WriteString("\n" + l.tipTexts[j])
		}
		l.tips[j] = b.String()
	}
}

// foldHorizontal carries the bar positions, and under a range the dots' and
// whiskers' positions, over to a horizontal chart's vertical axis once per
// fold, so flipping the orientation is a redraw and allocates nothing per
// frame.
func (inst *ChartDriver) foldHorizontal() {
	flip := func(xs []float64) []float64 {
		if inst.xAxis != chartAxisCategorical {
			return xs
		}
		out := make([]float64, len(xs))
		for i, x := range xs {
			out[i] = inst.hpos(x)
		}
		return out
	}
	for i := range inst.lanes {
		inst.lanes[i].hBarPos = flip(inst.lanes[i].barXs)
		inst.lanes[i].rangeHPos = flip(inst.lanes[i].rangeXs)
		if inst.hasRange {
			inst.lanes[i].hXs = flip(inst.lanes[i].xs)
		}
	}
	inst.hStackPos = flip(inst.stackPos)
}

// foldStack lays the lanes out for the Stacked mark: one bar per distinct x,
// the lanes stacked on it in legend order, positive values upward from zero
// and negative ones downward, as implot's BarGroups draws them. Two values of
// one lane at the same x add up. The segment tops are those with every series
// shown; hiding one in the legend restacks the drawing, not the hit test.
func (inst *ChartDriver) foldStack() {
	inst.stackPos, inst.stackVals = nil, nil
	inst.stackLo, inst.stackHi = 0, 0
	if len(inst.lanes) < 2 {
		return
	}
	at := make(map[float64]int)
	for i := range inst.lanes {
		for _, x := range inst.lanes[i].xs {
			if _, seen := at[x]; !seen && !math.IsNaN(x) {
				at[x] = 0
				inst.stackPos = append(inst.stackPos, x)
			}
		}
	}
	sort.Float64s(inst.stackPos)
	for g, x := range inst.stackPos {
		at[x] = g
	}
	n := len(inst.stackPos)
	posTop, negTop := make([]float64, n), make([]float64, n)
	inst.stackVals = make([][]float64, len(inst.lanes))
	for i := range inst.lanes {
		l := &inst.lanes[i]
		vals := make([]float64, n)
		for g := range vals {
			vals[g] = math.NaN()
		}
		for j, x := range l.xs {
			if y := l.ys[j]; !math.IsNaN(x) && !math.IsNaN(y) {
				g := at[x]
				if math.IsNaN(vals[g]) {
					vals[g] = y
				} else {
					vals[g] += y
				}
			}
		}
		tops := make([]float64, n)
		for g, v := range vals {
			if math.IsNaN(v) {
				tops[g] = math.NaN()
				continue
			}
			acc := &posTop[g]
			if v < 0 {
				acc = &negTop[g]
			}
			*acc += v
			tops[g] = *acc
			inst.stackHi = math.Max(inst.stackHi, posTop[g])
			inst.stackLo = math.Min(inst.stackLo, negTop[g])
		}
		inst.stackVals[i] = vals
		l.stackYs = make([]float64, len(l.xs))
		for j, x := range l.xs {
			if math.IsNaN(x) || math.IsNaN(l.ys[j]) {
				l.stackYs[j] = math.NaN()
				continue
			}
			l.stackYs[j] = tops[at[x]]
		}
	}
}

// foldX projects one x cell onto the axis §SD2 chose for it. ordinal is the
// row's 1-based position within its own series, used only when the result
// carries no `x` column at all.
func (inst *ChartDriver) foldX(rec arrow.RecordBatch, k chartClaim, row int64, keyer *chartKeyer, ordinal int64) (x float64) {
	switch k.xAxis {
	case chartAxisRow:
		return float64(ordinal)
	case chartAxisNumeric:
		v, ok := numericCellValue(rec.Column(k.xCol), row)
		if !ok {
			return math.NaN()
		}
		return v
	case chartAxisTemporal:
		ms, ok := temporalCellMS(rec.Column(k.xCol), int(row), false)
		if !ok {
			return math.NaN()
		}
		return float64(ms) / 1000
	}
	return float64(keyer.add(chartKeyLabel(rec, k.xCol, row), 0))
}

// computeBarSlot is the x span one group of bars divides (§SD4): 1 on a
// categorical axis, and the smallest positive gap between distinct x values on
// a continuous one — the widest bars that cannot overlap their neighbours.
func (inst *ChartDriver) computeBarSlot() (slot float64) {
	// A categorical axis divides one, and so does the implicit row number:
	// consecutive ordinals ARE a gap of one, so taking the short way out skips
	// sorting every point of a hundred-thousand-row result to rediscover it.
	if inst.xAxis == chartAxisCategorical || inst.xAxis == chartAxisRow {
		return 1
	}
	xs := make([]float64, 0, inst.points)
	for i := range inst.lanes {
		for _, x := range inst.lanes[i].xs {
			if !math.IsNaN(x) {
				xs = append(xs, x)
			}
		}
	}
	if len(xs) < 2 {
		return 1
	}
	sort.Float64s(xs)
	slot = math.Inf(1)
	for i := 1; i < len(xs); i++ {
		if d := xs[i] - xs[i-1]; d > 0 && d < slot {
			slot = d
		}
	}
	if math.IsInf(slot, 1) {
		return 1 // every x identical
	}
	return slot
}

// applyBarOffsets precomputes the dodged x of every point, so a bar chart of a
// hundred thousand points does not rebuild its abscissa every frame.
func (inst *ChartDriver) applyBarOffsets() {
	n := len(inst.lanes)
	if n == 0 {
		return
	}
	w := inst.barWidth()
	for i := range inst.lanes {
		l := &inst.lanes[i]
		off := (float64(i)+0.5)*w - 0.4*inst.barSlot
		l.barXs = make([]float64, len(l.xs))
		for j, x := range l.xs {
			l.barXs[j] = x + off
		}
	}
}

// foldGrid pivots the long (x, y, z) form into the dense matrix implot's
// Heatmap takes, row 0 at the TOP. A repeated cell rejects the whole result:
// last-write-wins would fabricate a matrix the query never asked for.
func (inst *ChartDriver) foldGrid(rec arrow.RecordBatch, schema *arrow.Schema, k chartClaim, rows int64) {
	inst.yName = pathColumnLabel(schema.Field(k.yCol).Name)
	inst.zName = pathColumnLabel(schema.Field(k.zCol).Name)
	xk, yk := newChartKeyer(k.xAxis), newChartKeyer(k.yAxis)
	provX := make([]int, rows)
	provY := make([]int, rows)
	zs := make([]float64, rows)
	zArr := rec.Column(k.zCol)
	for row := range rows {
		provX[row] = xk.add(chartKeyLabel(rec, k.xCol, row), chartKeySort(rec, k.xCol, row, k.xAxis))
		provY[row] = yk.add(chartKeyLabel(rec, k.yCol, row), chartKeySort(rec, k.yCol, row, k.yAxis))
		z, ok := numericCellValue(zArr, row)
		if !ok {
			z = math.NaN()
		}
		zs[row] = z
	}
	xLabels, xRemap := xk.finish()
	yLabels, yRemap := yk.finish()
	nCols, nRows := len(xLabels), len(yLabels)
	if k.yAxis == chartAxisCategorical && nRows > 1 {
		// Categorical rows read top-down in query ORDER BY, matching
		// horizontal bar charts and tables (key nRows-1 is row 0 = top).
		slices.Reverse(yLabels)
		for i, slot := range yRemap {
			yRemap[i] = nRows - 1 - slot
		}
	}
	if nCols*nRows > chartMaxCells {
		inst.foldErr = fmt.Sprintf("This grid would be %s × %s = %s cells, past the %s the panel draws "+
			"(ADR-0172). Aggregate the keys coarser — a heatmap that dense is a texture, not a reading.",
			humanize.Comma(int64(nCols)), humanize.Comma(int64(nRows)),
			humanize.Comma(int64(nCols*nRows)), humanize.Comma(chartMaxCells))
		return
	}

	g := chartGrid{xLabels: xLabels, yLabels: yLabels, nRows: nRows, nCols: nCols,
		vmin: math.Inf(1), vmax: math.Inf(-1)}
	g.values = make([]float64, nCols*nRows)
	g.rows = make([]int64, nCols*nRows)
	for i := range g.values {
		g.values[i] = math.NaN()
		g.rows[i] = -1
	}
	for row := range rows {
		dc := xRemap[provX[row]]
		dr := nRows - 1 - yRemap[provY[row]] // row 0 = the top = the LAST key
		idx := dr*nCols + dc
		if g.rows[idx] >= 0 {
			inst.foldErr = fmt.Sprintf("Row %s repeats the cell (x = %s, y = %s), which row %s already filled. "+
				"A heatmap needs one row per cell, so the panel draws nothing until that holds — "+
				"`GROUP BY x, y` with an aggregate over `z` collapses the duplicates.",
				humanize.Comma(row), xLabels[dc], yLabels[nRows-1-dr], humanize.Comma(g.rows[idx]))
			return
		}
		g.values[idx] = zs[row]
		g.rows[idx] = row
		if !math.IsNaN(zs[row]) {
			g.vmin, g.vmax = math.Min(g.vmin, zs[row]), math.Max(g.vmax, zs[row])
		}
		inst.points++
	}
	for _, r := range g.rows {
		if r < 0 {
			g.holes++
		}
	}
	if math.IsInf(g.vmin, 1) {
		g.vmin, g.vmax = 0, 1 // every cell NULL
	}
	inst.grid = g
	inst.logOK = g.vmin > 0
}

// staticWarning returns a concise note for static exports when information was
// omitted or options failed, and "" otherwise.
func (inst *ChartDriver) staticWarning() string {
	var parts []string
	if inst.labelsLeft > 0 && inst.reading == chartReadingLanes {
		noun := "labels"
		if inst.labelsLeft == 1 {
			noun = "label"
		}
		parts = append(parts, fmt.Sprintf("%s point %s omitted for space", humanize.Comma(int64(inst.labelsLeft)), noun))
	}
	if inst.droppedSeries > 0 {
		parts = append(parts, fmt.Sprintf("%d more series not shown (cap %d)", inst.droppedSeries, chartMaxSeries))
	}
	if inst.truncated > 0 {
		parts = append(parts, fmt.Sprintf("%s more rows not read (cap %s)", humanize.Comma(inst.truncated), humanize.Comma(chartMaxRows)))
	}
	parts = append(parts, inst.optsNotes...)
	if inst.reading == chartReadingLanes {
		for _, n := range inst.colorsUnmatched() {
			parts = append(parts, fmt.Sprintf("`chart_opts.colors` names no series %q", n))
		}
	}
	return strings.Join(parts, " · ")
}

// statusLine reports the shape actually drawn — including what was capped and,
// for a grid, that its cells are ORDINAL. A heatmap over the distinct keys of a
// GROUP BY is a matrix, and reading equal cell widths as a numeric spacing is
// exactly the mistake the line exists to prevent (§SD2).
func (inst *ChartDriver) statusLine() string {
	var b strings.Builder
	if inst.reading == chartReadingGrid {
		g := &inst.grid
		fmt.Fprintf(&b, "%s × %s cells over the distinct `%s` and `%s` (equal width — not to numeric scale)",
			humanize.Comma(int64(g.nCols)), humanize.Comma(int64(g.nRows)), inst.xName, inst.yName)
		fmt.Fprintf(&b, " · z %s – %s", chartNum(g.vmin), chartNum(g.vmax))
		if g.holes > 0 {
			fmt.Fprintf(&b, " · %s cells empty", humanize.Comma(int64(g.holes)))
		}
		if len(g.xLabels) > chartMaxTickLabels || len(g.yLabels) > chartMaxTickLabels {
			fmt.Fprintf(&b, " · tick labels dropped past %d keys", chartMaxTickLabels)
		}
	} else {
		var nulls int
		for i := range inst.lanes {
			nulls += inst.lanes[i].nulls
		}
		fmt.Fprintf(&b, "%d series · %s points · x: ", len(inst.lanes),
			humanize.Comma(int64(inst.points)))
		switch inst.xAxis {
		case chartAxisRow:
			// Said out loud, because the abscissa is the panel's and not the
			// query's: nothing in the result measured it. The per-series form
			// says the extra part — that row 3 of one group is drawn beside row
			// 3 of another because they are both third, not because anything
			// says they belong together.
			if inst.xPerSeries {
				b.WriteString("the row number inside each `series` (implicit — the result has no `x`)")
			} else {
				b.WriteString("the row number, in result order (implicit — the result has no `x`)")
			}
		case chartAxisCategorical:
			fmt.Fprintf(&b, "`%s` (%s categories, in row order)", inst.xName,
				humanize.Comma(int64(len(inst.catLabels))))
			if len(inst.catLabels) > chartMaxTickLabels {
				fmt.Fprintf(&b, " · tick labels dropped past %d", chartMaxTickLabels)
			}
		case chartAxisTemporal:
			fmt.Fprintf(&b, "`%s` (time, UTC)", inst.xName)
		default:
			fmt.Fprintf(&b, "`%s`", inst.xName)
		}
		if nulls > 0 && inst.activeMark() == chartMarkLine {
			fmt.Fprintf(&b, " · %s nulls (the line breaks; nothing is interpolated)", humanize.Comma(int64(nulls)))
		} else if nulls > 0 {
			fmt.Fprintf(&b, " · %s nulls, drawn as nothing", humanize.Comma(int64(nulls)))
		}
		if inst.droppedSeries > 0 {
			fmt.Fprintf(&b, " · %d more series not shown (cap %d — GROUP BY coarser)",
				inst.droppedSeries, chartMaxSeries)
		}
	}
	for _, n := range inst.optsNotes {
		b.WriteString(" · " + n)
	}
	for _, n := range inst.laneNotes {
		b.WriteString(" · " + n)
	}
	if inst.optsMarkSet && !slices.Contains(inst.availableMarks(), inst.optsMark) {
		fmt.Fprintf(&b, " · `chart_opts.mark` %s is not offered for this result", chartMarkName(inst.optsMark))
	}
	if !inst.horizontalSet && inst.optsHorizontalSet && inst.optsHorizontal && inst.reading == chartReadingLanes &&
		!inst.horizontalActive(inst.activeMark()) {
		b.WriteString(" · `chart_opts.orientation` horizontal lays only bar, stacked and range charts on their side")
	}
	if inst.labelsLeft > 0 && inst.reading == chartReadingLanes {
		fmt.Fprintf(&b, " · no room for %s of the labels (hover a point to read its name, or zoom in)", humanize.Comma(int64(inst.labelsLeft)))
	}
	if inst.labelsCapped && inst.hasLabels {
		fmt.Fprintf(&b, " · more than %s labelled points, so no label or hover is drawn (filter or LIMIT to label them)", humanize.Comma(chartMaxLabelled))
	} else if inst.labelsCapped {
		fmt.Fprintf(&b, " · more than %s points, so hovering reads no values or ranges (filter or LIMIT to read them)", humanize.Comma(chartMaxLabelled))
	}
	if inst.logWanted() && !inst.logAvailable() && inst.reading == chartReadingLanes {
		if inst.logOK {
			b.WriteString(" · log y is off: a range's bound is zero or negative")
		} else {
			b.WriteString(" · log y is off: a value is zero or negative")
		}
	}
	if inst.optsLogX && !inst.logXActive() && inst.reading == chartReadingLanes {
		b.WriteString(" · log x is off: x must be numeric and positive on a continuous mark")
	}
	if inst.reading == chartReadingLanes {
		for _, n := range inst.colorsUnmatched() {
			fmt.Fprintf(&b, " · `chart_opts.colors` names no series %q", n)
		}
	}
	if len(inst.optsStep) > 0 && inst.reading == chartReadingLanes {
		if !stepMark(inst.activeMark()) {
			b.WriteString(" · `chart_opts.step` draws step lines only under line and scatter")
		}
		for _, n := range inst.stepUnmatched() {
			fmt.Fprintf(&b, " · `chart_opts.step` names no series %q", n)
		}
	}
	if inst.rangeSwapped > 0 && inst.activeMark() == chartMarkRange {
		fmt.Fprintf(&b, " · %s ranges have `lo` above `hi`, drawn from the smaller to the larger", humanize.Comma(int64(inst.rangeSwapped)))
	}
	if inst.truncated > 0 {
		fmt.Fprintf(&b, " · %s more rows not read (cap %s)",
			humanize.Comma(inst.truncated), humanize.Comma(chartMaxRows))
	}
	return b.String()
}

// chartNum formats a magnitude for the status line at a readable precision.
func chartNum(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return humanize.Comma(int64(v))
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

// renderChartTab is the dock-tab entry (spec.Render): frame plumbing around the
// PanelI dispatch, mirroring the Distribution tab's.
func (inst *PlayApp) renderChartTab(rec arrow.RecordBatch, schema *arrow.Schema, loading bool, err error, executed time.Time) {
	inst.renderGuideReturn(chartPaneId)
	if loading && rec == nil {
		inst.renderResultsLoading()
		return
	}
	if err != nil && rec == nil {
		inst.renderResultsFailed()
		return
	}
	if rec == nil {
		inst.renderPaneReject(chartPanel{driver: inst.chartDriver}, "", nil, nil)
		return
	}
	inst.chartDriver.noteExecuted(executed)
	inputs := map[ChannelID]channelInput{
		chMain: {node: inst.resolvedTabNode("chart"), rec: rec, schema: schema, sig: inst.frameSig},
	}
	// The `chart_opts` CTE by name, on its own lane as the Series tab runs
	// `scores`: a settings row that changes must not rerun the chart's own
	// result. Offered only when the split has one.
	var notes []string
	if r, s := inst.demandOptionalNode("chart-", chartOptsNodeID, &inst.chartOptsLane, &notes); r != nil || s != nil {
		inputs[chChartOpts] = channelInput{node: chartOptsNodeID, rec: r, schema: s, sig: inst.frameSig}
		if r != nil {
			defer r.Release()
		}
	}
	inst.chartDriver.laneNotes = notes
	panel := chartPanel{driver: inst.chartDriver}
	if reject := dispatchPanel(panel, inputs, inst.sigEmit); reject != "" {
		inst.renderPaneReject(panel, reject, inputs, schema)
	}
}
