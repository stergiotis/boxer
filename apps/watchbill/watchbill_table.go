package watchbill

import (
	"fmt"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// The job list is a recordtable.RenderGrid over the visible jobs. The grid
// draws records, so the list is held as one: a column per job column,
// carrying the value the header sort compares — a string, or a number where
// the shown text does not sort (an attempt count, a time) — while the cell
// text and tone come from the job itself. The record is rebuilt only when
// the list or the kind filter changes.

// jobColumn is one column: its header, width, alignment, the cell text,
// and the key the sort compares — a string or a number, never both.
type jobColumn struct {
	header  string
	width   float32
	numeric bool
	text    func(j watchbillstore.Job) string
	// timed is text for a cell that is read against the clock.
	timed  func(j watchbillstore.Job, now time.Time) string
	strKey func(j watchbillstore.Job) string
	numKey func(j watchbillstore.Job) int64
	tone   func(j watchbillstore.Job) (color.Color, bool)
	hover  string
	// full is the cell's hover: what the text shortens, nil for none.
	full func(j watchbillstore.Job) string
}

// The columns run from what a person scans for, the state and what the job
// is, to the ids they rarely need; a narrow list cuts the latter.
var jobColumns = []jobColumn{
	{header: "state", width: 96, text: func(j watchbillstore.Job) string { return j.State }, strKey: func(j watchbillstore.Job) string { return j.State }, tone: stateTone, hover: "where the job is; the chips above say what each state means"},
	{header: "kind", width: 150, text: func(j watchbillstore.Job) string { return j.Kind }, strKey: func(j watchbillstore.Job) string { return j.Kind }, hover: "what sort of work it is; a worker runs the kinds it has a handler for"},
	{header: "subject", width: 170, text: func(j watchbillstore.Job) string { return j.Subject }, strKey: func(j watchbillstore.Job) string { return j.Subject }, hover: "what the job works on, as its requester named it"},
	{header: "when", width: 130, timed: momentText, numKey: func(j watchbillstore.Job) int64 { return moment(j).UnixNano() }, full: func(j watchbillstore.Job) string { return exactly(moment(j)) }, hover: "when a finished job finished, or when a waiting one is due"},
	{header: "attempt", width: 72, numeric: true, text: func(j watchbillstore.Job) string { return fmt.Sprintf("%d/%d", j.Attempt, j.MaxAttempts) }, numKey: func(j watchbillstore.Job) int64 { return int64(j.Attempt) }, hover: "attempts made of attempts allowed"},
	{header: "last error", width: 300, text: func(j watchbillstore.Job) string { return firstLine(j.LastError) }, strKey: func(j watchbillstore.Job) string { return j.LastError }, full: func(j watchbillstore.Job) string { return j.LastError }, hover: "the last attempt's error, first line"},
	{header: "queue", width: 80, text: func(j watchbillstore.Job) string { return j.Queue }, strKey: func(j watchbillstore.Job) string { return j.Queue }, hover: "the queue a worker drains"},
	{header: "id", width: 120, text: func(j watchbillstore.Job) string { return j.ID }, strKey: func(j watchbillstore.Job) string { return j.ID }, hover: "the job's id, which is also its run's task id"},
	{header: "worker run", width: 130, text: func(j watchbillstore.Job) string { return j.WorkerRun }, strKey: func(j watchbillstore.Job) string { return j.WorkerRun }, hover: "the run that holds or last changed the job"},
}

// stateTone colours the state cell the way its chip is toned.
func stateTone(j watchbillstore.Job) (col color.Color, ok bool) {
	var def styletokens.RGBA8
	switch j.State {
	case watchbillstore.StateQueued:
		def = styletokens.InfoDefault
	case watchbillstore.StateRunning:
		def = styletokens.AccentDefault
	case watchbillstore.StateSucceeded:
		def = styletokens.SuccessDefault
	case watchbillstore.StateFailed, watchbillstore.StateCancel:
		def = styletokens.WarningDefault
	case watchbillstore.StateDiscarded, watchbillstore.StateAbandoned:
		def = styletokens.ErrorDefault
	default:
		return
	}
	return color.Hex(def.AsHex()), true
}

// jobsSchema is the record's shape: one field per job column, named by its
// header so the width identity is the header, as it was before the list
// was a record.
var jobsSchema = func() *arrow.Schema {
	fields := make([]arrow.Field, 0, len(jobColumns))
	for _, col := range jobColumns {
		typ := arrow.DataType(arrow.BinaryTypes.String)
		if col.numKey != nil {
			typ = arrow.PrimitiveTypes.Int64
		}
		fields = append(fields, arrow.Field{Name: col.header, Type: typ})
	}
	return arrow.NewSchema(fields, nil)
}()

// jobsRecord holds jobs' sort keys as a record, row i being jobs[i].
func jobsRecord(jobs []watchbillstore.Job) (rec arrow.RecordBatch) {
	mem := memory.DefaultAllocator
	arrs := make([]arrow.Array, 0, len(jobColumns))
	for _, col := range jobColumns {
		if col.numKey != nil {
			b := array.NewInt64Builder(mem)
			for _, j := range jobs {
				b.Append(col.numKey(j))
			}
			arrs = append(arrs, b.NewArray())
			b.Release()
			continue
		}
		b := array.NewStringBuilder(mem)
		for _, j := range jobs {
			b.Append(col.strKey(j))
		}
		arrs = append(arrs, b.NewArray())
		b.Release()
	}
	rec = array.NewRecordBatch(jobsSchema, arrs, int64(len(jobs)))
	for _, a := range arrs {
		a.Release()
	}
	return
}

// jobsRecKey names what the list record was built from: a refresh lands a
// new snapshot with a new time, and the kind filter narrows it.
type jobsRecKey struct {
	refreshed time.Time
	kind      string
	n         int
}

// listRecord returns the record for this frame's visible jobs, rebuilding
// it only when the key moved.
func (inst *App) listRecord(key jobsRecKey, jobs []watchbillstore.Job) (rec arrow.RecordBatch) {
	if inst.listRec != nil && inst.listRecKey == key {
		return inst.listRec
	}
	if inst.listRec != nil {
		inst.listRec.Release()
	}
	inst.listRec, inst.listRecKey = jobsRecord(jobs), key
	return inst.listRec
}

// jobGridColumns lays the job columns out for the grid. The width identity
// each yields — the header, and "text" or "number" — is the one the list
// stored widths under before it was a grid, so dragged widths carry over.
func jobGridColumns(jobs []watchbillstore.Job, now time.Time) (cols []recordtable.Column) {
	cols = make([]recordtable.Column, 0, len(jobColumns))
	for i, col := range jobColumns {
		typ := "text"
		if col.numeric {
			typ = "number"
		}
		cols = append(cols, recordtable.Column{
			Arrow: i, Header: col.header, Hover: col.hover, Width: col.width, WidthType: typ,
			Cell: func(row int64) (cell recordtable.Cell) {
				j := jobs[row]
				cell = recordtable.Cell{LeftAlign: !col.numeric}
				if col.timed != nil {
					cell.Text = col.timed(j, now)
				} else {
					cell.Text = col.text(j)
				}
				if col.tone != nil {
					cell.Tone, cell.Toned = col.tone(j)
				}
				if col.full != nil {
					cell.Hover = col.full(j)
				}
				return
			},
		})
	}
	return
}

// jobsTableTag scopes the list's stored widths and the grid, one constant so
// the two cannot drift apart.
const jobsTableTag = "jobs"

func (inst *App) renderList(snap snapshot, jobs []watchbillstore.Job) {
	if len(jobs) == 0 {
		inst.renderNoJobs(snap)
		return
	}
	rec := inst.listRecord(jobsRecKey{refreshed: snap.refreshed, kind: inst.filters.kind, n: len(jobs)}, jobs)
	selected := int64(-1)
	for i, j := range jobs {
		if j.ID == inst.selectedID {
			selected = int64(i)
			break
		}
	}
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: jobsTableTag, Record: rec, Columns: jobGridColumns(jobs, inst.now()), NoRowNumbers: true,
		Widths: inst.widths, TableTag: jobsTableTag,
		Sort: &inst.sort, Order: inst.sort.OrderFor(rec, rec.NumRows()),
		Selected: selected, HasSelection: selected >= 0, State: &inst.list,
	})
	if res.Err != nil {
		inst.logger.Warn().Err(res.Err).Msg("watchbill app: job list refused its input")
	}
	if res.WidthsErr != nil {
		inst.logger.Warn().Err(res.WidthsErr).Msg("watchbill app: storing column widths failed; will retry")
	}
	inst.sort.Apply(res)
	if res.Clicked >= 0 && res.Clicked < int64(len(jobs)) {
		clicked := jobs[res.Clicked].ID
		gesture(inst, opSelect, JobArgs{Id: clicked}, func() { inst.select_(clicked) })
	}
}

