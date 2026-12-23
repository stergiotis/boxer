package imagescope

import (
	"context"
	"image"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/science/imaging/decode"
	"github.com/stergiotis/boxer/public/science/imaging/display"
	"github.com/stergiotis/boxer/public/science/imaging/regions"
	"github.com/stergiotis/boxer/public/science/imaging/tiles"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/imageview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// Hover help. The texts are constants beside the render code so a scene can
// read them and the help book can quote them (keelson-app A5).
const (
	tipOpen = "Open an image file: PNG, JPEG, or a format this host registered a reader for — the window lists them while it is empty. A file is recognised by its first bytes, not its name. The system file picker chooses it: this app never sees your filesystem, only the one file you pick, which is read once, whole — a file larger than the picker's read limit (64 MiB unless the host raises it) is refused."

	tipSample = "Open a synthetic image made from its own coordinates — nothing measured — to try the controls on; bands is a stack of three times and four bands."

	tipPlacement = "Where the pixels are, as the file states it. Coordinates in a reference system are given as that system defines them, labelled with its code and not converted; on the sky they are decimal degrees. The readout under the image gives the pointer's coordinates."

	tipFit = "Show the whole image. Smaller than it is, the image is drawn from means of blocks of samples; the line under it says so."

	tipActual = "One sample per screen pixel."

	tipClearRegion = "Remove the mark and its statistics. The regions kept stay."

	tipAsStored = "A colour image as its samples say: red, green and blue through one set of limits, over a checkerboard where it is transparent. A greyscale image through its colour map."

	tipPlane = "This plane by itself, through a colour map, under limits of its own."

	tipLimitsData = "Limits at the smallest and largest value of the plane shown. One extreme sample is enough to set them."

	tipLimitsNominal = "Limits at the range the sample kind can hold: 0 to 255, 0 to 65535, −32768 to 32767 or the signed 32-bit range. A float plane has none."

	tipLimitsPercentile = "Limits at two percentiles of the plane shown, counted over the whole plane, so a few extreme samples cannot pull them wide. Samples outside the limits are drawn at the ends of the colour map; they are not changed."

	tipTransfer = "How a value between the limits becomes a level of the colour map. A stretch changes what is easy to see, not the samples: the readout and the statistics are the same under every one."

	tipInvert = "Run the colour map backwards."

	tipFlag = "Draw samples below the lower limit and above the upper limit in two marker colours instead of the ends of the colour map. At a reduced level the mark is on a mean of samples, so a few clipped samples inside a block can go unmarked."

	tipPalette = "The colour map for a single plane: a plain grey ramp, or one of the design system's perceptually uniform sequential and diverging scales."

	tipSmooth = "Interpolate between samples when the image is magnified. Off, each sample is a square, which is what it is."

	tipHandover = "Publish the stored samples of the marked region — or of the whole image when none is marked — as a dataset, one row per pixel, and open play on it with a query that restates the statistics table. At most about four million pixels are sent."
)

// App is one image scope window.
type App struct {
	// ioCtx is app.ContextOf(mountCtx): the ctx its persist and bus calls
	// run under when no call of its own carries one.
	ioCtx context.Context
	// ids is the per-instance WidgetIdStack. The host pre-pushes a
	// window-unique salt onto it before every Frame() call (ADR-0026 §SD9),
	// so every widget id the app derives is unique across all concurrently
	// open instances. Captured from ctx.Ids() in Mount; the app must NOT
	// Reset() it.
	ids *c.WidgetIdStack

	logger zerolog.Logger
	// bus carries the file picker, the publish and the open of play; nil on
	// hosts without a runtime (the tour stage), where a sample still opens.
	bus app.BusI
	// tasks runs the open, a measurement and the handover as keelson tasks
	// owned by this window; nil where there is no runtime.
	tasks task.TaskApiI
	scope *lifetime.Scope

	// viewer is the image widget. Its tile workers, its level build and its
	// histogram count are goroutines of the widget's own, stopped by Close
	// at Unmount.
	viewer *imageview.Viewer

	// open is the one-shot runner an image is read, decoded or made on (W2).
	// img and openNote are the render goroutine's copies, taken at the top
	// of Frame; a failed open is the
	// board's open record. openGen counts opens started and landedGen the last
	// that ended, so open_sample settles on the open it caused
	// (sampleCallGen is the generation at the call).
	open bgjob.Runner[opened]
	pic  *tiles.Store
	// arriving is a store an open in flight has started filling, handed
	// over so the window shows it as it fills; prev is what was shown
	// before it, put back if the open fails; openRecipe is the recipe the
	// store was first shown under, so the default can follow the data range
	// once it is known, unless the person changed it meanwhile.
	arriving      atomic.Pointer[tiles.Store]
	prev          *tiles.Store
	prevStk       *stackView
	prevShown     string
	openRecipe    display.Recipe
	openNote      string
	openGen       uint64
	landedGen     uint64
	sampleCallGen uint64

	// images are the window's images — the one opened and the results of
	// operations — and shownId the one pic is (ADR-0400 §M2); nextResult
	// numbers the results.
	images     []imageEntry
	shownId    string
	nextResult int
	// resultsCap replaces maxResultBytes when above zero; a test sets it.
	resultsCap int64

	// stk is the stack the image opened is a selection of, with that
	// selection; nil when the image is no stack's (ADR-0398 §M4). want is
	// the selection asked for, which the store shown follows: selectJob takes
	// it off the frame, selBusy says it is in flight, selectNote says what
	// the last one kept of the view, and the board's selection record why
	// it failed.
	// stackGen counts the stacks opened. lastTriple is the last three bands
	// chosen of this stack; posSlider holds the position sliders' bound
	// values, one per axis.
	stk        *stackView
	want       selection
	stackGen   uint64
	selectJob  bgjob.Keyed[*selected]
	selBusy    bool
	selectNote string
	lastTriple []int
	posSlider  []float64
	// selectRefusal is which of the decode seam's refusals the selection
	// record is,
	// for an entry the reader refused; zero otherwise.
	selectRefusal decode.RefusalE

	// readers is the registry files are read through; nil for the
	// process's (decode.Default). A test gives the window its own.
	// file is the file the image opened was read from, nil for a sample;
	// prevFile is the one before an open in flight, put back if it fails.
	// openRefusal is which of the decode seam's refusals the open record
	// is; zero
	// for a failure that is none (ADR-0398 §SD8, §M5).
	readers     *decode.Registry
	file        *openedFile
	prevFile    *openedFile
	openRefusal decode.RefusalE
	// compAsk is a composite asked for whose bands the stack's selection
	// shown does not hold yet: it is shown when the selection that does
	// lands (ADR-0401 §M2).
	compAsk *compositeAsk

	// measure recomputes the marked region's statistics when the image or
	// the region changes (W2); measured, measureErr and measuring are this
	// frame's reading of it. statsRec is the record the table draws, built
	// once per measurement.
	measure    bgjob.Keyed[*measurement]
	measured   *measurement
	measureErr error
	measuring  bool
	statsFor   *measurement
	statsRec   arrow.RecordBatch
	statsCols  []recordtable.Column
	grid       recordtable.State
	sort       recordtable.SortState

	// The handover to play: one publisher, so a repeat replaces the dataset,
	// and the outcome of the last request, written off the frame.
	pub          *adhocdata.Publisher
	handoverMu   sync.Mutex
	handoverBusy bool
	handoverNote string
	handoverErr  string

	// Bound values of the check boxes keep one address across frames. A box
	// writes its bound value between frames, so invert and flag are compared
	// with the recipe before the boxes are drawn, and set from it only by
	// syncChecks, after something else changed the recipe.
	invert, flag, smooth bool
	// linkedBox and layerShownBox are the composite's Linked box and each
	// layer's shown box.
	linkedBox     bool
	layerShownBox [display.MaxLayers]bool
	// param is the transfer function's parameter as the slider holds it:
	// the recipe's, or the function's default when the recipe gives none.
	param float64
	// problems is the window's problem board (ADR-0413,
	// imagescope_problems.go): the open, the selection, a refused change to
	// the view, a seed not applied, the jobs' failures and the requests
	// that failed. The states are the status row chip's and the panes'
	// badges'.
	problems           *problems.Board
	problemsChip       problemview.State
	problemsMeasure    problemview.State
	problemsRegions    problemview.State
	problemsOperations problemview.State

	// The window's phase, mirrored each frame, and the chip that draws it
	// (built in Mount; nil on the tour stage).
	phaseMachine *fsmview.Machine[phaseE]
	phaseChip    *fsmview.View[phaseE]

	// layout is the side pane, and note the last outcome the status
	// row says (imagescope_layout.go).
	layout sideLayout
	note   outcomeNote
	// instance is the window's key, which its layout probe is named by.
	instance uint64

	// frameCtx is the current frame's context, through which the controls
	// route their commands as the person (ADR-0269 §SD8); nil outside a
	// frame.
	frameCtx app.FrameContextI

	// The window's regions (ADR-0399 §M2, imagescope_regions.go): the list,
	// its revision, the one selected and the next label's number.
	regs      []regionEntry
	regRev    uint64
	selRegion string
	regLabels int
	// The tool in hand and what a gesture with it holds between frames:
	// the polygon being clicked, the shape a drag would add, whether a drag
	// moves the region selected, the pointer, a region a hit region
	// reported clicked, and the last refusal or note.
	tool          toolE
	polyDraft     []regions.Point
	dragPreview   *regions.Shape
	moving        bool
	hoverAt       imageview.PixelPoint
	hoverOk       bool
	pendingSelect string
	regionNote    string
	// toolNote is regionNote while it is about the last gesture on the
	// image: it is then said beside the tools, not in the regions' pane.
	toolNote string
	edit     regionEdit
	// drawCache keeps each region's drawing until its key changes; the
	// scratch slices hold one projected polyline at a time.
	drawCache          map[string]*drawnRegion
	scratchX, scratchY []float32
	// The figures and the profile, each computed as a task; the call
	// generations settle measure_region.
	regMeasures  map[string]*regionMeasure
	measureArea  bool
	regionJob    bgjob.Runner[measureBatch]
	regionJobErr string
	// regionBatch is the regions the last measurement of regions took, in
	// order, and regionNotDrawn how many it left out as not drawn on the
	// image shown: what measure_regions settles with.
	regionBatch                   []string
	regionNotDrawn                int
	regionCallGen, regionLanded   uint64
	regionActive, profileActive   bool
	profile                       *regionProfile
	profileErr                    string
	profileJob                    bgjob.Runner[regionProfile]
	profileCallGen, profileLanded uint64
	// The regions table and the profile table, rebuilt when what they
	// show changes.
	regTable        arrow.RecordBatch
	regTableIds     []string
	regTableKey     string
	regCols         []recordtable.Column
	regGrid         recordtable.State
	profileTable    arrow.RecordBatch
	profileTableFor *regionProfile
	profileCols     []recordtable.Column
	profileGrid     recordtable.State
	// The regions' handovers and documents: one publisher per dataset, the
	// outcome of each kind of request, and a document read off the frame.
	regionsPub, profilePub                         *adhocdata.Publisher
	regionsOut, profileOut, documentOut, recordOut outcome
	loadedDoc                                      atomic.Pointer[loadedDocument]

	// The run of an operation (ADR-0400 §M2, imagescope_run.go): the job,
	// the store it fills, what was shown before it, the call generations
	// that settle run_operation, its outcome and the last result's id.
	runJob                bgjob.Runner[ranResult]
	runArriving           atomic.Pointer[tiles.Store]
	runPrevShown          string
	runCallGen, runLanded uint64
	runActive             bool
	runErr, runNote       string
	lastResult            string
	panel                 panelState
}

var _ app.AppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{
		logger:     log.Logger,
		pub:        adhocdata.NewWindowPublisher(datasetAlias),
		regionsPub: adhocdata.NewWindowPublisher(regionsAlias),
		profilePub: adhocdata.NewWindowPublisher(profileAlias),
	}
	inst.bindIds(c.NewWidgetIdStack())
	inst.phaseMachine = newPhaseMachine()
	// A board only this window reads, for the tour and tests; Mount
	// replaces it with the registered one.
	inst.problems = problems.NewBoard(manifest.Id, 0, zerolog.Nop())
	return
}

