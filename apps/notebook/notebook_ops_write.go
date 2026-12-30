package notebook

import (
	"errors"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// How an agent writes (ADR-0433 SD3). The person has the cell they opened and
// the agent has the others. A write to a cell names the text it replaces, and
// that is its precondition, so what else changed meanwhile does not matter. A
// write of the whole text is held to the host's revision check, and waits
// until nothing is being edited.

// InsertCellArgs is insert_cell's argument.
type InsertCellArgs struct {
	Before    *int32 `desc:"the cell to write before, as list_cells indexes it; left out or null, the cell is written after the last"`
	BeforeWas string `json:",omitzero" desc:"needed with Before: that cell's text as you read it (a query's statement will do), or its hash of list_cells. The new cell is written before the cell that has it, wherever that stands now"`
	Kind      string `desc:"prose, record or presentation"`
	Text      string `desc:"a prose cell's markdown, or the SQL statement of a record or a presentation cell, without its fence. A presentation cell only picks and names columns of one record; compute in the record"`
	Name      string `json:",omitzero" desc:"a record's name as SQL reads it: letters, digits and _, e.g. p99_by_hour, which the text holds as ^p99-by-hour. Later records, presentation cells and figures read the record by it"`
	Renderer  string `json:",omitzero" desc:"a presentation cell's renderer, as list_renderers names them"`
	Note      string `json:",omitzero" desc:"a few words on what the change is, which the person reads beside the cell"`
}

// ReplaceCellArgs is replace_cell's argument.
type ReplaceCellArgs struct {
	Cell     int32  `desc:"the cell to write anew, as list_cells indexes it"`
	Was      string `desc:"the cell's text as you read it (a query's statement will do), or its hash of list_cells: what you replace. Where the cell has another text now, nothing is written and the answer is a conflict"`
	Kind     string `desc:"prose, record or presentation"`
	Text     string `desc:"a prose cell's markdown, or the SQL statement of a record or a presentation cell, without its fence"`
	Name     string `json:",omitzero" desc:"a record's name"`
	Renderer string `json:",omitzero" desc:"a presentation cell's renderer"`
	Note     string `json:",omitzero" desc:"a few words on what the change is, which the person reads beside the cell"`
}

// RemoveCellArgs is remove_cell's argument.
type RemoveCellArgs struct {
	Cell int32  `desc:"the cell to remove, as list_cells indexes it"`
	Was  string `desc:"the cell's text as you read it (a query's statement will do), or its hash of list_cells"`
	Note string `json:",omitzero" desc:"a few words on what the change is"`
}

// CellInfo is one cell of list_cells.
type CellInfo struct {
	Cell      int32  `desc:"the cell's index; it moves when a cell above it comes or goes"`
	Hash      string `desc:"names the cell's text: what insert_cell, replace_cell and remove_cell take as the text you read"`
	Kind      string `desc:"prose, record, presentation or media"`
	Name      string `json:",omitzero" desc:"a record's name, as later cells and figures read it"`
	Renderer  string `json:",omitzero" desc:"a presentation cell's renderer"`
	Section   string `json:",omitzero" desc:"the last heading before a cell that is not prose"`
	FirstLine int32  `desc:"the cell's first line in the text, 1 for the text's first"`
	LastLine  int32  `desc:"its last line"`
	Preview   string `desc:"the start of the cell's first line, or of its statement"`
	State     string `json:",omitzero" desc:"where the results it shows stand: current, not run, edited, reads an edited query, running, failed or reading; empty for a cell that shows none"`
	Open      bool   `json:",omitzero" desc:"the person is editing the cell: a write to it is turned away until they are done"`
}

// Cells is list_cells' result.
type Cells struct {
	Revision  int32      `desc:"the revision the cells are of"`
	Cells     []CellInfo `json:",omitzero" desc:"the cells in document order; they tile the text, and prose between two other cells is one cell"`
	Truncated bool       `json:",omitzero" desc:"the notebook has more cells than the 400 listed"`
}

// hashLen is the length of a cell's short hash: 48 bits, among the few
// hundred cells of one notebook.
const hashLen = 12

// cellHash names a cell's text. The blank lines around a cell are not its
// text: they move with the cells beside it.
func cellHash(text string) string {
	return mdnotebook.BlobHash([]byte(strings.Trim(text, "\n")))[:hashLen]
}

// writerOf is who a call writes as: an agent's task, or the person.
func writerOf(call app.OperationCall) writer {
	if call.OnBehalfOf != nil || strings.HasPrefix(call.Writer, "task:") || call.LinkMarked() {
		by := call.Writer
		if by == "" {
			by = "task"
		}
		return writer{by: by, agent: true}
	}
	return thePerson
}

// refusalOf makes a write's failure the answer to a call: a conflict for what
// the person is editing, which clears, and a refusal otherwise.
func refusalOf(err error) error {
	var refusal *app.OperationRefusal
	var open *openCellError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refusal):
		return err
	case errors.As(err, &open):
		return app.ConflictOperation(err.Error())
	}
	return app.RefuseOperation(err.Error())
}

