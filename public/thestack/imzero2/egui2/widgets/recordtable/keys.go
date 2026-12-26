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
// The keys move the host's selection, entering at the top or bottom visible
// leaf when nothing on the page is selected and stepping from a folded
// ancestor band when the selected row is collapsed away.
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
	if len(caps) == 0 || n <= 0 {
		return
	}
	from := int64(-1)
	if sel, ok := in.selection(); ok {
		if lay != nil {
			if pos := lay.PosOf(sel); pos >= start && pos < start+n {
				from = pos - start
			} else if anc := lay.foldedLineOf(sel); anc >= start && anc < start+n {
				from = anc - start
			}
		} else if local, inWin := in.localOf(sel, start, n); inWin {
			from = local
		}
	}
	isLeaf := func(line int64) bool { return line >= 0 && line < n && in.leafAt(lay, start+line) >= 0 }
	page := max(visible-1, 0)
	to = from
	for _, k := range caps {
		if to < 0 {
			to = edgeLeaf(n, k.Code, isLeaf)
			continue
		}
		to = stepLine(to, n, page, k.Code, isLeaf)
	}
	return to, to >= 0 && to != from && isLeaf(to)
}

func edgeLeaf(n int64, key keycodes.Code, isLeaf func(line int64) bool) int64 {
	var start, dir int64
	switch key {
	case keycodes.ArrowDown, keycodes.PageDown, keycodes.Home:
		start, dir = 0, 1
	case keycodes.ArrowUp, keycodes.PageUp, keycodes.End:
		start, dir = n-1, -1
	default:
		return -1
	}
	for at := start; at >= 0 && at < n; at += dir {
		if isLeaf(at) {
			return at
		}
	}
	return -1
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