// bindIds gives the app the id stack it derives widget ids from. The viewer
// keeps the stack it was made with, so a new stack means a new viewer,
// showing what the old one showed.
func (inst *App) bindIds(ids *c.WidgetIdStack) {
	if inst.ids == ids && inst.viewer != nil {
		return
	}
	inst.ids = ids
	old := inst.viewer
	inst.viewer = imageview.New(ids, "viewer", imageview.Options{Tasks: inst.tasks})
	if old != nil {
		if inst.pic != nil {
			_ = inst.viewer.SetSource(imageview.StoreSource(inst.pic), false)
			if _, single := old.Plane(); single {
				i, _ := old.Plane()
				_ = inst.viewer.SetPlane(i)
			}
			if layers, ok := old.Composite(); ok {
				hand, _ := old.LayerInHand()
				_ = inst.viewer.SetComposite(layers, old.CompositeLinked())
				_ = inst.viewer.SetLayerInHand(hand)
			} else {
				_ = inst.viewer.SetRecipe(old.Recipe())
			}
			if r, ok := old.Region(); ok {
				inst.viewer.SetRegion(r)
			}
		}
		old.Close()
	}
}

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }

// Mount wires the window and, when the sample seed names one, opens on it.
// A seed that names no sample, or a region seed that does not parse, is
// reported in the status row and the window opens empty or unmarked.
func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ioCtx = app.ContextOf(ctx)
	// The task API first: the viewer made for the host's id stack runs its
	// level build and histogram counts as tasks of this window.
	inst.tasks = task.ForApp(ctx)
	inst.bindIds(ctx.Ids())
	inst.logger = ctx.Log()
	inst.bus = ctx.Bus()
	inst.scope = ctx.Lifetime()
	inst.instance = ctx.InstanceKey()
	inst.problems = problems.Attach(ctx)
	inst.measure.Configure(inst.tasks, measureKind, measureTitle)
	inst.selectJob.Configure(inst.tasks, selectKind, selectTitle)
	inst.phaseChip = fsmview.New(inst.ids, "image-phase", inst.phaseMachine, fsmview.Options[phaseE]{
		Title:      "Image phase",
		Tethered:   true,
		BadgeTone:  phaseTone,
		AutoAnchor: true,
	})
	seed := SampleSeed.Get()
	if seed == "" {
		return
	}
	inst.applySeeds(seed, RegionSeed.Get())
	return
}

