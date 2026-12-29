package pointlabel

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"
)

// A plot area the tests lay out in, and the size of a label line.
const (
	ctX0, ctY0 = float32(60), float32(20)
	ctW, ctH   = float32(800), float32(450)
	ctLabelH   = float32(12.5)
	ctMarkR    = float32(2.5)
	// ctGlyphW is a glyph's advance at the size the labels are sized for.
	ctGlyphW = float32(10.5 * 0.62)
)

// calloutScene is a set of points in pixels, of which lab are labelled, in
// priority order, with the widths of their labels.
type calloutScene struct {
	px, py []float32
	lab    []int
	w      []float32
}

// crowdScene scatters n points over the area — evenly, or in five clumps —
// and labels the first nLab of a shuffle with labels of 4 to 14 glyphs.
func crowdScene(seed uint64, n int, nLab int, clumps bool) (s calloutScene) {
	r := rand.New(rand.NewPCG(seed, 99))
	var cx, cy, sd [5]float64
	for i := range cx {
		cx[i], cy[i], sd[i] = 0.15+0.7*r.Float64(), 0.15+0.7*r.Float64(), 0.02+0.05*r.Float64()
	}
	for range n {
		x, y := r.Float64(), r.Float64()
		if clumps {
			k := r.IntN(len(cx))
			x, y = cx[k]+r.NormFloat64()*sd[k], cy[k]+r.NormFloat64()*sd[k]*1.6
		}
		s.px = append(s.px, ctX0+float32(x)*ctW)
		s.py = append(s.py, ctY0+float32(y)*ctH)
	}
	for _, i := range r.Perm(n)[:nLab] {
		s.lab = append(s.lab, i)
		s.w = append(s.w, float32(4+r.IntN(11))*ctGlyphW)
	}
	return
}

// solveScene runs one solve of s shifted by (dx, dy) — the area stays, the
// data moves, as under a pan — and returns the placement of each label, by
// its position in s.lab; ok is false for a label left out.
func solveScene(l *Layout, s *calloutScene, dx, dy float32) (place []Placement, ok []bool) {
	// The first point stands in for "a point fixed in the data".
	l.Begin(ctX0, ctY0, ctX0+ctW, ctY0+ctH, s.px[0]+dx, s.py[0]+dy)
	for i := range s.px {
		l.Mark(s.px[i]+dx, s.py[i]+dy, ctMarkR)
	}
	for li, i := range s.lab {
		l.Add(uint32(li), s.px[i]+dx, s.py[i]+dy, ctMarkR, s.w[li], ctLabelH)
	}
	place = make([]Placement, len(s.lab))
	ok = make([]bool, len(s.lab))
	for _, p := range l.Solve() {
		place[p.Index], ok[p.Index] = p, true
	}
	return
}

type ctBox struct{ x0, y0, x1, y1 float32 }

func boxOf(p Placement, w float32) ctBox {
	x0 := p.X - float32(p.AnchorH)*w/2
	y0 := p.Y - float32(p.AnchorV)*ctLabelH/2
	return ctBox{x0, y0, x0 + w, y0 + ctLabelH}
}

func (b ctBox) overlaps(o ctBox) bool {
	return b.x0 < o.x1 && o.x0 < b.x1 && b.y0 < o.y1 && o.y0 < b.y1
}

// segmentsCross reports a proper crossing of two segments.
func segmentsCross(ax, ay, bx, by, cx, cy, dx, dy float32) bool {
	side := func(px, py, qx, qy, rx, ry float32) float32 { return (qx-px)*(ry-py) - (qy-py)*(rx-px) }
	d1, d2 := side(cx, cy, dx, dy, ax, ay), side(cx, cy, dx, dy, bx, by)
	d3, d4 := side(ax, ay, bx, by, cx, cy), side(ax, ay, bx, by, dx, dy)
	return d1*d2 < 0 && d3*d4 < 0
}

// pointSegmentDist is the distance from (px, py) to the segment a–b.
func pointSegmentDist(px, py, ax, ay, bx, by float32) float32 {
	dx, dy := bx-ax, by-ay
	t := float32(0)
	if l2 := dx*dx + dy*dy; l2 > 0 {
		t = min(max(((px-ax)*dx+(py-ay)*dy)/l2, 0), 1)
	}
	return float32(math.Hypot(float64(px-ax-t*dx), float64(py-ay-t*dy)))
}

