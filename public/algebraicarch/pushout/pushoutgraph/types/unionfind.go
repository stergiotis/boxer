package types

import "slices"

// UnionFind maintains a partition of deleted NodeIDs into connected components
// using union-by-size with per-component member tracking.
//
// Maintaining explicit component membership makes Members O(|C| log |C|)
// (instead of scanning all historical tombstones in O(D)), enables O(|C|)
// component removal without orphaned parent pointers, and guarantees that
// read-only queries (FindReadOnly, Members, Representatives) never mutate
// internal maps — making concurrent reads under a shared lock race-free.
type UnionFind struct {
	parent  map[NodeID]NodeID
	members map[NodeID]map[NodeID]struct{}
}

// NewUnionFind creates an empty UnionFind.
func NewUnionFind() *UnionFind {
	return &UnionFind{
		parent:  make(map[NodeID]NodeID),
		members: make(map[NodeID]map[NodeID]struct{}),
	}
}

// Add registers a NodeID as its own singleton set if not already present.
func (inst *UnionFind) Add(id NodeID) {
	if _, ok := inst.parent[id]; !ok {
		inst.parent[id] = id
		inst.members[id] = map[NodeID]struct{}{id: {}}
	}
}

// Contains returns true if id is tracked in the UnionFind.
func (inst *UnionFind) Contains(id NodeID) bool {
	_, ok := inst.parent[id]
	return ok
}

// FindReadOnly returns the representative of id's component without mutating
// any internal map. Returns id itself if id is not tracked.
func (inst *UnionFind) FindReadOnly(id NodeID) NodeID {
	cur := id
	for {
		p, ok := inst.parent[cur]
		if !ok {
			return cur
		}
		if p == cur {
			return cur
		}
		if _, pOK := inst.parent[p]; !pOK {
			return cur
		}
		cur = p
	}
}

// Find returns the representative of id's component with path compression.
// If id is not present, returns id without mutating the parent map.
func (inst *UnionFind) Find(id NodeID) NodeID {
	p, ok := inst.parent[id]
	if !ok {
		return id
	}
	if p == id {
		return id
	}
	root := inst.FindReadOnly(id)
	cur := id
	for cur != root {
		next, ok := inst.parent[cur]
		if !ok || next == cur {
			break
		}
		inst.parent[cur] = root
		cur = next
	}
	return root
}

// Union merges the components containing a and b, returning the new representative.
func (inst *UnionFind) Union(a, b NodeID) NodeID {
	inst.Add(a)
	inst.Add(b)
	ra := inst.Find(a)
	rb := inst.Find(b)
	if ra == rb {
		return ra
	}
	ma := inst.members[ra]
	mb := inst.members[rb]
	// Union by size: attach the smaller component to the larger root.
	if len(ma) < len(mb) {
		ra, rb = rb, ra
		ma, mb = mb, ma
	}
	inst.parent[rb] = ra
	for m := range mb {
		inst.parent[m] = ra
		ma[m] = struct{}{}
	}
	delete(inst.members, rb)
	return ra
}

// SameSet returns true if a and b belong to the same component.
func (inst *UnionFind) SameSet(a, b NodeID) bool {
	if !inst.Contains(a) || !inst.Contains(b) {
		return false
	}
	return inst.FindReadOnly(a) == inst.FindReadOnly(b)
}

// Remove deletes a single id from the UnionFind, promoting a surviving peer
// if id was the component representative so no dangling parent pointers or
// removed-node resurrections can occur.
func (inst *UnionFind) Remove(id NodeID) {
	if !inst.Contains(id) {
		return
	}
	rep := inst.FindReadOnly(id)
	delete(inst.parent, id)
	comp := inst.members[rep]
	delete(comp, id)
	if len(comp) == 0 {
		delete(inst.members, rep)
		return
	}
	if rep == id {
		// Elect a deterministic surviving representative (smallest NodeID)
		// and repoint every member to it.
		var newRep NodeID
		first := true
		for m := range comp {
			if first || CompareNodeID(m, newRep) < 0 {
				newRep = m
				first = false
			}
		}
		delete(inst.members, rep)
		inst.members[newRep] = comp
		for m := range comp {
			inst.parent[m] = newRep
		}
		return
	}
	// id was a non-root member; repoint any node whose direct parent was id
	// straight to rep so no path ever traverses the removed id.
	for m := range comp {
		if inst.parent[m] == id {
			inst.parent[m] = rep
		}
	}
}

// RemoveComponent deletes id's entire component in O(|C|) time.
func (inst *UnionFind) RemoveComponent(id NodeID) {
	if !inst.Contains(id) {
		return
	}
	rep := inst.FindReadOnly(id)
	comp := inst.members[rep]
	for m := range comp {
		delete(inst.parent, m)
	}
	delete(inst.members, rep)
}

// Representatives returns all distinct component representatives sorted by
// CompareNodeID without mutating the UnionFind.
func (inst *UnionFind) Representatives() []NodeID {
	reps := make([]NodeID, 0, len(inst.members))
	for rep := range inst.members {
		reps = append(reps, rep)
	}
	slices.SortFunc(reps, CompareNodeID)
	return reps
}

// Members returns all NodeIDs in the component containing id, sorted by
// CompareNodeID without mutating the UnionFind.
func (inst *UnionFind) Members(id NodeID) []NodeID {
	if !inst.Contains(id) {
		return nil
	}
	rep := inst.FindReadOnly(id)
	comp := inst.members[rep]
	out := make([]NodeID, 0, len(comp))
	for m := range comp {
		out = append(out, m)
	}
	slices.SortFunc(out, CompareNodeID)
	return out
}

// Clone returns an independent deep copy of the UnionFind.
func (inst *UnionFind) Clone() *UnionFind {
	out := &UnionFind{
		parent:  make(map[NodeID]NodeID, len(inst.parent)),
		members: make(map[NodeID]map[NodeID]struct{}, len(inst.members)),
	}
	for k, v := range inst.parent {
		out.parent[k] = v
	}
	for rep, comp := range inst.members {
		cp := make(map[NodeID]struct{}, len(comp))
		for m := range comp {
			cp[m] = struct{}{}
		}
		out.members[rep] = cp
	}
	return out
}
