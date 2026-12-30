package layeredgraph

import (
	"cmp"
	"math"
	"slices"
)

// maxSpreadGap bounds the gap Spread leaves between two ranks, in layout
// points: past it the edges get longer without getting easier to follow.
const maxSpreadGap = 220.0

// Spread moves the ranks of a laid-out graph apart until its proportions are
// those of a w×h canvas, and returns the result; lay is not changed. A layered
// layout of many nodes on few ranks is wide and very shallow, so that fitted to
// a canvas it leaves most of the height empty while its edges run nearly level
// through a gap too narrow to tell them apart.
//
// Only the gaps grow, to at most maxSpreadGap: nodes keep their size and their
// place along the rank, and an edge keeps its ends on its nodes, since a point
// inside a rank moves with it and one between two ranks moves in proportion.
// lay itself is returned where there is nothing to gain: one rank, or a graph
// that is already as tall as the canvas (as wide, for a left-to-right one).
func Spread(lay *Layout, w, h float64) *Layout {
	if lay == nil || w <= 0 || h <= 0 || lay.Width <= 0 || lay.Height <= 0 {
		return lay
	}
	sideways := lay.RankDir == RankDirLeftRight || lay.RankDir == RankDirRightLeft
	along, target := lay.Height, lay.Width*h/w
	if sideways {
		along, target = lay.Width, lay.Height*w/h
	}
	if target <= along {
		return lay
	}
	bands := rankBands(lay, sideways)
	total := 0.0
	for i := 1; i < len(bands); i++ {
		total += bands[i][0] - bands[i-1][1]
	}
	if total <= 0 {
		return lay
	}
	// Every gap by one factor, which keeps a wider one, left for an edge's
	// label, the wider.
	factor := 1 + (target-along)/total
	shift := make([]float64, len(bands)) // how far each rank moves
	for i := 1; i < len(bands); i++ {
		gap := bands[i][0] - bands[i-1][1]
		shift[i] = shift[i-1] + max(min(gap*factor, maxSpreadGap), gap) - gap
	}
	last := len(bands) - 1
	if shift[last] <= 0 {
		return lay
	}
	move := func(v float64) float64 {
		// The last rank that begins at or before v.
		i := last
		for i > 0 && bands[i][0] > v {
			i--
		}
		if v <= bands[i][1] || i == last {
			return v + shift[i]
		}
		t := (v - bands[i][1]) / (bands[i+1][0] - bands[i][1])
		return v + shift[i] + t*(shift[i+1]-shift[i])
	}
	pt := func(p Point) Point {
		if sideways {
			return Point{X: move(p.X), Y: p.Y}
		}
		return Point{X: p.X, Y: move(p.Y)}
	}
	ptr := func(p *Point) *Point {
		if p == nil {
			return nil
		}
		q := pt(*p)
		return &q
	}

	out := *lay
	if sideways {
		out.Width += shift[last]
	} else {
		out.Height += shift[last]
	}
	out.Nodes = slices.Clone(lay.Nodes)
	for i := range out.Nodes {
		n := &out.Nodes[i]
		c := pt(n.Center)
		dx, dy := c.X-n.Center.X, c.Y-n.Center.Y
		n.Center = c
		if !n.IsRowNode() {
			continue
		}
		by := func(r Rect) Rect {
			return Rect{Min: Point{r.Min.X + dx, r.Min.Y + dy}, Max: Point{r.Max.X + dx, r.Max.Y + dy}}
		}
		n.Title = by(n.Title)
		n.Rows = slices.Clone(n.Rows)
		for k := range n.Rows {
			n.Rows[k].Rect = by(n.Rows[k].Rect)
		}
	}
	out.Edges = slices.Clone(lay.Edges)
	for i := range out.Edges {
		e := &out.Edges[i]
		pts := make([]Point, len(e.Points))
		for k, p := range e.Points {
			pts[k] = pt(p)
		}
		smoothJoints(pts, e.Points)
		if tip := ptr(e.ArrowHead); tip != nil && len(pts) > 0 {
			// The head keeps its length: the end of the stroke, which lies in
			// the gap, stays where it was from the tip.
			end := len(pts) - 1
			length := math.Hypot(e.Points[end].X-e.ArrowHead.X, e.Points[end].Y-e.ArrowHead.Y)
			if d := math.Hypot(pts[end].X-tip.X, pts[end].Y-tip.Y); d > 0 {
				pts[end] = Point{tip.X + (pts[end].X-tip.X)*length/d, tip.Y + (pts[end].Y-tip.Y)*length/d}
			}
			e.ArrowHead = tip
		}
		e.Points = pts
		e.LabelPos, e.HeadLabelPos, e.TailLabelPos = ptr(e.LabelPos), ptr(e.HeadLabelPos), ptr(e.TailLabelPos)
	}
	return &out
}

// smoothJoints turns the two handles at every joint of a moved Bézier chain back
// into one line where they were in line before: the handles lie in gaps that
// were stretched by different amounts, which bends the edge at the joint.
func smoothJoints(pts, was []Point) {
	for k := 3; k+3 < len(pts); k += 3 {
		wx, wy, wl := unit(was[k-1], was[k])
		ux, uy, ul := unit(was[k], was[k+1])
		if wl == 0 || ul == 0 || wx*ux+wy*uy < jointInLine {
			continue
		}
		ax, ay, al := unit(pts[k-1], pts[k])
		bx, by, bl := unit(pts[k], pts[k+1])
		tx, ty, tl := unit(Point{}, Point{ax + bx, ay + by})
		if al == 0 || bl == 0 || tl == 0 {
			continue
		}
		p := pts[k]
		pts[k-1] = Point{p.X - tx*al, p.Y - ty*al}
		pts[k+1] = Point{p.X + tx*bl, p.Y + ty*bl}
	}
}

// jointInLine is the cosine of the angle under which two handles count as in
// line; a layout's splines are off by a degree or two from rounding.
const jointInLine = 0.985

// unit is the direction and the length of the way from a to b.
func unit(a, b Point) (x, y, length float64) {
	length = math.Hypot(b.X-a.X, b.Y-a.Y)
	if length > 0 {
		x, y = (b.X-a.X)/length, (b.Y-a.Y)/length
	}
	return
}

// rankBands is the extent of each rank across the direction the graph grows
// in, in order: the nodes' extents, those that overlap taken together.
func rankBands(lay *Layout, sideways bool) (bands [][2]float64) {
	spans := make([][2]float64, 0, len(lay.Nodes))
	for i := range lay.Nodes {
		n := &lay.Nodes[i]
		mid, half := n.Center.Y, n.H/2
		if sideways {
			mid, half = n.Center.X, n.W/2
		}
		spans = append(spans, [2]float64{mid - half, mid + half})
	}
	slices.SortFunc(spans, func(a, b [2]float64) int { return cmp.Compare(a[0], b[0]) })
	for _, s := range spans {
		if k := len(bands) - 1; k >= 0 && s[0] <= bands[k][1] {
			bands[k][1] = max(bands[k][1], s[1])
			continue
		}
		bands = append(bands, s)
	}
	return
}
