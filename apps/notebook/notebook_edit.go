package notebook

import (
	"bytes"
	"io/fs"
	"strconv"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/mdblocks"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sqleditor"
)

// cellEditing is a notebook whose text and query cells are edited where
// they stand. It is a prototype: the gallery shows it and no window uses it
// yet.
//
// One cell is selected and at most one is open. The open cell's text lives
// in its editor and reaches the notebook when the cell is closed, so a write
// to another cell meanwhile neither waits for the person nor touches what
// they type. A cell has an identity of its own, carried from one text to the
// next (carryKeys): a place among the cells moves when a cell is written in
// above it, and the caret, the widget ids and the scroll must not.
type cellEditing struct {
	ids  *c.WidgetIdStack
	view *notebookview.View

	nb *mdnotebook.Notebook
	// records are the results the cells are drawn from, by name, borrowed
	// from the host.
	records map[string]arrow.RecordBatch
	files   fs.FS

	// keys are the cells' identities, one per cell of nb; 0 is no cell.
	keys    []uint64
	lastKey uint64

	selected uint64
	open     uint64
	// want is the gesture of this frame, applied once the frame is drawn.
	want wantedGesture

	// text draws the selected text cell and edits it; textKey is the cell
	// it holds.
	text    *mdblocks.Editor
	textKey uint64
	// query is the editor of the open query cell over buf; queryView names
	// one opening, so that the undo of an earlier one cannot bring its text
	// back.
	query     *sqleditor.Editor
	buf       string
	queryView string
	openings  uint64

	keysFrame uint64
	place     placeKeeper

	// note is why the last gesture did nothing, "" when it did.
	note string
	// focusLost counts the frames an open query cell was without the
	// keyboard after it had it: what a write to another cell must not cause.
	hadFocus  bool
	focusLost int
}

// gestureE is what a frame's click or key asks for.
type gestureE uint8

const (
	gestureNone gestureE = iota
	gestureSelect
	gestureOpen
	gestureClose
	gestureDeselect
)

type wantedGesture struct {
	kind gestureE
	key  uint64
	// scroll says the cell is brought into view: a key moved the selection.
	scroll bool
}

func newCellEditing(ids *c.WidgetIdStack) (inst *cellEditing) {
	inst = &cellEditing{ids: ids}
	inst.view = notebookview.New(ids, "cells", notebookview.Options{
		Statements: notebookview.StatementsShown, StatusHidden: true, Cell: inst.renderCell,
	})
	inst.text = mdblocks.New(ids, "text", mdblocks.Opts{HintText: "Write text…", Flush: true})
	inst.query = sqleditor.New(ids, "query")
	return
}

// Show replaces the notebook, dropping what is selected and open.
func (inst *cellEditing) Show(nb *mdnotebook.Notebook, records map[string]arrow.RecordBatch, files fs.FS) {
	inst.records, inst.files = records, files
	inst.selected, inst.open, inst.textKey, inst.note = 0, 0, 0, ""
	inst.nb, inst.keys = nil, nil
	inst.place = placeKeeper{}
	inst.take(nb)
}

// Close releases what the view holds.
func (inst *cellEditing) Close() { inst.view.Close() }

// take makes nb the notebook on screen; its cells keep the identities of the
// ones they were.
func (inst *cellEditing) take(nb *mdnotebook.Notebook) {
	was, wasKeys := inst.nb, inst.keys
	inst.keys = carryKeys(was, wasKeys, nb, &inst.lastKey)
	texts := make(map[uint64]string, len(wasKeys))
	for i, key := range wasKeys {
		texts[key] = was.Text(i)
	}
	changed := make(map[uint64]bool)
	for i, key := range inst.keys {
		if texts[key] != nb.Text(i) {
			changed[key] = true
		}
	}
	inst.place.change(inst.keys, changed, inst.open != 0)
	inst.nb = nb
	inst.view.Set(notebookview.PrepareFrom(nb, notebookview.Source{Files: inst.files, Records: inst.records}))
}

// carryKeys gives the cells of next identities: the ones of the cells of was
// they are. The cells before and after what changed are found by their
// text; what lies between keeps its identities when there are as many cells
// as before, which is a cell written anew in its place, and gets new ones
// otherwise. It is linear in the text.
func carryKeys(was *mdnotebook.Notebook, keys []uint64, next *mdnotebook.Notebook, last *uint64) (out []uint64) {
	out = make([]uint64, len(next.Cells))
	same := func(i, j int) bool {
		return was.Cells[i].Kind == next.Cells[j].Kind && was.Text(i) == next.Text(j)
	}
	n, m := 0, len(next.Cells)
	if was != nil {
		n = len(was.Cells)
	}
	lo := 0
	for lo < n && lo < m && same(lo, lo) {
		out[lo] = keys[lo]
		lo++
	}
	for n > lo && m > lo && same(n-1, m-1) {
		out[m-1] = keys[n-1]
		n--
		m--
	}
	for j := lo; j < m; j++ {
		if n == m {
			out[j] = keys[j]
			continue
		}
		*last++
		out[j] = *last
	}
	return
}

