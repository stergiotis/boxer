package ladingdump

import (
	"context"
	"io"
	"io/fs"

	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladinglocal"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// WriteTree writes the file tree fsys into w as a dump of one snapshot of
// mount, without a server: it takes the tree into a scratch store on
// `clickhouse local` under policy and copies the snapshot out. It answers
// [ladinglocal.ErrUnavailable] where that binary is missing.
//
// It is how a tree that is in no store becomes one file: a report and the
// results beside it, a folder to hand on. A file policy leaves referenced is
// listed in the dump and cannot be read from it, as in any dump.
//
// taken is what the walk made of the tree: how many files have their content
// in the dump, how many are listed without it, and how many could not be
// read. A caller that hands the file on reads it before saying the tree is
// in it.
//
// The cost is what creating a store, one walk of the tree and one dump cost:
// a handful of process starts, and the tree's bytes once.
func WriteTree(ctx context.Context, fsys fs.FS, mount identifier.TaggedId, policy ladingingest.Policy, w io.Writer) (ref Ref, taken ladingingest.Result, stats Stats, err error) {
	if fsys == nil {
		err = eh.Errorf("no file tree")
		return
	}
	store, err := ladinglocal.OpenScratch(ctx, policy.Profile)
	if err != nil {
		return
	}
	defer func() {
		cerr := store.Close()
		if err == nil {
			err = cerr
		}
	}()
	taken, err = ladingingest.Snapshot(ctx, fsys, mount, policy, store.Stores())
	if err != nil {
		err = eh.Errorf("take the tree: %w", err)
		return
	}
	ref = Ref{Mount: mount, Snap: taken.Snap}
	stats, err = Write(ctx, store.Exec(), store.Layout(), w, ref)
	return
}
