package jackstay

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	jk "github.com/stergiotis/boxer/public/db/clickhouse/jackstay"
	"github.com/stergiotis/boxer/public/hmi/progressest"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// The plan's tables are listed on two pages, each with a grid of its own: by
// what the structure step found, and by what the comparison found. A grid
// draws a record, which holds what a header click sorts by; the cells' text
// comes from the plan. The selected table is one for both pages.

// planGridHeight is the most either grid takes of its page, so that what the
// page says about the selected table stays near it.
const planGridHeight = 320

// planGrid is what one of the two grids keeps between frames.
type planGrid struct {
	// plan and rev name the plan state rec and rows were made from.
	plan *jk.Plan
	rev  uint64
	rec  arrow.RecordBatch
	// rows are the plan's tables by index, in the record's order.
	rows  []int
	state recordtable.State
	sort  recordtable.SortState
}

func (inst *planGrid) release() {
	if inst.rec != nil {
		inst.rec.Release()
		inst.rec = nil
	}
}

// fill makes the record anew when the plan has been replaced: a row for each
// table keep accepts, its values appended by row.
func (inst *planGrid) fill(p *jk.Plan, rev uint64, schema *arrow.Schema, keep func(t *jk.PlanTable) bool, row func(b *array.RecordBuilder, t *jk.PlanTable)) {
	if inst.rec != nil && inst.plan == p && inst.rev == rev {
		return
	}
	inst.release()
	inst.plan, inst.rev, inst.rows = p, rev, inst.rows[:0]
	b := array.NewRecordBuilder(memory.DefaultAllocator, schema)
	defer b.Release()
	for i := range p.Tables {
		if t := &p.Tables[i]; keep(t) {
			inst.rows = append(inst.rows, i)
			row(b, t)
		}
	}
	inst.rec = b.NewRecordBatch()
}

// table is the plan's table a record row stands for.
func (inst *planGrid) table(row int64) *jk.PlanTable { return &inst.plan.Tables[inst.rows[row]] }

// renderPlanGrid draws a grid of the plan's tables; a click selects one.
func (inst *App) renderPlanGrid(key string, g *planGrid, cols []recordtable.Column) {
	sel := slices.IndexFunc(g.rows, func(i int) bool { return g.plan.Tables[i].Source == inst.selected })
	w, _, _ := c.CapturePaneSize(inst.ids.ProbeSeq(key + "-pane"))
	res := recordtable.Render(recordtable.Input{Ids: inst.ids, ScopeKey: key, Record: g.rec, Columns: cols,
		Sort: &g.sort, Order: g.sort.Order(g.rec), Selected: int64(sel), HasSelection: sel >= 0,
		Widths: inst.widths, State: &g.state, NoRowNumbers: true, PaneWidth: w, MaxHeight: planGridHeight})
	g.sort.Apply(res)
	if res.Clicked >= 0 && res.Clicked < int64(len(g.rows)) {
		inst.selected = g.table(res.Clicked).Source
	}
}

var structureSchema = arrow.NewSchema([]arrow.Field{
	{Name: "verdict", Type: arrow.BinaryTypes.String},
	{Name: "source", Type: arrow.BinaryTypes.String},
	{Name: "target", Type: arrow.BinaryTypes.String},
	{Name: "rows", Type: arrow.PrimitiveTypes.Uint64},
	{Name: "size", Type: arrow.PrimitiveTypes.Uint64},
	{Name: "leeway", Type: arrow.BinaryTypes.String},
}, nil)

func structureRow(b *array.RecordBuilder, t *jk.PlanTable) {
	b.Field(0).(*array.StringBuilder).Append(t.Verdict.String())
	b.Field(1).(*array.StringBuilder).Append(t.Source.String())
	b.Field(2).(*array.StringBuilder).Append(t.Target.String())
	b.Field(3).(*array.Uint64Builder).Append(t.Rows)
	b.Field(4).(*array.Uint64Builder).Append(t.Bytes)
	b.Field(5).(*array.StringBuilder).Append(leewayText(t))
}

func leewayText(t *jk.PlanTable) (s string) {
	switch {
	case !t.Leeway:
		return "—"
	case t.LeewayRelation != "":
		return "yes (" + t.LeewayRelation + ")"
	}
	return "yes"
}

// nameCell is a table's name; two names of one database differ at the end.
func nameCell(name string) recordtable.Cell {
	return recordtable.Cell{Text: name, Elide: recordtable.ElideStart, LeftAlign: true}
}

func toned(cl recordtable.Cell, tone styletokens.Tone) recordtable.Cell {
	if tone != styletokens.ToneNeutral {
		cl.Tone, cl.Toned = color.Hex(tone.Fill().AsHex()), true
	}
	return cl
}

