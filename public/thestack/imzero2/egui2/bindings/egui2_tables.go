package bindings

import (
	"bytes"
	"iter"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/functional"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
)

// --- iter.Seq-based deferred block scoping for EndETable ---

// Headers opens a deferred header capture scope as an iterator.
// Replaces the BeginHeaders/EndHeaders pair.
//
//	for range et.Headers(0, 0) {
//	    c.Label("Name").Send()
//	}
func (inst EndETableFluid) Headers(key0 uint32, key1 uint32) iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.BeginHeaders(key0, key1)
		defer func() { inst.EndHeaders() }()
		yield(functional.NilIteratorValue)
	}
}

// VisibleRange returns the previous frame's visible (row, col) ranges
// reported by egui_table::prepare. Callers use it to skip emitting cells
// and headers that egui_table would immediately cull. The second return
// is false on the first frame a table is shown (no data yet) — callers
// should fall back to emitting the full range in that case.
//
// The effective visible column set is
//
//	[0..numStickyCols) ∪ [colBegin..colEnd)
//
// Sticky columns are always visible regardless of the scrolled window.
// Use ColVisible to test a single column index.
//
// One-frame lag is inherent: prepare() runs during the PREVIOUS frame's
// Rust render, and the drain happens at end-of-frame Sync. When the
// layout or visible range changes abruptly (scroll jumps, resize), the
// first frame after still emits with the stale window; egui_table fills
// the gaps from its block-map cache on the next frame.
//
// Works for both dense and sparse cell-emission patterns: the caller
// decides how to interpret the ranges — typically by guarding each
// `for range et.Cells(row, col)` with ColVisible.
func (inst EndETableFluid) VisibleRange() (rowBegin, rowEnd uint64, colBegin, colEnd, numStickyCols uint32, ok bool) {
	v, ok := CurrentApplicationState.StateManager.GetEtPrefetch(
		widgethandle.Make(inst.id))
	if !ok {
		return 0, 0, 0, 0, 0, false
	}
	return v.RowBegin, v.RowEnd, v.ColBegin, v.ColEnd, v.NumStickyCols, true
}

// ColumnWidths returns the widths egui_table settled on for this table
// last frame, for tables that opted in by calling ApplyWidths (ADR-0151
// §SD4). ok is false until the first frame after such a table has shown —
// the same one-frame lag and first-frame semantics VisibleRange has.
//
// The widths reflect egui_table's reconciliation, not only the user's
// drag: its store-back pass grows a column to fit the widest visible cell
// (table.rs:860). A caller feeding these into a width resolver therefore
// captures grow-to-fit the same way it captures a drag, which matches the
// "fit it, keep it" stance for double-click autofit but does mean widths
// ratchet upward as wider content scrolls into view.
//
// The slice is owned by the state manager and reused across frames; copy
// it if it must outlive this frame.
func (inst EndETableFluid) ColumnWidths() (widths []float32, ok bool) {
	v, ok := CurrentApplicationState.StateManager.GetEtColWidths(
		widgethandle.Make(inst.id))
	if !ok {
		return nil, false
	}
	return v.Widths, true
}

// ColVisible reports whether a given column index will actually be drawn
// this frame, given the prefetched window and sticky count from the
// previous frame. On the first frame after a table is shown (no prefetch
// yet) it returns true for every column so the fallback path still emits
// a full set — ok=false in that case.
func (inst EndETableFluid) ColVisible(col uint32) (visible, ok bool) {
	v, ok := CurrentApplicationState.StateManager.GetEtPrefetch(
		widgethandle.Make(inst.id))
	if !ok {
		return true, false
	}
	if col < v.NumStickyCols {
		return true, true
	}
	return col >= v.ColBegin && col < v.ColEnd, true
}

// Cells opens a deferred cell capture scope as an iterator.
// Replaces the BeginCells/EndCells pair.
//
//	for range et.Cells(row, col) {
//	    c.Label(value).Send()
//	}
func (inst EndETableFluid) Cells(key0 uint64, key1 uint32) iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.BeginCells(key0, key1)
		defer func() { inst.EndCells() }()
		yield(functional.NilIteratorValue)
	}
}

