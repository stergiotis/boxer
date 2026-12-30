package notebook

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

func editingOf(t testing.TB, name string) (ed *cellStack) {
	t.Cleanup(egui2test.Install())
	nb, records, err := cellEditingText(name)
	require.NoError(t, err)
	ed = newCellStack(c.NewWidgetIdStack(), nil)
	t.Cleanup(ed.close)
	ed.showWith(nb, records, samples.FS())
	return ed
}

func agentReplaces(ed *cellStack, i int, text string) (err error) {
	spec := specOf(ed.nb, i)
	spec.Text = text
	out, err := mdnotebook.ReplaceCell(ed.nb, i, spec)
	if err == nil {
		_, err = ed.changeText(anAgent, string(out), "")
	}
	return
}

func agentInserts(ed *cellStack, at int, spec mdnotebook.CellSpec) (err error) {
	out, err := mdnotebook.InsertCell(ed.nb, at, spec)
	if err == nil {
		_, err = ed.changeText(anAgent, string(out), "")
	}
	return
}

func firstOf(ed *cellStack, kind mdnotebook.CellKindE, from int) int {
	for i := from; i < len(ed.nb.Cells); i++ {
		if ed.nb.Cells[i].Kind == kind {
			return i
		}
	}
	return -1
}

// openAt selects and opens cell i the way a gesture does.
func openAt(ed *cellStack, i int) {
	ed.want = wantedGesture{kind: gestureOpen, key: ed.keys[i]}
	ed.apply()
}

// While a query is open, writes above it, cells put in above it and writes
// below it land, the open cell stays the same cell, and closing it writes
// the person's text beside the agent's.
func TestAWriteToAnotherCellLeavesTheOpenOne(t *testing.T) {
	ed := editingOf(t, "report")
	ed.Render(1000, 600)
	at := firstOf(ed, mdnotebook.CellKindRecord, 0)
	require.Positive(t, at)
	openAt(ed, at)
	ed.Render(1000, 600)
	key := ed.open
	require.Equal(t, ed.keys[at], key)
	ed.buf += "\n-- typed by the person"

	above := firstOf(ed, mdnotebook.CellKindProse, 0)
	require.NoError(t, agentReplaces(ed, above, ed.nb.Text(above)+"\n\nfrom the agent, above"))
	name := ed.nb.Records[0].Name
	require.NoError(t, agentInserts(ed, above+1, mdnotebook.CellSpec{Kind: mdnotebook.CellKindPresentation, Renderer: "table", Text: "SELECT * FROM " + name}))
	assert.Equal(t, key, ed.open)
	assert.Equal(t, at+1, ed.indexOf(key), "the cell moved down by one and is still the open one")
	ed.Render(1000, 600)

	ed.want = wantedGesture{kind: gestureClose, key: key}
	ed.apply()
	assert.Zero(t, ed.open)
	assert.Equal(t, key, ed.selected)
	src := string(ed.nb.Src)
	assert.Contains(t, src, "from the agent, above")
	assert.Contains(t, src, "-- typed by the person")
	assert.Contains(t, ed.nb.Text(ed.indexOf(key)), "-- typed by the person", "in the cell it was typed into")
}

// The open cell is the person's: a write to it and one that would join it are
// refused, and change nothing.
func TestTheOpenCellIsThePersons(t *testing.T) {
	ed := editingOf(t, "report")
	at := firstOf(ed, mdnotebook.CellKindProse, 1)
	openAt(ed, at)
	before := string(ed.nb.Src)
	assert.ErrorContains(t, agentReplaces(ed, at, "other"), "the person is editing the text")
	assert.ErrorContains(t, agentInserts(ed, at, mdnotebook.CellSpec{Kind: mdnotebook.CellKindProse, Text: "beside it"}), "the person is editing the text")
	assert.Len(t, ed.turned, 1, "the person is told that an agent was turned away")
	assert.Equal(t, before, string(ed.nb.Src))
}

// A text the notebook reads as no text at all removes the cell.
func TestAnEmptiedTextCellIsRemoved(t *testing.T) {
	ed := editingOf(t, "report")
	at := firstOf(ed, mdnotebook.CellKindProse, 1)
	gone := strings.TrimSpace(ed.nb.Text(at))
	openAt(ed, at)
	ed.text.SetSource("")
	ed.want = wantedGesture{kind: gestureClose, key: ed.open}
	ed.apply()
	assert.NotContains(t, string(ed.nb.Src), gone)
}