// whyNotWhole is why w may not replace the text, or the notebook, as a whole
// now: the person has part of it in an editor.
func (inst *App) whyNotWhole(w writer) (err error) {
	if !w.agent || inst.doc == nil {
		return nil
	}
	if inst.views.source.dirty() {
		return app.ConflictOperation("the person is editing the notebook's source: nothing was written. Wait until they have applied it")
	}
	if inst.nb == nil {
		return nil
	}
	if inst.cells.adding != nil {
		return app.ConflictOperation("the person is writing a new cell: nothing was written. Write single cells, or wait until they are done")
	}
	return refusalOf(inst.cells.wholeText(w))
}

// cellNamed finds the cell a write names by index and by the text it was
// read with. The text decides: the cell that has it is meant, wherever it
// stands now, and the index tells cells of one text apart. A query is named
// by its statement too, the way a write gives it; what the statement leaves
// out, the name or renderer on the fence, is then not checked. It hashes
// each cell once.
func (inst *App) cellNamed(cell int32, was string) (at int, err error) {
	nb := inst.nb
	if nb == nil || len(nb.Cells) == 0 {
		return -1, app.RefuseOperation(refuseEmpty)
	}
	was = strings.TrimSpace(was)
	if was == "" {
		return -1, app.RefuseOperation("name the text you read: the cell's text, or its hash of list_cells")
	}
	is := func(i int) bool {
		text, body := nb.Text(i), strings.TrimSpace(nb.Cells[i].Body)
		return strings.TrimSpace(text) == was || (body != "" && body == was) || cellHash(text) == was
	}
	at = int(cell)
	if at >= 0 && at < len(nb.Cells) && is(at) {
		return at, nil
	}
	found := -1
	for i := range nb.Cells {
		if !is(i) {
			continue
		}
		if found >= 0 {
			return -1, app.ConflictOperation("the cells moved, and several have the text you name: list_cells and name one by its index now")
		}
		found = i
	}
	if found >= 0 {
		return found, nil
	}
	if at < 0 || at >= len(nb.Cells) {
		return -1, app.ConflictOperation("no cell has the text you name, and there is none at " + strconv.Itoa(at) + ": the notebook has " +
			countOf(len(nb.Cells), "cell", "cells") + ". list_cells shows them")
	}
	return -1, app.ConflictOperation("cell " + strconv.Itoa(at) + ", " + cellTitle(nb, at) + ", does not have the text you name: it was changed since you read it, or you read another. " +
		"Read it with list_cells or get_document and write again; its hash is " + cellHash(nb.Text(at)))
}

// insertText, replaceText and removeText are the notebook's text with one cell
// written, or why it cannot be.
func (inst *App) insertText(in InsertCellArgs) (text string, err error) {
	spec, err := nbdraft.SpecOf(in.Kind, in.Text, in.Name, in.Renderer)
	if err != nil {
		return
	}
	return inst.insertSpec(in, spec)
}

