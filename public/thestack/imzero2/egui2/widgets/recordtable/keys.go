package recordtable

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// The keyboard half of the grid (ADR-0177, ADR-0440 (proposed)): a frame
// around the table captures the navigation and activation keys (plus
// ArrowLeft/ArrowRight while grouped) and Command chords while focused, which
// a click on a cell gives it. It asks for CaptureKeys and not Focusable, as
// widgets/tree does: a focusable rect senses clicks above every cell.
// Tab and Escape are left alone so the grid remains one focus stop.
var (
	flatKeyMask = keycodes.MaskOf(
		keycodes.ArrowUp, keycodes.ArrowDown,
		keycodes.Home, keycodes.End,
		keycodes.PageUp, keycodes.PageDown,
		keycodes.Enter,
	)
	groupedKeyMask = flatKeyMask | keycodes.MaskOf(
		keycodes.ArrowLeft, keycodes.ArrowRight,
	)
)

// keysPageRows is a page before the table has reported how many rows it shows.
const keysPageRows = 10

func (in *Input) keyChordMask() (m keycodes.Mask) {
	if !in.NoCopy {
		m |= keycodes.MaskOf(keycodes.KeyC)
	}
	if in.Selection != nil && in.Selection.Multi {
		m |= keycodes.MaskOf(keycodes.KeyA)
	}
	return m
}

// handleKeys processes last frame's captured keys and Command chords, updating
// res (Clicked, Activated, Copied, GroupToggled, and multi-selection range /
// select-all metadata) and returning the window line to scroll to when
// vertical navigation moved the cursor.
func (in *Input) handleKeys(res *Result, lay *Layout, start, n, visible int64) (to int64, moved bool) {
	caps := c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(in.State.keyFrame))
	if len(caps) == 0 {
		return -1, false
	}
	sel, hasSel := in.primarySelection()
	from := int64(-1)
	activeRow := int64(-1)
	if hasSel && n > 0 {
		if lay != nil {
			if pos := lay.PosOf(sel); pos >= start && pos < start+n {
				from = pos - start
				activeRow = sel
			} else if anc := lay.foldedLineOf(sel); anc >= start && anc < start+n {
				from = anc - start
			}
		} else if local, inWin := in.localOf(sel, start, n); inWin {
			from = local
			activeRow = sel
		}
	}
	isLeaf := func(line int64) bool { return line >= 0 && line < n && in.leafAt(lay, start+line) >= 0 }
	page := max(visible-1, 0)
	to = from
	lastShift := false

	for _, k := range caps {
		if k.Command() {
			switch k.Code {
			case keycodes.KeyC:
				if !in.NoCopy {
					rows := in.selectedRowsInDisplayOrder(lay)
					if len(rows) > 0 {
						if tsv := FormatTSV(*in, rows); tsv != "" || len(in.Columns) > 0 {
							res.CopyRequest = tsv
							res.Copied = len(rows)
						}
					}
				}
			case keycodes.KeyA:
				if in.Selection != nil && in.Selection.Multi && n > 0 {
					leaves := in.activeViewLeaves(lay)
					if len(leaves) > 0 {
						res.selAll = true
						res.selLeaves = leaves
					}
				}
			}
			continue
		}
		if k.Alt() {
			continue
		}
		switch k.Code {
		case keycodes.Enter:
			if activeRow >= 0 {
				res.Activated = activeRow
			}
		case keycodes.ArrowLeft:
			if lay != nil {
				if g := in.groupToFold(lay, activeRow, sel, hasSel); g > 0 {
					res.GroupToggled = g
				}
			}
		case keycodes.ArrowRight:
			if lay != nil {
				if g := in.groupToUnfold(lay, activeRow, sel, hasSel); g > 0 {
					res.GroupToggled = g
				}
			}
		case keycodes.ArrowUp, keycodes.ArrowDown, keycodes.Home, keycodes.End, keycodes.PageUp, keycodes.PageDown:
			if n <= 0 {
				continue
			}
			prev := to
			if to < 0 {
				to = edgeLeaf(n, k.Code, isLeaf)
			} else {
				to = stepLine(to, n, page, k.Code, isLeaf)
			}
			if to >= 0 && to != prev && isLeaf(to) {
				moved = true
				lastShift = k.Shift()
				activeRow = in.leafAt(lay, start+to)
			}
		}
	}

	if moved && to >= 0 && isLeaf(to) {
		target := in.leafAt(lay, start+to)
		res.Clicked = target
		if lastShift && in.Selection != nil && in.Selection.Multi {
			res.selExtend = true
			res.selRange = in.rangeLeaves(lay, target)
		}
		return to, true
	}
	return -1, false
}

func (in *Input) selectedKeyRowGroup(lay *Layout) int32 {
	if !in.HasSelectedKeyRow || lay == nil {
		return -1
	}
	levels := in.Groups.Levels()
	for idx := int32(1); int(idx) < len(lay.Groups); idx++ {
		g := &lay.Groups[idx]
		if g.Level >= 0 && int(g.Level) < len(levels) && levels[g.Level].KeyIsRow {
			if kr, ok := g.KeyRow(); ok && kr == in.SelectedKeyRow {
				return idx
			}
		}
	}
	return -1
}

func (in *Input) groupToFold(lay *Layout, activeRow, sel int64, hasSel bool) int32 {
	if activeRow >= 0 && activeRow < int64(len(lay.rowNode)) {
		if g := lay.rowNode[activeRow]; g > 0 {
			return g
		}
	}
	if hasSel {
		if anc := lay.drawnClosedAncestorOf(sel); anc > 0 {
			if p := lay.Groups[anc].Parent; p > 0 {
				return p
			}
			return -1
		}
	}
	if kg := in.selectedKeyRowGroup(lay); kg > 0 {
		g := &lay.Groups[kg]
		if g.Line >= 0 && g.Open {
			return kg
		}
		if g.Line >= 0 && g.Parent > 0 {
			return g.Parent
		}
		for anc := g.Parent; anc > 0 && int(anc) < len(lay.Groups); anc = lay.Groups[anc].Parent {
			if lay.Groups[anc].Line >= 0 && lay.Groups[anc].Parent > 0 {
				return lay.Groups[anc].Parent
			}
		}
	}
	return -1
}

func (in *Input) groupToUnfold(lay *Layout, activeRow, sel int64, hasSel bool) int32 {
	if activeRow >= 0 {
		return -1
	}
	if hasSel {
		if anc := lay.drawnClosedAncestorOf(sel); anc > 0 {
			return anc
		}
	}
	if kg := in.selectedKeyRowGroup(lay); kg > 0 {
		g := &lay.Groups[kg]
		if g.Line >= 0 && !g.Open {
			return kg
		}
		for anc := g.Parent; anc > 0 && int(anc) < len(lay.Groups); anc = lay.Groups[anc].Parent {
			if lay.Groups[anc].Line >= 0 && !lay.Groups[anc].Open {
				return anc
			}
		}
	}
	return -1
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
