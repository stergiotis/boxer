package notebookcreator

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rs/zerolog"
	"github.com/stergiotis/boxer/apps/notebook"
	nblaunch "github.com/stergiotis/boxer/apps/notebook/launchcfg"
	"github.com/stergiotis/boxer/apps/notebookcreator/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/launchreply"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/launchrequest"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// The draft the tests write: a figure, a chart over one record and a
// second record of one row. Its statements name no table, so the stand-in
// server answers them by the record they end in.
const draftText = `---
notebook: 1
title: Orders by day
---

# Orders by day

The busiest day took [41](val:stats.most) orders.

` + "```sql chart\nSELECT day AS x, orders FROM by_day\n```" + `

## How it was computed

` + "```sql\nSELECT toDate('2026-12-01') + number AS day, 10 + number AS orders FROM numbers(3)\n```" + `

^by-day

` + "```sql\nSELECT max(orders) AS most FROM by_day\n```" + `

^stats
`

// arrowStream is one batch as a server streams it.
func arrowStream(t testing.TB, rec arrow.RecordBatch) []byte {
	t.Helper()
	defer rec.Release()
	var buf bytes.Buffer
	w := ipc.NewWriter(&buf, ipc.WithSchema(rec.Schema()))
	require.NoError(t, w.Write(rec))
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func byDay(t testing.TB) []byte {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "day", Type: arrow.FixedWidthTypes.Date32},
		{Name: "orders", Type: arrow.PrimitiveTypes.Uint64, Nullable: true},
	}, nil)
	b := array.NewRecordBuilder(memory.DefaultAllocator, schema)
	defer b.Release()
	for i := 0; i < 3; i++ {
		b.Field(0).(*array.Date32Builder).Append(arrow.Date32(20788 + i))
		if i == 1 {
			b.Field(1).AppendNull()
		} else {
			b.Field(1).(*array.Uint64Builder).Append(uint64(10 + i))
		}
	}
	return arrowStream(t, b.NewRecordBatch())
}

func stats(t testing.TB) []byte {
	schema := arrow.NewSchema([]arrow.Field{{Name: "most", Type: arrow.PrimitiveTypes.Uint64}}, nil)
	b := array.NewRecordBuilder(memory.DefaultAllocator, schema)
	defer b.Release()
	b.Field(0).(*array.Uint64Builder).Append(12)
	return arrowStream(t, b.NewRecordBatch())
}

// server stands in for ClickHouse: it answers a record's statement by the
// SELECT it ends in, and counts what it was sent.
type server struct {
	mu   sync.Mutex
	sent []string
	fail string
	t    testing.TB
}

func (inst *server) run(_ context.Context, statement string) ([]byte, error) {
	inst.mu.Lock()
	inst.sent = append(inst.sent, statement)
	fail := inst.fail
	inst.mu.Unlock()
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(statement), "FORMAT ArrowStream"))
	if fail != "" && strings.Contains(s, fail) {
		return nil, errors.New("Code: 60. DB::Exception: Unknown table expression identifier")
	}
	switch {
	case strings.HasSuffix(s, "FROM numbers(3)"):
		return byDay(inst.t), nil
	case strings.HasSuffix(s, "AS most FROM by_day"):
		return stats(inst.t), nil
	}
	return nil, errors.New("the stand-in server has no answer for: " + s)
}

// mounted is a window as a host mounts it, over the stand-in server.
func mounted(t *testing.T, prepare func(mc *app.StaticMountContext)) (inst *App, srv *server) {
	t.Helper()
	t.Cleanup(egui2test.Install())
	srv = &server{t: t}
	inst = newApp()
	inst.run = srv.run
	inst.destination = func() string { return "clickhouse:db.test" }
	mc := apptest.MountContext(t, AppId)
	if prepare != nil {
		prepare(mc)
	}
	require.NoError(t, inst.Mount(mc))
	t.Cleanup(func() { _ = inst.Unmount(mc) })
	return
}

func query[Out any](t *testing.T, inst *App, name string, in any) (out Out, err error) {
	t.Helper()
	var args []byte
	if in != nil {
		args, err = buscodec.Encode(in)
		require.NoError(t, err)
	}
	raw, err := inst.Operations().Snapshot().Query(name, args)
	if err != nil {
		return out, err
	}
	out, dErr := buscodec.Decode[Out](raw)
	require.NoError(t, dErr)
	return out, nil
}

func commandAs[Out any](t *testing.T, inst *App, call app.OperationCall, name string, in any) (out Out, err error) {
	t.Helper()
	if in == nil {
		in = struct{}{}
	}
	args, err := buscodec.Encode(in)
	require.NoError(t, err)
	raw, err := inst.Operations().ApplyCommand(call, name, args)
	if err != nil {
		return out, err
	}
	if len(raw) > 0 {
		var dErr error
		out, dErr = buscodec.Decode[Out](raw)
		require.NoError(t, dErr)
	}
	return out, nil
}

var agent = app.OperationCall{Writer: "task:t1"}

func command[Out any](t *testing.T, inst *App, name string, in any) (Out, error) {
	return commandAs[Out](t, inst, agent, name, in)
}

func at(n int32) *int32 { return &n }

// settle polls the window as its frames would until op settles.
func settle[Out any](t *testing.T, inst *App, call app.OperationCall, op string) (out Out, err error) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		inst.poll()
		inst.mirrorPhase()
		settled, raw, sErr := inst.Operations().(app.OperationsAsyncI).SettleAsync(call, op, nil)
		if settled {
			if sErr != nil {
				return out, sErr
			}
			out, dErr := buscodec.Decode[Out](raw)
			require.NoError(t, dErr)
			return out, nil
		}
		require.True(t, time.Now().Before(deadline), "%s did not settle in time", op)
		time.Sleep(2 * time.Millisecond)
	}
}

func refusal(t *testing.T, err error) *app.OperationRefusal {
	t.Helper()
	var r *app.OperationRefusal
	require.ErrorAs(t, err, &r)
	return r
}

func TestConformance(t *testing.T) {
	apptest.ManifestOK(t, manifest)
	apptest.HelpCorpus(t, AppId)
	apptest.HelpNamesCatalog(t, AppId)
	assert.Empty(t, app.WhenToUseProblem(manifest.WhenToUse))
}

func TestFramesHeadless(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		apptest.FrameHeadless(t, app.DefaultRegistry, AppId, apptest.FrameOpts{Strict: true})
	})
	t.Run("a draft handed over", func(t *testing.T) {
		raw, err := buscodec.Encode(launchcfg.NotebookDraft{Text: draftText, Name: "orders"})
		require.NoError(t, err)
		apptest.FrameHeadless(t, app.DefaultRegistry, AppId, apptest.FrameOpts{Strict: true,
			Prepare: func(mc *app.StaticMountContext) { mc.SetLaunchConfig(raw) }})
	})
	t.Run("a text that is no notebook", func(t *testing.T) {
		raw, err := buscodec.Encode(launchcfg.NotebookDraft{Text: "---\n: [\n---\n# x\n"})
		require.NoError(t, err)
		apptest.FrameHeadless(t, app.DefaultRegistry, AppId, apptest.FrameOpts{Strict: true,
			Prepare: func(mc *app.StaticMountContext) { mc.SetLaunchConfig(raw) }})
	})
}

