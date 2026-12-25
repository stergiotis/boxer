package treemap

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap/layout"
)

// maxNamedCells bounds the hit regions a frame declares, and with them the
// accessibility nodes. They go to the cells of the level in view and of the
// path to it.
const maxNamedCells = 256

const (
	// ringWidth and ringHaloWidth are the selection and focus rings: the ring
	// itself and the ground-coloured line it lies on, which keeps it visible
	// on a fill of its own hue.
	ringWidth     float32 = 2
	ringHaloWidth float32 = 5
)

// paintMarks lays one canvas over the cells and paints what belongs to a
// cell but must not be covered by its neighbours: the ring of the selected
// and of the focused cell. The same canvas carries the hit regions, which
// give each cell its accessible name and the cell under the pointer its
// tooltip. The canvas senses hover only, so clicks reach the cell Frames.
func (inst *Treemap) paintMarks() {
	if len(inst.cells) == 0 {
		return
	}
	sm := c.CurrentApplicationState.StateManager
	for range c.AllocateUiAtRect(0, 0, inst.containerW, inst.containerH).KeepIter() {
		c.UiClipToMaxRect()
		for range c.IdScope(inst.ids.PrepareStr("marks")) {
			if !inst.Opts.NoTooltip {
				inst.declareCells(inst.hoveredCell())
			}
			for i := range inst.cells {
				d := &inst.cells[i]
				if inst.Opts.Selected != nil && !d.state.Has(CellStateSelf) && inst.Opts.Selected(d.node) {
					paintRing(d.rect, styletokens.AccentStrong)
				}
				if sm.GetResponse(d.handle).HasFocus() {
					paintRing(d.rect, styletokens.NeutralTextExtreme)
				}
			}
			c.PaintCanvas(inst.ids.PrepareStr("canvas"), inst.containerW, inst.containerH).Send()
		}
	}
}

// declareCells emits the hit regions: a named one per cell of the level in
// view, and one more on top of the hovered cell with its tooltip, under an id
// of its own ([tipKey]).
func (inst *Treemap) declareCells(hovered int) {
	region := func(id c.WidgetIdCreatorI, r layout.Rect) c.PaintHitRectFluid {
		return c.PaintHitRect(id, float32(r.X), float32(r.Y), float32(r.X+r.W), float32(r.Y+r.H))
	}
	named := 0
	for i := range inst.cells {
		d := &inst.cells[i]
		if named >= maxNamedCells {
			break
		}
		if d.state.HasAny(CellStatePreview | CellStateSelf) {
			continue
		}
		named++
		region(inst.ids.PrepareSeq(uint64(i)), d.rect).Label(d.node.Name).Send()
	}
	if hovered < 0 || inst.animating {
		return
	}
	d := &inst.cells[hovered]
	tip := inst.cellTip(d)
	for range c.IdScope(inst.ids.PrepareStr("tip")) {
		region(inst.ids.PrepareStr(inst.tipKey(d, tip)), d.rect).Tooltip(tip).Send()
	}
}

// tipKey names the region that carries a cell's tooltip. A tooltip keeps the
// width it first opened with and fades in anew under another id. Over live data
// the figures change under a resting pointer, so the key is not the text but
// the cell and the longest line it has had since the pointer came to it: only a
// text wider than all before it opens anew. The cell is named by its path, as
// its place in the frame changes with its size.
func (inst *Treemap) tipKey(d *cellDesc, tip string) string {
	key := joinNames(findPath(inst.root, d.node, nil))
	if d.state.Has(CellStateSelf) {
		key += " (self)"
	}
	if key != inst.tipCell {
		inst.tipCell, inst.tipRunes = key, 0
	}
	for line := range strings.SplitSeq(tip, "\n") {
		inst.tipRunes = max(inst.tipRunes, utf8.RuneCountInString(line))
	}
	return fmt.Sprintf("%s %d", key, inst.tipRunes)
}

// paintRing outlines a cell on the inside, since its outside is a neighbour.
func paintRing(r layout.Rect, col styletokens.RGBA8) {
	at := func(inset float32, ink styletokens.RGBA8, width float32) {
		x0, y0 := float32(r.X)+inset, float32(r.Y)+inset
		x1, y1 := float32(r.X+r.W)-inset, float32(r.Y+r.H)-inset
		if x1 <= x0 || y1 <= y0 {
			return
		}
		c.PaintRectStroke(x0, y0, x1, y1, styletokens.RoundingSm, color.Hex(ink.AsHex()), width).Send()
	}
	at(ringHaloWidth/2, styletokens.NeutralBgExtreme, ringHaloWidth)
	at(ringHaloWidth/2, col, ringWidth)
}

