package ladingverify_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdump"
	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladinglocal"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/fs/lading/ladingverify"
	"github.com/stergiotis/boxer/public/identity/identifier"
)

const firstMount identifier.TaggedId = 0xF5F5_0198_000A_0001

// tree has what the checks tell apart: a text file and a binary of several
// blocks, a file of one block, an empty one, a link, and nested directories.
func tree() fstest.MapFS {
	bin := make([]byte, 200)
	for i := range bin {
		bin[i] = byte(i * 7)
	}
	return fstest.MapFS{
		"doc/text.md":   {Data: []byte(strings.Repeat("a line of text\n", 20)), Mode: 0o644, ModTime: time.Unix(1_700_000_001, 0)},
		"doc/sub/b.bin": {Data: bin, Mode: 0o644, ModTime: time.Unix(1_700_000_002, 0)},
		"doc/empty":     {Data: []byte{}, Mode: 0o644, ModTime: time.Unix(1_700_000_003, 0)},
		"small.txt":     {Data: []byte("one\ntwo\n"), Mode: 0o644, ModTime: time.Unix(1_700_000_004, 0)},
		"link":          {Data: []byte("small.txt"), Mode: fs.ModeSymlink | 0o777, ModTime: time.Unix(1_700_000_005, 0)},
	}
}

func policy(perBlock bool) ladingingest.Policy {
	p := ladingingest.DefaultPolicy()
	p.Profile.BlockSize = 64
	p.Profile.PerBlockHash = perBlock
	return p
}

