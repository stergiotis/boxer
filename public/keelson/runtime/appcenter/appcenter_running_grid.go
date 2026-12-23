package appcenter

import (
	"fmt"
	"math"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help/search"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// The Running tab draws its lists as recordtable grids (ADR-0348 §SD1): the
// open windows, the services, and the tasks no open window owns. A grid
// draws a record, so each list is held as one: a column per shown column,
// carrying the value its sort compares, while the cell text comes from the
// row itself. The records are rebuilt once per read. The filter orders
// nothing, it only leaves rows out of the order the grid draws.

const (
	runningWindowsTag = "running-windows"
	runningUnownedTag = "running-unowned"
)

// runningGrids is what the tab's grids keep between frames.
type runningGrids struct {
	widths     *colwidth.Resolver
	widthsInit bool
	// at is the read the records were built from, cpuAt the measurement.
	at           time.Time
	cpuAt        time.Time
	windows      arrow.RecordBatch
	unowned      arrow.RecordBatch
	services     arrow.RecordBatch
	windowsGrid  recordtable.State
	unownedGrid  recordtable.State
	servicesGrid recordtable.State
	windowsSort  recordtable.SortState
	unownedSort  recordtable.SortState
	servicesSort recordtable.SortState
	// The filtered display orders, reused across frames.
	windowsShown  []int64
	unownedShown  []int64
	servicesShown []int64
	windowsFit    columnFit
	unownedFit    columnFit
	servicesFit   columnFit
}

// records builds the grids' records from rn, once per read and per CPU
// measurement.
func (inst *runningGrids) records(rn *running, cx *cellCtx) {
	var cpuAt time.Time
	if cx.cpu != nil {
		cpuAt = cx.cpu.at
	}
	if inst.windows != nil && inst.at.Equal(rn.read) && inst.cpuAt.Equal(cpuAt) {
		return
	}
	inst.release()
	inst.windows = gridRecord(windowColumns, rn.view.rows, cx)
	inst.unowned = gridRecord(unownedColumns, rn.view.unowned, cx)
	inst.services = gridRecord(serviceColumns(&rn.view), rn.view.services, cx)
	inst.at, inst.cpuAt = rn.read, cpuAt
}

func (inst *runningGrids) release() {
	if inst.windows != nil {
		inst.windows.Release()
		inst.windows = nil
	}
	if inst.unowned != nil {
		inst.unowned.Release()
		inst.unowned = nil
	}
	if inst.services != nil {
		inst.services.Release()
		inst.services = nil
	}
}

// ensureWidths acquires the column-width resolver on the first frame; the
// store comes from the frame context. Without one, widths are not kept.
func (inst *App) ensureWidths(ctx app.FrameContextI) {
	g := &inst.running
	if g.widthsInit {
		return
	}
	g.widthsInit = true
	store := colwidth.StoreOf(ctx)
	if store == nil {
		return
	}
	res, err := colwidth.New(app.ContextOf(ctx), store, colwidth.Opts{
		AppId: ctx.AppId(), InstanceKey: ctx.InstanceKey(),
		MinPoints: float64(recordtable.DragMinWidth(inst.density)),
		MaxPoints: float64(recordtable.MaxColumnWidth),
	})
	if err != nil {
		inst.logger.Warn().Err(err).Msg("appcenter: column-width resolver unavailable")
		return
	}
	if lErr := res.Load(); lErr != nil {
		inst.logger.Warn().Err(lErr).Msg("appcenter: stored column widths could not be loaded")
	}
	g.widths = res
}

// cellCtx is what a cell reads besides its row.
type cellCtx struct {
	loopP50Us int64
	now       time.Time
	closing   map[uint64]bool
	// cpu is the last CPU measurement, nil before one (ADR-0351 §SD3).
	cpu *cpuMeasurement
	// pauseWant is what the person asked of windows' pause, until a read
	// agrees (ADR-0354 §SD4).
	pauseWant map[uint64]bool
	// self is this window's key.
	self uint64
	// names are the registered apps' display names by id; the leaf of the
	// id stands in for one that is missing.
	names map[string]string
}

// nameOf is the app as the lists name it.
func (inst *cellCtx) nameOf(appId string) string {
	if n := inst.names[appId]; n != "" {
		return n
	}
	return shortApp(appId)
}

// paused says whether the row's window is paused as the tab shows it.
func (inst *cellCtx) paused(r *runningRow) bool { return pausedAs(inst.pauseWant, r) }

// pausedCell is a paused window's frame-time cell: its frames stopped, so
// the times say nothing about now.
func pausedCell(r *runningRow, cx *cellCtx) recordtable.Cell {
	if r.pausedSince == "" {
		return weakCell("paused")
	}
	return weakCell("paused " + ageOf(r.pausedSince, cx.now))
}

// gridColumn is one column of a list of T: its header, its sort key — a
// string or a number, never both — and its cell. A sort key reads the cell
// context only for what the record is rebuilt on: the read and the CPU
// measurement.
type gridColumn[T any] struct {
	header string
	hover  string
	width  float32
	str    func(r *T, cx *cellCtx) string
	num    func(r *T, cx *cellCtx) int64
	cell   func(r *T, cx *cellCtx) recordtable.Cell
}

// unsampled sorts a window with no frames below every sampled one.
const unsampled = -1

func sampledOr(r *runningRow, us int64) int64 {
	if !r.sampled {
		return unsampled
	}
	return us
}

func weakCell(text string) recordtable.Cell { return recordtable.Cell{Text: text, Weak: true} }

func textCell(text string) recordtable.Cell { return recordtable.Cell{Text: text, LeftAlign: true} }

// The columns are what tells one window from another at a glance; the rest
// of what the read holds of a window is in the pane of the selected one.
var windowColumns = []gridColumn[runningRow]{
	{header: "app", width: 120, hover: "The app the window runs",
		str: func(r *runningRow, _ *cellCtx) string { return rowName(r) },
		cell: func(r *runningRow, _ *cellCtx) recordtable.Cell {
			cl := textCell(rowName(r))
			cl.Hover = r.appId
			return cl
		}},
	{header: "window", width: 190, hover: "The window's title, and whether it is closing, paused, or held by an agent's task",
		str: func(r *runningRow, _ *cellCtx) string { return r.title },
		cell: func(r *runningRow, cx *cellCtx) recordtable.Cell {
			cl := textCell(r.title)
			switch {
			case cx.closing[r.key]:
				cl.Text, cl.Weak = r.title+"  (closing)", true
			case cx.paused(r):
				cl.Text, cl.Weak = r.title+"  (paused)", true
			case len(r.agentTasks) > 0:
				cl.Text = r.title + "  (agent)"
			case r.key == cx.self && cx.self != 0:
				cl.Text = r.title + "  (this window)"
			}
			cl.Hover = cl.Text
			return cl
		}},
	{header: "typical frame", width: 115, hover: "How long drawing the window takes in half of its recent frames, or less (the median)",
		num: func(r *runningRow, _ *cellCtx) int64 { return sampledOr(r, r.p50Us) },
		cell: func(r *runningRow, cx *cellCtx) recordtable.Cell {
			if cx.paused(r) {
				return pausedCell(r, cx)
			}
			if !r.sampled {
				return weakCell("not drawn")
			}
			return recordtable.Cell{Text: fmtUs(r.p50Us)}
		}},
	{header: "slow frame", width: 92, hover: "What one in twenty of its recent frames takes, or more (the 95th percentile). Coloured from " + slowFrameText + " on, where the host warns: every window waits while one is drawn",
		num: func(r *runningRow, _ *cellCtx) int64 { return sampledOr(r, r.p95Us) },
		cell: func(r *runningRow, cx *cellCtx) recordtable.Cell {
			if !r.sampled || cx.paused(r) {
				return weakCell("")
			}
			cl := recordtable.Cell{Text: fmtUs(r.p95Us)}
			if r.p95Us >= slowFrameUs {
				cl.Tone, cl.Toned = color.Hex(styletokens.WarningDefault.AsHex()), true
			}
			return cl
		}},
	{header: "CPU", width: 60, hover: "Share of one core the window and its tasks used during the last Measure CPU; empty before one, and for a window opened since",
		num: func(r *runningRow, cx *cellCtx) int64 {
			pct, ok := cx.cpu.windowShare(r.key)
			if !ok {
				return unsampled
			}
			return int64(math.Round(pct * 10))
		},
		cell: func(r *runningRow, cx *cellCtx) recordtable.Cell {
			pct, ok := cx.cpu.windowShare(r.key)
			if !ok {
				return weakCell("")
			}
			return recordtable.Cell{Text: fmtPct(pct)}
		}},
	{header: "under way", width: 200, hover: "The first to start of the background tasks the window has under way, for how long it has run, and how many more there are. Work it started without the task API is not counted",
		num: func(r *runningRow, _ *cellCtx) int64 { return int64(r.tasks) },
		cell: func(r *runningRow, cx *cellCtx) recordtable.Cell {
			if r.tasks == 0 {
				return weakCell("")
			}
			cl := textCell(r.oldestTitle + ", " + ageOf(r.oldestCreateAt, cx.now))
			if r.tasks > 1 {
				cl.Text += fmt.Sprintf(" (and %d more)", r.tasks-1)
			}
			cl.Hover = cl.Text
			return cl
		}},
}

var unownedColumns = []gridColumn[unownedTask]{
	{header: "task", width: 220, hover: "The task's title",
		str:  func(u *unownedTask, _ *cellCtx) string { return u.title },
		cell: func(u *unownedTask, _ *cellCtx) recordtable.Cell { return textCell(u.title) }},
	{header: "kind", width: 120, hover: "The task's kind",
		str:  func(u *unownedTask, _ *cellCtx) string { return u.kind },
		cell: func(u *unownedTask, _ *cellCtx) recordtable.Cell { return textCell(u.kind) }},
	{header: "state", width: 90, hover: "Running, cancelling or abandoned",
		str:  func(u *unownedTask, _ *cellCtx) string { return u.state },
		cell: func(u *unownedTask, _ *cellCtx) recordtable.Cell { return textCell(u.state) }},
	{header: "started by", width: 190, hover: "The app whose window started it and has closed since, or the runtime",
		str: func(u *unownedTask, _ *cellCtx) string { return u.ownerAppId },
		cell: func(u *unownedTask, cx *cellCtx) recordtable.Cell {
			cl := textCell(startedByText(u, cx))
			cl.Hover = u.ownerAppId
			return cl
		}},
	{header: "for", width: 80, hover: "How long it has run",
		str: func(u *unownedTask, _ *cellCtx) string { return u.createdAt },
		cell: func(u *unownedTask, cx *cellCtx) recordtable.Cell {
			return recordtable.Cell{Text: ageOf(u.createdAt, cx.now)}
		}},
}

// gridRecord holds rows' sort keys as a record, row i being rows[i]; one
// field per column, named by its header.
func gridRecord[T any](cols []gridColumn[T], rows []T, cx *cellCtx) (rec arrow.RecordBatch) {
	mem := memory.DefaultAllocator
	fields := make([]arrow.Field, 0, len(cols))
	arrs := make([]arrow.Array, 0, len(cols))
	for _, col := range cols {
		if col.num != nil {
			b := array.NewInt64Builder(mem)
			for i := range rows {
				b.Append(col.num(&rows[i], cx))
			}
			arrs = append(arrs, b.NewArray())
			b.Release()
			fields = append(fields, arrow.Field{Name: col.header, Type: arrow.PrimitiveTypes.Int64})
			continue
		}
		b := array.NewStringBuilder(mem)
		for i := range rows {
			b.Append(col.str(&rows[i], cx))
		}
		arrs = append(arrs, b.NewArray())
		b.Release()
		fields = append(fields, arrow.Field{Name: col.header, Type: arrow.BinaryTypes.String})
	}
	rec = array.NewRecordBatch(arrow.NewSchema(fields, nil), arrs, int64(len(rows)))
	for _, a := range arrs {
		a.Release()
	}
	return
}

// gridColumns lays cols out for the grid over rows. A number sorts
// descending first: the interesting end of a time or a count is the top.
func gridColumns[T any](cols []gridColumn[T], rows []T, cx *cellCtx) (out []recordtable.Column) {
	out = make([]recordtable.Column, 0, len(cols))
	for i, col := range cols {
		typ := "text"
		if col.num != nil {
			typ = "number"
		}
		out = append(out, recordtable.Column{
			Arrow: i, Header: col.header, Hover: col.hover, Width: col.width, WidthType: typ, DescFirst: col.num != nil,
			Cell: func(row int64) recordtable.Cell { return col.cell(&rows[row], cx) },
		})
	}
	return
}

// columnFit is the longest text, in characters, each column of a list was
// last fitted to.
type columnFit []int

// refit says whether a text drawn now is longer than what its column was
// fitted to, and keeps the lengths when it is. The grid fits once, on the
// first rows it gets, and these lists change under it: "9 s" becomes "12 s",
// a window is paused, a service gets a reason to run. A shorter text moves
// nothing. Linear in the cells of order, or of every row when it is nil: a
// screenful of open windows each frame, up to a few hundred rows once per
// read on an app's page.
func refit[T any](f *columnFit, cols []gridColumn[T], rows []T, order []int64, cx *cellCtx) bool {
	now := make(columnFit, len(cols))
	measure := func(row *T) {
		for i := range cols {
			n := utf8.RuneCountInString(cols[i].cell(row, cx).Text)
			now[i] = max(now[i], min(n, recordtable.FitMaxRunes))
		}
	}
	if order == nil {
		for i := range rows {
			measure(&rows[i])
		}
	} else {
		for _, i := range order {
			measure(&rows[i])
		}
	}
	grown := len(*f) != len(now)
	for i := 0; i < len(now) && !grown; i++ {
		grown = now[i] > (*f)[i]
	}
	if grown {
		*f = now
	}
	return grown
}

// hits says whether every pattern of the battery is found in one of texts;
// an empty battery is found in anything (F1).
func hits(b *search.Battery, texts ...string) bool {
	for i := range b.Patterns {
		if !slices.ContainsFunc(texts, b.Patterns[i].Matches) {
			return false
		}
	}
	return true
}

// windowMatches says whether the filter finds the window by its app's id or
// name, its title, one of its tasks' titles, or "paused" for a paused one.
func windowMatches(r *runningRow, b *search.Battery) bool {
	if b.IsZero() {
		return true
	}
	texts := append([]string{r.appId, r.display, r.title}, r.taskTitles...)
	if r.pausedSince != "" {
		texts = append(texts, "paused")
	}
	return hits(b, texts...)
}

// unownedMatches says whether the filter finds the task by its title, kind
// or owner.
func unownedMatches(u *unownedTask, b *search.Battery) bool {
	return hits(b, u.title, u.kind, u.ownerAppId)
}

// shownOrder is the display order of the rows keep admits: the sort's order,
// or the record's when order is nil, filtered into buf. It is never nil, so
// a filter that admits nothing draws no rows rather than all of them.
func shownOrder(order []int64, n int, keep func(i int64) bool, buf []int64) []int64 {
	if buf == nil {
		buf = make([]int64, 0, n)
	}
	buf = buf[:0]
	for pos := range int64(n) {
		i := pos
		if order != nil {
			i = order[pos]
		}
		if keep(i) {
			buf = append(buf, i)
		}
	}
	return buf
}

// gridResult logs what a grid refused or failed to store.
func (inst *App) gridResult(which string, res recordtable.Result) {
	if res.Err != nil {
		inst.logger.Warn().Err(res.Err).Str("grid", which).Msg("appcenter: the running grid refused its input")
	}
	if res.WidthsErr != nil {
		inst.logger.Warn().Err(res.WidthsErr).Str("grid", which).Msg("appcenter: storing column widths failed; will retry")
	}
}
