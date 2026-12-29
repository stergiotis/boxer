// Package pointlabel places the labels of points in a picture too crowded
// for every label to sit beside its point: a scatter plot, a graph's nodes,
// places on a map.
//
// The answer is Wolfram's Callout idiom: a label that cannot sit at its
// point is moved to free space and tied back to the point by a leader line,
// and only a label with nowhere to go is left out. What decides "free" is an
// occupancy bitmap of the area, one bit per pixel (Kittivorawong et al.,
// "Fast and Flexible Overlap Detection for Chart Labeling with Occupancy
// Bitmap", IEEE VIS 2020): marks, placed labels and placed leaders are
// rasterised into it, and a candidate box is a masked word test. Labels are
// taken in the caller's order, which is their priority, and each takes the
// first free candidate of a fixed ladder — the slots beside the point, then
// rings of leader-attached slots at growing distance.
//
// A leader never runs over the mark of a point other than its own, since it
// would read as that point's, and keeps a little clearance to the marks it
// passes where any slot allows: a leader grazing a point walls that point's
// label in as well. A label whose every way out runs over another point is
// left out.
//
// One such pass gives an early label its first choice even where that is
// the only slot a later one has, and the later one is left out of a picture
// with room to spare. So where a pass leaves a few labels out, the solve
// passes again with those first — what circuit routing calls rip-up and
// reroute — and keeps the pass that places the most; then, for each label
// still left out, it tries moving one neighbour's label aside to make room
// for it (Solve).
//
// Greedy passes rather than an optimiser, on purpose. The solve runs inside
// a frame, so its cost has to be a small part of one; and a picture is
// panned and zoomed, so the same view has to give the same picture. Three
// properties follow, and the code is organised around them.
//
//   - Panning moves nothing relative to the data. Positions are rasterised
//     relative to a data-fixed reference point (Begin's ref), so under a pan
//     every anchor keeps its exact integer offset to every other and the pass
//     makes the same decisions; only labels at the area's edge change.
//
//   - A label keeps its place while it can. The slot each key took is
//     remembered, and tried first on the next solve, so a zoom moves a label
//     only when its slot stopped being free or a shorter leader opened up.
//     The price is a picture that depends on the solves before it. The
//     first solve, one after Forget, and every solve under NoMemory is a
//     function of its inputs alone; a caller holds the memory to the frames
//     a person pans or zooms in, as implot's PointLabels does. Whether a
//     label holding a slot gives it up to one that is left out depends on
//     Hand: never while the person is moving the view.
//
//   - The work is bounded. Candidate tests are counted, and past the budget
//     the remaining — lowest priority — labels try the slots beside their
//     point and nothing further, and no further pass is made.
//
// The layout (Layout) is pure geometry in canvas pixels: it paints nothing
// and reads no frame state, so it is tested and benchmarked without a host.
// The painters on Placement (paint.go) draw what it returns.
package pointlabel

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
)

// Options tune a Layout. The zero value of each field takes
// its default.
type Options struct {
	// Gap is the room between the edge of a point's mark and a label
	// beside it, in whole pixels. Default 4, which is also the least:
	// nearer than that the label's own padding would have it collide with
	// its point.
	Gap float32
	// LeaderMax is the longest leader a label may be moved by. Default 80.
	// A negative value places labels beside their points only.
	LeaderMax float32
	// Budget is the number of candidate tests a solve may spend before the
	// remaining labels are offered only the slots beside their point, and
	// labels left out get no second turn. Default 40000.
	Budget int32
	// NoMemory makes every solve a function of its inputs alone: no slot
	// is carried over from the solve before. For a picture that has to
	// come out the same however it was reached — an export, a golden
	// image — at the price of labels that may change slot from one frame
	// of a zoom to the next.
	NoMemory bool
}

func (o Options) withDefaults() Options {
	// A whole number of pixels: the slots beside a point are then the same
	// raster offsets from it whatever fraction of a pixel it sits at, so a
	// point's own mark never blocks them by rounding.
	o.Gap = float32(math.Ceil(float64(max(o.Gap, calloutMinGap))))
	if o.LeaderMax == 0 {
		o.LeaderMax = 80
	}
	if o.Budget <= 0 {
		o.Budget = 40000
	}
	return o
}

// Placement is one placed label: where its text goes and, when it was
// moved off its point, the leader that ties it back.
type Placement struct {
	// Index is the label's position among the Add calls of the solve.
	Index int32
	// X, Y is the text's anchor point, and AnchorH/AnchorV the alignment
	// PaintText takes there (0 start, 1 centre, 2 end).
	X, Y             float32
	AnchorH, AnchorV uint8
	// Leader counts the leader's points in LX/LY: 0 for a label beside its
	// point, 2 for a straight leader, 3 for a leader with a neck — the
	// short horizontal run that meets the text at its side.
	Leader uint8
	LX, LY [3]float32
	// Crossed says a declared Segment runs under the text: no slot was
	// clear of them all. PaintBacking dims what is under such a label.
	Crossed bool
}

// HandE is what the person is doing to the view a layout is solved
// for. It matters where slots are remembered and labels are left out: a
// label left out can be given the slot of one that holds it, and whether
// that is worth a label changing place depends on who is watching what.
type HandE uint8

const (
	// HandOff: nobody is moving the view. Remembered slots are tried
	// first, and a label left out may take one from the label holding it
	// where that places more labels.
	HandOff HandE = iota
	// HandOn: the person is moving the view. No label gives up a
	// slot it holds to one that is left out; that one waits.
	HandOn
	// HandLetGo: the person has let go, and the solve is over the
	// inputs of the last one. Its layout stays as it is unless another
	// places more labels.
	HandLetGo
)

// Stats describes the last solve.
type Stats struct {
	Labels  int32 // labels offered
	Placed  int32 // labels placed, beside the point or with a leader
	Left    int32 // labels of points in the area that found no slot
	Crossed int32 // labels placed over a Segment, for want of a slot off them
	Led     int32 // of those, the ones with a leader
	Tests   int32 // candidate tests spent
	Capped  bool  // the budget ran out before the last label
}

