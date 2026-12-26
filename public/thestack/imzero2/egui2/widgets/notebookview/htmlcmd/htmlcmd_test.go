package htmlcmd

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

func TestExportJobFailClosesView(t *testing.T) {
	t.Cleanup(egui2test.Install())
	nb, err := mdnotebook.Read([]byte("# Hello\n"))
	require.NoError(t, err)
	v := notebookview.New(c.NewWidgetIdStack(), "test", notebookview.Options{})
	v.Set(notebookview.Prepare(nb, nil))

	stopped := false
	job := &exportJob{
		view: v,
		stop: func() { stopped = true },
	}
	want := errors.New("boom")
	require.NoError(t, job.fail(want))
	assert.True(t, stopped)
	assert.Equal(t, want, job.err)
	assert.Nil(t, job.view)
	assert.Nil(t, v.Notebook(), "view should be closed on fail")
}

func TestExportJobWriteReportsStageHoles(t *testing.T) {
	t.Cleanup(egui2test.Install())
	nb, err := mdnotebook.Read([]byte("# Hello\n"))
	require.NoError(t, err)
	v := notebookview.New(c.NewWidgetIdStack(), "test", notebookview.Options{})
	v.Set(notebookview.Prepare(nb, nil))

	stopped := false
	job := &exportJob{
		nb:     nb,
		name:   "hello.md",
		view:   v,
		export: v.NewExport(notebookview.ExportOptions{}),
		source: &stageSource{holes: 3},
		stop:   func() { stopped = true },
	}
	require.NoError(t, job.write(nil))
	assert.True(t, stopped)
	assert.NotEmpty(t, job.page)
	assert.Nil(t, job.view)
	found := false
	for _, n := range job.notes {
		if assert.ObjectsAreEqual("3 texture(s) could not be drawn in the exported pictures", n) {
			found = true
		}
	}
	assert.True(t, found, "expected stage hole warning in notes: %v", job.notes)
}
