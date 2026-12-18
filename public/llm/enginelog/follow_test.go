package enginelog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/functional/option"
)

type readResult struct {
	lines   []string
	offsets []int64
	files   []FileId
}

func readAll(t *testing.T, f *Follower) (r readResult) {
	t.Helper()
	for line, err := range f.All(context.Background()) {
		require.NoError(t, err)
		r.lines = append(r.lines, string(line.Bytes))
		r.offsets = append(r.offsets, line.Offset)
		r.files = append(r.files, line.File)
	}
	return
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(s)
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

func TestFollower_MissingThenAppended(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	f := NewFollower(path, nil, 0)

	assert.Empty(t, readAll(t, f).lines)
	assert.True(t, f.Stats().Missing)

	appendTo(t, path, "a\nb\n")
	r := readAll(t, f)
	assert.Equal(t, []string{"a", "b"}, r.lines)
	assert.Equal(t, []int64{0, 2}, r.offsets)
	assert.False(t, f.Stats().Missing)

	assert.Empty(t, readAll(t, f).lines, "nothing new")
}

// A file's identity is its first line: it is there once the line is
// complete, and growth does not change it.
func TestFollower_IdentityIsTheFirstLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	appendTo(t, path, "fir")
	f := NewFollower(path, nil, 0)
	assert.Empty(t, readAll(t, f).lines, "no identity before the first line is complete")

	appendTo(t, path, "st\n")
	r := readAll(t, f)
	require.Equal(t, []string{"first"}, r.lines)
	id := r.files[0]
	assert.Len(t, id.String(), 16)

	appendTo(t, path, strings.Repeat("more\n", 2000))
	r = readAll(t, f)
	require.Len(t, r.lines, 2000)
	assert.Equal(t, id, r.files[1999], "a file that grew is the same file")
	assert.Zero(t, f.Stats().Resets)

	// A first line longer than the identity covers is identified by its
	// beginning, before its newline arrives.
	long := filepath.Join(t.TempDir(), "long.jsonl")
	appendTo(t, long, strings.Repeat("z", 5000))
	g := NewFollower(long, nil, 0)
	assert.Empty(t, readAll(t, g).lines)
	appendTo(t, long, "\nnext\n")
	r = readAll(t, g)
	assert.Equal(t, []string{strings.Repeat("z", 5000), "next"}, r.lines)
	assert.Equal(t, r.files[0], r.files[1])
}

func TestFollower_PartialLastLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	appendTo(t, path, "first\nsec")
	f := NewFollower(path, nil, 0)

	assert.Equal(t, []string{"first"}, readAll(t, f).lines)

	appendTo(t, path, "ond\r\n\n  \nthird\n")
	r := readAll(t, f)
	assert.Equal(t, []string{"second", "third"}, r.lines, "CR stripped, blank lines skipped")
	assert.Equal(t, []int64{6, 18}, r.offsets, "the partial line was not taken before")
	assert.Equal(t, int64(3), f.Stats().Lines, "first, second, third")
}

func TestFollower_ReplacedFileIsAnotherFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "requests.jsonl")
	appendTo(t, path, `{"ts":"2026-01-02T03:00:00Z","event":"start"}`+"\n")
	var asked []FileId
	f := NewFollower(path, func(_ context.Context, file FileId) (option.Option[int64], error) {
		asked = append(asked, file)
		return option.None[int64](), nil
	}, 0)
	first := readAll(t, f)
	require.Len(t, first.lines, 1)

	// Another generation at the same path, already longer than what was read.
	other := filepath.Join(dir, "next.jsonl")
	appendTo(t, other, `{"ts":"2026-01-02T05:00:00Z","event":"start"}`+"\n"+`{"ts":"2026-01-02T05:00:01Z","event":"request"}`+"\n")
	require.NoError(t, os.Rename(other, path))

	r := readAll(t, f)
	require.Len(t, r.lines, 2)
	assert.True(t, strings.Contains(r.lines[0], "05:00:00"))
	assert.Equal(t, int64(0), r.offsets[0])
	assert.NotEqual(t, first.files[0], r.files[0])
	assert.Equal(t, []FileId{first.files[0], r.files[0]}, asked, "resume is asked once for each file")
	assert.Equal(t, int64(1), f.Stats().Resets)
}

