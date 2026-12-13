package web

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The files a bundle no longer needs to carry are all there, under the names
// the page and the worker load them by.
func TestAssetsCarryPageWorkerAndShim(t *testing.T) {
	a := Assets()
	require.Len(t, a, 4)
	require.True(t, strings.Contains(string(a["index.html"]), "worker"), "the viewer page loads the worker")
	require.NotEmpty(t, a["bridge.mjs"])
	joined, err := Worker()
	require.NoError(t, err)
	require.Equal(t, joined, a["worker.mjs"], "a served tab runs the joined worker")
}

// The joined worker is the two files without module syntax, and the page has
// the hook the boot script defines.
func TestWorkerIsJoined(t *testing.T) {
	script, err := Worker()
	require.NoError(t, err)
	for _, line := range strings.Split(string(script), "\n") {
		require.False(t, strings.HasPrefix(line, "import ") || strings.HasPrefix(line, "export "), line)
	}
	require.Contains(t, string(script), "function startReactor(")
	require.Contains(t, string(script), "kind === 'boot'")
	const hook = "imzero2EmbeddedWorker"
	require.Contains(t, string(SingleFileBoot()), hook)
	require.Contains(t, string(Assets()["index.html"]), hook)
}

// A served page loads the file manager as a script of its own origin; a
// single-file page carries it in its boot script and names no file. Both
// reach the page through the one function it calls with its worker.
func TestServedPageNamesTheFileManager(t *testing.T) {
	const hook = "imzero2OnWorker"
	served := string(Assets()["index.html"])
	require.Equal(t, 1, strings.Count(served, filesScript))
	require.Less(t, strings.Index(served, filesScript), strings.Index(served, "</head>"))
	require.Contains(t, served, hook)
	require.Contains(t, string(Assets()["files.js"]), hook)
	require.NotContains(t, string(SingleFilePage()), "files.js")
	require.Contains(t, string(SingleFileBoot()), hook)
}

// A module that asks for files is given the tree before it is set up, and the
// worker keeps the tree in the browser's storage.
func TestWorkerServesFiles(t *testing.T) {
	script, err := Worker()
	require.NoError(t, err)
	for _, part := range []string{"function makeTree(", "function wasiFiles(", "files_wanted", "indexedDB.open(FILES_DB"} {
		require.Contains(t, string(script), part)
	}
}
