package layoutcheck

import (
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
)

// areas.go holds the invariants about where parts of a window are. The host
// gives the node of a central panel, a side panel, a dock tab and an open menu
// a role and a rectangle ([carrierclient.IsAreaRole]); a sidecar written by an
// older host has none, and these invariants then find nothing.

const (
	// minMainShare is the part of its container's height and width a central
	// panel keeps before InvariantMain reports it. It is a floor for "there
	// is something to look at", far under the half that keelson-ux V1 asks
	// for, which depends on the app.
	minMainShare float32 = 0.2
	// rowDrift is how far the middles of two neighbours may be apart. A glyph
	// box and a frame centred on one line differ by a rounding or two.
	rowDrift float32 = 2
	// rowGap is the widest space between two controls that still reads as one
	// row, and rowMinH and rowMaxH bound what counts as a line of a row: a
	// paragraph or a plot beside a button is not one.
	rowGap  float32 = 14
	rowMinH float32 = 8
	rowMaxH float32 = 40
)

// area reports InvariantMain for a central panel and InvariantMenu for an
// open menu.
func area(nodes []Node, parent []int, i int, opts Options, tol float32) (f Finding, ok bool) {
	n := nodes[i]
	switch n.Role {
	case "main":
		if n.W <= 0 && n.H <= 0 {
			return f, false
		}
		c := container(nodes, parent, i)
		if c < 0 || !nodes[c].hasBounds() {
			return f, false
		}
		in := nodes[c]
		if n.H >= minMainShare*in.H && n.W >= minMainShare*in.W {
			return f, false
		}
		what := in.Role
		if name := strings.TrimSpace(in.Name); name != "" {
			what += " " + strconv.Quote(name)
		}
		return Finding{Invariant: InvariantMain, Node: n,
			Detail: pt(n.W) + "×" + pt(n.H) + " of " + what + " " + pt(in.W) + "×" + pt(in.H)}, true
	case "menu":
		if !n.hasBounds() {
			return f, false
		}
		over := max(-n.X, -n.Y)
		if opts.ViewportW > 0 {
			over = max(over, n.X+n.W-opts.ViewportW)
		}
		if opts.ViewportH > 0 {
			over = max(over, n.Y+n.H-opts.ViewportH)
		}
		if over <= tol {
			return f, false
		}
		return Finding{Invariant: InvariantMenu, Node: n,
			Detail: "x " + pt(n.X) + "…" + pt(n.X+n.W) + ", y " + pt(n.Y) + "…" + pt(n.Y+n.H) +
				" in a viewport " + pt(opts.ViewportW) + "×" + pt(opts.ViewportH) + ", over by " + pt(over)}, true
	}
	return f, false
}

// container is the index of the nearest window or pane around node i, or -1.
// For a central panel it is what the panel shares with the panels beside it: a
// central panel inside another one shares what the outer one is in, since a
// host that draws an app's body in its own central panel is not what took the
// room.
func container(nodes []Node, parent []int, i int) int {
	for p := parent[i]; p >= 0; p = parent[p] {
		if nodes[p].Role == "window" || nodes[p].Role == "pane" {
			return p
		}
	}
	return -1
}

// rows reports InvariantRow: for each control or label, the nearest one that
// starts to its right on the same line, when the middles of the two are apart.
// One of the two is a control. Two labels are left out: text of two sizes on
// one baseline has two middles.
//
// The tree does not say which nodes were laid out as a row, so this goes by
// the picture: near each other, about one line high, and beside each other for
// at least half of the shorter one's height.
func rows(nodes []Node, parent []int) (findings []Finding) {
	type item struct{ i, holder int }
	items := make([]item, 0, len(nodes))
	for i, n := range nodes {
		if n.H < rowMinH || n.H > rowMaxH || n.W <= 0 || (!IsInteractiveRole(n.Role) && !IsTextRole(n.Role)) {
			continue
		}
		h := parent[i]
		for h >= 0 && nodes[h].Role != "window" && !carrierclient.IsAreaRole(nodes[h].Role) {
			h = parent[h]
		}
		items = append(items, item{i: i, holder: h})
	}
	// Sorted by left edge, the first neighbour found is the nearest.
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(a, b item) int {
		switch ax, bx := nodes[a.i].X, nodes[b.i].X; {
		case ax < bx:
			return -1
		case ax > bx:
			return 1
		}
		return 0
	})
	for _, it := range items {
		a := nodes[it.i]
		right := a.X + a.W
		from, _ := slices.BinarySearchFunc(sorted, right-1, func(s item, x float32) int {
			if nodes[s.i].X < x {
				return -1
			}
			return 1
		})
		for _, s := range sorted[from:] {
			b := nodes[s.i]
			if b.X-right > rowGap {
				break
			}
			beside := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
			if s.i == it.i || s.holder != it.holder || beside < 0.5*min(a.H, b.H) {
				continue
			}
			drift := (b.Y + b.H/2) - (a.Y + a.H/2)
			if max(drift, -drift) > rowDrift && (IsInteractiveRole(a.Role) || IsInteractiveRole(b.Role)) {
				side := "lower"
				if drift < 0 {
					side = "higher"
				}
				findings = append(findings, Finding{Invariant: InvariantRow, Node: a, Other: &b,
					Detail: "the second is " + pt(max(drift, -drift)) + " " + side})
			}
			break
		}
	}
	return findings
}