// checkCallouts asserts what every layout must hold, from the placements
// alone — nothing here reads the layout's bitmaps, so a wrong mask cannot
// vouch for itself: labels inside the area, off each other, off every mark,
// and no leader crossing another leader, running through another label or
// over the mark of a point other than its own.
func checkCallouts(t require.TestingT, s *calloutScene, dx, dy float32, place []Placement, ok []bool) {
	boxes := make([]ctBox, len(place))
	for li := range place {
		if !ok[li] {
			continue
		}
		b := boxOf(place[li], s.w[li])
		boxes[li] = b
		require.Truef(t, b.x0 >= ctX0-0.01 && b.x1 <= ctX0+ctW+0.01 && b.y0 >= ctY0-0.01 && b.y1 <= ctY0+ctH+0.01,
			"label %d at %+v leaves the area", li, b)
		for i := range s.px {
			mx, my := s.px[i]+dx, s.py[i]+dy
			require.Falsef(t, mx+ctMarkR > b.x0 && mx-ctMarkR < b.x1 && my+ctMarkR > b.y0 && my-ctMarkR < b.y1,
				"label %d at %+v covers the mark of point %d at (%.1f, %.1f)", li, b, i, mx, my)
		}
	}
	for a := range place {
		if !ok[a] {
			continue
		}
		pa := place[a]
		own := s.lab[a]
		for k := 1; k < int(pa.Leader); k++ {
			for i := range s.px {
				// A mark that overlaps the label's own is drawn as one with
				// it, and a leader leaves both.
				ox, oy := s.px[i]-s.px[own], s.py[i]-s.py[own]
				if ox*ox+oy*oy < 4*ctMarkR*ctMarkR {
					continue
				}
				d := pointSegmentDist(s.px[i]+dx, s.py[i]+dy, pa.LX[k-1], pa.LY[k-1], pa.LX[k], pa.LY[k])
				require.Falsef(t, d < ctMarkR, "the leader of label %d runs over the mark of point %d (%.1f px from its centre)", a, i, d)
			}
		}
		for b := range place {
			if b == a || !ok[b] {
				continue
			}
			pb := place[b]
			if b > a {
				require.Falsef(t, boxes[a].overlaps(boxes[b]), "labels %d and %d overlap: %+v, %+v", a, b, boxes[a], boxes[b])
			}
			for k := 1; k < int(pa.Leader); k++ {
				_, _, _, _, through := clipSegment(pa.LX[k-1], pa.LY[k-1], pa.LX[k], pa.LY[k],
					boxes[b].x0, boxes[b].y0, boxes[b].x1, boxes[b].y1)
				require.Falsef(t, through, "the leader of label %d runs through label %d", a, b)
				for q := 1; b > a && q < int(pb.Leader); q++ {
					require.Falsef(t, segmentsCross(pa.LX[k-1], pa.LY[k-1], pa.LX[k], pa.LY[k],
						pb.LX[q-1], pb.LY[q-1], pb.LX[q], pb.LY[q]),
						"the leaders of labels %d and %d cross", a, b)
				}
			}
		}
	}
}

func TestCalloutALoneLabelSitsRightOfItsPoint(t *testing.T) {
	// The uncrowded case must not look different for having a placer behind
	// it: right of the point, vertically centred, no leader.
	l := &Layout{}
	l.Begin(0, 0, 400, 300, 0, 0)
	l.Mark(100, 100, 3)
	l.Add(0, 100, 100, 3, 50, ctLabelH)
	place := l.Solve()
	require.Len(t, place, 1)
	p := place[0]
	assert.Zero(t, p.Leader)
	assert.Equal(t, uint8(0), p.AnchorH, "the text starts at its anchor")
	assert.Equal(t, uint8(1), p.AnchorV, "and is centred on the point's height")
	assert.InDelta(t, 100+3+calloutMinGap, p.X, 1e-3, "at the mark's edge plus the gap")
	assert.InDelta(t, 100, p.Y, 1e-3)
	assert.Equal(t, Stats{Labels: 1, Placed: 1, Tests: 1}, l.Stats())
}

func TestCalloutOwnMarkNeverBlocksTheSlotBesideIt(t *testing.T) {
	// Whatever fraction of a pixel a point sits at, and whatever its mark's
	// radius, a point alone gets the slot to its right: the rounding of the
	// mark and of the box must not meet.
	for _, r := range []float32{0, 1, 2.5, 3, 4.4, 7} {
		for f := float32(0); f < 1; f += 0.0625 {
			l := &Layout{}
			l.Begin(0, 0, 400, 300, 0, 0)
			l.Mark(100+f, 100-f, r)
			l.Add(0, 100+f, 100-f, r, 50, ctLabelH)
			place := l.Solve()
			require.Len(t, place, 1)
			require.Truef(t, place[0].Leader == 0 && place[0].AnchorH == 0 && place[0].AnchorV == 1,
				"radius %v, fraction %v: %+v", r, f, place[0])
		}
	}
}

func TestCalloutAtTheRightEdgeGoesElsewhere(t *testing.T) {
	l := &Layout{}
	l.Begin(0, 0, 400, 300, 0, 0)
	l.Mark(390, 150, 3)
	l.Add(0, 390, 150, 3, 50, ctLabelH)
	place := l.Solve()
	require.Len(t, place, 1)
	b := boxOf(place[0], 50)
	assert.LessOrEqual(t, b.x1, float32(400), "a label is never cut by the area's edge")
	assert.Zero(t, place[0].Leader, "another slot beside the point is nearer than any leader")
}

func TestCalloutBoxedInPointGetsALeader(t *testing.T) {
	// A point inside a ring of marks has no slot beside it; its label has
	// to leave the ring on a leader, through a gap between two marks.
	s := calloutScene{px: []float32{400}, py: []float32{240}}
	for k := range 8 {
		a := float64(k) * math.Pi / 4
		s.px = append(s.px, 400+float32(14*math.Cos(a)))
		s.py = append(s.py, 240+float32(14*math.Sin(a)))
	}
	s.lab, s.w = []int{0}, []float32{60}
	l := &Layout{}
	place, ok := solveScene(l, &s, 0, 0)
	require.True(t, ok[0], "there is free space outside the ring")
	assert.GreaterOrEqual(t, place[0].Leader, uint8(2), "and only a leader reaches it")
	checkCallouts(t, &s, 0, 0, place, ok)

	// With leaders off the same label has nowhere to go.
	l = &Layout{Opts: Options{LeaderMax: -1}}
	_, ok = solveScene(l, &s, 0, 0)
	assert.False(t, ok[0])
	assert.Equal(t, int32(calloutAdjacent), l.Stats().Tests, "it tried the eight slots beside the point and stopped")
}

