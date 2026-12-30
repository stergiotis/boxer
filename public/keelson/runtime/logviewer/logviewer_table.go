package logviewer

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// settleFrames is how many frames a scroll is asked for: the table reports
// what it drew a frame late, and the pane under it takes one to open.
const settleFrames = 4

// lineTable is the table of lines, oldest first: the record it draws, where it
// scrolls to by itself, and what it last showed.
type lineTable struct {
	rec    arrow.RecordBatch
	recSeq uint64
	// newest and count name the lines the record holds, well enough to tell
	// a read that found none from one that did.
	newest string
	count  int
	state  recordtable.State
	// callers is whether any line says where it was written; the column is
	// drawn only then.
	callers bool
	// width is the pane's width the columns are laid out for.
	width float32

	// tail and reveal are the frames left in which the table is held at the
	// newest line, or at the selected one.
	tail   int
	reveal int
	// followed and marked are the follow switch and the selected line the
	// table last saw.
	followed bool
	marked   string
	// from is the first line drawn at the last frame nothing scrolled the
	// table by itself, -1 when there is none to compare with.
	from int64
	// visFrom and visTo are the lines [from, to) the last frame drew.
	visFrom, visTo int64
}

func (inst *lineTable) scrolling() bool { return inst.tail > 0 || inst.reveal > 0 }

func (inst *lineTable) release() {
	if inst.rec != nil {
		inst.rec.Release()
		inst.rec = nil
	}
}

var lineSchema = arrow.NewSchema([]arrow.Field{
	{Name: "time", Type: arrow.FixedWidthTypes.Timestamp_ns},
	{Name: "level", Type: arrow.BinaryTypes.String},
	{Name: "app", Type: arrow.BinaryTypes.String},
	{Name: "message", Type: arrow.BinaryTypes.String},
	{Name: "caller", Type: arrow.BinaryTypes.String},
}, nil)

// bind makes the record of rows, once per seq. It reports whether the lines
// are others than before: most reads find no new one.
func (inst *lineTable) bind(seq uint64, rows chronological) (changed bool) {
	if inst.rec != nil && inst.recSeq == seq {
		return false
	}
	inst.release()
	inst.callers = false
	b := array.NewRecordBuilder(memory.DefaultAllocator, lineSchema)
	defer b.Release()
	for i := range rows.len() {
		r := rows.at(i).Row
		b.Field(0).(*array.TimestampBuilder).Append(arrow.Timestamp(r.Ts.UnixNano()))
		b.Field(1).(*array.StringBuilder).Append(r.Level)
		b.Field(2).(*array.StringBuilder).Append(string(r.AppId))
		b.Field(3).(*array.StringBuilder).Append(r.Message)
		b.Field(4).(*array.StringBuilder).Append(r.Caller)
		inst.callers = inst.callers || r.Caller != ""
	}
	newest := rowKey(rows.newest[0])
	changed = newest != inst.newest || rows.len() != inst.count
	inst.rec, inst.recSeq, inst.newest, inst.count = b.NewRecordBatch(), seq, newest, rows.len()
	return
}

// note is one frame's bookkeeping before the table is drawn: lines that
// changed, and follow switched on, take a followed table to the newest line,
// but not while a line is selected, which would leave the view as it is read; a
// line newly selected is brought into view when it is not.
func (inst *lineTable) note(changed, follow bool, marked string) {
	if follow && (changed || !inst.followed) {
		inst.tail = settleFrames
	}
	if marked != inst.marked {
		inst.reveal = 0
		if marked != "" {
			inst.reveal = settleFrames
		} else if follow {
			inst.tail = settleFrames
		}
	}
	if changed {
		inst.from = -1
	}
	if !follow || marked != "" {
		inst.tail = 0
	}
	inst.followed, inst.marked = follow, marked
}

// target is the line this frame scrolls to, -1 for none. A selected line that
// is in view stays where it is.
func (inst *lineTable) target(rows, selected int64) int64 {
	switch {
	case inst.reveal > 0:
		if selected >= 0 && (selected < inst.visFrom || selected >= inst.visTo) {
			return selected
		}
	case inst.tail > 0:
		return rows - 1
	}
	return -1
}

// drawn takes what the table showed. It reports whether the person scrolled
// away from the newest line: the first line drawn moved up over the same rows,
// nothing here scrolled, and the newest is out of view.
func (inst *lineTable) drawn(from, to, rows int64) (left bool) {
	inst.visFrom, inst.visTo = from, to
	if inst.scrolling() {
		inst.tail, inst.reveal = max(inst.tail-1, 0), max(inst.reveal-1, 0)
		inst.from = -1
		return false
	}
	if to == 0 {
		return false
	}
	left = inst.marked == "" && inst.from >= 0 && from < inst.from && to < rows
	inst.from = from
	return
}

// The columns' widths; the message takes what they leave of the pane.
const (
	timeWidth    float32 = 110
	datedWidth   float32 = 196
	levelWidth   float32 = 62
	appColWidth  float32 = 130
	callerWidth  float32 = 200
	messageFloor float32 = 260
	// tableMargin is what the table keeps for its scroll bar.
	tableMargin float32 = 16
	// callerFrom is the pane's width from which the caller has its full
	// width; under it the message needs the room more.
	callerFrom   float32 = 1000
	callerNarrow float32 = 120

	// glyphWidth is about the width of one character in the table.
	glyphWidth float32 = 7.85

	linesTableTag = "lines"
)

