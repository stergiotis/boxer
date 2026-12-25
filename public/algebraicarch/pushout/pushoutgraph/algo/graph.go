// Package algo provides pure graph algorithms operating on the GraphReaderI
// interface. It has no knowledge of the concrete PushoutGraph implementation.
package algo

import (
	"cmp"
	"container/heap"
	"slices"

	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

// Tarjan computes strongly connected components of the live subgraph.
// Returns SCCs in reverse topological order (sinks first).
// Multi-vertex SCCs indicate cyclic conflicts.
//
// The implementation is iterative — a recursive Tarjan walks one stack
// frame per graph vertex, which blows the goroutine stack on long files.
// We instead maintain an explicit work stack of frames; lowlink propagation
// happens when a frame is popped (the equivalent of a recursive return).
//
// Precondition: ResolvePseudoEdges must have been called.
func Tarjan(g t.GraphReaderI) [][]t.NodeID {
	index := 0
	var sccStack []t.NodeID
	onStack := make(map[t.NodeID]bool)
	indices := make(map[t.NodeID]int)
	lowlinks := make(map[t.NodeID]int)
	var sccs [][]t.NodeID

	// frame holds the state we'd otherwise carry across a recursive call.
	type frame struct {
		v        t.NodeID
		children []t.NodeID
		i        int
	}
	var work []frame

	visit := func(v t.NodeID) {
		indices[v] = index
		lowlinks[v] = index
		index++
		sccStack = append(sccStack, v)
		onStack[v] = true
		work = append(work, frame{v: v, children: slices.Collect(g.LiveChildren(v))})
	}

	popSCC := func(v t.NodeID) {
		var scc []t.NodeID
		for {
			w := sccStack[len(sccStack)-1]
			sccStack = sccStack[:len(sccStack)-1]
			onStack[w] = false
			scc = append(scc, w)
			if w == v {
				break
			}
		}
		sccs = append(sccs, scc)
	}

	for root := range g.AllLiveNodes() {
		if _, ok := indices[root]; ok {
			continue
		}
		visit(root)
		for len(work) > 0 {
			top := &work[len(work)-1]
			if top.i < len(top.children) {
				w := top.children[top.i]
				top.i++
				if !g.IsLive(w) {
					continue
				}
				if _, ok := indices[w]; !ok {
					visit(w)
					continue
				}
				if onStack[w] && indices[w] < lowlinks[top.v] {
					lowlinks[top.v] = indices[w]
				}
				continue
			}
			// All children processed — equivalent of a recursive return.
			v := top.v
			if lowlinks[v] == indices[v] {
				popSCC(v)
			}
			work = work[:len(work)-1]
			if len(work) > 0 {
				parent := &work[len(work)-1]
				if lowlinks[v] < lowlinks[parent.v] {
					lowlinks[parent.v] = lowlinks[v]
				}
			}
		}
	}

	return sccs
}

// nodeIDHeap is a min-heap of NodeIDs ordered by CompareNodeID.
type nodeIDHeap []t.NodeID

func (h nodeIDHeap) Len() int           { return len(h) }
func (h nodeIDHeap) Less(i, j int) bool { return t.CompareNodeID(h[i], h[j]) < 0 }
func (h nodeIDHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *nodeIDHeap) Push(x any)        { *h = append(*h, x.(t.NodeID)) }
func (h *nodeIDHeap) Pop() any {
	old := *h
	n := len(old)
	v := old[n-1]
	*h = old[:n-1]
	return v
}

// TopoSort returns a topological ordering of the live subgraph.
// Returns nil if the graph contains cycles.
//
// The result is canonical and replica-independent: every ready vertex is
// drawn from a min-heap ordered by CompareNodeID, so adjacency-list apply
// order never leaks into the output when the order is not unique.
//
// Precondition: ResolvePseudoEdges must have been called.
func TopoSort(g t.GraphReaderI) []t.NodeID {
	// Lexicographically smallest Kahn's algorithm.
	inDegree := make(map[t.NodeID]int)
	for v := range g.AllLiveNodes() {
		if _, ok := inDegree[v]; !ok {
			inDegree[v] = 0
		}
		for w := range g.LiveChildren(v) {
			if g.IsLive(w) {
				inDegree[w]++
			}
		}
	}

	ready := make(nodeIDHeap, 0, len(inDegree))
	for v, deg := range inDegree {
		if deg == 0 {
			ready = append(ready, v)
		}
	}
	heap.Init(&ready)

	order := make([]t.NodeID, 0, len(inDegree))
	for len(ready) > 0 {
		v := heap.Pop(&ready).(t.NodeID)
		order = append(order, v)
		for w := range g.LiveChildren(v) {
			if !g.IsLive(w) {
				continue
			}
			inDegree[w]--
			if inDegree[w] == 0 {
				heap.Push(&ready, w)
			}
		}
	}

	if len(order) != len(inDegree) {
		return nil // cycle
	}
	return order
}

// LinearOrder returns a unique linear ordering of the live nodes, or nil
// if the graph is not linearly ordered (i.e., there are conflicts).
// A linear order exists iff the topological sort is unique, meaning every
// consecutive pair has a direct edge between them, and starts at the root: a
// node before the root is not reachable from it.
//
// Precondition: ResolvePseudoEdges must have been called.
func LinearOrder(g t.GraphReaderI) []t.NodeID {
	order := TopoSort(g)
	if order == nil {
		return nil // cycles
	}
	if len(order) > 0 && order[0] != t.RootNodeID {
		return nil // a node before the root — conflict
	}

	// Check uniqueness: each consecutive pair must have a direct edge.
	for i := 0; i < len(order)-1; i++ {
		hasEdge := false
		for w := range g.LiveChildren(order[i]) {
			if w == order[i+1] {
				hasEdge = true
				break
			}
		}
		if !hasEdge {
			return nil // not unique — conflict
		}
	}
	return order
}

// HasConflicts returns true if the live subgraph is not linearly ordered.
//
// Precondition: ResolvePseudoEdges must have been called.
func HasConflicts(g t.GraphReaderI) bool {
	return LinearOrder(g) == nil
}

// ConflictInfo describes a detected conflict.
//
// For "order" conflicts, Nodes[0] is the common parent and Nodes[1:] the
// incomparable children. "cycle" lists the SCC members and "orphan" the
// single unreachable node. Each kind breaks the linear order: LinearOrder
// returns nil exactly when at least one conflict is reported.
//
// A live node whose neighbours are deleted is not a conflict: pseudo-edges
// keep its place, and every edit of a line leaves such nodes.
type ConflictInfo struct {
	Kind  string     // "order" (fork), "cycle", "orphan"
	Nodes []t.NodeID // involved nodes
}

// DetectConflicts returns a list of all conflicts in the live subgraph.
//
// The result is deterministic and replica-independent: both the conflict
// list and the nodes within each conflict are sorted by CompareNodeID
// (Kind first), so two repos that converged on the same graph report the
// same conflicts in the same order even though their adjacency lists are
// in differing apply order. Sorting changes only the order, never the
// set, so the qc invariant-13 cross-check (LinearOrder()==nil iff a
// conflict is reported) is unaffected.
//
// Precondition: ResolvePseudoEdges must have been called.
func DetectConflicts(g t.GraphReaderI) []ConflictInfo {
	var conflicts []ConflictInfo

	// Cyclic conflicts: multi-vertex SCCs, plus single-vertex SCCs with
	// a self-edge — Tarjan reports those as singletons, but a self-loop
	// is a cycle and TopoSort refuses to order it (found by the snapshot
	// fuzzer via qc invariant 13: LinearOrder()==nil with an empty
	// conflict list).
	sccs := Tarjan(g)
	for _, scc := range sccs {
		if IsCycle(g, scc) {
			members := slices.Clone(scc)
			slices.SortFunc(members, t.CompareNodeID)
			conflicts = append(conflicts, ConflictInfo{
				Kind:  "cycle",
				Nodes: members,
			})
		}
	}

	// Order conflicts: nodes with multiple live children that have
	// no ordering between them (forks in the DAG). Children are sorted and
	// deduplicated so parallel edges do not emit duplicate conflict entries
	// and emitted pairs are replica-independent.
	for v := range g.AllLiveNodes() {
		children := slices.Collect(g.LiveChildren(v))
		if len(children) <= 1 {
			continue
		}
		slices.SortFunc(children, t.CompareNodeID)
		children = slices.Compact(children)
		for i := range len(children) {
			for j := i + 1; j < len(children); j++ {
				if !hasPath(g, children[i], children[j]) && !hasPath(g, children[j], children[i]) {
					conflicts = append(conflicts, ConflictInfo{
						Kind:  "order",
						Nodes: []t.NodeID{v, children[i], children[j]},
					})
				}
			}
		}
	}

	// Orphan conflicts: live nodes unreachable from the root through
	// live+pseudo edges. They have no anchored position, so no linear
	// order exists — yet they fork nothing and cycle nowhere, which made
	// the detector incomplete with respect to LinearOrder before this
	// kind existed (HasConflicts()==true with an empty conflict list).
	reachable := make(map[t.NodeID]struct{})
	stack := []t.NodeID{t.RootNodeID}
	for len(stack) > 0 {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, ok := reachable[v]; ok {
			continue
		}
		reachable[v] = struct{}{}
		for w := range g.LiveChildren(v) {
			if g.IsLive(w) {
				stack = append(stack, w)
			}
		}
	}
	for v := range g.AllLiveNodes() {
		if _, ok := reachable[v]; !ok {
			conflicts = append(conflicts, ConflictInfo{
				Kind:  "orphan",
				Nodes: []t.NodeID{v},
			})
		}
	}

	slices.SortFunc(conflicts, compareConflict)
	return conflicts
}

// compareConflict orders conflicts deterministically so DetectConflicts'
// output is stable across replicas, whose adjacency lists differ by apply
// order: Kind first, then the involved nodes lexicographically by
// CompareNodeID, then by count.
func compareConflict(a, b ConflictInfo) int {
	if a.Kind != b.Kind {
		return cmp.Compare(a.Kind, b.Kind)
	}
	for i := 0; i < min(len(a.Nodes), len(b.Nodes)); i++ {
		if c := t.CompareNodeID(a.Nodes[i], b.Nodes[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a.Nodes), len(b.Nodes))
}

// IsCycle reports whether an SCC of g is a cycle: several nodes, or one with a
// live or pseudo edge to itself.
func IsCycle(g t.GraphReaderI, scc []t.NodeID) bool {
	if len(scc) > 1 {
		return true
	}
	for w := range g.LiveChildren(scc[0]) {
		if w == scc[0] {
			return true
		}
	}
	return false
}

// hasPath checks if there is a directed path from src to dest in the live subgraph.
func hasPath(g t.GraphReaderI, src, dest t.NodeID) bool {
	visited := make(map[t.NodeID]struct{})
	stack := []t.NodeID{src}
	for len(stack) > 0 {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if v == dest {
			return true
		}
		if _, ok := visited[v]; ok {
			continue
		}
		visited[v] = struct{}{}
		for w := range g.LiveChildren(v) {
			if g.IsLive(w) {
				stack = append(stack, w)
			}
		}
	}
	return false
}