// Every tab draws, with a revision selected and a live reading on screen.
func TestEveryTabDraws(t *testing.T) {
	inst, _ := mounted(t, nil)
	_, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: "# One\n"})
	require.NoError(t, err)
	_, err = command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: draftText, Note: "the report"})
	require.NoError(t, err)
	_, err = command[struct{}](t, inst, opRunLive, nil)
	require.NoError(t, err)
	_, err = settle[RunOutcome](t, inst, agent, opRunLive)
	require.NoError(t, err)
	inst.selected = 2
	for _, v := range []viewE{viewNotebook, viewSource, viewRevisions, viewProblems} {
		inst.showView(v)
		frames(t, inst, 2)
	}
}

// frames draws n frames as a window host does, and fails on an id used
// twice in one.
func frames(t *testing.T, inst *App, n int) {
	t.Helper()
	var violations []string
	prev := c.OnIdViolation(func(what string, _ uint64) { violations = append(violations, what) })
	defer func() { c.OnIdViolation(prev) }()
	fc := apptest.FrameContext(t, AppId)
	for frame := 0; frame < n; frame++ {
		c.CurrentApplicationState.StateManager.ScriptReset()
		depth := inst.ids.Depth()
		for range c.IdScope(inst.ids.PrepareHighEntropy(0x5e5e5e5e5e5e5e5e)) {
			require.NoError(t, inst.Frame(fc))
		}
		require.Equal(t, depth, inst.ids.Depth())
	}
	assert.Empty(t, violations)
}

// The path a model takes: write, run, read what the run computed, check.
func TestAModelWritesRunsAndChecksADraft(t *testing.T) {
	inst, srv := mounted(t, nil)
	assert.Equal(t, phaseEmpty, observePhase(inst.facts()))

	d, err := query[Draft](t, inst, opGetDraft, nil)
	require.NoError(t, err)
	assert.EqualValues(t, 0, d.Head)
	assert.Empty(t, d.Text)
	ok, reason := inst.Operations().Snapshot().Available(opRunLive)
	assert.False(t, ok)
	assert.Contains(t, reason, "empty")

	w, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: draftText, Note: "orders by day, first draft"})
	require.NoError(t, err)
	assert.EqualValues(t, 1, w.Revision)
	assert.Empty(t, w.Problems)
	assert.EqualValues(t, 1, w.FirstLine)
	assert.Equal(t, phaseWritten, observePhase(inst.facts()))

	d, err = query[Draft](t, inst, opGetDraft, nil)
	require.NoError(t, err)
	assert.Equal(t, draftText, d.Text)
	assert.Equal(t, "Orders by day", d.Title)
	assert.Equal(t, []string{"by_day", "stats"}, d.Records)

	cells, err := query[Cells](t, inst, opListCells, nil)
	require.NoError(t, err)
	var kinds []string
	for _, cell := range cells.Cells {
		kinds = append(kinds, cell.Kind)
	}
	assert.Equal(t, []string{"prose", "presentation", "prose", "record", "record"}, kinds)
	assert.Equal(t, "chart", cells.Cells[1].Renderer)
	assert.Equal(t, "by_day", cells.Cells[3].Name)
	assert.EqualValues(t, 10, cells.Cells[1].FirstLine, "the chart's fence opens on line 10")
	assert.Contains(t, cells.Cells[3].Preview, "SELECT toDate(")

	ch, err := query[Check](t, inst, opCheckDraft, nil)
	require.NoError(t, err)
	assert.Equal(t, "stored", ch.Reading)
	assert.False(t, ch.Ready, "the records were not run")
	_, err = query[Records](t, inst, opDescribeRecords, nil)
	assert.Contains(t, refusal(t, err).Reason, "run_live")

	// The run starts before the records were checked for whether they only
	// read, and settles once both landed.
	_, err = command[struct{}](t, inst, opRunLive, nil)
	require.NoError(t, err)
	out, err := settle[RunOutcome](t, inst, agent, opRunLive)
	require.NoError(t, err)
	assert.EqualValues(t, 1, out.Revision)
	require.Len(t, out.Records, 2)
	assert.Equal(t, "by_day", out.Records[0].Name)
	assert.EqualValues(t, 3, out.Records[0].Rows)
	assert.Equal(t, []notebook.RecordColumn{{Name: "day", Type: "date32"}, {Name: "orders", Type: "uint64"}}, out.Records[0].Columns)
	assert.Empty(t, out.Refused)
	assert.Empty(t, out.Problems)
	srv.mu.Lock()
	assert.Len(t, srv.sent, 2, "one statement per record")
	srv.mu.Unlock()
	assert.Equal(t, phaseReady, observePhase(inst.facts()))

	recs, err := query[Records](t, inst, opDescribeRecords, nil)
	require.NoError(t, err)
	assert.Len(t, recs.Records, 2)
	sample, err := query[RecordSample](t, inst, opSampleRecord, SampleRecordArgs{Record: "by_day", Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, []string{"day", "orders"}, sample.Columns)
	require.Len(t, sample.Rows, 2)
	assert.Equal(t, "10", sample.Rows[0][1])
	assert.Equal(t, "", sample.Rows[1][1])
	require.Len(t, sample.Nulls, 2)
	assert.Empty(t, sample.Nulls[0])
	assert.Equal(t, []int32{1}, sample.Nulls[1])
	assert.EqualValues(t, 3, sample.TotalRows)
	_, err = query[RecordSample](t, inst, opSampleRecord, SampleRecordArgs{Record: "nope"})
	assert.Contains(t, refusal(t, err).Reason, "describe_records")

	ch, err = query[Check](t, inst, opCheckDraft, nil)
	require.NoError(t, err)
	assert.Equal(t, "live", ch.Reading)
	assert.True(t, ch.Ready, "%+v", ch)

	// A write lets the live reading go: its results were another text's.
	w, err = command[Written](t, inst, opEditDraft, EditDraftArgs{OldText: "busiest day", NewText: "best day", Note: "wording"})
	require.NoError(t, err)
	assert.EqualValues(t, 2, w.Revision)
	assert.EqualValues(t, 8, w.FirstLine)
	assert.EqualValues(t, 8, w.LastLine)
	assert.Equal(t, "stored", inst.pane.State().Reading)
	assert.Equal(t, phaseWritten, observePhase(inst.facts()))
	_, err = query[Records](t, inst, opDescribeRecords, nil)
	require.Error(t, err)
}

// The same text again is no revision.
func TestTheSameTextAgainIsNoRevision(t *testing.T) {
	inst, _ := mounted(t, nil)
	_, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: "# One\n"})
	require.NoError(t, err)
	w, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: "# One"})
	require.NoError(t, err)
	assert.True(t, w.Unchanged)
	assert.EqualValues(t, 1, w.Revision)
}

