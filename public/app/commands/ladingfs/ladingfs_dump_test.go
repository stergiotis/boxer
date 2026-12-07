package ladingfs

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/fs/lading/ladingadhoc"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdump"
	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladinglocal"
)

// runDumpCmd runs `dump` with args and returns what it printed, what it
// warned of, and its error.
func runDumpCmd(args ...string) (out string, warned string, err error) {
	var o, e bytes.Buffer
	root := &cli.Command{Name: "ladingfs", Commands: []*cli.Command{newDumpCommand()}, Writer: &o, ErrWriter: &e}
	err = root.Run(context.Background(), append([]string{"ladingfs", "dump"}, args...))
	return o.String(), e.String(), err
}

// needsLocal skips a test where `clickhouse local` is not installed.
func needsLocal(t *testing.T) {
	t.Helper()
	store, err := ladinglocal.OpenScratch(context.Background(), ladingingest.DefaultPolicy().Profile)
	if err != nil {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	require.NoError(t, store.Close())
}

// reportTree is a directory shaped like a notebook with its results beside
// it.
func reportTree(t *testing.T) (dir string, files map[string][]byte) {
	t.Helper()
	dir = t.TempDir()
	files = map[string][]byte{
		"report.md":            []byte("# report\n\nsome prose\n"),
		"report.blobs/a.arrow": bytes.Repeat([]byte{0xA1, 0x00, 0x7F}, 4000),
		"report.blobs/b.arrow": []byte("b"),
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, body, 0o600))
	}
	return
}

// A directory dumped from the command line opens as the tree it was, under
// a mount id the command minted.
func TestDumpWritesADirectoryAsOneFileThatOpensAsTheTree(t *testing.T) {
	needsLocal(t)
	dir, files := reportTree(t)
	out := filepath.Join(t.TempDir(), "report.lading.arrow")

	printed, warned, err := runDumpCmd("--out", out, dir)
	require.NoError(t, err)
	assert.Contains(t, printed, "out="+out)
	assert.Contains(t, printed, "stored=3 referenced=0")
	assert.Empty(t, warned)

	f, err := os.Open(out)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	d, err := ladingdump.Open(context.Background(), f)
	require.NoError(t, err)
	defer func() { _ = d.Close() }()
	require.Len(t, d.Snapshots(), 1)
	assert.True(t, ladingadhoc.IsAdhoc(d.Snapshots()[0].Mount), "a mount the command minted is an ad-hoc one")
	fsys, err := d.FS(context.Background(), d.Snapshots()[0])
	require.NoError(t, err)
	for name, want := range files {
		got, rErr := fs.ReadFile(fsys, name)
		require.NoError(t, rErr, name)
		assert.Equal(t, want, got, name)
	}

	// Nothing but the dump is left beside it.
	left, err := os.ReadDir(filepath.Dir(out))
	require.NoError(t, err)
	require.Len(t, left, 1)
}

// A file above --inline-max is listed without its content, and the command
// says so apart from the counts.
func TestDumpSaysWhatTheFileDoesNotHold(t *testing.T) {
	needsLocal(t)
	dir, _ := reportTree(t)
	out := filepath.Join(t.TempDir(), "report.lading.arrow")

	printed, warned, err := runDumpCmd("--out", out, "--inline-max", "100", "--mount", "0x3BFE363BCF148002", dir)
	require.NoError(t, err)
	assert.Contains(t, printed, "mount=0x3BFE363BCF148002")
	assert.Contains(t, printed, "referenced=1")
	assert.Contains(t, warned, "1 file(s) are larger than --inline-max")
}

// What cannot become a dump is refused before a file is written.
func TestDumpRefusesWhatItCannotWrite(t *testing.T) {
	dir, _ := reportTree(t)
	elsewhere := t.TempDir()

	_, _, err := runDumpCmd("--out", filepath.Join(dir, "self.lading.arrow"), dir)
	require.ErrorContains(t, err, "lies in the directory being dumped")

	_, _, err = runDumpCmd("--out", filepath.Join(elsewhere, "x.arrow"), filepath.Join(dir, "report.md"))
	require.ErrorContains(t, err, "not a directory")

	_, _, err = runDumpCmd("--out", filepath.Join(elsewhere, "x.arrow"), "--mount", "seven", dir)
	require.ErrorContains(t, err, "mount id must be a number")

	left, err := os.ReadDir(elsewhere)
	require.NoError(t, err)
	assert.Empty(t, left, "a refused dump leaves no file")
	inDir, err := filepath.Glob(filepath.Join(dir, "*.partial"))
	require.NoError(t, err)
	assert.Empty(t, inDir)
}
