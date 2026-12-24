package notebook

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

const draftPaneText = "# Sizes\n\n```sql table\nSELECT name, size FROM sizes\n```\n\n```sql\nSELECT name, size FROM system.parts_sizes\n```\n\n^sizes\n"

// sizesRecord is rows rows of a name and a nullable size; the first name
// is long and the second size is NULL.
func sizesRecord(rows int) arrow.RecordBatch {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "name", Type: arrow.BinaryTypes.String},
		{Name: "size", Type: arrow.PrimitiveTypes.Uint64, Nullable: true},
	}, nil)
	b := array.NewRecordBuilder(memory.DefaultAllocator, schema)
	defer b.Release()
	for i := 0; i < rows; i++ {
		name := "part"
		if i == 0 {
			name = strings.Repeat("é", nbdraft.ShapeCellMaxBytes)
		}
		b.Field(0).(*array.StringBuilder).Append(name)
		if i == 1 {
			b.Field(1).AppendNull()
		} else {
			b.Field(1).(*array.Uint64Builder).Append(uint64(100 + i))
		}
	}
	return b.NewRecordBatch()
}

func streamOf(t testing.TB, rec arrow.RecordBatch) []byte {
	t.Helper()
	defer rec.Release()
	var buf bytes.Buffer
	w := ipc.NewWriter(&buf, ipc.WithSchema(rec.Schema()))
	require.NoError(t, w.Write(rec))
	require.NoError(t, w.Close())
	return buf.Bytes()
}

// A shape names a record's columns and holds its first rows as bounded
// text, whatever the record's size.
func TestShapeOfARecord(t *testing.T) {
	rec := sizesRecord(ShapeSampleRows + 15)
	defer rec.Release()
	sh := nbdraft.ShapeOf("sizes", rec)
	assert.Equal(t, "sizes", sh.Name)
	assert.EqualValues(t, ShapeSampleRows+15, sh.Rows)
	assert.Equal(t, []RecordColumn{{Name: "name", Type: "utf8"}, {Name: "size", Type: "uint64"}}, sh.Columns)
	require.Len(t, sh.Sample, ShapeSampleRows)
	require.Len(t, sh.Nulls, ShapeSampleRows)
	assert.True(t, strings.HasSuffix(sh.Sample[0][0], "…"), "a long cell is cut")
	assert.LessOrEqual(t, len(sh.Sample[0][0]), nbdraft.ShapeCellMaxBytes+len("…"))
	assert.Equal(t, "100", sh.Sample[0][1])
	assert.Equal(t, "", sh.Sample[1][1])
	assert.Equal(t, []int32{1}, sh.Nulls[1])
	assert.Empty(t, sh.Nulls[0])

	// A record with no NULL lists none.
	one := rec.NewSlice(2, 3)
	defer one.Release()
	assert.Nil(t, nbdraft.ShapeOf("one", one).Nulls)
}

// until polls the pane as its host's frames would until done says so.
func until(t *testing.T, pane *EmbeddedPane, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !done() {
		pane.Poll()
		require.True(t, time.Now().Before(deadline), "the pane did not get there in time")
		time.Sleep(2 * time.Millisecond)
	}
}

