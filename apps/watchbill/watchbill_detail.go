package watchbill

import (
	"strconv"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// The dock beside the list: the selected job, and under it its trail, the
// workers that could run it, and the tasks of this process.
const (
	tabJob uint64 = iota + 1
	tabTrail
	tabWorkers
	tabTasks
)

const (
	tipRetry  = "Put the job back in the queue with its attempts counted from zero"
	tipCancel = "Take the job out of the queue, or ask its worker to stop; a cancelled job can be retried"
)

func (inst *App) renderDetail(snap snapshot) {
	job, found := findJob(snap.jobs, inst.selectedID)
	if found {
		inst.mirror(job)
	}
	trail, workers, tasks := "Trail", "Workers", "Live tasks"
	if found && snap.eventsFor == job.ID && snap.events.Len() > 0 {
		trail += " (" + strconv.Itoa(snap.events.Len()) + ")"
	}
	if n := snap.workers.Len(); n > 0 {
		workers += " (" + strconv.Itoa(n) + ")"
	}
	if inst.monitor != nil {
		if n := inst.monitor.InflightCount(); n > 0 {
			tasks += " (" + strconv.Itoa(n) + ")"
		}
	}
	for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
		root := dock.InitRoot(tabJob)
		dock.Split(root, c.DockBelow, 0.55, tabTrail, tabWorkers, tabTasks)
		dock.HideTabBarWhenAlone(tabJob)
		for range dock.Tab(tabJob, "Job") {
			inst.renderJob(snap, job, found)
		}
		for range dock.TabNoScroll(tabTrail, trail) {
			inst.renderTrail(snap, job, found)
		}
		for range dock.TabNoScroll(tabWorkers, workers) {
			inst.renderWorkers(snap)
		}
		for range dock.Tab(tabTasks, tasks) {
			c.Label("The background work of this process, with its progress; a job this process runs is among it.").Wrap().Send()
			if inst.monitor != nil {
				inst.monitor.Render()
			}
		}
	}
}

// renderJob is the selected job: what it is, where it stands in a sentence,
// the two verbs, its last error, then the rest of what the store holds.
func (inst *App) renderJob(snap snapshot, job watchbillstore.Job, found bool) {
	switch {
	case inst.selectedID == "":
		c.Label("Select a job in the list to see where it stands and why, and to retry or cancel it.").Wrap().Send()
		return
	case !found && snap.refreshed.IsZero():
		c.Label("Reading the jobs…").Send()
		return
	case !found:
		c.Label("The selected job, " + inst.selectedID + ", is not among the jobs read. The state filter may leave it out, or it has been removed since.").Wrap().Send()
		if inst.whyNoClearing() == "" && cmdwidget.Button(inst.ids.PrepareStr("clear-lost"), "Clear filters").Tip(tipClear).SendResp() {
			inst.clear()
		}
		return
	}
	for range c.HorizontalWrapped().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		inst.chip.Render()
		c.LabelAtoms(c.Atoms().BeginRichText(job.Kind).Strong().End().Keep()).Send()
		c.Label(job.Subject).Send()
	}
	c.Label(standing(job, &snap.workers, snap.reads && !snap.refreshed.IsZero(), inst.now())).Wrap().Send()
	whyRetry, whyCancel, line := verbsFor(job.State, true, snap.inflight)
	for range c.HorizontalWrapped().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		kind := c.ButtonKindSecondary
		if whyRetry == "" {
			kind = c.ButtonKindPrimary
		}
		if cmdwidget.Button(inst.ids.PrepareStr("retry"), "Retry job").Kind(kind).Tip(tipRetry).Why(whyRetry).SendResp() {
			inst.askRetry(job.ID)
		}
		if cmdwidget.Button(inst.ids.PrepareStr("cancel"), "Cancel job").Kind(c.ButtonKindDangerGhost).Tip(tipCancel).Why(whyCancel).SendResp() {
			inst.askCancel(job.ID)
		}
	}
	// Under the buttons: beside them it wrapped back below the first one in
	// a narrow pane.
	if line != "" {
		c.Label(line).Selectable(false).Wrap().Send()
	}
	if job.LastError != "" {
		sectionhead.New("Last error").Send()
		c.LabelAtoms(c.Atoms().BeginRichText(job.LastError).Monospace().End().Keep()).Wrap().Selectable(true).Send()
	}
	c.AddSpace(styletokens.PaddingInner(inst.density))
	inst.fields("fields", [][2]string{
		{"Due", unlessFinal(job, exactly(job.RunAfter))},
		{"Finished", onlyFinal(job, exactly(job.FinishedAt))},
		{"Allowed", attemptsOf(job)},
		{"Time limit", durationOf(job.TimeoutMs)},
		{"Queue", job.Queue},
		{"Asked for by", job.OwnerAppId},
	})
	for range c.CollapsingHeader(inst.ids.PrepareStr("ids"), c.WidgetText().Text("Ids and priority").Keep()).KeepIter() {
		inst.fields("id-fields", [][2]string{
			{"Job id", job.ID},
			{"Priority", strconv.Itoa(int(job.Priority))},
			{"Worker run", job.WorkerRun},
			{"Requester run", job.RequesterRun},
			{"Arguments kind", job.ArgsKind},
			{"Agent task", job.Task},
		})
	}
}

