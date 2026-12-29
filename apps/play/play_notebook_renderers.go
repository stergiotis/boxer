package play

import (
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
	"graphview":  func(ids *c.WidgetIdStack) PanelI { return graphviewPanel{driver: NewGraphviewDriver(ids, nil)} },
	"network":    func(ids *c.WidgetIdStack) PanelI { return layeredGraphPanel{driver: NewNetworkDriver(ids, nil)} },
	"kanban":     func(ids *c.WidgetIdStack) PanelI { return kanbanPanel{driver: NewKanbanDriver(ids, nil)} },
	"sankey":     func(ids *c.WidgetIdStack) PanelI { return sankeyPanel{driver: NewSankeyDriver(ids, nil)} },
	"series": func(ids *c.WidgetIdStack) PanelI {
		d := NewSeriesDriver(ids, nil)
		d.wheel = pageWheel
		return seriesPanel{driver: d}
	},
	"timeline": func(ids *c.WidgetIdStack) PanelI {
		return timelinePanel{driver: NewTimelineDriver(ids, nil, nil, nil)}
	},
}

func init() {
	for id, build := range notebookPanels {
		notebookview.RegisterRenderer(string(id), func(ids *c.WidgetIdStack) (notebookview.CellRenderer, func()) {
			panel := build(ids)
			return func(res *mdnotebook.Result) (reason string) {
				return renderNotebookCell(panel, res)
			}, nil
		})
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
	exporting := notebookview.Exporting()
	switch p := panel.(type) {
	case chartPanel:
		p.driver.static = exporting
		p.driver.wheel.inert = exporting
	case distPanel:
		p.driver.wheel.inert = exporting
	case seriesPanel:
		p.driver.wheel.inert = exporting
	case kanbanPanel:
		p.driver.static = exporting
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
