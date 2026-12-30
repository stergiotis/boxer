package sccmap

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/scctree"
)

// repoEnv seeds the initial scan target when a window opens; empty scans the
// git worktree the host runs in (resolved to its toplevel by the first scan).
// Each window can then retarget through the header path box.
var repoEnv = env.NewPath(env.Spec{
	Name:        "SCCMAP_REPO",
	Description: "initial repository path explored by the Repo code exploration app; empty scans the host's worktree",
	Category:    env.CategoryDev,
})

// sccData is one repository's scc result: the raw per-language groups plus the
// resolved root and its basename (the treemap root label). It is built off the
// render thread by scanScc and handed to the render thread consume-once via
// the bgjob Runner, so render code never reads a half-built scan. Caching the
// raw groups (rather than the final tree) lets the metric switcher rebuild the
// *layout.Node + colormap cheaply without re-running the scc subprocess.
type sccData struct {
	repoPath     string // the path the scan was started with
	resolvedRoot string // git toplevel of repoPath (or the path/worktree itself)
	rootName     string // basename of resolvedRoot; the treemap root label
	groups       []scctree.SccGroup
	at           time.Time // when the scan ended
}

// scanScc resolves path to a git worktree root — falling back to the path
// itself, then the working directory, when it is not a git repository (scc
// needs no VCS) — and runs scc there. It executes on the bgjob worker
// goroutine; a cancelled ctx kills the scc child. report publishes the two
// indeterminate phases so the header bar animates while scc runs.
func scanScc(ctx context.Context, path string, report bgjob.Reporter) (data *sccData, err error) {
	if report == nil {
		report = func(uint64, uint64, string) {}
	}
	report(0, 0, "Looking for the repository")
	root, rootErr := scctree.RepoRootAt(ctx, path)
	if rootErr != nil || root == "" {
		// Not a git worktree (or git unavailable): visualize the entered
		// directory directly. An empty path resolves to the working dir so the
		// header box can show a concrete target after the scan lands.
		root = path
		if root == "" {
			if wd, wdErr := os.Getwd(); wdErr == nil {
				root = wd
			}
		}
	}
	report(0, 0, "Counting lines and complexity")
	var groups []scctree.SccGroup
	groups, err = scctree.RunScc(ctx, root)
	if err != nil {
		err = eh.Errorf("scctree.RunScc: %w", err)
		return
	}
	data = &sccData{
		repoPath:     path,
		resolvedRoot: root,
		rootName:     displayName(root),
		groups:       groups,
		at:           time.Now(),
	}
	return
}

// displayName names the treemap root after the repository directory, falling
// back to "repo" for a root with no usable basename.
func displayName(root string) (name string) {
	name = filepath.Base(root)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "repo"
	}
	return
}

// startJob hands the scan to the background runner.
func (inst *App) startJob(path, title string) {
	inst.job.StartReporting(inst.tasks, bgjob.Spec{Kind: "sccmap.scan", Title: title},
		func(ctx context.Context, report bgjob.Reporter) (*sccData, error) { return scanScc(ctx, path, report) })
}