func TestCalloutALeaderNeverRunsOverAnotherPoint(t *testing.T) {
	// A point in the middle of a block of marks too tight for a leader to
	// pass between them: every way out runs over a neighbour, and a leader
	// over a point reads as that point's. The label is left out rather than
	// drawn there.
	s := calloutScene{}
	for gy := -4; gy <= 4; gy++ {
		for gx := -8; gx <= 8; gx++ {
			s.px = append(s.px, 400+float32(gx)*9)
			s.py = append(s.py, 240+float32(gy)*9)
		}
	}
	s.lab, s.w = []int{4*17 + 8}, []float32{60}
	l := &Layout{}
	_, ok := solveScene(l, &s, 0, 0)
	assert.False(t, ok[0])
	assert.Equal(t, int32(1), l.Stats().Left)
}

func TestCalloutALeaderKeepsClearOfANeighbour(t *testing.T) {
	// Two labelled points side by side, closer than a label's gap, and a
	// wall of marks above and below them. Each label has to leave on a
	// leader; the way out past the other point is the shortest, and is the
	// one not to take, since that leader would run over the other mark.
	s := calloutScene{px: []float32{400, 405}, py: []float32{240, 240}, lab: []int{0, 1}, w: []float32{40, 40}}
	for x := float32(370); x <= 435; x += 13 {
		s.px = append(s.px, x, x)
		s.py = append(s.py, 225, 255)
	}
	l := &Layout{}
	place, ok := solveScene(l, &s, 0, 0)
	require.True(t, ok[0] && ok[1], "both have a way out away from the other")
	checkCallouts(t, &s, 0, 0, place, ok)
	assert.Less(t, place[0].X, float32(400), "the left one leaves to the left")
	assert.Greater(t, place[1].X, float32(405), "the right one to the right")
}

// boxedInPair is two labelled points where the second has one slot only —
// left of its point, the rest is blocked or outside — and the first, taking
// its first choice, covers it.
func boxedInPair(l *Layout) {
	l.Begin(0, 0, 300, 100, 0, 0)
	l.Block(200, 0, 300, 38)
	l.Block(200, 62, 300, 100)
	l.Block(245, 0, 300, 100)
	l.Mark(100, 50, ctMarkR)
	l.Mark(240, 50, ctMarkR)
	l.Add(0, 100, 50, ctMarkR, 70, 14)
	l.Add(1, 240, 50, ctMarkR, 70, 14)
}

func TestCalloutALabelLeftOutGoesFirstOnTheNextTry(t *testing.T) {
	// One pass in priority order: the first label sits right of its point,
	// where the second's only slot is, and the second is left out.
	one := &Layout{Opts: Options{LeaderMax: -1}, Hand: HandOn}
	boxedInPair(one)
	place := one.Solve()
	require.Len(t, place, 1)
	assert.EqualValues(t, 0, place[0].Index)
	assert.True(t, place[0].AnchorH == 0 && place[0].AnchorV == 1, "right of its point")
	assert.EqualValues(t, 1, one.Stats().Left)

	// With nobody's hand on the view the solve tries again with the
	// left-out label first: it takes its slot, and the first label, which
	// has others, goes round it.
	l := &Layout{Opts: Options{LeaderMax: -1}}
	boxedInPair(l)
	place = slices.Clone(l.Solve())
	require.Len(t, place, 2)
	assert.Zero(t, l.Stats().Left)
	assert.False(t, place[0].AnchorH == 0 && place[0].AnchorV == 1, "the first label made room")
	assert.True(t, place[1].AnchorH == 2 && place[1].AnchorV == 1, "the second is left of its point")
	assert.False(t, boxOf(place[0], 70).overlaps(boxOf(place[1], 70)))

	// The same inputs again, in any state of the hand, give the same
	// layout: every label fits where it is remembered.
	for _, hand := range []HandE{HandOff, HandOn, HandLetGo} {
		l.Hand = hand
		boxedInPair(l)
		assert.Equal(t, place, l.Solve(), "hand %d", hand)
	}
}

func TestCalloutTheHandDecidesWhoGivesWay(t *testing.T) {
	// The one-pass layout is on screen and remembered. While the hand is
	// on the view the first label keeps its slot and the second waits.
	l := &Layout{Opts: Options{LeaderMax: -1}, Hand: HandOn}
	boxedInPair(l)
	held := slices.Clone(l.Solve())
	require.Len(t, held, 1)
	boxedInPair(l)
	assert.Equal(t, held, l.Solve())

	// The hand lets go: the left-out label gets its turn, since that places
	// both.
	l.Hand = HandLetGo
	boxedInPair(l)
	assert.Len(t, l.Solve(), 2)
	assert.Zero(t, l.Stats().Left)

	// Where giving way places no more labels, the layout stays as it was:
	// a third point's label has no slot at all here, and the two on screen
	// do not move for it.
	both := &Layout{Opts: Options{LeaderMax: -1}}
	crowded := func() {
		boxedInPair(both)
		both.Block(0, 0, 40, 100)
		both.Mark(20, 50, ctMarkR)
		both.Add(2, 20, 50, ctMarkR, 70, 14)
	}
	crowded()
	before := slices.Clone(both.Solve())
	require.Len(t, before, 2)
	require.EqualValues(t, 1, both.Stats().Left)
	both.Hand = HandLetGo
	crowded()
	assert.Equal(t, before, both.Solve())

	// NoMemory: the hand is not asked, every solve tries again.
	nm := &Layout{Opts: Options{LeaderMax: -1, NoMemory: true}, Hand: HandOn}
	boxedInPair(nm)
	assert.Len(t, nm.Solve(), 2)
}

