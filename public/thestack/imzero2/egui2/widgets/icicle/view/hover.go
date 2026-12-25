package view

import (
	"fmt"
	"strconv"
	"strings"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

const (
	// maxNamedFrames bounds the hit regions of one draw, and with them the
	// accessibility nodes. Frames are collected from the root down, so what a
	// crowded picture leaves out is its deepest rows.
	maxNamedFrames = 256
	// tipPathNames bounds the ancestors a tooltip names; the nearest are kept.
	tipPathNames = 4
)

// declareFrames gives the drawn frames hit regions: a named one each, and on
// top of the hovered frame one with its tooltip. That one is keyed by its
// text, because a tooltip keeps the width it first opened with, and under the
// frame's own id it would open on the bare name one frame earlier.
func (s *state) declareFrames(dc implot.DrawCtx) {
	f := frameOf(dc)
	if !s.collected {
		s.collectFrames(f)
	}
	for i := range min(len(s.rNode), maxNamedFrames) {
		x0, x1 := visibleX(f, s.rMinX[i], s.rMaxX[i])
		c.PaintHitRect(dc.Ids.PrepareSeq(uint64(s.rNode[i])), x0, s.rMinY[i], x1, s.rMaxY[i]).
			Label(s.lay.Nodes[s.rNode[i]].Label).Send()
	}
	if !s.opts.Hover.Ok {
		return
	}
	x0, y0, x1, y1, ok := rectOf(f, &s.lay.Nodes[s.opts.Hover.Node])
	if !ok {
		return
	}
	vMin, vMax := s.visibleValues(f)
	tip := s.frameTip(int(s.opts.Hover.Node), vMin, vMax)
	x0, x1 = visibleX(f, x0, x1)
	for range c.IdScope(dc.Ids.PrepareStr("tip")) {
		c.PaintHitRect(dc.Ids.PrepareStr(tip), x0, y0, x1, y1).Tooltip(tip).Send()
	}
}

// frameTip is a frame's tooltip: its whole name, the frames it is in, its
// value and shares, how much of it is its own, and what a click does to the
// value window vMin..vMax.
func (s *state) frameTip(idx int, vMin float64, vMax float64) string {
	n := &s.lay.Nodes[idx]
	lines := []string{n.Label}
	path := s.lay.PathTo(idx)
	if len(path) > 1 {
		up := path[:len(path)-1]
		pre := "in "
		if len(up) > tipPathNames {
			up, pre = up[len(up)-tipPathNames:], "in … › "
		}
		names := make([]string, len(up))
		for i, p := range up {
			names[i] = s.lay.Nodes[p].Label
		}
		lines = append(lines, pre+strings.Join(names, " › "))
	}
	lines = append(lines, s.valueText(n.Total))
	var shares []string
	if len(path) > 2 {
		if up := &s.lay.Nodes[path[len(path)-2]]; up.Total > 0 {
			shares = append(shares, percent(n.Total/up.Total)+" of "+up.Label)
		}
	}
	if t := s.lay.Report.Total; t > 0 {
		shares = append(shares, percent(n.Total/t)+" of the whole")
	}
	if len(shares) > 0 {
		lines = append(lines, strings.Join(shares, " · "))
	}
	if n.Self > 0 && n.Self < n.Total {
		lines = append(lines, fmt.Sprintf("%s of it its own (%s)", s.valueText(n.Self), percent(n.Self/n.Total)))
	}
	if s.opts.clickZooms {
		switch {
		case !fills(vMin, vMax, n.X0, n.X1):
			lines = append(lines, "Click to fit it to the width.")
		case !fills(vMin, vMax, 0, s.lay.Report.Total):
			lines = append(lines, "Click to see the whole tree again.")
		}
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