const (
	calloutAdjacent = 8 // slots beside the point: four straight, then four diagonal
	calloutStraight = 4
	calloutDirs     = 16 // leader directions per ring
	// calloutLeaderClear is the room, past a mark's padding, that a leader
	// keeps to the mark of a point other than its own. A leader that runs
	// over a mark, or close beside it, reads as that point's; and one that
	// grazes a point walls in the label of that point.
	calloutLeaderClear = 2
	// calloutNeck is the horizontal run that joins a leader to the side of
	// its text, and calloutNeckGap the room between its end and the glyphs.
	calloutNeck    = 5.0
	calloutNeckGap = 2.0
	// calloutRing0 is the shortest leader, and calloutRingGrow the ratio of
	// one ring's length to the last. Geometric, so the ladder reaches far
	// with few rings while staying dense near the point, where a short
	// leader is worth most.
	calloutRing0    = 12.0
	calloutRingGrow = 1.55
	calloutMaxRings = 8
	// calloutHome is the slot of the place a caller chose for a label
	// (AddAt), and calloutHomeOpp the one opposite it across the point.
	// They come after every ladder slot, and count as beside the point.
	calloutHome    = calloutAdjacent + calloutMaxRings*calloutDirs
	calloutHomeOpp = calloutHome + 1
	// calloutKeepRings is the improvement, in rings, that moves a label off
	// a slot it already holds and could keep. One: a label on a leader goes
	// back toward its point as soon as a nearer ring has room, so what a
	// view shows does not depend for long on the views before it; among
	// slots of its own ring it stays where it is.
	calloutKeepRings = 1
	// calloutCell is the pitch of the grid the crowd around a point is read
	// from, to send its leader away from the crowd.
	calloutCell = 32
	// PadX and calloutPadY are the ink-free pixels a label keeps to
	// what is around it.
	PadX        = 2
	calloutPadY = 1
	// calloutMinGap is the least Gap: the padding of a label and of a mark,
	// and a pixel between them.
	calloutMinGap = PadX + calloutPadY + 1
	// calloutMaxMark is the largest mark radius the layout rasterises: the
	// disc of a graph's node under a deep zoom, with room to spare.
	calloutMaxMark = 2048
	// calloutRimR is the mark radius past which the leader rings are
	// measured from the mark's rim instead of the point: a ring's length is
	// its length for a mark of this radius plus what the mark has over it,
	// so a large disc — a graph's node — has leaders as long, outside it,
	// as a plot's small mark has.
	calloutRimR = 4.0
	// calloutMaxKey bounds the keys a layout remembers slots for.
	calloutMaxKey = 1 << 20
	// calloutEdge is how far outside the area a point may lie and still be
	// labelled: a point on the area's edge projects a rounding error to
	// either side of it.
	calloutEdge = 0.5

	// calloutTries is the number of greedy passes a solve may make while
	// labels are left out. It makes no further one where the area is full:
	// more than calloutFew labels left out, and fewer than calloutCrowded
	// placed for each of them.
	calloutTries   = 4
	calloutFew     = 8
	calloutCrowded = 3
	// calloutRepairNear is the number of placed labels, nearest first,
	// that the repair step asks to step aside for one label left out.
	calloutRepairNear = 12
)

// calloutUnit holds the leader directions: index j is j·22.5° from east,
// counter-clockwise on screen (north is up, so y decreases).
var calloutUnit = func() (u [calloutDirs][2]float32) {
	for j := range u {
		a := float64(j) * 2 * math.Pi / calloutDirs
		u[j] = [2]float32{float32(math.Cos(a)), float32(-math.Sin(a))}
	}
	return
}()

// Layout places point labels for one area. The zero value is
// ready; keep one per picture across frames, since it owns its scratch and the
// remembered slots. The protocol per solve is Begin, the obstacles (Mark,
// Segment, Block), Add per label in priority order, Solve.
type Layout struct {
	Opts Options
	// Hand says what the person is doing to the view, which decides how far
	// Solve goes for a label left out. It is read by Solve, and not under
	// NoMemory.
	Hand HandE
	// Hold keeps a label in the slot it is remembered at for as long as
	// that slot is free of marks, labels and leaders, whatever nearer slot
	// has opened and whatever line has come to run under it. It is for the
	// frames of a picture whose points are themselves moving — a layout
	// settling, an animation — where the next frame would take the move
	// back; the solve at rest, without it, tidies up. It is read by Solve.
	Hold bool

	o                      Options
	x0, y0, x1, y1         float32 // area, canvas px
	refX, refY             float32
	offX, offY             int // raster = invariant − off
	w, h, stride           int
	all, hard, ink         []uint64
	halo                   []uint64 // marks grown by calloutLeaderClear, for the leader test
	softUsed               bool
	rings                  [calloutMaxRings]float32
	nRings                 int
	cellW, cellH           int
	cellOffX, cellOffY     int
	cellN, cellSX, cellSY  []float32
	ax, ay, ar, lw, lh     []float32
	hx, hy                 []float32 // the box centre of the caller's choice; NaN without one
	key                    []uint32
	todo                   []int32 // labels the first pass left for the second
	elig                   []int32 // labels in the area with a box to place
	slot, best             []int32 // slot per label: of the try under way, of the best try
	boost                  []uint8 // tries that left the label out
	all0, hard0, ink0      []uint64
	disc                   []int32 // half-widths of the rows of a mark of radius discR
	discR                  int
	haloDisc               []int32 // the same for the halo, of radius discR+calloutLeaderClear
	place                  []Placement
	memo                   []uint8 // slot+1 per key; 0 = nothing remembered
	stats                  Stats
	solves                 uint64
	candX0, candY0, candX1 float32 // the candidate under test, see candidate
	candY1                 float32
	candLead               uint8
	candHits               int  // halo cells of other points under the candidate's leader, set by free
	candOver               bool // the candidate's leader runs over another point's mark, set by free
	ownX, ownY             int  // the candidate's own point, raster; see walk
	ownR2, ownMarkR2       int  // the squared radii of its halo and of its padded mark
	scanHits               int  // candHits of the slot scan or scanLeast returned
	candLX, candLY         [3]float32
	candAH, candAV         uint8
	candTX, candTY         float32
}

// Begin starts a solve over the area (x0, y0)–(x1, y1) in canvas pixels.
// (refX, refY) is the pixel position of any point fixed in the data — the
// projection of a constant plot coordinate. Positions are rasterised
// relative to it, which is what makes a pan leave the layout alone; a caller
// with no such point may pass the area's corner and gets a layout that is
// right in each frame and may shift by a pixel between frames of a pan.
func (l *Layout) Begin(x0, y0, x1, y1 float32, refX, refY float32) {
	l.o = l.Opts.withDefaults()
	if l.o.NoMemory {
		l.Forget()
	}
	l.x0, l.y0, l.x1, l.y1 = x0, y0, x1, y1
	l.refX, l.refY = refX, refY
	l.offX = int(math.Floor(float64(x0 - refX)))
	l.offY = int(math.Floor(float64(y0 - refY)))
	l.w = max(int(math.Ceil(float64(x1-refX)))-l.offX+1, 0)
	l.h = max(int(math.Ceil(float64(y1-refY)))-l.offY+1, 0)
	if !(x1 > x0) || !(y1 > y0) {
		l.w, l.h = 0, 0
	}
	l.stride = (l.w + 63) >> 6
	n := l.stride * l.h
	l.all = resizeWords(l.all, n)
	l.hard = resizeWords(l.hard, n)
	l.ink = resizeWords(l.ink, n)
	l.halo = resizeWords(l.halo, n)
	l.softUsed = false

	l.nRings = 0
	for r := float32(calloutRing0); r <= l.o.LeaderMax && l.nRings < calloutMaxRings; r *= calloutRingGrow {
		l.rings[l.nRings] = r
		l.nRings++
	}

	// The crowd grid is aligned to the invariant coordinates, not to the
	// area, so a pan does not move points between its cells.
	l.cellOffX = floorDiv(l.offX, calloutCell)
	l.cellOffY = floorDiv(l.offY, calloutCell)
	l.cellW = floorDiv(l.offX+l.w, calloutCell) - l.cellOffX + 1
	l.cellH = floorDiv(l.offY+l.h, calloutCell) - l.cellOffY + 1
	cn := l.cellW * l.cellH
	l.cellN = resize32(l.cellN, cn)
	l.cellSX = resize32(l.cellSX, cn)
	l.cellSY = resize32(l.cellSY, cn)
	clear(l.cellN)
	clear(l.cellSX)
	clear(l.cellSY)

	l.ax, l.ay, l.ar, l.lw, l.lh = l.ax[:0], l.ay[:0], l.ar[:0], l.lw[:0], l.lh[:0]
	l.hx, l.hy = l.hx[:0], l.hy[:0]
	l.key = l.key[:0]
	l.place = l.place[:0]
	l.stats = Stats{}
}