// applySeeds opens the window on the sample seed, with the region seed
// marked. A seed that is not applied is a warning event on the board
// (logged by the board): a sample seed naming no sample leaves the window
// empty, a region seed that does not parse leaves the image unmarked.
func (inst *App) applySeeds(sample string, region string) {
	if serr := checkSampleName(sample); serr != nil {
		inst.reportSeed("sample_seed_invalid", sampleSeedName+" names no sample, so the window opened empty. Pick a sample, or open a file.", sample, serr)
		return
	}
	var rect image.Rectangle
	if region != "" {
		var rerr error
		if rect, rerr = parseRegionSeed(region); rerr != nil {
			inst.reportSeed("region_seed_invalid", regionSeedName+" is not column, row, width, height, so the image opened unmarked. Mark a region on it.", region, rerr)
		}
	}
	inst.openSample(sample, rect)
}

// Unmount stops the jobs and the viewer's workers. An open in flight is
// dropped: the picker cannot be recalled, and what it returns is discarded.
func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	inst.open.Invalidate()
	inst.measure.Close()
	inst.selectJob.Close()
	inst.regionJob.Invalidate()
	inst.profileJob.Invalidate()
	inst.runJob.Invalidate()
	inst.viewer.Close()
	for _, rec := range []*arrow.RecordBatch{&inst.statsRec, &inst.regTable, &inst.profileTable} {
		if *rec != nil {
			(*rec).Release()
			*rec = nil
		}
	}
	inst.statsFor, inst.profileTableFor = nil, nil
	return
}

