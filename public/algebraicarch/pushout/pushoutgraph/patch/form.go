package patch

import (
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh/eb"

	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

// CheckForm refuses a patch with an ill-formed change (ErrIllFormed). A change
// is ill-formed, whatever the graph, when it is
//
//   - a new node with an empty up-context: nothing connects it to the root
//   - an edge into the root, from a down-context or a NewEdge: the root
//     comes before every node
//   - a NewEdge from a node to itself; a new node's context cannot name the
//     node, since Apply wants the context to exist before it
//   - a value in a field the change's kind does not use: the identity form
//     leaves it out, so the patch hash would not cover it
//
// It is a function of the patch alone, so every replica that asks decides
// alike. It is the admission rule for a patch new to a repo, kept apart from
// Validate and from the envelope checks because those also run on patches a
// repo already holds.
//
// Two well-formed patches can still close a cycle together, and one patch can
// close one over several nodes; that is a conflict a later patch settles. A
// patch that deletes a node twice is well-formed too: a node's deleters are a
// set.
func (inst *Patch) CheckForm() (err error) {
	for i := range inst.Changes {
		if defect := inst.Changes[i].formDefect(); defect != "" {
			err = eb.Build().Stringer("hash", inst.Hash).Int("change", i).Str("defect", defect).Errorf("patch: %w", ErrIllFormed)
			return
		}
	}
	return
}

// CheckChangesForm validates a slice of changes before NewPatch hashes them,
// refusing unknown change kinds and ill-formed changes with ErrIllFormed
// without panicking inside ComputeHash.
func CheckChangesForm(changes []Change) (err error) {
	for i := range changes {
		if defect := changes[i].formDefect(); defect != "" {
			err = eb.Build().Int("change", i).Str("defect", defect).Errorf("patch: %w", ErrIllFormed)
			return
		}
	}
	return
}

// formDefect names what is ill-formed about the change; empty when nothing is.
func (inst *Change) formDefect() string {
	var unset t.NodeID
	usesContext := len(inst.Content) > 0 || len(inst.UpContext) > 0 || len(inst.DownContext) > 0
	usesEdge := inst.Src != unset || inst.Dest != unset
	switch inst.Kind {
	case ChangeKindNewNode:
		switch {
		case usesEdge:
			return "a new node with an edge's fields set"
		case len(inst.UpContext) == 0:
			return "a new node with an empty up-context"
		case slices.Contains(inst.DownContext, t.RootNodeID):
			return "an edge into the root"
		}
	case ChangeKindDeleteNode:
		switch {
		case usesContext || usesEdge:
			return "a deletion with another kind's fields set"
		case inst.NodeID == t.RootNodeID:
			return "deletion of the root node"
		}
	case ChangeKindNewEdge:
		switch {
		case usesContext || inst.NodeID != unset:
			return "an edge with a node's fields set"
		case inst.Dest == t.RootNodeID:
			return "an edge into the root"
		case inst.Src == inst.Dest:
			return "an edge from a node to itself"
		}
	default:
		return "unknown change kind"
	}
	return ""
}
