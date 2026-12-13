package ladingdump_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdump"
	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladinglocal"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/fs/lading/ladingverify"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	mountA identifier.TaggedId = 0xF5F5_0198_0009_0001
	mountB identifier.TaggedId = 0xF5F5_0198_0009_0002
)

// blockSize is small so a file of the fixture spans blocks.
const blockSize = 64

// tree is a report as it is committed: a text beside a folder of binary
// results, the shape a reader resolves with relative paths. The text spans
// several blocks; one result is larger than a block and one is empty.
func tree() fstest.MapFS {
	var text bytes.Buffer
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&text, "line %d\n", i)
	}
	bin := make([]byte, 500)
	for i := range bin {
		bin[i] = byte(i * 7)
	}
	return fstest.MapFS{
		"doc/report.md":            {Data: text.Bytes(), Mode: 0o644, ModTime: time.Unix(1_700_000_001, 0)},
		"doc/report.blobs/a.arrow": {Data: bin, Mode: 0o644, ModTime: time.Unix(1_700_000_002, 0)},
		"doc/report.blobs/b.arrow": {Data: []byte{0, 1, 2, 0xff}, Mode: 0o600, ModTime: time.Unix(1_700_000_003, 0)},
		"doc/report.blobs/empty":   {Data: []byte{}, Mode: 0o644, ModTime: time.Unix(1_700_000_004, 0)},
		"top.txt":                  {Data: []byte("top\n"), Mode: 0o644, ModTime: time.Unix(1_700_000_005, 0)},
		"link.txt":                 {Data: []byte("top.txt"), Mode: fs.ModeSymlink | 0o777, ModTime: time.Unix(1_700_000_006, 0)},
	}
}

func policy() ladingingest.Policy {
	p := ladingingest.DefaultPolicy()
	p.Ttl = ladingingest.TtlClass7d
	p.Profile.BlockSize = blockSize
	return p
}

