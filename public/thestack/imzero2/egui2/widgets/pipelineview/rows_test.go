package pipelineview

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func chain(n int) (p Pipeline) {
	els := make([]Element, 0, n)
	for i := range n {
		els = append(els, Stage{ID: fmt.Sprintf("s%02d", i), Label: fmt.Sprintf("stage number %d", i)})
	}
	return Pipeline{
		Root:      Group{Children: els},
		Endpoints: []Endpoint{{ID: "src", Kind: EndpointStream}, {ID: "dst", Kind: EndpointStore, Sublabel: "http://localhost:8123/"}},
		Edges: []Edge{
			{From: Ref{Endpoint: "src"}, To: Ref{Stage: "s00"}},
			{From: Ref{Stage: fmt.Sprintf("s%02d", n-1)}, To: Ref{Endpoint: "dst"}},
		},
	}
}

func computeAt(t *testing.T, p Pipeline, maxW float64) (lay *Layout) {
	t.Helper()
	lay, err := Compute(p, LayoutOpts{MaxWidth: maxW})
	require.NoError(t, err)
	return lay
}

// requireClear checks what makes a drawing readable: everything is inside
// the layout, no two boxes overlap, every run is orthogonal, and no edge
// crosses a box, its own ends included beyond touching them.
func requireClear(t *testing.T, lay *Layout) {
	t.Helper()
	const eps = 0.01
	inside := func(p Point) {
		require.True(t, p.X >= -eps && p.Y >= -eps && p.X <= lay.Width+eps && p.Y <= lay.Height+eps, "%v is outside %v x %v", p, lay.Width, lay.Height)
	}
	for i, n := range lay.Nodes {
		inside(Point{n.Center.X - n.W/2, n.Center.Y - n.H/2})
		inside(Point{n.Center.X + n.W/2, n.Center.Y + n.H/2})
		for _, m := range lay.Nodes[i+1:] {
			apart := math.Abs(n.Center.X-m.Center.X) >= (n.W+m.W)/2-eps || math.Abs(n.Center.Y-m.Center.Y) >= (n.H+m.H)/2-eps
			require.True(t, apart, "%s and %s overlap", n.ID, m.ID)
		}
	}
	for _, e := range lay.Edges {
		for i := 0; i+1 < len(e.Points); i++ {
			a, b := e.Points[i], e.Points[i+1]
			inside(a)
			inside(b)
			require.True(t, math.Abs(a.X-b.X) < eps || math.Abs(a.Y-b.Y) < eps, "%s->%s run %d is oblique", e.From.Key(), e.To.Key(), i)
			for _, n := range lay.Nodes {
				l, r := n.Center.X-n.W/2+eps, n.Center.X+n.W/2-eps
				top, bot := n.Center.Y-n.H/2+eps, n.Center.Y+n.H/2-eps
				hit := math.Max(a.X, b.X) > l && math.Min(a.X, b.X) < r && math.Max(a.Y, b.Y) > top && math.Min(a.Y, b.Y) < bot
				if n.Shape == StageChevron && hit {
					continue // an edge ends inside a chevron's box, in its notch
				}
				require.False(t, hit, "%s->%s crosses %s", e.From.Key(), e.To.Key(), n.ID)
			}
		}
	}
}

func rowsOf(lay *Layout) (ys []float64) {
	for _, n := range lay.Nodes {
		if n.Kind == NodeStage && (len(ys) == 0 || n.Center.Y > ys[len(ys)-1]+1) {
			ys = append(ys, n.Center.Y)
		}
	}
	return
}

func TestMaxWidthWrapsTheSpineIntoRows(t *testing.T) {
	p := chain(11)
	one := computeAt(t, p, 0)
	require.Len(t, rowsOf(one), 1, "no MaxWidth, no rows")
	require.Equal(t, one, computeAt(t, p, one.Width), "a spine that fits is not broken")
	prev := 1
	for _, w := range []float64{1400, 900, 600, 420} {
		lay := computeAt(t, p, w)
		require.LessOrEqual(t, lay.Width, w)
		requireClear(t, lay)
		rows := len(rowsOf(lay))
		require.Greater(t, rows, prev, "narrower than before, so more rows at %v", w)
		prev = rows
		// Rows read like lines: left to right, then down.
		var last NodeLayout
		for i, n := range lay.Nodes[:11] {
			if i > 0 {
				require.True(t, n.Center.Y > last.Center.Y+1 || n.Center.X > last.Center.X, "%s comes after %s", n.ID, last.ID)
			}
			last = n
		}
	}
}

