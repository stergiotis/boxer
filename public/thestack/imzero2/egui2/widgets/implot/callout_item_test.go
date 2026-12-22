package implot

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
)

func TestPointLabelsCollectTheFramesMarks(t *testing.T) {
	// The plot item's part: scatter marks become obstacles, a hidden series'
	// do not, an empty text is no label, and an inside legend is kept clear.
	tr := newTransform(Range{0, 10}, Range{0, 10}, ScaleLinear, ScaleLinear, 0, 0, 400, 300)
	run := func(hide bool, texts []string) (place []pointlabel.Placement, p *Plot) {
		p = newTestPlot()
		// A mark exactly where the first label's right-hand slot would be.
		p.Scatter("blockers", []float64{5.6}, []float64{5}, MarkerCircle, 3)
		p.Scatter("points", []float64{5, 2}, []float64{5, 2}, MarkerCircle, 3)
		if hide {
			p.st.hidden = map[string]bool{"blockers": true}
		}
		p.PointLabels([]float64{5, 2}, []float64{5, 2}, texts, 3)
		return p.layoutPointLabels(tr, 0, 0, 400, 300), p
	}
	place, p := run(false, []string{"alpha", ""})
	require.Len(t, place, 1, "the empty text is no label")
	assert.Equal(t, "alpha", p.st.calloutText[place[0].Index])
	assert.False(t, place[0].AnchorH == 0 && place[0].AnchorV == 1, "the blocker's mark holds the slot to the right")

	place, _ = run(true, []string{"alpha", ""})
	require.Len(t, place, 1)
	assert.True(t, place[0].AnchorH == 0 && place[0].AnchorV == 1, "a hidden series is no obstacle")

	// A legend inside the area is kept clear. The point sits just under the
	// legend's box, so its label cannot go above it.
	p = newTestPlot()
	p.legendW, p.legendH = 80, 24
	lx, ly := p.legendOrigin(0, 0, 400, 300)
	x, y := tr.plotX(lx+40), tr.plotY(ly+24+8)
	p.PointLabels([]float64{x}, []float64{y}, []string{"under the legend"}, 0)
	place = p.layoutPointLabels(tr, 0, 0, 400, 300)
	require.Len(t, place, 1)
	w := EstimateTextWidth("under the legend", PointLabelFontSize)
	px0 := place[0].X - float32(place[0].AnchorH)*w/2
	py0 := place[0].Y - float32(place[0].AnchorV)*(PointLabelFontSize+2)/2
	assert.False(t, px0 < lx+80 && lx < px0+w && py0 < ly+24 && ly < py0+PointLabelFontSize+2)

	// A view that jumps is laid out afresh; a step of a zoom is not.
	assert.False(t, scaleJumped(0, 40), "the first layout has nothing before it")
	assert.False(t, scaleJumped(40, 44))
	assert.False(t, scaleJumped(40, -44), "an inverted axis is the same scale")
	assert.True(t, scaleJumped(40, 90))
	assert.True(t, scaleJumped(40, 15))
	assert.True(t, scaleJumped(40, math.NaN()))

}

// plotCrowd is n named points in four clumps of the data square [0,100]²,
// and zoomView the view of it magnified z times about its centre.
func plotCrowd(seed uint64, n int) (xs, ys []float64, texts []string) {
	rng := rand.New(rand.NewPCG(seed, 1))
	for i := range n {
		cx, cy := 25+50*float64(i%2), 25+50*float64(i/2%2)
		xs = append(xs, cx+rng.NormFloat64()*6)
		ys = append(ys, cy+rng.NormFloat64()*6)
		texts = append(texts, fmt.Sprintf("point %d", i))
	}
	return
}

func zoomView(z float64) transform {
	r := Range{50 - 50/z, 50 + 50/z}
	return newTransform(r, r, ScaleLinear, ScaleLinear, 0, 0, 800, 450)
}

func crowdPlot(xs, ys []float64, texts []string) *Plot {
	p := newTestPlot()
	p.Scatter("points", xs, ys, MarkerCircle, 2.5)
	p.PointLabels(xs, ys, texts, 2.5)
	return p
}

func layoutOf(p *Plot, tr transform) []pointlabel.Placement {
	return slices.Clone(p.layoutPointLabels(tr, 0, 0, 800, 450))
}

func TestPointLabelsAViewNobodyMovedIsLaidOutFromItAlone(t *testing.T) {
	// The view changes over many frames without the person's hand in it — a
	// plot settling into its pane, a link, a resize. Every frame's layout is
	// then the one a plot seeing that view first would draw, and drawing the
	// same view again changes nothing, even where the budget cuts the work
	// short and a remembered layout would leave more of it for the rest.
	xs, ys, texts := plotCrowd(11, 220)
	for _, budget := range []int32{0, 1500} {
		p := crowdPlot(xs, ys, texts)
		p.pointLabelOpts.Budget = budget
		for f := range 25 {
			tr := zoomView(math.Pow(1.015, float64(f)))
			first := crowdPlot(xs, ys, texts)
			first.pointLabelOpts.Budget = budget
			want := layoutOf(first, tr)
			require.NotEmpty(t, want)
			require.Equal(t, want, layoutOf(p, tr), "budget %d, frame %d", budget, f)
			require.Equal(t, want, layoutOf(p, tr), "budget %d, frame %d again", budget, f)
		}
	}
}