// CellsBytes returns this frame's cells map as Send would splice it: a
// self-contained copy a later frame may hand to SendWithRawCells when nothing
// that produced the cells has changed. Call it before Send, which releases
// the scope.
func (inst EndETableFluid) CellsBytes() []byte {
	var b bytes.Buffer
	if err := inst.deferredCells.WriteToFixedKey(&b); err != nil {
		log.Panic().Err(err).Msg("unable to copy the cells deferred-block map")
	}
	return b.Bytes()
}

// SendWithRawCells is Send with the cells map taken from raw — a CellsBytes
// result of an earlier frame — instead of this frame's captures; the headers,
// rows and footers maps are this frame's. The host cannot tell the difference, so
// the caller must have checked that every input to those cells is unchanged,
// and that no cell carries a response it would act on: a cell widget the
// host reports as clicked or hovered needs the live path, which reads the
// response, not this one, which does not.
func (inst EndETableFluid) SendWithRawCells(raw []byte) {
	r := inst.r
	r.WriteOpCode(uint32(EndETableMethodIdBuild))
	r.SpliceRaw(raw)
	r.SpliceDeferredBlockMap(inst.deferredHeaders)
	r.SpliceDeferredBlockMap(inst.deferredRows)
	r.SpliceDeferredBlockMap(inst.deferredFooters)
	inst.deferredCells.ReleaseWithHint()
	inst.deferredHeaders.ReleaseWithHint()
	inst.deferredRows.ReleaseWithHint()
	inst.deferredFooters.ReleaseWithHint()
	r.SendIntermediate()
}

// Rows opens a deferred row capture scope as an iterator (ADR-0176 SD5).
// Replaces the BeginRows/EndRows pair.
//
//	for range et.Rows(row) {
//	    c.Frame(ids.PrepareSeq(base + row)).Fill(bg).SenseClick().Send()
//	}
//
// The body is replayed into a Ui spanning the WHOLE row across every column,
// before that row's cells run. That makes it the seam for a full-row
// background, hover or click sense — a row painted here reads as continuous
// across egui_table's inter-column gutters, which per-cell painting cannot do.
//
// Because the row body runs first, its widgets sit BEHIND the cells in
// hit-test order. A click-sensing frame here is therefore won by any
// interactive widget in a cell above it (a button, a SelectableLabel) and wins
// everywhere else in the row — which is usually what a selectable row wants,
// but means a row sense cannot override a cell control.
//
// Emit row blocks under the same [EndETableFluid.VisibleRange] gate as cells:
// a row block for a culled row is built and marshalled for nothing. The body
// is replayed at most once per row per frame even though egui_table calls its
// row hook once per region — see the row_ui guard in
// egui2_definition_d_table2.go for why that matters and what it prevents.
func (inst EndETableFluid) Rows(key0 uint64) iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.BeginRows(key0)
		defer func() { inst.EndRows() }()
		yield(functional.NilIteratorValue)
	}
}

// Footers opens a deferred footer cell capture scope as an iterator
// (ADR-0440 (proposed) §SD4), keyed by column index. Replaces the
// BeginFooters/EndFooters pair.
//
//	for range et.Footers(col) {
//	    c.Label(total).Send()
//	}
func (inst EndETableFluid) Footers(key0 uint32) iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.BeginFooters(key0)
		defer func() { inst.EndFooters() }()
		yield(functional.NilIteratorValue)
	}
}

// --- iter.Seq-based scoping for NewTable (egui_extras::TableBuilder) ---

// NewTableBody is the body-scope handle yielded by NewTableFluid.Body().
// Tracks the auto-incrementing header / row indices used as deferred
// block map keys. Header() and Row() each capture the current index,
// then push their cells via the inner iterator.
type NewTableBody struct {
	fluid     NewTableFluid
	headerIdx uint32
	rowIdx    uint64
}