// indexOf is where the cell stands, -1 for one that is gone.
func (inst *cellEditing) indexOf(key uint64) int {
	if key != 0 {
		for i, k := range inst.keys {
			if k == key {
				return i
			}
		}
	}
	return -1
}

// specOf is cell i as it could be written again.
func specOf(nb *mdnotebook.Notebook, i int) (spec mdnotebook.CellSpec) {
	cell := &nb.Cells[i]
	spec = mdnotebook.CellSpec{Kind: cell.Kind, Text: cell.Body, Name: cell.Name, Renderer: cell.Renderer}
	if cell.Kind == mdnotebook.CellKindProse {
		spec.Text = nb.Text(i)
	}
	return
}

// Write replaces the text of cell i, which must still be was, for somebody
// else than the person at the window. It is refused while the person has the
// cell open: the cell is theirs until they close it.
func (inst *cellEditing) Write(i int, was string, text string) (err error) {
	if i < 0 || i >= len(inst.nb.Cells) {
		return eh.Errorf("there is no such cell")
	}
	spec := specOf(inst.nb, i)
	switch {
	case inst.open != 0 && inst.keys[i] == inst.open:
		return eh.Errorf("the person is editing this cell")
	case strings.TrimSpace(spec.Text) != strings.TrimSpace(was):
		return eh.Errorf("the cell's text is not what it was read as: read it again")
	}
	spec.Text = text
	out, err := mdnotebook.ReplaceCell(inst.nb, i, spec)
	if err != nil {
		return err
	}
	return inst.adopt(out)
}

// Insert writes a cell before cell at, under Write's rule.
func (inst *cellEditing) Insert(at int, spec mdnotebook.CellSpec) (err error) {
	out, err := mdnotebook.InsertCell(inst.nb, at, spec)
	if err != nil {
		return err
	}
	return inst.adopt(out)
}

// adopt takes a text somebody else wrote. The open cell must come back as it
// was read: text written right beside a text cell joins it, which would put
// words under the person's caret.
func (inst *cellEditing) adopt(text []byte) (err error) {
	if bytes.Equal(text, inst.nb.Src) {
		return nil
	}
	nb, err := mdnotebook.Read(text)
	if err != nil {
		return err
	}
	if i := inst.indexOf(inst.open); i >= 0 {
		probe := inst.lastKey
		j := -1
		for k, key := range carryKeys(inst.nb, inst.keys, nb, &probe) {
			if key == inst.open {
				j = k
			}
		}
		if j < 0 || nb.Text(j) != inst.nb.Text(i) {
			return eh.Errorf("the write would change the cell the person is editing")
		}
	}
	inst.take(nb)
	if inst.open == 0 && inst.textKey != 0 {
		// The selected text cell may be the one that was written.
		inst.loadText(inst.textKey)
	}
	return nil
}

// loadText hands a text cell to the block editor, which draws it while it is
// selected; a cell of another kind, or none, leaves the editor idle.
func (inst *cellEditing) loadText(key uint64) {
	inst.textKey = 0
	if i := inst.indexOf(key); i >= 0 && inst.nb.Cells[i].Kind == mdnotebook.CellKindProse {
		inst.textKey = key
		inst.text.SetSource(inst.nb.Text(i))
	}
}

// openText is the open cell's text as it stands in its editor.
func (inst *cellEditing) openText() string {
	if inst.open == inst.textKey {
		return inst.text.Source()
	}
	return inst.buf
}

// Text is the notebook as the person sees it: the open cell as it is typed.
func (inst *cellEditing) Text() (text []byte, err error) {
	i := inst.indexOf(inst.open)
	if i < 0 {
		return inst.nb.Src, nil
	}
	spec := specOf(inst.nb, i)
	if spec.Text == inst.openText() {
		return inst.nb.Src, nil
	}
	spec.Text = inst.openText()
	if spec.Kind == mdnotebook.CellKindProse && strings.TrimSpace(spec.Text) == "" {
		return mdnotebook.RemoveCell(inst.nb, i)
	}
	return mdnotebook.ReplaceCell(inst.nb, i, spec)
}

