package notebook

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

func TestOpsInsertCellValidationAndDuplicateRecordRejection(t *testing.T) {
	inst := newApp()
	defer inst.cells.close()
	h := inst.Operations()

	// Invalid Before on empty window must not create a blank notebook.
	zero := int32(0)
	err := command(t, h, opInsertCell, InsertCellArgs{
		Before:    &zero,
		BeforeWas: "missing",
		Kind:      "prose",
		Text:      "# Title",
	})
	require.Error(t, err)
	assert.Nil(t, inst.doc, "refused insert_cell with Before must leave window empty")

	// Insert a valid record, then reject inserting a duplicate record name.
	require.NoError(t, command(t, h, opInsertCell, InsertCellArgs{
		Kind: "record",
		Name: "metrics",
		Text: "SELECT 1 AS n",
	}))
	err = command(t, h, opInsertCell, InsertCellArgs{
		Kind: "record",
		Name: "metrics",
		Text: "SELECT 2 AS n",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "metrics")
}

func TestOpsSetRecordsRespectsOpenCell(t *testing.T) {
	inst := newApp()
	defer inst.cells.close()
	h := inst.Operations()
	require.NoError(t, inst.openSample("minimal"))
	inst.cells.setOpen(inst.cells.keyAt(0))

	err := command(t, h, opSetRecords, SetRecordsArgs{
		Sql: "WITH readings AS (SELECT 1 AS n) SELECT n FROM readings",
	})
	require.Error(t, err, "set_records must conflict when person is editing a cell")
}

func TestLoadNotebookKeepsUndefinedRecordFigureProblem(t *testing.T) {
	src := "# T\n\nTypo: [x](val:typo.n).\n\n```sql\nSELECT 1 AS n\n```\n\n^real\n"
	nb, err := mdnotebook.Read([]byte(src))
	require.NoError(t, err)
	loaded := loadNotebook(nb, emptyFS{}, &mdnotebook.TableCache{}, time.Time{}, func(uint64, uint64, string) {})
	defer func() {
		releaseHeld(loaded.held)
		loaded.prepared.Release()
	}()
	require.NotEmpty(t, loaded.check.problems, "undefined record figure typo must stay reported")
	assert.Contains(t, strings.Join(loaded.check.problems, "\n"), "typo")
}

func TestComposeWorkingsetRespectsLaunchConfigCeiling(t *testing.T) {
	inst := newApp()
	defer inst.cells.close()
	huge := "# Big\n\n" + strings.Repeat("word ", 20000) + "\n"
	inst.setDocument(&document{name: "big.md", origin: "test", text: []byte(huge), fsys: emptyFS{}, handed: true})
	inst.touched = true
	cfg, dirty, err := inst.ComposeWorkingset()
	require.NoError(t, err)
	assert.False(t, dirty, "oversized workingset must be skipped instead of exceeding 64 KiB")
	assert.Nil(t, cfg)
}
