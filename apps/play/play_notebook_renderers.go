package play

import (
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// Play's panels as the renderers of a notebook's presentation cells
// (ADR-0371 §SD4). A `sql chart` cell is drawn by the panel
// play draws a chart tab with: the cell's own relation is the panel's
// `main` channel and each member of the cell's WITH list is the channel of
// its name, which is how play names a panel's further relations already.
// The timeline's `events` channel is the one play fills from the buffer's
// own result under another name, so a cell's own relation is offered there
// as well.
//
// Only the panels whose PanelI face is a driver alone are registered. Table,
// detail, schema, cards and chat read their PlayApp, and the vector field
// and the projection need a source a stored record is not.
//
// A cell stands in a page that scrolls, so its plots leave the plain wheel to
// the page and zoom on Ctrl+wheel or a pinch (implot's WheelScrollsPane): a
// wheel that zoomed whichever plot the pointer crossed would stop the reader
// at every chart.

// plotWheel is where a panel's plots leave the plain wheel. The zero value
// zooms the plot, as in play's own tabs; scrollsPage leaves it to the page.
// inert is a plot in a picture nobody can operate (a static export): it
// takes no input, and its legend does not offer a click.
type plotWheel struct {
	scrollsPage bool
	inert       bool
}

func (inst plotWheel) apply(p *implot.Plot) {
	if inst.inert {
		p.NoInputs()
	}
	if inst.scrollsPage {
		p.WheelScrollsPane()
	}
}

// slack is the room a plot leaves to its pane's right edge: want, and none
// in a picture, which ends at its own edge.
func (inst plotWheel) slack(want float32) float32 {
	if inst.inert {
		return 0
	}
	return want
}

// pageWheel is the wheel of a plot in a notebook cell.
var pageWheel = plotWheel{scrollsPage: true}

// notebookPanels builds each registered panel on a caller's id stack, with
// no client, no source and no delivery callback.
var notebookPanels = map[PanelID]func(ids *c.WidgetIdStack) PanelI{
	"chart": func(ids *c.WidgetIdStack) PanelI {
		d := NewChartDriver(ids)
		d.wheel = pageWheel
		return chartPanel{driver: d}
	},
	"dist": func(ids *c.WidgetIdStack) PanelI {
		d := NewDistDriver(ids)
		d.wheel = pageWheel
		return distPanel{driver: d}
	},
	"icicle":     func(ids *c.WidgetIdStack) PanelI { return iciclePanel{driver: NewIcicleDriver(ids)} },
	"treemap":    func(ids *c.WidgetIdStack) PanelI { return treemapPanel{driver: newTreemapDriver(ids)} },
	"world":      func(ids *c.WidgetIdStack) PanelI { return worldPanel{driver: NewWorldDriver(ids)} },
	"bowtie":     func(ids *c.WidgetIdStack) PanelI { return bowtiePanel{driver: NewBowtieDriver(ids)} },
	"riskmatrix": func(ids *c.WidgetIdStack) PanelI { return riskMatrixPanel{driver: NewRiskMatrixDriver(ids)} },
	"tolerance":  func(ids *c.WidgetIdStack) PanelI { return tolerancePanel{driver: NewToleranceDriver(ids)} },
	"files":      func(ids *c.WidgetIdStack) PanelI { return filesPanel{driver: newFilesDriver(ids)} },
	"graphview": func(ids *c.WidgetIdStack) PanelI {
		d := NewGraphviewDriver(ids, nil)
		d.view.Opts.WheelScrollsPane = true
		return graphviewPanel{driver: d}
	},
	"network": func(ids *c.WidgetIdStack) PanelI { return layeredGraphPanel{driver: NewNetworkDriver(ids, nil)} },
	"kanban":  func(ids *c.WidgetIdStack) PanelI { return kanbanPanel{driver: NewKanbanDriver(ids, nil)} },
	"sankey":  func(ids *c.WidgetIdStack) PanelI { return sankeyPanel{driver: NewSankeyDriver(ids, nil)} },
	"series": func(ids *c.WidgetIdStack) PanelI {
		d := NewSeriesDriver(ids, nil)
		d.wheel = pageWheel
		return seriesPanel{driver: d}
	},
	"timeline": func(ids *c.WidgetIdStack) PanelI {
		return timelinePanel{driver: newTimelineDriver(ids, nil, nil, nil, false)}
	},
}

func init() {
	for id, build := range notebookPanels {
		notebookview.RegisterRenderer(string(id), func(ids *c.WidgetIdStack) (notebookview.CellRenderer, func()) {
			panel := build(ids)
			var lastRes *mdnotebook.Result
			var seq int64
			return func(res *mdnotebook.Result) (reason string) {
				if res != lastRes {
					seq++
					lastRes = res
					noteNotebookExecuted(panel, time.Unix(0, seq))
				}
				if p, ok := panel.(graphviewPanel); ok {
					p.driver.tiles = notebookview.Basemap()
				}
				return renderNotebookCell(panel, res)
			}, notebookPanelClose(panel)
		})
	}
}

// notebookPanelClose is what ends a panel that owns workers, nil for the
// others: a located graph's map has its tile loader's.
func notebookPanelClose(panel PanelI) func() {
	if p, ok := panel.(graphviewPanel); ok {
		return p.driver.closeHost
	}
	return nil
}

func noteNotebookExecuted(panel PanelI, executed time.Time) {
	switch p := panel.(type) {
	case chartPanel:
		p.driver.noteExecuted(executed)
		p.driver.refit = true
	case distPanel:
		p.driver.noteExecuted(executed)
	case iciclePanel:
		p.driver.noteExecuted(executed)
	case treemapPanel:
		p.driver.noteExecuted(executed)
	case worldPanel:
		p.driver.noteExecuted(executed)
	case bowtiePanel:
		p.driver.noteExecuted(executed)
	case riskMatrixPanel:
		p.driver.noteExecuted(executed)
	case tolerancePanel:
		p.driver.noteExecuted(executed)
	case filesPanel:
		p.driver.pendingExecuted = executed
	case graphviewPanel:
		p.driver.noteExecuted(executed)
	case kanbanPanel:
		p.driver.noteExecuted(executed)
	case seriesPanel:
		p.driver.noteExecuted(executed)
		p.driver.refitAxes()
	}
}

// noSignals is the signal environment of a sealed cell: nothing is
// selected and nothing changes.
type noSignals struct{}

func (noSignals) Get(SignalID) (p grammarenv.Param, ok bool) { return }
func (noSignals) Revision() uint64                           { return 0 }

// dropSignals is where a sealed cell's panel writes: nowhere. A click that
// would select a row in play selects nothing here.
type dropSignals struct{}

func (dropSignals) Emit(SignalID, any) {}

// renderNotebookCell offers a cell's relations to the panel's channels and
// draws it through play's own dispatch (dispatchPanel). The reason of a
// required channel that is missing or of the wrong shape is returned and
// nothing is drawn; an optional channel that refused its member is drawn
// without, and said so in a line above the panel.
func renderNotebookCell(panel PanelI, res *mdnotebook.Result) (reason string) {
	exporting, bare := notebookview.Exporting(), notebookview.Bare()
	switch p := panel.(type) {
	case chartPanel:
		p.driver.static = bare
		p.driver.wheel.inert = exporting
		p.driver.onOptions = nil
		if pick := notebookview.Picks(); pick != nil {
			p.driver.onOptions = func(in SetChartOptionsArgs) { writeChartOptions(in, pick) }
		}
	case kanbanPanel:
		p.driver.static, p.driver.bare = exporting, bare
	case distPanel:
		p.driver.static, p.driver.bare = exporting, bare
		p.driver.wheel.inert = exporting
	case worldPanel:
		p.driver.static = bare
	case graphviewPanel:
		p.driver.static, p.driver.exporting = bare, exporting
	case filesPanel:
		p.driver.static, p.driver.noFilter = bare, exporting
	case sankeyPanel:
		p.driver.static = bare
	case layeredGraphPanel:
		p.driver.static = bare
	case iciclePanel:
		p.driver.static = bare
	case treemapPanel:
		p.driver.static = bare
	case seriesPanel:
		p.driver.static = bare
		p.driver.wheel.inert = exporting
	case timelinePanel:
		p.driver.static = bare
	}
	inputs := make(map[ChannelID]channelInput, 2+len(res.Members))
	offer := func(ch ChannelID, rec arrow.RecordBatch) {
		if rec != nil {
			inputs[ch] = channelInput{rec: rec, schema: rec.Schema(), sig: noSignals{}}
		}
	}
	offer(chMain, res.Main)
	// As the Timeline tab binds the buffer's own result (renderTimelineTab);
	// a member named events takes its place.
	offer(chEvents, res.Main)
	for _, m := range res.Members {
		offer(ChannelID(m.Name), m.Record)
	}
	return dispatchPanel(panel, inputs, dropSignals{})
}

// writeChartOptions hands a person's picks on as the columns of `chart_opts`
// that mean them.
func writeChartOptions(in SetChartOptionsArgs, pick func(member string, name string, value any)) {
	if in.Mark != nil {
		pick(string(chChartOpts), "mark", *in.Mark)
	}
	if in.Horizontal != nil {
		way := "vertical"
		if *in.Horizontal {
			way = "horizontal"
		}
		pick(string(chChartOpts), "orientation", way)
	}
	if in.Log != nil {
		pick(string(chChartOpts), "log", *in.Log)
	}
}
