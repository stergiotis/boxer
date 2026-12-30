// Package recordtable draws an Arrow record as an egui_table grid: an
// immediate-mode widget (ADR-0267), [Render] (also exported as [RenderGrid]),
// and the two parts it is built from, which a host with a grid of its own uses
// directly.
//
//   - [SortState] is the header-click sort, held as a view permutation over
//     the record rather than a re-issued query.
//   - [Chrome] is the cell layer egui_table leaves to the caller: an inset on
//     both sides of every cell, headers that line up with their values, and
//     body cells whose whole rect selects the row.
//
// The grid came out of play's Table pane, whose per-DB-row and exploded
// per-attribute views both use [Render] (the latter grouped via [GroupState],
// ADR-0336); a host whose grid rows are not an Arrow record at all can build
// on [Chrome] directly. Widths persist through a [colwidth.Resolver]
// (ADR-0151) acquired from the frame context with [State.Widths] or
// [AcquireWidths].
//
// A [GroupState] groups the rows (ADR-0336): an ordered list of levels — a
// column's key, or a path's segments — and an expansion keyed by the
// group's key path. [GroupState.LayoutFor] turns the record and the sort
// permutation into a [Layout] of lines, group and leaf, with the aggregates
// the columns declare; leaves keep their record row and the permutation's
// order within their group. The grid draws a group line as a band — chevron,
// key and leaf count — with the aggregates under their columns, and reports
// its clicks for the host's [GroupState.Apply].
//
// Numbers stand at the right edge of their column, under a header that does
// too ([Column.Align] overrides the alignment of a column's header, aggregates,
// footer and cells; [Column.Proportional] switches prose columns from monospace
// to the proportional Body face), and a cell the column cuts shows its whole
// text on hover. Cells can also paint an inline magnitude bar ([Cell.Bar],
// [Cell.HasBar]) or a miniature series ([Cell.Sparkline]).
//
// A click gives the grid the keyboard: the arrow keys, Home, End, Page Up and
// Page Down move the selection over the leaves (Result.Clicked), ArrowLeft and
// ArrowRight fold and unfold groups while [Input.Groups] is active
// (Result.GroupToggled), Enter or a double-click activates the row
// (Result.Activated), and Command+C formats the selected row(s) as TSV into
// Result.CopyRequest (with row count in Result.Copied) for the host to write
// via clipboardbroker.Write ([FormatTSV]; [Input.NoCopy] opts out) (ADR-0440
// (proposed)).
// A right-click or a long touch on a cell arrives as Result.MenuRow and
// Result.MenuColumn.
//
// Multi-row selection (Command+Click toggle, Shift+Click and Shift+arrow range
// extension, Command+A select-all) is held in an optional [SelectionState]
// ([Input.Selection], applied via [SelectionState.Apply]); [Input.RowKey]
// ([RowKeyColumn]) keeps row widget ids and selections bound to domain keys
// across replaced records. [Input.ShowFooter] (or [Column.FooterCell]) pins a
// horizontally synced summary footer below the body, [Input.StickyColumns]
// pins leading data columns on flat grids, [Input.NoHeader] omits the header
// row, and [Column.NoResize] fixes a column's width.
//
// A host that can name everything its cells read passes it as
// Input.CellsKey, and the grid replays the previous frame's cells instead of
// rebuilding them while nothing moves and no cell is touched.
//
// A host keeps a [State] and a [SortState], and per frame:
//
//	res := recordtable.Render(recordtable.Input{
//		Ids: ids, ScopeKey: "jobs", Record: rec, Columns: cols,
//		Widths: st.Widths(ctx), Sort: &sort, Order: sort.Order(rec),
//		Selected: sel, HasSelection: sel >= 0, State: &st,
//	})
//	sort.Apply(res)
//	if res.Clicked >= 0 {
//		sel = res.Clicked
//	}
//
// The clicks and the widths are read back from the host, so they describe the
// previous frame: a click lands one frame after it was made.
package recordtable
