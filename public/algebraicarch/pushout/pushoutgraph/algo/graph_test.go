package algo_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/algo"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/qc"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/store"
	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
	"github.com/stretchr/testify/require"
)

func TestTopoSort_SingleNode(tt *testing.T) {
	g := store.New()
	order := algo.TopoSort(g)
	if order == nil {
		tt.Fatal("single root node should have a topo sort")
	}
	if len(order) != 1 || order[0] != t.RootNodeID {
		tt.Fatalf("expected [root], got %v", order)
	}
}

func TestTopoSort_Diamond(tt *testing.T) {
	// root -> a, root -> b, a -> c, b -> c
	g := store.New()
	a := nid("topo1", 0)
	b := nid("topo1", 1)
	c := nid("topo1", 2)
	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("topo1"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(b, []byte("b\n"), ph("topo1"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(c, []byte("c\n"), ph("topo1"), []t.NodeID{a, b}, nil))

	order := algo.TopoSort(g)
	if order == nil {
		tt.Fatal("diamond DAG should have a topo sort")
	}
	if len(order) != 4 {
		tt.Fatalf("expected 4 nodes, got %d", len(order))
	}

	// root must come before a,b; a,b must come before c.
	pos := make(map[t.NodeID]int)
	for i, n := range order {
		pos[n] = i
	}
	if pos[t.RootNodeID] >= pos[a] || pos[t.RootNodeID] >= pos[b] {
		tt.Fatal("root must come before a and b")
	}
	if pos[a] >= pos[c] || pos[b] >= pos[c] {
		tt.Fatal("a and b must come before c")
	}
}

func TestTopoSort_CycleReturnsNil(tt *testing.T) {
	// Create a cycle by building nodes then adding a back-edge.
	g := store.New()
	a := nid("topo_cyc", 0)
	b := nid("topo_cyc", 1)
	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("topo_cyc"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(b, []byte("b\n"), ph("topo_cyc"), []t.NodeID{a}, nil))

	// Add back-edge b -> a to create cycle.
	require.NoError(tt, g.AddEdge(b, a, ph("topo_cyc_back")))

	order := algo.TopoSort(g)
	if order != nil {
		tt.Fatal("cyclic graph should return nil from TopoSort")
	}
}

func TestTarjan_Cycle(tt *testing.T) {
	g := store.New()
	a := nid("tarj_cyc", 0)
	b := nid("tarj_cyc", 1)
	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("tarj_cyc"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(b, []byte("b\n"), ph("tarj_cyc"), []t.NodeID{a}, nil))

	// Create cycle: b -> a.
	require.NoError(tt, g.AddEdge(b, a, ph("tarj_cyc_back")))

	sccs := algo.Tarjan(g)

	// Should have a multi-vertex SCC containing a and b.
	foundCycle := false
	for _, scc := range sccs {
		if len(scc) > 1 {
			foundCycle = true
			set := make(map[t.NodeID]struct{})
			for _, n := range scc {
				set[n] = struct{}{}
			}
			if _, ok := set[a]; !ok {
				tt.Fatal("cycle SCC should contain a")
			}
			if _, ok := set[b]; !ok {
				tt.Fatal("cycle SCC should contain b")
			}
		}
	}
	if !foundCycle {
		tt.Fatal("expected a multi-vertex SCC for the cycle")
	}
}

func TestTarjan_DiamondNoCycle(tt *testing.T) {
	g := store.New()
	a := nid("tarj_dia", 0)
	b := nid("tarj_dia", 1)
	c := nid("tarj_dia", 2)
	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("tarj_dia"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(b, []byte("b\n"), ph("tarj_dia"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(c, []byte("c\n"), ph("tarj_dia"), []t.NodeID{a, b}, nil))

	sccs := algo.Tarjan(g)
	for _, scc := range sccs {
		if len(scc) > 1 {
			tt.Fatalf("diamond DAG should have no multi-vertex SCC, got %v", scc)
		}
	}
}

func TestTarjan_MultipleSCCs(tt *testing.T) {
	// Create two separate cycles.
	g := store.New()
	a := nid("tarj_multi", 0)
	b := nid("tarj_multi", 1)
	c := nid("tarj_multi", 2)
	d := nid("tarj_multi", 3)

	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("tarj_multi"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(b, []byte("b\n"), ph("tarj_multi"), []t.NodeID{a}, nil))
	require.NoError(tt, g.AddNode(c, []byte("c\n"), ph("tarj_multi"), []t.NodeID{b}, nil))
	require.NoError(tt, g.AddNode(d, []byte("d\n"), ph("tarj_multi"), []t.NodeID{c}, nil))

	// Cycle 1: a <-> b
	require.NoError(tt, g.AddEdge(b, a, ph("back1")))
	// Cycle 2: c <-> d
	require.NoError(tt, g.AddEdge(d, c, ph("back2")))

	sccs := algo.Tarjan(g)
	multiVertex := 0
	for _, scc := range sccs {
		if len(scc) > 1 {
			multiVertex++
		}
	}
	// Note: a<->b and c<->d plus the chain a->b->c->d means
	// b->a creates {a,b} cycle and d->c creates {c,d} cycle.
	// But since b->c exists, a->b->c->d->c creates a larger connected component.
	// Actually: a->b->c->d->c creates a cycle through c,d. And b->a creates a cycle through a,b.
	// These are separate SCCs because there's no back-edge from {c,d} to {a,b}.
	if multiVertex < 2 {
		tt.Fatalf("expected at least 2 multi-vertex SCCs, got %d", multiVertex)
	}
}

func TestLinearOrder_Conflict(tt *testing.T) {
	// Fork: root -> {a, b}, no edge between a and b.
	g := store.New()
	a := nid("lo_conf", 0)
	b := nid("lo_conf", 1)
	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("lo_conf"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(b, []byte("b\n"), ph("lo_conf"), []t.NodeID{t.RootNodeID}, nil))

	order := algo.LinearOrder(g)
	if order != nil {
		tt.Fatal("fork should not have linear order")
	}
}

func TestLinearOrder_SingleNode(tt *testing.T) {
	g := store.New()
	order := algo.LinearOrder(g)
	if order == nil {
		tt.Fatal("single root should have linear order")
	}
	if len(order) != 1 {
		tt.Fatalf("expected 1 node, got %d", len(order))
	}
}

func TestDetectConflicts_OrderConflict(tt *testing.T) {
	g := store.New()
	a := nid("dc_order", 0)
	b := nid("dc_order", 1)
	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("dc_order"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(b, []byte("b\n"), ph("dc_order"), []t.NodeID{t.RootNodeID}, nil))

	conflicts := algo.DetectConflicts(g)
	found := false
	for _, c := range conflicts {
		if c.Kind == "order" {
			found = true
		}
	}
	if !found {
		tt.Fatal("expected order conflict for fork")
	}
}

func TestDetectConflicts_CycleConflict(tt *testing.T) {
	g := store.New()
	a := nid("dc_cycle", 0)
	b := nid("dc_cycle", 1)
	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("dc_cycle"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(b, []byte("b\n"), ph("dc_cycle"), []t.NodeID{a}, nil))
	require.NoError(tt, g.AddEdge(b, a, ph("dc_cycle_back")))

	conflicts := algo.DetectConflicts(g)
	found := false
	for _, c := range conflicts {
		if c.Kind == "cycle" {
			found = true
		}
	}
	if !found {
		tt.Fatal("expected cycle conflict")
	}
}

func TestDetectConflicts_NoConflict(tt *testing.T) {
	g := store.New()
	a := nid("dc_none", 0)
	b := nid("dc_none", 1)
	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("dc_none"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(b, []byte("b\n"), ph("dc_none"), []t.NodeID{a}, nil))

	conflicts := algo.DetectConflicts(g)
	if len(conflicts) != 0 {
		tt.Fatalf("expected no conflicts, got %v", conflicts)
	}
}

// A line edited beside another: X follows b, b is deleted. X keeps its place
// through a pseudo-edge, and nothing about it is a conflict.
func TestDetectConflicts_DeletedContextIsNoConflict(tt *testing.T) {
	g := store.New()
	a, b, c, x := nid("dc_ctx", 0), nid("dc_ctx", 1), nid("dc_ctx", 2), nid("dc_ctx_x", 0)
	for _, n := range []struct {
		id       t.NodeID
		up, down []t.NodeID
	}{
		{a, []t.NodeID{t.RootNodeID}, nil},
		{b, []t.NodeID{a}, nil},
		{c, []t.NodeID{b}, nil},
		{x, []t.NodeID{b}, []t.NodeID{c}},
	} {
		if err := g.AddNode(n.id, []byte("line\n"), n.id.Patch, n.up, n.down); err != nil {
			tt.Fatal(err)
		}
	}
	if err := g.DeleteNode(b, ph("dc_ctx_del")); err != nil {
		tt.Fatalf("DeleteNode(b): %v", err)
	}
	g.ResolvePseudoEdges()

	if conflicts := algo.DetectConflicts(g); len(conflicts) != 0 {
		tt.Fatalf("expected no conflicts, got %v", conflicts)
	}
	if order := algo.LinearOrder(g); !slices.Equal(order, []t.NodeID{t.RootNodeID, a, x, c}) {
		tt.Fatalf("order = %v, want root, a, X, c", order)
	}
}

// A node before the root is not reachable from it, so the graph has no linear
// order even though its topological order is unique.
func TestLinearOrder_NodeBeforeRootIsNotLinear(tt *testing.T) {
	g := store.New()
	o := nid("lo_before_root", 0)
	if err := g.AddNode(o, []byte("o\n"), ph("lo_before_root"), nil, []t.NodeID{t.RootNodeID}); err != nil {
		tt.Fatal(err)
	}
	if order := algo.LinearOrder(g); order != nil {
		tt.Fatalf("order = %v, want none", order)
	}
	if errs := qc.CheckInvariants(g); slices.ContainsFunc(errs, func(e error) bool { return strings.Contains(e.Error(), "LinearOrder") }) {
		tt.Fatalf("LinearOrder and DetectConflicts disagree: %v", errs)
	}
}

func TestHasConflicts_Linear(tt *testing.T) {
	g := store.New()
	a := nid("hc_lin", 0)
	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("hc_lin"), []t.NodeID{t.RootNodeID}, nil))
	if algo.HasConflicts(g) {
		tt.Fatal("linear graph should not have conflicts")
	}
}

func TestHasConflicts_Fork(tt *testing.T) {
	g := store.New()
	a := nid("hc_fork", 0)
	b := nid("hc_fork", 1)
	require.NoError(tt, g.AddNode(a, []byte("a\n"), ph("hc_fork"), []t.NodeID{t.RootNodeID}, nil))
	require.NoError(tt, g.AddNode(b, []byte("b\n"), ph("hc_fork"), []t.NodeID{t.RootNodeID}, nil))
	if !algo.HasConflicts(g) {
		tt.Fatal("fork should have conflicts")
	}
}

// A deep linear chain must not blow the stack — the iterative Tarjan should
// handle arbitrary depth bounded only by available memory.
func TestTarjan_DeepChainNoStackOverflow(tt *testing.T) {
	const n = 100_000
	g := store.New()
	prev := t.RootNodeID
	for i := range n {
		id := nid("deep", uint64(i))
		if err := g.AddNode(id, []byte("x\n"), ph("deep"), []t.NodeID{prev}, nil); err != nil {
			tt.Fatalf("AddNode %d: %v", i, err)
		}
		prev = id
	}
	sccs := algo.Tarjan(g)
	// Linear chain: every SCC is a singleton; total n+1 (root included).
	if len(sccs) != n+1 {
		tt.Fatalf("expected %d SCCs, got %d", n+1, len(sccs))
	}
}

// A live node unreachable from root must be reported as an "orphan"
// conflict: it breaks the linear order without forking or cycling, so
// without this kind HasConflicts()==true came with an empty conflict
// list and the UI had nothing to show.
func TestDetectConflicts_Orphan(tt *testing.T) {
	g := store.New()
	a := nid("orph", 0)
	if err := g.AddNode(a, []byte("anchored\n"), ph("orph"), []t.NodeID{t.RootNodeID}, nil); err != nil {
		tt.Fatal(err)
	}
	stranded := nid("orph_stranded", 0)
	if err := g.AddNode(stranded, []byte("stranded\n"), ph("orph_stranded"), nil, nil); err != nil {
		tt.Fatal(err)
	}
	g.ResolvePseudoEdges()

	if algo.LinearOrder(g) != nil {
		tt.Fatal("setup: a stranded node must break the linear order")
	}
	found := false
	for _, c := range algo.DetectConflicts(g) {
		if c.Kind == "orphan" && len(c.Nodes) == 1 && c.Nodes[0] == stranded {
			found = true
		}
	}
	if !found {
		tt.Fatalf("expected an orphan conflict for %v, got %v", stranded, algo.DetectConflicts(g))
	}
}

// TopoSort output must not depend on map iteration order: repeated runs
// over the same non-uniquely-ordered graph yield the same sequence.
func TestTopoSort_Deterministic(tt *testing.T) {
	g := store.New()
	// A fork: root -> {x, y} with no order between x and y.
	x := nid("det", 0)
	y := nid("det", 1)
	if err := g.AddNode(x, []byte("x\n"), ph("det"), []t.NodeID{t.RootNodeID}, nil); err != nil {
		tt.Fatal(err)
	}
	if err := g.AddNode(y, []byte("y\n"), ph("det"), []t.NodeID{t.RootNodeID}, nil); err != nil {
		tt.Fatal(err)
	}
	g.ResolvePseudoEdges()

	first := algo.TopoSort(g)
	for range 32 {
		if got := algo.TopoSort(g); !slices.Equal(got, first) {
			tt.Fatalf("TopoSort not deterministic: %v vs %v", got, first)
		}
	}
}
