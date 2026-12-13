package ladingfs

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/fs/lading/ladinglocal"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

const (
	mountDocs  = "0xF5F50198000C0001"
	mountOther = "0xF5F50198000C0002"
)

// result is one `boxer fs` invocation, as a shell sees it.
type result struct {
	out  string
	err  string
	code int
}

func runFs(t *testing.T, args ...string) (r result) {
	t.Helper()
	var o, e bytes.Buffer
	root := NewCliCommand()
	root.Writer, root.ErrWriter = &o, &e
	root.ExitErrHandler = func(context.Context, *cli.Command, error) {}
	err := root.Run(context.Background(), append([]string{"fs"}, args...))
	r = result{out: o.String()}
	if err != nil {
		r.code = 1
		var coded cli.ExitCoder
		if errors.As(err, &coded) {
			r.code = coded.ExitCode()
		}
		e.WriteString(err.Error())
	}
	r.err = e.String()
	return
}

func ok(t *testing.T, args ...string) string {
	t.Helper()
	r := runFs(t, args...)
	require.Zero(t, r.code, "%v: %s", args, r.err)
	return r.out
}

// rows reads what --json printed.
func rows(t *testing.T, out string) (got []map[string]any) {
	t.Helper()
	for line := range strings.Lines(out) {
		var row map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &row), line)
		got = append(got, row)
	}
	return
}

func column(got []map[string]any, name string) (vals []any) {
	for _, row := range got {
		vals = append(vals, row[name])
	}
	return
}

// schemaOnce asks for the tables' shape once. Every verb checks it, which a
// server answers at once and a local store starts a process for, several per
// verb.
type schemaOnce struct {
	recordstore.ExecutorI
	seen map[string][]arrow.RecordBatch
}

func (inst *schemaOnce) QueryArrow(ctx context.Context, sql string) iter.Seq2[arrow.RecordBatch, error] {
	if !strings.Contains(sql, "system.") {
		return inst.ExecutorI.QueryArrow(ctx, sql)
	}
	return func(yield func(arrow.RecordBatch, error) bool) {
		if _, ok := inst.seen[sql]; !ok {
			var recs []arrow.RecordBatch
			for rec, err := range inst.ExecutorI.QueryArrow(ctx, sql) {
				if err != nil {
					yield(nil, err)
					return
				}
				recs = append(recs, rec)
			}
			inst.seen[sql] = recs
		}
		for _, rec := range inst.seen[sql] {
			rec.Retain()
			if !yield(rec, nil) {
				return
			}
		}
	}
}

// Exec drops what is held: the statement may create a table.
func (inst *schemaOnce) Exec(ctx context.Context, sql string) error {
	if !strings.HasPrefix(sql, "DELETE") {
		inst.release()
	}
	return inst.ExecutorI.Exec(ctx, sql)
}

func (inst *schemaOnce) release() {
	for _, recs := range inst.seen {
		for _, rec := range recs {
			rec.Release()
		}
	}
	clear(inst.seen)
}

// useLocalStore points the verbs at a store of the test's own.
func useLocalStore(t *testing.T) *ladinglocal.Store {
	t.Helper()
	st, err := ladinglocal.Open(context.Background(), t.TempDir(), ladingschema.ProfileCorpus)
	if errors.Is(err, ladinglocal.ErrUnavailable) {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	require.NoError(t, err)
	before := connect
	exec := &schemaOnce{ExecutorI: st.Exec(), seen: map[string][]arrow.RecordBatch{}}
	connect = func(context.Context) (recordstore.ExecutorI, error) { return exec, nil }
	t.Cleanup(func() {
		connect = before
		exec.release()
		_ = st.Close()
	})
	return st
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o640))
	}
}

// liveTree is a directory as it stands for the second snapshot, and change
// what turned the first into it.
func liveTree(t *testing.T) (dir string, change func()) {
	t.Helper()
	dir = t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a/one.md":   "first\nsecond TODO\n",
		"a/b/two.md": "todo here\n",
		"gone.txt":   "gone\n",
		"z.bin":      "\x00\x01\x02",
	})
	require.NoError(t, os.Symlink("a/one.md", filepath.Join(dir, "link")))
	old := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	for _, name := range []string{"a/one.md", "a/b/two.md", "gone.txt", "z.bin"} {
		require.NoError(t, os.Chtimes(filepath.Join(dir, name), old, old))
	}
	require.NoError(t, os.Chmod(filepath.Join(dir, "z.bin"), 0o500))
	return dir, func() {
		require.NoError(t, os.Remove(filepath.Join(dir, "gone.txt")))
		writeFiles(t, dir, map[string]string{"a/one.md": "first\nsecond DONE\nthird TODO\n", "new.txt": "new\n"})
	}
}

