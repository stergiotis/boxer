package widgets

import (
	"errors"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/observability/eh"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

func init() {
	registry.Register(registry.Demo{
		Name:     "problemview",
		Category: "Layout & widgets",
		Title:    icons.PhWarning + " problemview",
		Stage:    [2]float32{900, 600},
		Kind:     registry.DemoKindMixed,
		Description: "widgets/problemview (ADR-0413 §SD5): a problem board drawn as the status row's chip, " +
			"a pane's badge and the full list — a condition with a verbatim cause chain, a warning " +
			"anchored to a pane with structured values and a remedy, and an event that recurred and can be dismissed.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &problemviewDemoState{board: problems.NewBoard("demo", 0, zerolog.Nop())}
			st.board.Check("connection", eh.Errorf("query: %w", errors.New("dial tcp 127.0.0.1:9000: connect: connection refused")),
				problems.Problem{Code: "not_connected", Message: "The server does not answer, so nothing can be queried. Start it, or connect to another."})
			st.board.Set("import", problems.Problem{Code: "rows_skipped", Severity: problems.SeverityWarning, Anchor: "table",
				Message: "37 of 1000 rows were skipped because a date did not parse.",
				Values:  []problems.Value{{Key: "skipped", Value: "37"}, {Key: "of", Value: "1000"}},
				Action:  problems.Action{Label: "Show the 37 rows", Op: "show_skipped"}})
			for range 3 {
				st.board.Report("export", problems.Problem{Code: "export_failed", Severity: problems.SeverityWarning,
					Message: "The export did not finish; the file was left as it was."})
			}
			st.board.Set("mode", problems.Problem{Code: "read_only", Severity: problems.SeverityInfo, Message: "The store is read-only; edits stay in this window."})
			state = st
			return
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			demoProblemview(ids, state.(*problemviewDemoState))
		},
		SourceFunc: demoProblemview,
	})
}

// problemviewDemoState holds the board and the parts' states, and the last
// remedy asked for.
type problemviewDemoState struct {
	board *problems.Board
	chip  problemview.State
	badge problemview.State
	last  string
}

func demoProblemview(ids *c.WidgetIdStack, st *problemviewDemoState) {
	snap := st.board.Snapshot()
	act := func(res problemview.Result) {
		if res.Dismiss != 0 {
			st.board.Dismiss(res.Dismiss)
		}
		if res.Invoked {
			st.last = "asked for: " + res.Action.Op
		}
	}
	c.Label("The status row:").Send()
	act(problemview.RenderChip(problemview.Input{Ids: ids, ScopeKey: "chip", Problems: snap, State: &st.chip}))
	c.Separator().Send()
	for range c.Horizontal().KeepIter() {
		c.Label("The table pane's header").Send()
		act(problemview.RenderBadge(problemview.Input{Ids: ids, ScopeKey: "badge", Problems: snap, State: &st.badge, Anchor: "table", Title: "Table"}))
	}
	c.Separator().Send()
	act(problemview.Render(problemview.Input{Ids: ids, ScopeKey: "list", Problems: snap}))
	if st.last != "" {
		c.Label(st.last).Send()
	}
}
