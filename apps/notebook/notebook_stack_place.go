package notebook

import (
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// placeKeeper says which cell stays where it is on screen when cells above it
// grow, shrink, come or go, and which cells need not be drawn. The keeping is the client's
// (c.UiKeepPlace), in the frame whose layout moved the cell; every rect read
// back here is of the frame before.
type placeKeeper struct {
	// cells are the cells the frame draws, in order.
	cells []placedCell
	// placed are the cells of the frame before with their places read.
	placed []placedCell
	// anchor is the cell that is kept.
	anchor uint64
	// ys are the cells' tops on screen last frame.
	ys map[uint64]float32
	// top and bottom bound the view.
	top, bottom float32
	width       float32
	// heights are the measured heights of the cells that were drawn, what a
	// cell far from the view stands in with (standIn).
	heights map[uint64]float32
	// held are the cells whose height is not that of their text (change).
	held map[uint64]bool
	// click says a click was made somewhere last frame.
	click bool

	steady steadiness
}

type placedCell struct {
	key uint64
	seq uint64
	// endSeq is what its bottom is measured under.
	endSeq uint64
	// y is its top on screen.
	y  float32
	ok bool
	// space says the cell stood in as space.
	space bool
}

// steadiness says how far the anchor strayed from where it stood: the
// gallery entry's measurement.
type steadiness struct {
	key    uint64
	home   float32
	off    float32
	most   float32
	frames int
	run    int
	runMax int
}

func abs32(v float32) float32 { return max(v, -v) }

// begin reads last frame's places. An anchor of 0, or one out of view, is the
// cell the view's top is in.
func (inst *placeKeeper) begin(get func(uint64) (c.UiRectValue, bool), viewSeq uint64, height float32, anchor uint64) {
	view, ok := get(viewSeq)
	drawn := inst.cells
	inst.cells = nil
	if !ok {
		return
	}
	inst.top, inst.bottom = view.MinY, view.MinY+height
	if w := view.MaxX - view.MinX; abs32(w-inst.width) > 0.5 || inst.heights == nil {
		inst.width, inst.heights = w, make(map[uint64]float32, len(drawn))
	}
	unshift(get, drawn)
	was := inst.ys
	inst.ys = make(map[uint64]float32, len(drawn))
	topmost := uint64(0)
	seen := false
	for i := range drawn {
		p := &drawn[i]
		if !p.ok {
			continue
		}
		inst.ys[p.key] = p.y
		if _, known := was[p.key]; known && (topmost == 0 || p.y <= inst.top+1) {
			topmost = p.key
		}
		if p.key == anchor && p.y < inst.bottom {
			seen = i+1 == len(drawn)
			if !seen && drawn[i+1].ok {
				seen = drawn[i+1].y > inst.top
			}
		}
	}
	if !seen {
		anchor = topmost
	}
	inst.anchor = anchor
	for i := range drawn[:max(len(drawn)-1, 0)] {
		if p, next := &drawn[i], &drawn[i+1]; p.ok && next.ok && !p.space {
			delete(inst.held, p.key)
			inst.heights[p.key] = next.y - p.y
		}
	}
	inst.placed = drawn
	if anchor != 0 {
		inst.steady.note(anchor, inst.ys[anchor])
	}
}

// unshift reads where the cells were. The client keeps a place by moving what
// it has painted above it, after the tops of the cells there were captured: a
// cell above the anchor stood as much higher as the anchor's top differs from
// the bottom of the cell before it. Taken as captured, that cell would have a
// height short by the move, below zero after a run that filled the cells above
// it, and one that stands in with such a height puts the cells after it over
// the ones before.
func unshift(get func(uint64) (c.UiRectValue, bool), drawn []placedCell) {
	for i := range drawn {
		p := &drawn[i]
		r, ok := get(p.seq)
		if p.ok, p.y = ok, r.MinY; !ok || i == 0 {
			continue
		}
		end, ok := get(drawn[i-1].endSeq)
		if moved := end.MinY - p.y; ok && moved != 0 {
			for j := range drawn[:i] {
				drawn[j].y -= moved
			}
		}
	}
}

// drawn notes a cell the frame draws, whose top is measured under seq and
// whose bottom under endSeq.
func (inst *placeKeeper) drawn(key uint64, seq uint64, endSeq uint64, space bool) {
	inst.cells = append(inst.cells, placedCell{key: key, seq: seq, endSeq: endSeq, space: space})
}

// standIn is the height of a cell that need not be drawn: it was measured
// and is more than a view's height away from the view, or it is held. Without
// it a frame costs what the whole notebook costs. n is the notebook's cells;
// a frame builds the ones near the view and looks each of the others up.
func (inst *placeKeeper) standIn(key uint64) (height float32, ok bool) {
	height, ok = inst.heights[key]
	if !ok {
		return 0, false
	}
	y, known := inst.ys[key]
	margin := inst.bottom - inst.top
	if inst.held[key] {
		if !known {
			return height, true // new this frame, put in out of view
		}
		margin = 0
	}
	return height, known && (y+height <= inst.top-margin || y >= inst.bottom+margin)
}

// change notes that the cells of keys are new or have another text. One that
// is in view is drawn and measured again. One that is out of it is held while
// hold is set: it goes on standing in with the height it had, none for a new
// cell, so what the person is typing into does not move at all; release lets
// it be measured.
func (inst *placeKeeper) change(keys []uint64, changed map[uint64]bool, hold bool) {
	for i, key := range keys {
		if !changed[key] {
			continue
		}
		height, known := inst.heights[key]
		y, placed := inst.ys[key]
		out := known && placed && (y+height <= inst.top || y >= inst.bottom)
		if !placed {
			// A new cell stands where the one after it stood.
			for _, next := range keys[i+1:] {
				if y, placed = inst.ys[next]; placed {
					out = y <= inst.top || y >= inst.bottom
					break
				}
			}
			height = 0
		}
		if !hold || !out {
			delete(inst.heights, key)
			delete(inst.held, key)
			continue
		}
		if inst.held == nil {
			inst.held = make(map[uint64]bool)
		}
		inst.held[key] = true
		inst.heights[key] = height
	}
}

// release has the held cells measured again.
func (inst *placeKeeper) release() {
	for key := range inst.held {
		delete(inst.heights, key)
	}
	inst.held = nil
}

// inView says the cell's top was in view last frame.
func (inst *placeKeeper) inView(key uint64) bool {
	for i := range inst.placed {
		if p := &inst.placed[i]; p.key == key && p.ok {
			return p.y >= inst.top && p.y < inst.bottom-24
		}
	}
	return false
}

func (inst *steadiness) reset() { *inst = steadiness{} }

func (inst *steadiness) note(key uint64, y float32) {
	if key != inst.key {
		*inst = steadiness{key: key, home: y}
		return
	}
	inst.off = y - inst.home
	if abs32(inst.off) <= 0.5 {
		inst.run = 0
		return
	}
	inst.most = max(inst.most, abs32(inst.off))
	inst.frames++
	inst.run++
	inst.runMax = max(inst.runMax, inst.run)
}