// The cell that is kept is the one asked for while it is in view, and the
// one the view's top is in otherwise.
func TestThePlaceThatIsKept(t *testing.T) {
	rects := map[uint64]c.UiRectValue{}
	get := func(seq uint64) (r c.UiRectValue, ok bool) { r, ok = rects[seq]; return }
	var p placeKeeper
	frame := func(scroll float32, anchor uint64) uint64 {
		p.begin(get, 101, 400, anchor)
		y := -scroll
		for i := range uint64(5) {
			p.drawn(i, i, 200+i, false)
			rects[i] = c.UiRectValue{MinY: y}
			y += 200
		}
		return p.anchor
	}
	rects[101] = c.UiRectValue{}
	frame(0, 1)
	frame(0, 1)
	assert.Equal(t, uint64(1), frame(0, 1), "in view")
	frame(450, 1)
	assert.Equal(t, uint64(2), frame(450, 1), "scrolled away: the view's top is in cell 2")
	assert.Equal(t, uint64(2), frame(450, 0), "none asked for")
}

// A cell stands in as space once it was measured and is far from the view,
// and is drawn again when its text changed, when it comes near and when the
// width did.
func TestAFarCellStandsInAsSpace(t *testing.T) {
	rects := map[uint64]c.UiRectValue{100: {}, 101: {MaxX: 500}, 0: {}, 1: {MinY: 3000}, 2: {MinY: 3100}}
	get := func(seq uint64) (r c.UiRectValue, ok bool) { r, ok = rects[seq]; return }
	var p placeKeeper
	begin := func() {
		for k := range uint64(3) {
			p.drawn(k, k, 200+k, false)
		}
		p.begin(get, 101, 400, 0)
	}
	far := func(key uint64) bool { _, ok := p.standIn(key); return ok }
	assert.False(t, far(1), "not measured")
	begin()
	height, ok := p.standIn(1)
	assert.True(t, ok)
	assert.Equal(t, float32(100), height)
	assert.False(t, far(0), "in view")
	p.change([]uint64{0, 1, 2}, map[uint64]bool{1: true}, false)
	assert.False(t, far(1))
	begin()
	assert.True(t, far(1))
	rects[1], rects[2] = c.UiRectValue{MinY: 700}, c.UiRectValue{MinY: 800}
	begin()
	assert.False(t, far(1), "near the view")
	rects[1], rects[2], rects[101] = c.UiRectValue{MinY: 3000}, c.UiRectValue{MinY: 3100}, c.UiRectValue{MaxX: 700}
	p.drawn(1, 1, 201, true)
	p.begin(get, 101, 400, 0)
	assert.False(t, far(1), "the width changed")
}

// A run fills the cells above the one that is kept: the client moves them up
// after their tops were captured. They have the heights they were laid out
// with, stand where they were painted, and the one before the kept cell does
// not stand in with a height below zero, which put the cells after it over the
// ones before.
func TestTheCellsMovedForTheKeptOneAreWhereTheyWerePainted(t *testing.T) {
	const view, end = 101, 200
	heights := []float32{300, 300, 300, 50}
	rects := map[uint64]c.UiRectValue{view: {MaxX: 500}}
	y := float32(-300) // as laid out, before the move of 600
	for i, h := range heights {
		if i == 3 {
			y -= 600 // the kept cell, where it was before the run
		}
		rects[uint64(i)], rects[uint64(end+i)] = c.UiRectValue{MinY: y}, c.UiRectValue{MinY: y + h}
		y += h
	}
	get := func(seq uint64) (r c.UiRectValue, ok bool) { r, ok = rects[seq]; return }
	var p placeKeeper
	for k := range uint64(4) {
		p.drawn(k, k, end+k, false)
	}
	p.drawn(4, 4, end+4, false)
	rects[4], rects[end+4] = c.UiRectValue{MinY: y}, c.UiRectValue{MinY: y}
	p.begin(get, view, 200, 3)
	for k, h := range heights {
		assert.Equal(t, h, p.heights[uint64(k)], "cell %d", k)
	}
	assert.Equal(t, map[uint64]float32{0: -900, 1: -600, 2: -300, 3: 0, 4: 50}, p.ys)
}

// While a cell is open, a changed cell out of view keeps the room it had and
// a new one takes none, until they are released.
func TestAChangeOutOfViewIsHeld(t *testing.T) {
	rects := map[uint64]c.UiRectValue{100: {MinY: -900}, 101: {MaxX: 500}, 0: {MinY: -900}, 1: {MinY: -100}, 2: {MinY: 100}}
	get := func(seq uint64) (r c.UiRectValue, ok bool) { r, ok = rects[seq]; return }
	var p placeKeeper
	for k := range uint64(3) {
		p.drawn(k, k, 200+k, false)
	}
	p.begin(get, 101, 400, 2)
	p.change([]uint64{0, 7, 1, 2}, map[uint64]bool{0: true, 7: true, 1: true}, true)
	height, ok := p.standIn(0)
	assert.True(t, ok)
	assert.Equal(t, float32(800), height)
	height, ok = p.standIn(7)
	assert.True(t, ok)
	assert.Zero(t, height, "a new cell above the view")
	_, ok = p.standIn(1)
	assert.False(t, ok, "in view: drawn as it is now")
	p.release()
	_, ok = p.standIn(0)
	assert.False(t, ok)
}

