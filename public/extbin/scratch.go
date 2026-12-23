package extbin

import (
	"context"
	"os"
	"os/exec"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// CommandScratch is [Program.Command] for a program that keeps its state in a
// directory named by a flag: it gives the child a fresh, empty one and returns
// the function that removes it, which the caller runs once the child has
// ended.
//
// `clickhouse local` is the case it exists for. Started without --path it
// takes the per-user directory, which it locks, so of two that run at the same
// time the second fails with CANNOT_OPEN_FILE. A run whose result is only on
// stdout has no use for a directory that outlives it.
func (p *Program) CommandScratch(ctx context.Context, opts Opts, flag string, args ...string) (cmd *exec.Cmd, cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "boxer-scratch-*")
	if err != nil {
		err = eb.Build().Str("program", p.Name).Errorf("make a scratch directory: %w", err)
		return
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	cmd, err = p.Command(ctx, opts, slices.Concat([]string{flag, dir}, args)...)
	if err != nil {
		cleanup()
		cmd, cleanup = nil, nil
	}
	return
}