// origin is a store with snapshots in it, the place a dump is written from.
func origin(t *testing.T) *ladinglocal.Store {
	t.Helper()
	st, err := ladinglocal.Open(context.Background(), t.TempDir(), ladingschema.ProfileFleet)
	if errors.Is(err, ladinglocal.ErrUnavailable) {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func snapshot(t *testing.T, st *ladinglocal.Store, mount identifier.TaggedId, src fs.FS) ladingdump.Ref {
	t.Helper()
	res, err := ladingingest.Snapshot(context.Background(), src, mount, policy(), st.Stores())
	require.NoError(t, err)
	return ladingdump.Ref{Mount: mount, Snap: res.Snap}
}

func write(t *testing.T, st *ladinglocal.Store, refs ...ladingdump.Ref) ([]byte, ladingdump.Stats) {
	t.Helper()
	var buf bytes.Buffer
	stats, err := ladingdump.Write(context.Background(), st.Exec(), st.Layout(), &buf, refs...)
	require.NoError(t, err)
	return buf.Bytes(), stats
}

func open(t *testing.T, dump []byte) *ladingdump.Dump {
	t.Helper()
	d, err := ladingdump.Open(bytes.NewReader(dump))
	require.NoError(t, err)
	return d
}

// writeTree is a tree written straight to a dump, which needs no store.
func writeTree(t *testing.T, src fs.FS, pol ladingingest.Policy) ([]byte, ladingdump.Ref) {
	t.Helper()
	var buf bytes.Buffer
	ref, _, _, err := ladingdump.WriteTree(context.Background(), src, mountA, pol, &buf)
	require.NoError(t, err)
	return buf.Bytes(), ref
}

// TestADumpReadsAsTheTreeItWasTakenFrom is the package's acceptance: a tree
// snapshotted into a store, written to a dump and opened with no store is a
// well-behaved io/fs holding the same files, judged by the standard library's
// conformance test and by a second view opened on the origin store.
func TestADumpReadsAsTheTreeItWasTakenFrom(t *testing.T) {
	st := origin(t)
	src := tree()
	ref := snapshot(t, st, mountA, src)

	dump, stats := write(t, st, ref)
	assert.Equal(t, 1, stats.Snapshots)
	assert.Positive(t, stats.EntryRows)
	assert.Positive(t, stats.BlockRows)

	d := open(t, dump)
	require.Equal(t, []ladingdump.Ref{ref}, utc(d.Snapshots()))
	fsys, err := d.FS(ref)
	require.NoError(t, err)

	require.NoError(t, fstest.TestFS(fsys,
		"doc/report.md", "doc/report.blobs/a.arrow", "doc/report.blobs/b.arrow", "doc/report.blobs/empty", "top.txt", "link.txt"))

	want, err := ladingadapter.Open(st.Stores(), ref.Mount, ref.Snap)
	require.NoError(t, err)
	for _, name := range []string{"doc/report.md", "doc/report.blobs/a.arrow", "doc/report.blobs/b.arrow", "doc/report.blobs/empty", "top.txt"} {
		got, rerr := fs.ReadFile(fsys, name)
		require.NoError(t, rerr, name)
		assert.Equal(t, src[name].Data, got, name)

		wantInfo, serr := fs.Stat(want, name)
		require.NoError(t, serr, name)
		gotInfo, serr := fs.Stat(fsys, name)
		require.NoError(t, serr, name)
		assert.Equal(t, wantInfo.Size(), gotInfo.Size(), name)
		assert.Equal(t, wantInfo.Mode(), gotInfo.Mode(), name)
		assert.True(t, wantInfo.ModTime().Equal(gotInfo.ModTime()), name)
	}
	target, err := fsys.ReadLink("link.txt")
	require.NoError(t, err)
	assert.Equal(t, "top.txt", target)
}

// TestAReportIsReadBesideItsText: a reader that holds the text's folder and
// resolves relative paths under it, as a notebook's reader does, finds the
// results.
func TestAReportIsReadBesideItsText(t *testing.T) {
	src := tree()
	dump, ref := writeTree(t, src, policy())

	fsys, err := open(t, dump).FS(ref)
	require.NoError(t, err)
	beside, err := fs.Sub(fsys, "doc")
	require.NoError(t, err)
	got, err := fs.ReadFile(beside, "report.blobs/a.arrow")
	require.NoError(t, err)
	assert.Equal(t, src["doc/report.blobs/a.arrow"].Data, got)
	names, err := fs.Glob(beside, "report.blobs/*.arrow")
	require.NoError(t, err)
	assert.Equal(t, []string{"report.blobs/a.arrow", "report.blobs/b.arrow"}, names)
}

// TestATreeInNoStoreBecomesADump: a tree written straight to a dump opens as
// the tree it was, and neither way involves a store.
func TestATreeInNoStoreBecomesADump(t *testing.T) {
	ctx := context.Background()
	src := tree()
	var buf bytes.Buffer
	ref, taken, stats, err := ladingdump.WriteTree(ctx, src, mountA, policy(), &buf)
	require.NoError(t, err)
	assert.Equal(t, mountA, ref.Mount)
	assert.Equal(t, 1, stats.Snapshots)
	assert.Positive(t, stats.BlockRows)
	assert.Positive(t, taken.Stored, "what the walk stored is reported")
	assert.Zero(t, taken.Referenced+taken.Errors)

	d := open(t, buf.Bytes())
	require.Equal(t, utc([]ladingdump.Ref{ref}), utc(d.Snapshots()))
	fsys, err := d.FS(d.Snapshots()[0])
	require.NoError(t, err)
	require.NoError(t, fstest.TestFS(fsys,
		"doc/report.md", "doc/report.blobs/a.arrow", "doc/report.blobs/b.arrow", "doc/report.blobs/empty", "top.txt", "link.txt"))
	for _, name := range []string{"doc/report.md", "doc/report.blobs/a.arrow", "doc/report.blobs/b.arrow", "doc/report.blobs/empty", "top.txt"} {
		got, rerr := fs.ReadFile(fsys, name)
		require.NoError(t, rerr, name)
		assert.Equal(t, src[name].Data, got, name)
	}
}

// TestADumpHoldsEverySnapshotItWasGiven: two snapshots of one mount and one
// of another travel in one file and stay apart.
func TestADumpHoldsEverySnapshotItWasGiven(t *testing.T) {
	st := origin(t)
	first := snapshot(t, st, mountA, fstest.MapFS{"v.txt": {Data: []byte("one\n"), Mode: 0o644}})
	second := snapshot(t, st, mountA, fstest.MapFS{"v.txt": {Data: []byte("two\n"), Mode: 0o644}})
	other := snapshot(t, st, mountB, fstest.MapFS{"w.txt": {Data: []byte("other\n"), Mode: 0o644}})
	require.True(t, second.Snap.After(first.Snap))

	dump, stats := write(t, st, first, second, other)
	assert.Equal(t, 3, stats.Snapshots)

	d := open(t, dump)
	assert.Equal(t, []ladingdump.Ref{second, first, other}, utc(d.Snapshots()), "by mount, a mount's newest first")
	for ref, want := range map[ladingdump.Ref]string{first: "one\n", second: "two\n"} {
		fsys, err := d.FS(ref)
		require.NoError(t, err)
		got, err := fs.ReadFile(fsys, "v.txt")
		require.NoError(t, err)
		assert.Equal(t, want, string(got))
		_, err = fs.Stat(fsys, "w.txt")
		assert.ErrorIs(t, err, fs.ErrNotExist)
	}
	_, err := d.FS(ladingdump.Ref{Mount: mountB, Snap: first.Snap})
	assert.Error(t, err, "a snapshot the dump does not hold is not opened")
}

// TestAnExpiredDumpStillOpens: the rows record when they left the origin
// store. A file is not that store, so opening it does not apply the instant;
// loading it into a store, which is one, does unless told otherwise.
func TestAnExpiredDumpStillOpens(t *testing.T) {
	ctx := context.Background()
	dump, ref := writeTree(t, tree(), policy())
	expired := restamp(t, dump, time.Now().Add(-48*time.Hour))

	fsys, err := open(t, expired).FS(ref)
	require.NoError(t, err)
	got, err := fs.ReadFile(fsys, "top.txt")
	require.NoError(t, err)
	assert.Equal(t, "top\n", string(got))

	into := origin(t)
	stats, err := ladingdump.Load(ctx, into.Exec(), into.Layout(), bytes.NewReader(expired), ladingdump.LoadOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Snapshots)
	snaps, err := ladingadapter.SnapshotsIn(ctx, into.Exec(), into.Layout(), ref.Mount)
	require.NoError(t, err)
	assert.Empty(t, snaps, "a store does not offer rows past their expiry")
}

// TestLoadIntoAStoreKeepsWhatTheDumpRecorded: the snapshot arrives under its
// own mount and instant, and leaves when the origin's would.
func TestLoadIntoAStoreKeepsWhatTheDumpRecorded(t *testing.T) {
	ctx := context.Background()
	st := origin(t)
	ref := snapshot(t, st, mountA, tree())
	dump, written := write(t, st, ref)
	before, err := ladingadapter.SnapshotsIn(ctx, st.Exec(), st.Layout(), ref.Mount)
	require.NoError(t, err)
	require.Len(t, before, 1)

	into := origin(t)
	loaded, err := ladingdump.Load(ctx, into.Exec(), into.Layout(), bytes.NewReader(dump), ladingdump.LoadOptions{})
	require.NoError(t, err)
	assert.Equal(t, written, loaded)
	after, err := ladingadapter.SnapshotsIn(ctx, into.Exec(), into.Layout(), ref.Mount)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestWriteRefusesWhatTheStoreDoesNotOffer(t *testing.T) {
	ctx := context.Background()
	st := origin(t)
	ref := snapshot(t, st, mountA, tree())

	var buf bytes.Buffer
	_, err := ladingdump.Write(ctx, st.Exec(), st.Layout(), &buf, ladingdump.Ref{Mount: ref.Mount, Snap: ref.Snap.Add(time.Second)})
	require.Error(t, err)
	assert.Zero(t, buf.Len(), "nothing of a refused dump is written")

	_, err = ladingdump.Write(ctx, st.Exec(), st.Layout(), &buf)
	assert.Error(t, err, "a dump of no snapshot")
}

// TestOpenRefusesWhatIsNotADump covers the files a person can hand it by
// mistake: not Arrow, Arrow of something else, a dump of a later format, and
// a dump cut short.
func TestOpenRefusesWhatIsNotADump(t *testing.T) {
	dump, _ := writeTree(t, tree(), policy())

	for name, src := range map[string][]byte{
		"not arrow":      []byte("# a markdown file\n"),
		"another table":  otherArrow(t, nil),
		"a later format": otherArrow(t, map[string]string{ladingdump.MetadataFormat: "2"}),
		"cut short":      dump[:len(dump)/2],
	} {
		_, err := ladingdump.Open(bytes.NewReader(src))
		assert.Error(t, err, name)
	}
}

// utc drops the location, which a ref read back from a store carries and one
// a walk returned may not.
func utc(refs []ladingdump.Ref) []ladingdump.Ref {
	for i := range refs {
		refs[i].Snap = refs[i].Snap.UTC()
	}
	return refs
}

// restamp rewrites a dump with every row's expiry set to at.
func restamp(t *testing.T, dump []byte, at time.Time) []byte {
	t.Helper()
	alloc := memory.NewGoAllocator()
	rdr, err := ipc.NewFileReader(bytes.NewReader(dump), ipc.WithAllocator(alloc))
	require.NoError(t, err)
	defer func() { _ = rdr.Close() }()
	idx := rdr.Schema().FieldIndices(ladingschema.FieldExpiresAt)
	require.Len(t, idx, 1)
	typ := rdr.Schema().Field(idx[0]).Type.(*arrow.TimestampType)
	v, err := arrow.TimestampFromTime(at, typ.Unit)
	require.NoError(t, err)

	var out bytes.Buffer
	w, err := ipc.NewFileWriter(&out, ipc.WithSchema(rdr.Schema()), ipc.WithAllocator(alloc))
	require.NoError(t, err)
	for i := range rdr.NumRecords() {
		rec, rerr := rdr.RecordBatchAt(i)
		require.NoError(t, rerr)
		b := array.NewTimestampBuilder(alloc, typ)
		for range rec.NumRows() {
			b.Append(v)
		}
		col := b.NewArray()
		stamped, serr := rec.SetColumn(idx[0], col)
		require.NoError(t, serr)
		require.NoError(t, w.Write(stamped))
		stamped.Release()
		col.Release()
		b.Release()
		rec.Release()
	}
	require.NoError(t, w.Close())
	return out.Bytes()
}

// otherArrow is a well-formed Arrow file that is no dump this build reads.
func otherArrow(t *testing.T, metadata map[string]string) []byte {
	t.Helper()
	alloc := memory.NewGoAllocator()
	md := arrow.MetadataFrom(metadata)
	schema := arrow.NewSchema([]arrow.Field{{Name: "n", Type: arrow.PrimitiveTypes.Int64}}, &md)
	b := array.NewInt64Builder(alloc)
	defer b.Release()
	b.Append(1)
	col := b.NewArray()
	defer col.Release()
	rec := array.NewRecordBatch(schema, []arrow.Array{col}, 1)
	defer rec.Release()
	var out bytes.Buffer
	w, err := ipc.NewFileWriter(&out, ipc.WithSchema(schema), ipc.WithAllocator(alloc))
	require.NoError(t, err)
	require.NoError(t, w.Write(rec))
	require.NoError(t, w.Close())
	return out.Bytes()
}

// TestALoadDoesNotDoubleASnapshot: the tables enforce no key, so a second
// copy of a snapshot's rows would stay. A load over rows that are there is
// refused, whether they are the whole snapshot or what a failed load left, and
// replacing them leaves one copy.
func TestALoadDoesNotDoubleASnapshot(t *testing.T) {
	ctx := context.Background()
	dump, ref := writeTree(t, tree(), policy())
	st := origin(t)
	load := func(opts ladingdump.LoadOptions) error {
		_, err := ladingdump.Load(ctx, st.Exec(), st.Layout(), bytes.NewReader(dump), opts)
		return err
	}
	verify := func() ladingverify.Report {
		rep, err := ladingverify.Store(ctx, st.Exec(), st.Layout(), ladingsql.Scope{AllMounts: true, AllSnapshots: true}, ladingverify.Options{})
		require.NoError(t, err)
		return rep
	}
	snapshot(t, st, mountA, fstest.MapFS{"v.txt": {Data: []byte("one\n"), Mode: 0o644}})

	require.NoError(t, load(ladingdump.LoadOptions{}))
	before := verify()
	require.True(t, before.IsClean())
	require.ErrorIs(t, load(ladingdump.LoadOptions{}), ladingdump.ErrPresent)
	assert.Equal(t, before, verify(), "a refused load changes nothing")

	require.NoError(t, load(ladingdump.LoadOptions{Replace: true}))
	assert.Equal(t, before, verify(), "replaced by itself, the store holds what it held")

	// What is left when a load fails before the root rows.
	require.NoError(t, st.Exec().Exec(ctx, "DELETE FROM boxer.fsmeta WHERE "+ladingschema.PinPredicate(ref.Mount, ref.Snap)))
	require.NoError(t, st.Exec().Exec(ctx, "DELETE FROM boxer.fssnap WHERE "+ladingschema.PinPredicate(ref.Mount, ref.Snap)))
	require.ErrorIs(t, load(ladingdump.LoadOptions{}), ladingdump.ErrPresent)
	require.NoError(t, load(ladingdump.LoadOptions{Replace: true}))
	assert.Equal(t, before, verify())

	snaps, err := ladingadapter.SnapshotsIn(ctx, st.Exec(), st.Layout(), mountA)
	require.NoError(t, err)
	assert.Len(t, snaps, 2, "the mount's other snapshot is left alone")
}
