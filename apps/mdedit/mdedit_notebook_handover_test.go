package mdedit

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/mdedit/launchcfg"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// The hand-over to the notebook window is offered for a buffer that holds
// a record, and not for an applet document, which spells its panels the way
// a notebook spells presentation cells.
func TestTheNotebookHandOverIsOfferedForANotebook(t *testing.T) {
	inst := newApp()
	inst.src = "# Notes\n\n```sql\nSELECT 1 AS one\n```\n"
	assert.False(t, inst.bufferIsNotebook(), "a sql fence without an id is prose")
	inst.src = "# Report\n\n```sql table\nSELECT * FROM one\n```\n"
	assert.False(t, inst.bufferIsNotebook(), "a panel fence alone is an applet document's")
	inst.src = "# Report\n\n```sql\nSELECT 1 AS one\n```\n^one\n\n```sql table\nSELECT * FROM one\n```\n"
	assert.True(t, inst.bufferIsNotebook())
	inst.src = "edited"
	assert.False(t, inst.bufferIsNotebook(), "decided again when the text changes")
}

func TestNotebookHandoverRoundTripsBookAndClearsOnSwitch(t *testing.T) {
	inst := newApp()
	src := "# Committed\n\n```sql\nSELECT 1 AS n\n```\n^r\n"
	wire, err := buscodec.Encode(launchcfg.MdeditLaunch{
		Text: src,
		Name: "committed.md",
		Book: "boxer",
		Path: "reports/committed.md",
	})
	require.NoError(t, err)
	mustHandOver(t, inst, wire)

	back := inst.notebookLaunchConfig()
	assert.Equal(t, "boxer", back.Book)
	assert.Equal(t, "reports/committed.md", back.Path)
	assert.Equal(t, "committed.md", back.Name)
	assert.Equal(t, src, back.Text)

	// Switching to another document clears the handed book and name.
	inst.adoptDocument("# Other\n", "other")
	back = inst.notebookLaunchConfig()
	assert.Empty(t, back.Book)
	assert.Empty(t, back.Path)
	assert.Empty(t, back.Name)
}

func TestNotebookStateDisposerReleasesUnclaimedPrepared(t *testing.T) {
	snap, text := snapshotOf(t, "reports")
	nb, err := mdnotebook.Read([]byte(text))
	require.NoError(t, err)

	inst := newApp()
	inst.notebook.ensureDispose()
	boxCh := make(chan *preparedBox, 1)
	_, _, _, _ = inst.notebook.job.Demand("k1", func(context.Context) (*preparedBox, error) {
		b := &preparedBox{p: notebookview.Prepare(nb, snap)}
		boxCh <- b
		return b, nil
	})
	var box *preparedBox
	select {
	case box = <-boxCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for prepare job")
	}
	// Wait for the job to finish storing the value in bgjob.Keyed.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, done, _, busy := inst.notebook.job.Demand("k1", nil)
		if done && !busy {
			break
		}
		require.True(t, time.Now().Before(deadline))
		time.Sleep(time.Millisecond)
	}
	require.NotNil(t, box.p, "unclaimed box still owns its Prepared before reset")
	inst.resetNotebook()
	assert.Nil(t, box.p, "resetNotebook disposer must release unclaimed Prepared")
}
