package trailviewer

import (
	"fmt"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// exceptionGrid is the exception list's record, a row for each open
// exception, and what its grid keeps between frames.
type exceptionGrid struct {
	rec arrow.RecordBatch
	// ver is the App.excVer the record was made from.
	ver   uint64
	rows  []Exception
	state recordtable.State
	sort  recordtable.SortState
	// at is the row clicked last. A trail row can raise several exceptions,
	// and the selection alone does not say which of them was meant.
	at int
}

func (inst *exceptionGrid) release() {
	if inst.rec != nil {
		inst.rec.Release()
		inst.rec = nil
	}
}

var exceptionSchema = arrow.NewSchema([]arrow.Field{
	{Name: "rule", Type: arrow.BinaryTypes.String},
	{Name: "reason", Type: arrow.BinaryTypes.String},
	{Name: "time", Type: arrow.PrimitiveTypes.Int64},
}, nil)

func (inst *exceptionGrid) build(open []Exception, ver uint64) {
	if inst.rec != nil && inst.ver == ver {
		return
	}
	inst.release()
	inst.ver, inst.rows = ver, open
	b := array.NewRecordBuilder(memory.DefaultAllocator, exceptionSchema)
	defer b.Release()
	for _, e := range open {
		b.Field(0).(*array.StringBuilder).Append(e.Rule)
		b.Field(1).(*array.StringBuilder).Append(e.Reason)
		b.Field(2).(*array.Int64Builder).Append(e.TsNs)
	}
	inst.rec = b.NewRecordBatch()
}

// selected is the row of the exception that stands for trail row id: the one
// clicked last when it is one of them, else the first; -1 when it has none.
func (inst *exceptionGrid) selected(id uint64) int {
	if inst.at < len(inst.rows) && inst.rows[inst.at].Id == id {
		return inst.at
	}
	for i := range inst.rows {
		if inst.rows[i].Id == id {
			return i
		}
	}
	return -1
}

// renderExceptions is the exception list: each open exception with its
// rule and reason; a click selects the row in the table.
func (inst *App) renderExceptions(exc exceptionSet) {
	g := &inst.excGrid
	g.build(exc.open, inst.excVer)
	c.Label(fmt.Sprintf("%d open among the %d rows held; %d cleared by a review mark. A click selects the row.",
		len(exc.open), len(inst.cache.rows), exc.cleared)).Wrap().Send()
	if len(g.rows) == 0 {
		return
	}
	sel := -1
	if inst.hasSelected {
		sel = g.selected(inst.selected.Id)
	}
	hover := func(e *Exception) string {
		return e.Rule + ": " + e.Reason + "\n" + inst.picker.format(time.Unix(0, e.TsNs), "2006-01-02 15:04:05.000 MST")
	}
	cell := func(text func(e *Exception) string) func(row int64) recordtable.Cell {
		return func(row int64) recordtable.Cell {
			e := &g.rows[row]
			return recordtable.Cell{Text: text(e), Hover: hover(e), LeftAlign: true}
		}
	}
	w, _, _ := c.CapturePaneSize(inst.ids.ProbeSeq("exceptions-pane"))
	res := recordtable.Render(recordtable.Input{Ids: inst.ids, ScopeKey: "trail-exceptions", Record: g.rec,
		Sort: &g.sort, Order: g.sort.Order(g.rec), Selected: int64(sel), HasSelection: sel >= 0,
		State: &g.state, NoRowNumbers: true, PaneWidth: w, RowHeight: 22,
		Columns: []recordtable.Column{
			{Arrow: 0, Width: 92, Proportional: true, Cell: cell(func(e *Exception) string { return e.Rule })},
			{Arrow: 1, Width: 90, Share: 1, Proportional: true, Cell: cell(func(e *Exception) string { return e.Reason })},
			// The strip of the lists is narrow; the hover has the time too.
			{Arrow: 2, Width: 76, From: 360, DescFirst: true, Align: recordtable.AlignLeft,
				Cell: cell(func(e *Exception) string { return inst.picker.format(time.Unix(0, e.TsNs), "15:04:05") })},
		}})
	g.sort.Apply(res)
	if res.Clicked < 0 || res.Clicked >= int64(len(g.rows)) {
		return
	}
	g.at = int(res.Clicked)
	if id := g.rows[g.at].Id; !inst.hasSelected || inst.selected.Id != id {
		inst.selectGesture(id)
	}
}
