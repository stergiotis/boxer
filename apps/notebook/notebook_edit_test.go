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
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

func editingOf(t testing.TB, name string) (ed *cellEditing) {
	t.Cleanup(egui2test.Install())
	nb, records, err := cellEditingText(name)
	require.NoError(t, err)
	ed = newCellEditing(c.NewWidgetIdStack())
	t.Cleanup(ed.Close)
	ed.Show(nb, records, samples.FS())
	return ed
}

func firstOf(ed *cellEditing, kind mdnotebook.CellKindE, from int) int {
	for i := from; i < len(ed.nb.Cells); i++ {
		if ed.nb.Cells[i].Kind == kind {
			return i
		}
	}
	return -1
}

// open selects and opens cell i the way a gesture does.
func openAt(ed *cellEditing, i int) {
	ed.want = wantedGesture{kind: gestureOpen, key: ed.keys[i]}
	ed.apply()
}

// While a query is open, writes above it, cells put in above it and writes
// below it land, the open cell stays the same cell, and closing it writes
// the person's text beside the agent's.
func TestAWriteToAnotherCellLeavesTheOpenOne(t *testing.T) {
	ed := editingOf(t, "report")
	ed.Render(600)
	at := firstOf(ed, mdnotebook.CellKindRecord, 0)
	require.Positive(t, at)
	openAt(ed, at)
	ed.Render(600)
	key := ed.open
	require.Equal(t, ed.keys[at], key)
	ed.buf += "\n-- typed by the person"

	above := firstOf(ed, mdnotebook.CellKindProse, 0)
	require.NoError(t, ed.Write(above, ed.nb.Text(above), ed.nb.Text(above)+"\n\nfrom the agent, above"))
	name := ed.nb.Records[0].Name
	require.NoError(t, ed.Insert(above+1, mdnotebook.CellSpec{Kind: mdnotebook.CellKindPresentation, Renderer: "table", Text: "SELECT * FROM " + name}))
	assert.Equal(t, key, ed.open)
	assert.Equal(t, at+1, ed.indexOf(key), "the cell moved down by one and is still the open one")
	ed.Render(600)

	ed.want = wantedGesture{kind: gestureClose, key: key}
	ed.apply()
	assert.Zero(t, ed.open)
	assert.Equal(t, key, ed.selected)
	src := string(ed.nb.Src)
	assert.Contains(t, src, "from the agent, above")
	assert.Contains(t, src, "-- typed by the person")
	assert.Contains(t, ed.nb.Text(ed.indexOf(key)), "-- typed by the person", "in the cell it was typed into")
}

// The open cell is the person's: a write to it, one that names a text that
// is not there, and one that would join it are refused, and change nothing.
func TestTheOpenCellIsThePersons(t *testing.T) {
	ed := editingOf(t, "report")
	at := firstOf(ed, mdnotebook.CellKindProse, 1)
	openAt(ed, at)
	before := string(ed.nb.Src)
	assert.ErrorContains(t, ed.Write(at, ed.nb.Text(at), "other"), "is editing this cell")
	assert.ErrorContains(t, ed.Write(0, "not what it says", "other"), "read it again")
	assert.ErrorContains(t, ed.Insert(at, mdnotebook.CellSpec{Kind: mdnotebook.CellKindProse, Text: "beside it"}), "would change the cell")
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

// What moves the anchor within the content is what the view scrolls by, and
// a scroll, which moves everything on screen, is not.
func TestThePlaceIsKept(t *testing.T) {
	rects := map[uint64]c.UiRectValue{}
	get := func(seq uint64) (r c.UiRectValue, ok bool) { r, ok = rects[seq]; return }
	var p placeKeeper
	frame := func(scroll float32, heights ...float32) float32 {
		// The rects of the frame before are read, then the frame is drawn.
		s := p.begin(get, 100, 101, 400, 2)
		y := -scroll
		rects[100], rects[101] = c.UiRectValue{MinY: y}, c.UiRectValue{MinY: 0}
		for i, h := range heights {
			p.drawn(uint64(i), uint64(i), false)
			rects[uint64(i)] = c.UiRectValue{MinY: y}
			y += h
		}
		return s
	}
	frame(0, 50, 100, 100)
	assert.Zero(t, frame(0, 50, 100, 100))
	assert.Zero(t, frame(30, 50, 100, 100))
	assert.Zero(t, frame(30, 50, 140, 100), "a scroll moves the content and not the cells in it")
	assert.Equal(t, float32(40), frame(30, 50, 140, 100), "the cell above grew by 40")
	assert.Zero(t, frame(70, 50, 140, 100), "once")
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
			p.drawn(k, k, false)
		}
		p.begin(get, 100, 101, 400, 0)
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
	p.drawn(1, 1, true)
	p.begin(get, 100, 101, 400, 0)
	assert.False(t, far(1), "the width changed")
}

// While a cell is open, a changed cell out of view keeps the room it had and
// a new one takes none, until they are released.
func TestAChangeOutOfViewIsHeld(t *testing.T) {
	rects := map[uint64]c.UiRectValue{100: {MinY: -900}, 101: {MaxX: 500}, 0: {MinY: -900}, 1: {MinY: -100}, 2: {MinY: 100}}
	get := func(seq uint64) (r c.UiRectValue, ok bool) { r, ok = rects[seq]; return }
	var p placeKeeper
	for k := range uint64(3) {
		p.drawn(k, k, false)
	}
	p.begin(get, 100, 101, 400, 2)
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
	ed.Render(600)
	ed.Render(600)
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
		ed.Render(600)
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
		src := notebookview.Source{Files: ed.files, Records: ed.records}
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