// renderNoJobs says which of the ways to have nothing to list this is (L4).
func (inst *App) renderNoJobs(snap snapshot) {
	switch {
	case snap.refreshed.IsZero() && len(inst.problems.Snapshot().Source(srcList).Entries) > 0:
		c.Label("The jobs could not be read; the line at the foot of the window says why. The window keeps trying.").Wrap().Send()
	case snap.refreshed.IsZero():
		c.Label("Reading the jobs…").Send()
	case inst.whyNoClearing() == "":
		c.Label("No job matches the filters.").Wrap().Send()
		if inst.button("clear-empty", "Show every job", tipClear, c.ButtonKindSecondary, "") {
			inst.clear()
		}
	default:
		c.Label("There are no jobs. Work that an app hands over to run in the background is listed here; the app Watchbill demo makes some to try.").Wrap().Send()
	}
}

// --- the trail -------------------------------------------------------------

// The selected job's trail is a grid over the same shape (D1): one string
// record, built when the trail lands, with the attempt as a number so its
// header sorts as one. A click on a row unfolds its error under the grid.

// trailColumn is one trail column: its header, hover and width, and how a
// transition's cell reads.
type trailColumn struct {
	header  string
	hover   string
	width   float32
	numeric bool
	text    func(e eventRow) string
	// full is what the text shortens: the cell's hover and what the header
	// sort compares; nil where the text is all of it.
	full func(e eventRow) string
}