func TestEditDraftRefusesWhatItCannotPlace(t *testing.T) {
	inst, _ := mounted(t, nil)
	_, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: "one\n\ntwo\n\none\n"})
	require.NoError(t, err)
	_, err = command[Written](t, inst, opEditDraft, EditDraftArgs{OldText: "three", NewText: "x"})
	assert.Contains(t, refusal(t, err).Reason, "does not occur")
	_, err = command[Written](t, inst, opEditDraft, EditDraftArgs{OldText: "one", NewText: "x"})
	assert.Contains(t, refusal(t, err).Reason, "occurs 2 times")
	_, err = command[Written](t, inst, opEditDraft, EditDraftArgs{NewText: "x"})
	assert.Contains(t, refusal(t, err).Reason, "old_text is empty")
	w, err := command[Written](t, inst, opEditDraft, EditDraftArgs{OldText: "one", NewText: "1", ReplaceAll: true})
	require.NoError(t, err)
	assert.EqualValues(t, 2, w.Revision)
	_, text := inst.d.head()
	assert.Equal(t, "1\n\ntwo\n\n1\n", text)

	// Several replacements are one write: each reads what the one before
	// it left, and one that cannot be placed leaves the draft as it was.
	w, err = command[Written](t, inst, opEditDraft, EditDraftArgs{Note: "three at once", Edits: []DraftEdit{
		{OldText: "two", NewText: "2"}, {OldText: "1", NewText: "one", ReplaceAll: true}, {OldText: "one\n\n2", NewText: "a\n\nb"}}})
	require.NoError(t, err)
	assert.EqualValues(t, 3, w.Revision)
	_, text = inst.d.head()
	assert.Equal(t, "a\n\nb\n\none\n", text)
	_, err = command[Written](t, inst, opEditDraft, EditDraftArgs{Edits: []DraftEdit{{OldText: "a", NewText: "A"}, {OldText: "nowhere", NewText: "x"}}})
	r := refusal(t, err)
	assert.Contains(t, r.Reason, "edit 2 of 2")
	assert.Contains(t, r.Reason, "nothing was written")
	_, after := inst.d.head()
	assert.Equal(t, text, after)
	_, err = command[Written](t, inst, opEditDraft, EditDraftArgs{OldText: "a", NewText: "A", Edits: []DraftEdit{{OldText: "b", NewText: "B"}}})
	assert.Contains(t, refusal(t, err).Reason, "not both")
}

// A notebook is written cell by cell from nothing, and the cell commands
// write the fences and id lines.
func TestCellsAreWrittenOneByOne(t *testing.T) {
	inst, _ := mounted(t, nil)
	w, err := command[Written](t, inst, opInsertCell, InsertCellArgs{Kind: "record", Name: "by_day", Text: "SELECT 1 AS n FROM numbers(3)"})
	require.NoError(t, err)
	assert.EqualValues(t, 1, w.Cells)
	w, err = command[Written](t, inst, opInsertCell, InsertCellArgs{Before: at(0), Kind: "prose", Text: "# Report"})
	require.NoError(t, err)
	assert.EqualValues(t, 2, w.Cells)
	w, err = command[Written](t, inst, opInsertCell, InsertCellArgs{Before: at(1), Kind: "presentation", Renderer: "table", Text: "SELECT n FROM by_day"})
	require.NoError(t, err)
	assert.EqualValues(t, 3, w.Cells)
	_, text := inst.d.head()
	assert.Equal(t, "# Report\n\n```sql table\nSELECT n FROM by_day\n```\n\n```sql\nSELECT 1 AS n FROM numbers(3)\n```\n^by-day\n", text)

	w, err = command[Written](t, inst, opReplaceCell, ReplaceCellArgs{Cell: 1, Kind: "presentation", Renderer: "nosuch", Text: "SELECT n FROM by_day"})
	require.NoError(t, err)
	require.Len(t, w.Problems, 1)
	assert.Contains(t, w.Problems[0], "list_renderers")
	w, err = command[Written](t, inst, opRemoveCell, RemoveCellArgs{Cell: 1})
	require.NoError(t, err)
	assert.EqualValues(t, 2, w.Cells)
	assert.Empty(t, w.Problems)

	for name, in := range map[string]InsertCellArgs{
		"kind is prose, record or presentation": {Kind: "chart", Text: "x"},
		"a record needs a name":                 {Kind: "record", Text: "SELECT 1"},
		"needs a renderer":                      {Kind: "presentation", Text: "SELECT 1"},
		"identifier":                            {Kind: "record", Name: "by day", Text: "SELECT 1"},
		"cell":                                  {Before: at(9), Kind: "prose", Text: "x"},
	} {
		_, err = command[Written](t, inst, opInsertCell, in)
		assert.Contains(t, refusal(t, err).Reason, name)
	}
	_, err = command[Written](t, inst, opReplaceCell, ReplaceCellArgs{Cell: 7, Kind: "prose", Text: "x"})
	assert.Contains(t, refusal(t, err).Reason, "cell")
	head, _ := inst.d.head()
	assert.Equal(t, 5, head, "a refused write makes no revision")
}

// The check lists what the text alone shows: a figure that names no
// record, a renderer that is none, and a draft with no record.
func TestCheckListsProblemsOfTheText(t *testing.T) {
	inst, _ := mounted(t, nil)
	text := "# T\n\nIt was [3](val:missing.n).\n\n```sql nosuch\nSELECT a FROM r\n```\n"
	w, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: text})
	require.NoError(t, err)
	joined := strings.Join(w.Problems, "\n")
	assert.Contains(t, joined, "missing.n names a record the draft has no cell for")
	assert.Contains(t, joined, "no renderer is named nosuch")
	assert.Contains(t, joined, "the draft has no record")
	ch, err := query[Check](t, inst, opCheckDraft, nil)
	require.NoError(t, err)
	assert.Equal(t, w.Problems, ch.Problems)
	assert.False(t, ch.Ready)
	ok, reason := inst.Operations().Snapshot().Available(opRunLive)
	assert.False(t, ok)
	assert.Contains(t, reason, "no record")

	// A text that is not a notebook at all is its own phase, and is
	// written over, not edited by cell.
	_, err = command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: "---\n: [\n---\n# x\n"})
	require.NoError(t, err)
	assert.Equal(t, phaseUnreadable, observePhase(inst.facts()))
	assert.False(t, inst.problems.Snapshot().Empty(), "the board says the text cannot be read")
	_, err = query[Cells](t, inst, opListCells, nil)
	assert.Contains(t, refusal(t, err).Reason, "check_draft")
	_, err = command[Written](t, inst, opInsertCell, InsertCellArgs{Kind: "prose", Text: "x"})
	assert.Contains(t, refusal(t, err).Reason, "write_draft")
	_, err = command[Written](t, inst, opRevertDraft, RevertArgs{Revision: 1})
	require.NoError(t, err)
	assert.True(t, inst.problems.Snapshot().Empty(), "a text that reads clears it")
}

// Reverting makes an earlier text current again as a new revision, and the
// list keeps what lay between.
func TestRevertIsANewRevision(t *testing.T) {
	inst, _ := mounted(t, nil)
	for _, text := range []string{"# One\n", "# One\n\ntwo\n", "# Three\n"} {
		_, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: text, Note: "step"})
		require.NoError(t, err)
	}
	w, err := commandAs[Written](t, inst, app.OperationCall{Writer: "person"}, opRevertDraft, RevertArgs{Revision: 1})
	require.NoError(t, err)
	assert.EqualValues(t, 4, w.Revision)
	_, text := inst.d.head()
	assert.Equal(t, "# One\n", text)
	_, err = command[Written](t, inst, opRevertDraft, RevertArgs{Revision: 9})
	assert.Contains(t, refusal(t, err).Reason, "list_revisions")

	revs, err := query[Revisions](t, inst, opListRevisions, nil)
	require.NoError(t, err)
	assert.EqualValues(t, 4, revs.Head)
	require.Len(t, revs.Revisions, 4)
	assert.Equal(t, "reverted", revs.Revisions[0].What)
	assert.EqualValues(t, 1, revs.Revisions[0].RevertedTo)
	assert.Equal(t, "person", revs.Revisions[0].By)
	assert.Equal(t, "task:t1", revs.Revisions[1].By)
	assert.Equal(t, "step", revs.Revisions[1].Note)
	assert.EqualValues(t, 2, revs.Revisions[2].Added)
	assert.EqualValues(t, 0, revs.Revisions[2].Removed)

	old, err := query[Draft](t, inst, opGetDraft, GetDraftArgs{Revision: 2})
	require.NoError(t, err)
	assert.Equal(t, "# One\n\ntwo\n", old.Text)
	assert.EqualValues(t, 2, old.Revision)
	assert.EqualValues(t, 4, old.Head)
	_, err = query[Draft](t, inst, opGetDraft, GetDraftArgs{Revision: 9})
	require.Error(t, err)

	// Back to the empty draft.
	w, err = command[Written](t, inst, opRevertDraft, RevertArgs{Revision: 0})
	require.NoError(t, err)
	assert.EqualValues(t, 5, w.Revision)
	assert.Equal(t, phaseEmpty, observePhase(inst.facts()))
}

