package ladingdump_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "rewrite the fixture under testdata/ from a store on clickhouse local")

// fixturePath is a dump a store wrote ([ladingdump.Write]), committed so the
// columns as ClickHouse types them are read where there is no ClickHouse. It
// is gzipped: a dump of few rows is mostly its 185 columns' descriptions.
const fixturePath = "testdata/store-written.lading.arrow.gz"

// wild is a tree with what a view has to get right and [tree] leaves out: a
// file the policy leaves referenced, an empty directory, a link to a
// directory, a relative link one level down and a link to nothing.
func wild() fstest.MapFS {
	src := tree()
	src["big.bin"] = &fstest.MapFile{Data: bytes.Repeat([]byte("B"), 4096), Mode: 0o644, ModTime: time.Unix(1_700_000_010, 0)}
	src["empty"] = &fstest.MapFile{Mode: fs.ModeDir | 0o755, ModTime: time.Unix(1_700_000_011, 0)}
	src["linkdir"] = &fstest.MapFile{Data: []byte("doc/report.blobs"), Mode: fs.ModeSymlink | 0o777, ModTime: time.Unix(1_700_000_012, 0)}
	src["doc/up.md"] = &fstest.MapFile{Data: []byte("report.md"), Mode: fs.ModeSymlink | 0o777, ModTime: time.Unix(1_700_000_013, 0)}
	src["broken.link"] = &fstest.MapFile{Data: []byte("nowhere"), Mode: fs.ModeSymlink | 0o777, ModTime: time.Unix(1_700_000_014, 0)}
	return src
}

func wildPolicy() ladingingest.Policy {
	p := policy()
	p.InlineMax = 1024 // big.bin lands above it
	p.Profile.PerBlockHash = true
	return p
}

// throughAStore is the other reader of a dump: its rows loaded into a
// scratch store on clickhouse local and the snapshot read back whole, which
// is how Open read a dump before it decoded one itself. It is what the Go
// reader is judged against.
func throughAStore(t *testing.T, dump []byte, ref ladingdump.Ref) *ladingadapter.FS {
	t.Helper()
	ctx := context.Background()
	st, err := ladinglocal.OpenScratch(ctx, ladingschema.ProfileFleet)
	if errors.Is(err, ladinglocal.ErrUnavailable) {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	_, err = ladingdump.Load(ctx, st.Exec(), st.Layout(), bytes.NewReader(dump), ladingdump.LoadOptions{})
	require.NoError(t, err)
	fsys, err := ladingadapter.Open(st.Stores(), ref.Mount, ref.Snap)
	require.NoError(t, err)
	require.NoError(t, fsys.Preload(0))
	return fsys
}

// seen is everything a view says of its tree, by path: what Lstat answers,
// a directory's listing, a link's target, and a file's content or why it has
// none.
type seen struct {
	Name    string
	Size    int64
	Mode    fs.FileMode
	ModTime time.Time
	Listing []string
	Target  string
	Content []byte
	Refusal string
}

func see(t *testing.T, fsys *ladingadapter.FS) map[string]seen {
	t.Helper()
	out := map[string]seen{}
	require.NoError(t, fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		require.NoError(t, err, p)
		info, err := fsys.Lstat(p)
		require.NoError(t, err, p)
		s := seen{Name: info.Name(), Size: info.Size(), Mode: info.Mode(), ModTime: info.ModTime().UTC()}
		switch {
		case info.IsDir():
			kids, rerr := fsys.ReadDir(p)
			require.NoError(t, rerr, p)
			for _, k := range kids {
				s.Listing = append(s.Listing, k.Name()+" "+k.Type().String())
			}
		case info.Mode()&fs.ModeSymlink != 0:
			s.Target, err = fsys.ReadLink(p)
			require.NoError(t, err, p)
			if _, serr := fsys.Stat(p); serr != nil {
				s.Refusal = refusal(serr)
			}
		default:
			s.Content, err = fsys.ReadFile(p)
			if err != nil {
				s.Refusal = refusal(err)
			}
		}
		out[p] = s
		return nil
	}))
	return out
}

// refusal names the error a read was refused with by the sentinel it wraps.
func refusal(err error) string {
	for name, target := range map[string]error{
		"referenced": ladingadapter.ErrReferenced,
		"no content": ladingadapter.ErrNoContent,
		"not exist":  fs.ErrNotExist,
	} {
		if errors.Is(err, target) {
			return name
		}
	}
	return err.Error()
}

