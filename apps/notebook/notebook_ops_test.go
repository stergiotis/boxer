package notebook

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// conflicted asserts that a call was turned away for what the person is
// doing, or for what changed since the caller read.
func conflicted(t *testing.T, err error, says string) {
	t.Helper()
	var r *app.OperationRefusal
	require.ErrorAs(t, err, &r)
	assert.True(t, r.Conflict, "%v", err)
	assert.Contains(t, r.Reason, says)
}

func queryArgs[T any](t *testing.T, h app.OperationsHandlerI, op string, args any) (out T, err error) {
	t.Helper()
	raw, err := buscodec.Encode(args)
	require.NoError(t, err)
	res, err := h.Snapshot().Query(op, raw)
	if err != nil {
		return out, err
	}
	out, err = buscodec.Decode[T](res)
	require.NoError(t, err)
	return out, nil
}

// minimalOpen is a window on the minimal sample, read.
func minimalOpen(t *testing.T) (inst *App, h app.OperationsHandlerI) {
	t.Helper()
	t.Cleanup(egui2test.Install())
	inst = newApp()
	require.NoError(t, inst.openSample("minimal"))
	read(t, inst)
	t.Cleanup(func() { _ = inst.Unmount(nil) })
	return inst, inst.Operations()
}

func cellsOf(t *testing.T, h app.OperationsHandlerI) []CellInfo {
	t.Helper()
	list, err := query[Cells](t, h, opListCells)
	require.NoError(t, err)
	return list.Cells
}

func recordNamed(t *testing.T, cells []CellInfo, name string) CellInfo {
	t.Helper()
	for _, cell := range cells {
		if cell.Kind == "record" && cell.Name == name {
			return cell
		}
	}
	require.Fail(t, "no record "+name)
	return CellInfo{}
}

// A cell write is held to the text it names: the same cell further down is
// found, a cell with another text now is a conflict, and what else changed
// does not matter.
func TestACellWriteIsHeldToTheTextItNames(t *testing.T) {
	inst, h := minimalOpen(t)
	was := recordNamed(t, cellsOf(t, h), "readings")
	require.Len(t, was.Hash, hashLen)

	first := int32(0)
	require.ErrorContains(t, command(t, h, opInsertCell, InsertCellArgs{Before: &first, Kind: "record", Name: "early", Text: "SELECT 1 AS x"}), "name the text you read")
	cells := cellsOf(t, h)
	require.NoError(t, command(t, h, opInsertCell, InsertCellArgs{Before: &first, BeforeWas: cells[0].Hash, Kind: "record", Name: "early", Text: "SELECT 1 AS x"}))
	require.Equal(t, was.Cell+1, recordNamed(t, cellsOf(t, h), "readings").Cell)

	// Read before the insert, written after it.
	require.NoError(t, command(t, h, opReplaceCell, ReplaceCellArgs{Cell: was.Cell, Was: was.Hash, Kind: "record", Name: "readings", Text: "SELECT number AS hour, 1.0 AS ms FROM numbers(3)", Note: "three hours"}))
	assert.Contains(t, string(inst.doc.text), "numbers(3)")

	conflicted(t, command(t, h, opReplaceCell, ReplaceCellArgs{Cell: was.Cell + 1, Was: was.Hash, Kind: "record", Name: "readings", Text: "SELECT 2"}), "was changed since you read it")
	conflicted(t, command(t, h, opRemoveCell, RemoveCellArgs{Cell: 400, Was: was.Hash}), "none at 400")

	// The whole text of the cell names it as well as its hash.
	now := recordNamed(t, cellsOf(t, h), "readings")
	require.NoError(t, command(t, h, opRemoveCell, RemoveCellArgs{Cell: 0, Was: inst.nb.Text(int(now.Cell))}))
	assert.NotContains(t, string(inst.doc.text), "numbers(3)")

	revs, err := query[nbdraft.Revisions](t, h, opListRevisions)
	require.NoError(t, err)
	assert.Equal(t, "three hours", revs.Revisions[1].Note)
	assert.Equal(t, "task:t", revs.Revisions[1].By)

	// An earlier revision is read whole.
	old, err := queryArgs[Document](t, h, opGetDocument, GetDocumentArgs{Revision: 1})
	require.NoError(t, err)
	assert.EqualValues(t, 1, old.Revision)
	assert.Equal(t, revs.Head, old.Head)
	assert.Contains(t, old.Text, "numbers(24)")
	_, err = queryArgs[Document](t, h, opGetDocument, GetDocumentArgs{Revision: 99})
	require.ErrorContains(t, err, "list_revisions")

	// A query's statement names it, as the write gave it.
	require.NoError(t, command(t, h, opReplaceCell, ReplaceCellArgs{Cell: 0, Was: "SELECT 1 AS x", Kind: "record", Name: "early", Text: "SELECT 2 AS x"}))
	assert.Contains(t, string(inst.doc.text), "SELECT 2 AS x")
}