func localStore(t *testing.T) *ladinglocal.Store {
	t.Helper()
	st, err := ladinglocal.Open(context.Background(), t.TempDir(), ladingschema.ProfileFleet)
	if errors.Is(err, ladinglocal.ErrUnavailable) {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// column is the one physical column of a section's values in table.
func column(t *testing.T, st *ladinglocal.Store, table string, like string) (quoted string) {
	t.Helper()
	for rec, err := range st.Exec().QueryArrow(context.Background(),
		"SELECT name FROM system.columns WHERE database = 'boxer' AND table = '"+table+"' AND name LIKE '"+like+"'") {
		require.NoError(t, err)
		require.EqualValues(t, 1, rec.NumRows())
		v, _ := chrows.String(rec.Column(0), 0)
		quoted = "`" + strings.Clone(v) + "`"
	}
	require.NotEmpty(t, quoted)
	return
}

// found is a report's findings as check and path, the part a case states.
func found(rep ladingverify.Report, mount identifier.TaggedId) (out []string) {
	for _, f := range rep.Findings {
		if f.Mount == mount {
			out = append(out, f.Check.String()+" "+f.Path)
		}
	}
	return
}

// TestEveryDamageIsFoundTheSameWayInAStoreAndInADump damages one snapshot in
// each way a check names, and puts the store and a dump of it to the two rule
// sets. The healthy snapshots beside them are found clean, the fleet profile's
// without block digests among them.
func TestEveryDamageIsFoundTheSameWayInAStoreAndInADump(t *testing.T) {
	ctx := context.Background()
	st := localStore(t)
	key, id := ladingschema.ColNaturalKey, ladingschema.ColID
	bytesCol := column(t, st, "fsdata", "tv:blobArray:val%")
	lineCol := column(t, st, "fsdata", "tv:u32Array:val%")
	update := func(col, f, where string) string {
		return "ALTER TABLE boxer.fsdata UPDATE " + col + " = arrayMap(x -> " + f + ", " + col + ") WHERE " + where + " AND %s SETTINGS mutations_sync = 2"
	}
	block := func(path string, seq int) string {
		return fmt.Sprintf("%s = concat('%s', unhex('00%08x'))", key, path, seq)
	}

	cases := []struct {
		name     string
		perBlock bool
		// damage is run with the mount's predicate in place of each %s.
		damage []string
		want   []string
		// storeOnly is what a dump cannot show.
		storeOnly bool
		// uncommitted is a snapshot no dump can be taken of.
		uncommitted bool
	}{
		{name: "healthy, corpus", perBlock: true},
		{name: "healthy, fleet"},
		{name: "a middle block is lost", perBlock: true,
			damage: []string{"DELETE FROM boxer.fsdata WHERE " + block("doc/sub/b.bin", 1) + " AND %s"},
			want:   []string{"blocks doc/sub/b.bin"}},
		{name: "the last block is lost", perBlock: true,
			damage: []string{"DELETE FROM boxer.fsdata WHERE " + block("doc/text.md", 4) + " AND %s"},
			want:   []string{"blocks doc/text.md"}},
		{name: "a block is there twice", perBlock: true,
			damage: []string{"INSERT INTO boxer.fsdata SELECT * FROM boxer.fsdata WHERE " + block("doc/sub/b.bin", 0) + " AND %s"},
			want:   []string{"blocks doc/sub/b.bin"}},
		{name: "bytes changed under a block digest", perBlock: true,
			damage: []string{update(bytesCol, "replaceOne(x, 'two', 'TWO')", block("small.txt", 0))},
			want:   []string{"block-digest small.txt", "file-digest small.txt"}},
		{name: "bytes changed with no block digest",
			damage: []string{update(bytesCol, "replaceOne(x, 'two', 'TWO')", block("small.txt", 0))},
			want:   []string{"file-digest small.txt"}},
		{name: "a line number changed",
			damage: []string{update(lineCol, "toUInt32(x + 1)", block("doc/text.md", 2))},
			want:   []string{"lines doc/text.md"}},
		{name: "a file's entry is lost",
			damage: []string{"DELETE FROM boxer.fsmeta WHERE " + key + " = 'small.txt' AND %s"},
			want:   []string{"totals .", "orphan small.txt"}},
		{name: "a directory's entry is lost",
			damage: []string{"DELETE FROM boxer.fsmeta WHERE " + key + " = 'doc/sub' AND %s"},
			want:   []string{"totals .", "parent doc/sub/b.bin"}},
		{name: "an entry is there twice",
			damage: []string{"INSERT INTO boxer.fsmeta SELECT * FROM boxer.fsmeta WHERE " + key + " = 'link' AND %s"},
			want:   []string{"totals .", "duplicate link"}},
		{name: "the index lost the snapshot", storeOnly: true, uncommitted: true,
			damage: []string{"DELETE FROM boxer.fssnap WHERE %s"},
			want:   []string{"index ."}},
		{name: "the walk never finished", storeOnly: true, uncommitted: true,
			damage: []string{"DELETE FROM boxer.fsmeta WHERE " + key + " = '.' AND %s", "DELETE FROM boxer.fssnap WHERE %s"}},
	}

	refs := make([]ladingdump.Ref, len(cases))
	for i, tc := range cases {
		mount := firstMount + identifier.TaggedId(i)
		res, err := ladingingest.Snapshot(ctx, tree(), mount, policy(tc.perBlock), st.Stores())
		require.NoError(t, err)
		refs[i] = ladingdump.Ref{Mount: mount, Snap: res.Snap}
		for _, sql := range tc.damage {
			require.NoError(t, st.Exec().Exec(ctx, strings.ReplaceAll(sql, "%s", fmt.Sprintf("%s = %d", id, mount.Value()))), tc.name)
		}
	}

	rep, err := ladingverify.Store(ctx, st.Exec(), st.Layout(), ladingsql.Scope{AllMounts: true, AllSnapshots: true}, ladingverify.Options{})
	require.NoError(t, err)
	assert.False(t, rep.IsClean())
	require.Len(t, rep.Counts, len(ladingverify.AllChecks))
	for i, tc := range cases {
		assert.ElementsMatch(t, tc.want, found(rep, refs[i].Mount), tc.name)
	}
	require.Len(t, rep.Unfinished, 1, "the walk with no root row is listed and is no finding")
	assert.Equal(t, refs[len(refs)-1].Mount, rep.Unfinished[0].Mount)
	assert.True(t, refs[len(refs)-1].Snap.Equal(rep.Unfinished[0].Snap))

	// The same rows, with no store asked.
	var dumped []ladingdump.Ref
	for i, tc := range cases {
		if !tc.uncommitted {
			dumped = append(dumped, refs[i])
		}
	}
	var file bytes.Buffer
	_, err = ladingdump.Write(ctx, st.Exec(), st.Layout(), &file, dumped...)
	require.NoError(t, err)
	d, err := ladingdump.Open(bytes.NewReader(file.Bytes()))
	require.NoError(t, err)
	rows := d.Verify(ladingverify.Options{})
	var ofStore []ladingverify.Finding
	for _, f := range rep.Findings {
		if f.Check != ladingverify.CheckIndex {
			ofStore = append(ofStore, f)
		}
	}
	assert.Equal(t, ofStore, rows.Findings, "the two rule sets say the same of the same rows, word for word")
	assert.EqualValues(t, len(dumped), rows.Snapshots)
	assert.Equal(t, rep.Snapshots, rows.Snapshots)
	assert.Equal(t, rep.Entries, rows.Entries)
	assert.Equal(t, rep.Blocks, rows.Blocks)
	assert.Equal(t, rep.StoredBytes, rows.StoredBytes)

	t.Run("one mount, newest snapshot", func(t *testing.T) {
		one, err := ladingverify.Store(ctx, st.Exec(), st.Layout(), ladingsql.Scope{Mount: refs[0].Mount}, ladingverify.Options{})
		require.NoError(t, err)
		assert.True(t, one.IsClean())
		assert.EqualValues(t, 1, one.Snapshots)
		pinned, err := ladingverify.Store(ctx, st.Exec(), st.Layout(), ladingsql.Scope{Mount: refs[2].Mount, Snap: refs[2].Snap}, ladingverify.Options{})
		require.NoError(t, err)
		assert.Equal(t, []string{"blocks doc/sub/b.bin"}, found(pinned, refs[2].Mount))
	})
	t.Run("the list is capped and the count is not", func(t *testing.T) {
		few, err := ladingverify.Store(ctx, st.Exec(), st.Layout(), ladingsql.Scope{AllMounts: true, AllSnapshots: true}, ladingverify.Options{MaxFindings: 1})
		require.NoError(t, err)
		assert.Equal(t, rep.Counts, few.Counts)
		assert.Less(t, len(few.Findings), len(rep.Findings))
		assert.Equal(t, few.Findings[0], d.Verify(ladingverify.Options{MaxFindings: 1}).Findings[0])
	})
	t.Run("nothing in scope is not a clean report", func(t *testing.T) {
		_, err := ladingverify.Store(ctx, st.Exec(), st.Layout(), ladingsql.Scope{Mount: firstMount + 0x100}, ladingverify.Options{})
		assert.Error(t, err)
		_, err = ladingverify.Store(ctx, st.Exec(), st.Layout(), ladingsql.Scope{}, ladingverify.Options{})
		assert.Error(t, err)
	})
	t.Run("a file whose bytes changed is not handed out", func(t *testing.T) {
		v, err := ladingadapter.Open(st.Stores(), refs[6].Mount, refs[6].Snap)
		require.NoError(t, err)
		_, err = ladingverify.ReadFile(v, "small.txt")
		require.ErrorIs(t, err, ladingverify.ErrDigest)
		got, err := ladingverify.ReadFile(v, "doc/text.md")
		require.NoError(t, err)
		assert.Equal(t, tree()["doc/text.md"].Data, got)
	})
}

// view is a tree as a snapshot, with no store.
func view(t *testing.T, src fs.FS, pol ladingingest.Policy) fs.FS {
	t.Helper()
	var buf bytes.Buffer
	ref, _, _, err := ladingdump.WriteTree(context.Background(), src, firstMount, pol, &buf)
	require.NoError(t, err)
	d, err := ladingdump.Open(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	assert.True(t, d.Verify(ladingverify.Options{}).IsClean(), "what the walker writes verifies")
	v, err := d.FS(ref)
	require.NoError(t, err)
	return v
}

func TestCompareSaysHowATreeMovedOn(t *testing.T) {
	ctx := context.Background()
	same, err := ladingverify.Compare(ctx, view(t, tree(), policy(true)), tree())
	require.NoError(t, err)
	assert.Empty(t, same.Differences)
	assert.EqualValues(t, 4, same.Hashed)

	moved := tree()
	delete(moved, "doc/empty")
	moved["doc/new"] = &fstest.MapFile{Data: []byte("new"), Mode: 0o644}
	moved["small.txt"] = &fstest.MapFile{Data: []byte("one\nTWO\n"), Mode: 0o644}
	moved["doc/text.md"] = &fstest.MapFile{Data: []byte("short"), Mode: 0o644}
	moved["link"] = &fstest.MapFile{Data: []byte("doc"), Mode: fs.ModeSymlink | 0o777}
	delete(moved, "doc/sub/b.bin")
	moved["doc/sub"] = &fstest.MapFile{Data: []byte("a file now"), Mode: 0o644}
	cmp, err := ladingverify.Compare(ctx, view(t, tree(), policy(true)), moved)
	require.NoError(t, err)
	got := map[string]string{}
	for _, d := range cmp.Differences {
		got[d.Path] = d.Change.String()
	}
	assert.Equal(t, map[string]string{
		"doc/empty": "missing", "doc/new": "added", "small.txt": "content", "doc/text.md": "content",
		"link": "target", "doc/sub": "kind", "doc/sub/b.bin": "missing",
	}, got)

	// Without digests a size is all there is to compare, and the report says
	// how often that was so.
	pol := policy(false)
	pol.MetaOnly = true
	delete(moved, "doc/text.md")
	meta, err := ladingverify.Compare(ctx, view(t, fstest.MapFS{"small.txt": tree()["small.txt"]}, pol), fstest.MapFS{"small.txt": moved["small.txt"]})
	require.NoError(t, err)
	assert.Empty(t, meta.Differences)
	assert.EqualValues(t, 1, meta.SizeOnly)

	_, err = ladingverify.Compare(ctx, tree(), tree())
	assert.Error(t, err, "a tree that is no snapshot has nothing recorded to compare with")
}