var trailColumns = []trailColumn{
	{header: "at", hover: "when the change was recorded, UTC", width: 150, text: func(e eventRow) string { return trailTime(e.At) }, full: func(e eventRow) string { return e.At }},
	{header: "state", hover: "the state the job entered", width: 96, text: func(e eventRow) string { return e.State }},
	{header: "attempt", hover: "the attempt the change belongs to", width: 72, numeric: true, text: func(e eventRow) string { return fmt.Sprint(e.Attempt) }},
	{header: "note", hover: "what the requester or the worker said", width: 220, text: func(e eventRow) string { return e.Note }, full: func(e eventRow) string { return e.Note }},
	{header: "error", hover: "the attempt's error, first line; click the row to read it whole", width: 300, text: func(e eventRow) string { return firstLine(e.Error) }, full: func(e eventRow) string { return e.Error }},
	{header: "worker run", hover: "the run that recorded it", width: 130, text: func(e eventRow) string { return short(e.WorkerRun) }},
}

// trailSchema is one field per trail column, the attempt an Int64.
var trailSchema = func() *arrow.Schema {
	fields := make([]arrow.Field, 0, len(trailColumns))
	for _, col := range trailColumns {
		typ := arrow.DataType(arrow.BinaryTypes.String)
		if col.numeric {
			typ = arrow.PrimitiveTypes.Int64
		}
		fields = append(fields, arrow.Field{Name: col.header, Type: typ})
	}
	return arrow.NewSchema(fields, nil)
}()

