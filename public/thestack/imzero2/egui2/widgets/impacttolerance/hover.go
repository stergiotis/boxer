package impacttolerance

import (
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// mark is a hit region declared over what it covers: an estimate (a circle),
// or a service's tolerance line, a service's name or a legend entry (rects).
// label is its accessible name and the tooltip's first line, tip the
// tooltip's body. point is the estimate, NoPoint for the others; service is
// the service of a line or a name, scenario the legend entry's.
type mark struct {
	kind           markKindE
	point          Point
	service        int
	scenario       int
	circle         bool
	cx, cy, r      float32
	x0, y0, x1, y1 float32
	label, tip     string
}

type markKindE uint8

const (
	markKindEstimate markKindE = iota
	markKindTolerance
	markKindService
	markKindScenario
)

// pointSlack widens an estimate's region past its painted radius, so a small
// point is easy to aim at.
const pointSlack float32 = 2

// declareRegions emits the frame's hit regions (ADR-0149's hit regions) and
// returns, from their flags of the previous frame, the estimate hovered and
// the one clicked, NoPoint for none. The host hit-tests them, shows the
// winner's tooltip at the pointer and gives each an accessibility node named
// by its label; the estimates are also Tab stops, and Enter or Space on a
// focused one comes back as its click.
//
// The regions go out before the paint commands: the host resolves them after
// the canvas's last paint command whatever their place among them, and
// reading the flags first lets the paint ring the hovered estimate. A
// service's tolerance line is declared before its estimates, so a point on
// the line wins.
//
// scenario is the legend entry hovered, -1 for none: the paint then lets the
// other scenarios' estimates step back.
func (f *frame) declareRegions() (hovered, clicked Point, scenario int) {
	hovered, clicked, scenario = NoPoint, NoPoint, -1
	ids := f.in.Ids
	for range c.IdScope(ids.PrepareStr("tolerances")) {
		for _, m := range f.marks {
			if m.kind == markKindTolerance {
				c.PaintHitRect(ids.PrepareSeq(uint64(m.service)), m.x0, m.y0, m.x1, m.y1).
					Label(m.label).Tooltip(m.tip).Send()
			}
		}
	}
	for range c.IdScope(ids.PrepareStr("services")) {
		for _, m := range f.marks {
			if m.kind == markKindService {
				c.PaintHitRect(ids.PrepareSeq(uint64(m.service)), m.x0, m.y0, m.x1, m.y1).
					Label(m.label).Tooltip(m.tip).Send()
			}
		}
	}
	for range c.IdScope(ids.PrepareStr("legend")) {
		for _, m := range f.marks {
			if m.kind != markKindScenario {
				continue
			}
			if c.PaintHitRect(ids.PrepareSeq(uint64(m.scenario)), m.x0, m.y0, m.x1, m.y1).
				Label(m.label).Tooltip(m.tip).SendResp().HasHovered() {
				scenario = m.scenario
			}
		}
	}
	for range c.IdScope(ids.PrepareStr("estimates")) {
		for s := range f.points {
			for range c.IdScope(ids.PrepareSeq(uint64(s))) {
				for _, m := range f.marks {
					if m.kind != markKindEstimate || m.point.Service != s {
						continue
					}
					fl := c.PaintHitCircle(ids.PrepareSeq(uint64(m.point.Scenario)), m.cx, m.cy, m.r+pointSlack).
						Label(m.label).Tooltip(m.tip).Focusable().SendResp()
					if fl.HasHovered() {
						hovered = m.point
					}
					if fl.HasPrimaryClicked() {
						clicked = m.point
					}
				}
			}
		}
	}
	return
}