func TestCalloutAFullAreaIsNotTriedAgain(t *testing.T) {
	// Far more labels than room. Taking the left-out first would trade one
	// set of labels for another of the same size, so the solve stops at
	// the pass in priority order: its work is that of one pass.
	s := crowdScene(5, 400, 400, true)
	one := &Layout{Hand: HandOn}
	onePass, _ := solveScene(one, &s, 0, 0)
	l := &Layout{}
	place, ok := solveScene(l, &s, 0, 0)
	require.Greater(t, l.Stats().Left*calloutCrowded, l.Stats().Placed)
	require.Greater(t, l.Stats().Left, int32(calloutFew))
	assert.Equal(t, onePass, place)
	assert.Equal(t, one.Stats().Tests, l.Stats().Tests)
	checkCallouts(t, &s, 0, 0, place, ok)
}

func TestCalloutAPointOnTheEdgeIsLabelled(t *testing.T) {
	// A point on the area's edge projects a rounding error to either side
	// of it; its mark is drawn, so its label is placed.
	l := &Layout{}
	l.Begin(0, 0, 400, 300, 0, 0)
	l.Mark(200, -0.3, 3)
	l.Mark(400.3, 150, 3)
	l.Mark(200, 302, 3)
	l.Add(0, 200, -0.3, 3, 50, ctLabelH)
	l.Add(1, 400.3, 150, 3, 50, ctLabelH)
	l.Add(2, 200, 302, 3, 50, ctLabelH) // outside: not offered
	place := l.Solve()
	require.Len(t, place, 2)
	for _, pl := range place {
		b := boxOf(pl, 50)
		assert.True(t, b.x0 >= 0 && b.y0 >= 0 && b.x1 <= 400 && b.y1 <= 300, "%+v", b)
	}
	assert.Zero(t, l.Stats().Left, "the point outside the area is not counted as left out")
}

func TestCalloutInvariantsInCrowds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		n, nLab int
		clumps  bool
	}{
		{"sparse", 60, 60, false},
		{"even", 300, 300, false},
		{"clumps", 200, 200, true},
		{"few labels among many marks", 3000, 150, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := crowdScene(7, tc.n, tc.nLab, tc.clumps)
			l := &Layout{}
			place, ok := solveScene(l, &s, 0, 0)
			checkCallouts(t, &s, 0, 0, place, ok)
			st := l.Stats()
			assert.Positive(t, st.Placed)
			// What the leaders are for: more labels placed than the slots
			// beside the points alone give.
			beside := &Layout{Opts: Options{LeaderMax: -1}}
			place, ok = solveScene(beside, &s, 0, 0)
			checkCallouts(t, &s, 0, 0, place, ok)
			assert.Greater(t, st.Placed, beside.Stats().Placed)
			assert.Zero(t, beside.Stats().Led)
		})
	}
}

func TestCalloutInvariantsProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 120).Draw(t, "n")
		s := calloutScene{}
		for i := range n {
			s.px = append(s.px, ctX0+float32(rapid.Float64Range(-20, float64(ctW)+20).Draw(t, "x")))
			s.py = append(s.py, ctY0+float32(rapid.Float64Range(-20, float64(ctH)+20).Draw(t, "y")))
			if rapid.Bool().Draw(t, "labelled") {
				s.lab = append(s.lab, i)
				s.w = append(s.w, float32(rapid.Float64Range(6, 160).Draw(t, "w")))
			}
		}
		l := &Layout{Opts: Options{LeaderMax: float32(rapid.SampledFrom([]float64{-1, 20, 80, 200}).Draw(t, "leaderMax"))}}
		// Two solves, the second with the first's slots remembered and the
		// data moved: the remembered path has to hold the same invariants.
		place, ok := solveScene(l, &s, 0, 0)
		checkCallouts(t, &s, 0, 0, place, ok)
		dx := float32(rapid.Float64Range(-30, 30).Draw(t, "dx"))
		place, ok = solveScene(l, &s, dx, dx/2)
		checkCallouts(t, &s, dx, dx/2, place, ok)
	})
}

func TestCalloutAPanMovesNoLabel(t *testing.T) {
	// Points well inside the area, so no label meets its edge; then a pan by
	// any amount — whole pixels or not — has to leave every label at the same
	// offset from its point. Each solve starts without memory: this is the
	// rasterisation being pan-invariant, not the slots being remembered.
	s := crowdScene(11, 160, 160, true)
	for i := range s.px {
		s.px[i] = ctX0 + ctW/2 + (s.px[i]-ctX0-ctW/2)*0.45
		s.py[i] = ctY0 + ctH/2 + (s.py[i]-ctY0-ctH/2)*0.45
	}
	l := &Layout{}
	base, baseOk := solveScene(l, &s, 0, 0)
	for _, d := range [][2]float32{{0.37, 0}, {1, 1}, {-13.61, 7.25}, {40.5, -22.49}} {
		l.Forget()
		place, ok := solveScene(l, &s, d[0], d[1])
		require.Equal(t, baseOk, ok, "pan by %v", d)
		for li := range place {
			if !ok[li] {
				continue
			}
			assert.InDeltaf(t, base[li].X, place[li].X-d[0], 1e-2, "label %d, pan by %v", li, d)
			assert.InDeltaf(t, base[li].Y, place[li].Y-d[1], 1e-2, "label %d, pan by %v", li, d)
			assert.Equal(t, base[li].Leader, place[li].Leader)
		}
	}
}

