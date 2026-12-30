package kanban

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// The keyboard half of the board (ADR-0177): a frame around it captures the
// keys while it has the focus, which a click on a card gives it. It asks for
// CaptureKeys and not Focusable, as widgets/cardgrid does and for the same
// reason: a focusable rect senses clicks above every card. Tab and Escape are
// left alone: a board is one focus stop, not a trap.
var boardKeyMask = keycodes.MaskOf(
	keycodes.ArrowUp, keycodes.ArrowDown,
	keycodes.ArrowLeft, keycodes.ArrowRight,
	keycodes.Home, keycodes.End,
	keycodes.PageUp, keycodes.PageDown,
)

// pageCards is how many cards Page Up and Page Down move over.
const pageCards = 10

// cells is the board as the arrow keys walk it: per swimlane and column, the
// slice indices of the cards drawn there, top to bottom. A flat board has one
// swimlane.
type cells [][][]int

// flatCells is the flat board's one swimlane.
func (m *Model) flatCells() cells {
	row := make([][]int, len(m.Columns))
	for i := range m.Columns {
		row[i] = m.cardIndicesIn(m.Columns[i].ID)
	}
	return cells{row}
}

// laneCells lays a grouped board's swimlanes out by column.
func (m *Model) laneCells(lanes []swimlaneSpec) (out cells) {
	out = make(cells, len(lanes))
	for li := range lanes {
		out[li] = make([][]int, len(m.Columns))
		for _, ci := range lanes[li].cardIdxs {
			if col := m.columnIndex(m.Cards[ci].ColumnID); col >= 0 {
				out[li][col] = append(out[li][col], ci)
			}
		}
	}
	return
}

// find is where a card is drawn.
func (inst cells) find(card int) (lane, col, pos int, ok bool) {
	for lane = range inst {
		for col = range inst[lane] {
			for pos = range inst[lane][col] {
				if inst[lane][col][pos] == card {
					return lane, col, pos, true
				}
			}
		}
	}
	return 0, 0, 0, false
}

// step is the card key moves the selection to from card, both slice indices.
// ↑ and ↓ walk a column, through the swimlanes; ← and → go to the nearest
// column of the swimlane that has a card, at the same position or its last;
// Home and End are the column's ends in the swimlane. With no card selected
// any key selects the board's first card. A key with nowhere to go returns
// card.
func (inst cells) step(card int, key keycodes.Code) (to int) {
	lane, col, pos, ok := inst.find(card)
	if !ok {
		for _, cols := range inst {
			for _, cards := range cols {
				if len(cards) > 0 {
					return cards[0]
				}
			}
		}
		return card
	}
	cell := inst[lane][col]
	switch key {
	case keycodes.ArrowUp, keycodes.PageUp:
		if pos > 0 {
			if key == keycodes.PageUp {
				return cell[max(pos-pageCards, 0)]
			}
			return cell[pos-1]
		}
		for l := lane - 1; l >= 0; l-- {
			if up := inst[l][col]; len(up) > 0 {
				return up[len(up)-1]
			}
		}
	case keycodes.ArrowDown, keycodes.PageDown:
		if pos < len(cell)-1 {
			if key == keycodes.PageDown {
				return cell[min(pos+pageCards, len(cell)-1)]
			}
			return cell[pos+1]
		}
		for l := lane + 1; l < len(inst); l++ {
			if down := inst[l][col]; len(down) > 0 {
				return down[0]
			}
		}
	case keycodes.ArrowLeft, keycodes.ArrowRight:
		d := 1
		if key == keycodes.ArrowLeft {
			d = -1
		}
		for k := col + d; k >= 0 && k < len(inst[lane]); k += d {
			if side := inst[lane][k]; len(side) > 0 {
				return side[min(pos, len(side)-1)]
			}
		}
	case keycodes.Home:
		return cell[0]
	case keycodes.End:
		return cell[len(cell)-1]
	}
	return card
}

// moveByKey is the change an arrow key with Ctrl (or Command) makes to the
// selected card: ← and → its column, ↑ and ↓ its place in the column.
func (m *Model) moveByKey(id uint64, key keycodes.Code) (mv Move, ok bool) {
	idx := m.cardIndex(id)
	switch key {
	case keycodes.ArrowLeft:
		return m.shiftColumn(idx, -1)
	case keycodes.ArrowRight:
		return m.shiftColumn(idx, +1)
	case keycodes.ArrowUp:
		return m.reorderWithin(idx, -1)
	case keycodes.ArrowDown:
		return m.reorderWithin(idx, +1)
	}
	return
}

// applyKeys turns last frame's captured keys into selection moves and, on a
// flat board that is not read-only, card moves. Key repeat delivers several
// per frame; each starts where the last one landed. layout gives the cells as
// the model now stands.
func applyKeys(in Input, m *Model, st *State, canMove bool, layout func() cells, res *Result) {
	if st.keyFrameID == 0 {
		return
	}
	caps := c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(st.keyFrameID))
	if len(caps) == 0 {
		return
	}
	at := layout()
	for _, k := range caps {
		if k.Ctrl() || k.Command() {
			if !canMove || in.ReadOnly {
				continue
			}
			if mv, ok := m.moveByKey(st.sel, k.Code); ok {
				res.Moves = append(res.Moves, mv)
				st.Reveal(mv.CardID)
				at = layout()
			}
			continue
		}
		cur := m.cardIndex(st.sel)
		if to := at.step(cur, k.Code); to >= 0 && to != cur {
			st.sel = m.Cards[to].ID
			st.Reveal(st.sel)
			res.Selected = st.sel
		}
	}
}