// Forget drops the remembered slots, so the next solve is a function of its
// inputs alone. Call it when the labelled data changes, and when the view
// changes by anything but a person moving it.
func (l *Layout) Forget() {
	clear(l.memo)
}

// Mark declares a point's mark as an obstacle: a disc of radius r at
// (px, py) that no label may cover. Every drawn point belongs here, labelled
// or not, including the labelled points themselves. The disc is grown by the
// label padding, so a label does not sit close enough to another point to be
// read as its name.
func (l *Layout) Mark(px, py, r float32) {
	if l.h == 0 || l.w == 0 || !(r >= 0 && r <= calloutMaxMark) {
		return
	}
	// Reject on the pixel values first: a point far outside the area, or
	// one that is not a number, must not reach the integer raster.
	reach := r + calloutPadY + 1
	if !(px >= l.x0-reach && px <= l.x1+reach && py >= l.y0-reach && py <= l.y1+reach) {
		return
	}
	cx, cy := l.rx(px), l.ry(py)
	rr := int(math.Ceil(float64(r))) + calloutPadY
	if rr != l.discR || len(l.disc) == 0 {
		// A plot's marks are mostly one size, so the disc's row extents
		// are worked out once per radius rather than once per mark.
		l.discR = rr
		l.disc = l.disc[:0]
		for dy := -rr; dy <= rr; dy++ {
			l.disc = append(l.disc, int32(math.Sqrt(float64(rr*rr-dy*dy))))
		}
		hr := rr + calloutLeaderClear
		l.haloDisc = l.haloDisc[:0]
		for dy := -hr; dy <= hr; dy++ {
			l.haloDisc = append(l.haloDisc, int32(math.Sqrt(float64(hr*hr-dy*dy))))
		}
	}
	for k, half32 := range l.haloDisc {
		y := cy + k - rr - calloutLeaderClear
		if y < 0 || y >= l.h {
			continue
		}
		half := int(half32)
		xa, xb := max(cx-half, 0), min(cx+half+1, l.w)
		if xa < xb {
			spanSet(l.halo[y*l.stride:], xa, xb)
		}
	}
	for k, half32 := range l.disc {
		y := cy + k - rr
		if y < 0 || y >= l.h {
			continue
		}
		half := int(half32)
		xa, xb := max(cx-half, 0), min(cx+half+1, l.w)
		if xa < xb {
			spanSet(l.all[y*l.stride:], xa, xb)
			spanSet(l.hard[y*l.stride:], xa, xb)
		}
	}
	ci := l.cellAt(cx, cy)
	l.cellN[ci]++
	l.cellSX[ci] += float32(cx)
	l.cellSY[ci] += float32(cy)
}

// Block declares a rectangle nothing may enter — a legend drawn inside the
// area, an inset: no label is placed over it and no leader runs through it.
func (l *Layout) Block(x0, y0, x1, y1 float32) {
	if l.h == 0 || l.w == 0 || !(x1 > x0) || !(y1 > y0) {
		return
	}
	x0, y0, x1, y1 = max(x0, l.x0), max(y0, l.y0), min(x1, l.x1), min(y1, l.y1)
	if !(x1 > x0) || !(y1 > y0) {
		return // outside the area, or not a number
	}
	bx0, by0 := max(l.rx(x0), 0), max(l.ry(y0), 0)
	bx1, by1 := min(l.rx(x1)+1, l.w), min(l.ry(y1)+1, l.h)
	if bx0 >= bx1 {
		return
	}
	for y := by0; y < by1; y++ {
		spanSet(l.all[y*l.stride:], bx0, bx1)
		spanSet(l.hard[y*l.stride:], bx0, bx1)
		spanSet(l.ink[y*l.stride:], bx0, bx1)
	}
}

// Segment declares a drawn line segment — a series' line, a whisker — as a
// soft obstacle: a label stays off every segment while any slot of its
// ladder allows, and otherwise takes the slot that covers the least of them
// rather than being left out (Placement.Crossed).
func (l *Layout) Segment(ax, ay, bx, by float32) {
	if l.h == 0 || l.w == 0 || ax != ax || ay != ay || bx != bx || by != by {
		return
	}
	// Clip to the raster, generously: a segment far outside costs nothing,
	// and one that crosses is walked only where it can matter.
	fx0, fy0, fx1, fy1, ok := clipSegment(ax-l.refX-float32(l.offX), ay-l.refY-float32(l.offY),
		bx-l.refX-float32(l.offX), by-l.refY-float32(l.offY), -1, -1, float32(l.w), float32(l.h))
	if !ok {
		return
	}
	l.softUsed = true
	l.walk(int(math.Round(float64(fx0))), int(math.Round(float64(fy0))),
		int(math.Round(float64(fx1))), int(math.Round(float64(fy1))), walkOpSetSoft)
}

// Add offers a label of size w×h for the point at (px, py), whose mark has
// radius r (0 for a point drawn without one). key identifies
// the label across solves — the point's row index, typically — and is what
// its slot is remembered under; keys are small non-negative integers, and
// one at or past 2^20 is placed without memory. Labels are placed in the
// order they are added, so the order is their priority: an earlier label
// has the first choice of slot, and gives it up only to a label that would
// otherwise have none (Solve). A point outside the area is not offered.
func (l *Layout) Add(key uint32, px, py, r, w, h float32) (index int) {
	nan := float32(math.NaN())
	return l.AddAt(key, px, py, r, w, h, nan, nan)
}

// AddAt is Add for a label that has a place of its own: the text centred at
// (cx, cy) — beside the middle of an edge on the side the picture's
// convention puts it, above a marker rather than right of it. That place is
// tried first, then the one opposite it across the point, then the ladder
// Add's labels take. A place that is not a number is none.
func (l *Layout) AddAt(key uint32, px, py, r, w, h float32, cx, cy float32) (index int) {
	index = len(l.ax)
	l.hx = append(l.hx, cx)
	l.hy = append(l.hy, cy)
	l.ax = append(l.ax, px)
	l.ay = append(l.ay, py)
	l.ar = append(l.ar, r)
	l.lw = append(l.lw, w)
	l.lh = append(l.lh, h)
	l.key = append(l.key, key)
	return
}

