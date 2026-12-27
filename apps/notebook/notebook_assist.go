package notebook

import (
	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// The open query and the open chart are written with the help play's editor
// gives (play.SqlAssist). What the notebook adds is its own queries: a query
// reads the ones above it by name, and a chart reads nothing else.

// assistTables are the queries the open cell may read, with the columns their
// results have. A chart reads any query, a query the ones before it.
func (inst *cellStack) assistTables() (tables []play.SqlTable, opts play.SqlAssistOptions) {
	opts.HostTablesOnly = inst.openKind() == mdnotebook.CellKindPresentation
	if inst.nb == nil {
		return
	}
	upTo := len(inst.nb.Cells)
	if !opts.HostTablesOnly {
		at := inst.open
		if inst.adding != nil {
			at = inst.adding.next
		}
		if i := inst.indexOf(at); i >= 0 {
			upTo = i
		}
	}
	for i := range upTo {
		cell := &inst.nb.Cells[i]
		if cell.Kind != mdnotebook.CellKindRecord {
			continue
		}
		t := play.SqlTable{Name: cell.Name, Doc: "a query of this notebook"}
		if h, held := inst.held[cell.Name]; held && h.record != nil {
			t.Columns = play.SqlColumnsOf(h.record.Schema())
		} else {
			t.Doc += ", not run yet"
		}
		tables = append(tables, t)
	}
	return
}

// openKind is the kind of the cell whose statement is being written.
func (inst *cellStack) openKind() mdnotebook.CellKindE {
	if inst.adding != nil {
		return inst.adding.kind
	}
	if i := inst.indexOf(inst.open); i >= 0 {
		return inst.nb.Cells[i].Kind
	}
	return mdnotebook.CellKindRecord
}

// readTables gives the editor's help the queries it may name, when the open
// cell or a result is another than last frame's.
func (inst *cellStack) readTables() {
	key := assistKey{opening: inst.openings, states: inst.statesGen}
	if key == inst.assistFor {
		return
	}
	inst.assistFor = key
	inst.assistGen++
	tables, opts := inst.assistTables()
	inst.assist.SetTables(inst.assistGen, tables, opts)
}

// assistKey says what the tables were read for.
type assistKey struct {
	opening, states uint64
}
