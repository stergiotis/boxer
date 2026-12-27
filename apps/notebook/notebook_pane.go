package notebook

// A notebook read in another app's window (ADR-0380 §SD5): the notebook
// window's desk, drawn as a report under one row that runs it and says what
// the results on screen are. A run is the window's: what answers is shown as
// it lands, and a query that fails keeps the result it had and is said so
// where it is read.

import (
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// LiveState.Reading: what the results on screen are of.
const (
	readingNameStored = "stored"
	readingNameLive   = "live"
)

// paneConfig is how a pane runs and what it draws.
type paneConfig struct {
	// identity is what a run's statements are attributed to: the app id
	// of a window of its own, `<host>#<key>` for an embedded pane.
	identity string
	// scopeKey is the pane's widget scope.
	scopeKey string
	// run and rewrite stand in for the server and for play's stage before
	// it; a nil run sends to the server the environment names, with readonly
	// set and the stage over its own connection.
	run     mdnotebook.RunFunc
	rewrite mdnotebook.RewriteFunc
	// maxRows and maxBytes bound one query's result.
	maxRows  int64
	maxBytes int64
	// catalog says a click goes through the host's catalog as the
	// window's operations (run_live, show_stored); false acts directly.
	catalog bool
}

// pane is a desk without an editor: a notebook that is run and read.
type pane struct {
	cfg  paneConfig
	ids  *c.WidgetIdStack
	desk *desk
	// runId and instanceKey attribute a run beside cfg.identity.
	runId       string
	instanceKey uint64

	// ownBoard says the desk's board is the pane's own, as for a host that
	// handed none, and the pane draws its chip itself; otherwise the host's
	// status row draws it and the pane's line carries a badge when the desk's
	// anchor names the pane. chip is that part's state.
	ownBoard bool
	chip     problemview.State
	// saidStored is what the board was last told is wrong with the stored
	// results.
	saidStored []string

	// queriesShown draws the statements; without them the pane is a report.
	queriesShown bool
	recordings   notebookview.RecordingsI
}

// sourceLive is the board source of a pane's runs.
const sourceLive = "live"

const codeStoredResults = "stored_results"

func newPane(cfg paneConfig) (inst *pane) {
	inst = &pane{cfg: cfg, ids: c.NewWidgetIdStack(), ownBoard: true}
	d := newDesk(inst.ids, notebookview.Options{})
	d.board, d.source = problems.NewBoard(app.AppIdT(cfg.identity), 0, zerolog.Nop()), sourceLive
	if cfg.maxRows != 0 {
		d.maxRows = cfg.maxRows
	}
	if cfg.maxBytes != 0 {
		d.maxBytes = cfg.maxBytes
	}
	d.send = func() (run mdnotebook.RunFunc, rewrite mdnotebook.RewriteFunc) {
		if cfg.run != nil {
			return cfg.run, cfg.rewrite
		}
		return serverSend(chclient.ConfigFromEnv(), cfg.identity, inst.runId, inst.instanceKey, d.maxBytes)
	}
	inst.desk = d
	return inst
}

// mount takes what the pane needs of its host's context.
func (inst *pane) mount(ctx app.MountContextI) {
	inst.ids = ctx.Ids()
	inst.desk.setIds(inst.ids)
	inst.desk.tasks = task.ForApp(ctx)
	inst.runId = ctx.RunId()
	inst.instanceKey = ctx.InstanceKey()
}

func (inst *pane) close() { inst.desk.close() }

// setProblems has the pane publish on b, a host's board, under source and
// anchor; what the pane said on its own board moves with it.
func (inst *pane) setProblems(b *problems.Board, source string, anchor string) {
	if b == nil {
		return
	}
	d := inst.desk
	for _, suffix := range []string{"", storedSuffix} {
		old := d.board.Snapshot().Source(d.source + suffix)
		d.board.Clear(d.source + suffix)
		var ps []problems.Problem
		for _, e := range old.Entries {
			p := e.Problem
			p.Anchor = anchor
			ps = append(ps, p)
		}
		b.Set(source+suffix, ps...)
	}
	d.board, d.source, d.anchor, inst.ownBoard = b, source, anchor, false
}

// storedSuffix makes the source of the pane's runs the one of what it stores.
const storedSuffix = ":stored"

// poll lands what is under way and starts what is asked for; busy says there
// is more to come.
func (inst *pane) poll() (busy bool) {
	busy = inst.desk.poll()
	if wrong := inst.desk.stored.problems; !slices.Equal(wrong, inst.saidStored) {
		inst.saidStored = slices.Clone(wrong)
		source := inst.desk.source + storedSuffix
		inst.desk.board.Clear(source)
		if len(wrong) > 0 {
			inst.desk.board.Set(source, problems.Problem{Code: codeStoredResults, Severity: problems.SeverityWarning, Anchor: inst.desk.anchor, Items: wrong,
				Message: "The notebook and the results it stores disagree."})
		}
	}
	return
}

// LiveState is what a pane shows and how its last run ended.
type LiveState struct {
	Reading  string          `desc:"the results on screen: stored, what the notebook stores; or live, results of a run of this window"`
	Running  bool            `json:",omitzero" desc:"a run is under way"`
	RunAt    time.Time       `json:",omitzero" desc:"when the live results on screen were computed"`
	TookMs   int64           `json:",omitzero" desc:"how long their run took, in milliseconds"`
	Records  int             `json:",omitzero" desc:"how many records have a live result on screen"`
	LastErr  string          `json:",omitzero" desc:"how the last run ended when not every record answered: each record it failed on and why. Such a record keeps the result it had"`
	Failed   []RecordFailure `json:",omitzero" desc:"the records the last run did not compute, in document order, each with its own reason"`
	Refusal  string          `json:",omitzero" desc:"why no record may run; empty when one may"`
	Class    string          `desc:"the furthest any of the notebook's records reaches: read, read-egress or mutating; checking while they are being read. Only a record that reads runs"`
	Problems []string        `json:",omitzero" desc:"what the notebook's text and the results on screen disagree on"`
	Refused  []string        `json:",omitzero" desc:"presentation cells with no answer"`
}

// classPending is LiveState.Class while the statements are being parsed.
const classPending = "checking"

// live sums up the results on screen that are of runs of this window.
func (inst *pane) live() (records int, at time.Time, took time.Duration) {
	for _, h := range inst.desk.held {
		if h.run == 0 {
			continue
		}
		records++
		if h.at.After(at) {
			at = h.at
		}
		took = max(took, h.took)
	}
	return
}

// lastErr is how the last run ended when not every query answered: each that
// failed with the server's answer.
func (inst *pane) lastErr() string {
	d := inst.desk
	if len(d.runFailed) == 0 {
		return d.runErr
	}
	lines := make([]string, 0, len(d.runFailed))
	for _, f := range d.runFailed {
		lines = append(lines, "the query "+f.Record+": "+f.Error)
	}
	return strings.Join(lines, "\n")
}

func (inst *pane) state() (st LiveState) {
	d := inst.desk
	st = LiveState{Reading: readingNameStored, Running: d.runBusy(), LastErr: inst.lastErr(), Failed: d.runFailed, Class: classPending}
	if !st.Running {
		st.Refusal = d.whyNoRun()
	}
	if r := d.readsNow(); r != nil {
		st.Class = r.class.String()
	}
	ck := checkShown(d.view.Prepared())
	st.Problems, st.Refused = ck.Problems, ck.Refused
	if records, at, took := inst.live(); records > 0 {
		st.Reading, st.Records, st.RunAt, st.TookMs = readingNameLive, records, at, took.Milliseconds()
		return
	}
	for _, p := range d.stored.problems {
		if !slices.Contains(st.Problems, p) {
			st.Problems = append(st.Problems, p)
		}
	}
	return
}

const (
	labelPaneRun     = icons.PhPlay + " Run"
	labelPaneRerun   = icons.PhPlay + " Run again"
	labelPaneStored  = "Show stored results"
	labelPaneQueries = "Show queries"
	tipPaneRun       = "Compute every query on the server now. Nothing is stored. Each result is shown as it answers, and what is on screen stays until then."
	tipPaneStored    = "Show the results the notebook stores again. The ones on screen are let go; Run computes them anew."
	tipPaneQueries   = "Draw each query and each chart's statement where it stands. Off, the notebook reads as a report."
)

// gesture is a click on the pane: through the host's catalog where the pane
// is the window's own, else directly.
func (inst *pane) gesture(ctx app.FrameContextI, op string, direct func()) {
	if inst.cfg.catalog && ctx != nil {
		gesture(ctx, op, appops.None{}, direct)
		return
	}
	direct()
}

// renderLine draws the run command, what the results on screen are and the
// gestures that change them (ADR-0380 §SD4), in the words of the notebook
// window (ADR-0433 §SD9).
func (inst *pane) renderLine(ctx app.FrameContextI) {
	d := inst.desk
	records, at, took := inst.live()
	if d.job.Running() {
		bgjobrow.Render(bgjobrow.Input{Job: &d.job, Ids: inst.ids, ScopeKey: inst.cfg.scopeKey + "-run", Cancel: true, Title: "Running the queries", RateUnit: "queries"})
	}
	for range c.Horizontal().KeepIter() {
		if !d.job.Running() {
			label, tip, why := labelPaneRun, tipPaneRun, d.whyNoRun()
			if records > 0 {
				label = labelPaneRerun
			}
			if why != "" {
				tip = "Not now: " + why + "."
			}
			for range c.EnabledUi(why == "").KeepIter() {
				if c.Button(inst.ids.PrepareStr("runLive"), c.Atoms().Text(label).Keep()).HoverText(tip).SendResp().HasPrimaryClicked() {
					inst.gesture(ctx, opRunLive, func() {
						if err := d.askAll(); err != nil {
							d.sayRun(problems.Problem{Code: codeRunRefused, Message: "Nothing was run: " + errorBrief(err) + "."})
						}
					})
				}
			}
		}
		if records > 0 {
			c.Label("Computed " + clock(at) + " · " + countOf(records, "query", "queries") + " in " + took.Round(time.Millisecond).String()).Send()
			if c.Button(inst.ids.PrepareStr("showStored"), c.Atoms().Text(labelPaneStored).Keep()).Kind(c.ButtonKindGhost).HoverText(tipPaneStored).SendResp().HasPrimaryClicked() {
				inst.gesture(ctx, opShowStored, func() { _ = d.showStoredResults() })
			}
		} else if !d.loading {
			c.Label(inst.storedLine()).Send()
		}
		for range c.HoverText(tipPaneQueries).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("queries"), inst.queriesShown, labelPaneQueries).SendRespVal(&inst.queriesShown)
		}
		if !inst.ownBoard && d.anchor != "" {
			inst.problemResult(problemview.RenderBadge(inst.problemInput()))
		}
	}
	if inst.ownBoard {
		// No host draws the board: the pane's line carries its chip.
		if in := inst.problemInput(); !in.Problems.Empty() {
			for range c.HorizontalTop().KeepIter() {
				inst.problemResult(problemview.RenderChip(in))
			}
		}
	}
}