// Every kind of edge between rows: a skip and a feedback edge between
// neighbouring rows and across several, a self loop, a stage with shelves,
// and a parallel group whose branches differ in length.
func TestWrappedRowsKeepEveryEdgeClear(t *testing.T) {
	for _, shape := range []StageShape{StageBox, StageChevron} {
		p := chain(9)
		g := p.Root.(Group)
		for i, el := range g.Children {
			st := el.(Stage)
			st.Shape = shape
			g.Children[i] = st
		}
		s4 := g.Children[4].(Stage)
		s4.Ports = []Port{{Name: "stderr", Class: PortDiagnostic}, {Name: "conf", Class: PortConfig}, {Name: "files", Class: PortArtifact}}
		g.Children[4] = s4
		g.Children = append(g.Children[:6:6], append([]Element{Group{Par: true, Children: []Element{
			Group{Children: []Element{Stage{ID: "pa"}, Stage{ID: "pb"}}}, Stage{ID: "pc"},
		}}}, g.Children[6:]...)...)
		p.Root = g
		p.Endpoints = append(p.Endpoints, Endpoint{ID: "err"}, Endpoint{ID: "conf"}, Endpoint{ID: "files"})
		p.Edges = append(p.Edges,
			Edge{From: Ref{Stage: "s04", Port: "stderr"}, To: Ref{Endpoint: "err"}},
			Edge{From: Ref{Stage: "s04", Port: "files"}, To: Ref{Endpoint: "files"}},
			Edge{From: Ref{Endpoint: "conf"}, To: Ref{Stage: "s04", Port: "conf"}},
			Edge{From: Ref{Stage: "s00"}, To: Ref{Stage: "s08"}, Label: "far skip"},
			Edge{From: Ref{Stage: "s01"}, To: Ref{Stage: "s03"}},
			Edge{From: Ref{Stage: "s08"}, To: Ref{Stage: "s00"}, Label: "far retry"},
			Edge{From: Ref{Stage: "s05"}, To: Ref{Stage: "s02"}},
			Edge{From: Ref{Stage: "s03"}, To: Ref{Stage: "s03"}, Label: "fixed point"},
		)
		for w := 420.0; w < 2600; w += 90 {
			t.Run(fmt.Sprintf("shape %d width %.0f", shape, w), func(t *testing.T) {
				lay := computeAt(t, p, w)
				requireClear(t, lay)
				for _, e := range lay.Edges {
					if e.Label != "" {
						require.NotNil(t, e.LabelPos, "%s keeps its label", e.Label)
					}
				}
			})
		}
	}
}

// A skip edge and a feedback edge touch their stages off the centre line, so
// their heads are not drawn over the spine's.
func TestSkipAndFeedbackEndsAreApartFromTheSpine(t *testing.T) {
	lay := mustCompute(t, testPipeline())
	load := nodeByID(t, lay, "load")
	last := func(e EdgeLayout) Point { return e.Points[len(e.Points)-1] }
	spine := last(edgeBetween(t, lay, "transform", "load"))
	skip := last(edgeBetween(t, lay, "fetch", "load"))
	require.InDelta(t, load.Center.Y, spine.Y, 1e-9)
	require.InDelta(t, load.Center.Y-load.H/4, skip.Y, 1e-9, "from the lane above")
	retry := edgeBetween(t, lay, "load", "fetch").Points[0]
	require.InDelta(t, load.Center.Y+load.H/4, retry.Y, 1e-9, "to the lane below")
}

func TestLinksNameBothEnds(t *testing.T) {
	lay := mustCompute(t, testPipeline())
	in, out := lay.Links("transform")
	require.Len(t, in, 1)
	require.Equal(t, "gunzip", in[0].Label)
	require.Empty(t, in[0].Via)
	var got []string
	for _, l := range out {
		got = append(got, l.Label+"/"+l.Via)
	}
	require.Equal(t, []string{"load (ch-client)/", "errors.log/stderr", "rejects.jsonl/rejects"}, got)
	in, out = lay.Links("warehouse")
	require.Len(t, in, 1)
	require.Empty(t, out)
	require.InDelta(t, float64(1<<30), in[0].Volume, 0)
	require.Equal(t, "nobody", lay.LabelOf("nobody"))
}