// NewTableHeaderRow is yielded by NewTableBody.Header(). Inside the loop
// body, repeated calls to Col() emit one cell each, auto-incrementing
// colIdx for keying into the headers deferred block map.
//
// egui_extras 0.34 only supports a single header row, so multiple calls
// to Header() within one Body() are silently treated as one row by the
// Rust apply (only entries keyed (0, col) are read). The Go helper does
// not enforce this — callers are expected to call Header() at most once.
type NewTableHeaderRow struct {
	body      *NewTableBody
	headerIdx uint32
	colIdx    uint32
}

// NewTableDataRow is yielded by NewTableBody.Row(). One Row() call =
// one row in the body, with a height pushed onto new_table_row_heights.
type NewTableDataRow struct {
	body   *NewTableBody
	rowIdx uint64
	colIdx uint32
}

// Body opens the table-scope iterator. The yielded NewTableBody hands out
// Header() and Row() iterators; Send() is dispatched when the loop exits
// (one frame's table = one Send call). Columns must be pushed via
// NewTableColumn().*.Send() BEFORE entering this loop — the columns are
// drained in registration order at apply time.
//
//	c.NewTableColumn().Initial(200).Resizable(true).Send()
//	c.NewTableColumn().Remainder().AtLeast(240).Send()
//
//	for tbl := range c.NewTable(id).Striped(true).HeaderHeight(28).Body() {
//	    for hdr := range tbl.Header() {
//	        for range hdr.Col() { /* cell 0 */ }
//	        for range hdr.Col() { /* cell 1 */ }
//	    }
//	    for range rows {
//	        for r := range tbl.Row(rowHeight(...)) {
//	            for range r.Col() { /* cell 0 */ }
//	            for range r.Col() { /* cell 1 */ }
//	        }
//	    }
//	}
func (inst NewTableFluid) Body() iter.Seq[*NewTableBody] {
	return func(yield func(*NewTableBody) bool) {
		b := &NewTableBody{fluid: inst}
		defer inst.Send()
		yield(b)
	}
}

// Header opens a header-row scope. egui_extras renders the row at the
// height set via NewTableFluid.HeaderHeight(...) on the parent fluid;
// if HeaderHeight is 0 (default), the Rust apply skips header rendering
// entirely and any cells captured here are dropped at replay.
func (inst *NewTableBody) Header() iter.Seq[*NewTableHeaderRow] {
	return func(yield func(*NewTableHeaderRow) bool) {
		hdr := &NewTableHeaderRow{body: inst, headerIdx: inst.headerIdx}
		inst.headerIdx++
		yield(hdr)
	}
}

// Row opens a data-row scope. The supplied height is pushed onto the
// new_table_row_heights register; row heights drive
// egui_extras::TableBody::heterogeneous_rows on the apply side, so
// per-row variable height is native (no manual fix-up).
func (inst *NewTableBody) Row(height float32) iter.Seq[*NewTableDataRow] {
	return func(yield func(*NewTableDataRow) bool) {
		NewTableRowHeight(height).Send()
		r := &NewTableDataRow{body: inst, rowIdx: inst.rowIdx}
		inst.rowIdx++
		yield(r)
	}
}

// Col opens a header-cell deferred block. Body opcodes between yield
// and return are captured into the headers deferred block map keyed by
// (headerIdx, colIdx), then replayed inside egui_extras' header.col(|ui|...)
// callback at apply time.
func (inst *NewTableHeaderRow) Col() iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.body.fluid.BeginHeaders(inst.headerIdx, inst.colIdx)
		defer func() {
			inst.body.fluid.EndHeaders()
			inst.colIdx++
		}()
		yield(functional.NilIteratorValue)
	}
}

// Col opens a row-cell deferred block. Body opcodes between yield and
// return are captured into the rows deferred block map keyed by
// (rowIdx, colIdx), then replayed inside egui_extras' row.col(|ui|...)
// callback at apply time.
func (inst *NewTableDataRow) Col() iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.body.fluid.BeginRows(inst.rowIdx, inst.colIdx)
		defer func() {
			inst.body.fluid.EndRows()
			inst.colIdx++
		}()
		yield(functional.NilIteratorValue)
	}
}