// TestTheVerbsOverAStore goes the way a person would: take two snapshots
// under a name, look around, search, compare, verify, and take it out again.
func TestTheVerbsOverAStore(t *testing.T) {
	st := useLocalStore(t)
	dir, change := liveTree(t)
	ok(t, "snapshot", "--mount", mountDocs, "--name", "docs", dir)
	change()
	ok(t, "snapshot", "--mount", "docs", dir)
	ok(t, "snapshot", "--mount", mountOther, filepath.Join(dir, "a"))

	t.Run("mounts and snapshots", func(t *testing.T) {
		got := rows(t, ok(t, "mounts", "--json"))
		assert.Equal(t, []any{mountDocs, mountOther}, column(got, "mount"))
		assert.Equal(t, []any{"docs", ""}, column(got, "name"))
		assert.Equal(t, []any{2.0, 1.0}, column(got, "snapshots"))
		snaps := rows(t, ok(t, "snapshots", "docs", "--json"))
		require.Len(t, snaps, 2)
		// What is listed is an address, whichever way round it is used.
		newest, oldest := snaps[0]["address"].(string), snaps[1]["address"].(string)
		assert.Equal(t, "first\nsecond TODO\n", ok(t, "cat", oldest+":a/one.md"))
		assert.Equal(t, ok(t, "cat", "docs:a/one.md"), ok(t, "cat", newest+":/a/one.md"))
		assert.Equal(t, ok(t, "cat", "docs@latest~1:gone.txt"), "gone\n")
	})

	t.Run("ls and stat", func(t *testing.T) {
		assert.Equal(t, []any{"a", "link", "new.txt", "z.bin"}, column(rows(t, ok(t, "ls", "docs", "--json")), "path"))
		assert.Equal(t, []any{"a/b", "a/b/two.md", "a/one.md"}, column(rows(t, ok(t, "ls", "-R", "docs:a", "--json")), "path"))
		cut := runFs(t, "ls", "-R", "docs", "--limit", "2")
		assert.Equal(t, 3, strings.Count(cut.out, "\n"), "a header and two rows")
		assert.Contains(t, cut.err, "only the first 2 rows")
		link := rows(t, ok(t, "stat", "docs:link", "--json"))[0]
		assert.Equal(t, "symlink", link["kind"])
		assert.Equal(t, "a/one.md", link["link_target"])
		assert.Equal(t, mountDocs, link["mount"])
		assert.Contains(t, ok(t, "stat", "docs:z.bin"), "-r-x------")
	})

	t.Run("find, grep, du, history", func(t *testing.T) {
		assert.Equal(t, []any{"a/b/two.md", "a/one.md"}, column(rows(t, ok(t, "find", "docs", "--ext", "MD", "--json")), "path"))
		assert.Equal(t, []any{"a/one.md"}, column(rows(t, ok(t, "find", "docs:a", "--match", "one", "--min-size", "5", "--json")), "path"))
		assert.Equal(t, "a/one.md:3:third TODO\n", ok(t, "grep", "TODO", "docs"))
		assert.Equal(t, "a/b/two.md:1:todo here\na/one.md:3:third TODO\n", ok(t, "grep", "-i", "todo", "docs:a"))
		every := ok(t, "grep", "TODO", "*@*")
		assert.Contains(t, every, mountOther+"@", "with many snapshots in scope a line says which it is from")
		assert.Equal(t, 3, strings.Count(every, "\n"))
		// Every line matches the empty pattern, and a file has no line after
		// its last newline.
		assert.Equal(t, 3, strings.Count(ok(t, "grep", "", "docs:a/one.md"), "\n"))
		du := rows(t, ok(t, "du", "docs", "--json"))
		assert.Equal(t, ".", du[0]["directory"])
		assert.Equal(t, 5.0, du[0]["files"], "a symlink counts, a directory does not")
		sizes := column(rows(t, ok(t, "history", "docs:a/one.md", "--json")), "size")
		assert.Equal(t, []any{18.0, 29.0}, sizes)
	})

	t.Run("diff", func(t *testing.T) {
		changes := func(args ...string) map[string]any {
			got := map[string]any{}
			for _, row := range rows(t, ok(t, append(append([]string{"diff"}, args...), "--json", "--ignore-times")...)) {
				got[row["path"].(string)] = row["change"]
			}
			return got
		}
		want := map[string]any{"a/one.md": "modified", "gone.txt": "removed", "new.txt": "added"}
		assert.Equal(t, want, changes("docs"), "alone, a mount is its newest snapshot against the one before")
		assert.Equal(t, want, changes("docs@latest~1", "docs"))
		assert.Equal(t, map[string]any{"a/one.md": "modified"}, changes("docs@latest~1:a", "docs:a"))
		assert.Empty(t, changes("docs@latest"))
	})

	t.Run("sql", func(t *testing.T) {
		got := rows(t, ok(t, "sql", "--json", "SELECT mount, toUInt64(18446744073709551615) AS big, NULL AS none, [1, 2] AS list, unhex('ff00') AS raw FROM fssnap("+mountOther+")"))
		require.Len(t, got, 1)
		assert.Equal(t, map[string]any{"mount": mountOther, "big": "18446744073709551615", "none": nil, "list": []any{1.0, 2.0}, "raw": "ff00"}, got[0])
		assert.Contains(t, ok(t, "sql", "--expand", "SELECT count() AS n FROM fs('*')"), "boxer.fsmeta")
		// A prelude's slot is named after the column it is compared with, and
		// the one is not taken for the other.
		got = rows(t, ok(t, "sql", "--json", "SET param_m = '"+mountDocs+"';\nSET param_path = 'new.txt';\nSET param_top = 5;\n"+
			"SELECT path, mount AS \"m@gloss/taggedid\" FROM fs({m:String}) WHERE path = {path:String} LIMIT {top:UInt64}"))
		assert.Equal(t, []map[string]any{{"path": "new.txt", "m": mountDocs}}, got)
		assert.Contains(t, runFs(t, "sql", "SELECT {x:String} AS x FROM fs('*')").err, "the slot has no value")
		for _, sql := range []string{"INSERT INTO boxer.fsmeta SELECT * FROM boxer.fsmeta", "SELECT * FROM url('http://localhost/x', 'CSV')", "SET max_threads = 1; SELECT 1"} {
			r := runFs(t, "sql", sql)
			assert.Equal(t, 1, r.code, sql)
			assert.Contains(t, r.err, "not a statement that only reads", sql)
		}
	})

	t.Run("refusals say what to do", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			says string
		}{
			{[]string{"ls"}, "boxer fs mounts"},
			{[]string{"ls", "nosuch"}, "no mount goes by that name"},
			{[]string{"ls", "0xF5F50198000C0009"}, "no complete snapshot"},
			{[]string{"ls", "0"}, "not a valid tagged id"},
			{[]string{"ls", "docs@yesterday"}, "names no snapshot"},
			{[]string{"ls", "docs@2020-01-01T00:00:00Z"}, "no complete snapshot of that instant"},
			{[]string{"ls", "docs@latest~7"}, "fewer snapshots"},
			{[]string{"ls", "*"}, "one snapshot of one mount"},
			{[]string{"ls", "docs:../x"}, "leaves the snapshot"},
			{[]string{"cat", "docs:nope"}, "no such path"},
			{[]string{"cat", "docs:a"}, "a directory"},
			{[]string{"verify"}, "name what to verify"},
			{[]string{"verify", "docs:a"}, "verified whole"},
			{[]string{"history", "docs@latest:a"}, "MOUNT:PATH"},
		} {
			r := runFs(t, tc.args...)
			assert.Equal(t, 1, r.code, "%v", tc.args)
			assert.Contains(t, r.err, tc.says, "%v", tc.args)
			assert.Empty(t, r.out, "%v", tc.args)
		}
	})

	t.Run("verify", func(t *testing.T) {
		var doc map[string]any
		require.NoError(t, json.Unmarshal([]byte(ok(t, "verify", "*@*", "--json")), &doc))
		assert.Equal(t, verifySchema, doc["schema"])
		assert.Equal(t, true, doc["sound"])
		assert.Equal(t, 3.0, doc["snapshots"])
		assert.Contains(t, ok(t, "verify", "docs", "--against", dir), "same: the directory is what the snapshot holds")
		r := runFs(t, "verify", "docs@latest~1", "--against", dir)
		assert.Equal(t, exitDiffers, r.code)
		assert.Contains(t, r.out, "new.txt: added")
		assert.Contains(t, r.out, "sound:")
	})

	t.Run("a store's snapshots travel as a file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "docs.lading.arrow")
		ok(t, "dump", "--out", file, "--snapshot", "docs@*")
		assert.Equal(t, []any{2.0}, column(rows(t, ok(t, "mounts", "--dump", file, "--json")), "snapshots"))
		assert.Equal(t, "gone\n", ok(t, "cat", "--dump", file, "@latest~1:gone.txt"))
		ok(t, "verify", "--dump", file)

		r := runFs(t, "load", file)
		assert.Equal(t, 1, r.code)
		assert.Contains(t, r.err, "--replace")
		ok(t, "load", "--replace", file)
		ok(t, "verify", "*@*")
		assert.Equal(t, []any{2.0, 1.0}, column(rows(t, ok(t, "mounts", "--json")), "snapshots"))
	})

	t.Run("damage", func(t *testing.T) {
		// This mount's root is the directory a.
		require.NoError(t, st.Exec().Exec(context.Background(),
			"DELETE FROM boxer.fsdata WHERE "+ladingschema.ColNaturalKey+" = concat('b/two.md', unhex('0000000000')) AND "+ladingschema.ColID+" = "+mountOtherDecimal))
		r := runFs(t, "verify", mountOther)
		assert.Equal(t, exitDamaged, r.code)
		assert.Contains(t, r.out, "b/two.md: blocks: the entry counts 1 blocks and 10 bytes; the rows are 0 and 0")
		assert.Equal(t, exitDamaged, runFs(t, "verify", "*", "--json").code)
		ok(t, "verify", "docs")
	})

	t.Run("purge", func(t *testing.T) {
		assert.Equal(t, 1, runFs(t, "purge", "--mount", "docs", "--snapshot", "*").code)
		ok(t, "purge", "--mount", "docs", "--snapshot", "latest")
		assert.Equal(t, []any{1.0, 1.0}, column(rows(t, ok(t, "mounts", "--json")), "snapshots"))
		assert.Equal(t, "gone\n", ok(t, "cat", "docs:gone.txt"), "the older snapshot is the newest now")
		ok(t, "purge", "--mount", "docs")
		assert.Equal(t, []any{mountOther}, column(rows(t, ok(t, "mounts", "--json")), "mount"))
	})
}