// A follower that is told the last line known for a file continues after
// that line; told nothing it reads from the start; and told an offset the
// file does not reach it reads from the start too.
func TestFollower_ResumesAfterTheLastKnownLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	appendTo(t, path, "one\ntwo\nthree\n")

	at := func(last option.Option[int64]) ResumeFunc {
		return func(context.Context, FileId) (option.Option[int64], error) { return last, nil }
	}
	r := readAll(t, NewFollower(path, at(option.Some(int64(4))), 0))
	assert.Equal(t, []string{"three"}, r.lines, "the line at offset 4 is known")
	assert.Equal(t, []int64{8}, r.offsets)

	assert.Empty(t, readAll(t, NewFollower(path, at(option.Some(int64(8))), 0)).lines, "the last line is known")
	assert.Len(t, readAll(t, NewFollower(path, at(option.None[int64]()), 0)).lines, 3)

	beyond := NewFollower(path, at(option.Some(int64(4096))), 0)
	assert.Len(t, readAll(t, beyond).lines, 3)
	assert.Equal(t, int64(1), beyond.Stats().Resets)

	// Forget makes the follower ask again.
	asks := 0
	f := NewFollower(path, func(context.Context, FileId) (option.Option[int64], error) {
		asks++
		return option.Some(int64(4)), nil
	}, 0)
	assert.Len(t, readAll(t, f).lines, 1)
	assert.Empty(t, readAll(t, f).lines)
	f.Forget()
	assert.Equal(t, []string{"three"}, readAll(t, f).lines)
	assert.Equal(t, 2, asks)
}

func TestFollower_ResumeFailureEndsTheRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	appendTo(t, path, "one\n")
	fail := true
	f := NewFollower(path, func(context.Context, FileId) (option.Option[int64], error) {
		if fail {
			return option.None[int64](), os.ErrDeadlineExceeded
		}
		return option.None[int64](), nil
	}, 0)
	var got error
	n := 0
	for _, err := range f.All(context.Background()) {
		got = err
		n++
	}
	require.ErrorIs(t, got, os.ErrDeadlineExceeded)
	assert.Equal(t, 1, n, "no line is read from a file whose place is not known")
	fail = false
	assert.Equal(t, []string{"one"}, readAll(t, f).lines)
}

func TestFollower_EarlyBreakContinuesAfterLastTaken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	appendTo(t, path, "a\nb\nc\n")
	f := NewFollower(path, nil, 0)
	for line, err := range f.All(context.Background()) {
		require.NoError(t, err)
		assert.Equal(t, "a", string(line.Bytes))
		break
	}
	assert.Equal(t, []string{"b", "c"}, readAll(t, f).lines)
}

func TestFollower_OverlongLineSkipped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	long := strings.Repeat("x", 200_000)
	appendTo(t, path, "short\n"+long)
	f := NewFollower(path, nil, 1000)

	assert.Equal(t, []string{"short"}, readAll(t, f).lines)
	assert.Zero(t, f.Stats().Overlong, "not counted before its newline")

	appendTo(t, path, "\nafter\n")
	r := readAll(t, f)
	assert.Equal(t, []string{"after"}, r.lines)
	assert.Equal(t, []int64{6 + 200_000 + 1}, r.offsets)
	assert.Equal(t, int64(1), f.Stats().Overlong)

	exact := strings.Repeat("y", 1000)
	appendTo(t, path, exact+"\n")
	assert.Equal(t, []string{exact}, readAll(t, f).lines, "a line of exactly the bound is kept")
}

func TestFollower_CancelledContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	appendTo(t, path, "a\nb\n")
	f := NewFollower(path, nil, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var got error
	for _, err := range f.All(ctx) {
		got = err
	}
	require.ErrorIs(t, got, context.Canceled)
	assert.Len(t, readAll(t, f).lines, 2, "nothing was taken")
}
