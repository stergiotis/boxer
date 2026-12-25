package patch

import (
	"errors"

	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

// Sentinel errors for programmatic matching via errors.Is; wrapped with
// eh.Errorf("...: %w", Err...) at the call sites.
var (
	// ErrNodeExists: Apply's pre-validation found a NewNode whose id is
	// already in the store — typically the same patch applied twice. The
	// store is left untouched. Aliased to types.ErrNodeExists.
	ErrNodeExists = t.ErrNodeExists
	// ErrHasDependents: Unapply refused because another still-applied
	// patch references this patch's nodes (incident foreign edges or a
	// foreign tombstone). Unapply dependents first.
	ErrHasDependents = errors.New("dependent patches still applied; unapply dependents first")
	// ErrRetentionPermanent: Unapply would resurrect a node whose
	// content was purged by SweepTombstones; past the retention horizon
	// the patch is permanent. The pushoutgraph layer reports the same
	// condition as store.ErrContentPurged; this sentinel is the
	// patch-level classification (no patch→store import).
	ErrRetentionPermanent = errors.New("content purged past retention horizon; patch is permanent past retention")
	// ErrIllFormed: CheckForm found a change that is wrong in every graph.
	ErrIllFormed = errors.New("patch carries an ill-formed change")
)