const mountOtherDecimal = "17723073660933898242"

// TestADumpIsReadAndExtractedWithNoServer: a directory goes into a file and
// comes out as it was, with a connect that fails.
func TestADumpIsReadAndExtractedWithNoServer(t *testing.T) {
	before := connect
	connect = func(context.Context) (recordstore.ExecutorI, error) { return nil, errors.New("no server in this test") }
	t.Cleanup(func() { connect = before })

	dir, _ := liveTree(t)
	file := filepath.Join(t.TempDir(), "x.lading.arrow")
	ok(t, "dump", "--out", file, dir)
	assert.Equal(t, []any{"a", "gone.txt", "link", "z.bin"}, column(rows(t, ok(t, "ls", "--dump", file, "--json")), "path"))
	assert.Equal(t, "first\nsecond TODO\n", ok(t, "cat", "--dump", file, ":link"), "a link is followed")
	assert.Contains(t, ok(t, "verify", "--dump", file, "--against", dir), "same:")
	assert.Contains(t, ok(t, "snapshots", "--dump", file), "90d")

	back := filepath.Join(t.TempDir(), "back")
	assert.Contains(t, ok(t, "extract", "--dump", file, back), "files=4 directories=3 symlinks=1")
	assert.Contains(t, ok(t, "verify", "--dump", file, "--against", back), "same:")
	for _, name := range []string{"a/one.md", "a/b/two.md", "gone.txt", "z.bin", "a", "a/b"} {
		want, err := os.Lstat(filepath.Join(dir, name))
		require.NoError(t, err)
		got, err := os.Lstat(filepath.Join(back, name))
		require.NoError(t, err)
		assert.Equal(t, want.Mode(), got.Mode(), name)
		assert.True(t, want.ModTime().Equal(got.ModTime()), name)
	}

	r := runFs(t, "extract", "--dump", file, back)
	assert.Equal(t, 1, r.code)
	assert.Contains(t, r.err, "not empty")

	part := filepath.Join(t.TempDir(), "part")
	ok(t, "extract", "--dump", file, ":a", part)
	assert.FileExists(t, filepath.Join(part, "b", "two.md"), "a directory's content goes straight into the target")
	one := filepath.Join(t.TempDir(), "one")
	ok(t, "extract", "--dump", file, ":a/one.md", one)
	assert.FileExists(t, filepath.Join(one, "one.md"))

	assert.Equal(t, 1, runFs(t, "ls", "--dump", file, "docs").code, "a dump records no names")
	assert.Equal(t, 1, runFs(t, "mounts").code)
}

