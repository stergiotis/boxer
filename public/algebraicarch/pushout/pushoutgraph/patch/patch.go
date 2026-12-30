// Package patch provides patch construction, application, and dependency
// tracking for the pushout revision control system.
package patch

import (
	"bytes"
	"errors"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"

	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

// ChangeKindE identifies the type of atomic operation in a patch.
type ChangeKindE uint8

const (
	ChangeKindNewNode    ChangeKindE = iota // Add a new node with content
	ChangeKindDeleteNode                    // Tombstone an existing node
	ChangeKindNewEdge                       // Add an ordering edge between existing nodes
)

// Change is a single atomic operation in a patch.
type Change struct {
	Kind ChangeKindE

	// For NewNode:
	NodeID      t.NodeID   // ID of the new node
	Content     []byte     // Content of the new node
	UpContext   []t.NodeID // Nodes that should precede this one
	DownContext []t.NodeID // Nodes that should follow this one

	// For DeleteNode:
	// NodeID is reused

	// For NewEdge:
	Src  t.NodeID // Edge source
	Dest t.NodeID // Edge destination
}

// Patch is a set of changes with metadata and dependency tracking.
// A patch's identity is the keyed BLAKE3 digest of the CBOR identity
// item over its canonicalized dependency set plus its changes (see
// ComputeHash and identityform.go).
type Patch struct {
	Hash         t.PatchHash
	Author       string
	Description  string
	Dependencies []t.PatchHash // Patches that must be applied before this one
	Changes      []Change
}

// canonicalDeps returns a sorted, deduplicated copy of deps.
func canonicalDeps(deps []t.PatchHash) (out []t.PatchHash) {
	out = slices.Clone(deps)
	slices.SortFunc(out, func(a, b t.PatchHash) int { return bytes.Compare(a[:], b[:]) })
	out = slices.Compact(out)
	return
}

// changesForHash returns inst.Changes with any post-fixup self-references
// (NodeID.Patch == inst.Hash) rewritten back to PlaceholderHash. When
// inst.Hash is zero (the first call from NewPatch, before fixup), the
// changes are returned unmodified.
func (inst *Patch) changesForHash() (out []Change) {
	if inst.Hash.IsZero() {
		out = inst.Changes
		return
	}
	out = make([]Change, len(inst.Changes))
	defixup := func(id t.NodeID) (rewritten t.NodeID) {
		rewritten = id
		if id.Patch == inst.Hash {
			rewritten.Patch = t.PlaceholderHash
		}
		return
	}
	for i, c := range inst.Changes {
		out[i] = c
		out[i].NodeID = defixup(c.NodeID)
		if len(c.UpContext) > 0 {
			up := make([]t.NodeID, len(c.UpContext))
			for j, n := range c.UpContext {
				up[j] = defixup(n)
			}
			out[i].UpContext = up
		}
		if len(c.DownContext) > 0 {
			down := make([]t.NodeID, len(c.DownContext))
			for j, n := range c.DownContext {
				down[j] = defixup(n)
			}
			out[i].DownContext = down
		}
		out[i].Src = defixup(c.Src)
		out[i].Dest = defixup(c.Dest)
	}
	return
}

// NewPatch creates a patch from a list of changes, computing its hash.
//
// The changes (and their context slices) are deep-copied before the
// placeholder fixup below rewrites NodeIDs: callers keep ownership of
// their slice and can reuse it — building a second patch from the same
// changes must see the original placeholders, not this patch's hash.
// Content byte slices are shared and treated as immutable.
func NewPatch(author string, description string, deps []t.PatchHash, changes []Change) (inst *Patch) {
	owned := make([]Change, len(changes))
	for i, c := range changes {
		owned[i] = c
		owned[i].UpContext = slices.Clone(c.UpContext)
		owned[i].DownContext = slices.Clone(c.DownContext)
	}
	inst = &Patch{
		Author:       author,
		Description:  description,
		Dependencies: canonicalDeps(deps),
		Changes:      owned,
	}
	inst.Hash = inst.ComputeHash()

	// Fix up NodeIDs: replace placeholder hashes (0xFF...) with the real
	// hash — for every change kind, mirroring changesForHash's
	// unconditional de-fixup (a DeleteNode aimed at a node introduced by
	// this same patch must resolve too).
	for i := range inst.Changes {
		c := &inst.Changes[i]
		if c.NodeID.Patch.IsPlaceholder() {
			c.NodeID.Patch = inst.Hash
		}
		for j := range c.UpContext {
			if c.UpContext[j].Patch.IsPlaceholder() {
				c.UpContext[j].Patch = inst.Hash
			}
		}
		for j := range c.DownContext {
			if c.DownContext[j].Patch.IsPlaceholder() {
				c.DownContext[j].Patch = inst.Hash
			}
		}
		if c.Src.Patch.IsPlaceholder() {
			c.Src.Patch = inst.Hash
		}
		if c.Dest.Patch.IsPlaceholder() {
			c.Dest.Patch = inst.Hash
		}
	}

	// Do NOT recompute hash after fixup. The hash is derived from the
	// original changes with placeholders, just like ojo/pijul. This ensures
	// the patch identity is stable and the fixed-up NodeIDs correctly
	// reference this patch's hash.
	return
}

// Apply applies the patch to a graph store.
// Changes are applied in order: NewNode and NewEdge first, then DeleteNode.
// After applying, ResolvePseudoEdges is called.
//
// Apply is all-or-nothing. Every change is validated against the store
// (pass 0) before the first mutation, so a patch with a missing context,
// a duplicate node or a dangling delete target leaves the store untouched
// instead of half-applied. Should the store still reject a mutation after
// that (a decorated or remote store, an injected fault), the changes
// already applied are reverted in reverse order before the error is
// returned — relying on GraphWriterI's per-call atomicity for the
// rejected call itself. A rollback failure is joined onto the error.
//
// Applying the same patch twice: a patch that introduces nodes is
// rejected by pass 0 with ErrNodeExists and the store stays as after the
// first application; a patch of only DeleteNode/NewEdge changes is a
// no-op on the second application (deleter sets and edges deduplicate)
// and returns nil.
func (inst *Patch) Apply(g t.GraphStoreI) (err error) {
	err = inst.validateAgainst(g)
	if err != nil {
		err = eb.Build().Stringer("hash", inst.Hash).Errorf("apply: %w", err)
		return
	}
	applied := make([]Change, 0, len(inst.Changes))
	rollback := func(ferr error) error {
		if rerr := inst.revert(g, applied); rerr != nil {
			ferr = errors.Join(ferr, eb.Build().Stringer("hash", inst.Hash).Errorf("apply rollback: %w", rerr))
		}
		return ferr
	}
	// Pass 1: non-deletion changes.
	for _, c := range inst.Changes {
		switch c.Kind {
		case ChangeKindNewNode:
			err = g.AddNode(c.NodeID, c.Content, inst.Hash, c.UpContext, c.DownContext)
			if err != nil {
				err = rollback(eb.Build().Stringer("nodeID", c.NodeID).Errorf("apply NewNode: %w", err))
				return
			}
			applied = append(applied, c)
		case ChangeKindNewEdge:
			err = g.AddEdge(c.Src, c.Dest, inst.Hash)
			if err != nil {
				err = rollback(eb.Build().Stringer("src", c.Src).Stringer("dest", c.Dest).Errorf("apply NewEdge: %w", err))
				return
			}
			applied = append(applied, c)
		}
	}
	// Pass 2: deletions (after additions to handle ordering).
	for _, c := range inst.Changes {
		if c.Kind != ChangeKindDeleteNode {
			continue
		}
		err = g.DeleteNode(c.NodeID, inst.Hash)
		if err != nil {
			err = rollback(eb.Build().Stringer("nodeID", c.NodeID).Errorf("apply DeleteNode: %w", err))
			return
		}
		applied = append(applied, c)
	}
	g.ResolvePseudoEdges()
	return
}

// validateAgainst checks every change against the current graph state
// before any mutation, accounting for nodes this patch itself introduces
// earlier in the change list. Error wording mirrors the store's own
// messages so callers match on the same strings either way.
func (inst *Patch) validateAgainst(g t.GraphReaderI) (err error) {
	willExist := make(map[t.NodeID]struct{})
	exists := func(id t.NodeID) bool {
		if _, ok := willExist[id]; ok {
			return true
		}
		return g.HasNode(id)
	}
	for _, c := range inst.Changes {
		switch c.Kind {
		case ChangeKindNewNode:
			if exists(c.NodeID) {
				err = eb.Build().Stringer("nodeID", c.NodeID).Errorf("node: %w", ErrNodeExists)
				return
			}
			for _, up := range c.UpContext {
				if !exists(up) {
					err = eb.Build().Stringer("nodeID", up).Errorf("up-context node: %w", t.ErrNodeMissing)
					return
				}
			}
			for _, down := range c.DownContext {
				if !exists(down) {
					err = eb.Build().Stringer("down", down).Errorf("down-context node: %w", t.ErrNodeMissing)
					return
				}
			}
			willExist[c.NodeID] = struct{}{}
		case ChangeKindNewEdge:
			if !exists(c.Src) {
				err = eb.Build().Stringer("src", c.Src).Errorf("source node: %w", t.ErrNodeMissing)
				return
			}
			if !exists(c.Dest) {
				err = eb.Build().Stringer("dest", c.Dest).Errorf("dest node: %w", t.ErrNodeMissing)
				return
			}
		case ChangeKindDeleteNode:
			if c.NodeID == t.RootNodeID {
				err = eh.Errorf("cannot delete root node: %w", t.ErrRootImmutable)
				return
			}
			if !exists(c.NodeID) {
				err = eb.Build().Stringer("nodeID", c.NodeID).Errorf("node: %w", t.ErrNodeMissing)
				return
			}
		default:
			err = eb.Build().Uint8("kind", uint8(c.Kind)).Errorf("unknown change kind: %w", ErrIllFormed)
			return
		}
	}
	return
}

// Unapply reverses the patch. Changes are reversed in reverse order:
// first undelete, then remove edges, then remove nodes.
//
// Returns an error if any node introduced by this patch still has
// incident edges that were introduced by a different patch — removing
// the node would leave those edges dangling — or is tombstoned by a
// still-applied patch (a delete-only dependent introduces no edges, so
// the edge check alone cannot see it). Callers must unapply dependents
// first.
//
// Also returns an error if any node this patch tombstoned — and would
// actually resurrect, being its last deleter — has had its content
// purged by SweepTombstones (or, in future, Forget): the resurrection
// would produce a node with no recoverable bytes, which breaks the
// system's content guarantees. Past the retention horizon, the patch is
// effectively permanent. A node both introduced and deleted solely by
// this patch is removed altogether rather than resurrected, so purging
// its tombstone does not block unapplying this patch.
func (inst *Patch) Unapply(g t.GraphStoreI) (err error) {
	// Pre-flight: every node we are about to remove must have no incident
	// edges from other patches.
	ownNew := make(map[t.NodeID]struct{})
	for _, c := range inst.Changes {
		if c.Kind != ChangeKindNewNode {
			continue
		}
		ownNew[c.NodeID] = struct{}{}
		err = assertNoForeignEdges(g, c.NodeID, inst.Hash)
		if err != nil {
			err = eb.Build().Stringer("hash", inst.Hash).Errorf("unapply: %w", err)
			return
		}
	}

	ownDeletes := make(map[t.NodeID]struct{})
	for _, c := range inst.Changes {
		if c.Kind == ChangeKindDeleteNode {
			ownDeletes[c.NodeID] = struct{}{}
		}
	}

	// Pre-flight: every node we are about to remove must not be tombstoned
	// by another still-applied patch. A DeleteNode-only dependent
	// introduces no edges, so the foreign-edge check above cannot see it —
	// and RemoveNode on a tombstone would rip the node out from under the
	// patch that deleted it.
	for _, c := range inst.Changes {
		if c.Kind != ChangeKindNewNode || !g.IsDeleted(c.NodeID) {
			continue
		}
		if _, own := ownDeletes[c.NodeID]; !own {
			err = eb.Build().Stringer("hash", inst.Hash).Stringer("nodeID", c.NodeID).Errorf("unapply: node is tombstoned by another still-applied patch: %w", ErrHasDependents)
			return
		}
		if n := g.NodeDeleterCount(c.NodeID); n > 1 {
			err = eb.Build().Stringer("hash", inst.Hash).Stringer("nodeID", c.NodeID).Int("patches", n).Errorf("unapply: node is tombstoned by other patches: %w", ErrHasDependents)
			return
		}
	}

	// Pre-flight: every node whose undeletion would actually resurrect it
	// (we are its last deleter, and we are not also removing it as our own
	// NewNode) must still have reconstructible content.
	for _, c := range inst.Changes {
		if c.Kind != ChangeKindDeleteNode {
			continue
		}
		if _, selfIntroduced := ownNew[c.NodeID]; selfIntroduced {
			continue
		}
		if g.NodeContentStatus(c.NodeID) != t.NodeContentStatusPurged {
			continue
		}
		if n := g.NodeDeleterCount(c.NodeID); n > 1 {
			continue
		}
		err = eb.Build().Stringer("hash", inst.Hash).Stringer("nodeID", c.NodeID).Errorf("unapply: node has been swept: %w", ErrRetentionPermanent)
		return
	}

	err = inst.revert(g, inst.Changes)
	return
}

// revert undoes changes — a prefix of this patch's application order
// (every NewNode/NewEdge, then every DeleteNode) — in reverse: tombstones
// are lifted first, then edges and nodes are removed, then pseudo-edges
// are re-resolved. It is the mutation tail shared by Unapply and by
// Apply's rollback of a partially applied patch.
func (inst *Patch) revert(g t.GraphStoreI, changes []Change) (err error) {
	ownNew := make(map[t.NodeID]struct{})
	for _, c := range changes {
		if c.Kind == ChangeKindNewNode {
			ownNew[c.NodeID] = struct{}{}
		}
	}
	// Pass 1: undelete nodes, each once: the store keeps a node's deleters as
	// a set, so a patch that deletes a node twice is in it once. A purged node
	// that this same patch introduced (and is about to remove in pass 2) skips
	// UndeleteNode so RemoveNode tears down the tombstone directly.
	undeleted := make(map[t.NodeID]struct{})
	for i := len(changes) - 1; i >= 0; i-- {
		c := changes[i]
		if c.Kind != ChangeKindDeleteNode {
			continue
		}
		if _, done := undeleted[c.NodeID]; done {
			continue
		}
		undeleted[c.NodeID] = struct{}{}
		if _, selfIntroduced := ownNew[c.NodeID]; selfIntroduced && g.NodeContentStatus(c.NodeID) == t.NodeContentStatusPurged {
			continue
		}
		err = g.UndeleteNode(c.NodeID, inst.Hash)
		if err != nil {
			err = eb.Build().Stringer("nodeID", c.NodeID).Errorf("unapply DeleteNode: %w", err)
			return
		}
	}
	// Pass 2: remove edges then nodes.
	for i := len(changes) - 1; i >= 0; i-- {
		c := changes[i]
		switch c.Kind {
		case ChangeKindNewEdge:
			kind := t.EdgeKindLive
			if g.IsDeleted(c.Src) || g.IsDeleted(c.Dest) {
				kind = t.EdgeKindDeleted
			}
			g.RemoveEdge(c.Src, c.Dest, kind, inst.Hash)
		case ChangeKindNewNode:
			// Remove edges added during AddNode.
			for _, up := range c.UpContext {
				kind := t.EdgeKindLive
				if g.IsDeleted(up) || g.IsDeleted(c.NodeID) {
					kind = t.EdgeKindDeleted
				}
				g.RemoveEdge(up, c.NodeID, kind, inst.Hash)
			}
			for _, down := range c.DownContext {
				kind := t.EdgeKindLive
				if g.IsDeleted(c.NodeID) || g.IsDeleted(down) {
					kind = t.EdgeKindDeleted
				}
				g.RemoveEdge(c.NodeID, down, kind, inst.Hash)
			}
			// Remove the node itself.
			g.RemoveNode(c.NodeID)
		}
	}
	g.ResolvePseudoEdges()
	return
}

// assertNoForeignEdges errors if id has any incident edge whose IntroducedBy
// is not own. Such an edge belongs to a dependent patch and would dangle if
// we removed id.
func assertNoForeignEdges(g t.GraphReaderI, id t.NodeID, own t.PatchHash) (err error) {
	for e := range g.ForwardEdges(id) {
		if e.Kind == t.EdgeKindPseudo {
			continue // pseudo-edges are derived, not authored
		}
		if e.IntroducedBy != own {
			err = eb.Build().Stringer("id", id).Stringer("introducedBy", e.IntroducedBy).Errorf("node has foreign forward edge from patch: %w", ErrHasDependents)
			return
		}
	}
	for e := range g.BackwardEdges(id) {
		if e.Kind == t.EdgeKindPseudo {
			continue
		}
		if e.IntroducedBy != own {
			err = eb.Build().Stringer("id", id).Stringer("introducedBy", e.IntroducedBy).Errorf("node has foreign back edge from patch: %w", ErrHasDependents)
			return
		}
	}
	return
}

// ComputeDependencies computes the minimal set of patches that a set of
// changes depends on. A patch depends on any patch that introduced a node
// referenced by a DeleteNode or NewEdge change (or in up/down context).
//
// The zero hash (root/genesis) and the placeholder hash (self-references in
// pre-fixup changes) are intentionally excluded — neither identifies a
// real patch the changes could depend on.
func ComputeDependencies(changes []Change) (deps []t.PatchHash) {
	seen := make(map[t.PatchHash]struct{})
	add := func(h t.PatchHash) {
		if h.IsZero() || h.IsPlaceholder() {
			return
		}
		if _, ok := seen[h]; ok {
			return
		}
		seen[h] = struct{}{}
		deps = append(deps, h)
	}
	for _, c := range changes {
		switch c.Kind {
		case ChangeKindNewNode:
			for _, ctx := range c.UpContext {
				add(ctx.Patch)
			}
			for _, ctx := range c.DownContext {
				add(ctx.Patch)
			}
		case ChangeKindDeleteNode:
			add(c.NodeID.Patch)
		case ChangeKindNewEdge:
			add(c.Src.Patch)
			add(c.Dest.Patch)
		}
	}
	return
}