func unlessFinal(job watchbillstore.Job, s string) string {
	if watchbillstore.IsFinal(job.State) {
		return ""
	}
	return s
}

// onlyFinal drops the finish time a retried job keeps from its last run: a
// job in the queue again has not finished.
func onlyFinal(job watchbillstore.Job, s string) string {
	if !watchbillstore.IsFinal(job.State) {
		return ""
	}
	return s
}

// fields draws captions and values, leaving out what the store left empty.
func (inst *App) fields(key string, rows [][2]string) {
	for range c.Grid(inst.ids.PrepareStr(key)).NumColumns(2).KeepIter() {
		for _, r := range rows {
			if v := strings.TrimSpace(r[1]); v != "" {
				c.LabelAtoms(c.Atoms().BeginRichText(r[0]).Weak().End().Keep()).Selectable(false).Send()
				c.Label(v).Send()
				c.EndRow()
			}
		}
	}
}

// askRetry and askCancel are the person's gestures, through the catalog (A3).
func (inst *App) askRetry(id string) {
	gesture(inst, opRetry, JobArgs{Id: id}, func() { inst.retry(id) })
}

func (inst *App) askCancel(id string) {
	gesture(inst, opCancel, JobArgs{Id: id}, func() { inst.cancel(id) })
}

func (inst *App) renderTrail(snap snapshot, job watchbillstore.Job, found bool) {
	switch {
	case !found:
		c.Label("What happened to the selected job is listed here, one line per change of state.").Wrap().Send()
	case !snap.reads:
		c.Label("This window has no connection to the runtime, so the trail cannot be read.").Wrap().Send()
	case snap.eventsFor != job.ID:
		c.Label("Reading the trail…").Send()
	case snap.events.Len() == 0:
		c.Label("Nothing has happened to this job so far.").Wrap().Send()
	default:
		inst.renderTrailGrid(snap)
	}
}

// workersTableTag scopes the workers' stored widths and the grid.
const workersTableTag = "workers"

// The workers' columns by index: who, and what it is doing, then what it takes.
const (
	workerHost = iota
	workerDoing
	workerKinds
	workerQueues
	workerPerKind
	workerRun
	workerColumnCount
)

var workerHeaders = [workerColumnCount]string{"host", "doing", "kinds", "queues", "per kind", "run"}

// workerCells is one worker as text: a row says for this process's own worker
// what it is doing, which no other process can be asked, what a worker takes
// and how many jobs of a kind it runs at a time.
func workerCells(w workerRow) (cells []string) {
	queues, doing := "all", "another process"
	if len(w.Queues) > 0 {
		queues = strings.Join(w.Queues, ", ")
	}
	if w.Local {
		switch {
		case !w.Serving:
			doing = "takes no jobs"
		case len(w.Running) == 0:
			doing = "idle"
		default:
			doing = "running " + strconv.Itoa(len(w.Running))
		}
		doing = "this process: " + doing
	}
	return []string{w.Host, doing, strings.Join(w.Kinds, ", "), queues, strconv.FormatInt(w.MaxWorkers, 10), w.RunId}
}

// workerSays is what the foot says of a worker: what the columns a narrow pane
// leaves out hold, whole.
func workerSays(w workerRow) (lines []string) {
	takes := "Takes no kind of job"
	if len(w.Kinds) > 0 {
		takes = "Takes " + strings.Join(w.Kinds, ", ")
	}
	if len(w.Queues) > 0 {
		takes += " from " + strings.Join(w.Queues, ", ")
	} else {
		takes += " from every queue"
	}
	return []string{takes + ", at most " + strconv.FormatInt(w.MaxWorkers, 10) + " of a kind at once.", "Run " + w.RunId + ", started " + trailTime(w.StartedAt) + " UTC"}
}