// closeCell writes the open cell into the notebook and keeps it selected. A
// text the notebook cannot hold leaves the cell open and says why.
func (inst *cellEditing) closeCell() (closed bool) {
	if inst.open == 0 {
		return true
	}
	text, err := inst.Text()
	var nb *mdnotebook.Notebook
	if err == nil && !bytes.Equal(text, inst.nb.Src) {
		nb, err = mdnotebook.Read(text)
	}
	if err != nil {
		inst.note = err.Error()
		return false
	}
	inst.open, inst.hadFocus = 0, false
	inst.text.Leave()
	inst.place.release()
	if nb != nil {
		inst.take(nb)
	}
	return true
}

// openCell opens the selected cell with the caret at its end.
func (inst *cellEditing) openCell(key uint64) {
	i := inst.indexOf(key)
	if i < 0 || inst.open == key {
		return
	}
	switch cell := &inst.nb.Cells[i]; cell.Kind {
	case mdnotebook.CellKindProse:
		inst.loadText(key)
		inst.text.FocusAt(len(inst.text.Source()))
	case mdnotebook.CellKindRecord:
		inst.openings++
		inst.buf = cell.Body
		inst.queryView = strconv.FormatUint(inst.openings, 10)
		inst.query.FocusAt(len(inst.buf))
	default:
		inst.note = "A chart, a table and a recording are changed by a form, which this prototype does not have."
		return
	}
	inst.open = key
}

// apply carries out the frame's gesture. It runs after the frame is drawn:
// a cell never changes its drawing halfway through one.
func (inst *cellEditing) apply() {
	w := inst.want
	inst.want = wantedGesture{}
	if w.kind == gestureNone {
		return
	}
	inst.note = ""
	c.RequestRepaint()
	if w.key != inst.open || w.kind == gestureClose || w.kind == gestureDeselect {
		if !inst.closeCell() {
			return
		}
	}
	switch w.kind {
	case gestureSelect, gestureClose, gestureOpen:
		inst.selected = w.key
		if w.kind != gestureClose && w.scroll {
			inst.view.ScrollToCell(inst.indexOf(w.key))
		}
	case gestureDeselect:
		inst.selected = 0
	}
	if inst.open == 0 {
		inst.loadText(inst.selected)
	}
	if w.kind == gestureOpen {
		inst.openCell(w.key)
	}
	if inst.open == 0 && inst.keysFrame != 0 {
		c.RequestFocus(inst.keysFrame)
	}
}

var (
	cellKeyMask      = keycodes.MaskOf(keycodes.ArrowUp, keycodes.ArrowDown, keycodes.Enter, keycodes.Escape)
	openQueryKeyMask = keycodes.MaskOf(keycodes.Escape)
)

// applyKeys reads the keys the cell stack took while no cell was open.
func (inst *cellEditing) applyKeys() {
	if inst.keysFrame == 0 || inst.open != 0 || len(inst.keys) == 0 {
		return
	}
	for _, k := range c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(inst.keysFrame)) {
		i := inst.indexOf(inst.selected)
		switch k.Code {
		case keycodes.ArrowUp:
			i = max(i-1, 0)
			inst.want = wantedGesture{kind: gestureSelect, key: inst.keys[i], scroll: !inst.place.inView(inst.keys[i])}
		case keycodes.ArrowDown:
			i = min(i+1, len(inst.keys)-1)
			inst.want = wantedGesture{kind: gestureSelect, key: inst.keys[i], scroll: !inst.place.inView(inst.keys[i])}
		case keycodes.Enter:
			if i >= 0 {
				inst.want = wantedGesture{kind: gestureOpen, key: inst.selected}
			}
		case keycodes.Escape:
			inst.want = wantedGesture{kind: gestureDeselect}
		}
	}
}

// Render draws the notebook into a scroll area of the given height.
func (inst *cellEditing) Render(height float32) {
	sm := c.CurrentApplicationState.StateManager
	for range c.IdScope(inst.ids.PrepareStr("cell-editing")) {
		if inst.nb == nil {
			break
		}
		inst.applyKeys()
		anchor := inst.open
		if anchor == 0 {
			anchor = inst.selected
		}
		// Derived here: a slot depends on the scope it is asked for in.
		content, view := inst.ids.ProbeSeq("content"), inst.ids.ProbeSeq("view")
		shift := inst.place.begin(sm.GetUiRect, content, view, height, anchor)
		// A click anywhere is one this empty frame was not under.
		away := c.Frame(inst.ids.PrepareStr("away"))
		inst.place.click = sm.GetResponseByIdRaw(away.Id()).HasClickedElsewhere()
		for range away.KeepIter() {
		}
		c.CaptureUiAvailableRect(view)
		frame := c.Frame(inst.ids.PrepareStr("keys")).CaptureKeys(uint64(cellKeyMask))
		inst.keysFrame = frame.Id()
		for range frame.KeepIter() {
			for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).Animated(false).MaxHeight(height).KeepIter() {
				c.CaptureUiAvailableRect(content)
				inst.view.Render()
				if shift != 0 {
					c.UiScrollWithDelta(0, -shift)
					c.RequestRepaint()
				}
			}
		}
		inst.apply()
	}
}