// Stats describes the last Solve.
func (l *Layout) Stats() Stats { return l.stats }

// Placements is what the last Solve returned: for a caller that draws a
// layout again on the frames nothing has changed in. Valid until the next
// Begin.
func (l *Layout) Placements() []Placement { return l.place }

// Solves counts the solves made so far: what a caller's test reads to see
// that a frame reused the layout it had.
func (l *Layout) Solves() uint64 { return l.solves }

// Solve places the labels and returns the placements, leaving out the
// labels that found no free slot. The slice is the layout's own and is valid
// until the next Begin.
func (l *Layout) Solve() []Placement {
	n := len(l.ax)
	l.solves++
	l.stats.Labels = int32(n)
	if l.w == 0 || l.h == 0 {
		return l.place
	}
	l.elig = l.elig[:0]
	for i := range n {
		px, py := l.ax[i], l.ay[i]
		if !(px >= l.x0-calloutEdge && px <= l.x1+calloutEdge && py >= l.y0-calloutEdge && py <= l.y1+calloutEdge) {
			continue // outside the area, or not a number
		}
		if !(l.lw[i] > 0 && l.lh[i] > 0 && l.lw[i] <= l.x1-l.x0 && l.lh[i] <= l.y1-l.y0 && l.ar[i] >= 0 && l.ar[i] <= calloutMaxMark) {
			continue // no box to place, or one the area cannot hold
		}
		l.elig = append(l.elig, int32(i))
	}
	l.slot = resizeSlots(l.slot, n)
	l.best = resizeSlots(l.best, n)
	l.boost = resizeBytes(l.boost, n)
	clear(l.boost)
	// The obstacles as declared, to start each try from.
	l.all0 = append(l.all0[:0], l.all...)
	l.hard0 = append(l.hard0[:0], l.hard...)
	l.ink0 = append(l.ink0[:0], l.ink...)

	// A try is one greedy pass. Where it leaves labels out, the next try
	// takes those first — a label walled in by its neighbours' labels gets
	// its slot before they do, and they go round it — and the try that
	// places the most labels is the layout; among equals the earliest,
	// which follows the caller's order and the remembered slots closest.
	//
	// That is for a plot where most labels fit and a few are boxed in. Where
	// a try leaves out more than a handful and more than a third as many as
	// it places, the area is full: taking the left-out first would trade one
	// set of labels for another of about the same size, so trying ends
	// there. It also ends when a try places every label, or none, or fewer
	// than the best so far, and when every try so far has left out the same
	// labels, since the next would repeat the last. With the hand on the
	// view the first try is the only one.
	hand := l.Hand
	if l.o.NoMemory {
		hand = HandOff
	}
	bestPlaced := -1
	for try := range calloutTries {
		if try > 0 {
			copy(l.all, l.all0)
			copy(l.hard, l.hard0)
			copy(l.ink, l.ink0)
		}
		placed := 0
		if try == 0 && hand == HandLetGo {
			placed = l.passAsBefore()
		}
		if placed == 0 {
			placed = l.pass(try)
		}
		worse := placed < bestPlaced
		if placed > bestPlaced {
			bestPlaced = placed
			copy(l.best, l.slot)
		}
		left := len(l.elig) - placed
		full := left > calloutFew && left*calloutCrowded > placed
		if left == 0 || placed == 0 || full || worse || hand == HandOn || l.stats.Tests >= l.o.Budget {
			break
		}
		same := try > 0
		for _, i := range l.elig {
			if l.slot[i] < 0 {
				same = same && int(l.boost[i]) == try
				l.boost[i]++
			} else {
				same = same && int(l.boost[i]) < try
			}
		}
		if same {
			break
		}
	}
	if left := len(l.elig) - bestPlaced; left > 0 && left <= calloutFew && hand != HandOn {
		bestPlaced += l.repair(false)
	}
	// Then the same for the few labels placed over a line, with nobody
	// moving the view and the picture at rest: labels change places for it.
	// Where many are, there are lines all over and no room off them.
	if l.softUsed && hand == HandOff && !l.Hold {
		if n := l.countCrossed(); n > 0 && n <= calloutFew {
			l.repair(true)
		}
	}
	l.stats.Left = int32(len(l.elig) - bestPlaced)
	for _, i32 := range l.elig {
		i := int(i32)
		slot := int(l.best[i])
		l.remember(l.key[i], slot)
		if slot < 0 {
			continue
		}
		l.candidate(i, slot)
		l.stats.Placed++
		if l.candLead > 0 {
			l.stats.Led++
		}
		pl := Placement{Index: i32, X: l.candTX, Y: l.candTY, AnchorH: l.candAH, AnchorV: l.candAV, Leader: l.candLead}
		if l.softUsed && l.textCrossed() {
			pl.Crossed = true
			l.stats.Crossed++
		}
		// Only the leader's own points: the scratch holds whatever the last
		// candidate tested left in it.
		copy(pl.LX[:l.candLead], l.candLX[:])
		copy(pl.LY[:l.candLead], l.candLY[:])
		l.place = append(l.place, pl)
	}
	return l.place
}

// crossedAt reports whether label i at slot has a declared Segment under
// its text.
func (l *Layout) crossedAt(i int, slot int) bool {
	l.candidate(i, slot)
	return l.textCrossed()
}

// countCrossed is the number of labels l.best places over a Segment.
func (l *Layout) countCrossed() (n int) {
	for _, i := range l.elig {
		if s := int(l.best[i]); s >= 0 && l.crossedAt(int(i), s) {
			n++
		}
	}
	return
}