func TestCalloutALabelOnScreenKeepsItsPlace(t *testing.T) {
	// B is alone and takes the slot right of its point. Then A appears, of
	// higher priority, up and to the right, where its own right-hand slot
	// would run over B's label. B was on screen first: it stays, and A goes
	// elsewhere.
	const bx, by = float32(200), float32(150)
	const ax, ay = bx + 20, by - 13
	run := func(l *Layout, withA bool) (a, b Placement) {
		l.Begin(0, 0, 400, 300, 0, 0)
		l.Mark(bx, by, 3)
		if withA {
			l.Mark(ax, ay, 3)
			l.Add(0, ax, ay, 3, 60, ctLabelH)
		}
		l.Add(1, bx, by, 3, 60, ctLabelH)
		for _, p := range l.Solve() {
			if withA && p.Index == 0 {
				a = p
			} else {
				b = p
			}
		}
		return
	}
	l := &Layout{}
	_, alone := run(l, false)
	a, b := run(l, true)
	assert.Equal(t, alone.X, b.X, "B did not move")
	assert.Equal(t, alone.Y, b.Y)
	assert.False(t, a.AnchorH == 0 && a.AnchorV == 1, "A did not get the slot right of its point")

	// Without the memory priority alone decides: A takes its first choice,
	// and it is B that has to go elsewhere.
	l.Forget()
	a, b = run(l, true)
	assert.True(t, a.AnchorH == 0 && a.AnchorV == 1)
	assert.False(t, b.AnchorH == 0 && b.AnchorV == 1)

	// NoMemory is that on every solve.
	l = &Layout{Opts: Options{NoMemory: true}}
	run(l, false)
	a, b = run(l, true)
	assert.True(t, a.AnchorH == 0 && a.AnchorV == 1)
	assert.False(t, b.AnchorH == 0 && b.AnchorV == 1)
}

func TestCalloutSolveIsRepeatable(t *testing.T) {
	s := crowdScene(3, 250, 250, true)
	l := &Layout{}
	first, firstOk := solveScene(l, &s, 0, 0)
	// With the slots remembered, the same view gives the same picture…
	again, againOk := solveScene(l, &s, 0, 0)
	assert.Equal(t, firstOk, againOk)
	assert.Equal(t, first, again)
	// …and so does a fresh layout.
	fresh, freshOk := solveScene(&Layout{}, &s, 0, 0)
	assert.Equal(t, firstOk, freshOk)
	assert.Equal(t, first, fresh)
}

func TestCalloutBudgetBoundsTheWork(t *testing.T) {
	s := crowdScene(5, 2000, 2000, false)
	l := &Layout{Opts: Options{Budget: 5000}}
	place, ok := solveScene(l, &s, 0, 0)
	checkCallouts(t, &s, 0, 0, place, ok)
	st := l.Stats()
	assert.True(t, st.Capped)
	// Past the budget a label costs the slots beside its point, so the
	// overshoot is one label's full ladder at most plus those.
	ladder := int32(calloutAdjacent + calloutMaxRings*calloutDirs)
	assert.LessOrEqual(t, st.Tests, int32(5000)+ladder+int32(len(s.lab))*calloutAdjacent)
}

func TestCalloutStaysOffAStrokeWhileItCan(t *testing.T) {
	// A point on a horizontal line: the slot to its right lies on the line,
	// the one above does not.
	solve := func(strokes func(l *Layout)) Placement {
		l := &Layout{}
		l.Begin(0, 0, 400, 300, 0, 0)
		strokes(l)
		l.Add(0, 200, 150, 0, 60, ctLabelH)
		place := l.Solve()
		require.Len(t, place, 1, "a stroke never costs a label its place")
		return place[0]
	}
	p := solve(func(l *Layout) { l.Segment(0, 150, 400, 150) })
	b := boxOf(p, 60)
	assert.False(t, b.y0 < 150 && b.y1 > 150, "the label is off the line: %+v", b)
	assert.Zero(t, p.Leader, "and beside its point, above or below")
	assert.False(t, p.Crossed)

	// Lines everywhere: no slot is off them, and the label is drawn across
	// one rather than left out.
	p = solve(func(l *Layout) {
		for y := float32(0); y <= 300; y += 6 {
			l.Segment(0, y, 400, y)
		}
	})
	assert.True(t, p.Crossed, "and says that it is")
}

func TestCalloutHoldKeepsALabelWhereItIsWhileItsSlotIsFree(t *testing.T) {
	// The picture is moving of its own accord: a line comes to run under a
	// label, and under Hold the label stays where it is, since the next
	// frame may take the line away again.
	l := &Layout{}
	solve := func(stroke, blocked bool) []Placement {
		l.Begin(0, 0, 400, 300, 0, 0)
		if stroke {
			l.Segment(0, 150, 400, 150)
		}
		if blocked {
			l.Mark(230, 150, ctMarkR)
		}
		l.Add(0, 200, 150, 0, 60, ctLabelH)
		return l.Solve()
	}
	first := solve(false, false)
	require.Len(t, first, 1)
	require.True(t, first[0].AnchorH == 0 && first[0].AnchorV == 1, "right of its point")
	at := first[0]

	l.Hold = true
	p := solve(true, false)
	require.Len(t, p, 1)
	assert.True(t, p[0].Crossed, "the line runs under it")
	p[0].Crossed = false
	assert.Equal(t, at, p[0], "and it has not moved")

	// A mark in the slot is another matter: the label gives way.
	p = solve(false, true)
	require.Len(t, p, 1)
	assert.False(t, p[0].AnchorH == 0 && p[0].AnchorV == 1, "no longer right of its point: %+v", p[0])

	// At rest, without Hold, a label on a line leaves it.
	l = &Layout{}
	solve(false, false)
	p = solve(true, false)
	require.Len(t, p, 1)
	assert.False(t, p[0].Crossed)
}

