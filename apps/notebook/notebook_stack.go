package notebook

import (
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/mdblocks"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sqleditor"
)

// cellStack is the notebook on the desk as the person reads and edits it: the
// cells one under another, each edited where it stands (ADR-0433 SD2).
//
// One cell is selected and at most one is open. The open cell's text lives in
// its editor and reaches the notebook when the cell is closed or run, so a
// write to another cell meanwhile neither waits for the person nor touches
// what they type. What a cell's state is, who changed it and what can be done
// with it stands beside the cell (notebook_stack_draw.go).
type cellStack struct {
	ids *c.WidgetIdStack
	*desk

	// ask has the named queries run, through whatever path the window gives
	// a run; none is every query that needs it.
	ask func(names ...string)
	// say tells the person what came of a command.
	say func(note string)

	selected uint64
	// adding is a cell being written that is not in the notebook yet.
	adding *addedCell
	// want is the gesture of this frame and do the command clicked in it,
	// both carried out once the frame is drawn.
	want wantedGesture
	do   func()
	// taken says a control inside a cell took this frame's click: it selects
	// the cell and does not open it.
	taken bool

	// text draws the selected text cell and edits it; textKey is the cell it
	// holds, textWas its text as the editor was given it.
	text    *mdblocks.Editor
	textKey uint64
	textWas string
	// query is the editor of the open query or chart over buf, name the
	// query's name; bufWas and nameWas are what they were when it was opened,
	// and queryView names one opening, so that the undo of an earlier one
	// cannot bring its text back.
	query     *sqleditor.Editor
	assist    *play.SqlAssist
	assistFor assistKey
	assistGen uint64
	form      cellForm
	// constants are the queries drawn as fields, by cell.
	constants map[uint64]*constantsShown
	// typing says the keyboard is in a field of a cell that is not open, for
	// the frame: selecting that cell leaves it there.
	typing          bool
	buf, bufWas     string
	name, nameWas   string
	queryView       string
	openings        uint64
	unfolded        map[uint64]bool
	queriesUnfolded bool

	// suggested are the changes agents suggest and answer passes on the
	// person's answer to one (notebook_suggested.go).
	suggested []*suggestedChange
	answer    func(id string, accept bool)

	// comparing is the mark whose earlier text is shown, 0 for none.
	comparing uint64
	// clash is an undo of a cell that was changed since, and clashAt the
	// cell.
	clash   *takenBackError
	clashAt uint64

	keysFrame uint64
	place     placeKeeper
	// marginW is the room beside the cells, 0 where the window is too narrow
	// for a margin; docW is the cells'.
	marginW, docW float32

	// focusLost counts how often the open cell lost the keyboard with no
	// click: what a write to another cell must not cause.
	hadFocus  bool
	focusLost int
}

// addedKey is the identity of the cell that is being added.
const addedKey = ^uint64(0)