const (
	// workersHint stands over a table whose pane has no room for the kinds.
	workersHint = "Click a worker to read which jobs it takes."
	// kindsMin is the narrowest list of kinds worth a column, and kindsRoomy
	// what it keeps before the columns after it get theirs.
	kindsMin   = 140
	kindsRoomy = 200
)

// workerWidths lays the workers' columns out in a pane of the given width, 0
// for a column it has no room for; host and doing are the widths their texts
// need.
func workerWidths(pane, host, doing float32) (w [workerColumnCount]float32) {
	w[workerHost] = host
	rest := pane - gridMargin - host
	w[workerDoing] = max(nameMin, min(doing, rest))
	rest -= w[workerDoing]
	if rest < kindsMin {
		return
	}
	for _, o := range []struct {
		col   int
		width float32
	}{{workerQueues, 90}, {workerPerKind, 84}, {workerRun, 150}} {
		if rest-o.width < kindsRoomy {
			break
		}
		w[o.col] = o.width
		rest -= o.width
	}
	w[workerKinds] = rest
	return
}

// renderWorkers is the cell's live workers (ADR-0237 §SD4), this process's
// own first. n is the workers of one deployment, a handful.
func (inst *App) renderWorkers(snap snapshot) {
	switch {
	case !snap.reads:
		c.Label("This window has no connection to the runtime, so the workers cannot be read.").Wrap().Send()
		return
	case snap.refreshed.IsZero() && snap.workers.Len() == 0:
		c.Label("Reading the workers…").Send()
		return
	case snap.workers.Len() == 0:
		c.Label("No worker is alive, so queued jobs wait. A process runs one when it starts with a ClickHouse store it can reach.").Wrap().Send()
		return
	}
	for _, w := range snap.workers.All() {
		if w.Local && w.Serving && !w.Sweeping {
			c.Label("This process cannot tell which workers have died, so it does not take over the jobs they held.").Wrap().Send()
		}
	}
	paneWidth(workersTableTag, &inst.workersPane)
	rows := make([][]string, 0, snap.workers.Len())
	host, doing := textWidth(workerHeaders[workerHost]), textWidth(workerHeaders[workerDoing])
	shown := -1
	for i, w := range snap.workers.All() {
		cells := workerCells(w)
		host, doing = max(host, textWidth(cells[workerHost])), max(doing, textWidth(cells[workerDoing]))
		if w.RunId == inst.shownWorker {
			shown = i
		}
		rows = append(rows, cells)
	}
	if inst.workersRec == nil || !inst.workersAt.Equal(snap.refreshed) {
		releaseRecord(&inst.workersRec)
		inst.workersRec, inst.workersAt = recordtable.StringRecord(workerHeaders[:], rows), snap.refreshed
	}
	widths := workerWidths(inst.workersPane, host, doing)
	refit := widths != inst.workersWidths
	inst.workersWidths = widths
	if shown >= 0 {
		inst.renderFoot("worker-foot", func() {
			for _, line := range workerSays(snap.workers.Row(shown)) {
				c.Label(line).Wrap().Selectable(true).Send()
			}
		})
	} else if widths[workerKinds] == 0 {
		c.Label(workersHint).Wrap().Send()
	}
	cols := make([]recordtable.Column, 0, len(workerHeaders))
	for i, h := range workerHeaders {
		if widths[i] == 0 {
			continue
		}
		cols = append(cols, recordtable.Column{Arrow: i, Header: h, Width: widths[i], NoFit: true, NoSort: true, Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: rows[row][i], LeftAlign: true, Hover: rows[row][i]}
		}})
	}
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: workersTableTag, Record: inst.workersRec, Columns: cols, NoRowNumbers: true, Refit: refit,
		Widths: inst.widths, TableTag: workersTableTag, State: &inst.workersList,
		Selected: int64(shown), HasSelection: shown >= 0,
	})
	if res.Err != nil {
		inst.logger.Warn().Err(res.Err).Msg("watchbill app: workers refused their input")
	}
	if res.Clicked >= 0 && res.Clicked < int64(snap.workers.Len()) {
		if run := snap.workers.RunId[res.Clicked]; run == inst.shownWorker {
			inst.shownWorker = ""
		} else {
			inst.shownWorker = run
		}
	}
}

func releaseRecord(rec *arrow.RecordBatch) {
	if *rec != nil {
		(*rec).Release()
		*rec = nil
	}
}