// A run that the server does not answer names the record and quotes the
// server, and the draft stays as written.
func TestAFailedRunSaysWhichRecord(t *testing.T) {
	inst, srv := mounted(t, nil)
	_, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: draftText})
	require.NoError(t, err)
	srv.fail = "AS most FROM by_day"
	_, err = command[struct{}](t, inst, opRunLive, nil)
	require.NoError(t, err)
	_, err = settle[RunOutcome](t, inst, agent, opRunLive)
	r := refusal(t, err)
	assert.Contains(t, r.Reason, "stats")
	assert.Contains(t, r.Reason, "Unknown table expression")
	assert.Equal(t, phaseWritten, observePhase(inst.facts()))
	ch, err := query[Check](t, inst, opCheckDraft, nil)
	require.NoError(t, err)
	assert.Contains(t, ch.LastRun, "stats")
	assert.False(t, inst.problems.Snapshot().Empty(), "the run's end is on the board")

	srv.mu.Lock()
	srv.fail = ""
	srv.mu.Unlock()
	_, err = command[struct{}](t, inst, opRunLive, nil)
	require.NoError(t, err)
	_, err = settle[RunOutcome](t, inst, agent, opRunLive)
	require.NoError(t, err)
	assert.True(t, inst.problems.Snapshot().Empty(), "the run that answers clears it")
}

// A run that did not answer changed nothing its caller read, so the write
// that mends the statement is not a conflict; and the run says of every
// record why it failed, the one that only reads a failed record included.
func TestAFailedRunDoesNotHoldTheNextWrite(t *testing.T) {
	w := newEngineWindow(t)
	a := w.task("a")
	a.read(opGetDraft)
	out := a.send(opWriteDraft, WriteDraftArgs{Text: draftText})
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)

	w.srv.mu.Lock()
	w.srv.fail = "FROM numbers(3)"
	w.srv.mu.Unlock()
	out = a.send(opRunLive, nil)
	require.Equal(t, opwire.PhaseRefused, out.Phase, out.Reason)
	assert.Contains(t, out.Reason, "2 records failed")
	assert.Contains(t, out.Reason, "- by_day: ")
	assert.Contains(t, out.Reason, "Unknown table expression identifier")
	assert.Contains(t, out.Reason, "- stats: not computed: it reads the record by_day, which failed")

	out = a.send(opEditDraft, EditDraftArgs{OldText: "busiest", NewText: "best"})
	require.True(t, done(out), "a failed run moved nothing the writer read: %s %s", out.Phase, out.Reason)

	w.srv.mu.Lock()
	w.srv.fail = ""
	w.srv.mu.Unlock()
	out = a.send(opRunLive, nil)
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	out = a.send(opEditDraft, EditDraftArgs{OldText: "best", NewText: "fullest"})
	require.True(t, done(out), "nor does one that answered: %s %s", out.Phase, out.Reason)
}

// until runs frames until cond holds.
func (inst *engineWindow) until(what string, cond func() bool) {
	inst.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		require.True(inst.t, time.Now().Before(deadline), "%s did not come about in time", what)
		inst.frame()
		time.Sleep(2 * time.Millisecond)
	}
	// One more, so the next query reads a view taken after it.
	inst.frame()
}

func (inst *engineWindow) check() (ck Check) {
	inst.t.Helper()
	q := inst.eng.Submit(inst.t.Context(), opCheckDraft, opwire.CallRequest{CallId: "check" + strconv.Itoa(inst.n), Writer: "task:a"})
	inst.n++
	require.Equal(inst.t, opwire.PhaseCompleted, q.Phase, q.Reason)
	ck, err := buscodec.Decode[Check](q.Result)
	require.NoError(inst.t, err)
	return
}

// A write that leaves the records as they were run costs no run: the new
// text is drawn over the last run's results, the server is not asked, and
// the write after it is not a conflict. A write to a record lets them go;
// the statements written back have them again.
func TestAWriteThatLeavesTheRecordsKeepsTheirResults(t *testing.T) {
	w := newEngineWindow(t)
	a := w.task("a")
	a.read(opGetDraft)
	require.True(t, done(a.send(opWriteDraft, WriteDraftArgs{Text: draftText})))
	out := a.send(opRunLive, nil)
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	live := func() bool { return w.inst.pane.State().Reading == "live" }
	sent := func() int {
		w.srv.mu.Lock()
		defer w.srv.mu.Unlock()
		return len(w.srv.sent)
	}
	asked, ranAt := sent(), w.inst.pane.State().RunAt

	// The figure's text is a placeholder: the check says what is shown.
	ck := w.check()
	require.Len(t, ck.Figures, 1)
	assert.Equal(t, FigureInfo{Cell: ck.Figures[0].Cell, Figure: "val:stats.most", Written: "41", Value: "12"}, ck.Figures[0])
	assert.True(t, ck.Ready, "a figure whose text is not its value is not a problem: the value is drawn")
	assert.True(t, ranAt.Equal(ck.RunAt))

	// The write answers once its text is drawn over the results: what
	// its writer reads next, in the same breath, is the live reading.
	out = a.send(opEditDraft, EditDraftArgs{OldText: "busiest", NewText: "best", Note: "prose"})
	require.Equal(t, opwire.PhaseCompleted, out.Phase, out.Reason)
	written, err := buscodec.Decode[Written](out.Result)
	require.NoError(t, err)
	assert.EqualValues(t, 2, written.Revision)
	require.True(t, live(), "the write settled before its text was drawn over the last run")
	q := w.eng.Submit(t.Context(), opDescribeRecords, opwire.CallRequest{CallId: "describe", Writer: "task:a"})
	require.Equal(t, opwire.PhaseCompleted, q.Phase, q.Reason)
	assert.Equal(t, asked, sent(), "the server is not asked again")
	assert.True(t, ranAt.Equal(w.inst.pane.State().RunAt), "the results are the run's, and say when they are of")
	ck = w.check()
	assert.True(t, ck.Ready)
	assert.Equal(t, "live", ck.Reading)

	out = a.send(opEditDraft, EditDraftArgs{OldText: "[41](val:stats.most)", NewText: "[12](val:stats.most)", Note: "figure"})
	require.True(t, done(out), "the drawing moved nothing the writer read: %s %s", out.Phase, out.Reason)
	assert.Equal(t, "12", w.check().Figures[0].Written)

	// A word in the link's text beside the value's place is never read:
	// the check says so, and how to write it.
	out = a.send(opEditDraft, EditDraftArgs{OldText: "[12](val:stats.most)", NewText: "[… %](val:stats.most)", Note: "a sign in the link"})
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	ck = w.check()
	assert.Equal(t, "%", ck.Figures[0].Lost)
	assert.False(t, ck.Ready)
	require.Len(t, ck.Unmatched, 1)
	assert.Contains(t, ck.Unmatched[0], "[12](val:stats.most)%")
	out = a.send(opEditDraft, EditDraftArgs{OldText: "[… %](val:stats.most)", NewText: "[…](val:stats.most)%", Note: "the sign after it"})
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	ck = w.check()
	assert.Empty(t, ck.Figures[0].Lost)
	assert.True(t, ck.Ready)

	out = a.send(opEditDraft, EditDraftArgs{OldText: "10 + number", NewText: "20 + number", Note: "record"})
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	for range 20 {
		w.frame()
		time.Sleep(time.Millisecond)
	}
	assert.Equal(t, "stored", w.inst.pane.State().Reading, "a record changed, so its results are let go")
	assert.Empty(t, w.check().Figures)

	out = a.send(opEditDraft, EditDraftArgs{OldText: "20 + number", NewText: "10 + number", Note: "record back"})
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	w.until("the statements that were run drawn over their results", live)
	assert.Equal(t, asked, sent())
}

