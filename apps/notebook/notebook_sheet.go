package notebook

import (
	"slices"
	"strings"
	"time"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// textMaxBytes bounds the text the window holds. A revision is a whole text,
// so nbdraft.MaxRevisions of them are the window's memory.
const textMaxBytes = 1 << 20

// writerPerson is a revision's writer when it is the person at the window.
const writerPerson = "person"

// sheet is the notebook in the window as two writers change it (ADR-0433):
// the text and its revisions, an identity per cell, what an agent changed
// that the person has not settled, and the person's own undo. It draws
// nothing and asks no server.
//
// Every write goes through adopt, whoever made it. The identities are what
// everything else hangs on: a place among the cells moves when a cell is
// written in above it.
type sheet struct {
	draft nbdraft.Draft
	nb    *mdnotebook.Notebook
	// keys are the cells' identities, one per cell of nb; 0 is no cell.
	keys    []uint64
	lastKey uint64
	// hashes are nb's statements by record, and stmts their order, to tell an
	// outdated result by.
	hashes map[string]string
	stmts  mdnotebook.Statements

	// open is the cell the person is editing, 0 for none: no other writer
	// changes it.
	open uint64
	// marks are the agents' changes the person has not settled.
	marks    []*cellMark
	lastMark uint64
	// turned are the cells an agent was turned away from.
	turned map[uint64]turnedAway

	undone, redone []personChange
}

// cellText is one cell as it stood in a text.
type cellText struct {
	key  uint64
	text string
}

// cellChange is one stretch of neighbouring cells a write changed: the cells
// that stood there and the ones that stand there now. Nothing in old is an
// insertion, nothing in new a removal.
type cellChange struct {
	old, new []cellText
	// prev and next are the cells beside the stretch, 0 for none: where a
	// removed one stood.
	prev, next uint64
}

// cellMark is an agent's change until the person settles it.
type cellMark struct {
	id uint64
	cellChange
	by   string
	note string
	at   time.Time
}

// at is the cell the mark is drawn on: the first changed one, or, for a
// removal, the one after it; 0 is the end of the notebook.
func (inst *cellMark) cell() uint64 {
	if len(inst.new) > 0 {
		return inst.new[0].key
	}
	return inst.next
}

type turnedAway struct {
	by string
	at time.Time
}

// personChange is one write of the person's, to be taken back.
type personChange struct{ changes []cellChange }

// writer is who writes.
type writer struct {
	by    string
	agent bool
	// accepted says the person accepted the write before it was made.
	accepted bool
}

var thePerson = writer{by: writerPerson}

// openCellError says a write would change the cell the person is editing.
type openCellError struct{ cell string }

func (inst *openCellError) Error() string {
	return "the person is editing " + inst.cell + ": nothing was written. Write another cell, or wait until they are done"
}

// takenBackError says a change cannot be taken back because the cells it is
// in were changed since.
type takenBackError struct {
	// left is what the change made of the cells, now what they hold, was
	// what taking it back would put there.
	left, now, was string
}

func (inst *takenBackError) Error() string {
	return "the cell was changed again since"
}

// load makes text the sheet's, with the revisions history holds before it.
// A text that is not a notebook leaves the sheet without one and is the
// error.
func (inst *sheet) load(name string, text string, history string) (err error) {
	*inst = sheet{draft: nbdraft.Draft{Limit: textMaxBytes}, lastKey: inst.lastKey}
	if err = inst.draft.Restore(name, text, history); err != nil {
		return
	}
	nb, err := mdnotebook.Read([]byte(text))
	if err != nil {
		return
	}
	inst.nb = nb
	inst.keys = carryKeys(nil, nil, nb, &inst.lastKey)
	inst.hashes = mdnotebook.StatementHashes(nb)
	inst.stmts = mdnotebook.StatementsOf(nb)
	return nil
}

// text is the notebook's text.
func (inst *sheet) text() string {
	_, text := inst.draft.Head()
	return text
}

// revision is the number of the text on hand.
func (inst *sheet) revision() int {
	n, _ := inst.draft.Head()
	return n
}

// indexOf is where the cell stands, -1 for one that is gone.
func (inst *sheet) indexOf(key uint64) int {
	if key == 0 {
		return -1
	}
	return slices.Index(inst.keys, key)
}

// diffMaxProduct bounds the cells compared pairwise by changedSpans; a
// change past it is one stretch.
const diffMaxProduct = 1 << 18

// span is cells aLo to aHi of the text before that became bLo to bHi of the
// one after.
type span struct{ aLo, aHi, bLo, bHi int }

// changedSpans are the stretches of cells that differ, in order, by the
// longest common sequence of the cells' texts. For a and b cells between the
// common head and tail it takes a·b comparisons of strings, bounded by
// diffMaxProduct.
func changedSpans(was *mdnotebook.Notebook, next *mdnotebook.Notebook) (spans []span) {
	n, m := 0, len(next.Cells)
	if was != nil {
		n = len(was.Cells)
	}
	lo := 0
	for lo < n && lo < m && was.Text(lo) == next.Text(lo) {
		lo++
	}
	for n > lo && m > lo && was.Text(n-1) == next.Text(m-1) {
		n--
		m--
	}
	if n == lo && m == lo {
		return nil
	}
	a, b := n-lo, m-lo
	if a == 0 || b == 0 || a*b > diffMaxProduct {
		return []span{{lo, n, lo, m}}
	}
	at, bt := make([]string, a), make([]string, b)
	for i := range at {
		at[i] = was.Text(lo + i)
	}
	for j := range bt {
		bt[j] = next.Text(lo + j)
	}
	// common[i][j] is the length of the longest common sequence of the
	// cells from i and from j on.
	common := make([][]int32, a+1)
	for i := range common {
		common[i] = make([]int32, b+1)
	}
	for i := a - 1; i >= 0; i-- {
		for j := b - 1; j >= 0; j-- {
			if at[i] == bt[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	i, j, si, sj := 0, 0, 0, 0
	flush := func() {
		if i > si || j > sj {
			spans = append(spans, span{lo + si, lo + i, lo + sj, lo + j})
		}
	}
	for i < a && j < b {
		switch {
		case at[i] == bt[j]:
			flush()
			i, j = i+1, j+1
			si, sj = i, j
		case common[i+1][j] >= common[i][j+1]:
			i++
		default:
			j++
		}
	}
	i, j = a, b
	flush()
	return
}

// splitSpan takes a stretch apart where the cells of its two sides can be
// told to be the same ones: as many before as after, each written anew in
// its place; or queries of one name.
func splitSpan(was *mdnotebook.Notebook, next *mdnotebook.Notebook, s span) (parts []span) {
	n := s.aHi - s.aLo
	if n == s.bHi-s.bLo {
		for k := range n {
			parts = append(parts, span{s.aLo + k, s.aLo + k + 1, s.bLo + k, s.bLo + k + 1})
		}
		return
	}
	for i := s.aLo; i < s.aHi; i++ {
		if was.Cells[i].Kind != mdnotebook.CellKindRecord {
			continue
		}
		for j := s.bLo; j < s.bHi; j++ {
			if c := &next.Cells[j]; c.Kind != mdnotebook.CellKindRecord || c.Name != was.Cells[i].Name {
				continue
			}
			for _, side := range []span{{s.aLo, i, s.bLo, j}, {i, i + 1, j, j + 1}, {i + 1, s.aHi, j + 1, s.bHi}} {
				switch {
				case side.aLo == side.aHi && side.bLo == side.bHi:
				case side.aHi == i+1 && side.aLo == i:
					parts = append(parts, side)
				default:
					parts = append(parts, splitSpan(was, next, side)...)
				}
			}
			return
		}
	}
	return []span{s}
}

// carryKeys gives the cells of next identities: a cell whose text is
// unchanged keeps its own, and so does one that was written anew in its
// place or is the query of the same name (splitSpan). The others get new
// ones.
func carryKeys(was *mdnotebook.Notebook, keys []uint64, next *mdnotebook.Notebook, last *uint64) (out []uint64) {
	out = make([]uint64, len(next.Cells))
	i, j := 0, 0
	keep := func(toA int) {
		for i < toA {
			out[j] = keys[i]
			i, j = i+1, j+1
		}
	}
	for _, whole := range changedSpans(was, next) {
		for _, s := range splitSpan(was, next, whole) {
			keep(s.aLo)
			if s.aHi-s.aLo == s.bHi-s.bLo {
				keep(s.aHi)
				continue
			}
			for i, j = s.aHi, s.bLo; j < s.bHi; j++ {
				*last++
				out[j] = *last
			}
		}
	}
	keep(len(keys))
	return
}

// changesOf are the changes between two texts whose cells have the given
// identities.
func changesOf(was *mdnotebook.Notebook, wasKeys []uint64, next *mdnotebook.Notebook, keys []uint64) (changes []cellChange) {
	for _, whole := range changedSpans(was, next) {
		for _, s := range splitSpan(was, next, whole) {
			var ch cellChange
			for i := s.aLo; i < s.aHi; i++ {
				ch.old = append(ch.old, cellText{key: wasKeys[i], text: was.Text(i)})
			}
			for j := s.bLo; j < s.bHi; j++ {
				ch.new = append(ch.new, cellText{key: keys[j], text: next.Text(j)})
			}
			if s.bLo > 0 {
				ch.prev = keys[s.bLo-1]
			}
			if s.bHi < len(keys) {
				ch.next = keys[s.bHi]
			}
			if joined(ch.old) != joined(ch.new) {
				changes = append(changes, ch)
			}
		}
	}
	return
}

func joined(cells []cellText) string {
	texts := make([]string, len(cells))
	for i := range cells {
		texts[i] = strings.Trim(cells[i].text, "\n")
	}
	return strings.Join(texts, "\n\n")
}

func holds(cells []cellText, key uint64) bool {
	return slices.ContainsFunc(cells, func(c cellText) bool { return c.key == key })
}

// cellTitle names cell i for a person or a writer that is told about it.
func cellTitle(nb *mdnotebook.Notebook, i int) string {
	if i < 0 || i >= len(nb.Cells) {
		return "a cell"
	}
	switch cell := &nb.Cells[i]; cell.Kind {
	case mdnotebook.CellKindRecord:
		return "the query " + cell.Name
	case mdnotebook.CellKindPresentation:
		if cell.Section != "" {
			return "the " + cell.Renderer + " under “" + cell.Section + "”"
		}
		return "the " + cell.Renderer
	case mdnotebook.CellKindMedia:
		return "the recording " + cell.Path
	}
	return "the text “" + firstWords(nb.Text(i)) + "”"
}

func firstWords(text string) string {
	words := strings.Fields(strings.TrimLeft(text, "# \n"))
	if len(words) > 5 {
		return strings.Join(words[:5], " ") + "…"
	}
	return strings.Join(words, " ")
}

// write makes text the notebook's, as w's. An unchanged text makes no
// revision. The text is refused when it is not a notebook, and when it would
// change the cell the person has open and w is not that person.
func (inst *sheet) write(w writer, text string, note string) (changed bool, err error) {
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if text == inst.text() {
		return false, nil
	}
	nb, err := mdnotebook.Read([]byte(text))
	if err != nil {
		return false, eh.Errorf("the text cannot be read as a notebook, and nothing was written: %w", err)
	}
	last := inst.lastKey
	keys := carryKeys(inst.nb, inst.keys, nb, &last)
	if err = inst.adopt(w, nb, keys, note, nbdraft.SourceAgent); err == nil {
		inst.lastKey = last
	}
	return err == nil, err
}

// adopt is the one place the notebook changes.
func (inst *sheet) adopt(w writer, nb *mdnotebook.Notebook, keys []uint64, note string, source nbdraft.SourceE) (err error) {
	if i := inst.indexOf(inst.open); w.agent && i >= 0 {
		if j := slices.Index(keys, inst.open); j < 0 || nb.Text(j) != inst.nb.Text(i) {
			inst.turnAway(inst.open, w)
			return &openCellError{cell: cellTitle(inst.nb, i)}
		}
	}
	if !w.agent && source == nbdraft.SourceAgent {
		source = nbdraft.SourcePerson
	}
	changes := changesOf(inst.nb, inst.keys, nb, keys)
	var names []string
	for _, ch := range changes {
		for _, c := range ch.new {
			names = append(names, cellTitle(nb, slices.Index(keys, c.key)))
		}
		if len(ch.new) == 0 {
			for _, c := range ch.old {
				names = append(names, cellTitle(inst.nb, inst.indexOf(c.key)))
			}
		}
	}
	if _, _, err = inst.draft.CommitCells(string(nb.Src), source, w.by, note, names); err != nil {
		return
	}
	inst.nb, inst.keys, inst.hashes, inst.stmts = nb, keys, mdnotebook.StatementHashes(nb), mdnotebook.StatementsOf(nb)
	if w.agent && !w.accepted {
		for _, ch := range changes {
			inst.mark(w, note, ch)
		}
		return
	}
	// What the person wrote over is settled, and so is a change they accepted:
	// it is theirs to undo.
	for _, ch := range changes {
		inst.marks = slices.DeleteFunc(inst.marks, func(m *cellMark) bool {
			return slices.ContainsFunc(ch.old, func(c cellText) bool { return holds(m.new, c.key) })
		})
	}
	if len(changes) > 0 {
		inst.undone = append(inst.undone, personChange{changes: changes})
		if over := len(inst.undone) - nbdraft.MaxRevisions; over > 0 {
			inst.undone = slices.Delete(inst.undone, 0, over)
		}
	}
	inst.redone = nil
	return
}

// mark notes an agent's change. One over cells that are marked already is
// one mark with it, whose earlier text is the one before the first of them:
// what the person last settled.
func (inst *sheet) mark(w writer, note string, ch cellChange) {
	var over []*cellMark
	inst.marks = slices.DeleteFunc(inst.marks, func(m *cellMark) bool {
		hit := slices.ContainsFunc(ch.old, func(c cellText) bool { return holds(m.new, c.key) })
		if hit {
			over = append(over, m)
		}
		return hit
	})
	next := &cellMark{cellChange: ch, by: w.by, note: note, at: time.Now()}
	if len(over) > 0 {
		pos := func(m *cellMark) int {
			if i := slices.IndexFunc(ch.old, func(c cellText) bool { return holds(m.new, c.key) }); i >= 0 {
				return i
			}
			return len(ch.old)
		}
		slices.SortStableFunc(over, func(a, b *cellMark) int { return pos(a) - pos(b) })
		// The cells of a mark the change left alone stay part of it.
		var before, after []cellText
		for _, c := range over[0].new {
			if holds(ch.old, c.key) {
				break
			}
			before = append(before, c)
		}
		tail := over[len(over)-1]
		for i := len(tail.new) - 1; i >= 0 && !holds(ch.old, tail.new[i].key); i-- {
			after = append([]cellText{tail.new[i]}, after...)
		}
		if len(before) > 0 {
			next.prev = over[0].prev
		}
		if len(after) > 0 {
			next.next = tail.next
		}
		next.new = slices.Concat(before, ch.new, after)
		next.old = nil
		done := make(map[*cellMark]bool)
		for _, c := range ch.old {
			i := slices.IndexFunc(over, func(m *cellMark) bool { return holds(m.new, c.key) })
			switch {
			case i < 0:
				next.old = append(next.old, c)
			case !done[over[i]]:
				done[over[i]] = true
				next.old = append(next.old, over[i].old...)
			}
		}
	}
	if joined(next.old) == joined(next.new) {
		return // back to what it was
	}
	inst.lastMark++
	next.id = inst.lastMark
	inst.marks = append(inst.marks, next)
}

// turnAway notes that w wanted to change the cell while the person had it.
func (inst *sheet) turnAway(key uint64, w writer) {
	if inst.turned == nil {
		inst.turned = make(map[uint64]turnedAway)
	}
	inst.turned[key] = turnedAway{by: w.by, at: time.Now()}
}

// setOpen says which cell the person has open. Opening one again answers the
// agent that was turned away from it.
func (inst *sheet) setOpen(key uint64) {
	if key != 0 && key != inst.open {
		delete(inst.turned, key)
	}
	inst.open = key
}

// marksInOrder are the marks from the top of the notebook down.
func (inst *sheet) marksInOrder() (marks []*cellMark) {
	at := func(m *cellMark) int {
		if i := inst.indexOf(m.cell()); i >= 0 {
			return i
		}
		return len(inst.keys)
	}
	marks = slices.Clone(inst.marks)
	slices.SortStableFunc(marks, func(a, b *cellMark) int { return at(a) - at(b) })
	return
}

// keep settles a mark: the agent's text stays. keepAll settles every one.
func (inst *sheet) keep(id uint64) {
	inst.marks = slices.DeleteFunc(inst.marks, func(m *cellMark) bool { return m.id == id })
}

func (inst *sheet) keepAll() { inst.marks = nil }

// placeOf is the stretch the change's new cells occupy, -1 when they are not
// there, side by side and as the change left them.
func placeOf(nb *mdnotebook.Notebook, keys []uint64, ch cellChange) (from int, to int, ok bool) {
	if len(ch.new) == 0 {
		if i := slices.Index(keys, ch.next); ch.next != 0 && i >= 0 {
			return i, i, true
		}
		if i := slices.Index(keys, ch.prev); ch.prev != 0 && i >= 0 {
			return i + 1, i + 1, true
		}
		return len(keys), len(keys), true
	}
	from = slices.Index(keys, ch.new[0].key)
	if from < 0 || from+len(ch.new) > len(keys) {
		return 0, 0, false
	}
	for k, c := range ch.new {
		if keys[from+k] != c.key || strings.Trim(nb.Text(from+k), "\n") != strings.Trim(c.text, "\n") {
			return 0, 0, false
		}
	}
	return from, from + len(ch.new), true
}

// textNow is what the cells of cells hold now, for a person who is told that
// they were changed.
func (inst *sheet) textNow(cells []cellText) string {
	var now []cellText
	for _, c := range cells {
		if i := inst.indexOf(c.key); i >= 0 {
			now = append(now, cellText{text: inst.nb.Text(i)})
		}
	}
	return joined(now)
}

// takeBack puts the earlier cells of changes back in place, under their
// earlier identities.
func (inst *sheet) takeBack(changes []cellChange) (nb *mdnotebook.Notebook, keys []uint64, err error) {
	nb, keys = inst.nb, inst.keys
	for _, ch := range slices.Backward(changes) {
		from, to, ok := placeOf(nb, keys, ch)
		if !ok {
			return nil, nil, &takenBackError{left: joined(ch.new), now: inst.textNow(ch.new), was: joined(ch.old)}
		}
		text, sErr := mdnotebook.ReplaceSpan(nb, from, to, []byte(joined(ch.old)))
		if sErr != nil {
			return nil, nil, sErr
		}
		if len(text) > 0 && text[len(text)-1] != '\n' {
			text = append(text, '\n')
		}
		next, rErr := mdnotebook.Read(text)
		if rErr != nil {
			return nil, nil, rErr
		}
		if want := len(keys) - (to - from) + len(ch.old); len(next.Cells) == want {
			old := make([]uint64, len(ch.old))
			for k := range ch.old {
				old[k] = ch.old[k].key
			}
			keys = slices.Concat(keys[:from:from], old, keys[to:])
		} else {
			// Text put back beside text reads as one cell with it.
			keys = carryKeys(nb, keys, next, &inst.lastKey)
		}
		nb = next
	}
	return
}

// revert puts back what stood where an agent's change is, as a revision of
// the person's.
func (inst *sheet) revert(id uint64) (err error) {
	i := slices.IndexFunc(inst.marks, func(m *cellMark) bool { return m.id == id })
	if i < 0 {
		return eh.Errorf("the change was settled already")
	}
	m := inst.marks[i]
	nb, keys, err := inst.takeBack([]cellChange{m.cellChange})
	if err != nil {
		return err
	}
	if err = inst.adopt(thePerson, nb, keys, "", nbdraft.SourceRevert); err != nil {
		return err
	}
	inst.keep(id)
	return nil
}

// revertTo makes the text of an earlier revision the notebook's, as w's. An
// agent's is refused while the person has a cell open.
func (inst *sheet) revertTo(w writer, n int) (err error) {
	text, kept := inst.draft.TextOf(n)
	if !kept {
		return eh.Errorf("there is no change %d any more: list_revisions names the ones kept", n)
	}
	if text == inst.text() {
		return nil
	}
	if err = inst.wholeText(w); err != nil {
		return
	}
	nb, err := mdnotebook.Read([]byte(text))
	if err != nil {
		return
	}
	if err = inst.adopt(w, nb, carryKeys(inst.nb, inst.keys, nb, &inst.lastKey), "", nbdraft.SourceRevert); err == nil {
		inst.draft.Revs[len(inst.draft.Revs)-1].RevertedTo = n
	}
	return
}

// wholeText is why w cannot write the text as a whole now, nil when they can.
func (inst *sheet) wholeText(w writer) (err error) {
	if i := inst.indexOf(inst.open); w.agent && i >= 0 {
		inst.turnAway(inst.open, w)
		return &openCellError{cell: cellTitle(inst.nb, i)}
	}
	return nil
}

func inverse(changes []cellChange) (back []cellChange) {
	for _, ch := range slices.Backward(changes) {
		back = append(back, cellChange{old: ch.new, new: ch.old, prev: ch.prev, next: ch.next})
	}
	return
}

// undo takes back the person's last change, and redo the last undo. A cell
// somebody changed since is a [takenBackError]: the change stays the next
// one to take back until forgetUndo.
func (inst *sheet) undo() (did bool, err error) { return inst.step(&inst.undone, &inst.redone) }
func (inst *sheet) redo() (did bool, err error) { return inst.step(&inst.redone, &inst.undone) }

func (inst *sheet) step(from *[]personChange, to *[]personChange) (did bool, err error) {
	if len(*from) == 0 {
		return false, nil
	}
	last := (*from)[len(*from)-1]
	nb, keys, err := inst.takeBack(last.changes)
	if err != nil {
		return false, err
	}
	undone, redone := inst.undone, inst.redone
	if err = inst.adopt(thePerson, nb, keys, "", nbdraft.SourceRevert); err != nil {
		return false, err
	}
	inst.undone, inst.redone = undone, redone
	*from = (*from)[:len(*from)-1]
	*to = append(*to, personChange{changes: inverse(last.changes)})
	return true, nil
}

// forgetUndo gives up on taking back the last change.
func (inst *sheet) forgetUndo() {
	if len(inst.undone) > 0 {
		inst.undone = inst.undone[:len(inst.undone)-1]
	}
}

// adoptMoved is adopt for a text in which the person moved a cell: keys say
// which cell is which.
func (inst *sheet) adoptMoved(nb *mdnotebook.Notebook, keys []uint64) (err error) {
	return inst.adopt(thePerson, nb, keys, "", nbdraft.SourcePerson)
}

// overwrite puts the earlier cells of the person's last change back over what
// somebody made of them since.
func (inst *sheet) overwrite() (err error) {
	if len(inst.undone) == 0 {
		return nil
	}
	ch := inst.undone[len(inst.undone)-1].changes
	now := slices.Clone(ch)
	for i := range now {
		var cells []cellText
		for _, c := range now[i].new {
			if at := inst.indexOf(c.key); at >= 0 {
				cells = append(cells, cellText{key: c.key, text: inst.nb.Text(at)})
			}
		}
		now[i].new = cells
	}
	nb, keys, err := inst.takeBack(now)
	if err != nil {
		return err
	}
	prevLen := len(inst.undone)
	if err = inst.adopt(thePerson, nb, keys, "", nbdraft.SourceRevert); err != nil {
		return err
	}
	if prevLen > 0 && prevLen <= len(inst.undone) {
		inst.undone = slices.Delete(inst.undone, prevLen-1, prevLen)
	}
	return nil
}