// repair is the last step of a solve that leaves a few labels out: for each
// of them, in priority order, the placed labels nearest it are taken out
// one at a time, the left-out label placed in the room that makes, and the
// one taken out placed again elsewhere. Where both find a slot the change
// stays. With crossed set it is the labels placed over a Segment that get
// the turn instead, and a change stays where it takes the label off the
// line and puts its neighbour on none it was not on before, so it costs
// neither a label nor another label's clear place. It works on l.best and
// returns the number of labels it added.
//
// The tries before it re-run the whole greedy order; this is the local move
// they cannot make — one neighbour stepping aside. Each attempt redraws the
// rows of the bitmaps either label can reach, so the attempts are few:
// calloutRepairNear neighbours within a leader's reach, and none once the
// budget is spent.
func (l *Layout) repair(crossed bool) (added int) {
	copy(l.slot, l.best)
	l.restore(0, l.h)
	var wMax, hMax, rMax float32
	for _, i32 := range l.elig {
		wMax, hMax, rMax = max(wMax, l.lw[i32]), max(hMax, l.lh[i32]), max(rMax, l.ar[i32])
	}
	for _, i32 := range l.elig {
		li := int(i32)
		liWas := l.slot[li]
		if crossed != (liWas >= 0) || crossed && !l.crossedAt(li, int(liWas)) {
			continue
		}
		reach := l.o.LeaderMax + l.lw[li] + l.lh[li]
		// The rows a neighbour in reach of the left-out label can cover,
		// in its old place or a new one; the left-out label's own fall
		// inside them.
		band := reach + l.o.LeaderMax + rMax + wMax + hMax + calloutMinGap
		ya := max(l.ry(l.ay[li]-band), 0)
		yb := min(l.ry(l.ay[li]+band)+1, l.h)
		l.todo = l.todo[:0]
		for _, j32 := range l.elig {
			if j := int(j32); j != li && l.slot[j] >= 0 && l.dist2(li, j) <= reach*reach {
				l.todo = append(l.todo, j32)
			}
		}
		slices.SortStableFunc(l.todo, func(a, b int32) int {
			return cmp.Compare(l.dist2(li, int(a)), l.dist2(li, int(b)))
		})
		for _, j32 := range l.todo[:min(len(l.todo), calloutRepairNear)] {
			if l.stats.Tests >= l.o.Budget {
				break
			}
			bj := int(j32)
			was := l.slot[bj]
			wasCrossed := crossed && l.crossedAt(bj, int(was))
			l.slot[bj], l.slot[li] = -1, -1
			l.restore(ya, yb)
			if s := l.fresh(li); s >= 0 && !(crossed && l.crossedAt(li, s)) {
				l.seat(li, s)
				if b := l.fresh(bj); b >= 0 && !(crossed && !wasCrossed && l.crossedAt(bj, b)) {
					l.seat(bj, b)
					if !crossed {
						added++
					}
					break
				}
			}
			l.slot[bj], l.slot[li] = was, liWas
			l.restore(ya, yb)
		}
	}
	copy(l.best, l.slot)
	return
}

// dist2 is the squared distance between the points of labels i and j.
func (l *Layout) dist2(i, j int) float32 {
	dx, dy := l.ax[j]-l.ax[i], l.ay[j]-l.ay[i]
	return dx*dx + dy*dy
}

// restore sets the rows [ya, yb) of the bitmaps to the declared obstacles
// and the labels l.slot places. A label that reaches into the band is drawn
// whole, rows outside it too, where it already is.
func (l *Layout) restore(ya, yb int) {
	if ya >= yb {
		return
	}
	a, b := ya*l.stride, yb*l.stride
	copy(l.all[a:b], l.all0[a:b])
	copy(l.hard[a:b], l.hard0[a:b])
	copy(l.ink[a:b], l.ink0[a:b])
	for _, i32 := range l.elig {
		i := int(i32)
		if l.slot[i] < 0 {
			continue
		}
		l.candidate(i, int(l.slot[i]))
		y0, y1 := l.candY0, l.candY1
		for k := range int(l.candLead) {
			y0, y1 = min(y0, l.candLY[k]), max(y1, l.candLY[k])
		}
		if l.ry(y1)+calloutPadY+1 >= ya && l.ry(y0)-calloutPadY < yb {
			l.commit()
		}
	}
}

// pass is one try: every eligible label is given a slot in l.slot, or -1,
// and the number placed is returned.
//
// The labels earlier tries left out go first, the oftener left out the
// earlier. Then the rest in two steps, each in priority order. The first
// seats the labels that still fit where they were remembered: a label that
// was drawn last time outranks one that was not, whatever their priorities,
// since otherwise a label that newly fits takes the room of one already on
// screen, and a zoom reads as labels trading places. The second finds a
// slot on the ladder for the others.
func (l *Layout) pass(try int) (placed int) {
	l.todo = l.todo[:0]
	for b := try; b >= 1; b-- {
		for _, i := range l.elig {
			if int(l.boost[i]) != b {
				continue
			}
			slot, held := l.keep(int(i))
			if !held {
				slot = l.fresh(int(i))
			}
			placed += l.seat(int(i), slot)
		}
	}
	for _, i := range l.elig {
		if l.boost[i] != 0 {
			continue
		}
		slot, held := l.keep(int(i))
		if !held {
			l.todo = append(l.todo, i)
			continue
		}
		placed += l.seat(int(i), slot)
	}
	for _, i := range l.todo {
		placed += l.seat(int(i), l.fresh(int(i)))
	}
	return
}

// passAsBefore is the first try after the hand let go: every label where it
// is remembered, and no other placed. Over the inputs of the last solve that
// is the last layout, which the tries after it have to beat.
func (l *Layout) passAsBefore() (placed int) {
	for _, i := range l.elig {
		slot := l.recall(l.key[i])
		if slot >= 0 && (!l.has(int(i), slot) || !l.free(int(i), slot, l.hard, 1)) {
			slot = -1
		}
		placed += l.seat(int(i), slot)
	}
	return
}

// has reports whether slot is one label i can be at in this solve: a ring
// within the leader's reach, a place of its own only where it has one.
func (l *Layout) has(i int, slot int) bool {
	if slot >= calloutHome {
		return l.homed(i)
	}
	return slotRing(slot) <= l.nRings
}

// homed reports whether label i came with a place of its own (AddAt).
func (l *Layout) homed(i int) bool {
	return l.hx[i] == l.hx[i] && l.hy[i] == l.hy[i]
}

// seat gives label i the slot (-1 leaves it out) and marks what it covers.
func (l *Layout) seat(i int, slot int) (placed int) {
	l.slot[i] = int32(slot)
	if slot < 0 {
		return 0
	}
	l.candidate(i, slot)
	l.commit()
	return 1
}

// ringBudget is the number of leader rings a label may try now: all of
// them, or none once the solve has spent its budget.
func (l *Layout) ringBudget() int {
	if l.stats.Tests >= l.o.Budget {
		l.stats.Capped = true
		return 0
	}
	return l.nRings
}

// keep reports whether label i still fits the slot it is remembered at, and
// the slot it takes then: that one, unless a slot much nearer its point has
// opened up, or one off a line that now runs under it — neither under Hold.
func (l *Layout) keep(i int) (slot int, held bool) {
	slot = l.recall(l.key[i])
	if slot < 0 || !l.has(i, slot) || !l.free(i, slot, l.hard, 1) {
		return -1, false
	}
	if l.Hold {
		return slot, true
	}
	hits := l.candHits
	rings := l.ringBudget()
	limit := min(slotRing(slot)-calloutKeepRings, rings)
	moved := false
	if (l.softUsed && !l.free(i, slot, l.all, 1)) || hits > 0 {
		// A line runs under the slot now, or a mark under its leader. The
		// label moves off it if any slot allows, as a fresh label would,
		// and stays put otherwise.
		limit, moved = rings, true
	}
	if limit < 0 {
		return slot, true
	}
	if better := l.scan(i, limit, false, l.escapeDir(i), l.testMap()); better >= 0 &&
		(l.scanHits < hits || l.scanHits == hits && (moved || slotRing(better) < slotRing(slot))) {
		return better, true
	}
	return slot, true
}

