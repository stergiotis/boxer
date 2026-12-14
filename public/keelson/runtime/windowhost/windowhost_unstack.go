package windowhost

// A new window comes up where the host's first placement puts it, and when
// the desktop has no free room that is the corner another window already
// has: the new one then covers it whole, title bar included, and the one
// below cannot be told from it or reached. unstackNew moves such a window
// down the diagonal once, when it first reports a frame.

// unstackNear is how close two windows' top-left corners are, in points,
// for one to hide the other's title bar.
const unstackNear = 6

// unstackTries bounds the steps down the diagonal that are tried.
const unstackTries = 32

// unstackRect is r moved along a diagonal by multiples of step until its
// top-left corner is clear of every corner in taken, staying within work
// where work is known: down and right where there is room, up or left
// where there is none, so that both title bars show. moved is false when r was clear as it stood, or no
// clear place was found.
func unstackRect(r Rect, taken []Rect, work Rect, step float32) (out Rect, moved bool) {
	collides := func(c Rect) bool {
		for _, t := range taken {
			dx, dy := t.MinX-c.MinX, t.MinY-c.MinY
			if dx > -unstackNear && dx < unstackNear && dy > -unstackNear && dy < unstackNear {
				return true
			}
		}
		return false
	}
	if !r.valid() || step <= 0 || !collides(r) {
		return r, false
	}
	// The way the window moves on each axis: down and right where a step
	// fits, else up and left, else not at all. Without a work area, down
	// and right.
	far := float32(unstackTries) * step
	roomX, roomY := far, far
	dirX, dirY := float32(1), float32(1)
	if work.valid() {
		roomX, roomY = max(work.MaxX-r.MaxX, 0), max(work.MaxY-r.MaxY, 0)
		if roomX < step {
			roomX, dirX = max(r.MinX-work.MinX, 0), -1
		}
		if roomY < step {
			roomY, dirY = max(r.MinY-work.MinY, 0), -1
		}
	}
	for i := 1; i <= unstackTries; i++ {
		// Past the room on one axis the window slides along the other.
		dx, dy := dirX*min(float32(i)*step, roomX), dirY*min(float32(i)*step, roomY)
		c := Rect{MinX: r.MinX + dx, MinY: r.MinY + dy, MaxX: r.MaxX + dx, MaxY: r.MaxY + dy}
		if !collides(c) {
			return c, true
		}
	}
	return r, false
}

// unstackNew queues a placement for each window that reported its first
// frame with its corner on another window's. A window the host or an
// arrangement placed, a tiled one and a maximized one stay where they are.
// Called after snapshotGeometry. Render-thread only.
func (inst *Inst) unstackNew(snapshot []*window) {
	var taken []Rect
	for _, w := range snapshot {
		if w.unstackSeen && w.geom.Shown && !w.geom.Tiled && !w.geom.Maximized {
			taken = append(taken, w.geom.Rect)
		}
	}
	for _, w := range snapshot {
		if w.unstackSeen || !w.geom.Shown {
			continue
		}
		w.unstackSeen = true
		if w.placed || w.placePending || inst.arranging != nil || w.geom.Tiled || w.geom.Maximized || w.maximized {
			taken = append(taken, w.geom.Rect)
			continue
		}
		r, moved := unstackRect(w.geom.Rect, taken, inst.desktop.Work, defaultArrangeParams.cascadeStep)
		if moved {
			w.place, w.placePending = r, true
		}
		taken = append(taken, r)
	}
}