// Frame renders the app body. The host has already pre-pushed a
// window-unique salt onto inst.ids (ADR-0026 §SD9); the app must not Reset()
// the stack or wrap the body in an instance salt of its own.
func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.frameCtx = ctx
	inst.takeResults()
	inst.mirrorPhase()
	inst.renderBody()
	inst.frameCtx = nil
	return
}

// takeResults moves what the jobs left onto the instance once, at the top
// of the frame, so every pane below reads one stable value.
func (inst *App) takeResults() {
	inst.takeOpen()
	inst.demandSelection()
	inst.demandMeasurement()
	inst.takeRegionJobs()
	inst.takeRun()
	inst.takeLoadedDocument()
	inst.pruneDrawCache()
	inst.publishProblems()
}

// Hover texts of the method-dependent columns: the method's statement,
// where the number is (F3).
const (
	tipSamples = "Valid samples counted in the region."
	tipInvalid = "Samples left out as invalid: NaN in a float plane, and the stored value the planes declare invalid. Every other figure is over the valid samples only."
	tipSd      = "Standard deviation over the region's samples as the whole population (divisor n). It describes the region and estimates nothing beyond it."
	tipMedian  = "50th percentile, nearest rank: the smallest sample with at least half of the samples at or below it."
	tipP01     = "1st percentile, nearest rank."
	tipP99     = "99th percentile, nearest rank."
)