// The cell the person has open is theirs: a write to it is a conflict, the
// others are written, and nothing that takes the whole notebook happens.
func TestAnAgentWritesAroundTheOpenCell(t *testing.T) {
	inst, h := minimalOpen(t)
	ed := inst.cells
	readings := recordNamed(t, cellsOf(t, h), "readings")
	totals := recordNamed(t, cellsOf(t, h), "totals")
	openAt(ed, int(readings.Cell))

	sel, err := query[Selection](t, h, opGetSelection)
	require.NoError(t, err)
	assert.True(t, sel.Selected && sel.Editing)
	assert.Equal(t, readings.Hash, sel.Cell.Hash)
	assert.Contains(t, sel.Text, "numbers(24)")
	assert.Equal(t, "current", sel.Cell.State)

	write := ReplaceCellArgs{Cell: readings.Cell, Was: readings.Hash, Kind: "record", Name: "readings", Text: "SELECT 1 AS hour, 2.0 AS ms"}
	conflicted(t, command(t, h, opReplaceCell, write), "edit")
	conflicted(t, command(t, h, opWriteDraft, nbdraft.WriteDraftArgs{Text: "# Mine\n"}), "")
	conflicted(t, command(t, h, opRevertDraft, nbdraft.RevertArgs{Revision: 1}), "")
	conflicted(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "report"}), "")
	conflicted(t, command(t, h, opNewNotebook, struct{}{}), "")
	conflicted(t, command(t, h, opShowCell, nbdraft.ShowCellArgs{Cell: 0}), "editing a cell")
	assert.Equal(t, "sample minimal.md", inst.doc.origin)

	require.NoError(t, command(t, h, opReplaceCell, ReplaceCellArgs{Cell: totals.Cell, Was: totals.Hash, Kind: "record", Name: "totals", Text: "SELECT count() AS hours, 1.0 AS mean_ms FROM readings"}))
	assert.NotZero(t, ed.openKey(), "the open cell stays open")

	require.True(t, ed.closeCell())
	require.NoError(t, command(t, h, opReplaceCell, write))
}

// A source that was changed and not applied is the person's too.
func TestTheSourceBeingEditedHoldsWholeTextsOff(t *testing.T) {
	inst, h := minimalOpen(t)
	inst.views.source.follow(string(inst.doc.text))
	inst.views.source.buf += "\nMore.\n"
	conflicted(t, command(t, h, opWriteDraft, nbdraft.WriteDraftArgs{Text: "# Mine\n"}), "source")
	totals := recordNamed(t, cellsOf(t, h), "totals")
	require.NoError(t, command(t, h, opReplaceCell, ReplaceCellArgs{Cell: totals.Cell, Was: totals.Hash, Kind: "record", Name: "totals", Text: "SELECT 1 AS hours, 1.0 AS mean_ms"}))
}