// addedCell is a cell being written before next, 0 for the end.
type addedCell struct {
	next     uint64
	kind     mdnotebook.CellKindE
	renderer string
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

// newCellStack takes the client the open query's completion asks, nil for none.
func newCellStack(ids *c.WidgetIdStack, client *play.Client) (inst *cellStack) {
	inst = &cellStack{ids: ids, ask: func(...string) {}, say: func(string) {}, answer: func(string, bool) {}}
	inst.desk = newDesk(ids, notebookview.Options{
		Statements: notebookview.StatementsShown, StatusHidden: true, ProblemsHidden: true, Plain: true,
		Cell: inst.renderCell, LinkHover: inst.figureHover, Controls: inst.isOpen, Picked: inst.picked,
	})
	inst.desk.changed = inst.cellsChanged
	inst.text = mdblocks.New(ids, "text", mdblocks.Opts{HintText: "Write text…", Flush: true})
	inst.query = sqleditor.New(ids, "query")
	inst.assist = play.NewSqlAssist(ids, "query-completion", client)
	return
}

func (inst *cellStack) close() {
	inst.assist.Close()
	inst.desk.close()
}

// reset drops what is selected and open, for another notebook.
func (inst *cellStack) reset() {
	inst.setOpen(0)
	inst.selected, inst.textKey, inst.comparing = 0, 0, 0
	inst.adding, inst.clash, inst.do = nil, nil, nil
	inst.want = wantedGesture{}
	inst.unfolded, inst.constants = nil, nil
	inst.hadFocus = false
	inst.place = placeKeeper{}
}

// isOpen says the person has cell i open, and so may want its chart's
// controls.
func (inst *cellStack) isOpen(i int) bool {
	return i < len(inst.keys) && inst.open != 0 && inst.keys[i] == inst.open
}

// openKey is the cell the person types into, 0 for none.
func (inst *cellStack) openKey() uint64 {
	if inst.adding != nil {
		return addedKey
	}
	return inst.open
}

// cellsChanged is told which cells a write changed, before it is drawn.
func (inst *cellStack) cellsChanged(changed map[uint64]bool) {
	inst.place.change(inst.keys, changed, inst.openKey() != 0)
}

// shownText is cell i as it is drawn: a figure in it reads as its value.
func (inst *cellStack) shownText(i int) string {
	if nb := inst.view.Notebook(); nb != nil && len(nb.Cells) == len(inst.nb.Cells) {
		return nb.Text(i)
	}
	return inst.nb.Text(i)
}

// loadText hands a text cell to the block editor, which draws it while it is
// selected; a cell of another kind, or none, leaves the editor idle.
func (inst *cellStack) loadText(key uint64) {
	inst.textKey = 0
	if i := inst.indexOf(key); i >= 0 && inst.nb.Cells[i].Kind == mdnotebook.CellKindProse {
		inst.textKey, inst.textWas = key, inst.shownText(i)
		inst.text.SetSource(inst.textWas)
	}
}

// typed is the open cell as it stands in its editor, and whether that differs
// from what was opened.
func (inst *cellStack) typed() (spec mdnotebook.CellSpec, changed bool) {
	if a := inst.adding; a != nil {
		spec = mdnotebook.CellSpec{Kind: a.kind, Renderer: a.renderer, Name: inst.name, Text: inst.buf}
		if a.kind == mdnotebook.CellKindProse {
			spec.Text = inst.text.Source()
		}
		return spec, strings.TrimSpace(spec.Text) != ""
	}
	i := inst.indexOf(inst.open)
	if i < 0 {
		return
	}
	cell := &inst.nb.Cells[i]
	spec = mdnotebook.CellSpec{Kind: cell.Kind, Text: inst.buf, Name: inst.name, Renderer: cell.Renderer}
	if cell.Kind == mdnotebook.CellKindProse {
		spec.Text = inst.text.Source()
		return spec, spec.Text != inst.textWas
	}
	return spec, spec.Text != inst.bufWas || spec.Name != inst.nameWas
}

// commit writes what was typed into the notebook, as the person's. The cell
// stays open; one that was being added is a cell from here on. A text the
// notebook cannot hold changes nothing and is the error.
func (inst *cellStack) commit() (err error) {
	spec, changed := inst.typed()
	if !changed {
		return nil
	}
	if inst.adding == nil {
		i := inst.indexOf(inst.open)
		var text []byte
		if strings.TrimSpace(spec.Text) == "" {
			text, err = mdnotebook.RemoveCell(inst.nb, i)
		} else {
			text, err = mdnotebook.ReplaceCell(inst.nb, i, spec)
		}
		if err == nil {
			err = inst.nameTaken(spec, i)
		}
		if err == nil {
			_, err = inst.changeText(thePerson, string(text), "")
		}
		if err != nil {
			return err
		}
		inst.textWas, inst.bufWas, inst.nameWas = inst.text.Source(), inst.buf, inst.name
		if inst.indexOf(inst.open) < 0 {
			inst.setOpen(0)
			inst.selected = inst.keyAt(min(i, len(inst.keys)-1))
		}
		return nil
	}
	at := len(inst.nb.Cells)
	if i := inst.indexOf(inst.adding.next); i >= 0 {
		at = i
	}
	if err = inst.nameTaken(spec, -1); err != nil {
		return err
	}
	text, err := mdnotebook.InsertCell(inst.nb, at, spec)
	if err != nil {
		return err
	}
	if _, err = inst.changeText(thePerson, string(text), ""); err != nil {
		return err
	}
	inst.adding = nil
	inst.selected = inst.keyAt(min(at, len(inst.keys)-1))
	inst.setOpen(inst.selected)
	if spec.Kind != mdnotebook.CellKindProse {
		inst.unfold(inst.selected)
	}
	inst.bufWas, inst.nameWas = inst.buf, inst.name
	return nil
}

// nameTaken refuses a query whose name another one has: which of the two a
// chart reads would be a matter of order.
func (inst *cellStack) nameTaken(spec mdnotebook.CellSpec, at int) (err error) {
	if spec.Kind != mdnotebook.CellKindRecord {
		return nil
	}
	for i := range inst.nb.Cells {
		if c := &inst.nb.Cells[i]; i != at && c.Kind == mdnotebook.CellKindRecord && c.Name == spec.Name {
			return eh.Errorf("another query is named %s already", spec.Name) //boxer:lint disable=CS013 reason="the refusal reaches the person as text"
		}
	}
	return nil
}

func (inst *cellStack) keyAt(i int) uint64 {
	if i < 0 || i >= len(inst.keys) {
		return 0
	}
	return inst.keys[i]
}

// closeCell writes the open cell into the notebook and keeps it selected. A
// text the notebook cannot hold leaves the cell open and says why.
func (inst *cellStack) closeCell() (closed bool) {
	if inst.openKey() == 0 {
		return true
	}
	if err := inst.commit(); err != nil {
		inst.say("The cell stays open: " + errorBrief(err))
		return false
	}
	if inst.adding != nil {
		inst.selected = inst.adding.next // nothing was typed
	}
	inst.adding, inst.hadFocus = nil, false
	was := inst.openKey()
	inst.setOpen(0)
	inst.foldConstants(was)
	inst.text.Leave()
	inst.place.release()
	return true
}

func errorBrief(err error) string { return firstLine(err.Error(), maxFailureBrief) }

// openCell opens the cell with the caret at its end.
func (inst *cellStack) openCell(key uint64) {
	i := inst.indexOf(key)
	if i < 0 || inst.open == key {
		return
	}
	switch cell := &inst.nb.Cells[i]; cell.Kind {
	case mdnotebook.CellKindProse:
		if inst.textKey != key {
			inst.loadText(key)
		}
		inst.text.FocusAt(len(inst.text.Source()))
	case mdnotebook.CellKindRecord, mdnotebook.CellKindPresentation:
		inst.openQuery(cell.Name, strings.TrimRight(cell.Body, "\n"))
	default:
		inst.say("A recording is changed in the source: View, then Source.")
		return
	}
	inst.setOpen(key)
}

func (inst *cellStack) openQuery(name string, body string) {
	inst.openings++
	inst.buf, inst.bufWas = body, body
	inst.name, inst.nameWas = name, name
	inst.queryView = strconv.FormatUint(inst.openings, 10)
	inst.query.FocusAt(len(inst.buf))
}

func (inst *cellStack) unfold(key uint64) {
	if inst.unfolded == nil {
		inst.unfolded = make(map[uint64]bool)
	}
	inst.unfolded[key] = true
}

// add starts a cell before the cell next, 0 for the end. Text beside a text
// cell is more of that cell, so that one is opened instead.
func (inst *cellStack) add(next uint64, kind mdnotebook.CellKindE, renderer string) {
	if inst.nb == nil || !inst.closeCell() {
		return
	}
	at := len(inst.nb.Cells)
	if i := inst.indexOf(next); i >= 0 {
		at = i
	}
	if kind == mdnotebook.CellKindProse {
		for _, i := range []int{at - 1, at} {
			if i >= 0 && i < len(inst.nb.Cells) && inst.nb.Cells[i].Kind == mdnotebook.CellKindProse {
				inst.selected = inst.keys[i]
				inst.loadText(inst.keys[i])
				if i == at {
					inst.text.FocusAt(0)
					inst.setOpen(inst.keys[i])
				} else {
					inst.openCell(inst.keys[i])
				}
				return
			}
		}
	}
	inst.selected = 0
	inst.adding = &addedCell{next: next, kind: kind, renderer: renderer}
	switch kind {
	case mdnotebook.CellKindProse:
		inst.textKey = addedKey
		inst.text.SetSource("")
		inst.text.FocusAt(0)
	case mdnotebook.CellKindRecord:
		if renderer == addedConstants {
			// The two values are there to be changed: the cell is in the
			// notebook at once, and shows them as fields when it is left.
			inst.openQuery(inst.freeNameOf("settings"), constantsStarter)
			inst.addAtOnce()
			break
		}
		inst.openQuery(inst.freeName(), "")
	default:
		inst.openQuery("", inst.chartOf(at, renderer))
		if inst.buf != "" {
			// There is something to show: the cell is in the notebook at
			// once, with its picture under what is changed about it.
			inst.addAtOnce()
		}
	}
	if !inst.place.inView(next) {
		inst.want = wantedGesture{}
	}
	c.RequestRepaint()
}

// addAtOnce puts the cell that is being added into the notebook as it stands.
func (inst *cellStack) addAtOnce() {
	inst.bufWas = ""
	if err := inst.commit(); err != nil {
		inst.say("Nothing was added: " + errorBrief(err))
	}
}

// freeNameOf is name, or name with a number after it where a query has it.
func (inst *cellStack) freeNameOf(name string) string {
	have := queriesOf(inst.nb)
	for free, n := name, 2; ; n++ {
		if !slices.Contains(have, free) {
			return free
		}
		free = name + "_" + strconv.Itoa(n)
	}
}

// freeName is a name no query has.
func (inst *cellStack) freeName() string {
	have := queriesOf(inst.nb)
	for n := len(have) + 1; ; n++ {
		if name := "query_" + strconv.Itoa(n); !slices.Contains(have, name) {
			return name
		}
	}
}

// chartOf is the statement a chart put in before cell at starts from: all of
// the query above it.
func (inst *cellStack) chartOf(at int, renderer string) string {
	for i := min(at, len(inst.nb.Cells)) - 1; i >= 0; i-- {
		if cell := &inst.nb.Cells[i]; cell.Kind == mdnotebook.CellKindRecord {
			all := "SELECT * FROM " + cell.Name
			schema := inst.columnsOf(cell.Name)
			if renderer != chartRenderer || schema == nil {
				return all
			}
			if form, err := mdnotebook.ReadCellForm(all); err == nil {
				if picked, err := form.ReadFrom(cell.Name, chartPicks(schema)); err == nil {
					return picked
				}
			}
			return all
		}
	}
	return ""
}

// remove takes the cell out of the notebook; Undo puts it back.
func (inst *cellStack) remove(key uint64) {
	i := inst.indexOf(key)
	if i < 0 || !inst.closeCell() {
		return
	}
	if i = inst.indexOf(key); i < 0 {
		return
	}
	title := cellTitle(inst.nb, i)
	text, err := mdnotebook.RemoveCell(inst.nb, i)
	if err == nil {
		_, err = inst.changeText(thePerson, string(text), "")
	}
	if err != nil {
		inst.say("Nothing was removed: " + errorBrief(err))
		return
	}
	inst.selected = inst.keyAt(min(i, len(inst.keys)-1))
	inst.loadText(inst.selected)
	inst.say("Removed " + title + ". Undo puts it back.")
}

// move puts the cell by places further down, up for a negative one.
func (inst *cellStack) move(key uint64, by int) {
	if !inst.closeCell() {
		return
	}
	i := inst.indexOf(key)
	j := i + by
	if i < 0 || j < 0 || j >= len(inst.nb.Cells) || i == j {
		return
	}
	lo, hi := min(i, j), max(i, j)
	var texts []string
	for k := lo; k <= hi; k++ {
		texts = append(texts, strings.Trim(inst.nb.Text(k), "\n"))
	}
	one := texts[i-lo]
	texts = slices.Delete(texts, i-lo, i-lo+1)
	texts = slices.Insert(texts, j-lo, one)
	text, err := mdnotebook.ReplaceSpan(inst.nb, lo, hi+1, []byte(strings.Join(texts, "\n\n")))
	if err == nil {
		err = inst.moveTo(string(text), key, i, j)
	}
	if err != nil {
		inst.say("Nothing was moved: " + errorBrief(err))
	}
}

// moveTo writes a text in which the cell of key stands at j in place of i,
// and has it keep its identity, which a comparison of the texts cannot tell.
func (inst *cellStack) moveTo(text string, key uint64, i int, j int) (err error) {
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	nb, err := mdnotebook.Read([]byte(text))
	if err != nil {
		return err
	}
	if len(nb.Cells) != len(inst.keys) {
		// Two texts met and are one now.
		_, err = inst.changeText(thePerson, text, "")
		if err == nil && inst.indexOf(inst.selected) < 0 {
			inst.selected = inst.keyAt(min(j, len(inst.keys)-1))
		}
		return err
	}
	keys := slices.Delete(slices.Clone(inst.keys), i, i+1)
	keys = slices.Insert(keys, j, key)
	return inst.settleText(func() error { return inst.adoptMoved(nb, keys) })
}

// step undoes or redoes the person's last change.
func (inst *cellStack) step(redo bool) {
	if !inst.closeCell() {
		return
	}
	do, verb, none := inst.undo, "Undone.", "There is nothing of yours to undo."
	if redo {
		do, verb, none = inst.redo, "Done again.", "There is nothing to redo."
	}
	did := false
	err := inst.settleText(func() (err error) {
		did, err = do()
		return
	})
	switch e := err.(type) {
	case nil:
		if !did {
			verb = none
		}
		inst.selected = inst.keyAt(max(inst.indexOf(inst.selected), 0))
		inst.loadText(inst.selected)
		inst.say(verb)
	case *takenBackError:
		inst.clash, inst.clashAt = e, inst.clashCell()
		inst.view.ScrollToCell(max(inst.indexOf(inst.clashAt), 0))
	default:
		inst.say("Nothing was undone: " + errorBrief(err))
	}
}

// clashCell is a cell of the change that cannot be taken back.
func (inst *cellStack) clashCell() uint64 {
	if len(inst.undone) == 0 {
		return 0
	}
	for _, ch := range inst.undone[len(inst.undone)-1].changes {
		for _, c := range ch.new {
			if inst.indexOf(c.key) >= 0 {
				return c.key
			}
		}
	}
	return 0
}

// settleMark keeps or reverts an agent's change.
func (inst *cellStack) settleMark(id uint64, revert bool) {
	if inst.comparing == id {
		inst.comparing = 0
	}
	if !revert {
		inst.keep(id)
		return
	}
	if !inst.closeCell() {
		return
	}
	err := inst.settleText(func() error { return inst.revert(id) })
	if clash, is := err.(*takenBackError); is {
		inst.say("Nothing was reverted: " + clash.Error() + ".")
		return
	}
	if err != nil {
		inst.say("Nothing was reverted: " + errorBrief(err))
		return
	}
	inst.loadText(inst.selected)
	inst.say("Reverted. Undo brings the change back.")
}

// nextMark selects the next change of an agent's below the selection, from
// the top again after the last.
func (inst *cellStack) nextMark() {
	marks := inst.marksInOrder()
	if len(marks) == 0 {
		return
	}
	at := inst.indexOf(inst.selected)
	next := marks[0]
	for _, m := range marks {
		if i := inst.indexOf(m.cell()); i > at {
			next = m
			break
		}
	}
	i := inst.indexOf(next.cell())
	if i < 0 {
		i = len(inst.keys) - 1
	}
	inst.want = wantedGesture{kind: gestureSelect, key: inst.keyAt(i), scroll: true}
}

// goTo selects the cell and brings it into view.
func (inst *cellStack) goTo(key uint64) {
	inst.want = wantedGesture{kind: gestureSelect, key: key, scroll: true}
	c.RequestRepaint()
}

// after is the cell under the cell key, 0 for the end: where a cell put in
// below it goes before.
func (inst *cellStack) after(key uint64) uint64 {
	if i := inst.indexOf(key); i >= 0 {
		return inst.keyAt(i + 1)
	}
	return 0
}

// runCell runs the query of the cell, or the ones a chart or a text reads,
// with what was typed.
func (inst *cellStack) runCell(key uint64) {
	if err := inst.commit(); err != nil {
		inst.say("Nothing was run: " + errorBrief(err))
		return
	}
	if key == addedKey {
		key = inst.open
	}
	i := inst.indexOf(key)
	if i < 0 {
		return
	}
	names := []string{inst.nb.Cells[i].Name}
	if inst.nb.Cells[i].Kind != mdnotebook.CellKindRecord {
		names = inst.view.Reads(i)
	}
	if len(names) == 0 {
		inst.say("This cell reads no query.")
		return
	}
	inst.ask(names...)
}

// apply carries out the frame's gesture and command. It runs after the frame
// is drawn: a cell never changes its drawing halfway through one.
func (inst *cellStack) apply() {
	w, do := inst.want, inst.do
	inst.want, inst.do, inst.taken = wantedGesture{}, nil, false
	if w.kind != gestureNone {
		inst.gesture(w)
	}
	inst.typing = false
	if do != nil {
		c.RequestRepaint()
		do()
	}
}

func (inst *cellStack) gesture(w wantedGesture) {
	c.RequestRepaint()
	if w.key != inst.openKey() || w.kind == gestureClose || w.kind == gestureDeselect {
		if !inst.closeCell() {
			return
		}
	}
	switch w.kind {
	case gestureSelect, gestureOpen:
		if inst.indexOf(w.key) >= 0 {
			inst.selected = w.key
		}
		if w.scroll {
			inst.view.ScrollToCell(inst.indexOf(w.key))
		}
	case gestureDeselect:
		inst.selected = 0
	}
	if inst.openKey() == 0 {
		inst.loadText(inst.selected)
	}
	if w.kind == gestureOpen {
		inst.openCell(w.key)
	}
	if inst.openKey() == 0 && inst.keysFrame != 0 && !inst.typing {
		c.RequestFocus(inst.keysFrame)
	}
}

// Modifier bits of a captured key.
const (
	modShift = 1 << 0
	modCtrl  = 1 << 1
	modCmd   = 1 << 3
)

var (
	cellKeyMask = keycodes.MaskOf(keycodes.ArrowUp, keycodes.ArrowDown, keycodes.Enter, keycodes.Escape,
		keycodes.Delete, keycodes.KeyZ, keycodes.KeyY)
	openQueryKeyMask   = keycodes.MaskOf(keycodes.Escape)
	openQueryChordMask = keycodes.MaskOf(keycodes.Enter)
)

// applyKeys reads the keys the cells took while none was open.
func (inst *cellStack) applyKeys() {
	if inst.keysFrame == 0 || inst.openKey() != 0 || len(inst.keys) == 0 {
		return
	}
	for _, k := range c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(inst.keysFrame)) {
		inst.key(k)
	}
}