func TestPointLabelsKeepTheirPlacesUnderTheHand(t *testing.T) {
	xs, ys, texts := plotCrowd(11, 220)
	p := crowdPlot(xs, ys, texts)
	slots := func(place []pointlabel.Placement) (s []int32) {
		for _, pl := range place {
			s = append(s, pl.Index<<8|int32(pl.Leader)<<4|int32(pl.AnchorH)<<2|int32(pl.AnchorV))
		}
		return
	}
	changed := func(a, b []int32) (n int) {
		for _, v := range a {
			if !slices.Contains(b, v) {
				n++
			}
		}
		return
	}
	// The same zoom, by the wheel: labels keep their slots where they can,
	// so fewer change between frames than in layouts made from nothing.
	var held, fresh int
	var prev, prevFresh []int32
	var last []pointlabel.Placement
	var tr transform
	for f := range 25 {
		tr = zoomView(math.Pow(1.015, float64(f)))
		p.st.movedByHand = f > 0
		last = layoutOf(p, tr)
		cur, curFresh := slots(last), slots(layoutOf(crowdPlot(xs, ys, texts), tr))
		if f > 0 {
			held += changed(prev, cur)
			fresh += changed(prevFresh, curFresh)
		}
		prev, prevFresh = cur, curFresh
	}
	assert.Positive(t, fresh)
	assert.Less(t, held*2, fresh, "under the hand %d slot changes, from nothing %d", held, fresh)
	handPlaced := p.st.callouts.Stats().Placed

	// A pause in the gesture — the wheel between two steps, a drag held
	// still — solves nothing: the layout is the last step's.
	p.st.movedByHand, p.st.dragging = false, true
	solves := p.st.callouts.Solves()
	assert.Equal(t, last, layoutOf(p, tr))
	assert.Equal(t, solves, p.st.callouts.Solves(), "not solved again")

	// The hand lets go. The view is solved once more, and now a label left
	// out may take the slot of one that was holding it: no fewer labels
	// than under the hand, most of them where they were. Then the layout
	// stays, and it is still the hand's, not the one made from nothing.
	p.st.dragging = false
	rest := layoutOf(p, tr)
	t.Logf("under the hand %d placed, at rest %d, %d of them elsewhere", handPlaced, p.st.callouts.Stats().Placed, changed(slots(rest), slots(last)))
	assert.GreaterOrEqual(t, p.st.callouts.Stats().Placed, handPlaced)
	assert.Less(t, changed(slots(rest), slots(last))*2, len(rest))
	solves = p.st.callouts.Solves()
	for range 3 {
		assert.Equal(t, rest, layoutOf(p, tr))
	}
	assert.Equal(t, solves, p.st.callouts.Solves(), "not solved again")
	assert.NotEqual(t, slots(layoutOf(crowdPlot(xs, ys, texts), tr)), slots(rest))
	// Pressing the button on it without moving changes nothing either.
	p.st.dragging = true
	assert.Equal(t, rest, layoutOf(p, tr))
	p.st.dragging = false

	// Something else moves the view: the layout is that view's own again.
	tr = zoomView(1.5)
	assert.Equal(t, layoutOf(crowdPlot(xs, ys, texts), tr), layoutOf(p, tr))

	// NoMemory: under the hand too, every frame is laid out from nothing.
	q := crowdPlot(xs, ys, texts)
	q.pointLabelOpts.NoMemory = true
	for f := range 10 {
		tr = zoomView(math.Pow(1.015, float64(f)))
		q.st.movedByHand = f > 0
		require.Equal(t, layoutOf(crowdPlot(xs, ys, texts), tr), layoutOf(q, tr), "frame %d", f)
	}
}

func TestPointLabelsAreSolvedOnlyWhenSomethingChanged(t *testing.T) {
	xs, ys, texts := plotCrowd(3, 60)
	other := []float64{10, 50, 90}
	build := func(st *plotState) *Plot {
		p := newTestPlot()
		if st != nil {
			p.st = st
		}
		p.Scatter("points", xs, ys, MarkerCircle, 2.5)
		p.Scatter("other", other, other, MarkerCircle, 2.5)
		p.Line("line", other, other)
		p.PointLabels(xs, ys, texts, 2.5)
		return p
	}
	tr := zoomView(1)
	p := build(nil)
	solved := func() bool {
		before := p.st.callouts.Solves()
		p.layoutPointLabels(tr, 0, 0, 800, 450)
		return p.st.callouts.Solves() != before
	}
	require.True(t, solved())
	// The next frames declare the same plot again and solve nothing.
	for range 3 {
		p = build(p.st)
		require.False(t, solved())
	}
	// Anything the layout is made of solves it again: a mark that is not a
	// labelled point, a line's vertex, a label's text, an option, a hidden
	// series, the view.
	other[1] = 51
	p = build(p.st)
	assert.True(t, solved(), "a mark moved")
	assert.False(t, solved())
	texts[4] = "renamed"
	p = build(p.st)
	assert.True(t, solved(), "a text changed")
	p = build(p.st)
	p.pointLabelOpts.LeaderMax = 40
	assert.True(t, solved(), "an option changed")
	p = build(p.st)
	p.pointLabelOpts.LeaderMax = 40
	p.st.hidden = map[string]bool{"other": true}
	assert.True(t, solved(), "a series was hidden")
	assert.False(t, solved())
	tr = zoomView(1.1)
	assert.True(t, solved(), "the view changed")
	assert.False(t, solved())
	tr = newTransform(Range{5, 95}, Range{5, 95}, ScaleLog10, ScaleLinear, 0, 0, 800, 450)
	assert.True(t, solved(), "a scale changed")
}

