package store

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/algo"
	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

// orderExpr is a file built by putting parts one after the other or side by
// side: exactly the orders markers can express in full.
type orderExpr struct {
	line     uint64 // of a leaf
	parallel bool
	parts    []orderExpr // of an inner node, two or more
}

// drawOrderExpr draws an expression whose inner nodes alternate between
// series and parallel, so that each order has one expression.
func drawOrderExpr(rt *rapid.T, depth int, parallel bool, next *uint64) (e orderExpr) {
	if depth == 0 || rapid.IntRange(0, 2).Draw(rt, "leaf") == 0 {
		*next++
		return orderExpr{line: *next}
	}
	e.parallel = parallel
	for range rapid.IntRange(2, 3).Draw(rt, "parts") {
		e.parts = append(e.parts, drawOrderExpr(rt, depth-1, !parallel, next))
	}
	return
}

func (e orderExpr) leaves() (ls []uint64) {
	if e.parts == nil {
		return []uint64{e.line}
	}
	for _, p := range e.parts {
		ls = append(ls, p.leaves()...)
	}
	return
}

// before lists the pairs the expression orders.
func (e orderExpr) before() (pairs [][2]uint64) {
	for i, p := range e.parts {
		pairs = append(pairs, p.before()...)
		if e.parallel {
			continue
		}
		for _, q := range e.parts[i+1:] {
			for _, a := range p.leaves() {
				for _, b := range q.leaves() {
					pairs = append(pairs, [2]uint64{a, b})
				}
			}
		}
	}
	return
}

// text is what the renderer must print; sides go by their smallest line.
func (e orderExpr) text() string {
	if e.parts == nil {
		return fmt.Sprintf("%d\n", e.line)
	}
	var texts []string
	for _, p := range e.parts {
		texts = append(texts, p.text()) // drawn in ascending line order
	}
	if !e.parallel {
		return strings.Join(texts, "")
	}
	return ">>>>>>> order conflict\n" + strings.Join(texts, "=======\n") + "<<<<<<< order conflict\n"
}

// graphOf builds a graph of n lines 1..n below the root with the given edges,
// added in a random order.
func graphOf(tb rapid.TB, n uint64, edges [][2]uint64, rng *rand.Rand) *PushoutGraph {
	g := New()
	id := func(i uint64) t.NodeID { return nid("order", i) }
	for _, i := range rng.Perm(int(n)) {
		line := uint64(i) + 1
		if err := g.AddNode(id(line), fmt.Appendf(nil, "%d\n", line), ph("order"), []t.NodeID{t.RootNodeID}, nil); err != nil {
			tb.Fatal(err)
		}
	}
	for _, i := range rng.Perm(len(edges)) {
		if err := g.AddEdge(id(edges[i][0]), id(edges[i][1]), ph("order")); err != nil {
			tb.Fatal(err)
		}
	}
	return g
}

// Every order made of series and parallel parts prints exactly as built:
// ordered lines plain, markers around what is unordered and nothing else.
func TestRender_PrintsNestedOrdersExactly(tt *testing.T) {
	rapid.Check(tt, func(rt *rapid.T) {
		var n uint64
		e := drawOrderExpr(rt, 4, rapid.Bool().Draw(rt, "parallel"), &n)
		rng := rand.New(rand.NewSource(rapid.Int64().Draw(rt, "seed")))
		g := graphOf(rt, n, e.before(), rng)
		if got, want := string(g.Render()), e.text(); got != want {
			rt.Fatalf("got:\n%s\nwant:\n%s", got, want)
		}
	})
}

