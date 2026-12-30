package treemap

import (
	"strings"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap/layout"
)

const (
	// crumbMaxRunes is the longest name a path segment prints whole; a longer
	// one is cut and carries its whole text as a tooltip.
	crumbMaxRunes = 32
	// crumbRunePt and crumbChromePt estimate a segment's width: per rune at
	// the body size, and the button's padding with the separator beside it.
	// An estimate is enough here, as it only decides when the middle of a
	// path is folded away.
	crumbRunePt   float32 = 0.58
	crumbChromePt float32 = 42
)

// renderBreadcrumb draws the path from the root to the focus. Ancestors are
// buttons that go back to them; the focus is a bordered chip. A path wider
// than the container keeps the root and its last segments, with the levels
// between them behind one "…" button.
func (inst *Treemap) renderBreadcrumb() {
	last := len(inst.breadcrumb) - 1
	fold := crumbFold(inst.breadcrumb, inst.containerW, inst.metrics.nameFontPt)
	goTo := -1
	for range c.Horizontal().KeepIter() {
		for level, node := range inst.breadcrumb {
			if level > 0 && level < fold {
				continue
			}
			if level > 0 {
				c.LabelAtoms(c.Atoms().
					BeginRichTextColored(inst.colorBreadcrumbSep, inst.colorTransparentBg, " › ").
					End().Keep()).Send()
			}
			name, cut := cutRunes(node.Name, crumbMaxRunes)
			if level == last {
				// "You are here": not a button.
				chip := func() {
					for range c.Frame(inst.ids.PrepareStr("bc-tail")).
						Fill(inst.colorBreadcrumbBg).
						CornerRadius(styletokens.RoundingSm).
						Stroke(styletokens.StrokeRegular, inst.colorBreadcrumbFg).
						InnerMarginSides(8, 8, 3, 3).
						KeepIter() {
						c.LabelAtoms(c.Atoms().
							BeginRichTextColored(inst.colorLeafText, inst.colorTransparentBg, name).
							Strong().End().Keep()).Send()
					}
				}
				if !cut {
					chip()
					continue
				}
				for range c.HoverText(node.Name).KeepIter() {
					chip()
				}
				continue
			}
			tip := "Go back to " + node.Name
			if level == fold {
				tip = "Go back to " + node.Name + ", in " + joinNames(inst.breadcrumb[:level])
				name = "…"
			}
			btn := c.Button(inst.ids.PrepareSeq(uint64(level)),
				c.Atoms().BeginRichTextColored(inst.colorBreadcrumbFg, inst.colorTransparentBg, name).End().Keep()).
				Frame(true).HoverText(tip)
			if cut || name == "…" {
				btn = btn.AccessibleName(node.Name)
			}
			if btn.SendResp().HasPrimaryClicked() {
				goTo = level
			}
		}
	}
	if goTo >= 0 {
		inst.applyNavigation(append([]*layout.Node(nil), inst.breadcrumb[:goTo+1]...), NavTriggerBreadcrumbClick)
	}
}

// crumbFold is the level of path that the "…" button stands for when the path
// is wider than width, or -1 when all of it fits. Levels between the root and
// fold are not drawn; the button goes back to fold itself, so a folded path
// can still be walked up a step at a time. The root and the focus always stay.
func crumbFold(path []*layout.Node, width, fontPt float32) (fold int) {
	if len(path) < 4 {
		return -1
	}
	w := func(n *layout.Node) float32 {
		return crumbChromePt + float32(min(utf8.RuneCountInString(n.Name), crumbMaxRunes))*fontPt*crumbRunePt
	}
	total := float32(0)
	for _, n := range path {
		total += w(n)
	}
	if total <= width {
		return -1
	}
	fold = len(path) - 2
	used := w(path[0]) + crumbChromePt + fontPt + w(path[len(path)-1])
	for fold > 1 && used+w(path[fold]) <= width {
		used += w(path[fold])
		fold--
	}
	return fold
}

func joinNames(path []*layout.Node) string {
	names := make([]string, len(path))
	for i, n := range path {
		names[i] = n.Name
	}
	return strings.Join(names, " › ")
}

// cutRunes shortens s to at most n runes, the last of them an ellipsis.
func cutRunes(s string, n int) (out string, cut bool) {
	if utf8.RuneCountInString(s) <= n {
		return s, false
	}
	k := 0
	for i := range s {
		if k == n-1 {
			return s[:i] + "…", true
		}
		k++
	}
	return s, false
}