// fresh picks a slot for label i from the ladder, or -1 when nothing is
// free.
func (l *Layout) fresh(i int) (slot int) {
	rings := l.ringBudget()
	// The crowd around the point decides which way its leader leaves.
	dir0 := l.escapeDir(i)
	if l.softUsed {
		s := l.scan(i, rings, rings == 0, dir0, l.all)
		if s >= 0 && l.scanHits == 0 {
			return s
		}
		// Off every line only with a leader over a mark, or not at all: a
		// slot over a line whose leader is clear of the marks is the better
		// of the two, since a label on a backing still reads as its point's.
		hits := l.scanHits
		if least := l.scanLeast(i, rings, rings == 0); least >= 0 && (s < 0 || l.scanHits < hits) {
			return least
		}
		return s
	}
	return l.scan(i, rings, rings == 0, dir0, l.hard)
}

// scanLeast is the choice of a label that no slot keeps off the soft
// obstacles: of the slots free of everything else, the one whose box covers
// the least of them, and among equals the nearest. A line that clips a
// corner of the text hides little of either; one that runs along it strikes
// the text through and hides itself.
func (l *Layout) scanLeast(i int, maxRing int, diagonals bool) (slot int) {
	slot = -1
	least, leastHits := 0, 0
	try := func(s int) {
		if !l.free(i, s, l.hard, 0) {
			return
		}
		// A leader over another point's mark misleads where a line under
		// the text only hides a little of both: fewer marks first.
		hits := l.candHits
		if slot >= 0 && hits > leastHits {
			return
		}
		// The box is clear in hard, so what is set under it in all is soft.
		bx0, by0, bx1, by1 := l.box()
		bx0, by0, bx1, by1 = max(bx0, 0), max(by0, 0), min(bx1, l.w), min(by1, l.h)
		covered := 0
		for y := by0; y < by1 && (slot < 0 || hits < leastHits || covered < least); y++ {
			covered += spanCount(l.all[y*l.stride:], bx0, bx1)
		}
		if slot < 0 || hits < leastHits || covered < least {
			slot, least, leastHits = s, covered, hits
		}
	}
	if l.homed(i) {
		try(calloutHome)
		try(calloutHomeOpp)
	}
	for s := range calloutAdjacent + maxRing*calloutDirs {
		if s >= calloutStraight && s < calloutAdjacent && !diagonals {
			continue
		}
		try(s)
	}
	l.scanHits = leastHits
	return
}

// testMap is the bitmap a fresh candidate is tested against first: with soft
// obstacles declared, the one that holds them.
func (l *Layout) testMap() []uint64 {
	if l.softUsed {
		return l.all
	}
	return l.hard
}

// scan walks the ladder up to maxRing (0 = the slots beside the point only)
// and returns the slot it settles on, free in bm, or -1. diagonals says the
// label has no ring to go to, here or later.
//
// A label with a place of its own (AddAt) is offered that first, and the
// one opposite. The ladder is the four slots straight beside the point,
// then the leader rings from the shortest out. The four diagonal slots are
// offered only
// where no ring is: a label off a point's corner with nothing joining the
// two reads, in a crowd, as the name of whichever mark is nearest its first
// glyph, and a ring's shortest leader says the same thing unambiguously.
//
// The choice is not the first free slot but the first whose leader keeps
// clear of every other point's mark, on whichever ring that is, since a
// leader through or close beside another point's mark reads as that
// point's. Within a ring ties go to the slot nearest the escape direction.
// Where no ring has such a slot, the one whose leader passes over the
// fewest mark cells is taken, the nearest of equals. scanHits is set to
// what the leader of the returned slot passes over.
func (l *Layout) scan(i int, maxRing int, diagonals bool, dir0 int, bm []uint64) (slot int) {
	l.scanHits = 0
	if l.homed(i) {
		for s := calloutHome; s <= calloutHomeOpp; s++ {
			if l.free(i, s, bm, 0) {
				return s
			}
		}
	}
	beside := calloutStraight
	if diagonals {
		beside = calloutAdjacent
	}
	for s := range beside {
		if l.free(i, s, bm, 0) {
			return s
		}
	}
	best, bestHits := -1, 0
	for ring := 1; ring <= maxRing; ring++ {
		base := calloutAdjacent + (ring-1)*calloutDirs
		// Fan out from the escape direction: it, then its neighbours on
		// alternating sides.
		for k := range calloutDirs {
			j := dir0
			if k&1 == 1 {
				j += (k + 1) / 2
			} else {
				j -= k / 2
			}
			s := base + (j+calloutDirs)%calloutDirs
			if !l.free(i, s, bm, 0) {
				continue
			}
			if l.candHits == 0 {
				return s
			}
			if best < 0 || l.candHits < bestHits {
				best, bestHits = s, l.candHits
			}
		}
	}
	l.scanHits = bestHits
	return best
}

// slotRing is the ring of a slot: 0 beside the point, k for the k-th leader
// ring.
func slotRing(slot int) int {
	if slot < calloutAdjacent || slot >= calloutHome {
		return 0
	}
	return (slot-calloutAdjacent)/calloutDirs + 1
}

// free reports whether label i fits at slot: inside the area, its box clear
// in bm, and its leader clear of every placed label and leader. shrink
// relaxes the box test by that many pixels a side — the tolerance a label
// already holding the slot is given, so a neighbour drifting one pixel under
// a zoom does not evict it.
func (l *Layout) free(i int, slot int, bm []uint64, shrink int) bool {
	l.stats.Tests++
	l.candidate(i, slot)
	if l.candX0 < l.x0 || l.candX1 > l.x1 || l.candY0 < l.y0 || l.candY1 > l.y1 {
		return false
	}
	bx0, by0, bx1, by1 := l.box()
	bx0, by0, bx1, by1 = bx0+shrink, by0+shrink, bx1-shrink, by1-shrink
	bx0, by0, bx1, by1 = max(bx0, 0), max(by0, 0), min(bx1, l.w), min(by1, l.h)
	if bx0 < bx1 && by0 < by1 && !rectFree(bm, l.stride, bx0, by0, bx1, by1) {
		return false
	}
	l.candHits, l.candOver = 0, false
	if l.candLead > 0 {
		// The leader starts inside its own point's halo; those cells are
		// not another point's.
		l.ownX, l.ownY = l.rx(l.ax[i]), l.ry(l.ay[i])
		mr := int(math.Ceil(float64(l.ar[i]))) + calloutPadY
		hr := mr + calloutLeaderClear
		l.ownR2, l.ownMarkR2 = hr*hr, mr*mr
	}
	for k := 1; k < int(l.candLead); k++ {
		if !l.walk(l.rx(l.candLX[k-1]), l.ry(l.candLY[k-1]), l.rx(l.candLX[k]), l.ry(l.candLY[k]), walkOpTestInk) {
			return false
		}
	}
	// A leader may graze another point's clearance where nothing better is
	// free, never run over its mark.
	return !l.candOver
}

// box is the candidate's padded box in raster coordinates, exclusive at the
// far corner.
func (l *Layout) box() (bx0, by0, bx1, by1 int) {
	bx0 = l.rx(l.candX0) - PadX
	by0 = l.ry(l.candY0) - calloutPadY
	bx1 = l.rx(l.candX1) + PadX + 1
	by1 = l.ry(l.candY1) + calloutPadY + 1
	return
}