func (inst *LogViewerApp) renderLines() {
	newest := inst.shownRows()
	if len(newest) == 0 {
		inst.renderNoLines()
		return
	}
	rows := chronological{newest: newest}
	t := &inst.table
	changed := t.bind(inst.shownSeq, rows)
	pane, _, ok := c.CapturePaneSize(inst.ids.ProbeSeq("lines"))
	if !ok {
		c.RequestRepaint()
		return
	}
	refit := pane-t.width > 1 || t.width-pane > 1
	if refit {
		t.width = pane
	}
	selected, marked := int64(-1), ""
	if inst.hasSelected {
		marked = rowKey(inst.selected)
		selected = rows.find(inst.selected)
	}
	t.note(changed, inst.follow, marked)
	to := t.target(int64(rows.len()), selected)
	now := time.Now()
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: linesTableTag, TableTag: linesTableTag, Record: t.rec,
		Columns: lineColumns(rows, t.width, t.callers, selected, now),
		Widths:  inst.widths, Selected: selected, HasSelection: selected >= 0,
		ScrollTo: to, HasScrollTo: to >= 0, Refit: refit, NoRowNumbers: true, State: &t.state,
	})
	if res.Err != nil {
		log.Warn().Err(res.Err).Msg("logviewer: the table refused its input")
	}
	if t.drawn(res.VisibleFrom, res.VisibleTo, int64(rows.len())) && inst.follow {
		inst.setFollowGesture(false)
	}
	if res.Clicked >= 0 {
		// A click on the selected line closes it; the gesture carries the next
		// state, so the command sets and never toggles.
		inst.selectGesture(rows.at(int(res.Clicked)), res.Clicked != selected)
	}
}

// lineColumns lays the columns out over a pane of width.
func lineColumns(rows chronological, width float32, callers bool, selected int64, now time.Time) (cols []recordtable.Column) {
	when, caller := timeWidth, callerWidth
	// The lines are oldest first, so the first one says whether any needs its
	// day.
	if y, m, d := rows.at(0).Row.Ts.Local().Date(); [3]int{y, int(m), d} != today(now) {
		when = datedWidth
	}
	switch {
	case !callers:
		caller = 0
	case width < callerFrom:
		caller = callerNarrow
	}
	message := max(width-when-levelWidth-appColWidth-caller-tableMargin, messageFloor)
	cell := func(text func(r *factsstore.LogRow) (text, hover string)) func(row int64) recordtable.Cell {
		return func(row int64) (cell recordtable.Cell) {
			r := rows.at(int(row)).Row
			cell.LeftAlign = true
			cell.Text, cell.Hover = text(&r)
			if row != selected {
				cell.Fill, cell.Filled = rowTint(r.Level)
			}
			return
		}
	}
	level := cell(func(r *factsstore.LogRow) (string, string) { return levelLabel(r.Level), "" })
	cols = []recordtable.Column{
		{Arrow: 0, Width: when, NoFit: true, NoSort: true, Hover: "When the line was written, in local time", Cell: cell(
			func(r *factsstore.LogRow) (string, string) { return lineTime(r.Ts, now), exactTime(r.Ts) })},
		{Arrow: 1, Width: levelWidth, NoFit: true, NoSort: true, Hover: "How severe the program says it is", Cell: func(row int64) (cell recordtable.Cell) {
			cell = level(row)
			cell.Tone, cell.Toned = levelInk(rows.at(int(row)).Row.Level)
			return
		}},
		{Arrow: 2, Width: appColWidth, NoFit: true, NoSort: true, Hover: "The app or service that wrote it", Cell: cell(
			func(r *factsstore.LogRow) (string, string) { return shortAppId(string(r.AppId)), string(r.AppId) })},
		{Arrow: 3, Width: message, NoFit: true, NoSort: true, Hover: "The message, and the error it carries", Cell: cell(
			func(r *factsstore.LogRow) (text, hover string) {
				text = lineText(r)
				if float32(utf8.RuneCountInString(text))*glyphWidth > message || strings.HasSuffix(text, "…") {
					hover = strings.TrimSpace(r.Message + "\n" + r.Error)
				}
				return
			})},
	}
	if callers {
		cols = append(cols, recordtable.Column{Arrow: 4, Width: caller, NoFit: true, NoSort: true, Hover: "The line of code that wrote it", Cell: cell(
			func(r *factsstore.LogRow) (string, string) { return shortCaller(r.Caller), r.Caller })})
	}
	return
}

func today(now time.Time) [3]int {
	y, m, d := now.Local().Date()
	return [3]int{y, int(m), d}
}

// levelInk colours the level of a warning or an error.
func levelInk(level string) (ink color.Color, ok bool) {
	switch levelTone(level) {
	case badge.ToneWarning:
		return color.Hex(styletokens.WarningDefault.AsHex()), true
	case badge.ToneError:
		return color.Hex(styletokens.ErrorDefault.AsHex()), true
	}
	return
}

// rowTint is the background of a warning's or an error's line.
func rowTint(level string) (tint color.Color, ok bool) {
	switch levelTone(level) {
	case badge.ToneWarning:
		return color.Hex(styletokens.WarningSubtle.AsHex()), true
	case badge.ToneError:
		return color.Hex(styletokens.ErrorSubtle.AsHex()), true
	}
	return
}

// renderNoLines says why the table is empty.
func (inst *LogViewerApp) renderNoLines() {
	why := inst.whyNoClearing()
	switch {
	case !inst.cache.filled && inst.cache.lastErr != nil:
		c.Label("The log could not be read; the row at the foot of the window says why. The window tries again by itself.").Wrap().Send()
	case !inst.cache.filled:
		c.Label("Reading the log…").Send()
	case why == "":
		c.Label("No line matches the filters.").Send()
		if cmdwidget.Button(inst.ids.PrepareStr("clear-empty"), "Clear filters").Tip(tipClear).SendResp() {
			inst.setFilterGesture(noFilter)
		}
	default:
		c.Label("No line of this run is stored so far. A line can take a few seconds to arrive.").Wrap().Send()
	}
}