func TestCalloutLeadersOfALargeMarkStartAtItsRim(t *testing.T) {
	// A point shut in on all four sides, so its label goes on a leader. For
	// a small mark the leader's length is the ring's; a large mark — a
	// graph's node — has the same length of leader outside its disc.
	tip := func(r float32) (length float32) {
		l := &Layout{}
		l.Begin(0, 0, 600, 600, 0, 0)
		l.Mark(300, 300, r)
		// A mark in each of the four places beside it.
		g := r + 4
		l.Mark(300+g+10, 300, ctMarkR)
		l.Mark(300-g-10, 300, ctMarkR)
		l.Mark(300, 300-g-6, ctMarkR)
		l.Mark(300, 300+g+6, ctMarkR)
		l.Add(0, 300, 300, r, 60, ctLabelH)
		place := l.Solve()
		require.Len(t, place, 1)
		require.GreaterOrEqual(t, place[0].Leader, uint8(2), "radius %v: on a leader", r)
		return float32(math.Hypot(float64(place[0].LX[1]-300), float64(place[0].LY[1]-300)))
	}
	small, large := tip(ctMarkR), tip(40)
	t.Logf("leader tip: %.1f px from a small mark's point, %.1f px from a large one's", small, large)
	assert.Greater(t, large, float32(40), "the leader of a large mark ends outside it")
	assert.Less(t, small, float32(40))
	assert.LessOrEqual(t, large-40, Options{}.withDefaults().LeaderMax, "and no further out than a leader goes")
}

// A label with a place of its own takes it, the one opposite when that is
// taken, and the ladder when both are: and it goes on being remembered there.
func TestCalloutAPlaceOfItsOwnIsTriedFirst(t *testing.T) {
	var l Layout
	const px, py = float32(300), float32(200)
	const w, h = float32(60), float32(14)
	solve := func(blocks ...[4]float32) Placement {
		l.Begin(ctX0, ctY0, ctX0+ctW, ctY0+ctH, ctX0, ctY0)
		l.Mark(px, py, 3)
		for _, b := range blocks {
			l.Block(b[0], b[1], b[2], b[3])
		}
		// Centred above the point, 20 px up.
		l.AddAt(0, px, py, 3, w, h, px, py-20)
		place := l.Solve()
		require.Len(t, place, 1)
		return place[0]
	}
	p := solve()
	assert.Equal(t, [2]float32{px, py - 20}, [2]float32{p.X, p.Y})
	assert.Equal(t, [2]uint8{1, 1}, [2]uint8{p.AnchorH, p.AnchorV})
	assert.Zero(t, p.Leader)
	// Solved again, it is found where it was remembered.
	assert.Equal(t, p, solve())

	// Its place taken: the one opposite, below the point.
	above := [4]float32{px - 40, py - 30, px + 40, py - 10}
	p = solve(above)
	assert.Equal(t, [2]float32{px, py + 20}, [2]float32{p.X, p.Y})

	// Both taken: right of the point, as a label without a place goes.
	l.Forget()
	below := [4]float32{px - 40, py + 10, px + 40, py + 30}
	p = solve(above, below)
	assert.Zero(t, p.AnchorH)
	assert.Greater(t, p.X, px)
	assert.Zero(t, p.Leader)

	// A key remembered at a place of its own that comes without one is
	// placed as any other label.
	l.Forget()
	solve()
	l.Begin(ctX0, ctY0, ctX0+ctW, ctY0+ctH, ctX0, ctY0)
	l.Mark(px, py, 3)
	l.Add(0, px, py, 3, w, h)
	place := l.Solve()
	require.Len(t, place, 1)
	assert.Zero(t, place[0].AnchorH)
	assert.Greater(t, place[0].X, px)
}

func TestCalloutOnAStrokeTakesTheSlotThatCoversLeast(t *testing.T) {
	// Only the slots right and left of the point are open: above and below
	// are blocked. A line leaves the point to the right, along the whole of
	// the right slot's text.
	scene := func(l *Layout, across bool) []Placement {
		l.Begin(0, 0, 400, 100, 0, 0)
		l.Block(0, 0, 400, 38)
		l.Block(0, 62, 400, 100)
		l.Mark(200, 50, ctMarkR)
		l.Segment(200, 50, 400, 50)
		if across {
			// And one crosses the left slot from top to bottom.
			l.Segment(170, 30, 170, 70)
		}
		l.Add(0, 200, 50, ctMarkR, 60, 14)
		return l.Solve()
	}
	// The left slot is clear of the line: the label goes there.
	l := &Layout{Opts: Options{LeaderMax: -1}}
	place := scene(l, false)
	require.Len(t, place, 1)
	assert.True(t, place[0].AnchorH == 2 && place[0].AnchorV == 1, "left of its point")
	assert.False(t, place[0].Crossed)
	assert.Zero(t, l.Stats().Crossed)

	// No slot is clear. The label is placed all the same, where the line
	// under it is shortest — across the left slot, not along the right one
	// that comes first on the ladder — and says so.
	l = &Layout{Opts: Options{LeaderMax: -1}}
	place = scene(l, true)
	require.Len(t, place, 1)
	assert.True(t, place[0].AnchorH == 2 && place[0].AnchorV == 1, "left of its point")
	assert.True(t, place[0].Crossed)
	assert.EqualValues(t, 1, l.Stats().Crossed)
	assert.Zero(t, l.Stats().Left)
}