// TestExtractSaysWhatItCouldNotRestore: content that is not in the snapshot
// is listed, and the rest is written.
func TestExtractSaysWhatItCouldNotRestore(t *testing.T) {
	dir, _ := liveTree(t)
	file := filepath.Join(t.TempDir(), "x.lading.arrow")
	ok(t, "dump", "--out", file, "--inline-max", "10", dir)
	back := filepath.Join(t.TempDir(), "back")
	r := runFs(t, "extract", "--dump", file, back)
	assert.Equal(t, exitIncomplete, r.code)
	assert.Contains(t, r.err, "a/one.md: ")
	assert.Contains(t, r.err, "1 node(s) could not be restored")
	assert.FileExists(t, filepath.Join(back, "gone.txt"))
	assert.NoFileExists(t, filepath.Join(back, "a", "one.md"))
}

// TestExtractStaysInItsDirectory: a link that leads out is written as a link
// and nothing goes through it.
func TestExtractStaysInItsDirectory(t *testing.T) {
	outside := t.TempDir()
	dir := t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "out")))
	writeFiles(t, dir, map[string]string{"f": "x"})
	file := filepath.Join(t.TempDir(), "x.lading.arrow")
	ok(t, "dump", "--out", file, dir)
	back := filepath.Join(t.TempDir(), "back")
	ok(t, "extract", "--dump", file, back)
	target, err := os.Readlink(filepath.Join(back, "out"))
	require.NoError(t, err)
	assert.Equal(t, outside, target)
	left, err := os.ReadDir(outside)
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestLoadIntoAnEmptyStore(t *testing.T) {
	useLocalStore(t)
	dir, _ := liveTree(t)
	file := filepath.Join(t.TempDir(), "x.lading.arrow")
	ok(t, "dump", "--out", file, "--mount", mountDocs, dir)
	out := ok(t, "load", "--ttl-days", "7", file)
	assert.Contains(t, out, "loaded mount="+mountDocs)
	got := rows(t, ok(t, "mounts", "--json"))
	require.Len(t, got, 1)
	expires, err := time.Parse(time.RFC3339, got[0]["expires"].(string))
	require.NoError(t, err)
	assert.Less(t, time.Until(expires), 9*24*time.Hour)
	assert.Contains(t, ok(t, "verify", mountDocs, "--against", dir), "same:")
}

