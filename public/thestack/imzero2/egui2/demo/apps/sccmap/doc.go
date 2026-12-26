// Package sccmap is the "Repo code exploration" app: it counts a repository
// with scc and draws it as a treemap, a cell per file and folder, sized by one
// measure and coloured by another. What a reader sees and does is in
// help/overview.md.
//
// A scan runs on a background job (keelson/runtime/bgjob) and hands over raw
// counts per file (sccData). The window shows a repoModel built of them: the
// files the filters keep, the tree the map draws, and the sums per folder. A
// filter or another measure builds a new model from the same scan. The tabs
// beside the map read a folderView, which is the model cut to the folder the
// map shows.
//
// A folder's measure is taken from its sums (sccMetric.Of over a stat), so the
// complexity per 100 lines of a folder is the ratio of its sums and not a sum
// of ratios. scc reports a complexity of 0 for prose and data; those have no
// ratio, and their cells are grey.
//
// The initial folder is the git worktree the host runs in, or SCCMAP_REPO.
package sccmap
