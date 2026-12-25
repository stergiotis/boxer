package types

import "errors"

// Canonical graph-store sentinel errors for programmatic matching via
// errors.Is. Re-exported by pushoutgraph/store and pushoutgraph/patch so
// callers in every layer match one shared identity.
var (
	// ErrNodeExists: AddNode target already present (live or tombstoned).
	ErrNodeExists = errors.New("node already exists")
	// ErrNodeMissing: a referenced node (target, context, endpoint) is
	// neither live nor tombstoned.
	ErrNodeMissing = errors.New("node does not exist")
	// ErrRootImmutable: the sentinel root node cannot be deleted.
	ErrRootImmutable = errors.New("cannot delete root node")
	// ErrNotDeleted: UndeleteNode on a node that is not tombstoned.
	ErrNotDeleted = errors.New("node is not deleted")
	// ErrWrongUndeleter: the undeleting patch is not among the node's
	// recorded deleters.
	ErrWrongUndeleter = errors.New("patch did not delete this node")
	// ErrContentPurged: the operation would need content destroyed by
	// SweepTombstones; past the retention horizon the deleting patch is
	// effectively permanent.
	ErrContentPurged = errors.New("content purged past retention horizon")
)
