package ladingdump_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io/fs"
	"sort"
	"testing"
	"testing/fstest"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdata"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdump"
	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dumped is a dump read with the stores' own decodes and no store: the entry
// rows by path, the content of each file its blocks make, and the tables of
// the file's records in order.
type dumped struct {
	entries map[string]*ladingmeta.MetaEntity
	content map[string][]byte
	tables  []string
	// last is the rows of the file's last record.
	last []*ladingmeta.MetaEntity
}

func readDumped(t *testing.T, dump []byte) (out dumped) {
	t.Helper()
	rdr, err := ipc.NewFileReader(bytes.NewReader(dump))
	require.NoError(t, err)
	defer func() { _ = rdr.Close() }()
	out.entries = map[string]*ladingmeta.MetaEntity{}
	blocks := map[string]map[uint32][]byte{}
	for i := range rdr.NumRecords() {
		rec, rerr := rdr.RecordBatchAt(i)
		require.NoError(t, rerr)
		table := rec.Column(0).(*array.String).Value(0)
		out.tables = append(out.tables, table)
		rows := array.NewRecordBatch(arrow.NewSchema(rec.Schema().Fields()[1:], nil), rec.Columns()[1:], rec.NumRows())
		switch table {
		case ladingschema.TableNameMeta:
			ents, derr := ladingmeta.DecodeMetaRecord(rows)
			require.NoError(t, derr)
			for _, e := range ents {
				require.True(t, e.LadingEntry.Has, "every row of the entry table is an entry")
				_, twice := out.entries[string(e.NaturalKey)]
				require.False(t, twice, "a path has one row: %s", e.NaturalKey)
				out.entries[string(e.NaturalKey)] = e
			}
			out.last = ents
		case ladingschema.TableNameData:
			ents, derr := ladingdata.DecodeDataRecord(rows)
			require.NoError(t, derr)
			for _, e := range ents {
				require.True(t, e.LadingBlock.Has)
				at := len(e.NaturalKey) - 5
				require.GreaterOrEqual(t, at, 0)
				require.Zero(t, e.NaturalKey[at])
				name, seq := string(e.NaturalKey[:at]), binary.BigEndian.Uint32(e.NaturalKey[at+1:])
				if blocks[name] == nil {
					blocks[name] = map[uint32][]byte{}
				}
				blocks[name][seq] = bytes.Clone(e.LadingBlock.Val.Data)
			}
			out.last = nil
		default:
			require.Failf(t, "a table a dump does not hold", "%s", table)
		}
	}
	out.content = map[string][]byte{}
	for name, bySeq := range blocks {
		seqs := make([]uint32, 0, len(bySeq))
		for seq := range bySeq {
			seqs = append(seqs, seq)
		}
		sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
		for i, seq := range seqs {
			require.Equal(t, uint32(i), seq, "the blocks of %s are numbered from 0 with no gap", name)
			out.content[name] = append(out.content[name], bySeq[seq]...)
		}
	}
	return
}