// Over any acyclic order every line prints once, and two lines printed one
// after the other without a marker telling them apart are ordered that way.
func TestRender_NeverShowsAnOrderTheGraphLacks(tt *testing.T) {
	rapid.Check(tt, func(rt *rapid.T) {
		n := rapid.Uint64Range(1, 9).Draw(rt, "n")
		var edges [][2]uint64
		reach := make(map[[2]uint64]bool)
		for a := uint64(1); a <= n; a++ {
			for b := a + 1; b <= n; b++ {
				if rapid.IntRange(0, 3).Draw(rt, "edge") == 0 {
					edges = append(edges, [2]uint64{a, b})
					reach[[2]uint64{a, b}] = true
				}
			}
		}
		for k := uint64(1); k <= n; k++ {
			for a := uint64(1); a <= n; a++ {
				for b := uint64(1); b <= n; b++ {
					if reach[[2]uint64{a, k}] && reach[[2]uint64{k, b}] {
						reach[[2]uint64{a, b}] = true
					}
				}
			}
		}
		rng := rand.New(rand.NewSource(rapid.Int64().Draw(rt, "seed")))
		text := string(graphOf(rt, n, edges, rng).Render())
		if again := string(graphOf(rt, n, edges, rng).Render()); again != text {
			rt.Fatalf("the output depends on the order edges were added in:\n%s\nand:\n%s", text, again)
		}

		// side[line] is the path of (conflict, side) pairs around the line.
		side := make(map[uint64][][2]int)
		var lines []uint64
		var path [][2]int
		conflicts := 0
		for l := range strings.Lines(text) {
			switch strings.TrimSuffix(l, "\n") {
			case ">>>>>>> order conflict":
				conflicts++
				path = append(path, [2]int{conflicts, 0})
			case "=======":
				path[len(path)-1][1]++
			case "<<<<<<< order conflict":
				path = path[:len(path)-1]
			default:
				var line uint64
				if _, err := fmt.Sscan(l, &line); err != nil {
					rt.Fatalf("line %q: %v", l, err)
				}
				lines = append(lines, line)
				side[line] = slices.Clone(path)
			}
		}
		if len(lines) != int(n) || len(side) != int(n) {
			rt.Fatalf("printed lines %v, want each of 1..%d once", lines, n)
		}
		apart := func(a, b uint64) bool {
			for i := range min(len(side[a]), len(side[b])) {
				if side[a][i] != side[b][i] {
					return side[a][i][0] == side[b][i][0] // two sides of one conflict
				}
			}
			return false
		}
		for i, a := range lines {
			for _, b := range lines[i+1:] {
				if !apart(a, b) && !reach[[2]uint64{a, b}] {
					rt.Fatalf("%d is printed before %d, which the graph does not order:\n%s", a, b, text)
				}
			}
		}
	})
}

// Markers appear exactly when there is no linear order, over graphs with
// cycles, nodes before the root and nodes nothing connects to it.
func TestRender_MarkersMeanNoLinearOrder(tt *testing.T) {
	rapid.Check(tt, func(rt *rapid.T) {
		g := New()
		n := rapid.Uint64Range(1, 6).Draw(rt, "n")
		node := func(i uint64) t.NodeID {
			if i == 0 {
				return t.RootNodeID
			}
			return nid("order", i)
		}
		for i := uint64(1); i <= n; i++ {
			var up []t.NodeID
			if rapid.IntRange(0, 4).Draw(rt, "anchored") > 0 {
				up = []t.NodeID{node(rapid.Uint64Range(0, i-1).Draw(rt, "up"))}
			}
			if err := g.AddNode(node(i), fmt.Appendf(nil, "%d\n", i), ph("order"), up, nil); err != nil {
				rt.Fatal(err)
			}
		}
		for range rapid.IntRange(0, 4).Draw(rt, "edges") {
			src, dest := rapid.Uint64Range(0, n).Draw(rt, "src"), rapid.Uint64Range(0, n).Draw(rt, "dest")
			if err := g.AddEdge(node(src), node(dest), ph("order")); err != nil {
				rt.Fatal(err)
			}
		}
		text := string(g.Render())
		linear := algo.LinearOrder(g) != nil
		if marked := strings.Contains(text, " conflict\n"); marked == linear {
			rt.Fatalf("linear = %v, rendered as\n%s", linear, text)
		}
		for i := uint64(1); i <= n; i++ {
			if strings.Count("\n"+text, fmt.Sprintf("\n%d\n", i)) != 1 {
				rt.Fatalf("line %d is not printed once:\n%s", i, text)
			}
		}
	})
}

// A node nothing connects to the root still prints, as a side of its own.
func TestRender_OrphanIsPrinted(tt *testing.T) {
	g := New()
	if err := g.AddNode(nid("orphan", 0), []byte("anchored\n"), ph("orphan"), []t.NodeID{t.RootNodeID}, nil); err != nil {
		tt.Fatal(err)
	}
	if err := g.AddNode(nid("orphan", 1), []byte("orphan\n"), ph("orphan"), nil, nil); err != nil {
		tt.Fatal(err)
	}
	want := ">>>>>>> order conflict\nanchored\n=======\norphan\n<<<<<<< order conflict\n"
	if got := string(g.Render()); got != want {
		tt.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