// hoveredCell is the index of the cell under the pointer, innermost first,
// or -1.
func (inst *Treemap) hoveredCell() int {
	sm := c.CurrentApplicationState.StateManager
	for i := len(inst.cells) - 1; i >= 0; i-- {
		if sm.GetResponse(inst.cells[i].handle).HasHovered() {
			return i
		}
	}
	return -1
}

// cellTip is a cell's tooltip: its whole name, where it is, how large it is,
// its share of its container and of the whole, and what a click does.
func (inst *Treemap) cellTip(d *cellDesc) string {
	lines := []string{d.node.Name}
	path := findPath(inst.root, d.node, nil)
	if len(path) > 1 {
		names := make([]string, 0, len(path)-1)
		for _, n := range path[:len(path)-1] {
			names = append(names, n.Name)
		}
		lines = append(lines, "in "+strings.Join(names, " › "))
	}
	if d.state.Has(CellStateSelf) {
		lines = append(lines, "its own part, without what is inside it")
	}
	if v := inst.valueText(d); v != "" {
		lines = append(lines, v)
	}
	if s := sharesText(path, d.size()); s != "" {
		lines = append(lines, s)
	}
	switch {
	case d.drillUpTo > 0:
		lines = append(lines, "Click to go back to "+d.node.Name+".")
	case d.opens != nil && d.opens != inst.Focused():
		lines = append(lines, "Click to look inside "+d.opens.Name+".")
	}
	return strings.Join(lines, "\n")
}

// size is the quantity the cell's area stands for: the subtree's total, or a
// container's own size on its self cell.
func (d *cellDesc) size() float64 {
	if d.state.Has(CellStateSelf) {
		return d.node.Size
	}
	return d.node.TotalSize()
}

// valueText is a cell's size in the host's words, or "" when the host gave
// none: a tooltip does not guess a unit.
func (inst *Treemap) valueText(d *cellDesc) string {
	switch {
	case inst.Opts.FormatValue != nil:
		return inst.Opts.FormatValue(d.size())
	case d.state.Has(CellStateSelf):
		if inst.selfCellLabelFn != nil {
			return inst.selfCellLabelFn(d.node)
		}
	case inst.cellLabelFn != nil:
		return inst.cellLabelFn(d.node)
	}
	return ""
}

// formatSize is Options.FormatValue, or bytes without one.
func (inst *Treemap) formatSize(v float64) string {
	if inst.Opts.FormatValue != nil {
		return inst.Opts.FormatValue(v)
	}
	return formatBytes(v)
}

// sharesText gives size as a share of the container it lies in and of the
// whole. path runs from the root to the node; a self cell's container is the
// node itself, which its smaller size tells apart.
func sharesText(path []*layout.Node, size float64) string {
	if len(path) == 0 {
		return ""
	}
	root, node := path[0], path[len(path)-1]
	in := node
	if len(path) > 1 && size == node.TotalSize() {
		in = path[len(path)-2]
	}
	var parts []string
	if t := in.TotalSize(); in != root && t > 0 {
		parts = append(parts, percent(size/t)+" of "+in.Name)
	}
	if t := root.TotalSize(); t > 0 {
		parts = append(parts, percent(size/t)+" of "+root.Name)
	}
	return strings.Join(parts, " · ")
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
	return strings.TrimSuffix(fmt.Sprintf("%.1f", p), ".0") + "%"
}

// statusText is the line under the container: the hovered cell, else what is
// in view and what can be done with it.
func (inst *Treemap) statusText() string {
	if i := inst.hoveredCell(); i >= 0 {
		d := &inst.cells[i]
		line := d.node.Name + " — " + inst.formatSize(d.size())
		if s := sharesText(findPath(inst.root, d.node, nil), d.size()); s != "" {
			line += " · " + s
		}
		return line
	}
	cur := inst.Focused()
	noun := "items"
	if len(cur.Children) == 1 {
		noun = "item"
	}
	line := fmt.Sprintf("%d %s, %s in total", len(cur.Children), noun, inst.formatSize(cur.TotalSize()))
	if inst.tooSmall > 0 {
		line += fmt.Sprintf(" · %d too small to draw", inst.tooSmall)
	}
	if slices.ContainsFunc(cur.Children, func(n *layout.Node) bool { return len(n.Children) > 0 }) {
		line += " · click a box to look inside"
	}
	if len(inst.breadcrumb) > 1 {
		line += " · click a name in the path to go back"
	}
	return line
}
