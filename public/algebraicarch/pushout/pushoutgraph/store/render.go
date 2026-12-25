package store

import (
	"bytes"
	"maps"
	"slices"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/algo"
	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

// Render produces the text output of the pushoutgraph's live subgraph.
// If the graph is linearly ordered, returns clean file content.
// If there are conflicts, returns content with conflict markers.
//
// Render mutates the pushoutgraph: it calls ResolvePseudoEdges() so the live
// subgraph is consistent before traversal. Callers that need a read-only
// view should snapshot via Clone() first.
func (inst *PushoutGraph) Render() []byte {
	inst.ResolvePseudoEdges()

	// Try the simple case first.
	order := algo.LinearOrder(inst)
	if order != nil {
		return inst.renderLinear(order)
	}

	return inst.renderWithConflicts()
}

// renderLinear renders a linearly ordered pushoutgraph to plain text.
func (inst *PushoutGraph) renderLinear(order []t.NodeID) []byte {
	var buf bytes.Buffer
	for _, id := range order {
		if id == t.RootNodeID {
			continue
		}
		buf.Write(inst.contents[id])
	}
	return buf.Bytes()
}

// renderWithConflicts renders a live subgraph that has no linear order.
//
// Lines the graph orders are printed in that order, without markers. An order
// conflict encloses lines the graph does not order in full. Its sides are
// unordered against each other and can hold conflicts of their own. Where
// lines are partly ordered in a way no such nesting expresses (a before c, b
// before c and d), each is a side of its own and the order among them is not
// shown. The members of a cycle are printed as one cycle conflict. A node not
// reachable from the root is unordered against the root and so against the
// lines after it, also when it comes before the root. Every live line is
// printed once.
//
// The time taken grows with the number of lines and edges times the depth to
// which conflicts nest.
//
// The output is a function of the graph, not of the order patches were
// applied in: sides are sorted by their smallest node, cycle members by node.
func (inst *PushoutGraph) renderWithConflicts() []byte {
	sccs := algo.Tarjan(inst)
	slices.Reverse(sccs) // sinks first to sources first: a topological order
	r := conflictRenderer{
		g:      inst,
		sccs:   sccs,
		succ:   make([][]int, len(sccs)),
		pos:    make([]int, len(sccs)),
		region: make([]int, len(sccs)),
	}
	index := make(map[t.NodeID]int)
	all := make([]int, len(sccs))
	for i, scc := range sccs {
		slices.SortFunc(scc, t.CompareNodeID)
		all[i] = i
		for _, v := range scc {
			index[v] = i
		}
	}
	root := index[t.RootNodeID]
	for i, scc := range sccs {
		for _, v := range scc {
			for w := range inst.LiveChildren(v) {
				if j, live := index[w]; live && j != i && j != root {
					r.succ[i] = append(r.succ[i], j)
				}
			}
		}
		slices.Sort(r.succ[i])
		r.succ[i] = slices.Compact(r.succ[i])
	}
	r.render(all)
	return r.buf.Bytes()
}

// conflictRenderer renders the condensation of a live subgraph: its SCCs in a
// topological order, named by their index, and the edges between them. A
// region is an ascending list of such indices that holds every SCC on a path
// between two of its own.
type conflictRenderer struct {
	g    *PushoutGraph
	sccs [][]t.NodeID
	succ [][]int
	buf  bytes.Buffer

	// pos and region give an SCC's place in the region entered last that
	// holds it; regions counts the regions entered.
	pos     []int
	region  []int
	regions int
}

type renderFrame struct {
	text    string
	members []int
	sccIdx  int
}

// render prints a region iteratively: its ordered parts one after the other,
// each part of several SCCs as an order conflict. Using an explicit work stack
// prevents goroutine stack overflow on deeply nested conflicts.
func (inst *conflictRenderer) render(rootMembers []int) {
	stack := []renderFrame{{members: rootMembers, sccIdx: -1}}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if top.text != "" {
			inst.buf.WriteString(top.text)
			continue
		}
		if top.sccIdx >= 0 {
			inst.renderSCC(inst.sccs[top.sccIdx])
			continue
		}
		parts := inst.series(top.members)
		for pIdx := len(parts) - 1; pIdx >= 0; pIdx-- {
			part := parts[pIdx]
			if len(part) == 1 {
				stack = append(stack, renderFrame{sccIdx: part[0]})
				continue
			}
			sides := inst.sides(part)
			stack = append(stack, renderFrame{text: "<<<<<<< order conflict\n", sccIdx: -1})
			for i := len(sides) - 1; i >= 0; i-- {
				stack = append(stack, renderFrame{members: sides[i], sccIdx: -1})
				if i > 0 {
					stack = append(stack, renderFrame{text: "=======\n", sccIdx: -1})
				}
			}
			stack = append(stack, renderFrame{text: ">>>>>>> order conflict\n", sccIdx: -1})
		}
	}
}