// statsColumns are the table's columns. A figure is written with six
// significant digits: a mean of 16-bit samples has no more to give, and
// fifteen would claim it had.
func (inst *App) statsColumns() []recordtable.Column {
	if inst.statsCols != nil {
		return inst.statsCols
	}
	figure := func(col int) func(row int64) recordtable.Cell {
		return func(row int64) recordtable.Cell {
			rec := inst.statsRec
			if rec == nil || row < 0 || row >= rec.NumRows() {
				return recordtable.Cell{}
			}
			return recordtable.Cell{Text: formatFigure(rec.Column(col).(*array.Float64).Value(int(row)))}
		}
	}
	inst.statsCols = []recordtable.Column{
		{Arrow: 0, Header: "plane", NoSort: true},
		{Arrow: 1, Header: "samples", Hover: tipSamples, NoSort: true},
		{Arrow: 2, Header: "invalid", Hover: tipInvalid, NoSort: true},
		{Arrow: 3, Header: "min", Cell: figure(3), Width: figureWidth, NoSort: true},
		{Arrow: 4, Header: "max", Cell: figure(4), Width: figureWidth, NoSort: true},
		{Arrow: 5, Header: "mean", Cell: figure(5), Width: figureWidth, NoSort: true},
		{Arrow: 6, Header: "sd", Hover: tipSd, Cell: figure(6), Width: figureWidth, NoSort: true},
		{Arrow: 7, Header: "median", Hover: tipMedian, Cell: figure(7), Width: figureWidth, NoSort: true},
		{Arrow: 8, Header: "1 %", Hover: tipP01, Cell: figure(8), Width: figureWidth, NoSort: true},
		{Arrow: 9, Header: "99 %", Hover: tipP99, Cell: figure(9), Width: figureWidth, NoSort: true},
	}
	return inst.statsCols
}

// formatFigure writes a statistic with six significant digits.
func formatFigure(v float64) string { return strconv.FormatFloat(v, 'g', 6, 64) }

