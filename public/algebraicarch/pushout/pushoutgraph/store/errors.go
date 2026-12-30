package store

import (
	"errors"

	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

// Core graph store sentinels are defined canonically in pushoutgraph/types
// and re-exported here as aliases for caller compatibility.
var (
	// ErrNodeExists: AddNode called with a NodeID already present (live or deleted).
	ErrNodeExists = t.ErrNodeExists

	// ErrNodeMissing: an operation referenced a NodeID not present in the graph.
	ErrNodeMissing = t.ErrNodeMissing

	// ErrRootImmutable: an operation attempted to delete RootNodeID.
	ErrRootImmutable = t.ErrRootImmutable

	// ErrNotDeleted: UndeleteNode called on a node that is not tombstoned.
	ErrNotDeleted = t.ErrNotDeleted

	// ErrWrongUndeleter: UndeleteNode called with a patch hash not in the node's deleter set.
	ErrWrongUndeleter = t.ErrWrongUndeleter

	// ErrContentPurged: UndeleteNode attempted to resurrect a tombstone whose content
	// was permanently purged by a retention sweep.
	ErrContentPurged = t.ErrContentPurged

	// ErrBadSnapshot: snapshot bytes are malformed or carry an
	// unsupported version.
	ErrBadSnapshot = errors.New("malformed pushoutgraph snapshot")
)