// TestOpenAgreesWithAStore is what holds the two readers of a dump together:
// the same file, decoded in Go and loaded into ClickHouse, reads as the same
// tree, node for node. Both writers' files are put to both readers, since
// they type the columns differently.
func TestOpenAgreesWithAStore(t *testing.T) {
	src := wild()
	walked, walkedRef := writeTree(t, src, wildPolicy())

	st := origin(t)
	res, err := ladingingest.Snapshot(context.Background(), src, mountA, wildPolicy(), st.Stores())
	require.NoError(t, err)
	selectedRef := ladingdump.Ref{Mount: mountA, Snap: res.Snap}
	selected, _ := write(t, st, selectedRef)

	for name, c := range map[string]struct {
		dump []byte
		ref  ladingdump.Ref
	}{
		"a tree written with no store": {walked, walkedRef},
		"a store's snapshot":           {selected, selectedRef},
	} {
		t.Run(name, func(t *testing.T) {
			d := open(t, c.dump)
			require.Equal(t, utc([]ladingdump.Ref{c.ref}), utc(d.Snapshots()))
			got, err := d.FS(c.ref)
			require.NoError(t, err)
			want := throughAStore(t, c.dump, c.ref)

			wantSeen, gotSeen := see(t, want), see(t, got)
			require.Len(t, gotSeen, len(src)+3, "every node, the root and the two folders the files imply")
			assert.Equal(t, wantSeen, gotSeen)
			assert.Equal(t, "referenced", gotSeen["big.bin"].Refusal)
			assert.Equal(t, "not exist", gotSeen["broken.link"].Refusal)
			assert.Equal(t, src["doc/report.md"].Data, gotSeen["doc/report.md"].Content)

			// Through a link to a directory, and a ranged read across blocks.
			f, err := got.Open("linkdir/a.arrow")
			require.NoError(t, err)
			part := make([]byte, 100)
			_, err = f.(io.ReaderAt).ReadAt(part, 150)
			require.NoError(t, err)
			assert.Equal(t, src["doc/report.blobs/a.arrow"].Data[150:250], part)
			require.NoError(t, f.Close())
		})
	}
}

// fixtureTrees are the snapshots the committed fixture holds, in the order
// a dump lists them: a mount's newer, its older, and another mount's.
func fixtureTrees() []fstest.MapFS {
	older := tree()
	newer := tree()
	newer["top.txt"] = &fstest.MapFile{Data: []byte("top, again\n"), Mode: 0o644, ModTime: time.Unix(1_700_000_105, 0)}
	delete(newer, "link.txt")
	other := fstest.MapFS{"w.txt": {Data: []byte("other\n"), Mode: 0o644, ModTime: time.Unix(1_700_000_201, 0)}}
	return []fstest.MapFS{newer, older, other}
}

// TestAStoreWrittenDumpIsReadWithNoStore reads a committed file that a store
// on ClickHouse wrote. It runs where there is no ClickHouse, which is where
// Open has to read such a file; `-update` rewrites the file where there is
// one.
func TestAStoreWrittenDumpIsReadWithNoStore(t *testing.T) {
	trees := fixtureTrees()
	if *update {
		st := origin(t)
		older := snapshot(t, st, mountA, trees[1])
		newer := snapshot(t, st, mountA, trees[0])
		other := snapshot(t, st, mountB, trees[2])
		dump, _ := write(t, st, older, newer, other)
		var packed bytes.Buffer
		zw, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
		require.NoError(t, err)
		_, err = zw.Write(dump)
		require.NoError(t, err)
		require.NoError(t, zw.Close())
		require.NoError(t, os.MkdirAll(filepath.Dir(fixturePath), 0o755))
		require.NoError(t, os.WriteFile(fixturePath, packed.Bytes(), 0o644))
	}
	packed, err := os.ReadFile(fixturePath)
	require.NoError(t, err, "run with -update, where clickhouse is, to write the fixture")
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	require.NoError(t, err)
	dump, err := io.ReadAll(zr)
	require.NoError(t, err)

	d := open(t, dump)
	refs := d.Snapshots()
	require.Len(t, refs, 3)
	assert.Equal(t, []any{mountA, mountA, mountB}, []any{refs[0].Mount, refs[1].Mount, refs[2].Mount})
	assert.True(t, refs[0].Snap.After(refs[1].Snap), "a mount's newest first")

	for i, src := range trees {
		fsys, err := d.FS(refs[i])
		require.NoError(t, err)
		var names []string
		for name, f := range src {
			names = append(names, name)
			info, err := fsys.Lstat(name)
			require.NoError(t, err, name)
			assert.Equal(t, f.Mode, info.Mode(), name)
			assert.True(t, f.ModTime.Equal(info.ModTime()), name)
			if f.Mode&fs.ModeSymlink != 0 {
				target, err := fsys.ReadLink(name)
				require.NoError(t, err, name)
				assert.Equal(t, string(f.Data), target, name)
				continue
			}
			got, err := fsys.ReadFile(name)
			require.NoError(t, err, name)
			assert.Equal(t, f.Data, got, name)
		}
		require.NoError(t, fstest.TestFS(fsys, names...))
	}
	_, err = fs.Stat(mustFS(t, d, refs[0]), "link.txt")
	assert.ErrorIs(t, err, fs.ErrNotExist, "the newer snapshot does not hold what only the older does")
	_, err = fs.Stat(mustFS(t, d, refs[0]), "w.txt")
	assert.ErrorIs(t, err, fs.ErrNotExist, "a mount's snapshot does not hold another mount's file")
}

