// Package ladinglocal opens a lading store that lives in a directory and is
// served by `clickhouse local` (ADR-0198).
//
// It is the store for a process that has no server to ask and wants a store
// all the same: a test of what reads one, a tool that puts SQL to a dump it
// loaded (`ladingdump.Load`). Reading a dump as files needs no store
// (`ladingdump.Open`). The tables are the ones [lading.Provision] creates,
// in the default layout, so everything that reads a store reads this one —
// the `io/fs` adapter, the snapshot index, the SQL surface.
//
// # What it costs
//
// Every statement is one `clickhouse local` process (package chexec), so a
// read that is a point lookup on a server costs a process start here. It
// suits a tree that is read once, not one that is served.
//
// A [Store] is one goroutine's, as the generated stores it holds are.
package ladinglocal

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/stergiotis/boxer/public/fs/lading"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/lwsqlsurface"
	"github.com/stergiotis/boxer/public/storage/recordstore"
	"github.com/stergiotis/boxer/public/storage/recordstore/chexec"
)

// ErrUnavailable reports that `clickhouse local` is not installed, which is
// the one reason a store cannot be opened that the caller can do nothing
// about. A caller with another way to its data falls back on it; a test skips.
var ErrUnavailable = errors.New("clickhouse local is not available")

// Store is an open store: its executor and the entry and block stores over
// it.
type Store struct {
	exec   *chexec.LocalExecutor
	stores lading.Stores
	dir    string
	// scratch says the directory is this store's own and goes with it.
	scratch bool
}

// Open opens the store in dir, creating its tables where they are missing.
// A store that exists keeps the profile it was created under.
func Open(ctx context.Context, dir string, p ladingschema.Profile) (inst *Store, err error) {
	if dir == "" {
		err = eh.Errorf("a local store needs a directory")
		return
	}
	exec, err := chexec.NewLocalExecutor(dir, nil)
	if err != nil {
		err = eh.Errorf("open local store: %w", errors.Join(ErrUnavailable, err))
		return
	}
	// One call, so one process: the statements are idempotent and in order.
	// The SQL surface's macros call leeway's read functions, which a server
	// has from its facts store and a directory has from here.
	stmts, err := lading.ProvisionStatementsIn(ladingschema.Layout{}, p)
	if err != nil {
		return
	}
	stmts = append(stmts, lwsqlsurface.AllStatements("")...)
	err = exec.Exec(ctx, strings.Join(stmts, ";\n"))
	if err != nil {
		err = eb.Build().Str("dir", dir).Errorf("provision local store: %w", err)
		return
	}
	inst = &Store{exec: exec, stores: lading.NewStores(exec, ladingschema.Layout{}), dir: dir}
	return
}

// OpenScratch opens an empty store in a new temporary directory, which
// [Store.Close] removes.
func OpenScratch(ctx context.Context, p ladingschema.Profile) (inst *Store, err error) {
	dir, err := os.MkdirTemp("", "ladinglocal-*")
	if err != nil {
		err = eh.Errorf("create scratch directory: %w", err)
		return
	}
	inst, err = Open(ctx, dir, p)
	if err != nil {
		_ = os.RemoveAll(dir)
		return
	}
	inst.scratch = true
	return
}

// Exec is the store's executor, for the surfaces that take one: the snapshot
// index, the SQL surface, a statement of the caller's own.
func (inst *Store) Exec() recordstore.ExecutorI { return inst.exec }

// Stores is the entry and block stores. They are this store's and close with
// it.
func (inst *Store) Stores() lading.Stores { return inst.stores }

// Layout is where the tables are: the default layout.
func (inst *Store) Layout() ladingschema.Layout { return ladingschema.Layout{} }

// Dir is the directory the store lives in.
func (inst *Store) Dir() string { return inst.dir }

// Close releases the stores and, for a scratch store, removes its directory.
// Nothing read from the store is valid afterwards.
func (inst *Store) Close() (err error) {
	inst.stores.Meta.Close()
	inst.stores.Data.Close()
	if inst.scratch {
		err = os.RemoveAll(inst.dir)
		if err != nil {
			err = eb.Build().Str("dir", inst.dir).Errorf("remove scratch directory: %w", err)
		}
	}
	return
}
