package notebook

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

var anAgent = writer{by: "task:7", agent: true}

const sheetText = "# Title\n\nFirst words.\n\n```sql\nSELECT 1 AS n\n```\n\n^base\n\nMiddle.\n\n```sql\nSELECT n FROM base\n```\n\n^top\n\nLast.\n"

func newSheet(t *testing.T, text string) *sheet {
	t.Helper()
	s := &sheet{}
	require.NoError(t, s.load("t", text, ""))
	return s
}

// replaced is the sheet's text with old written as with.
func replaced(t *testing.T, s *sheet, old string, with string) string {
	t.Helper()
	require.Equal(t, 1, strings.Count(s.text(), old), "%q in the text", old)
	return strings.Replace(s.text(), old, with, 1)
}

func mustWrite(t *testing.T, s *sheet, w writer, old string, with string) {
	t.Helper()
	changed, err := s.write(w, replaced(t, s, old, with), "")
	require.NoError(t, err)
	require.True(t, changed)
	require.Len(t, s.keys, len(s.nb.Cells))
	seen := make(map[uint64]bool)
	for _, k := range s.keys {
		require.NotZero(t, k)
		require.False(t, seen[k], "an identity is used once")
		seen[k] = true
	}
}

func TestAWriteKeepsTheOtherCellsIdentities(t *testing.T) {
	s := newSheet(t, sheetText)
	require.Len(t, s.keys, 5)
	was := slices.Clone(s.keys)

	mustWrite(t, s, anAgent, "Middle.", "Middle, changed.")
	assert.Equal(t, was, s.keys, "a cell written anew in its place is the same cell")

	mustWrite(t, s, anAgent, "Middle, changed.\n", "Middle, changed.\n\n```sql\nSELECT 2 AS m\n```\n\n^extra\n")
	assert.Len(t, s.keys, 6)
	assert.Equal(t, was[:3], s.keys[:3])
	assert.Equal(t, was[3:], s.keys[4:])

	// Two changes apart from each other leave what is between them alone.
	text := strings.Replace(replaced(t, s, "First words.", "Other words."), "Last.", "The end.", 1)
	_, err := s.write(anAgent, text, "")
	require.NoError(t, err)
	assert.Equal(t, was[0], s.keys[0])
	assert.Equal(t, was[4], s.keys[5])
}

func TestAQueryKeepsItsIdentityByName(t *testing.T) {
	s := newSheet(t, sheetText)
	base := s.keys[1]
	// Text before it is gone and its statement is another.
	text := strings.Replace(replaced(t, s, "# Title\n\nFirst words.\n\n", ""), "SELECT 1 AS n", "SELECT 3 AS n", 1)
	_, err := s.write(thePerson, text, "")
	require.NoError(t, err)
	assert.Equal(t, base, s.keys[0])
}

// The cell the person has open is theirs; every other is the agent's to
// write meanwhile (ADR-0433 SD3).
func TestAnAgentIsTurnedAwayFromTheOpenCellAlone(t *testing.T) {
	s := newSheet(t, sheetText)
	s.setOpen(s.keys[1])
	before := s.text()

	_, err := s.write(anAgent, replaced(t, s, "SELECT 1 AS n", "SELECT 2 AS n"), "")
	var open *openCellError
	require.ErrorAs(t, err, &open)
	assert.Contains(t, err.Error(), "the query base")
	assert.Equal(t, before, s.text())
	assert.Equal(t, "task:7", s.turned[s.keys[1]].by)
	assert.Empty(t, s.marks)

	mustWrite(t, s, anAgent, "Middle.", "Middle, changed.")
	assert.Len(t, s.marks, 1)

	_, err = s.write(thePerson, replaced(t, s, "SELECT 1 AS n", "SELECT 5 AS n"), "")
	require.NoError(t, err, "the person writes the cell they have")

	s.setOpen(0)
	assert.Len(t, s.turned, 1, "it is still said after the cell is closed")
	s.setOpen(s.keys[1])
	assert.Empty(t, s.turned)
}

// Text written right beside an open text cell would join it.
func TestTextBesideTheOpenTextIsTurnedAway(t *testing.T) {
	s := newSheet(t, sheetText)
	s.setOpen(s.keys[0])
	text, err := mdnotebook.InsertCell(s.nb, 1, mdnotebook.CellSpec{Kind: mdnotebook.CellKindProse, Text: "More."})
	require.NoError(t, err)
	_, err = s.write(anAgent, string(text), "")
	var open *openCellError
	require.ErrorAs(t, err, &open)
}

func TestAnAgentsChangeIsMarkedUntilItIsSettled(t *testing.T) {
	s := newSheet(t, sheetText)
	original := s.text()
	mustWrite(t, s, anAgent, "SELECT 1 AS n", "SELECT 2 AS n")
	mustWrite(t, s, anAgent, "SELECT 2 AS n", "SELECT 3 AS n")
	require.Len(t, s.marks, 1, "two changes of one cell are one mark")
	m := s.marks[0]
	assert.Equal(t, s.keys[1], m.cell())
	assert.Contains(t, joined(m.old), "SELECT 1 AS n", "over what the person last settled")

	require.NoError(t, s.revert(m.id))
	assert.Equal(t, original, s.text())
	assert.Empty(t, s.marks)
	revs := s.draft.Revs
	assert.Equal(t, nbdraft.SourceRevert, revs[len(revs)-1].Source)
	assert.Equal(t, []string{"the query base"}, revs[len(revs)-1].Cells)

	mustWrite(t, s, anAgent, "SELECT 1 AS n", "SELECT 2 AS n")
	mustWrite(t, s, thePerson, "SELECT 2 AS n", "SELECT 2 AS n, 0 AS m")
	assert.Empty(t, s.marks, "an edit of the cell settles it")

	mustWrite(t, s, anAgent, "Middle.", "Middle, changed.")
	mustWrite(t, s, anAgent, "Middle, changed.", "Middle.")
	assert.Empty(t, s.marks, "a change the agent took back is none")
}