// The first write begins a notebook, and the agent's next read has it.
func TestAnAgentBeginsANotebook(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	h := inst.Operations()
	require.ErrorContains(t, command(t, h, opEditDraft, nbdraft.EditDraftArgs{OldText: "a", NewText: "b"}), "no notebook is open")
	require.NoError(t, command(t, h, opInsertCell, InsertCellArgs{Kind: "record", Name: "one", Text: "SELECT 1 AS x"}))
	out, err := settledAs[nbdraft.Written](t, inst, "task:t", opInsertCell, InsertCellArgs{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, out.Cells)
	assert.False(t, out.Unchanged)
	doc, err := query[Document](t, h, opGetDocument)
	require.NoError(t, err)
	assert.Equal(t, []string{"one"}, doc.Records)
	require.NoError(t, command(t, h, opRenameDraft, nbdraft.RenameArgs{Name: "tally"}))
	require.ErrorContains(t, command(t, h, opRenameDraft, nbdraft.RenameArgs{Name: "Not a name"}), "lower-case")
	doc, err = query[Document](t, h, opGetDocument)
	require.NoError(t, err)
	assert.Equal(t, "tally.md", doc.Name)
	require.NoError(t, inst.Unmount(nil))
}

// A run by name computes the records it belongs with, says what it
// computed, and leaves the rest as they stood; a check reads one value of a
// result with the run it came from.
func TestARunSaysWhatItComputed(t *testing.T) {
	inst, h := minimalOpen(t)
	var asked []string
	inst.run = storedServer(t, sampleText(t, "minimal"), samples.FS(), "", &asked)
	require.NoError(t, command(t, h, opInsertCell, InsertCellArgs{Kind: "record", Name: "alone", Text: "SELECT 1 AS x"}))
	require.NoError(t, command(t, h, opRunLive, RunArgs{Queries: []string{"readings"}}))
	out, err := settledAs[RunOutcome](t, inst, "task:t", opRunLive, RunArgs{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, out.ResultId)
	var names []string
	for _, r := range out.Records {
		names = append(names, r.Name)
	}
	assert.Equal(t, []string{"readings", "totals"}, names)
	assert.Equal(t, []string{"alone: not run"}, out.NeedsRun)

	desc, err := query[RecordInfos](t, h, opDescribeRecords)
	require.NoError(t, err)
	require.Len(t, desc.Records, 2)
	assert.EqualValues(t, 1, desc.Records[0].RecordState.ResultId)
	assert.NotEmpty(t, desc.Records[0].Columns)
	sample, err := queryArgs[nbdraft.RecordSample](t, h, opSampleRecord, nbdraft.SampleRecordArgs{Record: "readings", Limit: 3})
	require.NoError(t, err)
	assert.Len(t, sample.Rows, 3)
	assert.EqualValues(t, 24, sample.TotalRows)

	raw, err := buscodec.Encode(nbdraft.CheckArgs{ResultId: 1, Statement: "SELECT hours FROM totals"})
	require.NoError(t, err)
	res, _, err := h.Snapshot().ExternalRead(app.OperationCall{Writer: "task:t"}, opCheck, raw)
	require.NoError(t, err)
	got, err := buscodec.Decode[nbdraft.CheckResult](res)
	require.NoError(t, err)
	assert.EqualValues(t, 1, got.ResultId)

	// One that fails is a refusal that says the others have new results.
	inst.run = func(context.Context, string) ([]byte, error) { return nil, errors.New("Unknown identifier x") }
	require.NoError(t, command(t, h, opRunLive, RunArgs{Queries: []string{"alone"}}))
	_, err = settledAs[RunOutcome](t, inst, "task:t", opRunLive, RunArgs{})
	require.ErrorContains(t, err, "Unknown identifier x")
	ck, err := query[CheckReport](t, h, opCheckNotebook)
	require.NoError(t, err)
	assert.False(t, ck.Ready)
	require.Len(t, ck.NeedsRun, 1)
	assert.True(t, strings.HasPrefix(ck.NeedsRun[0], "alone: failed"), ck.NeedsRun[0])
}

// Each frame's snapshot is cheap where nothing changed: the text is read as
// a draft when a query asks, and the results are described once.
func TestTheSnapshotIsMadeOfWhatChanged(t *testing.T) {
	inst, _ := minimalOpen(t)
	a, b := inst.opsSnapshot(), inst.opsSnapshot()
	require.NotNil(t, a.results)
	assert.Same(t, a.results, b.results)
	assert.Same(t, a.read(), b.read())
	require.NotEmpty(t, a.cells)
	assert.Same(t, &a.cells[0], &b.cells[0])
}

func BenchmarkOpsSnapshot(b *testing.B) {
	b.Cleanup(egui2test.Install())
	inst := newApp()
	if err := inst.openSample("report"); err != nil {
		b.Fatal(err)
	}
	for inst.poll() || inst.cells.loading {
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = inst.opsSnapshot()
	}
}
