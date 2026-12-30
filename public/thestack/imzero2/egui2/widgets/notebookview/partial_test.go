package notebookview_test

import (
	"bytes"
	"image"
	"image/png"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

const partialText = "# People\n\nThe first is [x](val:one.name), of [9](val:other.n).\n\n" +
	"```sql table\nSELECT name FROM one\n```\n\n```sql table\nSELECT n FROM other\n```\n\n```sql table\nSELECT nosuch FROM one\n```\n\n" +
	"```sql\nSELECT 'ada' AS name\n```\n\n^one\n\n```sql\nSELECT 9 AS n\n```\n\n^other\n"

// Results that are not all there yet: what waits for one says so and is no
// fault, and a cell whose statement is wrong stays one.
func TestPartialResultsSayWhatWasNotRun(t *testing.T) {
	t.Cleanup(egui2test.Install())
	one := people(t, "ada")
	defer one.Release()
	nb, err := mdnotebook.Read([]byte(partialText))
	require.NoError(t, err)

	p := notebookview.PrepareFrom(nb, notebookview.Source{Records: map[string]arrow.RecordBatch{"one": one}, Partial: true})
	ck := p.Check()
	assert.Empty(t, ck.Problems)
	require.Len(t, ck.Refused, 1)
	assert.Contains(t, ck.Refused[0], "nosuch")

	drawn := 0
	var v *notebookview.View
	v = notebookview.New(c.NewWidgetIdStack(), "t", notebookview.Options{Cell: func(i int, draw func()) {
		if v.Notebook().Cells[i].Kind == mdnotebook.CellKindProse {
			draw()
			return
		}
		drawn++
		v.Statement(i)
		v.Result(i)
	}})
	v.Set(p)
	defer v.Close()
	frame(v)
	assert.Equal(t, 5, drawn)

	text, waits := v.Refusal(1)
	assert.Empty(t, text)
	assert.False(t, waits)
	text, waits = v.Refusal(2)
	assert.Contains(t, text, "`other`")
	assert.True(t, waits)
	_, waits = v.Refusal(3)
	assert.False(t, waits)
	text, waits = v.Refusal(5)
	assert.Equal(t, "Not run yet.", text)
	assert.True(t, waits)
}

// countingFS counts what is read from it.
type countingFS struct {
	fs.FS
	opened int
}

func (inst *countingFS) Open(name string) (fs.File, error) {
	inst.opened++
	return inst.FS.Open(name)
}

// An edit of one cell prepares that cell: the files that were decoded are not
// read again, and an answer over the same records is the one there was.
func TestPreparingAgainKeepsWhatIsTheSame(t *testing.T) {
	one := people(t, "ada")
	defer one.Release()
	var picture bytes.Buffer
	require.NoError(t, png.Encode(&picture, image.NewNRGBA(image.Rect(0, 0, 4, 3))))
	files := &countingFS{FS: fstest.MapFS{"dot.png": {Data: picture.Bytes()}}}
	records := map[string]arrow.RecordBatch{"one": one}
	text := "# People\n\n![dot](dot.png)\n\n```sql kv\nSELECT name FROM one\n```\n\nTail\n"
	read := func(text string) *mdnotebook.Notebook {
		nb, err := mdnotebook.Read([]byte(text))
		require.NoError(t, err)
		return nb
	}
	first := notebookview.PrepareFrom(read(text), notebookview.Source{Files: files, Records: records, Partial: true})
	require.Empty(t, first.Check().Problems)
	require.Equal(t, 1, files.opened)
	second := notebookview.PrepareFrom(read(text+"\nMore.\n"), notebookview.Source{Files: files, Records: records, Partial: true, Keep: first})
	assert.Equal(t, 1, files.opened, "the image was decoded once")
	assert.Empty(t, second.Check().Problems)
	first.Release()
	assert.Empty(t, second.Check().Refused, "and the answer outlives the notebook it was made for")
	second.Release()
	require.EqualValues(t, 1, one.NumRows())
}

func BenchmarkPrepareAgain(b *testing.B) {
	one := people(b, "ada", "bo")
	defer one.Release()
	records := map[string]arrow.RecordBatch{"one": one}
	text := "# People\n"
	for range 50 {
		text += "\nThe first is [x](val:one.name).\n\n```sql table\nSELECT name, lag FROM one\n```\n"
	}
	nb, err := mdnotebook.Read([]byte(text))
	require.NoError(b, err)
	first := notebookview.PrepareFrom(nb, notebookview.Source{Records: records, Partial: true})
	defer first.Release()
	b.Run("fresh", func(b *testing.B) {
		for range b.N {
			notebookview.PrepareFrom(nb, notebookview.Source{Records: records, Partial: true}).Release()
		}
	})
	b.Run("keep", func(b *testing.B) {
		for range b.N {
			notebookview.PrepareFrom(nb, notebookview.Source{Records: records, Partial: true, Keep: first}).Release()
		}
	})
}

func TestPartialKeepsUndefinedRecordProblemsAndRefusals(t *testing.T) {
	one := people(t, "ada")
	defer one.Release()
	// val:typo.name names a record that is NOT defined in the notebook;
	// SELECT * FROM other; DROP TABLE x is a disallowed statement (mdnotebook.Refusal)
	// that also references an unrun record.
	src := "# Title\n\nTypo: [x](val:typo.name).\n\n" +
		"```sql table\nDROP TABLE other\n```\n\n" +
		"```sql\nSELECT 1 AS n\n```\n\n^other\n"
	nb, err := mdnotebook.Read([]byte(src))
	require.NoError(t, err)

	p := notebookview.PrepareFrom(nb, notebookview.Source{
		Records: map[string]arrow.RecordBatch{"one": one},
		Partial: true,
	})
	defer p.Release()
	ck := p.Check()
	require.NotEmpty(t, ck.Problems, "undefined record figure typo must stay reported under Partial")
	assert.Contains(t, ck.Problems[0], "typo")
	require.Len(t, ck.Refused, 1, "syntax/disallowed Refusal must not be masked as waiting")

	v := notebookview.New(c.NewWidgetIdStack(), "bounds", notebookview.Options{})
	defer v.Close()
	// Out-of-bounds calls before Set and after Set must not panic.
	v.Statement(-1)
	v.Result(0)
	text, waits := v.Refusal(0)
	assert.Empty(t, text)
	assert.False(t, waits)
	assert.Nil(t, v.Reads(0))

	v.Set(p)
	v.Statement(-1)
	v.Statement(99)
	v.Result(-1)
	v.Result(99)
	text, waits = v.Refusal(99)
	assert.Empty(t, text)
	assert.False(t, waits)
	assert.Nil(t, v.Reads(99))
}