// What a figure's text loses is a word beside a place for the value: a
// stale value, a unit the format prints and a name standing for a name
// lose nothing.
func TestTheWordsAFigureLoses(t *testing.T) {
	for _, c := range []struct{ written, value, lost string }{
		{"… %", "45", "%"},
		{"45%", "45", "%"},
		{"… orders", "6000", "orders"},
		{"6000 orders", "6000", "orders"},
		{"about 45", "45", "about"},
		{"… revenue", "$916k", "revenue"},
		{"…", "45", ""},
		{"...", "45", ""},
		{"41", "12", ""},
		{"6,000", "6000", ""},
		{"-5", "3", ""},
		{"1e6", "1000000", ""},
		{"519.5 ms", "12.3 ms", ""},
		{"… ms", "12.3 ms", ""},
		{"$916k", "$1.2m", ""},
		{"2026-10-03", "2026-11-01", ""},
		{"emea", "apac", ""},
		{"the top region", "emea", ""},
	} {
		assert.Equal(t, c.lost, lostWords(c.written, c.value), "%q over %q", c.written, c.value)
	}
	assert.Equal(t, []string{"the figure val:stats.n: its text “… orders” holds “orders”, which the reader will not see, since the value 6000 replaces the whole text. Write it outside the link, as [6000](val:stats.n) orders"},
		figureProblems([]notebook.FigureValue{{Record: "stats", Column: "n", Written: "… orders", Value: "6000"}, {Record: "stats", Column: "m", Written: "… %", Problem: "no such column"}}))
}

// A format there is none of is said at the write, with the formats there
// are; list_formats describes them.
func TestAFormatThereIsNoneOfIsSaidAtTheWrite(t *testing.T) {
	inst, _ := mounted(t, nil)
	text := strings.Replace(draftText, "[41](val:stats.most)", "[41 %](val:stats.most \"gloss/percent\")", 1)
	wr, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: text})
	require.NoError(t, err)
	require.Len(t, wr.Problems, 1)
	assert.Contains(t, wr.Problems[0], "the figure stats.most asks for the format “gloss/percent”")
	assert.Contains(t, wr.Problems[0], "gloss/duration", "the formats there are, are named")
	assert.Contains(t, wr.Problems[0], "list_formats")

	wr, err = command[Written](t, inst, opEditDraft, EditDraftArgs{OldText: "gloss/percent", NewText: "gloss/duration;unit=parsec"})
	require.NoError(t, err)
	require.Len(t, wr.Problems, 1)
	assert.Contains(t, wr.Problems[0], "unit")

	wr, err = command[Written](t, inst, opEditDraft, EditDraftArgs{OldText: "gloss/duration;unit=parsec", NewText: "gloss/bytes"})
	require.NoError(t, err)
	assert.Empty(t, wr.Problems)

	fs, err := query[Formats](t, inst, opListFormats, nil)
	require.NoError(t, err)
	var duration *FormatInfo
	for i := range fs.Formats {
		if fs.Formats[i].Format == "gloss/duration" {
			duration = &fs.Formats[i]
		}
	}
	require.NotNil(t, duration)
	require.Len(t, duration.Params, 1)
	assert.Contains(t, duration.Params[0].Values, "ms")
	assert.Empty(t, formatProblem(strings.TrimSuffix(strings.SplitN(fs.InFigure, "\"", 3)[1], "\"")), "the example is one that binds")
	assert.NotEmpty(t, columnFormatProblem("share@gloss/percent"))
	assert.Empty(t, columnFormatProblem("who@example.com"), "a name with an @ and no slash declares nothing")
}

// check is an external read, as a coordinator's cite sends it.
func check(t *testing.T, inst *App, in CheckArgs) (out CheckResult, err error) {
	t.Helper()
	args, err := buscodec.Encode(in)
	require.NoError(t, err)
	raw, _, err := inst.Operations().Snapshot().ExternalRead(agent, opCheck, args)
	if err != nil {
		return out, err
	}
	out, dErr := buscodec.Decode[CheckResult](raw)
	require.NoError(t, dErr)
	return out, nil
}

// show_cell brings the Notebook tab to the front and settles once the pane
// drew the text scrolled to the cell and the scroll came to rest; before
// the tab was drawn it has not.
func TestShowCellScrollsTheNotebookTabAndSettlesAtRest(t *testing.T) {
	inst, _ := mounted(t, nil)
	_, err := command[struct{}](t, inst, opShowCell, ShowCellArgs{Cell: 0})
	assert.Equal(t, refuseEmpty, refusal(t, err).Reason)

	_, err = command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: draftText})
	require.NoError(t, err)
	_, err = settle[Written](t, inst, agent, opWriteDraft)
	require.NoError(t, err)
	cells, err := query[Cells](t, inst, opListCells, nil)
	require.NoError(t, err)
	last := int32(len(cells.Cells) - 1)
	for _, out := range []int32{-1, last + 1} {
		_, err = command[struct{}](t, inst, opShowCell, ShowCellArgs{Cell: out})
		assert.Contains(t, refusal(t, err).Reason, "0 to "+strconv.Itoa(int(last)))
	}
	assert.False(t, inst.pane.Scrolling(), "a refused call asks for no scroll")

	_, err = command[struct{}](t, inst, opShowView, ShowViewArgs{View: "source"})
	require.NoError(t, err)
	_, err = command[struct{}](t, inst, opShowCell, ShowCellArgs{Cell: last})
	require.NoError(t, err)
	assert.Equal(t, viewNotebook, inst.view, "the tab the cell is on comes to the front")
	assert.True(t, inst.poll(), "frames keep coming while the scroll is owed")
	settled, _, _ := inst.Operations().(app.OperationsAsyncI).SettleAsync(agent, opShowCell, nil)
	assert.False(t, settled, "the tab was not drawn yet")

	// The pane draws the text once its reading is prepared, and hands the
	// cell to the view then.
	asked := time.Now()
	deadline := asked.Add(20 * time.Second)
	for inst.pane.Scrolling() {
		require.True(t, time.Now().Before(deadline), "the scroll did not come to rest")
		inst.poll()
		frames(t, inst, 1)
		time.Sleep(2 * time.Millisecond)
	}
	assert.GreaterOrEqual(t, time.Since(asked), 300*time.Millisecond, "the scroll is given the time its animation takes")
	out, err := settle[CellInfo](t, inst, agent, opShowCell)
	require.NoError(t, err)
	assert.Equal(t, cells.Cells[last], out, "it answers with the cell, as list_cells describes it")
}

// A cell that cannot be drawn says which cell it is and, where it names a
// column its record lacks, the columns the record has.
func TestARefusedCellNamesItselfAndTheColumnsThereAre(t *testing.T) {
	inst, _ := mounted(t, nil)
	_, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: strings.Replace(draftText, "SELECT day AS x, orders FROM by_day", "SELECT day AS x, order_count FROM by_day", 1)})
	require.NoError(t, err)
	_, err = command[struct{}](t, inst, opRunLive, nil)
	require.NoError(t, err)
	out, err := settle[RunOutcome](t, inst, agent, opRunLive)
	require.NoError(t, err)
	require.Len(t, out.Refused, 1)
	assert.Contains(t, out.Refused[0], "cell 1, sql chart: ")
	assert.Contains(t, out.Refused[0], "no column order_count; it has day, orders")
}

