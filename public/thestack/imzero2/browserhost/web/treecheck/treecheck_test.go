//go:build wasip1

package treecheck

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"
)

// work is a directory of the test's own under the tree's root.
func work(t *testing.T) (dir string) {
	dir = "/" + strings.NewReplacer("/", "_").Replace(t.Name())
	require.NoError(t, os.Mkdir(dir, 0o700))
	return
}

// The tree reads as a file system by the standard library's own checks:
// opening, reading in pieces, seeking, listing in every chunk size, stat
// against listing, and the fs.FS error contract.
func TestTreeIsAFileSystem(t *testing.T) {
	dir := work(t)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "a/b/c"), 0o700))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "empty"), 0o700))
	files := map[string]string{"top.txt": "top", "a/one.md": "# one\n", "a/b/two.bin": strings.Repeat("\x00\x01", 4096), "a/b/c/three": ""}
	expected := []string{"empty"}
	for name, body := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
		expected = append(expected, name)
	}
	require.NoError(t, fstest.TestFS(os.DirFS(dir), expected...))
}

// A directory with more entries than one read of it returns is listed whole
// and once: the listing is taken up again from the last whole entry.
func TestLongDirectoryListsEveryEntryOnce(t *testing.T) {
	dir := work(t)
	var want []string
	for i := range 700 {
		name := fmt.Sprintf("%04d-%s", i, strings.Repeat("n", 40+i%150))
		want = append(want, name)
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	require.Equal(t, want, got)

	// In small steps, and with a file added while the listing is under way.
	d, err := os.Open(dir)
	require.NoError(t, err)
	defer func() { _ = d.Close() }()
	first, err := d.Readdirnames(10)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "added-later"), nil, 0o600))
	rest, err := d.Readdirnames(-1)
	require.NoError(t, err)
	all := append(first, rest...)
	slices.Sort(all)
	require.Equal(t, want, slices.Compact(all), "a listing under way is the one taken when it began")
}

func TestWriteReadSeekTruncateAppend(t *testing.T) {
	dir := work(t)
	p := filepath.Join(dir, "f")
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	require.NoError(t, err)
	_, err = os.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	require.ErrorIs(t, err, fs.ErrExist)

	_, err = f.Write([]byte("hello world"))
	require.NoError(t, err)
	pos, err := f.Seek(-5, io.SeekEnd)
	require.NoError(t, err)
	require.EqualValues(t, 6, pos)
	b := make([]byte, 16)
	n, err := f.Read(b)
	require.NoError(t, err)
	require.Equal(t, "world", string(b[:n]))
	_, err = f.Read(b)
	require.ErrorIs(t, err, io.EOF)

	// A write past the end leaves zeros in between.
	_, err = f.WriteAt([]byte("!"), 20)
	require.NoError(t, err)
	got, err := os.ReadFile(p)
	require.NoError(t, err)
	require.Equal(t, append(append([]byte("hello world"), make([]byte, 9)...), '!'), got)

	require.NoError(t, f.Truncate(5))
	require.NoError(t, f.Truncate(8))
	got, err = os.ReadFile(p)
	require.NoError(t, err)
	require.Equal(t, []byte("hello\x00\x00\x00"), got)
	n, err = f.ReadAt(b, 3)
	require.ErrorIs(t, err, io.EOF)
	require.Equal(t, "lo\x00\x00\x00", string(b[:n]))
	require.NoError(t, f.Close())

	a, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0)
	require.NoError(t, err)
	_, err = a.Seek(0, io.SeekStart)
	require.NoError(t, err)
	_, err = a.Write([]byte("+1"))
	require.NoError(t, err)
	_, err = a.Read(b)
	require.Error(t, err, "a file opened for writing is not read")
	require.NoError(t, a.Close())
	st, err := os.Stat(p)
	require.NoError(t, err)
	require.EqualValues(t, 10, st.Size())
	require.False(t, st.IsDir())

	require.NoError(t, os.WriteFile(p, []byte("x"), 0o600), "WriteFile truncates")
	got, err = os.ReadFile(p)
	require.NoError(t, err)
	require.Equal(t, "x", string(got))

	r, err := os.Open(p)
	require.NoError(t, err)
	_, err = r.Write([]byte("no"))
	require.Error(t, err, "a file opened for reading is not written")
	require.NoError(t, r.Close())
}

func TestLargeFileRoundTrips(t *testing.T) {
	dir := work(t)
	want := make([]byte, 5<<20+123)
	_, _ = rand.Read(want)
	p := filepath.Join(dir, "large.bin")
	f, err := os.Create(p)
	require.NoError(t, err)
	for off := 0; off < len(want); off += 100_000 {
		_, err = f.Write(want[off:min(off+100_000, len(want))])
		require.NoError(t, err)
	}
	require.NoError(t, f.Sync())
	require.NoError(t, f.Close())
	got, err := os.ReadFile(p)
	require.NoError(t, err)
	require.True(t, bytes.Equal(want, got))
}

