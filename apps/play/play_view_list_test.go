package play

import (
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Regression tests for the rows the view list and list_panes read: the row
// model is pure enough to assert without a frame.

// groupedRows splits the rows into the panes that draw a result and those
// that write a name the buffer reads.
func groupedRows(app *PlayApp, active *arrow.Schema) (shows, drives []paneRow) {
	for _, row := range app.paneRows(active) {
		if row.Panel {
			shows = append(shows, row)
		}
		if len(row.Drives) > 0 {
			drives = append(drives, row)
		}
	}
	return
}

func rowByID(t *testing.T, rows []paneRow, id string) paneRow {
	t.Helper()
	for _, r := range rows {
		if r.TabID == id {
			return r
		}
	}
	require.FailNow(t, "no such row", id)
	return paneRow{}
}

// The two groups: every result pane shows, and only signal-writing panes whose
// names the buffer reads drive.
func TestPaneRowsGroups(t *testing.T) {
	app := tabsTestApp()
	app.currentSplit = markSplit()
	app.paramSlots = markSlots(signalSelectionCountry)
	app.frameSig = app.graph.signals()

	shows, drives := groupedRows(app, markWorldOK)

	showIDs := make([]string, 0, len(shows))
	for _, r := range shows {
		showIDs = append(showIDs, r.TabID)
	}
	assert.Equal(t, []string{"table", "projection", "timeline", "vectorfield", "world", "kanban", "bowtie", "riskmatrix", "tolerance", "chat", "cards", "network", "graphview",
		"sankey", "dist", "icicle", "series", "treemap", "chart", "files", "schema", "detail"},
		showIDs, "one row per PanelI-bearing tab, in strip order")

	require.Len(t, drives, 1, "only the World writes a name this buffer reads")
	assert.Equal(t, "world", drives[0].TabID)
	assert.Equal(t, []string{signalSelectionCountry}, drives[0].Drives)
	assert.Empty(t, drives[0].Unfilled, "a reserved String signal defaults to empty")
}

// A rejecting row carries the panel's OWN reason — the same string its body
// shows — and an accepting one carries none.
func TestPaneRowsCarriesPanelReasons(t *testing.T) {
	app := tabsTestApp()
	app.currentSplit = markSplit()
	app.frameSig = app.graph.signals()

	shows, _ := groupedRows(app, markWorldOK)

	assert.Empty(t, rowByID(t, shows, "world").Reject, "a text column is all the World needs")
	assert.Empty(t, rowByID(t, shows, "table").Reject)

	tl := rowByID(t, shows, "timeline").Reject
	assert.Contains(t, tl, timelineSlotTime, "the Timeline names the column it wants")

	kb := rowByID(t, shows, "kanban").Reject
	assert.Contains(t, kb, kanbanLaneCol)

	// Interaction-gated reasons appear here though they are never strip marks.
	detail := rowByID(t, shows, "detail").Reject
	assert.Contains(t, detail, "Select a row")
}

// A channel filled by a named node: absent from the split reports the panel's
// no-input prose; present-but-unexecuted says nothing rather than describing
// a node that exists as missing.
func TestPaneRowsNamedNodeChannels(t *testing.T) {
	app := tabsTestApp()
	app.frameSig = app.graph.signals()

	app.currentSplit = markSplit()
	shows, _ := groupedRows(app, markWorldOK)
	assert.Contains(t, rowByID(t, shows, "network").Reject, "edges",
		"no `edges` CTE in the buffer — the panel says what it wants")

	withEdges := markSplit()
	withEdges.Nodes = append(withEdges.Nodes, splitNode{ID: networkEdgesNodeID, Kind: splitNodeCTE})
	app.currentSplit = withEdges
	shows, _ = groupedRows(app, markWorldOK)
	assert.Empty(t, rowByID(t, shows, "network").Reject,
		"the node is there; its columns need an execution to judge (SD2)")
}

// Before anything runs the menu still explains itself, and marks nothing.
func TestPaneRowsBeforeFirstRun(t *testing.T) {
	app := tabsTestApp()
	app.frameSig = app.graph.signals()

	shows, drives := groupedRows(app, nil)
	assert.Empty(t, drives, "an empty buffer reads nothing")
	assert.Contains(t, rowByID(t, shows, "table").Reject, "Run a query")

	world := TabSpec{ID: "world", Title: "World", ShapeContract: true, Panel: worldPanel{}}
	assert.Equal(t, tabMarkNone, tabMark(&world, tabVerdict{}),
		"the strip stays silent on the same state the menu describes")
}

// A bound pane is judged against ITS node's schema, and its row names the node.
func TestPaneRowsFollowsBinding(t *testing.T) {
	app := tabsTestApp()
	app.currentSplit = markSplit()
	app.frameSig = app.graph.signals()
	app.resolvedNodes = map[string]NodeID{"kanban": "board"}
	app.boundViews = map[NodeID]laneView{"board": {schema: markKanbanOK}}

	shows, _ := groupedRows(app, markWorldOK)
	kb := rowByID(t, shows, "kanban")
	assert.Equal(t, NodeID("board"), kb.Node, "the row names the node feeding it")
	assert.Empty(t, kb.Reject, "judged against the bound node's schema, not the active result")

	tbl := rowByID(t, shows, "table")
	assert.Empty(t, tbl.Node, "an unbound pane names no node")
}

// The unfilled marker names the gesture that unblocks a refused Run.
func TestDescribeDrivenSignals(t *testing.T) {
	assert.Equal(t, "vp_min_x, vp_max_x", describeDrivenSignals([]string{"vp_min_x", "vp_max_x"}, nil))
	assert.Equal(t, "vp_min_x (needs a value), vp_max_x",
		describeDrivenSignals([]string{"vp_min_x", "vp_max_x"}, []string{"vp_min_x"}))
}

// The Map drives without being a PanelI: it appears in the drives group only.
func TestPaneRowsMapDrivesWithoutPanel(t *testing.T) {
	app := tabsTestApp()
	app.currentSplit = markSplit()
	app.paramSlots = markSlots("vp_min_x")
	app.frameSig = app.graph.signals()

	shows, drives := groupedRows(app, markWorldOK)
	for _, r := range shows {
		assert.NotEqual(t, "map", r.TabID, "the Map consumes no result, so it shows none")
	}
	row := rowByID(t, drives, "map")
	assert.Equal(t, []string{"vp_min_x"}, row.Drives)
	assert.Equal(t, []string{"vp_min_x"}, row.Unfilled, "nothing has written the viewport yet")
}

// A Run refused for an unfilled input never produces a split, and that is
// exactly when the pane writing the missing name most wants pointing at — so
// the relation reads the BUFFER, not the last split.
func TestPaneRowsDrivesWithoutASplit(t *testing.T) {
	app := tabsTestApp()
	app.paramSlots = markSlots("vp_min_x")
	app.frameSig = app.graph.signals()
	require.Empty(t, app.currentSplit.Nodes, "nothing has run")

	_, drives := groupedRows(app, nil)
	row := rowByID(t, drives, "map")
	assert.Equal(t, []string{"vp_min_x"}, row.Unfilled)

	mapSpec := TabSpec{ID: "map", Title: "Map", Writes: mapViewportSignals[:]}
	assert.Equal(t, tabMarkBlocked, tabMark(&mapSpec, tabVerdict{reads: markReads("vp_min_x")}),
		"the strip says the same: this pane is what the refused Run is waiting on")
}

// A play window opens with the rows; every other view waits in the list
// until it is shown, bound or launched on, and goes when it is closed.
func TestViewsOpenAndClose(t *testing.T) {
	app := tabsTestApp()
	app.seedOpenViews()
	open := func() (ids []string) {
		for _, spec := range app.Tabs().all() {
			if app.viewListed(&spec) && app.viewOpen(&spec) {
				ids = append(ids, spec.ID)
			}
		}
		return
	}
	assert.Equal(t, []string{"table"}, open())
	assert.True(t, app.viewOpen(specByID(t, app, "editor")), "a tool is always on the strip")

	require.NoError(t, app.ActivateTab("kanban"))
	require.NoError(t, app.BindTab("chart", "by_kind"))
	assert.Equal(t, []string{"table", "kanban", "chart"}, open())

	app.closeView(specByID(t, app, "kanban"))
	assert.Equal(t, []string{"table", "chart"}, open())
	assert.Zero(t, app.raisedTab, "a closed view is not what the window reopens on")
}

// Without the list, as an applet embeds play, no view can be reopened, so
// none is ever closed.
func TestViewsWithoutTheListAreAllOpen(t *testing.T) {
	app := tabsTestApp()
	require.NoError(t, app.Tabs().Remove(viewsTabID))
	app.seedOpenViews()
	for _, spec := range app.Tabs().all() {
		assert.True(t, app.viewOpen(&spec), spec.ID)
	}
}

// Every pane that draws a result is in the list, or could not be opened.
func TestEveryBodyPaneIsListed(t *testing.T) {
	app := tabsTestApp()
	for _, spec := range app.Tabs().byZone(TabZoneBody) {
		assert.True(t, app.viewListed(&spec), "%s has no group", spec.ID)
	}
}

// The list says in a few words what the strip's mark stood for.
func TestViewStateWords(t *testing.T) {
	app := tabsTestApp()
	app.currentSplit = markSplit()
	app.paramSlots = markSlots("vp_min_x", signalSelectionCountry)
	app.frameSig = app.graph.signals()
	state := func(id string, f *TabFrame) (state, hover string) {
		row := rowByID(t, app.paneRows(f.Schema), id)
		return app.viewState(specByID(t, app, id), &row, f)
	}
	f := &TabFrame{Schema: markWorldOK, Result: 3}

	kanban, why := state("kanban", f)
	assert.Equal(t, "needs lane, title", kanban)
	assert.Contains(t, why, kanbanLaneCol)
	network, _ := state("network", f)
	assert.Equal(t, "needs a CTE edges", network)
	mapState, _ := state("map", f)
	assert.Equal(t, "the query waits for it", mapState)
	world, hover := state("world", f)
	assert.Equal(t, "fits · drives the query", world)
	assert.Contains(t, hover, signalSelectionCountry)

	// The World finds out from the values, once it has drawn this result.
	app.paneDrawn = map[string]paneDrawnMark{"world": {result: 3, fed: true}}
	app.worldDriver.drawnReject = worldNoCountryReason
	world, hover = state("world", f)
	assert.Equal(t, "does not fit these values · drives the query", world)
	assert.Contains(t, hover, worldNoCountryReason)
	world, _ = state("world", &TabFrame{Schema: markWorldOK, Result: 4})
	assert.Equal(t, "fits · drives the query", world, "that verdict was about another result")

	kanban, _ = state("kanban", &TabFrame{})
	assert.Empty(t, kanban, "nothing has run, so nothing is said")
}

// A tool pane is off the strip until the View menu or an operation opens it;
// a few are open at first. The editor, History and Detail are always on.
func TestToolPanesOpenAndClose(t *testing.T) {
	app := tabsTestApp()
	app.seedOpenViews()
	spec := func(id string) *TabSpec {
		s, ok := app.tabs.specForSlug(id)
		require.True(t, ok, id)
		return &s
	}
	for _, id := range firstTools {
		assert.True(t, app.closable(spec(id)), id)
		assert.True(t, app.viewOpen(spec(id)), id)
	}
	for _, id := range []string{"preview", "flow", "passes", "vocabulary", "completion", "glosses"} {
		assert.False(t, app.viewOpen(spec(id)), id)
		app.openView(id)
		assert.True(t, app.viewOpen(spec(id)), id)
		app.closeView(spec(id))
		assert.False(t, app.viewOpen(spec(id)), id)
	}
	for _, id := range []string{"editor", "history", "detail", viewsTabID} {
		assert.False(t, app.closable(spec(id)), id)
	}
}