// A claim about the notebook's results is checked against a record the
// last run computed: the run names itself, the value is read from what the
// window holds, and the server is not asked.
func TestACitedClaimIsCheckedAgainstARecord(t *testing.T) {
	inst, srv := mounted(t, nil)
	_, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: draftText})
	require.NoError(t, err)
	_, err = check(t, inst, CheckArgs{ResultId: 1, Statement: "SELECT most FROM stats"})
	assert.Contains(t, refusal(t, err).Reason, "run_live", "nothing was run")

	_, err = command[struct{}](t, inst, opRunLive, nil)
	require.NoError(t, err)
	ran, err := settle[RunOutcome](t, inst, agent, opRunLive)
	require.NoError(t, err)
	require.NotZero(t, ran.ResultId)
	recs, err := query[Records](t, inst, opDescribeRecords, nil)
	require.NoError(t, err)
	assert.Equal(t, ran.ResultId, recs.ResultId, "every read of the results names the run")
	srv.mu.Lock()
	asked := len(srv.sent)
	srv.mu.Unlock()

	got, err := check(t, inst, CheckArgs{ResultId: ran.ResultId, Statement: "SELECT most FROM stats"})
	require.NoError(t, err)
	assert.Equal(t, []string{"12"}, got.Cells)
	assert.Equal(t, []string{"most"}, got.Columns)
	assert.EqualValues(t, 1, got.Rows)
	assert.Equal(t, ran.ResultId, got.ResultId)
	assert.NotEmpty(t, got.StatementDigest)
	assert.NotEmpty(t, got.SourceDigest)
	srv.mu.Lock()
	assert.Len(t, srv.sent, asked, "the value is read from the results the window holds")
	srv.mu.Unlock()

	// A record of several rows is cited by the row a column names.
	got, err = check(t, inst, CheckArgs{ResultId: ran.ResultId, Statement: "SELECT orders FROM by_day WHERE orders = 12"})
	require.NoError(t, err)
	assert.Equal(t, []string{"12"}, got.Cells)

	for statement, why := range map[string]string{
		"SELECT max(orders) FROM by_day":              "compute anything else in a record",
		"SELECT orders FROM by_day":                   "WHERE column = value",
		"SELECT orders FROM by_day WHERE orders > 10": "column = constant",
		"SELECT orders FROM by_day WHERE orders = 99": "sample_record",
		"SELECT 1":                              "",
		"SELECT nope FROM stats":                "describe_records",
		"SELECT most FROM elsewhere":            "describe_records",
		"SELECT most, most AS again FROM stats": "2 columns",
	} {
		_, err = check(t, inst, CheckArgs{ResultId: ran.ResultId, Statement: statement})
		r := refusal(t, err)
		assert.Contains(t, r.Reason, why, statement)
	}
	_, err = check(t, inst, CheckArgs{ResultId: ran.ResultId + 7, Statement: "SELECT most FROM stats"})
	r := refusal(t, err)
	assert.True(t, r.Conflict, "a claim about another run is told which run is held")
	assert.Contains(t, r.Reason, "run "+strconv.FormatUint(ran.ResultId, 10))
}

// A statement that writes is not run: the pane's classification refuses
// it, and the settle carries why.
func TestARecordThatWritesIsNotRun(t *testing.T) {
	inst, srv := mounted(t, nil)
	text := "# T\n\n```sql\nINSERT INTO t SELECT 1\n```\n\n^r\n"
	_, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: text})
	require.NoError(t, err)
	_, err = command[struct{}](t, inst, opRunLive, nil)
	if err == nil {
		_, err = settle[RunOutcome](t, inst, agent, opRunLive)
	}
	require.Error(t, err)
	srv.mu.Lock()
	assert.Empty(t, srv.sent, "nothing reached the server")
	srv.mu.Unlock()
	ch, qErr := query[Check](t, inst, opCheckDraft, nil)
	require.NoError(t, qErr)
	assert.NotEmpty(t, ch.NotRun)
}

// An agent's run reaches the server, so its grant must list it; the
// person's own run is not asked.
func TestAnAgentsRunNeedsTheServerInItsGrant(t *testing.T) {
	inst, srv := mounted(t, nil)
	_, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: draftText})
	require.NoError(t, err)
	without := app.OperationCall{Writer: "task:t1", OnBehalfOf: &app.OnBehalfOf{Task: "t1", Destinations: []string{"clickhouse:other"}}}
	_, err = commandAs[struct{}](t, inst, without, opRunLive, nil)
	r := refusal(t, err)
	assert.Equal(t, []string{"clickhouse:db.test"}, r.Destinations)
	srv.mu.Lock()
	assert.Empty(t, srv.sent)
	srv.mu.Unlock()

	with := app.OperationCall{Writer: "task:t1", OnBehalfOf: &app.OnBehalfOf{Task: "t1", Destinations: []string{"clickhouse:db.test"}}}
	_, err = commandAs[struct{}](t, inst, with, opRunLive, nil)
	require.NoError(t, err)
	_, err = settle[RunOutcome](t, inst, with, opRunLive)
	require.NoError(t, err)
}

func TestRenameAndShowView(t *testing.T) {
	inst, _ := mounted(t, nil)
	_, err := command[struct{}](t, inst, opRenameDraft, RenameArgs{Name: "orders-by-day.md"})
	require.NoError(t, err)
	assert.Equal(t, "orders-by-day", inst.d.name)
	for _, bad := range []string{"", "Orders", "a b", "-a", strings.Repeat("a", 65)} {
		_, err = command[struct{}](t, inst, opRenameDraft, RenameArgs{Name: bad})
		assert.Error(t, err, bad)
	}
	_, err = command[struct{}](t, inst, opShowView, ShowViewArgs{View: "revisions"})
	require.NoError(t, err)
	assert.Equal(t, viewRevisions, inst.view)
	assert.True(t, inst.raise)
	_, err = command[struct{}](t, inst, opShowView, ShowViewArgs{View: "sideways"})
	require.Error(t, err)
}

// openBus answers the window host's open request and keeps what was asked.
type openBus struct {
	mu     sync.Mutex
	got    []launchrequest.LaunchRequest
	reason string
}

func (inst *openBus) Publish(string, []byte) error { return nil }
func (inst *openBus) Subscribe(string, app.MsgHandlerFunc) (func(), error) {
	return func() {}, nil
}
func (inst *openBus) Request(_ context.Context, subject string, payload []byte) ([]byte, error) {
	if subject != windowopen.OpenSubject {
		return nil, errors.New("unexpected subject " + subject)
	}
	req, err := buscodec.Decode[launchrequest.LaunchRequest](payload)
	if err != nil {
		return nil, err
	}
	inst.mu.Lock()
	inst.got = append(inst.got, req)
	reason := inst.reason
	inst.mu.Unlock()
	return buscodec.Encode(launchreply.LaunchReply{WindowKey: 7, Reason: reason})
}

func waitIdle(t *testing.T, inst *App) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		inst.mu.Lock()
		busy := inst.busy
		inst.mu.Unlock()
		if !busy {
			return
		}
		require.True(t, time.Now().Before(deadline))
		time.Sleep(time.Millisecond)
	}
}

