package recordtable

import (
	"slices"
	"strconv"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// SelectionState holds caller-owned single- or multi-row selection state for a
// grid (ADR-0440 (proposed) §SD5). The zero value selects nothing and is ready
// to pass to [Input.Selection].
//
// Pass each frame's [Result] to [SelectionState.Apply] alongside
// [SortState.Apply] and [GroupState.Apply]. When [Input.RowKey] is also set,
// selected rows and the range anchor rebind by domain key whenever
// [Input.Record] is replaced.
type SelectionState struct {
	// Multi enables multi-row gestures: Command+Click toggles one row,
	// Shift+Click and Shift+navigation keys extend a contiguous display-order
	// leaf range from the anchor, and Command+A selects every leaf in the
	// active view. When false, at most one row is selected at a time.
	Multi bool

	rows       []int64
	set        map[int64]struct{}
	primary    int64
	hasPrimary bool
	anchor     int64
	hasAnchor  bool
	gen        uint64

	boundRec   arrow.RecordBatch
	keys       []string
	primaryKey string
	hasPrimKey bool
	anchorKey  string
	hasAnchKey bool
}

// Count returns the number of selected rows.
func (inst *SelectionState) Count() int {
	if inst == nil {
		return 0
	}
	return len(inst.rows)
}

// Gen returns a monotonic generation counter incremented on every selection
// change; [Render] folds it into the [Input.CellsKey] replay key.
func (inst *SelectionState) Gen() uint64 {
	if inst == nil {
		return 0
	}
	return inst.gen
}

// Primary returns the active cursor row (the most recently clicked or
// navigated row), or (-1, false) when nothing is selected.
func (inst *SelectionState) Primary() (row int64, ok bool) {
	if inst == nil || !inst.hasPrimary || inst.primary < 0 {
		return -1, false
	}
	return inst.primary, true
}

// Anchor returns the range-extension anchor row, or (-1, false) when unset.
func (inst *SelectionState) Anchor() (row int64, ok bool) {
	if inst == nil || !inst.hasAnchor || inst.anchor < 0 {
		return -1, false
	}
	return inst.anchor, true
}

// Has reports whether record row is selected.
func (inst *SelectionState) Has(row int64) bool {
	if inst == nil || row < 0 || len(inst.rows) == 0 {
		return false
	}
	if len(inst.rows) == 1 {
		return inst.rows[0] == row
	}
	if inst.set != nil {
		_, ok := inst.set[row]
		return ok
	}
	_, ok := slices.BinarySearch(inst.rows, row)
	return ok
}

// Rows returns a copy of the selected record rows in ascending row-index
// order, or nil when nothing is selected.
func (inst *SelectionState) Rows() (out []int64) {
	if inst == nil || len(inst.rows) == 0 {
		return nil
	}
	return slices.Clone(inst.rows)
}

// Clear deselects all rows and clears the range anchor.
func (inst *SelectionState) Clear() {
	if inst == nil {
		return
	}
	changed := len(inst.rows) > 0 || inst.hasPrimary || inst.hasAnchor
	inst.rows = inst.rows[:0]
	if inst.set != nil {
		clear(inst.set)
	}
	inst.primary, inst.hasPrimary = -1, false
	inst.anchor, inst.hasAnchor = -1, false
	inst.clearKeySnapshot()
	if changed {
		inst.gen++
	}
}

// SelectOnly selects row alone and sets both the primary cursor and the range
// anchor to row. A negative row clears the selection.
func (inst *SelectionState) SelectOnly(row int64) {
	if inst == nil {
		return
	}
	if row < 0 {
		inst.Clear()
		return
	}
	if len(inst.rows) == 1 && inst.rows[0] == row &&
		inst.hasPrimary && inst.primary == row &&
		inst.hasAnchor && inst.anchor == row {
		return
	}
	inst.rows = append(inst.rows[:0], row)
	if inst.set != nil {
		clear(inst.set)
	}
	inst.primary, inst.hasPrimary = row, true
	inst.anchor, inst.hasAnchor = row, true
	inst.clearKeySnapshot()
	inst.gen++
}

// Toggle flips the selection state of row. When Multi is false, toggling an
// unselected row selects it alone and toggling the selected row clears the
// selection.
func (inst *SelectionState) Toggle(row int64) {
	if inst == nil || row < 0 {
		return
	}
	if !inst.Multi {
		if inst.Has(row) {
			inst.Clear()
		} else {
			inst.SelectOnly(row)
		}
		return
	}
	if pos, found := slices.BinarySearch(inst.rows, row); found {
		inst.rows = slices.Delete(inst.rows, pos, pos+1)
		if inst.set != nil {
			delete(inst.set, row)
		}
		if len(inst.rows) == 0 {
			inst.primary, inst.hasPrimary = -1, false
		} else if inst.primary == row {
			inst.primary, inst.hasPrimary = inst.rows[len(inst.rows)-1], true
		}
	} else {
		inst.rows = slices.Insert(inst.rows, pos, row)
		inst.syncSet()
		inst.primary, inst.hasPrimary = row, true
	}
	inst.anchor, inst.hasAnchor = row, true
	inst.clearKeySnapshot()
	inst.gen++
}

// ExtendTo selects the contiguous slice of displayOrder between the current
// anchor and target, moving Primary to target while keeping Anchor fixed so
// subsequent Shift gestures re-extend from the same anchor. Falls back to
// [SelectionState.SelectOnly] when Multi is false or either endpoint is absent
// from displayOrder.
func (inst *SelectionState) ExtendTo(displayOrder []int64, target int64) {
	if inst == nil || target < 0 {
		return
	}
	if !inst.Multi || !inst.hasAnchor || inst.anchor < 0 {
		inst.SelectOnly(target)
		return
	}
	aIdx, tIdx := -1, -1
	for i, r := range displayOrder {
		if r == inst.anchor && aIdx < 0 {
			aIdx = i
		}
		if r == target && tIdx < 0 {
			tIdx = i
		}
		if aIdx >= 0 && tIdx >= 0 {
			break
		}
	}
	if aIdx < 0 || tIdx < 0 {
		inst.SelectOnly(target)
		return
	}
	lo, hi := min(aIdx, tIdx), max(aIdx, tIdx)
	inst.setRangeSlice(displayOrder[lo:hi+1], target)
}

// SelectAll selects every non-negative row in rows (or rows[0] when Multi is
// false).
func (inst *SelectionState) SelectAll(rows []int64) {
	if inst == nil {
		return
	}
	valid := make([]int64, 0, len(rows))
	for _, r := range rows {
		if r >= 0 {
			valid = append(valid, r)
		}
	}
	if len(valid) == 0 {
		inst.Clear()
		return
	}
	if !inst.Multi {
		inst.SelectOnly(valid[0])
		return
	}
	first := valid[0]
	slices.Sort(valid)
	valid = slices.Compact(valid)
	nextPrim := inst.primary
	if !inst.hasPrimary || !containsSorted(valid, nextPrim) {
		nextPrim = first
	}
	nextAnch := inst.anchor
	if !inst.hasAnchor || !containsSorted(valid, nextAnch) {
		nextAnch = first
	}
	if slices.Equal(inst.rows, valid) &&
		inst.hasPrimary && inst.primary == nextPrim &&
		inst.hasAnchor && inst.anchor == nextAnch {
		return
	}
	inst.rows = valid
	inst.syncSet()
	inst.primary, inst.hasPrimary = nextPrim, true
	inst.anchor, inst.hasAnchor = nextAnch, true
	inst.clearKeySnapshot()
	inst.gen++
}

// Apply updates the selection from one [Render] frame's gestures: plain click
// or unmodified navigation, Command+Click toggle, Shift+Click or Shift+arrow
// contiguous range extension, and Command+A select-all.
func (inst *SelectionState) Apply(res Result) {
	if inst == nil {
		return
	}
	switch {
	case res.selAll:
		inst.SelectAll(res.selLeaves)
		inst.snapshotKeys(res.selRec, res.selRowKey)
	case res.selExtend && res.Clicked >= 0:
		if inst.Multi && len(res.selRange) > 0 {
			inst.setRangeSlice(res.selRange, res.Clicked)
		} else {
			inst.SelectOnly(res.Clicked)
		}
		inst.snapshotKeys(res.selRec, res.selRowKey)
	case res.selToggle && res.Clicked >= 0:
		inst.Toggle(res.Clicked)
		inst.snapshotKeys(res.selRec, res.selRowKey)
	case res.Clicked >= 0:
		inst.SelectOnly(res.Clicked)
		inst.snapshotKeys(res.selRec, res.selRowKey)
	}
}

func (inst *SelectionState) setRangeSlice(span []int64, target int64) {
	next := make([]int64, 0, len(span))
	for _, r := range span {
		if r >= 0 {
			next = append(next, r)
		}
	}
	if len(next) == 0 {
		inst.SelectOnly(target)
		return
	}
	slices.Sort(next)
	next = slices.Compact(next)
	if slices.Equal(inst.rows, next) && inst.hasPrimary && inst.primary == target {
		return
	}
	inst.rows = next
	inst.syncSet()
	inst.primary, inst.hasPrimary = target, true
	inst.clearKeySnapshot()
	inst.gen++
}

func (inst *SelectionState) syncSet() {
	if len(inst.rows) <= 1 {
		if inst.set != nil {
			clear(inst.set)
		}
		return
	}
	if inst.set == nil {
		inst.set = make(map[int64]struct{}, max(len(inst.rows), 8))
	} else {
		clear(inst.set)
	}
	for _, r := range inst.rows {
		inst.set[r] = struct{}{}
	}
}

func (inst *SelectionState) clearKeySnapshot() {
	inst.boundRec = nil
	inst.keys = inst.keys[:0]
	inst.primaryKey, inst.hasPrimKey = "", false
	inst.anchorKey, inst.hasAnchKey = "", false
}

func (inst *SelectionState) snapshotKeys(rec arrow.RecordBatch, rowKey func(row int64) string) {
	if rec == nil || rowKey == nil {
		return
	}
	numRows := rec.NumRows()
	inst.keys = inst.keys[:0]
	for _, r := range inst.rows {
		if r >= 0 && r < numRows {
			inst.keys = append(inst.keys, rowKey(r))
		}
	}
	if inst.hasPrimary && inst.primary >= 0 && inst.primary < numRows {
		inst.primaryKey, inst.hasPrimKey = rowKey(inst.primary), true
	} else {
		inst.primaryKey, inst.hasPrimKey = "", false
	}
	if inst.hasAnchor && inst.anchor >= 0 && inst.anchor < numRows {
		inst.anchorKey, inst.hasAnchKey = rowKey(inst.anchor), true
	} else {
		inst.anchorKey, inst.hasAnchKey = "", false
	}
	inst.boundRec = rec
}

// bind reconciles SelectionState with rec and rowKey at the start of Render.
func (inst *SelectionState) bind(rec arrow.RecordBatch, rowKey func(row int64) string) {
	if inst == nil || rec == nil {
		return
	}
	if !inst.Multi && len(inst.rows) > 1 {
		keep := inst.rows[0]
		if inst.hasPrimary && containsSorted(inst.rows, inst.primary) {
			keep = inst.primary
		}
		inst.SelectOnly(keep)
	}
	numRows := rec.NumRows()
	if rowKey == nil {
		inst.keys = inst.keys[:0]
		inst.primaryKey, inst.hasPrimKey = "", false
		inst.anchorKey, inst.hasAnchKey = "", false
		if inst.boundRec != rec {
			inst.pruneOutOfRange(numRows)
			inst.boundRec = rec
		}
		return
	}
	if inst.boundRec == rec {
		return
	}
	if inst.boundRec == nil && len(inst.keys) == 0 && !inst.hasPrimKey && !inst.hasAnchKey {
		inst.pruneOutOfRange(numRows)
		inst.snapshotKeys(rec, rowKey)
		return
	}
	keyToRow := make(map[string]int64, int(min(numRows, 4096)))
	for r := range numRows {
		k := rowKey(r)
		if _, exists := keyToRow[k]; !exists {
			keyToRow[k] = r
		}
	}
	next := make([]int64, 0, len(inst.keys))
	for _, k := range inst.keys {
		if r, ok := keyToRow[k]; ok {
			next = append(next, r)
		}
	}
	slices.Sort(next)
	next = slices.Compact(next)
	if !inst.Multi && len(next) > 1 {
		next = next[:1]
	}

	nextPrim, hasPrim := int64(-1), false
	if inst.hasPrimKey {
		if r, ok := keyToRow[inst.primaryKey]; ok && containsSorted(next, r) {
			nextPrim, hasPrim = r, true
		}
	}
	if !hasPrim && len(next) > 0 {
		nextPrim, hasPrim = next[0], true
	}

	nextAnch, hasAnch := int64(-1), false
	if inst.hasAnchKey {
		if r, ok := keyToRow[inst.anchorKey]; ok {
			nextAnch, hasAnch = r, true
		}
	}
	if !hasAnch && hasPrim {
		nextAnch, hasAnch = nextPrim, true
	}

	if !slices.Equal(inst.rows, next) ||
		inst.hasPrimary != hasPrim || (hasPrim && inst.primary != nextPrim) ||
		inst.hasAnchor != hasAnch || (hasAnch && inst.anchor != nextAnch) {
		inst.rows = next
		inst.syncSet()
		inst.primary, inst.hasPrimary = nextPrim, hasPrim
		inst.anchor, inst.hasAnchor = nextAnch, hasAnch
		inst.gen++
	}
	inst.snapshotKeys(rec, rowKey)
}

func (inst *SelectionState) pruneOutOfRange(numRows int64) {
	kept := inst.rows[:0]
	changed := false
	for _, r := range inst.rows {
		if r >= 0 && r < numRows {
			kept = append(kept, r)
		} else {
			changed = true
		}
	}
	inst.rows = kept
	if changed {
		inst.syncSet()
	}
	if inst.hasPrimary && (inst.primary < 0 || inst.primary >= numRows) {
		if len(inst.rows) > 0 {
			inst.primary = inst.rows[0]
		} else {
			inst.primary, inst.hasPrimary = -1, false
		}
		changed = true
	}
	if inst.hasAnchor && (inst.anchor < 0 || inst.anchor >= numRows) {
		if inst.hasPrimary {
			inst.anchor, inst.hasAnchor = inst.primary, true
		} else {
			inst.anchor, inst.hasAnchor = -1, false
		}
		changed = true
	}
	if changed {
		inst.gen++
	}
}

func containsSorted(sorted []int64, target int64) bool {
	_, ok := slices.BinarySearch(sorted, target)
	return ok
}

// RowKeyColumn returns an [Input.RowKey] closure that formats values from
// column col of rec (unwrapping dictionary layers), or nil when rec is nil or
// col is out of range. Null entries receive a row-qualified sentinel so two
// null cells never collide on one widget ID.
func RowKeyColumn(rec arrow.RecordBatch, col int) func(row int64) string {
	if rec == nil || col < 0 || col >= int(rec.NumCols()) {
		return nil
	}
	arr := rec.Column(col)
	return func(row int64) string {
		uArr, idx, isNull := derefCell(arr, int(row))
		if isNull {
			return "\x00null:" + strconv.FormatInt(row, 10)
		}
		return uArr.ValueStr(idx)
	}
}

// CellHandleForKey returns the handle of a body cell button when [Input.RowKey]
// is active, mirroring [CellHandle] with the domain key in place of the row
// ordinal.
func CellHandleForKey(ids *c.WidgetIdStack, scopeKey, rowKey string, position int) (h widgethandle.WidgetHandle) {
	if scopeKey == "" {
		scopeKey = defaultScopeKey
	}
	pos := uint64(position)
	for range c.IdScope(ids.PrepareStr(scopeKey)) {
		for range c.IdScope(ids.PrepareStr(keysScope)) {
			for range c.IdScope(ids.PrepareStr(rowKey)) {
				for range c.IdScope(ids.PrepareSeq(pos ^ CellFrameSalt)) {
					h = widgethandle.Make(ids.PrepareSeq(pos).Derive())
				}
			}
		}
	}
	return
}