func (inst *conflictRenderer) renderSCC(scc []t.NodeID) {
	cycle := algo.IsCycle(inst.g, scc)
	if cycle {
		inst.buf.WriteString(">>>>>>> cycle conflict\n")
	}
	for _, v := range scc {
		inst.buf.Write(inst.g.contents[v]) // the root has none
	}
	if cycle {
		inst.buf.WriteString("<<<<<<< cycle conflict\n")
	}
}

// enter makes members the current region and returns the test for an SCC
// being in it.
func (inst *conflictRenderer) enter(members []int) (holds func(v int) bool) {
	inst.regions++
	current := inst.regions
	for i, v := range members {
		inst.pos[v] = i
		inst.region[v] = current
	}
	return func(v int) bool { return inst.region[v] == current }
}

// series cuts a region into the most parts such that everything in one part
// comes before everything in the next.
//
// A cut after position i holds when every sink of the prefix up to i has an
// edge to every source of the rest: a path from such a sink to such a source
// has no room for a node between them. A node is a sink of the prefixes from
// itself to just before its first successor, a source of the rests from its
// last predecessor to just before itself, and an edge joins the two on the
// overlap, so running sums count all three for every cut in one pass.
func (inst *conflictRenderer) series(members []int) (parts [][]int) {
	holds := inst.enter(members)
	n := len(members)
	firstSucc := make([]int, n)
	lastPred := make([]int, n)
	for i := range members {
		firstSucc[i] = n
	}
	for i, v := range members {
		for _, w := range inst.succ[v] {
			if holds(w) {
				j := inst.pos[w]
				firstSucc[i] = min(firstSucc[i], j)
				lastPred[j] = max(lastPred[j], i)
			}
		}
	}
	sinks, sources, edges := make([]int, n+1), make([]int, n+1), make([]int, n+1)
	for i, v := range members {
		sinks[i]++
		sinks[firstSucc[i]]--
		sources[lastPred[i]]++
		sources[i]--
		for _, w := range inst.succ[v] {
			if holds(w) && lastPred[inst.pos[w]] < firstSucc[i] {
				edges[lastPred[inst.pos[w]]]++
				edges[firstSucc[i]]--
			}
		}
	}
	start, nSinks, nSources, nEdges := 0, 0, 0, 0
	for i := range n - 1 {
		nSinks += sinks[i]
		nSources += sources[i]
		nEdges += edges[i]
		if nEdges == nSinks*nSources {
			parts = append(parts, members[start:i+1])
			start = i + 1
		}
	}
	parts = append(parts, members[start:])
	return
}

// sides splits a part series could not cut into the sides of its conflict:
// the components no edge joins, or every SCC by itself when edges join all.
func (inst *conflictRenderer) sides(part []int) (sides [][]int) {
	holds := inst.enter(part)
	parent := make([]int, len(part))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	for i, v := range part {
		for _, w := range inst.succ[v] {
			if holds(w) {
				parent[find(i)] = find(inst.pos[w])
			}
		}
	}
	byRoot := make(map[int][]int)
	for i, v := range part {
		byRoot[find(i)] = append(byRoot[find(i)], v)
	}
	if len(byRoot) > 1 {
		sides = slices.Collect(maps.Values(byRoot))
	} else {
		sides = slices.Collect(slices.Chunk(part, 1))
	}
	smallest := func(side []int) t.NodeID {
		least := inst.sccs[side[0]][0]
		for _, v := range side[1:] {
			if id := inst.sccs[v][0]; t.CompareNodeID(id, least) < 0 {
				least = id
			}
		}
		return least
	}
	slices.SortFunc(sides, func(a, b []int) int { return t.CompareNodeID(smallest(a), smallest(b)) })
	return
}

// RenderLines returns the rendered output split into lines (each line keeps
// its trailing newline; the final line keeps whatever it ended with).
func (inst *PushoutGraph) RenderLines() []string {
	content := inst.Render()
	if len(content) == 0 {
		return nil
	}
	parts := bytes.SplitAfter(content, []byte{'\n'})
	// SplitAfter leaves a trailing empty element if content ends with '\n'.
	if len(parts) > 0 && len(parts[len(parts)-1]) == 0 {
		parts = parts[:len(parts)-1]
	}
	lines := make([]string, len(parts))
	for i, p := range parts {
		lines[i] = string(p)
	}
	return lines
}
