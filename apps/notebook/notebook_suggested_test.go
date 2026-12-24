package notebook

import (
	"slices"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/suggestions"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/linediff"
)

// suggester stands in for the dispatcher: what it holds, what the window said
// it shows, and what the person answered.
type suggester struct {
	list     []suggestions.Change
	drawn    []string
	answered map[string]bool
}

func (inst *suggester) SuggestionsIn(uint64) []suggestions.Change { return slices.Clone(inst.list) }

func (inst *suggester) SuggestionsDrawn(_ uint64, ids []string) { inst.drawn = ids }

func (inst *suggester) AnswerSuggestion(_ uint64, id string, accept bool) bool {
	if inst.answered == nil {
		inst.answered = map[string]bool{}
	}
	inst.answered[id] = accept
	return true
}

// suggest has the task of the tests' commands suggest a call.
func (inst *suggester) suggest(t *testing.T, id string, op string, args any) {
	t.Helper()
	raw, err := buscodec.Encode(args)
	require.NoError(t, err)
	inst.list = append(inst.list, suggestions.Change{Id: id, Operation: op, Args: raw, Who: "Chat", Writer: "task:t"})
}

func suggestedOpen(t *testing.T) (inst *App, h app.OperationsHandlerI, src *suggester) {
	t.Helper()
	inst, h = minimalOpen(t)
	src = &suggester{}
	host := &suggestions.Host{}
	mc := app.NewStaticMountContext("test", zerolog.Nop(), nil, nil, nil)
	mc.SetInstanceKey(7)
	mc.SetMountValue(suggestions.MountKey{}, host)
	inst.suggestedTo = suggestions.Attach(mc)
	require.NotNil(t, inst.suggestedTo)
	suggestedFrame(t, inst) // before the host has its dispatcher
	host.SetSource(src)
	return
}

func suggestedFrame(t *testing.T, inst *App) {
	t.Helper()
	require.NoError(t, inst.Frame(app.NewStaticFrameContext(nil)))
	c.CurrentApplicationState.StateManager.ScriptReset()
}

// A suggested cell write is worked out against the text on hand and drawn at
// its cell; what the window does not draw is left to the host.
func TestASuggestedWriteIsDrawnAtItsCell(t *testing.T) {
	inst, h, src := suggestedOpen(t)
	st := inst.cells
	totals := recordNamed(t, cellsOf(t, h), "totals")
	readings := recordNamed(t, cellsOf(t, h), "readings")
	src.suggest(t, "replace", opReplaceCell, ReplaceCellArgs{Cell: totals.Cell, Was: totals.Hash, Kind: "record", Name: "totals", Text: "SELECT 1 AS hours, 2.0 AS mean_ms", Note: "fixed totals"})
	src.suggest(t, "insert", opInsertCell, InsertCellArgs{Before: &readings.Cell, BeforeWas: readings.Hash, Kind: "prose", Text: "Said first."})
	src.suggest(t, "append", opInsertCell, InsertCellArgs{Kind: "prose", Text: "Said last."})
	src.suggest(t, "gone", opRemoveCell, RemoveCellArgs{Cell: 0, Was: "00000000"})
	src.suggest(t, "other", opNewNotebook, struct{}{})
	before := string(inst.doc.text)
	suggestedFrame(t, inst)

	assert.Equal(t, []string{"replace", "insert", "append", "gone"}, src.drawn, "the host asks about the last")
	require.Len(t, st.suggested, 4)
	by := map[string]*suggestedChange{}
	for _, s := range st.suggested {
		by[s.Id] = s
	}
	assert.Equal(t, st.keys[totals.Cell], by["replace"].at)
	assert.False(t, by["replace"].above)
	assert.Equal(t, "fixed totals", by["replace"].note)
	var changed []string
	for _, l := range by["replace"].diff {
		if l.Op == linediff.OpAdd || l.Op == linediff.OpDel {
			changed = append(changed, l.Text)
		}
	}
	assert.Len(t, changed, 2, "the statement alone: %v", changed)
	assert.Empty(t, by["replace"].why)
	assert.Zero(t, by["append"].at)
	assert.NotEmpty(t, by["insert"].diff)
	assert.Contains(t, by["gone"].why, "changed or removed")
	assert.Equal(t, before, string(inst.doc.text), "nothing is written before the answer")
	assert.Empty(t, st.marks)

	// The person changes the cell: the suggestion no longer fits, one for
	// another cell does.
	openAt(st, int(totals.Cell))
	st.buf = "SELECT 5 AS hours, 6.0 AS mean_ms"
	require.True(t, st.closeCell())
	suggestedFrame(t, inst)
	assert.Contains(t, by["replace"].why, "changed or removed")
	assert.Empty(t, by["append"].why)
}