func mustFS(t *testing.T, d *ladingdump.Dump, ref ladingdump.Ref) *ladingadapter.FS {
	t.Helper()
	fsys, err := d.FS(ref)
	require.NoError(t, err)
	return fsys
}

// TestAnOpenedDumpIsReadFromSeveralGoroutines is for the race detector: a
// view of a dump has no store and is not changed by reading it, so readers
// need no lock between them.
func TestAnOpenedDumpIsReadFromSeveralGoroutines(t *testing.T) {
	src := wild()
	dump, ref := writeTree(t, src, wildPolicy())
	d := open(t, dump)
	shared := mustFS(t, d, ref)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			own, err := d.FS(ref)
			if !assert.NoError(t, err) {
				return
			}
			for _, fsys := range []*ladingadapter.FS{shared, own} {
				got, err := fsys.ReadFile("doc/report.md")
				assert.NoError(t, err)
				assert.Equal(t, src["doc/report.md"].Data, got)
				_, err = fsys.Stat("doc/missing.md")
				assert.ErrorIs(t, err, fs.ErrNotExist)
				kids, err := fsys.ReadDir("linkdir")
				assert.NoError(t, err)
				assert.Len(t, kids, 3)
				names, err := fsys.Glob("doc/*/*.arrow")
				assert.NoError(t, err)
				assert.Len(t, names, 2)
				sub, err := fsys.Sub("doc")
				if !assert.NoError(t, err) {
					return
				}
				f, err := sub.Open("report.blobs/a.arrow")
				if !assert.NoError(t, err) {
					return
				}
				part := make([]byte, 100)
				_, err = f.(io.ReaderAt).ReadAt(part, 150)
				assert.NoError(t, err)
				assert.Equal(t, src["doc/report.blobs/a.arrow"].Data[150:250], part)
				assert.NoError(t, f.Close())
				_, _, err = fsys.MatchPaths(".", "arrow$", false, 0)
				assert.ErrorIs(t, err, errors.ErrUnsupported)
			}
		})
	}
	wg.Wait()
}

// TestOpenRefusesColumnsItCannotRead: a dump whose columns are not of the
// types either writer gives them is refused with an error, by the decode.
func TestOpenRefusesColumnsItCannotRead(t *testing.T) {
	dump, _ := writeTree(t, tree(), policy())
	for _, col := range []string{ladingschema.FieldID, ladingschema.FieldTs, ladingschema.FieldNaturalKey} {
		_, err := ladingdump.Open(bytes.NewReader(retyped(t, dump, col)))
		assert.Error(t, err, col)
	}
}

// retyped rewrites a dump with one column made a column of 32-bit integers.
func retyped(t *testing.T, dump []byte, col string) []byte {
	t.Helper()
	alloc := memory.NewGoAllocator()
	rdr, err := ipc.NewFileReader(bytes.NewReader(dump), ipc.WithAllocator(alloc))
	require.NoError(t, err)
	defer func() { _ = rdr.Close() }()
	idx := rdr.Schema().FieldIndices(col)
	require.Len(t, idx, 1, col)
	fields := append([]arrow.Field(nil), rdr.Schema().Fields()...)
	fields[idx[0]] = arrow.Field{Name: col, Type: arrow.PrimitiveTypes.Int32}
	md := rdr.Schema().Metadata()
	schema := arrow.NewSchema(fields, &md)

	var out bytes.Buffer
	w, err := ipc.NewFileWriter(&out, ipc.WithSchema(schema), ipc.WithAllocator(alloc))
	require.NoError(t, err)
	for i := range rdr.NumRecords() {
		rec, rerr := rdr.RecordBatchAt(i)
		require.NoError(t, rerr)
		b := array.NewInt32Builder(alloc)
		for range rec.NumRows() {
			b.Append(1)
		}
		cols := append([]arrow.Array(nil), rec.Columns()...)
		cols[idx[0]] = b.NewArray()
		require.NoError(t, w.Write(array.NewRecordBatch(schema, cols, rec.NumRows())))
	}
	require.NoError(t, w.Close())
	return out.Bytes()
}