func (inst *cellStack) key(k c.CapturedKey) {
	i := inst.indexOf(inst.selected)
	ctrl, shift := k.Mods&(modCtrl|modCmd) != 0, k.Mods&modShift != 0
	key := inst.selected
	switch k.Code {
	case keycodes.ArrowUp, keycodes.ArrowDown:
		by := 1
		if k.Code == keycodes.ArrowUp {
			by = -1
		}
		if ctrl && shift {
			inst.do = func() { inst.move(key, by) }
			return
		}
		next := inst.keys[min(max(i+by, 0), len(inst.keys)-1)]
		inst.want = wantedGesture{kind: gestureSelect, key: next, scroll: !inst.place.inView(next)}
	case keycodes.Enter:
		switch {
		case i < 0:
		case ctrl:
			inst.do = func() { inst.runCell(key) }
		default:
			inst.want = wantedGesture{kind: gestureOpen, key: key}
		}
	case keycodes.Escape:
		inst.want = wantedGesture{kind: gestureDeselect}
	case keycodes.Delete:
		if i >= 0 {
			inst.do = func() { inst.remove(key) }
		}
	case keycodes.KeyZ:
		if ctrl {
			inst.do = func() { inst.step(shift) }
		}
	case keycodes.KeyY:
		if ctrl {
			inst.do = func() { inst.step(true) }
		}
	}
}