// textCrossed reports whether a declared obstacle lies under the candidate's
// text itself, the padding around it left aside. A placed label covers no
// mark and no blocked rectangle, so what it can cover is a Segment.
func (l *Layout) textCrossed() bool {
	bx0, by0 := max(l.rx(l.candX0), 0), max(l.ry(l.candY0), 0)
	bx1, by1 := min(l.rx(l.candX1)+1, l.w), min(l.ry(l.candY1)+1, l.h)
	return bx0 < bx1 && by0 < by1 && !rectFree(l.all0, l.stride, bx0, by0, bx1, by1)
}

// commit marks the candidate last computed as placed.
func (l *Layout) commit() {
	bx0, by0, bx1, by1 := l.box()
	bx0, by0, bx1, by1 = max(bx0, 0), max(by0, 0), min(bx1, l.w), min(by1, l.h)
	for y := by0; y < by1; y++ {
		spanSet(l.all[y*l.stride:], bx0, bx1)
		spanSet(l.hard[y*l.stride:], bx0, bx1)
		spanSet(l.ink[y*l.stride:], bx0, bx1)
	}
	for k := 1; k < int(l.candLead); k++ {
		l.walk(l.rx(l.candLX[k-1]), l.ry(l.candLY[k-1]), l.rx(l.candLX[k]), l.ry(l.candLY[k]), walkOpSetInk)
	}
}

// candidate computes label i's geometry at slot into the cand fields: the
// text box, the text anchor and alignment, and the leader.
func (l *Layout) candidate(i int, slot int) {
	px, py, w, h := l.ax[i], l.ay[i], l.lw[i], l.lh[i]
	g := float32(math.Ceil(float64(l.ar[i]))) + l.o.Gap
	l.candLead = 0
	if slot >= calloutHome {
		cx, cy := l.hx[i], l.hy[i]
		if slot == calloutHomeOpp {
			cx, cy = 2*px-cx, 2*py-cy
		}
		l.setBox(cx-w/2, cy-h/2, w, h, 1, 1, cx, cy)
		return
	}
	if slot < calloutAdjacent {
		// Beside the point. The diagonal slots sit closer on each axis than
		// the straight ones do on theirs: the corner of the box is what
		// faces the point, and it is the corner's distance the eye reads.
		d := float32(math.Ceil(float64(g * 0.75)))
		switch slot {
		case 0: // right
			l.setBox(px+g, py-h/2, w, h, 0, 1, px+g, py)
		case 1: // above
			l.setBox(px-w/2, py-g-h, w, h, 1, 2, px, py-g)
		case 2: // below
			l.setBox(px-w/2, py+g, w, h, 1, 0, px, py+g)
		case 3: // left
			l.setBox(px-g-w, py-h/2, w, h, 2, 1, px-g, py)
		case 4: // above right
			l.setBox(px+d, py-d-h, w, h, 0, 2, px+d, py-d)
		case 5: // below right
			l.setBox(px+d, py+d, w, h, 0, 0, px+d, py+d)
		case 6: // above left
			l.setBox(px-d-w, py-d-h, w, h, 2, 2, px-d, py-d)
		default: // below left
			l.setBox(px-d-w, py+d, w, h, 2, 0, px-d, py+d)
		}
		return
	}
	k := slot - calloutAdjacent
	u := calloutUnit[k%calloutDirs]
	length := l.rings[k/calloutDirs] + max(l.ar[i]-calloutRimR, 0)
	// The leader starts clear of the mark and ends at the tip; a label to
	// the side hangs off a short horizontal neck there, one above or below
	// sits centred on the tip.
	start := min(l.ar[i]+2, length/2)
	l.candLX[0], l.candLY[0] = px+u[0]*start, py+u[1]*start
	tx, ty := px+u[0]*length, py+u[1]*length
	l.candLX[1], l.candLY[1] = tx, ty
	switch {
	case u[0] > 0.38:
		l.candLead = 3
		l.candLX[2], l.candLY[2] = tx+calloutNeck, ty
		l.setBox(tx+calloutNeck+calloutNeckGap, ty-h/2, w, h, 0, 1, tx+calloutNeck+calloutNeckGap, ty)
	case u[0] < -0.38:
		l.candLead = 3
		l.candLX[2], l.candLY[2] = tx-calloutNeck, ty
		l.setBox(tx-calloutNeck-calloutNeckGap-w, ty-h/2, w, h, 2, 1, tx-calloutNeck-calloutNeckGap, ty)
	case u[1] < 0:
		l.candLead = 2
		l.setBox(tx-w/2, ty-calloutNeckGap-h, w, h, 1, 2, tx, ty-calloutNeckGap)
	default:
		l.candLead = 2
		l.setBox(tx-w/2, ty+calloutNeckGap, w, h, 1, 0, tx, ty+calloutNeckGap)
	}
}

func (l *Layout) setBox(x, y, w, h float32, ah, av uint8, tx, ty float32) {
	l.candX0, l.candY0, l.candX1, l.candY1 = x, y, x+w, y+h
	l.candAH, l.candAV = ah, av
	l.candTX, l.candTY = tx, ty
}

// escapeDir is the leader direction that leads label i away from the points
// around it: opposite the centroid of the marks in the neighbouring crowd
// cells. Leaders that leave a cluster outward fan apart instead of crossing.
// A point with nothing around it gets the up-right diagonal, the direction
// a callout is conventionally drawn in.
func (l *Layout) escapeDir(i int) (dir int) {
	cx, cy := l.rx(l.ax[i]), l.ry(l.ay[i])
	gx := floorDiv(cx+l.offX, calloutCell) - l.cellOffX
	gy := floorDiv(cy+l.offY, calloutCell) - l.cellOffY
	var n, sx, sy float32
	for dy := -1; dy <= 1; dy++ {
		y := gy + dy
		if y < 0 || y >= l.cellH {
			continue
		}
		for dx := -1; dx <= 1; dx++ {
			x := gx + dx
			if x < 0 || x >= l.cellW {
				continue
			}
			ci := y*l.cellW + x
			n += l.cellN[ci]
			sx += l.cellSX[ci]
			sy += l.cellSY[ci]
		}
	}
	const upRight = calloutDirs / 8
	if n < 2 {
		return upRight
	}
	vx, vy := float32(cx)-sx/n, float32(cy)-sy/n
	if vx*vx+vy*vy < 4 {
		return upRight // at the crowd's centre no direction leads out
	}
	a := math.Atan2(float64(-vy), float64(vx))
	dir = int(math.Round(a/(2*math.Pi/calloutDirs))) % calloutDirs
	if dir < 0 {
		dir += calloutDirs
	}
	return
}

func (l *Layout) cellAt(cx, cy int) int {
	gx := floorDiv(cx+l.offX, calloutCell) - l.cellOffX
	gy := floorDiv(cy+l.offY, calloutCell) - l.cellOffY
	gx = min(max(gx, 0), l.cellW-1)
	gy = min(max(gy, 0), l.cellH-1)
	return gy*l.cellW + gx
}