func TestARemovedCellIsPutBackWhereItStood(t *testing.T) {
	s := newSheet(t, sheetText)
	original, base := s.text(), s.keys[1]
	text, err := mdnotebook.RemoveCell(s.nb, 3)
	require.NoError(t, err)
	_, err = s.write(anAgent, string(text), "")
	require.NoError(t, err)
	require.NotEmpty(t, s.marks)
	for _, m := range s.marksInOrder() {
		require.NoError(t, s.revert(m.id))
	}
	assert.Equal(t, original, s.text())
	assert.Equal(t, base, s.keys[1])
	require.Len(t, s.nb.Cells, 5)
}

func TestAnInsertedCellIsTakenOut(t *testing.T) {
	s := newSheet(t, sheetText)
	original := s.text()
	text, err := mdnotebook.InsertCell(s.nb, 1, mdnotebook.CellSpec{Kind: mdnotebook.CellKindPresentation, Renderer: "table", Text: "SELECT n FROM base"})
	require.NoError(t, err)
	_, err = s.write(anAgent, string(text), "")
	require.NoError(t, err)
	require.Len(t, s.marks, 1)
	assert.Empty(t, s.marks[0].old)
	require.NoError(t, s.revert(s.marks[0].id))
	assert.Equal(t, original, s.text())
}

// Undo is the person's: it passes over what an agent wrote elsewhere, and
// says so when the agent wrote over the very cell (ADR-0433 SD6).
func TestUndoTakesBackThePersonsChangeOnly(t *testing.T) {
	s := newSheet(t, sheetText)
	mustWrite(t, s, thePerson, "SELECT 1 AS n", "SELECT 2 AS n")
	mustWrite(t, s, anAgent, "Last.", "The end.")

	did, err := s.undo()
	require.NoError(t, err)
	require.True(t, did)
	assert.Contains(t, s.text(), "SELECT 1 AS n")
	assert.Contains(t, s.text(), "The end.", "the agent's change stays")
	assert.Len(t, s.marks, 1)

	did, err = s.undo()
	require.NoError(t, err)
	assert.False(t, did)

	did, err = s.redo()
	require.NoError(t, err)
	require.True(t, did)
	assert.Contains(t, s.text(), "SELECT 2 AS n")

	mustWrite(t, s, anAgent, "SELECT 2 AS n", "SELECT 9 AS n")
	_, err = s.undo()
	var since *takenBackError
	require.ErrorAs(t, err, &since)
	assert.Contains(t, since.now, "SELECT 9 AS n")
	assert.Contains(t, since.was, "SELECT 1 AS n")
	assert.Contains(t, s.text(), "SELECT 9 AS n")
	s.forgetUndo()
	did, err = s.undo()
	require.NoError(t, err)
	assert.False(t, did)
}

func TestUndoGoesBackThroughRemovedCells(t *testing.T) {
	s := newSheet(t, sheetText)
	texts := []string{s.text()}
	mustWrite(t, s, thePerson, "SELECT 1 AS n", "SELECT 2 AS n")
	texts = append(texts, s.text())
	text, err := mdnotebook.RemoveCell(s.nb, 1)
	require.NoError(t, err)
	_, err = s.write(thePerson, string(text), "")
	require.NoError(t, err)
	texts = append(texts, s.text())
	for _, want := range []int{1, 0} {
		did, uErr := s.undo()
		require.NoError(t, uErr)
		require.True(t, did)
		assert.Equal(t, texts[want], s.text())
	}
	for _, want := range []int{1, 2} {
		did, rErr := s.redo()
		require.NoError(t, rErr)
		require.True(t, did)
		assert.Equal(t, texts[want], s.text())
	}
}

func TestATextThatIsNoNotebookIsRefused(t *testing.T) {
	s := newSheet(t, sheetText)
	_, err := s.write(anAgent, "---\nnotebook: [\n---\n\nText\n", "")
	require.Error(t, err)
	var open *openCellError
	assert.False(t, errors.As(err, &open))
	assert.Equal(t, sheetText, s.text())
}

// The comparison of two texts grows with the cells that differ, not with the
// notebook.
func BenchmarkSheetWrite(b *testing.B) {
	for _, n := range []int{40, 400} {
		b.Run(strings.Repeat("x", n/40), func(b *testing.B) {
			text := strings.Repeat("Words here.\n\n```sql table\nSELECT n FROM base\n```\n\n", n) + "End.\n"
			s := &sheet{}
			require.NoError(b, s.load("t", text, ""))
			i := 0
			for b.Loop() {
				i++
				next := strings.Replace(text, "Words here.", "Words here "+strings.Repeat("!", 1+i%2), 1)
				if _, err := s.write(anAgent, next, ""); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