// The hand-over asks the window host for a notebook window on the draft's
// text under its name; the creator stores nothing itself.
func TestOpenInNotebookHandsTheTextOver(t *testing.T) {
	inst, _ := mounted(t, nil)
	_, err := command[struct{}](t, inst, opOpenInNotebook, nil)
	assert.Contains(t, refusal(t, err).Reason, "empty")
	_, err = command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: draftText})
	require.NoError(t, err)
	_, err = command[struct{}](t, inst, opRenameDraft, RenameArgs{Name: "orders"})
	require.NoError(t, err)
	inst.bus = nil
	_, err = command[struct{}](t, inst, opOpenInNotebook, nil)
	assert.Contains(t, refusal(t, err).Reason, "no bus")

	bus := &openBus{}
	inst.bus = bus
	_, err = command[struct{}](t, inst, opOpenInNotebook, nil)
	require.NoError(t, err)
	waitIdle(t, inst)
	require.Len(t, bus.got, 1)
	assert.Equal(t, string(nblaunch.AppId), bus.got[0].TargetAppId)
	assert.Equal(t, nblaunch.Kind, bus.got[0].ConfigKind)
	cfg, err := buscodec.Decode[nblaunch.NotebookLaunch](bus.got[0].Config)
	require.NoError(t, err)
	assert.Equal(t, draftText, cfg.Text)
	assert.Equal(t, "orders.md", cfg.Name)
	assert.Contains(t, inst.handoverNote(), "revision 1")

	bus.reason = "no such app"
	_, err = command[struct{}](t, inst, opOpenInNotebook, nil)
	require.NoError(t, err)
	waitIdle(t, inst)
	assert.False(t, inst.problems.Snapshot().Empty(), "a refused hand-over is on the board")
	assert.Empty(t, inst.handoverNote())
}

// A closed window keeps the draft, its name and its revisions, and a
// window opened on what it kept goes on where it stopped.
func TestTheWorkingsetBringsTheDraftBack(t *testing.T) {
	inst, _ := mounted(t, nil)
	cfg, dirty, err := inst.ComposeWorkingset()
	require.NoError(t, err)
	assert.False(t, dirty, "an untouched window keeps nothing")
	assert.Nil(t, cfg)
	_, err = command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: "# One\n", Note: "first"})
	require.NoError(t, err)
	_, err = command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: draftText, Note: "the report"})
	require.NoError(t, err)
	_, err = command[struct{}](t, inst, opRenameDraft, RenameArgs{Name: "orders"})
	require.NoError(t, err)
	cfg, dirty, err = inst.ComposeWorkingset()
	require.NoError(t, err)
	require.True(t, dirty)

	again, _ := mounted(t, func(mc *app.StaticMountContext) { mc.SetLaunchConfig(cfg) })
	d, err := query[Draft](t, again, opGetDraft, nil)
	require.NoError(t, err)
	assert.Equal(t, "orders", d.Name)
	assert.Equal(t, draftText, d.Text)
	assert.EqualValues(t, 2, d.Head, "the head keeps its number")
	revs, err := query[Revisions](t, again, opListRevisions, nil)
	require.NoError(t, err)
	require.Len(t, revs.Revisions, 2)
	assert.Equal(t, "first", revs.Revisions[1].Note)
	_, dirty, err = again.ComposeWorkingset()
	require.NoError(t, err)
	assert.False(t, dirty, "opened and not changed")
	w, err := command[Written](t, again, opWriteDraft, WriteDraftArgs{Text: "# Next\n"})
	require.NoError(t, err)
	assert.EqualValues(t, 3, w.Revision)
}

// A launch config that does not decode, or holds what a draft cannot, fails
// the mount; an empty draft is never shown in its place.
func TestABadLaunchConfigFailsTheMount(t *testing.T) {
	t.Cleanup(egui2test.Install())
	for name, cfg := range map[string]launchcfg.NotebookDraft{
		"history that is not JSON":  {Text: "# x\n", History: "{"},
		"history out of order":      {Text: "# x\n", History: `[{"n":2,"text":"a","atMs":1},{"n":1,"text":"b","atMs":2}]`},
		"a name that is not a slug": {Text: "# x\n", Name: "Two Words"},
		"a text over the bound":     {Text: strings.Repeat("a", draftMaxBytes+1)},
	} {
		raw, err := buscodec.Encode(cfg)
		require.NoError(t, err)
		inst := newApp()
		mc := apptest.MountContext(t, AppId)
		mc.SetLaunchConfig(raw)
		assert.Error(t, inst.Mount(mc), name)
	}
	inst := newApp()
	mc := apptest.MountContext(t, AppId)
	mc.SetLaunchConfig([]byte{0xff, 0x00})
	assert.Error(t, inst.Mount(mc))
}

// engineWindow is a mounted window served by a host engine; frame runs one
// host frame (windowhost's order: begin, command stage, snapshot, the
// app's frame, end). task is one caller: it keeps the revisions it last
// saw, as a coordinator does for its model.
type engineWindow struct {
	t    *testing.T
	inst *App
	srv  *server
	eng  *opengine.Engine
	n    int
}

type task struct {
	w       *engineWindow
	writer  string
	expects map[string]uint64
}

func newEngineWindow(t *testing.T) (w *engineWindow) {
	inst, srv := mounted(t, nil)
	w = &engineWindow{t: t, inst: inst, srv: srv, eng: opengine.New(t.Context(), ops.Catalog(), inst.Operations())}
	// A task works in the window, so each frame's snapshot holds a view.
	w.eng.SetAttached(true)
	w.frame()
	return
}

func (inst *engineWindow) frame() {
	inst.eng.BeginFrame()
	inst.eng.ApplyQueued()
	inst.eng.TakeSnapshot()
	inst.inst.poll()
	inst.inst.mirrorPhase()
	inst.eng.EndFrame()
}

func (inst *engineWindow) task(id string) *task {
	return &task{w: inst, writer: "task:" + id, expects: map[string]uint64{}}
}

// read is a query of the task's: it has then seen the resources the query
// reads.
func (inst *task) read(op string) {
	inst.w.t.Helper()
	spec, ok := ops.Catalog().Lookup(op)
	require.True(inst.w.t, ok, op)
	revs := inst.w.eng.Revisions()
	for _, r := range spec.Reads {
		inst.expects[r] = revs[r]
	}
}

// send submits a command and runs frames until it is no longer under way.
func (inst *task) send(op string, in any) (out opwire.Outcome) {
	t := inst.w.t
	t.Helper()
	if in == nil {
		in = struct{}{}
	}
	args, err := buscodec.Encode(in)
	require.NoError(t, err)
	inst.w.n++
	id := "c" + strconv.Itoa(inst.w.n)
	inst.w.eng.Submit(t.Context(), op, opwire.CallRequest{CallId: id, Args: args, Writer: inst.writer, Expects: maps.Clone(inst.expects)})
	deadline := time.Now().Add(20 * time.Second)
	for {
		inst.w.frame()
		var ok bool
		out, ok = inst.w.eng.Status(id)
		require.True(t, ok)
		if out.Phase != opwire.PhaseAccepted && out.Phase != opwire.PhaseRunning {
			break
		}
		require.True(t, time.Now().Before(deadline), "%s did not end in time", op)
		time.Sleep(2 * time.Millisecond)
	}
	// What a command wrote, its writer has seen.
	if done(out) {
		for r, rev := range out.Revisions {
			inst.expects[r] = rev
		}
	}
	return
}

// done says a command went through: applied, drawn, or its work completed.
func done(out opwire.Outcome) bool {
	return out.Phase == opwire.PhaseApplied || out.Phase == opwire.PhaseRendered || out.Phase == opwire.PhaseCompleted
}

