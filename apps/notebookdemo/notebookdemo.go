package notebookdemo

import (
	"strconv"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/notebook"
	"github.com/stergiotis/boxer/apps/notebooklet"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// ownDocument is a notebook of the host's own: no book lists it and no
// launcher shows it. Its records make their own rows, so any ClickHouse
// answers them, and it stores nothing, so it has no stored reading: its
// pane runs when the window opens.
const ownDocument = `---
title: Squares
---

# Squares

The squares of the first ten numbers add up to [?](val:total.sum_sq).
The host wrote this notebook in its own code; the pane reads it live.

` + "```sql" + `
SELECT number AS n, number * number AS sq FROM numbers(10)
` + "```" + `

^squares

` + "```sql" + `
SELECT sum(sq) AS sum_sq, max(sq) AS largest FROM squares
` + "```" + `

^total

` + "```sql table" + `
SELECT n, sq AS square FROM squares
` + "```" + `
`

// The two panes' keys: the second half of their composed identities.
const (
	keyRegistered = "report"
	keyOwn        = "squares"
)

// paneEntry is one embedded pane and what the host says about it. err is
// why the pane could not be built or mounted, what get_panes gives; the
// person reads it on the board.
type paneEntry struct {
	key   string
	label string
	how   string
	pane  *notebook.EmbeddedPane
	err   string
}

// The board's source and code of a pane that could not be built or
// mounted (ADR-0413), one source per pane, anchored to the pane's key. Each
// pane's runs publish under "live:<key>" with the same anchor.
const (
	sourcePanePrefix = "pane:"
	codePaneNotBuilt = "pane_not_built"
)

// App is one window: the host's own row, then the pane it shows.
type App struct {
	ids     *c.WidgetIdStack
	panes   []*paneEntry
	shown   int
	clicked bool
	// run stands in for the server in a test; nil is the environment's.
	run mdnotebook.RunFunc

	// problems is the window's board, drawn as a chip in the host's row;
	// each pane's line carries a badge of its own records.
	problems *problems.Board
	chip     problemview.State
}

var _ app.AppI = (*App)(nil)
var _ app.OperationsAppI = (*App)(nil)

func newApp() (inst *App) {
	return &App{ids: c.NewWidgetIdStack(), problems: problems.NewBoard(ManifestId, 0, zerolog.Nop())}
}

// paneFailed puts why pane e is not shown on the board.
func (inst *App) paneFailed(e *paneEntry, err error) {
	e.err = err.Error()
	inst.problems.Set(sourcePanePrefix+e.key, problems.Problem{Code: codePaneNotBuilt, Anchor: e.key, Cause: err,
		Message: "The pane " + strconv.Quote(e.key) + " could not be shown; the other pane still is."})
}

func (inst *App) Manifest() (m app.Manifest) { return manifest }

// Operations serves the catalog for this window.
func (inst *App) Operations() (h app.OperationsHandlerI) { return ops.Bind(inst) }

// build makes the two panes, once. A pane that cannot be built is shown
// with why; the other still is.
func (inst *App) build() {
	if inst.panes != nil {
		return
	}
	registered := &paneEntry{key: keyRegistered, label: "The report sample, by its slug",
		how: "notebooklet.Embed(\"report\", …): a notebook of a registered book, the same document the launcher lists as a notebooklet. It shows what it stores until Run."}
	own := &paneEntry{key: keyOwn, label: "A notebook of the host's own",
		how: "notebook.NewEmbedded(text, …): a document this app wrote, which no launcher lists. It stores nothing, so it runs when the window opens."}
	inst.panes = []*paneEntry{registered, own}
	inst.embed(registered, func() (*notebook.EmbeddedPane, error) {
		return notebooklet.Embed(keyRegistered, notebook.EmbedConfig{Host: ManifestId, Key: keyRegistered, Run: inst.run})
	})
	inst.embed(own, func() (*notebook.EmbeddedPane, error) {
		return notebook.NewEmbedded([]byte(ownDocument), notebook.EmbedConfig{Host: ManifestId, Key: keyOwn, RunOnMount: true, Run: inst.run})
	})
}

// embed builds e's pane and has it publish on the window's board.
func (inst *App) embed(e *paneEntry, build func() (*notebook.EmbeddedPane, error)) {
	p, err := build()
	if err != nil {
		inst.paneFailed(e, err)
		return
	}
	p.SetProblems(inst.problems, e.key)
	e.pane = p
}

// Mount mounts every pane with the host's context: the panes' runs are
// tasks of this window's.
func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.problems = problems.Attach(ctx)
	for _, e := range inst.panes {
		if e.pane != nil {
			e.pane.SetProblems(inst.problems, e.key)
		}
	}
	inst.build()
	for _, e := range inst.panes {
		if e.pane == nil {
			continue
		}
		if mErr := e.pane.Mount(ctx); mErr != nil {
			inst.paneFailed(e, mErr)
		}
	}
	return nil
}

func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	for _, e := range inst.panes {
		if e.pane != nil {
			_ = e.pane.Unmount(ctx)
		}
	}
	return
}

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.build()
	// Poll hidden panes so RunOnMount and off-tab run_pane calls land even
	// while another pane is shown.
	for i, pe := range inst.panes {
		if i != inst.shown && pe.pane != nil && pe.pane.Poll() {
			c.RequestRepaint()
		}
	}
	c.Label("This window is a host. The row below is its own; the notebook under the line is a pane it embeds, " +
		"drawn by the same constructor the notebook window and a notebooklet use, under this app's capabilities.").Wrap().Send()
	for range c.HorizontalTop().KeepIter() {
		for i, e := range inst.panes {
			for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
				if c.RadioButton(inst.ids.PrepareStr("pane"), c.Atoms().Text(e.label).Keep(), inst.shown == i).SendRespVal(&inst.clicked).HasPrimaryClicked() {
					inst.shown = i
				}
			}
		}
		if r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: inst.problems.Snapshot(), State: &inst.chip}); r.Dismiss != 0 {
			inst.problems.Dismiss(r.Dismiss)
		}
	}
	e := inst.panes[inst.shown]
	c.Label(e.how).Wrap().Send()
	if e.pane != nil {
		inst.renderHostRead(e)
	}
	c.Separator().Send()
	if e.pane == nil {
		// The board holds why, in the row above.
		c.Label("The pane could not be built.").Wrap().Send()
		return nil
	}
	return e.pane.Frame(ctx)
}

// renderHostRead draws what the host reads of the pane: its identity and
// its state, as a host would to react to a run.
func (inst *App) renderHostRead(e *paneEntry) {
	st := e.pane.State()
	for range c.Grid(inst.ids.PrepareStr("hostRead")).NumColumns(2).Striped(true).KeepIter() {
		row := func(k, v string) {
			c.Label(k).Send()
			c.Label(v).Send()
			c.EndRow()
		}
		row("runs attributed to", e.pane.Identity())
		row("reading", st.Reading)
		if !st.RunAt.IsZero() {
			row("computed", st.RunAt.Local().Format(time.DateTime)+" · "+strconv.Itoa(st.Records)+" queries in "+strconv.FormatInt(st.TookMs, 10)+" ms")
		}
		if st.LastErr != "" {
			// The verbatim error is the board's, in the row above.
			row("last run", "did not answer")
		}
	}
}