func TestParseAddress(t *testing.T) {
	at := time.Date(2026, 8, 20, 10, 15, 0, 967744578, time.UTC)
	for text, want := range map[string]address{
		"docs":                                  {mount: "docs", path: "."},
		"docs:":                                 {mount: "docs", path: "."},
		"docs:/a//b/":                           {mount: "docs", path: "a/b"},
		"docs:a:b":                              {mount: "docs", path: "a:b"},
		"docs@latest":                           {mount: "docs", named: true, path: "."},
		"docs@latest~2:a@b:c":                   {mount: "docs", named: true, snap: snapRef{back: 2}, path: "a@b:c"},
		"*@*":                                   {mount: "*", named: true, snap: snapRef{all: true}, path: "."},
		":a":                                    {path: "a"},
		"@latest:a":                             {named: true, path: "a"},
		"0x1@1787220900967744578:a":             {mount: "0x1", named: true, snap: snapRef{at: at}, path: "a"},
		"d@20260820T101500.967744578Z:a":        {mount: "d", named: true, snap: snapRef{at: at}, path: "a"},
		"d@2026-08-20T10:15:00.967744578Z":      {mount: "d", named: true, snap: snapRef{at: at}, path: "."},
		"d@2026-08-20T10:15:00.967744578Z:a:b":  {mount: "d", named: true, snap: snapRef{at: at}, path: "a:b"},
		"d@2026-08-20 10:15:00.967744578:a":     {mount: "d", named: true, snap: snapRef{at: at}, path: "a"},
		"d@2026-08-20T12:15:00.967744578+02:00": {mount: "d", named: true, snap: snapRef{at: at}, path: "."},
	} {
		got, err := parseAddress(text)
		require.NoError(t, err, text)
		want.text = text
		assert.Equal(t, want, got, text)
	}
	for _, text := range []string{"docs@", "docs@nope", "docs@nope:a", "docs@latest~x", "docs@1787220900", "docs:a/../b", "docs:.."} {
		_, err := parseAddress(text)
		assert.Error(t, err, text)
	}
}

func TestWhatATerminalIsShown(t *testing.T) {
	assert.Equal(t, "a b", quoted("a b"))
	assert.Equal(t, `"a\x1b[2Jb"`, quoted("a\x1b[2Jb"))
	assert.Equal(t, `"a\xff"`, quoted("a\xff"))
	assert.Equal(t, "\tif x {", printable("\tif x {"))
	assert.Equal(t, `x\x1b[0m`, printable("x\x1b[0m"))
	assert.Equal(t, `\xffé`, printable("\xffé"))
}