// A draft pane starts with no notebook, takes each state of a text, runs
// it live, draws a text with the same records over the run's results, and
// lets them go when a record changes.
func TestADraftPaneFollowsItsText(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sent := 0
	run := func(_ context.Context, statement string) ([]byte, error) {
		sent++
		if !strings.Contains(statement, "system.parts_sizes") {
			return nil, errors.New("unexpected statement: " + statement)
		}
		return streamOf(t, sizesRecord(3)), nil
	}
	pane, err := NewEmbeddedDraft(EmbedConfig{Host: "t.host", Key: "draft", Run: run})
	require.NoError(t, err)
	mc := apptest.MountContext(t, "t.host")
	require.NoError(t, pane.Mount(mc))
	t.Cleanup(func() { _ = pane.Unmount(mc) })

	assert.False(t, pane.Classified(), "no text, nothing to classify")
	assert.Error(t, pane.Run(), "no notebook to run")

	require.NoError(t, pane.SetText([]byte(draftPaneText), nil))
	assert.Equal(t, "stored", pane.State().Reading)
	assert.Nil(t, pane.Records())
	// The records are checked off the frame; a run before that is refused.
	if !pane.Classified() {
		assert.Error(t, pane.Run())
	}
	until(t, pane, pane.Classified)
	require.NoError(t, pane.Run())
	until(t, pane, func() bool { started, ended := pane.Runs(); return started > 0 && ended == started })
	st := pane.State()
	require.Equal(t, "live", st.Reading, st.LastErr)
	assert.Equal(t, 1, sent)
	shapes := pane.Records()
	require.Len(t, shapes, 1)
	assert.Equal(t, "sizes", shapes[0].Name)
	assert.EqualValues(t, 3, shapes[0].Rows)
	assert.Len(t, shapes[0].Sample, 3)

	// The same text again changes nothing.
	require.NoError(t, pane.SetText([]byte(draftPaneText), nil))
	assert.Equal(t, "live", pane.State().Reading)
	assert.Len(t, pane.Records(), 1)

	// Another text with the same records: it is drawn over the results
	// of the run, the server is not asked, and what a command on the
	// reading is held to does not move, before the drawing or after.
	ranAt, on := st.RunAt, pane.OnScreen()
	require.NoError(t, pane.SetText([]byte(draftPaneText+"\nA closing line.\n"), nil))
	assert.Equal(t, on, pane.OnScreen())
	assert.False(t, pane.Classified(), "a new text is classified anew")
	until(t, pane, func() bool { return pane.State().Reading == "live" })
	assert.Equal(t, 1, sent)
	assert.True(t, ranAt.Equal(pane.State().RunAt), "the results say when they were computed")
	assert.Equal(t, on, pane.OnScreen())
	assert.Equal(t, uint64(1), pane.LiveRun())
	assert.Len(t, pane.Records(), 1)
	require.NotNil(t, pane.LiveResults())
	assert.Contains(t, string(pane.LiveResults().Text), "A closing line.", "the results are sealed under the new text")

	// A record changed: the results were not computed for it.
	require.NoError(t, pane.SetText([]byte(strings.Replace(draftPaneText, "FROM system.parts_sizes", "FROM system.parts_sizes WHERE size > 0", 1)), nil))
	for range 20 {
		pane.Poll()
		time.Sleep(time.Millisecond)
	}
	assert.Equal(t, "stored", pane.State().Reading)
	assert.Nil(t, pane.Records())
	assert.Zero(t, pane.LiveRun())
	assert.NotEqual(t, on, pane.OnScreen())

	// The statements that were run, written back, have their results; a
	// reading let go on request does not.
	require.NoError(t, pane.SetText([]byte(draftPaneText), nil))
	until(t, pane, func() bool { return pane.State().Reading == "live" })
	require.NoError(t, pane.ShowStored())
	for range 20 {
		pane.Poll()
		time.Sleep(time.Millisecond)
	}
	assert.Equal(t, "stored", pane.State().Reading)
	assert.Equal(t, 1, sent)

	// A statement that writes is shown and not run: a draft passes
	// through such states, where NewEmbedded refuses the text.
	writes := "# T\n\n```sql\nINSERT INTO t SELECT 1\n```\n\n^r\n"
	_, nErr := NewEmbedded([]byte(writes), EmbedConfig{Host: "t.host", Key: "x"})
	require.Error(t, nErr)
	require.NoError(t, pane.SetText([]byte(writes), nil))
	until(t, pane, pane.Classified)
	assert.NotEmpty(t, pane.State().Refusal)
	assert.Error(t, pane.Run())
	assert.Equal(t, 1, sent, "nothing more reached the server")

	// A text that is not a notebook leaves the pane with none.
	require.Error(t, pane.SetText([]byte("---\n: [\n---\n# x\n"), nil))
	assert.Error(t, pane.Run())
	_, rErr := mdnotebook.Read([]byte("---\n: [\n---\n# x\n"))
	assert.Error(t, rErr)
}
