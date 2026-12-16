package play

import (
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// The Table pane's sort and cell chrome live in widgets/recordtable, which
// other apps' grids share; play keeps its own names for them.

// tableSortState is the Table pane's header-click sort.
type tableSortState = recordtable.SortState

// colDragMinWidth is the narrowest a resizable column may get at play's
// density (recordtable.DragMinWidth): handed both to egui_table and to the
// width resolver, so the drag floor and the stored floor agree.
func (inst *PlayApp) colDragMinWidth() float32 {
	return recordtable.DragMinWidth(inst.density)
}