func benchEditing(b *testing.B, name string, kind mdnotebook.CellKindE) {
	ed := editingOf(b, name)
	ed.Render(1000, 600)
	ed.Render(1000, 600)
	if kind != mdnotebook.CellKindMedia {
		openAt(ed, firstOf(ed, kind, len(ed.nb.Cells)/2))
	}
	b.ReportMetric(float64(len(ed.nb.Cells)), "cells")
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if kind == mdnotebook.CellKindRecord {
			ed.buf += "x" // a key press per frame
			if i%200 == 0 {
				ed.buf = ed.buf[:len(ed.buf)-min(200, i)]
			}
		}
		ed.Render(1000, 600)
	}
}

// One frame, Go side: nothing open, a text cell open, a query typed into.
func BenchmarkEditingFrame(b *testing.B) {
	for _, name := range cellEditingTexts {
		b.Run(name+"/closed", func(b *testing.B) { benchEditing(b, name, mdnotebook.CellKindMedia) })
		b.Run(name+"/text", func(b *testing.B) { benchEditing(b, name, mdnotebook.CellKindProse) })
		b.Run(name+"/query", func(b *testing.B) { benchEditing(b, name, mdnotebook.CellKindRecord) })
	}
}

// What a write to another cell costs, by its parts: reading the text and
// preparing it can leave the frame, setting it cannot.
func BenchmarkEditingWrite(b *testing.B) {
	for _, name := range cellEditingTexts {
		ed := editingOf(b, name)
		texts := [2][]byte{}
		for k := range texts {
			spec := specOf(ed.nb, 0)
			spec.Text += "\n\nline " + strings.Repeat("x", k)
			out, err := mdnotebook.ReplaceCell(ed.nb, 0, spec)
			require.NoError(b, err)
			texts[k] = out
		}
		src := notebookview.Source{Files: ed.files, Records: ed.recordsFor(ed.nb), Partial: true}
		b.Run(name+"/read", func(b *testing.B) {
			for i := 0; b.Loop(); i++ {
				_, _ = mdnotebook.Read(texts[i%2])
			}
		})
		nbs := [2]*mdnotebook.Notebook{}
		for k := range nbs {
			nbs[k], _ = mdnotebook.Read(texts[k])
		}
		b.Run(name+"/prepare", func(b *testing.B) {
			for i := 0; b.Loop(); i++ {
				notebookview.PrepareFrom(nbs[i%2], src).Release()
			}
		})
		b.Run(name+"/set", func(b *testing.B) {
			for i := 0; b.Loop(); i++ {
				b.StopTimer()
				p := notebookview.PrepareFrom(nbs[i%2], src)
				b.StartTimer()
				ed.view.Set(p)
			}
		})
	}
}

func pressed(ed *cellStack, code keycodes.Code, mods uint8) {
	ed.key(c.CapturedKey{Code: code, Mods: mods})
	ed.apply()
	ed.Render(1000, 600)
}

// The keys of the stack while no cell is open.
func TestKeysOfTheStack(t *testing.T) {
	ed := editingOf(t, "report")
	var said []string
	var asked [][]string
	ed.say = func(note string) { said = append(said, note) }
	ed.ask = func(names ...string) { asked = append(asked, names) }
	ed.Render(1000, 600)
	pressed(ed, keycodes.ArrowDown, 0)
	assert.Equal(t, ed.keys[0], ed.selected)
	at := firstOf(ed, mdnotebook.CellKindRecord, 0)
	for ed.indexOf(ed.selected) < at {
		pressed(ed, keycodes.ArrowDown, 0)
	}
	query, before := ed.selected, ed.desk.text()
	pressed(ed, keycodes.Enter, modCtrl)
	assert.Equal(t, [][]string{{ed.nb.Cells[at].Name}}, asked)

	after := strings.TrimSpace(ed.nb.Text(at + 1))
	pressed(ed, keycodes.ArrowDown, modCtrl|modShift)
	require.Positive(t, ed.indexOf(query), "it is the same cell")
	assert.Contains(t, ed.nb.Text(ed.indexOf(query)-1), after, "what stood under it stands above it")
	assert.Equal(t, query, ed.selected)
	pressed(ed, keycodes.KeyZ, modCtrl)
	assert.Equal(t, before, ed.desk.text())
	assert.Equal(t, at, ed.indexOf(query))

	pressed(ed, keycodes.Delete, 0)
	assert.Equal(t, -1, ed.indexOf(query))
	assert.Contains(t, said[len(said)-1], "Undo puts it back")
	pressed(ed, keycodes.KeyZ, modCtrl)
	assert.Equal(t, before, ed.desk.text())
	pressed(ed, keycodes.KeyY, modCtrl)
	assert.Equal(t, -1, ed.indexOf(query))
	pressed(ed, keycodes.KeyZ, modCtrl)

	pressed(ed, keycodes.Escape, 0)
	assert.Zero(t, ed.selected)
}