func TestCalloutAHeldLabelMovesOffANewStroke(t *testing.T) {
	// The label sits right of its point. Then a line is drawn through that
	// slot — the same points shown as a line, say. Remembering the slot must
	// not keep the label on the line when the slot above is clear of it.
	l := &Layout{}
	solve := func(stroke bool) Placement {
		l.Begin(0, 0, 400, 300, 0, 0)
		if stroke {
			l.Segment(0, 150, 400, 150)
		}
		l.Add(0, 200, 150, 0, 60, ctLabelH)
		place := l.Solve()
		require.Len(t, place, 1)
		return place[0]
	}
	p := solve(false)
	require.True(t, p.AnchorH == 0 && p.AnchorV == 1)
	p = solve(true)
	b := boxOf(p, 60)
	assert.False(t, b.y0 < 150 && b.y1 > 150, "the label left the line: %+v", b)
	// And it keeps the new slot once the line is gone again: nothing nearer
	// its point has opened, the slots beside a point being one ring.
	q := solve(false)
	assert.Equal(t, p, q)
}

func TestCalloutBlockKeepsLabelsAndLeadersOut(t *testing.T) {
	// A blocked rectangle right of the point: the label goes elsewhere, and
	// nothing of it — box or leader — enters the rectangle.
	l := &Layout{}
	l.Begin(0, 0, 400, 300, 0, 0)
	l.Block(205, 100, 400, 200)
	l.Block(300, 400, 200, 100) // inverted: ignored
	l.Block(-50, -50, -10, -10) // outside: ignored
	l.Mark(200, 150, 3)
	l.Add(0, 200, 150, 3, 60, ctLabelH)
	place := l.Solve()
	require.Len(t, place, 1)
	b := boxOf(place[0], 60)
	assert.False(t, b.overlaps(ctBox{205, 100, 400, 200}), "%+v", b)
}

func TestCalloutRememberedSlotsSteadyAZoom(t *testing.T) {
	// A zoom in small steps about the area's centre. With the slots
	// remembered a label moves between two frames less than half as often
	// as when every frame is laid out from nothing, and the invariants hold
	// on every frame either way.
	s := crowdScene(21, 220, 220, true)
	run := func(remember bool) (moved int) {
		l := &Layout{}
		var prev []Placement
		var prevOk []bool
		zs := calloutScene{lab: s.lab, w: s.w, px: make([]float32, len(s.px)), py: make([]float32, len(s.py))}
		for f := range 40 {
			z := float32(math.Pow(1.015, float64(f)))
			for i := range s.px {
				zs.px[i] = ctX0 + ctW/2 + (s.px[i]-ctX0-ctW/2)*z
				zs.py[i] = ctY0 + ctH/2 + (s.py[i]-ctY0-ctH/2)*z
			}
			if !remember {
				l.Forget()
			}
			if remember {
				l.Hand = HandOn // the zoom is the person's
			}
			place, ok := solveScene(l, &zs, 0, 0)
			checkCallouts(t, &zs, 0, 0, place, ok)
			for li := range place {
				if f > 0 && ok[li] && prevOk[li] &&
					(place[li].Leader != prev[li].Leader || place[li].AnchorH != prev[li].AnchorH || place[li].AnchorV != prev[li].AnchorV) {
					moved++
				}
			}
			prev, prevOk = place, ok
		}
		return
	}
	fresh, held := run(false), run(true)
	assert.Positive(t, fresh)
	assert.Less(t, held*2, fresh, "remembered %d moves, fresh %d", held, fresh)
}

func TestCalloutOddInputIsSkipped(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	l := &Layout{}
	l.Begin(0, 0, 400, 300, 0, 0)
	l.Mark(nan, 10, 3)
	l.Mark(10, inf, 3)
	l.Mark(1e30, -1e30, 3)
	l.Mark(50, 50, -1)
	l.Mark(50, 50, 1e9)
	l.Segment(nan, 0, 10, 10)
	l.Segment(-1e30, 150, 1e30, 150)
	l.Add(0, nan, 10, 3, 40, ctLabelH)
	l.Add(1, 10, inf, 3, 40, ctLabelH)
	l.Add(2, 100, 100, 3, 0, ctLabelH)     // no box
	l.Add(3, 100, 100, 3, 4000, ctLabelH)  // wider than the area
	l.Add(4, 100, 100, nan, 40, ctLabelH)  // no radius
	l.Add(5, 5000, 100, 3, 40, ctLabelH)   // outside
	l.Add(1<<30, 300, 80, 3, 40, ctLabelH) // a key past the memory: placed, not remembered
	place := l.Solve()
	require.Len(t, place, 1)
	assert.Equal(t, int32(6), place[0].Index)
	assert.Less(t, len(l.memo), calloutMaxKey)

	// An empty or inverted area holds nothing, and does not panic.
	for _, a := range [][4]float32{{0, 0, 0, 0}, {10, 10, 5, 5}, {0, 0, nan, 10}} {
		l.Begin(a[0], a[1], a[2], a[3], 0, 0)
		l.Mark(1, 1, 3)
		l.Segment(0, 0, 5, 5)
		l.Add(0, 1, 1, 3, 4, 4)
		assert.Empty(t, l.Solve())
	}
}