func TestMissingAndMisplacedPaths(t *testing.T) {
	dir := work(t)
	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))

	_, err := os.Open(filepath.Join(dir, "nope"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	_, err = os.Stat(filepath.Join(dir, "nope/below"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	_, err = os.Stat(filepath.Join(file, "below"))
	require.ErrorIs(t, err, syscall.ENOTDIR)
	require.ErrorIs(t, os.WriteFile(filepath.Join(dir, "nope/below"), nil, 0o600), fs.ErrNotExist)
	require.ErrorIs(t, os.Mkdir(file, 0o700), fs.ErrExist)
	require.ErrorIs(t, os.Mkdir(filepath.Join(dir, "nope/below"), 0o700), fs.ErrNotExist)
	_, err = os.OpenFile(dir, os.O_WRONLY, 0)
	require.ErrorIs(t, err, syscall.EISDIR)
	_, err = os.ReadDir(file)
	require.Error(t, err)
	require.Error(t, os.WriteFile(filepath.Join(dir, strings.Repeat("n", 256)), nil, 0o600), "a name longer than a directory entry holds")
	require.NoError(t, os.WriteFile(filepath.Join(dir, strings.Repeat("n", 255)), nil, 0o600))

	// Nothing lies above the root.
	up, err := os.Stat("/../../" + dir)
	require.NoError(t, err)
	require.True(t, up.IsDir())
	_, err = os.Readlink(file)
	require.Error(t, err)
}

func TestRenameAndRemove(t *testing.T) {
	dir := work(t)
	j := func(parts ...string) string { return filepath.Join(append([]string{dir}, parts...)...) }
	require.NoError(t, os.MkdirAll(j("d/sub"), 0o700))
	require.NoError(t, os.WriteFile(j("d/sub/f"), []byte("f"), 0o600))
	require.NoError(t, os.WriteFile(j("a"), []byte("a"), 0o600))
	require.NoError(t, os.WriteFile(j("b"), []byte("b"), 0o600))

	// A file takes the place of a file; a directory moves with what it holds.
	require.NoError(t, os.Rename(j("a"), j("b")))
	got, err := os.ReadFile(j("b"))
	require.NoError(t, err)
	require.Equal(t, "a", string(got))
	_, err = os.Stat(j("a"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.NoError(t, os.Rename(j("d"), j("moved")))
	got, err = os.ReadFile(j("moved/sub/f"))
	require.NoError(t, err)
	require.Equal(t, "f", string(got))

	require.Error(t, os.Rename(j("moved"), j("moved/sub/inside")), "a directory does not move below itself")
	require.Error(t, os.Rename(j("moved"), j("moved/new/inside")))
	_, err = os.Stat(j("moved/new"))
	require.ErrorIs(t, err, fs.ErrNotExist, "a refused move leaves nothing behind")
	require.Error(t, os.Rename(j("b"), j("moved")), "a file does not take the place of a directory")
	require.Error(t, os.Rename(j("moved"), j("b")), "a directory does not take the place of a file")
	require.ErrorIs(t, os.Rename(j("nope"), j("x")), fs.ErrNotExist)

	// An open file that is removed keeps its bytes until it is closed.
	f, err := os.Open(j("b"))
	require.NoError(t, err)
	require.NoError(t, os.Remove(j("b")))
	got, err = io.ReadAll(f)
	require.NoError(t, err)
	require.Equal(t, "a", string(got))
	require.NoError(t, f.Close())

	require.ErrorIs(t, os.Remove(j("moved")), syscall.ENOTEMPTY)
	require.ErrorIs(t, os.Remove(j("nope")), fs.ErrNotExist)
	require.NoError(t, os.RemoveAll(j("moved")))
	_, err = os.Stat(j("moved"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestTimesAndTemporaryFiles(t *testing.T) {
	dir := work(t)
	p := filepath.Join(dir, "f")
	before := time.Now().Add(-time.Second)
	require.NoError(t, os.WriteFile(p, nil, 0o600))
	st, err := os.Stat(p)
	require.NoError(t, err)
	require.False(t, st.ModTime().Before(before), "a new file is as old as its last write")
	then := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	require.NoError(t, os.Chtimes(p, then, then))
	st, err = os.Stat(p)
	require.NoError(t, err)
	require.True(t, st.ModTime().Equal(then))

	a, err := os.CreateTemp(dir, "tmp-*")
	require.NoError(t, err)
	b, err := os.CreateTemp(dir, "tmp-*")
	require.NoError(t, err)
	require.NotEqual(t, a.Name(), b.Name())
	require.NoError(t, errors.Join(a.Close(), b.Close()))
}
