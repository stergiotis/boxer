package notebookview_test

import (
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// Preparing tells its Report how many cells it has answered of those it
// answers, in order, and ends at the last of them.
func TestPreparingReportsTheCellsAnswered(t *testing.T) {
	text, err := fs.ReadFile(samples.FS(), "report.md")
	require.NoError(t, err)
	nb, err := mdnotebook.Read(text)
	require.NoError(t, err)
	type step struct{ done, total uint64 }
	var steps []step
	var notes []string
	p := notebookview.PrepareFrom(nb, notebookview.Source{Files: samples.FS(), Report: func(done uint64, total uint64, note string) {
		steps = append(steps, step{done, total})
		notes = append(notes, note)
	}})
	require.NotNil(t, p)
	require.NotEmpty(t, steps)
	assert.Equal(t, step{0, 0}, steps[0], "the first phase has no known length")
	var cells []step
	for _, s := range steps {
		if s.total > 0 {
			cells = append(cells, s)
		}
	}
	require.NotEmpty(t, cells, "the report sample has cells to answer")
	total := cells[0].total
	for i, s := range cells {
		assert.Equal(t, total, s.total)
		assert.Equal(t, uint64(i), s.done, "the cells are counted in order")
	}
	assert.Equal(t, total-1, cells[len(cells)-1].done)
	assert.Contains(t, notes, "answering the cells")
}