// A cell that is added is written when it is closed or run, and one that was
// left empty never was.
func TestAddingACell(t *testing.T) {
	ed := editingOf(t, "report")
	ed.Render(1000, 600)
	before, n := ed.desk.text(), len(ed.nb.Cells)
	ed.add(0, mdnotebook.CellKindRecord, "")
	ed.Render(1000, 600)
	require.Equal(t, addedKey, ed.openKey())
	ed.gesture(wantedGesture{kind: gestureClose, key: addedKey})
	assert.Zero(t, ed.openKey())
	assert.Equal(t, before, ed.desk.text())

	var asked []string
	ed.ask = func(names ...string) { asked = names }
	ed.add(ed.keys[0], mdnotebook.CellKindRecord, "")
	name := ed.name
	ed.buf = "SELECT 1 AS one"
	ed.runCell(addedKey)
	assert.Equal(t, []string{name}, asked)
	require.Len(t, ed.nb.Cells, n+1)
	assert.Equal(t, ed.keys[0], ed.open, "it stays open, as the cell it is now")
	assert.Equal(t, queryNotRun, ed.cells[0].state)
	ed.Render(1000, 600)

	// A second name of the same spelling is refused, and nothing typed lost.
	ed.gesture(wantedGesture{kind: gestureClose, key: ed.open})
	other := queriesOf(ed.nb)[1]
	ed.openCell(ed.keys[0])
	ed.name = other
	assert.False(t, ed.closeCell())
	assert.Equal(t, ed.keys[0], ed.open)
	ed.name = "again"
	assert.True(t, ed.closeCell())
	assert.Equal(t, "again", ed.nb.Cells[0].Name)

	// Text beside text is more of that text.
	at := firstOf(ed, mdnotebook.CellKindProse, 0)
	ed.add(ed.keyAt(at+1), mdnotebook.CellKindProse, "")
	assert.Nil(t, ed.adding)
	assert.Equal(t, ed.keys[at], ed.open)
}

// An undo of a cell an agent changed since asks, and either answer settles it.
func TestAnUndoThatMeetsAnAgentsChange(t *testing.T) {
	ed := editingOf(t, "report")
	ed.Render(1000, 600)
	at := firstOf(ed, mdnotebook.CellKindProse, 1)
	was := ed.nb.Text(at)
	ed.openCell(ed.keys[at])
	ed.text.SetSource("Of the person.")
	require.True(t, ed.closeCell())
	require.NoError(t, agentReplaces(ed, at, "Of the agent."))
	ed.step(false)
	require.NotNil(t, ed.clash)
	assert.Contains(t, ed.clash.now, "Of the agent.")
	assert.Equal(t, ed.keys[at], ed.clashAt)
	ed.Render(1000, 600)
	require.NoError(t, ed.settleText(ed.overwrite))
	assert.Equal(t, strings.TrimSpace(was), strings.TrimSpace(ed.nb.Text(at)))
}

func TestAgentsChangesAreStepped(t *testing.T) {
	ed := editingOf(t, "report")
	ed.Render(1000, 600)
	last := len(ed.nb.Cells) - 1
	for _, i := range []int{firstOf(ed, mdnotebook.CellKindProse, 0), firstOf(ed, mdnotebook.CellKindProse, 2)} {
		require.NoError(t, agentReplaces(ed, i, ed.nb.Text(i)+"\n\nMore."))
	}
	require.Len(t, ed.marks, 2)
	require.Greater(t, last, 2)
	ed.nextMark()
	ed.apply()
	first := ed.selected
	ed.nextMark()
	ed.apply()
	assert.NotEqual(t, first, ed.selected)
	ed.nextMark()
	ed.apply()
	assert.Equal(t, first, ed.selected, "round again")
	ed.comparing = ed.marks[0].id
	ed.Render(1000, 600)
	ed.settleMark(ed.marks[0].id, true)
	ed.settleMark(ed.marks[0].id, false)
	assert.Empty(t, ed.marks)
}