func (inst *pane) problemInput() problemview.Input {
	return problemview.Input{Ids: inst.ids, ScopeKey: inst.cfg.scopeKey + "-problems", Problems: inst.desk.board.Snapshot(), State: &inst.chip, Anchor: inst.desk.anchor}
}

// problemResult applies a click on the pane's chip or badge.
func (inst *pane) problemResult(r problemview.Result) {
	if r.Dismiss != 0 {
		inst.desk.board.Dismiss(r.Dismiss)
	}
}

// storedLine says what the stored results are of.
func (inst *pane) storedLine() string {
	d := inst.desk
	switch {
	case len(d.held) == 0:
		return "Not run yet"
	case len(d.needed)+len(d.blocked) == 0:
		return "Stored results"
	case slices.ContainsFunc(d.cells, func(qs queryState) bool { return !qs.shown && qs.wantsRun() }):
		return "Not every result is stored"
	}
	return "Stored results, and a query was edited since"
}

// renderBody draws the notebook.
func (inst *pane) renderBody() {
	d := inst.desk
	if d.view.Notebook() == nil {
		if !bgjobrow.Render(bgjobrow.Input{Job: &d.loads, Ids: inst.ids, ScopeKey: inst.cfg.scopeKey + "-stored",
			Title: "Reading the notebook", Note: "reading the stored results…", RateUnit: "cells"}).Running {
			c.Label("Reading the notebook's stored results…").Send()
		}
		return
	}
	d.view.Opts = inst.viewOptions()
	// The view draws into the Ui it is given and scrolls by it; the scroll
	// area is the host's to provide.
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
		d.view.Render()
	}
}