// The host's check on what a command writes is the draft's concurrency
// rule: a writer that read an earlier draft is told so, and one that never
// read it is told to. A write to the text is also the writer's change to
// the reading, so the run that follows it is not refused, and the change
// is not taken for the person's.
func TestTheHostHoldsAWriteToWhatItsWriterRead(t *testing.T) {
	w := newEngineWindow(t)
	a, b := w.task("a"), w.task("b")

	out := a.send(opWriteDraft, WriteDraftArgs{Text: draftText})
	assert.Equal(t, opwire.PhaseConflict, out.Phase)
	assert.Contains(t, out.Reason, "read first")

	a.read(opGetDraft)
	b.read(opGetDraft)
	out = a.send(opWriteDraft, WriteDraftArgs{Text: draftText, Note: "a's"})
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	assert.Equal(t, "task:a", w.eng.Writer(resDraft))

	out = b.send(opEditDraft, EditDraftArgs{OldText: "busiest", NewText: "best"})
	assert.Equal(t, opwire.PhaseConflict, out.Phase, "b read the draft before a wrote it")
	assert.Contains(t, out.Reason, "draft moved since it was read")
	head, _ := w.inst.d.head()
	assert.Equal(t, 1, head)

	// A run, then a write: the write lets the live reading go, as a's own
	// change, and a's next run is not held to the reading a last saw.
	out = a.send(opRunLive, nil)
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	assert.Equal(t, "live", w.inst.pane.State().Reading)
	// A query sent on the settlement, before another frame, reads a view
	// that holds the run: the run settles a frame after it landed.
	q := w.eng.Submit(t.Context(), opDescribeRecords, opwire.CallRequest{CallId: "q1", Writer: a.writer})
	require.Equal(t, opwire.PhaseCompleted, q.Phase, q.Reason)
	out = a.send(opEditDraft, EditDraftArgs{OldText: "10 + number", NewText: "20 + number"})
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	assert.Equal(t, "stored", w.inst.pane.State().Reading)
	assert.Equal(t, "task:a", w.eng.Writer(resReading), "the reading went with a's write, not by the person's hand")
	out = a.send(opRunLive, nil)
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)

	// b reads again and writes; a revert names its revision and is not
	// held to what b read.
	b.read(opGetDraft)
	out = b.send(opInsertCell, InsertCellArgs{Kind: "prose", Text: "A closing remark."})
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	out = a.send(opRevertDraft, RevertArgs{Revision: 1})
	require.True(t, done(out), "%s %s", out.Phase, out.Reason)
	_, text := w.inst.d.head()
	assert.Equal(t, draftText, text)
}

// saveBus answers the host's save dialog and keeps what was written.
type saveBus struct {
	mu    sync.Mutex
	asked []string
	wrote [][]byte
}

func (inst *saveBus) Publish(string, []byte) error { return nil }
func (inst *saveBus) Subscribe(string, app.MsgHandlerFunc) (func(), error) {
	return func() {}, nil
}
func (inst *saveBus) Request(_ context.Context, subject string, payload []byte) ([]byte, error) {
	const handle = "runtime.fs.handle.h1"
	inst.mu.Lock()
	defer inst.mu.Unlock()
	switch subject {
	case fsbroker.SubjectDialogWrite:
		req, err := fsbroker.UnmarshalDialogRequest(payload)
		if err != nil {
			return nil, err
		}
		inst.asked = append(inst.asked, req.SuggestedName)
		return fsbroker.MarshalDialogReply(fsbroker.DialogReply{Granted: true, HandleSubjectPrefix: handle})
	case handle + ".write":
		inst.wrote = append(inst.wrote, bytes.Clone(payload))
		return fsbroker.MarshalDialogReply(fsbroker.DialogReply{Granted: true})
	}
	return nil, errors.New("unexpected subject " + subject)
}

func (inst *saveBus) last() (asked string, wrote []byte) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if len(inst.asked) > 0 {
		asked = inst.asked[len(inst.asked)-1]
	}
	if len(inst.wrote) > 0 {
		wrote = inst.wrote[len(inst.wrote)-1]
	}
	return
}

// The Notebook menu writes the draft under its name: the text at any time,
// the file with results once the records ran on it, and the page from a
// tab of its own. The outcome is the status row's note.
func TestTheNotebookMenuExportsTheDraft(t *testing.T) {
	t.Cleanup(egui2test.Install())
	srv := &server{t: t}
	inst := newApp()
	inst.run = srv.run
	inst.destination = func() string { return "clickhouse:db.test" }
	bus := &saveBus{}
	cancel := make(chan struct{})
	mc := app.NewStaticMountContext(AppId, zerolog.Nop(), nil, bus, cancel)
	scope := lifetime.New(nil)
	mc.SetLifetime(scope)
	t.Cleanup(func() {
		close(cancel)
		scope.Retire()
		scope.Abandon()
	})
	require.NoError(t, inst.Mount(mc))
	t.Cleanup(func() { _ = inst.Unmount(mc) })
	var _ app.MenuBarAppI = inst

	_, err := command[Written](t, inst, opWriteDraft, WriteDraftArgs{Text: draftText})
	require.NoError(t, err)
	_, err = command[struct{}](t, inst, opRenameDraft, RenameArgs{Name: "orders"})
	require.NoError(t, err)
	ex := inst.pane.Exports()

	// until draws frames, with the menu bar, until the status row's note
	// holds want.
	until := func(want string) {
		t.Helper()
		fc := apptest.FrameContext(t, AppId)
		deadline := time.Now().Add(30 * time.Second)
		for !strings.Contains(inst.handoverNote(), want) {
			require.True(t, time.Now().Before(deadline), "the note never held %q; it is %q", want, inst.handoverNote())
			c.CurrentApplicationState.StateManager.ScriptReset()
			for range c.IdScope(inst.ids.PrepareHighEntropy(0x5e5e5e5e5e5e5e5e)) {
				app.RenderMenuBar(inst, fc)
				require.NoError(t, inst.Frame(fc))
			}
			time.Sleep(2 * time.Millisecond)
		}
	}

	require.NoError(t, ex.ExportText(inst.d.name))
	until("exported the text to orders.md")
	asked, wrote := bus.last()
	assert.Equal(t, "orders.md", asked)
	assert.Equal(t, draftText, string(wrote))

	// The records were not run: a file with results has none to hold.
	err = ex.ExportFile(inst.d.name)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not run")

	call := app.OperationCall{Writer: "person"}
	raw, err := buscodec.Encode(struct{}{})
	require.NoError(t, err)
	_, err = inst.Operations().ApplyCommand(call, opRunLive, raw)
	require.NoError(t, err)
	_, err = settle[RunOutcome](t, inst, call, opRunLive)
	require.NoError(t, err)
	require.NoError(t, ex.ExportFile(inst.d.name))
	until("exported orders.md with the results of 2 records to orders.lading.arrow")
	asked, wrote = bus.last()
	assert.Equal(t, "orders.lading.arrow", asked)
	assert.True(t, bytes.HasPrefix(wrote, []byte("ARROW1")), "an Arrow file, as a dump is")
	assert.True(t, inst.problems.Snapshot().Empty())

	// The page is a tab that opens on the same results and closes.
	ex.ShowPage(inst.d.name)
	frames(t, inst, 3)
	assert.True(t, ex.PageShown())
	ex.ClosePage()
	frames(t, inst, 2)
	assert.False(t, ex.PageShown())

	// A write to a record lets the results go with the live reading.
	_, err = command[Written](t, inst, opEditDraft, EditDraftArgs{OldText: "10 + number", NewText: "20 + number"})
	require.NoError(t, err)
	frames(t, inst, 5)
	require.Error(t, ex.ExportFile(inst.d.name))
}
