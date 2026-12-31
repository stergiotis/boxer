package widgets

import (
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/listrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

func init() {
	registry.Register(registry.Demo{
		Name:     "listrow",
		Category: "Layout & widgets",
		Title:    icons.PhListBullets + " listrow",
		Stage:    [2]float32{900, 660},
		Kind:     registry.DemoKindMixed,
		Flags:    registry.DemoFlagNeedsLargeArea,
		Description: "widgets/listrow: the rows of a navigation list in a side pane. A click opens or closes what the row " +
			"stands for, so several rows can be marked. The same groups are drawn in a pane wide enough for every " +
			"text and in one that is not: there the state is cut first, then the label, and the tooltip has the whole. " +
			"The runs have a second line and open in the list, which the caret says.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			return &listrowDemoState{open: map[string]bool{"timeline": true, "s-results": true}}
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			demoListrow(ids, state.(*listrowDemoState))
		},
		SourceFunc: demoListrow,
	})
}

type listrowDemoState struct {
	open   map[string]bool
	clicks int
}

type listrowDemoItem struct {
	key, label, icon, state, right, below, tip string
	tone                                       styletokens.Tone
	indent                                     int
	inPlace                                    bool
}

var listrowDemoViews = []listrowDemoItem{
	{key: "table", label: "Table", icon: icons.PhTable, right: "1,204"},
	{key: "timeline", label: "Timeline", icon: icons.PhChartLine, state: "needs a time", tip: "Draws the rows along a time column."},
	{key: "map", label: "Map", icon: icons.PhGlobe, state: "no tiles", tone: styletokens.ToneWarning, right: "2 layers"},
	{key: "long", label: "Distribution of the residuals by station and month", icon: icons.PhChartBar, state: "sampled", right: "36"},
}

var listrowDemoOutline = []listrowDemoItem{
	{key: "s-method", label: "Method"},
	{key: "s-data", label: "Data", indent: 1, state: "changed"},
	{key: "s-cleaning", label: "Cleaning", indent: 2},
	{key: "s-results", label: "Results"},
}

var listrowDemoRuns = []listrowDemoItem{
	{key: "r-gusts", label: "Gusts by station", right: "10:42", below: "SELECT station, max(gust) FROM observations GROUP BY station", inPlace: true},
	{key: "r-tides", label: "Tides", state: "failed", tone: styletokens.ToneError, right: "10:40", below: "SELECT * FROM tides", inPlace: true},
}

func demoListrow(ids *c.WidgetIdStack, st *listrowDemoState) {
	for range c.HorizontalTop().KeepIter() {
		for _, width := range []float32{340, 170} {
			for range c.IdScope(ids.PrepareSeq(uint64(width))) {
				for range c.Vertical().KeepIter() {
					c.UiSetMinWidth(width)
					c.UiSetMaxWidth(width)
					sectionhead.New("Views").Send()
					demoListrowGroup(ids, st, listrowDemoViews)
					sectionhead.New("Sections").Send()
					demoListrowGroup(ids, st, listrowDemoOutline)
					sectionhead.New("Runs").Send()
					demoListrowGroup(ids, st, listrowDemoRuns)
				}
			}
			c.AddSpace(260) // designlint:ignore=L3 (room for a tooltip beside the first list)
		}
	}
	c.Label("clicks: " + strconv.Itoa(st.clicks)).Send()
}

func demoListrowGroup(ids *c.WidgetIdStack, st *listrowDemoState, items []listrowDemoItem) {
	for range listrow.Rows() {
		for _, it := range items {
			r := listrow.New(ids.PrepareStr(it.key), it.label, st.open[it.key]).
				Icon(it.icon).State(it.state).StateTone(it.tone).Right(it.right).Indent(it.indent).Below(it.below).Tip(it.tip)
			if it.inPlace {
				r = r.Open(st.open[it.key])
			}
			if r.SendResp().HasPrimaryClicked() {
				st.open[it.key] = !st.open[it.key]
				st.clicks++
			}
			if it.inPlace && st.open[it.key] {
				for range c.Indent(ids.PrepareStr(it.key + "-detail")).KeepIter() {
					c.Label("What the run read and returned.").Wrap().Send()
				}
			}
		}
	}
}