// viewOptions draws the notebook as a report: its content, at the widths the
// notebook window has it, and what is wrong with it. With the queries, each
// cell says its name.
func (inst *pane) viewOptions() (opts notebookview.Options) {
	opts = notebookview.Options{Statements: notebookview.StatementsHidden, Plain: true, StatusHidden: true, Recordings: inst.recordings, Cell: inst.renderCell}
	if inst.queriesShown {
		opts.Statements, opts.Plain = notebookview.StatementsShown, false
	}
	return
}

// renderCell draws a cell at its width and says under it when what it shows is
// not what its queries would give now. A query's own cell is there only while
// the queries are shown.
func (inst *pane) renderCell(i int, draw func()) {
	nb := inst.desk.view.Notebook()
	width := float32(docWidth)
	if nb.Cells[i].Kind == mdnotebook.CellKindProse {
		width = proseWidth
	}
	var qs queryState
	if i < len(inst.desk.cells) {
		qs = inst.desk.cells[i]
	}
	own := nb.Cells[i].Kind == mdnotebook.CellKindRecord
	outdated := (qs.wantsRun() || qs.state == queryRefused) && qs.state != queryNotRun && (inst.queriesShown || !own)
	for range c.Vertical().KeepIter() {
		c.UiSetMaxWidth(width)
		if !outdated {
			draw()
			continue
		}
		for range c.Vertical().KeepIter() {
			if qs.shown {
				c.UiMultiplyOpacity(outdatedOpacity)
			}
			draw()
		}
		text, tone, _ := stateLine(qs, own)
		toned(tone, text)
		if own && qs.failure.Error != "" {
			c.Label(capital(firstLine(qs.failure.Error, maxFailureBrief))).Wrap().Send()
		}
	}
}

// frame draws the pane: the line, then the notebook.
func (inst *pane) frame(ctx app.FrameContextI) {
	if inst.poll() {
		c.RequestRepaint()
	}
	inst.renderLine(ctx)
	inst.renderBody()
}

// showDocument puts the notebook on the desk with its statements read, so
// that a caller learns at once whether it may run.
func (inst *pane) showDocument(name string, text string, files fs.FS) (reads *queryReads, err error) {
	d := inst.desk
	if err = d.show(name, text, "", files); err != nil {
		return
	}
	reads = readQueries(d.nb, d.tables)
	d.reads, d.readsKey = reads, mdnotebook.StatementsKey(d.nb)
	d.refresh()
	return
}