func (inst *App) insertSpec(in InsertCellArgs, spec mdnotebook.CellSpec) (text string, err error) {
	if err = inst.cells.nameTaken(spec, -1); err != nil {
		return "", app.RefuseOperation(err.Error())
	}
	at := len(inst.nb.Cells)
	if in.Before != nil {
		if at, err = inst.cellNamed(*in.Before, in.BeforeWas); err != nil {
			return
		}
	}
	return textOr(mdnotebook.InsertCell(inst.nb, at, spec))
}

func (inst *App) replaceText(in ReplaceCellArgs) (text string, err error) {
	spec, err := nbdraft.SpecOf(in.Kind, in.Text, in.Name, in.Renderer)
	if err != nil {
		return
	}
	at, err := inst.cellNamed(in.Cell, in.Was)
	if err != nil {
		return
	}
	if err = inst.cells.nameTaken(spec, at); err != nil {
		return "", app.RefuseOperation(err.Error())
	}
	return textOr(mdnotebook.ReplaceCell(inst.nb, at, spec))
}

func (inst *App) removeText(in RemoveCellArgs) (text string, err error) {
	at, err := inst.cellNamed(in.Cell, in.Was)
	if err != nil {
		return
	}
	return textOr(mdnotebook.RemoveCell(inst.nb, at))
}

func textOr(text []byte, err error) (string, error) {
	if err != nil {
		return "", app.RefuseOperation(err.Error())
	}
	return string(text), nil
}

// writable makes the window ready for w to write into: one with nothing open
// begins a notebook.
func (inst *App) writable() (err error) {
	switch {
	case inst.doc == nil:
		inst.newNotebook()
	case inst.nb == nil:
		return app.RefuseOperation(refuseNotRead)
	}
	return nil
}

// write commits text as w's and answers with what a writer reads next.
func (inst *App) write(call app.OperationCall, text string, note string) (out nbdraft.Written, err error) {
	w := writerOf(call)
	w.accepted = inst.acceptedCall(call)
	changed, err := inst.setText(w, []byte(text), note)
	if err != nil {
		return out, refusalOf(err)
	}
	return inst.written(call, changed), nil
}

// written is a write's answer, kept until the write is drawn.
func (inst *App) written(call app.OperationCall, changed bool) (out nbdraft.Written) {
	st := inst.cells
	r := inst.readingNow()()
	out = nbdraft.Written{Revision: int32(st.revision()), Unchanged: !changed, Lines: int32(nbdraft.LineCount(r.Text))}
	if inst.nb != nil {
		out.Cells = int32(len(inst.nb.Cells))
	}
	if revs := st.draft.Revs; changed && len(revs) > 0 {
		out.FirstLine, out.LastLine = int32(revs[len(revs)-1].First), int32(revs[len(revs)-1].Last)
	}
	var truncated bool
	out.Problems = nbdraft.Cut(r.Problems, nbdraft.MaxProblemsRead, &truncated)
	inst.agents.hold(call, out)
	if changed && call.OnBehalfOf != nil {
		inst.takeTiles(call)
	}
	return
}

// agentCalls is what the catalog remembers of calls that settle later.
type agentCalls struct {
	// polls counts the window's frames, and busyAt is the last one in which a
	// run, or the drawing of its results, was under way.
	polls, busyAt uint64
	held          map[string]heldWrite
	scrolls       map[string]heldScroll
	runs          map[string]uint64
	collects      map[string]heldCollect
}

type heldCollect struct {
	seq uint64
	at  uint64
}

// heldWrite is a write's answer until it settles, and the frame it was made
// after.
type heldWrite struct {
	out nbdraft.Written
	at  uint64
}

type heldScroll struct {
	cell int
	at   uint64
}

// maxHeldCalls bounds the answers kept for calls whose settlement was never
// asked for.
const maxHeldCalls = 64

func heldKey(call app.OperationCall) string { return call.Writer + "\x00" + call.Key }

func (inst *agentCalls) hold(call app.OperationCall, out nbdraft.Written) {
	if inst.held == nil {
		inst.held = make(map[string]heldWrite)
	}
	if len(inst.held) >= maxHeldCalls {
		clear(inst.held)
	}
	inst.held[heldKey(call)] = heldWrite{out: out, at: inst.polls}
}