// figureWidth is what a column of figures starts at, before the fit.
const figureWidth = 76

// statsTableHeight is room for the header and the four planes an image can
// have.
const statsTableHeight = 150

// renderStatsTable draws a measurement as an Arrow record (D1). The record
// is rebuilt when the measurement is another one, never per frame.
func (inst *App) renderStatsTable(m *measurement) {
	// Another measurement's figures are of other lengths, so the columns are
	// fitted again: a figure cut short is a wrong one to the eye.
	fresh := inst.statsFor != m
	if fresh {
		if inst.statsRec != nil {
			inst.statsRec.Release()
		}
		inst.statsRec, inst.statsFor = statsRecord(m), m
	}
	rec := inst.statsRec
	order := inst.sort.OrderFor(rec, rec.NumRows())
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: "stats", Record: rec, Columns: inst.statsColumns(),
		Sort: &inst.sort, Order: order, Selected: -1, State: &inst.grid,
		NoRowNumbers: true, MaxHeight: statsTableHeight, Refit: fresh,
	})
	inst.sort.Apply(res)
}

// metric is a label with the statement that goes with it as its hover.
func metric(text string, tip string) {
	for range c.HoverText(tip).KeepIter() {
		c.Label(text).Send()
	}
}

// syncChecks sets the check boxes and the parameter slider to what the
// viewer's recipe says, after anything but them changed the recipe.
func (inst *App) syncChecks() {
	r := inst.viewer.Recipe()
	inst.invert, inst.flag = r.Invert, r.FlagClipped
	inst.param = effectiveParam(r)
	inst.linkedBox = inst.viewer.CompositeLinked()
	layers, _ := inst.viewer.Composite()
	for i := range inst.layerShownBox {
		inst.layerShownBox[i] = i < len(layers) && !layers[i].Hidden
	}
}

// effectiveParam is the transfer parameter a recipe is mapped with.
func effectiveParam(r display.Recipe) float64 {
	if r.Param > 0 {
		return r.Param
	}
	return r.Transfer.DefaultParam()
}

// paramRanges is, per transfer function that takes a parameter, the
// slider's range and its tooltip. The ranges are wide on purpose: a float
// image can span many decades, and log's parameter is about ten to the
// number of decades it brings into view.
var paramRanges = map[display.TransferE]struct {
	lo, hi float64
	label  string
	tip    string
}{
	display.TransferLog:   {1, 1e9, "a", "log(a·x + 1) / log(a + 1) of the position x between the limits: a brings about log₁₀(a) decades above the lower limit into view. The default is 1000, three decades."},
	display.TransferAsinh: {1e-9, 1, "b", "asinh(x / b) / asinh(1 / b): nearly linear for x below b, logarithmic above, so it treats values near the lower limit and either side of zero alike. Smaller b reaches further down; the default is 0.1, about one decade."},
	display.TransferGamma: {0.05, 20, "γ", "x raised to γ: below 1 lifts the low values, above 1 presses them down. The default is 1, which is linear."},
}

// refusalText is an error's reason as the window shows it.
func refusalText(err error) (s string) {
	if err == nil {
		return ""
	}
	if r := (*app.OperationRefusal)(nil); asRefusal(err, &r) {
		return r.Reason
	}
	return strings.TrimSpace(err.Error())
}

// Compile-time check that the runners are what the standard row draws.
var (
	_ bgjobrow.JobI = (*bgjob.Runner[opened])(nil)
	_ bgjobrow.JobI = (*bgjob.Keyed[*measurement])(nil)
	_ bgjobrow.JobI = (*bgjob.Keyed[*selected])(nil)
	_ bgjobrow.JobI = (*bgjob.Runner[measureBatch])(nil)
	_ bgjobrow.JobI = (*bgjob.Runner[regionProfile])(nil)
	_ bgjobrow.JobI = (*bgjob.Runner[ranResult])(nil)
)