// renderCell draws one cell in its frame: a rule along the left edge says it
// is selected or open, and takes the same room when it is neither.
func (inst *cellEditing) renderCell(i int, draw func()) {
	key := inst.keys[i]
	cell := &inst.nb.Cells[i]
	rule := color.Transparent
	switch {
	case key == inst.open:
		rule = color.Hex(styletokens.AccentDefault.AsHex())
	case key == inst.selected:
		rule = color.Hex(styletokens.NeutralBorderDefault.AsHex())
	}
	pad := styletokens.PaddingDefault(styletokens.ActiveDensity())
	for range c.IdScope(inst.ids.PrepareSeq(key)) {
		seq := inst.ids.ProbeSeq("cell")
		c.CaptureUiAvailableRect(seq)
		height, far := inst.place.standIn(key)
		far = far && key != inst.open && key != inst.textKey
		inst.place.drawn(key, seq, far)
		if far {
			c.AddSpace(height)
			continue
		}
		frame := c.Frame(inst.ids.PrepareStr("cell")).
			EdgeBarLeft(styletokens.StrokeStrong, rule).
			InnerMarginSides(styletokens.StrokeStrong+pad, 0, styletokens.StrokeHair, styletokens.StrokeHair)
		for range frame.KeepIter() {
			c.UiSetMinWidthAvailable()
			switch {
			case key == inst.open && cell.Kind == mdnotebook.CellKindRecord:
				inst.renderQuery(cell)
			case key == inst.textKey:
				inst.renderText(key)
			default:
				draw()
			}
		}
		if key == inst.open || key == inst.textKey {
			continue
		}
		// The frame senses nothing, so the links, the charts and the
		// tables in the cell keep their clicks: a click selects the cell
		// under the pointer whatever else it does.
		if c.CurrentApplicationState.StateManager.GetResponseByIdRaw(frame.Id()).HasContainsPointer() && inst.place.click {
			inst.want = wantedGesture{kind: gestureSelect, key: key}
			if key == inst.selected {
				inst.want.kind = gestureOpen
			}
		}
	}
}

// renderText draws the selected text cell with the block editor, in which a
// click opens the block under the pointer.
func (inst *cellEditing) renderText(key uint64) {
	ev := inst.text.Render()
	switch {
	case ev.Editing && inst.open != key:
		inst.open = key
	case !ev.Editing && inst.open == key:
		inst.want = wantedGesture{kind: gestureClose, key: key}
	case inst.open == key:
		inst.watchKeyboard(inst.text.Focused())
	}
}

// renderQuery draws the open query: its name, and the SQL editor in the
// place of its statement.
func (inst *cellEditing) renderQuery(cell *mdnotebook.Cell) {
	c.LabelAtoms(c.Atoms().BeginRichText("query " + cell.Name).Weak().End().Keep()).Send()
	res := inst.query.Bind(sqleditor.Frame{
		View: inst.queryView, Value: &inst.buf, CaptureKeys: openQueryKeyMask,
		Rows: uint32(strings.Count(inst.buf, "\n") + 1), Hint: "SELECT …",
	})
	inst.query.Render(sqleditor.Decoration{})
	for _, k := range res.Keys {
		if k.Code == keycodes.Escape {
			inst.want = wantedGesture{kind: gestureClose, key: inst.open}
		}
	}
	inst.watchKeyboard(c.CurrentApplicationState.StateManager.GetResponse(inst.query.TextHandle()).HasFocus())
}

// watchKeyboard closes the open cell when its field lost the keyboard and
// nothing was clicked. egui answers Escape in a text field by dropping its
// focus, before the field's key capture looks for one, so the press itself
// is not seen.
func (inst *cellEditing) watchKeyboard(focused bool) {
	switch {
	case focused:
		inst.hadFocus = true
	case inst.hadFocus && inst.place.click:
		inst.hadFocus = false
	case inst.hadFocus:
		inst.hadFocus = false
		inst.focusLost++
		inst.want = wantedGesture{kind: gestureClose, key: inst.open}
	}
}