func (inst *agentCalls) holdRun(call app.OperationCall, seq uint64) {
	if inst.runs == nil {
		inst.runs = make(map[string]uint64)
	}
	if len(inst.runs) >= maxHeldCalls {
		clear(inst.runs)
	}
	inst.runs[heldKey(call)] = seq
}

func (inst *agentCalls) holdCollect(call app.OperationCall, seq uint64) {
	if inst.collects == nil {
		inst.collects = make(map[string]heldCollect)
	}
	if len(inst.collects) >= maxHeldCalls {
		clear(inst.collects)
	}
	inst.collects[heldKey(call)] = heldCollect{seq: seq, at: inst.polls}
}

// settleWrite says a write is drawn. Queries read a view the host takes
// before a frame's body: a write that answered in its own frame would have
// its caller's next read answered as for the text before it.
func (inst *App) settleWrite(call app.OperationCall) (out nbdraft.Written, settled bool, err error) {
	h, ok := inst.agents.held[heldKey(call)]
	if ok && inst.agents.polls <= h.at+1 {
		c.RequestRepaint()
		return
	}
	if !ok {
		h.out = nbdraft.Written{Revision: int32(inst.cells.revision()), Lines: int32(nbdraft.LineCount(inst.cells.sheet.text()))}
	}
	delete(inst.agents.held, heldKey(call))
	return h.out, true, nil
}

// showCell brings cell i into view and selects it.
func (inst *App) showCell(call app.OperationCall, cell int32) (err error) {
	if inst.nb == nil || len(inst.nb.Cells) == 0 {
		return app.RefuseOperation(refuseEmpty)
	}
	if n := len(inst.nb.Cells); cell < 0 || int(cell) >= n {
		return app.RefuseOperation("the notebook has " + countOf(n, "cell", "cells") + ", 0 to " + strconv.Itoa(n-1) + "; list_cells lists them with their indexes")
	}
	if inst.cells.openKey() != 0 {
		return app.ConflictOperation("the person is editing a cell, which showing another would take from them: wait until they are done")
	}
	inst.views.show(viewNotebook)
	inst.cells.goTo(inst.cells.keyAt(int(cell)))
	if inst.agents.scrolls == nil {
		inst.agents.scrolls = make(map[string]heldScroll)
	}
	if len(inst.agents.scrolls) >= maxHeldCalls {
		clear(inst.agents.scrolls)
	}
	inst.agents.scrolls[heldKey(call)] = heldScroll{cell: int(cell), at: inst.agents.polls}
	return nil
}

// scrollFrames is how many frames a scroll takes: the gesture is carried out
// in the first, sent in the second, laid out in the third and read back in
// the fourth.
const scrollFrames = 4

// settleScroll says a show_cell is done: the scroll was sent and laid
// out, so a window tree read next holds the cell where it now stands.
func (inst *App) settleScroll(call app.OperationCall) (out CellInfo, settled bool, err error) {
	h, ok := inst.agents.scrolls[heldKey(call)]
	if ok && (inst.agents.polls < h.at+scrollFrames) {
		c.RequestRepaint()
		return
	}
	delete(inst.agents.scrolls, heldKey(call))
	if infos := inst.cellInfos(); ok && h.cell < len(infos) {
		out = infos[h.cell]
	}
	return out, true, nil
}

// cellInfos describes the cells for a writer. It reads the text once.
func (inst *App) cellInfos() (out []CellInfo) {
	st := inst.cells
	for i, info := range nbdraft.CellInfos(inst.nb) {
		cell := CellInfo{Cell: info.Cell, Hash: cellHash(inst.nb.Text(i)), Kind: info.Kind, Name: info.Name, Renderer: info.Renderer, Section: info.Section,
			FirstLine: info.FirstLine, LastLine: info.LastLine, Preview: info.Preview, Open: st.keyAt(i) != 0 && st.keyAt(i) == st.open}
		if i < len(st.cells) && st.cells[i].name != "" {
			cell.State = st.cells[i].state.String()
		}
		out = append(out, cell)
	}
	return
}