// An accepted write needs no Keep, and the person's undo takes it back. One
// nobody accepted is marked as before.
func TestAnAcceptedWriteIsThePersonsToUndo(t *testing.T) {
	inst, h, src := suggestedOpen(t)
	totals := recordNamed(t, cellsOf(t, h), "totals")
	write := ReplaceCellArgs{Cell: totals.Cell, Was: totals.Hash, Kind: "record", Name: "totals", Text: "SELECT 1 AS hours, 2.0 AS mean_ms"}
	src.suggest(t, "one", opReplaceCell, ReplaceCellArgs{Cell: totals.Cell, Was: totals.Hash, Kind: "record", Name: "totals", Text: write.Text})
	suggestedFrame(t, inst)
	before := string(inst.doc.text)

	inst.answerSuggested("one", true)
	require.Equal(t, map[string]bool{"one": true}, src.answered)
	src.list[0].State = suggestions.StateRunning
	suggestedFrame(t, inst)
	assert.Empty(t, src.drawn)
	require.NoError(t, command(t, h, opReplaceCell, write))
	assert.Contains(t, string(inst.doc.text), write.Text)
	assert.Empty(t, inst.cells.marks)
	require.Len(t, inst.cells.undone, 1)

	src.list[0].State = suggestions.StateApplied
	suggestedFrame(t, inst)
	assert.Contains(t, inst.note, "Accepted")
	src.list = nil
	inst.cells.step(false)
	assert.Equal(t, before, string(inst.doc.text))

	suggestedFrame(t, inst)
	require.NoError(t, command(t, h, opReplaceCell, write))
	assert.Len(t, inst.cells.marks, 1)
}

// Accepting a change to the open cell closes it with what was typed; that
// changed the cell, so the suggestion is not sent.
func TestAcceptingOverTheOpenCell(t *testing.T) {
	inst, h, src := suggestedOpen(t)
	st := inst.cells
	totals := recordNamed(t, cellsOf(t, h), "totals")
	args := ReplaceCellArgs{Cell: totals.Cell, Was: totals.Hash, Kind: "record", Name: "totals", Text: "SELECT 1 AS hours, 2.0 AS mean_ms"}
	src.suggest(t, "one", opReplaceCell, args)
	openAt(st, int(totals.Cell))
	suggestedFrame(t, inst)

	st.buf = "SELECT 5 AS hours, 6.0 AS mean_ms"
	inst.answerSuggested("one", true)
	assert.Empty(t, src.answered)
	assert.Zero(t, st.openKey())
	assert.Contains(t, string(inst.doc.text), "SELECT 5 AS hours")
	assert.Contains(t, inst.note, "Not applied")

	inst.answerSuggested("one", false)
	assert.Equal(t, map[string]bool{"one": false}, src.answered)
}

// A whole text held to a revision that moved cannot be accepted.
func TestAStaleWholeTextIsNotAccepted(t *testing.T) {
	inst, _, src := suggestedOpen(t)
	src.suggest(t, "all", opWriteDraft, nbdraft.WriteDraftArgs{Text: "# Other\n\nText.\n"})
	src.list[0].Stale = true
	suggestedFrame(t, inst)
	require.Len(t, inst.cells.suggested, 1)
	assert.Contains(t, inst.cells.suggested[0].why, "changed since")
	src.list[0].Stale = false
	suggestedFrame(t, inst)
	assert.Empty(t, inst.cells.suggested[0].why)
}

// An edit of the text is worked out as edit_draft makes it.
func TestSuggestedEditOfTheDraft(t *testing.T) {
	inst, _, src := suggestedOpen(t)
	src.suggest(t, "edit", opEditDraft, nbdraft.EditDraftArgs{OldText: "numbers(24)", NewText: "numbers(12)"})
	suggestedFrame(t, inst)
	require.Len(t, inst.cells.suggested, 1)
	s := inst.cells.suggested[0]
	assert.Empty(t, s.why)
	text, _, drawn, err := inst.nextText(opEditDraft, s.Args)
	require.NoError(t, err)
	assert.True(t, drawn)
	want, err := nbdraft.EditAll(inst.cells.sheet.text(), nbdraft.EditDraftArgs{OldText: "numbers(24)", NewText: "numbers(12)"})
	require.NoError(t, err)
	assert.Equal(t, want, text)
}