// TestATreeIsWrittenWithNoStore: what WriteTree wrote is the tree, read here
// with the stores' decodes alone, so the test runs where no ClickHouse is
// installed. The walk that wrote it asked its stores nothing: the executor
// under them refuses a query and a statement.
func TestATreeIsWrittenWithNoStore(t *testing.T) {
	src := tree()
	var buf bytes.Buffer
	ref, taken, stats, err := ladingdump.WriteTree(context.Background(), src, mountA, policy(), &buf)
	require.NoError(t, err)
	assert.Equal(t, mountA, ref.Mount)
	assert.Equal(t, ladingdump.Stats{Snapshots: 1, EntryRows: int64(taken.Entries), BlockRows: int64(taken.Blocks)}, stats)

	got := readDumped(t, buf.Bytes())
	want := []string{".", "doc", "doc/report.blobs", "doc/report.blobs/a.arrow", "doc/report.blobs/b.arrow",
		"doc/report.blobs/empty", "doc/report.md", "link.txt", "top.txt"}
	paths := make([]string, 0, len(got.entries))
	for p, e := range got.entries {
		paths = append(paths, p)
		assert.Equal(t, mountA.Value(), e.ID, p)
		assert.True(t, e.Ts.Equal(ref.Snap), p)
		assert.True(t, e.ExpiresAt.Equal(taken.ExpiresAt), p)
	}
	sort.Strings(paths)
	assert.Equal(t, want, paths)

	for _, name := range []string{"doc/report.md", "doc/report.blobs/a.arrow", "doc/report.blobs/b.arrow", "top.txt"} {
		e := got.entries[name].LadingEntry.Val
		assert.Equal(t, src[name].Data, got.content[name], name)
		assert.Equal(t, uint64(len(src[name].Data)), e.Size, name)
		assert.Equal(t, uint32(src[name].Mode), e.Mode, name)
		assert.True(t, e.Mtime.Equal(src[name].ModTime), name)
	}
	assert.Greater(t, got.entries["doc/report.md"].LadingEntry.Val.Blocks, uint32(1), "the text spans blocks")
	assert.NotContains(t, got.content, "doc/report.blobs/empty", "an empty file has no block")
	assert.Equal(t, "top.txt", got.entries["link.txt"].LadingEntry.Val.LinkTarget)

	// The commit rule (ADR-0198 §SD6): the root row is the file's last row,
	// alone in its record, and carries the snapshot's totals.
	require.Len(t, got.last, 1)
	root := got.last[0]
	assert.Equal(t, ladingschema.RootKey, string(root.NaturalKey))
	require.True(t, root.LadingSnapshot.Has)
	assert.Equal(t, taken.Entries, root.LadingSnapshot.Val.Entries)
	assert.Equal(t, taken.Bytes, root.LadingSnapshot.Val.Bytes)
	for p, e := range got.entries {
		assert.Equal(t, p == ladingschema.RootKey, e.LadingSnapshot.Has, p)
	}
	assert.Equal(t, ladingschema.TableNameData, got.tables[0], "blocks come before the entries that count them")

	_, _, _, err = ladingdump.WriteTree(context.Background(), nil, mountA, policy(), &buf)
	require.Error(t, err, "no tree")
}

// cancelOn is a tree that cancels a context when one of its files is
// opened: a walk that ends part way.
type cancelOn struct {
	fstest.MapFS
	name   string
	cancel context.CancelFunc
}

func (inst cancelOn) Open(name string) (fs.File, error) {
	if name == inst.name {
		inst.cancel()
	}
	return inst.MapFS.Open(name)
}

// TestAWalkThatFailsLeavesNoDump: the rows are written as the walk flushes
// them, so a walk that ends part way has written some. No root row commits
// them, and the file is refused as a dump of no snapshot — before any store
// is involved, so here too without ClickHouse.
func TestAWalkThatFailsLeavesNoDump(t *testing.T) {
	// More entries than one flush holds, so rows are written before the end.
	const files = 5000
	src := fstest.MapFS{}
	for i := range files {
		src[fmt.Sprintf("f%05d.txt", i)] = &fstest.MapFile{Data: []byte("x\n"), Mode: 0o644, ModTime: time.Unix(1_700_000_000, 0)}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var buf bytes.Buffer
	_, _, _, err := ladingdump.WriteTree(ctx, cancelOn{MapFS: src, name: "f04900.txt", cancel: cancel}, mountA, policy(), &buf)
	require.ErrorIs(t, err, context.Canceled)
	require.Positive(t, buf.Len(), "the walk had flushed rows before it ended")

	got := readDumped(t, buf.Bytes())
	assert.NotEmpty(t, got.entries)
	assert.NotContains(t, got.entries, ladingschema.RootKey, "no root row was written")

	_, err = ladingdump.Open(context.Background(), bytes.NewReader(buf.Bytes()))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "holds no snapshot")
}
