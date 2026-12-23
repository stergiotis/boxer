//go:build unix

package goccyengine_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph/goccyengine"
)

const envTmpDirChild = "GOCCYENGINE_TMPDIR_CHILD"

// TestTmpDirChild is what the tests below run in a process of its own: it lays
// out a graph and prints TMPDIR as initialization left it.
func TestTmpDirChild(t *testing.T) {
	if os.Getenv(envTmpDirChild) == "" {
		t.Skip("run by the other tests")
	}
	eng, err := goccyengine.New(t.Context())
	require.NoError(t, err)
	defer func() { _ = eng.Close() }()
	_, err = eng.Layout(t.Context(), layeredgraph.GraphModel{
		Nodes: []layeredgraph.Node{{ID: "a"}, {ID: "b"}},
		Edges: []layeredgraph.Edge{{From: "a", To: "b"}},
	}, layeredgraph.LayoutOpts{})
	require.NoError(t, err)
	v, set := os.LookupEnv("TMPDIR")
	require.Equal(t, os.Getenv("WANT_TMPDIR"), v)
	require.Equal(t, v != "", set, "TMPDIR leaked past initialization")
}

// child runs TestTmpDirChild with env as its whole environment.
func child(t *testing.T, env ...string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestTmpDirChild$")
	cmd.Env = append([]string{envTmpDirChild + "=1"}, env...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
}

// tempDir is t.TempDir below /tmp, which is sticky: the test's own temporary
// directory may be below one that a group can write to.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "goccyengine")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func requireEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func cacheOf(home string) string {
	return filepath.Join(home, "boxer", "goccyengine", "go-graphviz")
}

func TestGraphvizCacheIsPerUser(t *testing.T) {
	t.Parallel()
	home := tempDir(t)
	child(t, "XDG_CACHE_HOME="+home)
	require.DirExists(t, cacheOf(home))
}

// A TMPDIR may be shared: it is not where the cache goes, and is back after
// initialization.
func TestGraphvizCacheIsNotInTmpDir(t *testing.T) {
	t.Parallel()
	home, tmp := tempDir(t), tempDir(t)
	child(t, "XDG_CACHE_HOME="+home, "TMPDIR="+tmp, "WANT_TMPDIR="+tmp)
	require.DirExists(t, cacheOf(home))
	requireEmpty(t, tmp)
}

// A service account often has no home: there is no cache then, not a shared
// one.
func TestGraphvizWithoutAHomeKeepsNoCache(t *testing.T) {
	t.Parallel()
	tmp := tempDir(t)
	child(t, "TMPDIR="+tmp, "WANT_TMPDIR="+tmp)
	requireEmpty(t, tmp)
}

// Others could put their own directory in place of the cache.
func TestGraphvizCacheOthersCanReplaceIsNotUsed(t *testing.T) {
	t.Parallel()
	home, tmp := tempDir(t), tempDir(t)
	require.NoError(t, os.Chmod(home, 0o777))
	child(t, "XDG_CACHE_HOME="+home, "TMPDIR="+tmp, "WANT_TMPDIR="+tmp)
	require.NoDirExists(t, cacheOf(home))
	requireEmpty(t, tmp)
}

// A cache from before stays unread once its directory was open to others.
func TestGraphvizCacheOthersCouldWriteIsNotUsed(t *testing.T) {
	t.Parallel()
	home := tempDir(t)
	child(t, "XDG_CACHE_HOME="+home)
	planted := filepath.Join(cacheOf(home), "planted")
	require.NoError(t, os.RemoveAll(cacheOf(home)))
	require.NoError(t, os.Mkdir(cacheOf(home), 0o755))
	require.NoError(t, os.WriteFile(planted, nil, 0o644))
	require.NoError(t, os.Chmod(filepath.Dir(cacheOf(home)), 0o777))
	child(t, "XDG_CACHE_HOME="+home)
	entries, err := os.ReadDir(cacheOf(home))
	require.NoError(t, err)
	require.Len(t, entries, 1, "only what was planted")
}

func TestGraphvizCacheInAReadOnlyHome(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	home := tempDir(t)
	dir := filepath.Dir(cacheOf(home))
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	child(t, "XDG_CACHE_HOME="+home)
	require.NoDirExists(t, cacheOf(home))
}