func TestPointLabelsLeftOutAreCounted(t *testing.T) {
	// The plot says how many labelled points in view have no label, for
	// the application to tell the reader.
	xs, ys, texts := plotCrowd(11, 220)
	p := crowdPlot(xs, ys, texts)
	place := layoutOf(p, zoomView(1))
	st := p.PointLabelStats()
	assert.EqualValues(t, len(place), st.Placed)
	assert.EqualValues(t, 220-len(place), st.Left)
	assert.Positive(t, st.Left)

	xs, ys, texts = plotCrowd(11, 8)
	p = crowdPlot(xs, ys, texts)
	layoutOf(p, zoomView(1))
	assert.Zero(t, p.PointLabelStats().Left)
	assert.EqualValues(t, 8, p.PointLabelStats().Placed)
}

func TestPointLabelsOtherDataIsLaidOutFromNothing(t *testing.T) {
	// The person has zoomed, so slots are being carried over. Then the same
	// number of points arrives in another order, as a query run again may
	// return them: a slot remembered by position would go to another point.
	xs, ys, texts := plotCrowd(11, 220)
	p := crowdPlot(xs, ys, texts)
	var tr transform
	for f := range 12 {
		tr = zoomView(math.Pow(1.015, float64(f)))
		p.st.movedByHand = f > 0
		layoutOf(p, tr)
	}
	p.st.movedByHand = false

	rxs, rys, rtexts := slices.Clone(xs), slices.Clone(ys), slices.Clone(texts)
	slices.Reverse(rxs)
	slices.Reverse(rys)
	slices.Reverse(rtexts)
	p.series, p.pointLabels = nil, nil
	p.Scatter("points", rxs, rys, MarkerCircle, 2.5)
	p.PointLabels(rxs, rys, rtexts, 2.5)
	assert.Equal(t, layoutOf(crowdPlot(rxs, rys, rtexts), tr), layoutOf(p, tr))

	// One text changed, nothing else: the same.
	for f := range 12 {
		p.st.movedByHand = true
		layoutOf(p, zoomView(math.Pow(1.015, float64(11+f))))
	}
	p.st.movedByHand = false
	tr = zoomView(math.Pow(1.015, 22))
	rtexts[7] = "another name"
	assert.Equal(t, layoutOf(crowdPlot(rxs, rys, rtexts), tr), layoutOf(p, tr))
}

// BenchmarkPointLabelsUnchangedFrame is what a plot at rest pays per frame
// for its point labels: the hash of what the layout is made of.
func BenchmarkPointLabelsUnchangedFrame(b *testing.B) {
	for _, n := range []int{200, 5000, 50000} {
		b.Run(fmt.Sprintf("marks=%d", n), func(b *testing.B) {
			r := rand.New(rand.NewPCG(2, 2))
			xs, ys := make([]float64, n), make([]float64, n)
			for i := range n {
				xs[i], ys[i] = 60+r.Float64()*800, 20+r.Float64()*450
			}
			var lx, ly []float64
			var texts []string
			for i := range 200 {
				lx, ly, texts = append(lx, xs[i]), append(ly, ys[i]), append(texts, fmt.Sprintf("point %d", i))
			}
			p := newTestPlot()
			p.Scatter("points", xs, ys, MarkerCircle, 2.5)
			p.PointLabels(lx, ly, texts, 2.5)
			tr := newTransform(Range{0, 900}, Range{0, 500}, ScaleLinear, ScaleLinear, 0, 0, 800, 450)
			p.layoutPointLabels(tr, 0, 0, 800, 450)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				p.layoutPointLabels(tr, 0, 0, 800, 450)
			}
		})
	}
}

// The labels go round the legend's box, so a layout is good for the corner
// the legend stood in and for no other.
func TestPointLabelSigFollowsTheLegendsCorner(t *testing.T) {
	p := newTestPlot()
	p.legendW, p.legendH = 80, 40
	require.True(t, p.legendInArea())
	p.PointLabels([]float64{1}, []float64{1}, []string{"a"}, 3)
	seen := map[uint64]legendCornerE{}
	for k := range legendCornerCount {
		p.st.legendCorner = k
		sig := p.pointLabelSig()
		if other, dup := seen[sig]; dup {
			t.Errorf("corners %d and %d have one signature", other, k)
		}
		seen[sig] = k
	}
}