func TestCalloutCrossingWalksShareACell(t *testing.T) {
	// What keeps leaders from crossing is that two 4-connected walks that
	// cross share a raster cell. Property: for any two segments that cross
	// properly, the second tests as not free once the first is drawn.
	rapid.Check(t, func(t *rapid.T) {
		l := &Layout{}
		l.Begin(0, 0, 200, 200, 0, 0)
		pt := func(name string) (x, y int) {
			return rapid.IntRange(0, 199).Draw(t, name+"x"), rapid.IntRange(0, 199).Draw(t, name+"y")
		}
		ax, ay := pt("a")
		bx, by := pt("b")
		cx, cy := pt("c")
		dx, dy := pt("d")
		if !segmentsCross(float32(ax), float32(ay), float32(bx), float32(by), float32(cx), float32(cy), float32(dx), float32(dy)) {
			t.Skip("the segments do not cross")
		}
		l.walk(ax, ay, bx, by, walkOpSetInk)
		require.False(t, l.walk(cx, cy, dx, dy, walkOpTestInk))
	})
}

func BenchmarkCalloutSolve(b *testing.B) {
	for _, bc := range []struct {
		name    string
		n, nLab int
		clumps  bool
	}{
		{"labels=60", 60, 60, false},
		{"labels=300", 300, 300, false},
		{"labels=200/marks=5000", 5000, 200, true},
		{"labels=2000", 2000, 2000, false},
	} {
		s := crowdScene(2, bc.n, bc.nLab, bc.clumps)
		// fresh: every label walks the ladder, as on the first frame of a
		// view. held: the slots are remembered, as on every frame after it.
		for _, held := range []bool{false, true} {
			name := bc.name + "/fresh"
			if held {
				name = bc.name + "/held"
			}
			b.Run(name, func(b *testing.B) {
				l := &Layout{}
				solveInto(l, &s)
				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					if !held {
						l.Forget()
					}
					solveInto(l, &s)
				}
				st := l.Stats()
				b.ReportMetric(float64(st.Placed), "placed")
				b.ReportMetric(float64(st.Tests), "tests")
			})
		}
	}
}

// solveInto is solveScene without the result slices, for the benchmark.
func solveInto(l *Layout, s *calloutScene) {
	l.Begin(ctX0, ctY0, ctX0+ctW, ctY0+ctH, s.px[0], s.py[0])
	for i := range s.px {
		l.Mark(s.px[i], s.py[i], ctMarkR)
	}
	for li, i := range s.lab {
		l.Add(uint32(li), s.px[i], s.py[i], ctMarkR, s.w[li], ctLabelH)
	}
	l.Solve()
}

func TestCalloutALabelOnALineGetsAnotherTurn(t *testing.T) {
	// Leaders off. The first label sits right of its point by habit, which
	// leaves the second only places on a line; it could as well sit left.
	solve := func(hold bool) (place []Placement, st Stats) {
		l := &Layout{Opts: Options{LeaderMax: -1}, Hold: hold}
		l.Begin(0, 0, 400, 100, 0, 0)
		l.Block(0, 0, 400, 38)
		l.Block(0, 62, 400, 100)
		l.Mark(205, 50, ctMarkR)
		l.Mark(290, 50, ctMarkR)
		// Right of the second point a line runs through the text.
		l.Segment(330, 30, 330, 70)
		l.Add(0, 205, 50, ctMarkR, 60, 20)
		l.Add(1, 290, 50, ctMarkR, 67, 20)
		return l.Solve(), l.Stats()
	}
	place, st := solve(false)
	require.Len(t, place, 2)
	assert.Zero(t, st.Crossed, "both labels are off the line")
	assert.EqualValues(t, 2, place[0].AnchorH, "the first gave way, to the left of its point")
	assert.EqualValues(t, 2, place[1].AnchorH)

	// While the picture moves of its own accord nobody gives way.
	place, st = solve(true)
	require.Len(t, place, 2)
	assert.EqualValues(t, 1, st.Crossed)
	assert.EqualValues(t, 0, place[0].AnchorH)
}

func TestCalloutClearingLinesCostsNoLabel(t *testing.T) {
	// In crowds with lines through them, the step that takes labels off them
	// never costs one, and is the same each time.
	crossed, before := 0, 0
	for seed := range uint64(60) {
		s := crowdScene(seed, 40, 25, seed%2 == 1)
		solve := func(hold bool) Stats {
			l := &Layout{Hold: hold}
			l.Begin(ctX0, ctY0, ctX0+ctW, ctY0+ctH, s.px[0], s.py[0])
			for i := range s.px {
				l.Mark(s.px[i], s.py[i], ctMarkR)
			}
			for i := 1; i < 6; i++ {
				l.Segment(s.px[i-1], s.py[i-1], s.px[i], s.py[i])
			}
			for li, i := range s.lab {
				l.Add(uint32(li), s.px[i], s.py[i], ctMarkR, s.w[li], ctLabelH)
			}
			l.Solve()
			return l.Stats()
		}
		plain, st := solve(true), solve(false)
		assert.GreaterOrEqual(t, st.Placed, plain.Placed, "seed %d", seed)
		assert.LessOrEqual(t, st.Crossed, plain.Crossed, "seed %d", seed)
		crossed, before = crossed+int(st.Crossed), before+int(plain.Crossed)
		assert.Equal(t, st, solve(false), "seed %d", seed)
	}
	t.Logf("labels over a line: %d, %d without the last step", crossed, before)
	assert.Less(t, crossed, before)
}
