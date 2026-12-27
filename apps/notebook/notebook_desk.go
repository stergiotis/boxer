package notebook

import (
	"context"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// desk is the notebook on hand: its text and who changed it (sheet), its
// queries' results (resultSet), the runs that compute them, and the view that
// draws the two together. A text edit is drawn in the frame it is made in,
// over the results that are there; a result is taken in and prepared off the
// frame.
type desk struct {
	sheet
	resultSet

	view  *notebookview.View
	files fs.FS
	tasks task.TaskApiI
	// board is where a run that did not end well is said, under source, and
	// under anchor where a host shows several notebooks.
	board  *problems.Board
	source string
	anchor string
	// send makes what a run asks the server through, and maxRows and maxBytes
	// bound one query's result.
	send     func() (run mdnotebook.RunFunc, rewrite mdnotebook.RewriteFunc)
	maxRows  int64
	maxBytes int64

	// loads reads what the notebook stores; loadSeq names the text it was
	// opened with. stored is what that text and its files disagree on, and
	// storedText the text a stored result is of.
	loads      bgjob.Keyed[*loadedNotebook]
	loadSeq    uint64
	loading    bool
	stored     storedCheck
	storedText string
	// storedAt is when what the notebook stores was stored, the time of a
	// stored result that names none; zero where it is not known.
	storedAt time.Time

	// reads says which query reads which, of the statements readsKey names;
	// nil until the lane answered. tables is its memory.
	reads    *queryReads
	readsKey string
	analyses bgjob.Keyed[*queryReads]
	tables   *mdnotebook.TableCache

	// job is the run; landed is what its groups came to, handed over under
	// mu. asked is a run that waits for reads. runSeq counts runs asked for,
	// runDone the ones that ended, and runErr is how the last one failed.
	job       bgjob.Runner[struct{}]
	mu        sync.Mutex
	landed    []groupLanding
	closed    bool
	activeRun uint64
	asked     *askedRun
	runSeq    uint64
	runDone   uint64
	runErr    string
	// runFailed are the queries the last run did not compute, and runAt when
	// it started.
	runFailed []RecordFailure

	// draws prepares results that landed; next is what it is preparing,
	// drawSeq names it.
	draws   bgjob.Keyed[*preparedBox]
	next    map[string]heldResult
	drawSeq uint64

	// cells are the states of the cells on screen, one per cell; needed are
	// the queries a run would give a current result, and blocked the ones
	// that have none and cannot run. All are made by refresh.
	cells   []queryState
	needed  []string
	blocked []string
	// statesGen counts refreshes.
	statesGen uint64

	// changed is told of the cells a new text changed before it is drawn.
	changed func(changed map[uint64]bool)
}

// preparedBox holds a Prepared owned by a Keyed lane until a view takes it.
// Clearing p on hand-off lets the lane's disposer release superseded or
// unclaimed results without double-releasing one the view took.
type preparedBox struct {
	p *notebookview.Prepared
}

type askedRun struct {
	// names are the queries asked for; none is every one that needs it, or
	// all of them where none does.
	names []string
	// every asks for all of them whatever they need.
	every bool
}

// storedCheck is what a notebook that was opened and its files disagree on.
type storedCheck struct {
	problems []string
}

// loadedNotebook is a notebook read with what it stores.
type loadedNotebook struct {
	held     map[string]heldResult
	check    storedCheck
	prepared *notebookview.Prepared
	text     string
}

type groupLanding struct {
	run   uint64
	res   mdnotebook.GroupResult
	basis map[string]mdnotebook.Basis
	at    time.Time
	took  time.Duration
}

func newDesk(ids *c.WidgetIdStack, opts notebookview.Options) (inst *desk) {
	inst = &desk{view: notebookview.New(ids, "cells", opts), tables: &mdnotebook.TableCache{}, board: problems.NewBoard(AppId, 0, zerolog.Nop()),
		source: sourceRun, maxRows: LiveMaxRows, maxBytes: LiveMaxBytes}
	inst.loads.SetDispose(func(l *loadedNotebook) {
		if l != nil {
			releaseHeld(l.held)
			l.prepared.Release()
		}
	})
	inst.draws.SetDispose(func(b *preparedBox) {
		if b != nil {
			b.p.Release()
		}
	})
	return inst
}

// setIds has the notebook drawn under ids, a host's, from here on.
func (inst *desk) setIds(ids *c.WidgetIdStack) {
	was := inst.view
	inst.view = notebookview.New(ids, "cells", was.Opts)
	if was.Notebook() != nil {
		inst.view.Set(notebookview.PrepareFrom(inst.nb, notebookview.Source{Files: inst.files, Records: inst.recordsFor(inst.nb), Partial: true, Keep: was.Prepared()}))
		inst.refresh()
	}
	was.Close()
}

// show puts a notebook on the desk, and reads what it stores off the frame.
func (inst *desk) show(name string, text string, history string, files fs.FS) (err error) {
	inst.letGo()
	inst.files = files
	inst.storedText = text
	if err = inst.sheet.load(name, text, history); err != nil {
		return
	}
	if len(inst.nb.Records) == 0 && !namesFiles(inst.nb) {
		inst.redraw()
		return nil
	}
	inst.loadSeq++
	inst.loading, inst.reading = true, true
	return nil
}

// letGo ends what is under way and drops the notebook.
func (inst *desk) letGo() {
	inst.endRun("the notebook was replaced by another")
	inst.dropLandings()
	inst.loads.Invalidate()
	inst.analyses.Cancel()
	inst.resultSet.release()
	inst.loading, inst.reading = false, false
	inst.reads, inst.readsKey = nil, ""
	inst.stored = storedCheck{}
	inst.runErr, inst.runFailed = "", nil
	inst.board.Clear(inst.source)
	inst.view.Close()
	inst.sheet = sheet{lastKey: inst.lastKey}
	inst.cells, inst.needed, inst.blocked = nil, nil, nil
}

// close releases what the desk holds.
func (inst *desk) close() {
	inst.mu.Lock()
	inst.closed = true
	inst.activeRun = 0
	inst.mu.Unlock()
	inst.letGo()
	inst.loads.Close()
	inst.analyses.Close()
	inst.draws.Close()
}

func (inst *desk) dropLandings() {
	inst.mu.Lock()
	inst.activeRun = 0
	landed := inst.landed
	inst.landed = nil
	inst.mu.Unlock()
	for _, l := range landed {
		releaseRecords(l.res.Records)
	}
	releaseHeld(inst.next)
	inst.next = nil
	inst.drawSeq++
	inst.draws.Invalidate()
}

func releaseRecords(records map[string]arrow.RecordBatch) {
	for _, r := range records {
		r.Release()
	}
}

// namesFiles says whether the notebook draws a file beside it.
func namesFiles(nb *mdnotebook.Notebook) bool {
	return len(nb.Images) > 0 || slices.ContainsFunc(nb.Cells, func(c mdnotebook.Cell) bool { return c.Kind == mdnotebook.CellKindMedia })
}

// loadNotebook reads what nb stores and prepares it to be drawn.
func loadNotebook(nb *mdnotebook.Notebook, files fs.FS, tables *mdnotebook.TableCache, storedAt time.Time, report bgjob.Reporter) (out *loadedNotebook) {
	report(0, 0, "reading the stored results")
	ld := mdnotebook.Load(nb, files)
	defer ld.Release()
	out = &loadedNotebook{text: string(nb.Src), held: make(map[string]heldResult, len(ld.Records))}
	definedRecords := make(map[string]bool)
	for i := range nb.Cells {
		if nb.Cells[i].Kind == mdnotebook.CellKindRecord && nb.Cells[i].Name != "" {
			definedRecords[nb.Cells[i].Name] = true
		}
	}
	for _, p := range mdnotebook.Problems(nb, ld) {
		if p.Record != "" && definedRecords[p.Record] {
			if _, held := ld.Records[p.Record]; !held {
				continue // not run, which its cell says
			}
		}
		text := p.Text
		if p.Cell >= 0 && p.Cell < len(nb.Cells) {
			text = cellTitle(nb, p.Cell) + ": " + text
		}
		out.check.problems = append(out.check.problems, text)
	}
	reads := mdnotebook.ReadsOf(nb, tables)
	for name, rec := range ld.Records {
		rec.Retain()
		ref, _ := nb.Record(name)
		if ref.At.IsZero() {
			ref.At = storedAt
		}
		out.held[name] = heldResult{record: rec, basis: storedBasis(nb, reads, name), sent: ref.Sent, at: ref.At, blob: ref.Blob}
	}
	out.prepared = notebookview.PrepareFrom(nb, notebookview.Source{Files: files, Records: ld.Records, Partial: true, Report: report})
	return
}

// poll takes in what the lanes finished and starts what is asked for; busy
// says something is under way.
func (inst *desk) poll() (busy bool) {
	busy = inst.pollLoad()
	if inst.nb == nil {
		return
	}
	busy = inst.pollReads() || busy
	busy = inst.pollRun() || busy
	return inst.pollDraw() || busy
}

func (inst *desk) pollLoad() (busy bool) {
	if !inst.loading {
		return false
	}
	nb, files, tables, at := inst.nb, inst.files, inst.tables, inst.storedAt
	l, done, err, running := inst.loads.DemandReporting(itoa(inst.loadSeq), func(_ context.Context, report bgjob.Reporter) (*loadedNotebook, error) {
		return loadNotebook(nb, files, tables, at, report), nil
	})
	if running || !done {
		return true
	}
	inst.loading, inst.reading = false, false
	if err != nil || l == nil {
		inst.stored.problems = []string{"the stored results could not be read: " + errText(err)}
		inst.redraw()
		return false
	}
	inst.stored = l.check
	inst.resultSet.take(l.held)
	l.held = nil
	if l.text == inst.text() {
		inst.view.Set(l.prepared)
		l.prepared = nil
		inst.refresh()
	} else {
		l.prepared.Release()
		l.prepared = nil
		inst.redraw()
	}
	return false
}

func errText(err error) string {
	if err == nil {
		return "nothing was read"
	}
	return err.Error()
}

// pollReads has the statements of the text on hand parsed.
func (inst *desk) pollReads() (busy bool) {
	key := mdnotebook.StatementsKey(inst.nb)
	if inst.reads != nil && inst.readsKey == key {
		return false
	}
	nb, tables := inst.nb, inst.tables
	r, done, err, running := inst.analyses.Demand(key, func(context.Context) (*queryReads, error) {
		return readQueries(nb, tables), nil
	})
	if running || !done {
		return true
	}
	if err != nil || r == nil {
		why := eh.Errorf("the queries could not be read: %s", errText(err)) //boxer:lint disable=CS013 reason="the refusal reaches the person as text"
		r = &queryReads{reads: mdnotebook.ReadsOf(&mdnotebook.Notebook{}, nil), refused: make(map[string]*mdnotebook.RecordError), class: analysis.QuerySecurityMutating}
		for _, name := range queriesOf(nb) {
			r.refused[name] = &mdnotebook.RecordError{Record: name, Err: why}
		}
	}
	inst.reads, inst.readsKey = r, key
	inst.refresh()
	return false
}

// readsNow is the parsed statements of the text on hand, nil while they are
// being parsed.
func (inst *desk) readsNow() *queryReads {
	if inst.nb == nil || inst.reads == nil || inst.readsKey != mdnotebook.StatementsKey(inst.nb) {
		return nil
	}
	return inst.reads
}

// redraw has the view draw the text on hand over the results that are there.
// What did not change is taken from what is drawn already, so an edit costs
// the cells it is in; a picture the text did not name before is read here.
func (inst *desk) redraw() {
	p := notebookview.PrepareFrom(inst.nb, notebookview.Source{Files: inst.files, Records: inst.recordsFor(inst.nb), Partial: true, Keep: inst.view.Prepared()})
	inst.view.Set(p)
	inst.refresh()
}

// refresh works out the cells' states. It hashes the statements once per
// query and is called when a text or a result changed, not per frame.
func (inst *desk) refresh() {
	inst.cells, inst.needed, inst.blocked = nil, nil, nil
	inst.statesGen++
	if inst.nb == nil {
		return
	}
	states := make(map[string]queryState)
	reads := inst.readsNow()
	for _, name := range queriesOf(inst.nb) {
		qs := inst.stateOf(name, inst.stmts)
		if qs.wantsRun() {
			if why := reads.refusalOf(name); why != "" {
				qs.state, qs.failure = queryRefused, RecordFailure{Record: name, Error: why, Reads: reads.refused[name].Via}
				inst.blocked = append(inst.blocked, name)
			} else {
				inst.needed = append(inst.needed, name)
			}
		}
		states[name] = qs
	}
	inst.cells = make([]queryState, len(inst.nb.Cells))
	if shown := inst.view.Notebook(); shown == nil || len(shown.Cells) != len(inst.nb.Cells) {
		return
	}
	for i := range inst.nb.Cells {
		if cell := &inst.nb.Cells[i]; cell.Kind == mdnotebook.CellKindRecord {
			inst.cells[i] = states[cell.Name]
			if cellOfRecord(inst.nb, cell.Name) != i {
				inst.cells[i] = queryState{state: queryRefused, name: cell.Name, failure: RecordFailure{Record: cell.Name, Error: nameTakenRefusal}}
				inst.blocked = append(inst.blocked, cell.Name)
			}
			continue
		}
		// A chart and a figure stand as the worst of what they read.
		for _, name := range inst.view.Reads(i) {
			if qs, is := states[name]; is && (inst.cells[i].name == "" || qs.state > inst.cells[i].state) {
				inst.cells[i] = qs
			}
		}
	}
}

// changeText makes text the notebook's as w's and draws it.
func (inst *desk) changeText(w writer, text string, note string) (changed bool, err error) {
	was := inst.textsByKey()
	if changed, err = inst.sheet.write(w, text, note); changed {
		inst.textChanged(was)
	}
	return
}

// settleText is changeText for what the sheet does by itself: a revert, an
// undo.
func (inst *desk) settleText(do func() error) (err error) {
	was, before := inst.textsByKey(), inst.text()
	err = do()
	if inst.text() != before {
		inst.textChanged(was)
	}
	return
}

func (inst *desk) textsByKey() (texts map[uint64]string) {
	texts = make(map[uint64]string, len(inst.keys))
	for i, key := range inst.keys {
		texts[key] = inst.nb.Text(i)
	}
	return
}

func (inst *desk) textChanged(was map[uint64]string) {
	if inst.changed != nil {
		changed := make(map[uint64]bool)
		for i, key := range inst.keys {
			if text, known := was[key]; !known || text != inst.nb.Text(i) {
				changed[key] = true
			}
		}
		inst.changed(changed)
	}
	if inst.loading && inst.view.Notebook() == nil {
		return // drawn when the stored results are read
	}
	inst.redraw()
}

// whyNoRun is why no query can be run now, "" when one can.
func (inst *desk) whyNoRun() (reason string) {
	switch {
	case inst.nb == nil:
		return "no notebook is open"
	case len(queriesOf(inst.nb)) == 0:
		return "the notebook has no query"
	case inst.runBusy():
		return "a run is under way; wait for it to end or cancel it"
	}
	if r := inst.readsNow(); r != nil && !slices.ContainsFunc(queriesOf(inst.nb), func(n string) bool { return r.refused[n] == nil }) {
		return "no query can run; each says why"
	}
	return ""
}

// whyNotRun is why none of the queries can be run now, "" when one can.
func (inst *desk) whyNotRun(names []string) (reason string) {
	if reason = inst.whyNoRun(); reason != "" {
		return
	}
	reads := inst.readsNow()
	for _, n := range names {
		why := reads.refusalOf(n)
		if why == "" {
			return ""
		}
		if reason == "" {
			reason = n + " cannot run: " + why
		}
	}
	return
}

func (inst *desk) runBusy() bool { return inst.asked != nil || inst.job.Running() }

// ask has the named queries run, each with the ones it is computed together
// with; none is every one that has no current result, or all where every one
// has. The run starts when the stored results are read and the statements
// parsed, and passes over a query that cannot run.
func (inst *desk) ask(names ...string) (err error) {
	if reason := inst.whyNotRun(names); reason != "" {
		return app.RefuseOperation(reason)
	}
	have := queriesOf(inst.nb)
	for _, n := range names {
		if !slices.Contains(have, n) {
			return app.RefuseOperation("the notebook has no query named " + n)
		}
	}
	inst.runSeq++
	inst.asked = &askedRun{names: names}
	return nil
}

// askAll has every query run.
func (inst *desk) askAll() (err error) {
	if err = inst.ask(); err == nil {
		inst.asked.every = true
	}
	return
}

// endRun cancels the run under way, for reason.
func (inst *desk) endRun(reason string) {
	if !inst.runBusy() {
		return
	}
	inst.asked = nil
	inst.job.Cancel()
	inst.runDone, inst.runErr = inst.runSeq, reason
	inst.running = nil
}

// groupsOf are the groups a run computes, without the queries that cannot
// run.
func (inst *desk) groupsOf(asked *askedRun, reads *queryReads) (groups [][]string) {
	names := asked.names
	switch {
	case asked.every || len(names) == 0 && len(inst.needed) == 0:
		names = queriesOf(inst.nb)
	case len(names) == 0:
		names = inst.needed
	}
	seen := make(map[string]bool)
	for _, n := range names {
		if seen[n] || reads.refused[n] != nil {
			continue
		}
		var g []string
		for _, m := range reads.reads.Group(n) {
			seen[m] = true
			if reads.refused[m] == nil {
				g = append(g, m)
			}
		}
		if len(g) > 0 {
			groups = append(groups, g)
		}
	}
	return
}

// sayRun puts how the last run ended on the board.
func (inst *desk) sayRun(p problems.Problem) {
	if inst.anchor != "" {
		p.Anchor = inst.anchor
	}
	inst.board.Set(inst.source, p)
}

// pollRun starts a run that was asked for, takes in its groups and notes how
// it ended.
func (inst *desk) pollRun() (busy bool) {
	if inst.asked != nil {
		reads := inst.readsNow()
		if reads == nil || inst.loading {
			return true
		}
		asked := inst.asked
		inst.asked = nil
		if groups := inst.groupsOf(asked, reads); len(groups) > 0 {
			inst.start(groups, reads)
		} else {
			// The text the run was asked over is parsed only now.
			why := inst.whyNotRun(asked.names)
			inst.runDone, inst.runErr = inst.runSeq, why
			inst.sayRun(problems.Problem{Code: codeRunRefused, Message: "Nothing was run: " + why + "."})
		}
	}
	inst.takeLandings()
	if inst.job.Running() {
		return true
	}
	if _, _, ended := inst.job.TakeResult(); ended {
		inst.runEnded("")
	} else if inst.runDone < inst.runSeq && inst.asked == nil {
		snap := inst.job.Snapshot()
		reason := "the run was cancelled"
		if snap.Err != nil {
			reason = snap.Err.Error()
		}
		inst.runEnded(reason)
	}
	return false
}

func (inst *desk) start(groups [][]string, reads *queryReads) {
	nb, seq := inst.nb, inst.runSeq
	inst.mu.Lock()
	inst.activeRun = seq
	inst.mu.Unlock()
	run, rewrite := inst.send()
	basis := make(map[string]mdnotebook.Basis)
	inst.running = make(map[string]bool)
	for _, g := range groups {
		for _, n := range g {
			basis[n], inst.running[n] = reads.reads.Basis(n), true
		}
	}
	opts := mdnotebook.ComputeOptions{Parallel: liveParallel, MaxRows: inst.maxRows, MaxBytes: inst.maxBytes, Rewrite: rewrite, Refused: reads.refusals()}
	total := uint64(len(basis))
	inst.runErr, inst.runFailed = "", nil
	inst.board.Clear(inst.source)
	inst.refresh()
	title := "Run " + countOf(int(total), "query", "queries")
	inst.job.StartReporting(inst.tasks, bgjob.Spec{Kind: "notebook.run", Title: title},
		func(ctx context.Context, report bgjob.Reporter) (*struct{}, error) {
			began := time.Now()
			answered := uint64(0)
			report(0, total, "computing the queries")
			opts.Done = func(record string) {
				answered++
				report(answered, total, record+" answered")
			}
			mdnotebook.ComputeGroups(ctx, nb, groups, run, opts, func(res mdnotebook.GroupResult) {
				inst.mu.Lock()
				defer inst.mu.Unlock()
				if inst.closed || inst.activeRun != seq {
					releaseRecords(res.Records)
					return
				}
				inst.landed = append(inst.landed, groupLanding{run: seq, res: res, basis: basis, at: time.Now().UTC(), took: time.Since(began)})
			})
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return &struct{}{}, nil
		})
}

// takeLandings takes the groups that ended: a query that failed is said
// beside its cell, and one that answered goes to be prepared.
func (inst *desk) takeLandings() {
	inst.mu.Lock()
	landed := inst.landed
	inst.landed = nil
	inst.mu.Unlock()
	if len(landed) == 0 {
		return
	}
	fresh := make(map[string]heldResult)
	for _, l := range landed {
		if l.run != inst.runSeq || inst.running == nil {
			releaseRecords(l.res.Records)
			continue
		}
		if l.res.Err != nil {
			inst.groupFailed(l)
		}
		for name, rec := range l.res.Records {
			fresh[name] = heldResult{record: rec, basis: l.basis[name], sent: l.res.Sent[name], at: l.at, took: l.took, run: l.run}
		}
	}
	if len(fresh) > 0 {
		// Over what is being prepared already, else over what is shown.
		base := resultSet{held: inst.held}
		if inst.next != nil {
			base.held = inst.next
		}
		next := base.with(fresh)
		releaseHeld(inst.next)
		for _, h := range fresh {
			h.record.Release()
		}
		inst.next = next
		inst.drawSeq++
	}
	inst.refresh()
}

// groupFailed notes why queries of a group have no new results. The ones they
// had stay.
func (inst *desk) groupFailed(l groupLanding) {
	for _, n := range l.res.Group {
		if _, answered := l.res.Records[n]; !answered {
			delete(inst.running, n)
		}
	}
	// None is named where the run was cancelled: nothing is wrong with them.
	failed := failuresOf(l.res.Err)
	if inst.failed == nil {
		inst.failed = make(map[string]failedQuery)
	}
	for _, f := range failed {
		inst.failed[f.Record] = failedQuery{RecordFailure: f, basis: l.basis[f.Record]}
	}
	inst.runFailed = append(inst.runFailed, failed...)
}

// pollDraw takes the results that were prepared.
func (inst *desk) pollDraw() (busy bool) {
	if inst.next == nil {
		return false
	}
	nb, files := inst.nb, inst.files
	set := resultSet{held: inst.next}
	records := set.recordsFor(nb)
	key := itoa(inst.drawSeq) + "\x00" + mdnotebook.BlobHash(nb.Src)
	b, done, err, running := inst.draws.Demand(key, nil)
	if !done && !running {
		// Held for the lane: the results may be let go before it is done.
		for _, r := range records {
			r.Retain()
		}
		_, _, _, _ = inst.draws.DemandReporting(key, func(_ context.Context, report bgjob.Reporter) (*preparedBox, error) {
			defer releaseRecords(records)
			return &preparedBox{p: notebookview.PrepareFrom(nb, notebookview.Source{Files: files, Records: records, Partial: true, Report: report})}, nil
		})
		return true
	}
	if running {
		return true
	}
	for name, h := range inst.next {
		if had, held := inst.held[name]; !held || had.run != h.run {
			delete(inst.running, name)
			delete(inst.failed, name)
		}
	}
	inst.resultSet.take(inst.next)
	inst.next = nil
	inst.drawSeq++
	if err != nil || b == nil || b.p == nil {
		inst.redraw()
		return false
	}
	inst.view.Set(b.p)
	b.p = nil
	inst.refresh()
	return false
}

// runEnded notes how a run ended: reason is why it was cut short, "" for one
// that was not.
func (inst *desk) runEnded(reason string) {
	inst.takeLandings()
	inst.runDone, inst.runErr = inst.runSeq, reason
	for n := range inst.running {
		if _, coming := inst.next[n]; !coming || inst.next[n].run != inst.runSeq {
			delete(inst.running, n)
		}
	}
	switch {
	case len(inst.runFailed) > 0:
		inst.sayRun(problemOfFailedQueries(inst.runFailed))
	case reason != "":
		inst.sayRun(problems.Problem{Code: codeRunCancelled, Severity: problems.SeverityWarning,
			Message: "The run was cancelled. The queries that had answered are shown; the others stand as before."})
	}
	inst.refresh()
}

// problemOfFailedQueries is a run in which queries failed, as the board says
// it: each says why beside its cell too.
func problemOfFailedQueries(failed []RecordFailure) (p problems.Problem) {
	p = problems.Problem{Code: codeRunFailed, Anchor: failed[0].Record, Cause: eh.Errorf("%s: %s", failed[0].Record, failed[0].Error),
		Message: "The query " + failed[0].Record + " failed. Its cell says why; the results it had stay."}
	if len(failed) == 1 {
		return
	}
	p.Cause = nil
	p.Message = countOf(len(failed), "query", "queries") + " failed. Each cell says why; the results they had stay."
	for _, f := range failed {
		p.Items = append(p.Items, f.Record+": "+firstLine(f.Error, maxFailureBrief))
	}
	return
}

// showStoredResults lets the results of runs go and reads what the notebook
// stores again.
func (inst *desk) showStoredResults() (err error) {
	switch {
	case inst.nb == nil:
		return app.RefuseOperation("no notebook is open")
	case inst.runBusy():
		return app.RefuseOperation("a run is under way; wait for it to end")
	}
	inst.dropLandings()
	inst.resultSet.release()
	inst.loadSeq++
	inst.loading, inst.reading = true, true
	inst.refresh()
	return nil
}

// hasRunResults says a result on screen is of a run of this window and is
// not stored.
func (inst *desk) hasRunResults() bool {
	for name, h := range inst.held {
		if h.run != 0 && !inst.isStored(name, h) {
			return true
		}
	}
	return false
}

// sealable is what storing the notebook stores, and why it cannot be stored
// now: every query needs a current result (ADR-0433 SD8). A stored result no
// cell computes goes along. The records are borrowed.
func (inst *desk) sealable() (results map[string]mdnotebook.ComputedRecord, reason string) {
	names := queriesOf(inst.nb)
	switch {
	case inst.nb == nil:
		return nil, "no notebook is open"
	case len(names) == 0:
		return nil, "the notebook has no query"
	case inst.loading:
		return nil, "the stored results are still being read"
	case inst.runBusy() || inst.next != nil:
		return nil, "a run is under way"
	case len(inst.blocked) > 0:
		return nil, countOf(len(inst.blocked), "query", "queries") + " cannot run, and storing needs a result of each"
	case len(inst.needed) > 0:
		return nil, countOf(len(inst.needed), "query needs", "queries need") + " running first"
	}
	results = make(map[string]mdnotebook.ComputedRecord, len(inst.held))
	for name, h := range inst.held {
		if _, listed := inst.nb.Record(name); !listed && !slices.Contains(names, name) {
			continue // of a query that was removed
		}
		results[name] = mdnotebook.ComputedRecord{Record: h.record, Sent: h.sent, At: h.at}
	}
	return results, ""
}

// shapes and figures describe the results on screen for a writer.
func (inst *desk) shapes() []RecordShape { return nbdraft.ShapesOf(inst.nb, inst.recordsFor(inst.nb)) }

func (inst *desk) figures() []FigureValue {
	return nbdraft.FiguresOf(inst.nb, inst.recordsFor(inst.nb))
}

// heldNow is a copy of what is held, for a reader off the frame, each record
// held once more until it is released.
func (inst *desk) heldNow() (held map[string]heldResult) {
	held = maps.Clone(inst.held)
	for _, h := range held {
		h.record.Retain()
	}
	return
}

// firstLine is a text's first line, cut at limit characters.
func firstLine(text string, limit int) string {
	line, _, _ := strings.Cut(text, "\n")
	return appops.CutText(line, limit)
}

// sourceRun is the board source of the window's runs.
const sourceRun = "run"
