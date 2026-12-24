package recordtable

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// The keyboard half of the grid (ADR-0177): a frame around the table captures
// the keys while it has the focus, which a click on a cell gives it. It asks
// for CaptureKeys and not Focusable, as widgets/tree does and for the same
// reason: a focusable rect senses clicks above every cell.
//
// The keys move the host's selection, so they do nothing while there is none.
// Tab and Escape are left alone: a grid is one focus stop, not a trap.
var gridKeyMask = keycodes.MaskOf(
	keycodes.ArrowUp, keycodes.ArrowDown,
	keycodes.Home, keycodes.End,
	keycodes.PageUp, keycodes.PageDown,
)

// keysPageRows is a page before the table has reported how many rows it shows.
const keysPageRows = 10

// keyMove is the window line last frame's keys move the selection to, moved
// false when they leave it where it is.
func (in *Input) keyMove(lay *Layout, start, n, visible int64) (to int64, moved bool) {
	caps := c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(in.State.keyFrame))
	sel, ok := in.selection()
	if len(caps) == 0 || !ok || n <= 0 {
		return
	}
	from := int64(-1)
	if lay != nil {
		if pos := lay.PosOf(sel); pos >= start && pos < start+n {
			from = pos - start
		}
	} else if local, in := in.localOf(sel, start, n); in {
		from = local
	}
	if from < 0 {
		return
	}
	isLeaf := func(line int64) bool { return in.leafAt(lay, start+line) >= 0 }
	to = from
	for _, k := range caps {
		to = stepLine(to, n, max(visible-1, 0), k.Code, isLeaf)
	}
	return to, to != from
}

// stepLine is the line key moves to from line cur of n: the nearest line that
// is a record row in the key's direction, cur when there is none.
func stepLine(cur, n, page int64, key keycodes.Code, isLeaf func(line int64) bool) (line int64) {
	if page <= 1 {
		page = keysPageRows
	}
	dir := int64(1)
	switch key {
	case keycodes.ArrowDown:
		line = cur + 1
	case keycodes.ArrowUp:
		line, dir = cur-1, -1
	case keycodes.PageDown:
		line = min(cur+page, n-1)
	case keycodes.PageUp:
		line, dir = max(cur-page, 0), -1
	case keycodes.Home:
		line = 0
	case keycodes.End:
		line, dir = n-1, -1
	default:
		return cur
	}
	for at := line; at >= 0 && at < n; at += dir {
		if isLeaf(at) {
			return at
		}
	}
	// A page that ends in group lines falls back towards where it started.
	for at := line - dir; at != cur && at >= 0 && at < n; at -= dir {
		if isLeaf(at) {
			return at
		}
	}
	return cur
}

// leafAt is the record row a display position draws, -1 for a group line.
func (in *Input) leafAt(lay *Layout, pos int64) (row int64) {
	if lay != nil {
		return lay.Lines[pos].Row
	}
	return in.recordRow(pos)
}
