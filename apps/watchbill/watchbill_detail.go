package watchbill

import (
	"strconv"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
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
		if inst.whyNoClearing() == "" && inst.button("clear-lost", "Clear filters", tipClear, c.ButtonKindSecondary, "") {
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
		if inst.button("retry", "Retry job", tipRetry, kind, whyRetry) {
			inst.askRetry(job.ID)
		}
		if inst.button("cancel", "Cancel job", tipCancel, c.ButtonKindDangerGhost, whyCancel) {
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

var workerHeaders = []string{"host", "kinds", "queues", "per kind", "doing", "run"}

// workerCells is one worker as text: a row says what it takes, how many jobs
// of a kind it runs at a time, and for this process's own what it is doing,
// which no other process can be asked.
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
	return []string{w.Host, strings.Join(w.Kinds, ", "), queues, strconv.FormatInt(w.MaxWorkers, 10), doing, w.RunId}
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
	if inst.workersRec == nil || !inst.workersAt.Equal(snap.refreshed) {
		if inst.workersRec != nil {
			inst.workersRec.Release()
		}
		rows := make([][]string, 0, snap.workers.Len())
		for _, w := range snap.workers.All() {
			rows = append(rows, workerCells(w))
		}
		inst.workersRec, inst.workersAt, inst.workerRows = recordtable.StringRecord(workerHeaders, rows), snap.refreshed, rows
	}
	rows := inst.workerRows
	text := func(i int) func(int64) recordtable.Cell {
		return func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: rows[row][i], LeftAlign: true, Hover: rows[row][i]}
		}
	}
	widths := []float32{100, 150, 70, 76, 216, 180}
	cols := make([]recordtable.Column, len(workerHeaders))
	for i, h := range workerHeaders {
		cols[i] = recordtable.Column{Arrow: i, Header: h, Width: widths[i], NoSort: true, Cell: text(i)}
	}
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: workersTableTag, Record: inst.workersRec, Columns: cols, NoRowNumbers: true,
		Widths: inst.widths, TableTag: workersTableTag, State: &inst.workersList,
	})
	if res.Err != nil {
		inst.logger.Warn().Err(res.Err).Msg("watchbill app: workers refused their input")
	}
}

func releaseRecord(rec *arrow.RecordBatch) {
	if *rec != nil {
		(*rec).Release()
		*rec = nil
	}
}