// renderStructureTables is the Structure page's grid: every table of the
// plan and its verdict.
func (inst *App) renderStructureTables() {
	g := &inst.structureGrid
	g.fill(inst.plan, inst.planRev, structureSchema, func(*jk.PlanTable) bool { return true }, structureRow)
	inst.renderPlanGrid("tables", g, []recordtable.Column{
		{Arrow: 0, Width: 110, Hover: "what the target needs before this table can be synced", Cell: func(row int64) recordtable.Cell {
			t := g.table(row)
			return toned(recordtable.Cell{Text: t.Verdict.String(), Hover: tableGloss(t), LeftAlign: true}, verdictTone(t.Verdict))
		}},
		{Arrow: 1, Width: 160, Share: 1, Cell: func(row int64) recordtable.Cell { return nameCell(g.table(row).Source.String()) }},
		{Arrow: 2, Width: 160, Share: 1, From: 680, Cell: func(row int64) recordtable.Cell { return nameCell(g.table(row).Target.String()) }},
		{Arrow: 3, Width: 110, DescFirst: true, Hover: "rows on the source"},
		{Arrow: 4, Width: 90, DescFirst: true, Hover: "size on the source", Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: progressest.FormatBytes(int64(g.table(row).Bytes))}
		}},
		{Arrow: 5, Width: 130, From: 800, Hover: "whether the data catalog classifies the table as leeway"},
	})
}

var diffSchema = arrow.NewSchema([]arrow.Field{
	{Name: "table", Type: arrow.BinaryTypes.String},
	{Name: "content", Type: arrow.PrimitiveTypes.Int64},
	{Name: "chunks", Type: arrow.PrimitiveTypes.Int64},
}, nil)

func diffRow(b *array.RecordBuilder, t *jk.PlanTable) {
	content, differing := diffRank(t), int64(0)
	if t.IsDiffable() && t.Diff != nil {
		differing = int64(len(t.Diff.Differing))
	}
	b.Field(0).(*array.StringBuilder).Append(t.Source.String())
	b.Field(1).(*array.Int64Builder).Append(content)
	b.Field(2).(*array.Int64Builder).Append(differing)
}

// diffRank orders the tables by how much their content is known to differ:
// the rows that do, then the identical ones, then those not compared, then
// those that cannot be yet.
func diffRank(t *jk.PlanTable) int64 {
	switch d := t.Diff; {
	case !t.IsDiffable():
		return -2
	case d == nil:
		return -1
	case d.IsIdentical():
		return 0
	default:
		// A leaf too large to compare counts no rows, and differs.
		return max(int64(d.Missing+d.Extra+d.Changed), 1)
	}
}

// diffCell says how a table's content compares.
func diffCell(t *jk.PlanTable) recordtable.Cell {
	d := t.Diff
	switch {
	case !t.IsDiffable():
		return recordtable.Cell{Text: "apply the DDL first", Weak: true}
	case d == nil:
		return recordtable.Cell{Text: "not compared", Weak: true}
	case d.IsIdentical():
		return toned(recordtable.Cell{Text: "identical"}, styletokens.ToneSuccess)
	}
	s := fmt.Sprintf("%d missing, %d extra, %d changed", d.Missing, d.Extra, d.Changed)
	tip := "rows missing on the target, extra on the target, and present on both with different content"
	if d.UnresolvedLeaves > 0 {
		s += fmt.Sprintf(" (+%d leaves not compared row by row)", d.UnresolvedLeaves)
		tip += "\nsome differing leaves were too large for the row-by-row budget; their rows are not counted"
	}
	if d.MaybeSpurious {
		s += " — merge engine read without FINAL"
		tip += "\na merge engine read without FINAL: rows a merge would drop still count"
	}
	return toned(recordtable.Cell{Text: s, Hover: s + "\n" + tip}, styletokens.ToneWarning)
}

func diffChunks(t *jk.PlanTable) string {
	switch d := t.Diff; {
	case !t.IsDiffable() || d == nil:
		return ""
	case d.IsIdentical():
		return strconv.Itoa(int(d.Chunks))
	default:
		return fmt.Sprintf("%d of %d differ", len(d.Differing), d.Chunks)
	}
}

// renderDiffTables is the Differences page's grid: every table that can be
// synced and how its content compares.
func (inst *App) renderDiffTables() {
	g := &inst.diffGrid
	g.fill(inst.plan, inst.planRev, diffSchema, func(t *jk.PlanTable) bool { return t.Verdict.IsSyncable() }, diffRow)
	inst.renderPlanGrid("diffs", g, []recordtable.Column{
		{Arrow: 0, Width: 160, Share: 2, Cell: func(row int64) recordtable.Cell { return nameCell(g.table(row).Source.String()) }},
		{Arrow: 1, Width: 240, Share: 3, DescFirst: true, Align: recordtable.AlignLeft,
			Hover: "how the target's rows compare with the source's; sorts by how many differ",
			Cell:  func(row int64) recordtable.Cell { return diffCell(g.table(row)) }},
		{Arrow: 2, Width: 130, DescFirst: true, Hover: "chunks compared, and how many of them differ",
			Cell: func(row int64) recordtable.Cell { return recordtable.Cell{Text: diffChunks(g.table(row))} }},
	})
}
