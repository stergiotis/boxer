package ladingpolicy

import (
	"context"

	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// Current is each recorded mount's policy as it was last declared. The log is
// append-only and is scanned in write order, so the last record of a mount is
// the one that holds.
//
// The records are an annotation on the store and live beside it, in a table
// that may be missing. With an error, mounts holds what was read before it, so
// a caller that only wants names can show the mounts it has none for by id.
func Current(ctx context.Context, st *PolicyStore) (mounts map[identifier.TaggedId]LadingMount, err error) {
	mounts = map[identifier.TaggedId]LadingMount{}
	for ent, serr := range st.ScanLadingMount(ctx, recordstore.ScanOpts{}) {
		if serr != nil {
			return mounts, serr
		}
		if ent != nil && ent.LadingMount.Has {
			mounts[identifier.TaggedId(ent.LadingMount.Val.Id)] = ent.LadingMount.Val
		}
	}
	return
}