func (l *Layout) recall(key uint32) (slot int) {
	if int(key) >= len(l.memo) {
		return -1
	}
	return int(l.memo[key]) - 1
}

func (l *Layout) remember(key uint32, slot int) {
	if key >= calloutMaxKey {
		return
	}
	if int(key) >= len(l.memo) {
		if slot < 0 {
			return
		}
		grown := make([]uint8, max(int(key)+1, 2*len(l.memo)))
		copy(grown, l.memo)
		l.memo = grown
	}
	l.memo[key] = uint8(slot + 1)
}

// rx and ry rasterise a canvas-pixel coordinate. The rounding is of the
// offset to the reference point, which a pan does not change.
func (l *Layout) rx(px float32) int {
	return roundPx(px-l.refX) - l.offX
}

func (l *Layout) ry(py float32) int {
	return roundPx(py-l.refY) - l.offY
}

// roundPx rounds to the nearest integer, halves up. It is math.Round's job
// done with one truncation, which is most of what a candidate test costs;
// the bias keeps the truncated value positive for any offset a plot has.
func roundPx(v float32) int {
	const bias = 1 << 24
	return int(float64(v)+(bias+0.5)) - bias
}

type walkOpE uint8

const (
	walkOpTestInk walkOpE = iota
	walkOpSetInk
	walkOpSetSoft
)

// walk visits every raster cell the segment passes through, moving one cell
// along one axis at a time. The path is 4-connected, and that is the point:
// two such paths that cross share a cell, so a leader tested against the
// leaders already drawn cannot slip between their pixels diagonally. For
// walkOpTestInk the result is whether every cell was free of placed labels and
// leaders, and the cells of other points' halos passed on the way are added
// to candHits.
func (l *Layout) walk(x0, y0, x1, y1 int, op walkOpE) bool {
	dx, dy := x1-x0, y1-y0
	sx, sy := 1, 1
	if dx < 0 {
		dx, sx = -dx, -1
	}
	if dy < 0 {
		dy, sy = -dy, -1
	}
	err := dx - dy
	x, y := x0, y0
	for n := dx + dy; ; n-- {
		if x >= 0 && x < l.w && y >= 0 && y < l.h {
			wi, bit := y*l.stride+x>>6, uint64(1)<<(x&63)
			switch op {
			case walkOpTestInk:
				if l.ink[wi]&bit != 0 {
					return false
				}
				// Clear of ink, a cell set in hard is a mark's. Cells of
				// the leader's own point are not counted: of its mark,
				// and of the clearance around it, which a neighbour's
				// clearance may reach into. A leader over another mark is
				// refused (free); one through the clearance counts it.
				if l.halo[wi]&bit != 0 {
					d2 := (x-l.ownX)*(x-l.ownX) + (y-l.ownY)*(y-l.ownY)
					if l.hard[wi]&bit != 0 {
						if d2 > l.ownMarkR2 {
							l.candOver = true
						}
					} else if d2 > l.ownR2 {
						l.candHits++
					}
				}
			case walkOpSetInk:
				l.ink[wi] |= bit
				l.hard[wi] |= bit
				l.all[wi] |= bit
			default:
				l.all[wi] |= bit
			}
		}
		if n == 0 {
			return true
		}
		if err > 0 {
			x += sx
			err -= 2 * dy
		} else {
			y += sy
			err += 2 * dx
		}
	}
}

// rectFree reports whether no bit is set in [x0, x1)×[y0, y1). The caller
// has clipped the rectangle to the raster and it is not empty.
func rectFree(bm []uint64, stride int, x0, y0, x1, y1 int) bool {
	w0, w1 := x0>>6, (x1-1)>>6
	m0 := ^uint64(0) << (x0 & 63)
	m1 := ^uint64(0) >> (63 - (x1-1)&63)
	if w0 == w1 {
		m := m0 & m1
		for y := y0; y < y1; y++ {
			if bm[y*stride+w0]&m != 0 {
				return false
			}
		}
		return true
	}
	for y := y0; y < y1; y++ {
		row := bm[y*stride : y*stride+stride]
		if row[w0]&m0 != 0 || row[w1]&m1 != 0 {
			return false
		}
		for k := w0 + 1; k < w1; k++ {
			if row[k] != 0 {
				return false
			}
		}
	}
	return true
}

// spanCount counts the set bits in [x0, x1) of one row; x0 < x1, both inside
// the row.
func spanCount(row []uint64, x0, x1 int) (n int) {
	w0, w1 := x0>>6, (x1-1)>>6
	m0 := ^uint64(0) << (x0 & 63)
	m1 := ^uint64(0) >> (63 - (x1-1)&63)
	if w0 == w1 {
		return bits.OnesCount64(row[w0] & m0 & m1)
	}
	n = bits.OnesCount64(row[w0]&m0) + bits.OnesCount64(row[w1]&m1)
	for k := w0 + 1; k < w1; k++ {
		n += bits.OnesCount64(row[k])
	}
	return
}

// spanSet sets the bits [x0, x1) of one row; x0 < x1, both inside the row.
func spanSet(row []uint64, x0, x1 int) {
	w0, w1 := x0>>6, (x1-1)>>6
	m0 := ^uint64(0) << (x0 & 63)
	m1 := ^uint64(0) >> (63 - (x1-1)&63)
	if w0 == w1 {
		row[w0] |= m0 & m1
		return
	}
	row[w0] |= m0
	for k := w0 + 1; k < w1; k++ {
		row[k] = ^uint64(0)
	}
	row[w1] |= m1
}

func resizeSlots(s []int32, n int) []int32 {
	if cap(s) >= n {
		return s[:n]
	}
	return make([]int32, n)
}

func resizeBytes(s []uint8, n int) []uint8 {
	if cap(s) >= n {
		return s[:n]
	}
	return make([]uint8, n)
}

func resizeWords(s []uint64, n int) []uint64 {
	if cap(s) >= n {
		s = s[:n]
		clear(s)
		return s
	}
	return make([]uint64, n)
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// clipSegment clips a segment to the rectangle (Liang–Barsky); ok is false
// when no part of it is inside.
func clipSegment(ax, ay, bx, by, x0, y0, x1, y1 float32) (cax, cay, cbx, cby float32, ok bool) {
	t0, t1 := float32(0), float32(1)
	dx, dy := bx-ax, by-ay
	clip := func(p, q float32) bool {
		if p == 0 {
			return q >= 0
		}
		r := q / p
		if p < 0 {
			if r > t1 {
				return false
			}
			t0 = max(t0, r)
		} else {
			if r < t0 {
				return false
			}
			t1 = min(t1, r)
		}
		return true
	}
	if !clip(-dx, ax-x0) || !clip(dx, x1-ax) || !clip(-dy, ay-y0) || !clip(dy, y1-ay) {
		return 0, 0, 0, 0, false
	}
	return ax + t0*dx, ay + t0*dy, ax + t1*dx, ay + t1*dy, true
}

func resize32(s []float32, n int) []float32 {
	if cap(s) >= n {
		return s[:n]
	}
	return make([]float32, n)
}
