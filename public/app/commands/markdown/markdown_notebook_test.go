package markdown

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

const fixtureDir = "../../../semistructured/markdown/mdnotebook/fixture"

func runNotebook(t *testing.T, args ...string) (out string, err error) {
	t.Helper()
	var buf bytes.Buffer
	cmd := NewCliCommand()
	cmd.Writer = &buf
	err = cmd.Run(context.Background(), append([]string{"markdown", "notebook"}, args...))
	return buf.String(), err
}

// The fixture is sealed, and two of its cells are there to be refused: the
// check says both, and fails for the cells.
func TestNotebookCheck(t *testing.T) {
	out, err := runNotebook(t, "check", filepath.Join(fixtureDir, "w45.md"))
	assert.Error(t, err)
	assert.Contains(t, out, "sql chart: 48 rows × 3 columns")
	assert.Contains(t, out, "WHERE: a record filters, a cell selects")
	assert.Contains(t, out, "\nsealed\tdata ")

	// An edited record is stale, and the notebook no longer sealed.
	src, err := os.ReadFile(filepath.Join(fixtureDir, "w45.md"))
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(fixtureDir)))
	edited := strings.Replace(string(src), "count() AS samples", "count() AS samples -- edited", 1)
	require.NotEqual(t, string(src), edited)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "w45.md"), []byte(edited), 0o644))
	out, err = runNotebook(t, "check", filepath.Join(dir, "w45.md"))
	assert.Error(t, err)
	assert.Contains(t, out, "stale\trecord stats was edited since collection")
	assert.Contains(t, out, "\nnot sealed\tdata ")
}

// After a collection the notebook's blobs folder holds the blobs its
// frontmatter lists: an earlier result, and a removed record's, are removed.
// A recording, a file not named as a blob, a folder, and a blob another
// notebook of the same stem lists are left.
func TestCollectRemovesTheBlobsNoEntryLists(t *testing.T) {
	const (
		current = "0123456789abcdef0123456789abcdef.arrow"
		earlier = "fedcba9876543210fedcba9876543210.arrow"
		removed = "11111111111111111111111111111111.arrow"
		shared  = "22222222222222222222222222222222.arrow"
		wav     = "6c05c8c146cad65573d80da58ab6492b.wav"
	)
	dir := t.TempDir()
	blobs := filepath.Join(dir, "nb.blobs")
	require.NoError(t, os.MkdirAll(filepath.Join(blobs, "sub"), 0o755))
	for _, name := range []string{current, earlier, removed, shared, wav, "notes.arrow", filepath.Join("sub", earlier)} {
		require.NoError(t, os.WriteFile(filepath.Join(blobs, name), []byte("x"), 0o644))
	}
	other := "---\nrecords:\n  kept: {blob: nb.blobs/" + shared + "}\n---\n\n# Other\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "nb.markdown"), []byte(other), 0o644))
	file := filepath.Join(dir, "nb.md")
	listed := []mdnotebook.RecordRef{{Name: "by_key", Blob: "nb.blobs/" + current, Of: "00"}}

	gone, err := removeUnlistedBlobs(dir, file, "nb.blobs", listed)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{filepath.Join("nb.blobs", earlier), filepath.Join("nb.blobs", removed)}, gone)
	left, err := os.ReadDir(blobs)
	require.NoError(t, err)
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	assert.ElementsMatch(t, []string{current, shared, wav, "notes.arrow", "sub"}, names)
	_, err = os.Stat(filepath.Join(blobs, "sub", earlier))
	assert.NoError(t, err, "a folder inside is not searched")

	// A notebook with no blobs folder has nothing to remove.
	gone, err = removeUnlistedBlobs(t.TempDir(), file, "nb.blobs", listed)
	require.NoError(t, err)
	assert.Empty(t, gone)
}

// Collection replaces the notebook where it lies and as it was: its
// permissions kept, and a symbolic link to it left a link.
func TestWriteFileAtomicKeepsModeAndLink(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "private.md")
	require.NoError(t, os.WriteFile(file, []byte("draft"), 0o600))
	link := filepath.Join(dir, "link.md")
	require.NoError(t, os.Symlink("private.md", link))

	require.NoError(t, writeFileAtomic(link, []byte("sealed")))
	got, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "sealed", string(got), "the notebook the link names was replaced")
	info, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	linkInfo, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, linkInfo.Mode()&os.ModeSymlink, "the link is still a link")

	blob := filepath.Join(dir, "private.blobs", "00.arrow")
	require.NoError(t, writeFileAtomic(blob, []byte("blob")))
	info, err = os.Stat(blob)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm(), "a new file is readable")
}

func TestNotebookBuffer(t *testing.T) {
	out, err := runNotebook(t, "buffer", filepath.Join(fixtureDir, "w45.md"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "WITH `stats` AS (\n"), out)
	assert.Contains(t, out, "FROM spans GROUP BY source, target\n")
}

// With --sent the buffer is printed as collection sends it: through the
// stage a play window applies, over the server the environment names. The
// fixture holds no column handle, so the server is not asked and what
// shows is the stage's canonical spelling.
func TestNotebookBufferAsSent(t *testing.T) {
	var probes int
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { probes++ }))
	t.Cleanup(srv.Close)
	t.Setenv("CLICKHOUSE_ENDPOINT", srv.URL+"/")
	out, err := runNotebook(t, "buffer", "--sent", filepath.Join(fixtureDir, "w45.md"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "WITH `stats` AS (\n"), out)
	assert.Contains(t, out, `FROM "spans" GROUP BY "source", "target"`)
	assert.Zero(t, probes, "a statement with no handle costs no question to the server")
}

func TestSharingNotebooksIgnoresOtherStems(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "nb.md")
	// nb.v2.md has stem "nb.v2" (owns nb.v2.blobs, NOT nb.blobs).
	v2 := "---\nnotebook: 1\nrecords:\n  a: {blob: nb.blobs/00000000000000000000000000000000.arrow}\n---\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "nb.v2.md"), []byte(v2), 0o644))
	// nb.txt has exact stem "nb" and a single extension -> shares nb.blobs.
	same := "---\nnotebook: 1\nrecords:\n  b: {blob: nb.blobs/11111111111111111111111111111111.arrow}\n---\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "nb.txt"), []byte(same), 0o644))
	got := sharingNotebooks(dir, file, "nb.blobs")
	require.Len(t, got, 1)
	assert.Equal(t, "b", got[0].Name)
}