// trailRecord holds the trail as a record, row i being transition i.
func trailRecord(events *eventCols) (rec arrow.RecordBatch) {
	mem := memory.DefaultAllocator
	arrs := make([]arrow.Array, 0, len(trailColumns))
	for _, col := range trailColumns {
		if col.numeric {
			b := array.NewInt64Builder(mem)
			for _, e := range events.All() {
				b.Append(e.Attempt)
			}
			arrs = append(arrs, b.NewArray())
			b.Release()
			continue
		}
		b := array.NewStringBuilder(mem)
		key := col.text
		if col.full != nil {
			key = col.full
		}
		for _, e := range events.All() {
			b.Append(key(e))
		}
		arrs = append(arrs, b.NewArray())
		b.Release()
	}
	rec = array.NewRecordBatch(trailSchema, arrs, int64(events.Len()))
	for _, a := range arrs {
		a.Release()
	}
	return
}

// trailRecKey names what the trail record was built from: the job and the
// refresh that landed its transitions.
type trailRecKey struct {
	job       string
	refreshed time.Time
	n         int
}

// trailRecordFor returns the record for this frame's trail, rebuilding it
// only when the key moved.
func (inst *App) trailRecordFor(key trailRecKey, events *eventCols) (rec arrow.RecordBatch) {
	if inst.trailRec != nil && inst.trailRecKey == key {
		return inst.trailRec
	}
	if inst.trailRec != nil {
		inst.trailRec.Release()
	}
	inst.trailRec, inst.trailRecKey = trailRecord(events), key
	return inst.trailRec
}

// trailGridColumns lays the trail columns out, the state cell toned as its
// badge is.
func trailGridColumns(events *eventCols) (cols []recordtable.Column) {
	cols = make([]recordtable.Column, 0, len(trailColumns))
	for i, col := range trailColumns {
		typ := "text"
		if col.numeric {
			typ = "number"
		}
		cols = append(cols, recordtable.Column{
			Arrow: i, Header: col.header, Hover: col.hover, Width: col.width, WidthType: typ,
			Cell: func(row int64) (cell recordtable.Cell) {
				e := events.Row(int(row))
				cell = recordtable.Cell{Text: col.text(e), LeftAlign: !col.numeric}
				if col.full != nil {
					cell.Hover = col.full(e)
				}
				if col.header == "state" {
					cell.Tone, cell.Toned = stateTone(watchbillstore.Job{State: e.State})
				}
				return
			},
		})
	}
	return
}

// trailTableTag scopes the trail's stored widths and its grid.
const trailTableTag = "trail"

// renderTrailGrid draws the trail and, at the foot of the pane, the clicked
// row's error in full.
func (inst *App) renderTrailGrid(snap snapshot) {
	events := &snap.events
	if inst.shownEvent >= 0 && inst.shownEvent < events.Len() && events.Error[inst.shownEvent] != "" {
		for range c.PanelBottomInside(inst.ids.PrepareStr("trail-error")).Resizable(true).DefaultSize(trailErrorHeight).KeepIter() {
			for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
				c.LabelAtoms(c.Atoms().BeginRichText(events.Error[inst.shownEvent]).Monospace().End().Keep()).Wrap().Selectable(true).Send()
			}
		}
	}
	key := trailRecKey{job: snap.eventsFor, refreshed: snap.refreshed, n: events.Len()}
	rec := inst.trailRecordFor(key, events)
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: trailTableTag, Record: rec, Columns: trailGridColumns(events), NoRowNumbers: true,
		Widths: inst.widths, TableTag: trailTableTag,
		Sort: &inst.trailSort, Order: inst.trailSort.OrderFor(rec, rec.NumRows()),
		Selected: int64(inst.shownEvent), HasSelection: inst.shownEvent >= 0, State: &inst.trailList,
	})
	if res.Err != nil {
		inst.logger.Warn().Err(res.Err).Msg("watchbill app: trail refused its input")
	}
	inst.trailSort.Apply(res)
	if res.Clicked >= 0 && res.Clicked < int64(events.Len()) {
		if int(res.Clicked) == inst.shownEvent {
			inst.shownEvent = -1
		} else {
			inst.shownEvent = int(res.Clicked)
		}
	}
}

// trailErrorHeight is the pane a clicked row's error opens in; a longer one
// scrolls, and the person can drag it taller.
const trailErrorHeight = 90
