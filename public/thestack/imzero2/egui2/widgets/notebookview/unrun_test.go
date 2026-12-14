package notebookview_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

const unrunText = "# Orders\n\nThe most was [41](val:stats.most).\n\n```sql chart\nSELECT day AS x, orders FROM by_day\n```\n\n" +
	"```sql\nSELECT 1 AS day, 2 AS orders\n```\n\n^by-day\n\n```sql\nSELECT max(orders) AS most FROM by_day\n```\n\n^stats\n"

// A text whose records were not computed stores nothing by design: what a
// stored notebook would be told is missing is not a problem of it, its
// cells are not refused, and it is not sealed.
func TestATextThatWasNotRunHasNoProblemsOfStorage(t *testing.T) {
	t.Cleanup(egui2test.Install())
	nb, err := mdnotebook.Read([]byte(unrunText))
	require.NoError(t, err)

	stored := notebookview.Prepare(nb, nil)
	sck := stored.Check()
	stored.Release()
	require.NotEmpty(t, sck.Problems, "as a stored notebook the same text is missing its results")
	require.NotEmpty(t, sck.Refused)

	p := notebookview.PrepareFrom(nb, notebookview.Source{Unrun: true})
	ck := p.Check()
	assert.True(t, ck.Unrun)
	assert.Empty(t, ck.Problems)
	assert.Empty(t, ck.Refused)
	assert.False(t, ck.Sealed())

	v := notebookview.New(c.NewWidgetIdStack(), "t", notebookview.Options{})
	v.Set(p)
	assert.Empty(t, v.Problems())
	for _, mode := range notebookview.AllStatements {
		v.Opts.Statements = mode
		frame(v)
		frame(v)
	}
	v.Close()
}

// What is wrong with the text itself is still said.
func TestATextThatWasNotRunKeepsTheProblemsOfItsText(t *testing.T) {
	nb, err := mdnotebook.Read([]byte("# T\n\n```sql\nSELECT 1\n```\n\n^r\n\n```sql\nSELECT 2\n```\n\n^r\n"))
	require.NoError(t, err)
	p := notebookview.PrepareFrom(nb, notebookview.Source{Unrun: true})
	defer p.Release()
	assert.NotEmpty(t, p.Check().Problems, "a record name used twice")
}
