package view

import (
	"strconv"
	"strings"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

const (
	// maxNamedNodes and maxNamedLinks bound the hit regions of one draw, and
	// with them the accessibility nodes. Links are fewer: each is a polygon.
	maxNamedNodes = 256
	maxNamedLinks = 64
)

// declareMarks gives the ribbons and bars hit regions: a named one each, and
// on top of the hovered one a region with its tooltip. That one is keyed by
// its text, because a tooltip keeps the width it first opened with, and under
// the mark's own id it would open on the bare name one frame earlier.
func (s *state) declareMarks(dc implot.DrawCtx) {
	links, nodes := s.lay.Links, s.lay.Nodes
	for i := range min(len(links), maxNamedLinks) {
		s.ribbonOutline(dc, i)
		c.PaintHitPolygon(dc.Ids.PrepareSeq(uint64(len(nodes)+i)), s.xs, s.ys).Label(s.linkName(i)).Send()
	}
	bar := func(id c.WidgetIdCreatorI, i int) c.PaintHitRectFluid {
		n := &nodes[i]
		return c.PaintHitRect(id, dc.T.PxX(n.X0), dc.T.PxY(n.Y1), dc.T.PxX(n.X1), dc.T.PxY(n.Y0))
	}
	for i := range min(len(nodes), maxNamedNodes) {
		bar(dc.Ids.PrepareSeq(uint64(i)), i).Label(nodes[i].Label).Send()
	}
	if i := s.opts.Hover.Link(); i >= 0 {
		tip := s.linkTip(i)
		s.ribbonOutline(dc, i)
		for range c.IdScope(dc.Ids.PrepareStr("tip")) {
			c.PaintHitPolygon(dc.Ids.PrepareStr(tip), s.xs, s.ys).Tooltip(tip).Send()
		}
	}
	if i := s.opts.Hover.Node(); i >= 0 {
		tip := s.nodeTip(i)
		for range c.IdScope(dc.Ids.PrepareStr("tip")) {
			bar(dc.Ids.PrepareStr(tip), i).Tooltip(tip).Send()
		}
	}
}

// ribbonOutline fills xs, ys with link li's outline in pixels: the top edge
// left to right, then the bottom edge back.
func (s *state) ribbonOutline(dc implot.DrawCtx, li int) {
	s.lay.Links[li].Sample(s.samples, &s.ribbon)
	n := s.samples + 1
	s.xs, s.ys = fit(s.xs, 2*n), fit(s.ys, 2*n)
	for i := range n {
		s.xs[i], s.ys[i] = dc.T.PxX(s.ribbon.Xs[i]), dc.T.PxY(s.ribbon.Top[i])
		k := n - 1 - i
		s.xs[n+i], s.ys[n+i] = dc.T.PxX(s.ribbon.Xs[k]), dc.T.PxY(s.ribbon.Bot[k])
	}
}

func (s *state) linkName(li int) string {
	l := &s.lay.Links[li]
	return s.lay.Nodes[l.Source].Label + " → " + s.lay.Nodes[l.Target].Label
}

// nodeTip is a bar's tooltip: its whole name, its value and share, and both
// sides of the balance where they disagree.
func (s *state) nodeTip(i int) string {
	n := &s.lay.Nodes[i]
	lines := []string{n.Label, s.valueText(n.Value)}
	if t := s.lay.Report.Total; t > 0 {
		lines = append(lines, percent(n.Value/t)+" of the total")
	}
	if d := n.In - n.Out; n.In > 0 && n.Out > 0 && (d > 1e-9*n.Value || -d > 1e-9*n.Value) {
		lines = append(lines, s.valueText(n.In)+" in, "+s.valueText(n.Out)+" out")
	}
	return strings.Join(lines, "\n")
}

// linkTip is a ribbon's tooltip: its ends, its value, and what share of each
// end and of the total it is.
func (s *state) linkTip(li int) string {
	l := &s.lay.Links[li]
	src, dst := &s.lay.Nodes[l.Source], &s.lay.Nodes[l.Target]
	lines := []string{s.linkName(li), s.valueText(l.Value)}
	if src.Out > 0 {
		lines = append(lines, percent(l.Value/src.Out)+" of what leaves "+src.Label)
	}
	if dst.In > 0 {
		lines = append(lines, percent(l.Value/dst.In)+" of what enters "+dst.Label)
	}
	if t := s.lay.Report.Total; t > 0 {
		lines = append(lines, percent(l.Value/t)+" of the total")
	}
	if l.Label != "" {
		lines = append(lines, l.Label)
	}
	return strings.Join(lines, "\n")
}

func (s *state) valueText(v float64) string {
	if s.opts.FormatValue != nil {
		return s.opts.FormatValue(v)
	}
	return strings.TrimSpace(strconv.FormatFloat(v, 'g', 6, 64) + " " + s.lay.Report.Unit)
}

// percent formats a share so that a small one does not read as none.
func percent(share float64) string {
	p := share * 100
	switch {
	case p > 0 && p < 0.1:
		return "under 0.1%"
	case p < 100 && p > 99.9:
		return "over 99.9%"
	}
	return strings.TrimSuffix(strconv.FormatFloat(p, 'f', 1, 64), ".0") + "%"
}
