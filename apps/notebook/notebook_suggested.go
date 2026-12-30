package notebook

import (
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/suggestions"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/linediff"
)

// What an agent suggests is drawn on the cell it would change, with Accept and
// Reject (ADR-0433 SD7). The window works out what the write would do to the
// text on hand, by the code that will carry it out, and passes on the answer;
// the host decides on it and sends the write, which then comes in like any
// other. What the window does not draw, a new name or another notebook, the
// host asks about in its card.

// suggestedChange is one suggested write as it would change the text on hand.
type suggestedChange struct {
	suggestions.Change
	note    string
	changes []cellChange
	// why is why it cannot be applied to the text on hand, "" when it can.
	why string
	// at is the cell it is drawn at: under it, or above it for one that
	// starts with a new cell; 0 is the end of the notebook.
	at    uint64
	above bool
	diff  []linediff.Line
	// docId, revision and stale are what it was worked out for.
	docId    uint64
	revision int
	stale    bool
}

// nextText is the text a write of the catalog makes of the notebook on hand,
// and the writer's note. It is what the write's handler commits, so a
// suggestion shows what accepting it does. drawn is false for an operation
// that is not one of these.
func (inst *App) nextText(op string, args []byte) (text string, note string, drawn bool, err error) {
	switch op {
	case opInsertCell:
		var in InsertCellArgs
		if in, err = buscodec.Decode[InsertCellArgs](args); err == nil {
			text, err = inst.insertText(in)
		}
		return text, in.Note, true, err
	case opReplaceCell:
		var in ReplaceCellArgs
		if in, err = buscodec.Decode[ReplaceCellArgs](args); err == nil {
			text, err = inst.replaceText(in)
		}
		return text, in.Note, true, err
	case opRemoveCell:
		var in RemoveCellArgs
		if in, err = buscodec.Decode[RemoveCellArgs](args); err == nil {
			text, err = inst.removeText(in)
		}
		return text, in.Note, true, err
	case opEditDraft:
		var in nbdraft.EditDraftArgs
		if in, err = buscodec.Decode[nbdraft.EditDraftArgs](args); err == nil {
			text, err = nbdraft.EditAll(inst.cells.sheet.text(), in)
		}
		return text, in.Note, true, err
	case opWriteDraft:
		in, dErr := buscodec.Decode[nbdraft.WriteDraftArgs](args)
		return in.Text, in.Note, true, dErr
	}
	return
}

// drawsSuggestion says the window shows a suggested call of the operation.
func drawsSuggestion(op string) bool {
	return slices.Contains([]string{opInsertCell, opReplaceCell, opRemoveCell, opEditDraft, opWriteDraft}, op)
}

// readSuggested takes in what is suggested to the window, says what became of
// what was answered, and tells the host what the frame shows.
func (inst *App) readSuggested() {
	st := inst.cells
	was := st.suggested
	st.suggested = nil
	var shown []string
	for _, ch := range inst.suggestedTo.List() {
		switch ch.State {
		case suggestions.StateApplied:
			inst.setNote("Accepted. Undo takes it back.")
			continue
		case suggestions.StateRejected:
			inst.setNote("Rejected. The notebook is as it was.")
			continue
		case suggestions.StateFailed, suggestions.StateWithdrawn:
			inst.setNote(ch.Outcome)
			continue
		}
		if inst.nb == nil || !drawsSuggestion(ch.Operation) {
			continue
		}
		s := &suggestedChange{}
		if i := slices.IndexFunc(was, func(o *suggestedChange) bool { return o.Id == ch.Id }); i >= 0 {
			s = was[i]
		}
		s.Change = ch
		inst.workOut(s)
		st.suggested = append(st.suggested, s)
		if ch.State == suggestions.StateWaiting {
			shown = append(shown, ch.Id)
		}
		switch {
		case ch.State == suggestions.StateRunning:
			// No input tells the frame that the write came in.
			c.RequestRepaint()
		case ch.Settling > 0:
			c.RequestRepaintAfter(ch.Settling.Seconds())
		}
	}
	inst.suggestedTo.Drawn(shown)
}

// workOut finds what s would change in the text on hand. It reads the text s
// makes as a notebook and compares the two, once per revision of the text.
func (inst *App) workOut(s *suggestedChange) {
	st := inst.cells
	if s.docId == inst.doc.id && s.revision == st.revision() && s.stale == s.Stale {
		return
	}
	s.docId, s.revision, s.stale = inst.doc.id, st.revision(), s.Stale
	s.changes, s.diff, s.why = nil, nil, ""
	text, note, _, err := inst.nextText(s.Operation, s.Args)
	s.note = note
	var next *mdnotebook.Notebook
	if err == nil {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		next, err = mdnotebook.Read([]byte(text))
	}
	if err != nil {
		s.why = whyNotApplied(err)
		if st.indexOf(s.at) < 0 {
			s.at = 0
		}
		return
	}
	last := st.lastKey
	s.changes = changesOf(st.nb, st.keys, next, carryKeys(st.nb, st.keys, next, &last))
	switch {
	case len(s.changes) == 0:
		s.why = "The notebook reads like this already."
		return
	case s.Stale:
		s.why = "The notebook was changed since this was suggested, and this would replace all of it."
	}
	first := s.changes[0]
	s.at, s.above = first.next, true
	if n := len(first.old); n > 0 {
		s.at, s.above = first.old[n-1].key, false
	}
	var old, new []cellText
	for _, ch := range s.changes {
		old, new = append(old, ch.old...), append(new, ch.new...)
	}
	s.diff = linediff.Diff(joined(old), joined(new))
}

// whyNotApplied is a refusal in the person's words: the one a writer gets
// tells it to read the cells again.
func whyNotApplied(err error) string {
	if r, is := err.(*app.OperationRefusal); is && r.Conflict {
		return "The cell this was written for was changed or removed since, or is not in the notebook yet."
	}
	return "It cannot be written into the notebook: " + strings.TrimSuffix(errorBrief(err), ".") + "."
}

// touches says s would change the cell, or the text as a whole.
func (inst *suggestedChange) touches(key uint64) bool {
	return inst.Operation == opWriteDraft ||
		slices.ContainsFunc(inst.changes, func(ch cellChange) bool { return holds(ch.old, key) })
}

// answerSuggested passes the person's answer on. A cell they have open that
// the change is about is closed first: what they typed is in the text then,
// and the change may no longer fit it.
func (inst *App) answerSuggested(id string, accept bool) {
	st := inst.cells
	i := slices.IndexFunc(st.suggested, func(s *suggestedChange) bool { return s.Id == id })
	if i < 0 {
		return
	}
	s := st.suggested[i]
	if open := st.openKey(); accept && open != 0 && (open == addedKey || s.touches(open)) {
		if !st.closeCell() {
			return
		}
		if inst.workOut(s); s.why != "" {
			inst.setNote("Not applied: you changed the cell yourself.")
			return
		}
	}
	if inst.suggestedTo.Answer(id, accept) {
		s.State = suggestions.StateRunning
	}
}

// accepted says the call is one the person accepted, here or in the host's
// card: it needs no Keep, and their undo takes it back.
func (inst *cellStack) accepted(call app.OperationCall) bool {
	return slices.ContainsFunc(inst.suggested, func(s *suggestedChange) bool {
		return s.State == suggestions.StateRunning && s.Writer == call.Writer && s.Key == call.Key
	})
}

func (inst *App) acceptedCall(call app.OperationCall) bool {
	if inst.cells.accepted(call) {
		return true
	}
	if inst.suggestedTo == nil {
		return false
	}
	return slices.ContainsFunc(inst.suggestedTo.List(), func(ch suggestions.Change) bool {
		return ch.State == suggestions.StateRunning && ch.Writer == call.Writer && ch.Key == call.Key
	})
}

// titleOf says who suggests what.
func (inst *suggestedChange) titleOf() string {
	n := len(inst.changes)
	switch {
	case n == 0:
		return inst.Who + " suggests a change to the notebook."
	case n > 1:
		return inst.Who + " suggests a change in " + strconv.Itoa(n) + " places, the first one here."
	case len(inst.changes[0].old) == 0:
		return inst.Who + " suggests adding this here."
	case len(inst.changes[0].new) == 0:
		return inst.Who + " suggests removing this."
	}
	return inst.Who + " suggests this change."
}

// renderSuggested draws what is suggested at the cell, 0 for the end of the
// notebook: above it, or under it.
func (inst *cellStack) renderSuggested(key uint64, above bool) {
	for _, s := range inst.suggested {
		if s.at != key || (key != 0 && s.above != above) {
			continue
		}
		for range c.Vertical().KeepIter() {
			c.UiSetWidth(inst.docW)
			inst.renderSuggestion(s)
		}
	}
}

func (inst *cellStack) suggestedAt(key uint64) bool {
	return slices.ContainsFunc(inst.suggested, func(s *suggestedChange) bool { return s.at == key })
}

func (inst *cellStack) renderSuggestion(s *suggestedChange) {
	said := s.note
	if said == "" {
		said = s.Reason
	}
	if said != "" {
		// Its words, not the window's.
		said = "“" + firstLine(said, 160) + "”"
	}
	follows := "Accept writes it into the notebook, and Undo takes it back. Reject leaves the notebook as it is and tells " + s.Who + "."
	if s.State == suggestions.StateRunning {
		follows = "Accepted; being written."
	}
	in := decision.Input{
		Ids: inst.ids, ScopeKey: "suggested-" + s.Id, Origin: decision.OriginRequest,
		Title: s.titleOf(), Subject: said, Follows: []string{follows},
		Options: []decision.Option{
			{Key: "accept", Label: "Accept", Icon: icons.PhCheck, Role: decision.RoleAffirm, Disabled: s.why != "", Why: s.why},
			{Key: "reject", Label: "Reject", Role: decision.RoleDecline},
		},
	}
	if len(s.diff) > 0 {
		in.Detail = func() { linediff.New(s.diff).MaxShown(diffLines).Send() }
	}
	var res decision.Result
	// One is written at a time, as in the host's card.
	open := s.Settling == 0 && !slices.ContainsFunc(inst.suggested, func(o *suggestedChange) bool { return o.State == suggestions.StateRunning })
	for range c.EnabledUi(open).KeepIter() {
		res = decision.Render(in)
	}
	if res.Has && open {
		id, accept := s.Id, res.Chosen == "accept"
		inst.do = func() { inst.answer(id, accept) }
	}
	c.AddSpace(styletokens.GapInline(styletokens.ActiveDensity()))
}

// nextSuggested brings the next suggested change below the selection into
// view, from the top again after the last.
func (inst *cellStack) nextSuggested() {
	place := func(s *suggestedChange) int {
		if i := inst.indexOf(s.at); i >= 0 {
			return i
		}
		return len(inst.keys)
	}
	var list []*suggestedChange
	for _, s := range inst.suggested {
		if s.State == suggestions.StateWaiting {
			list = append(list, s)
		}
	}
	if len(list) == 0 {
		return
	}
	slices.SortStableFunc(list, func(a, b *suggestedChange) int { return place(a) - place(b) })
	at := inst.indexOf(inst.selected)
	next := list[0]
	for _, s := range list {
		if place(s) > at {
			next = s
			break
		}
	}
	if len(inst.keys) > 0 {
		inst.goTo(inst.keyAt(min(place(next), len(inst.keys)-1)))
	}
}

// waitingSuggestions counts the suggested changes the person has to answer.
func (inst *cellStack) waitingSuggestions() (n int) {
	for _, s := range inst.suggested {
		if s.State == suggestions.StateWaiting {
			n++
		}
	}
	return
}

const tipNextSuggested = "Go to the next change an agent suggests. Accept or Reject, at the cell, answers it."

// renderSuggestedCount says how many suggested changes wait for the person,
// and leads from one to the next.
func (inst *App) renderSuggestedCount() {
	n := inst.cells.waitingSuggestions()
	if n == 0 {
		return
	}
	if c.Button(inst.ids.PrepareStr("nextSuggested"), c.Atoms().Text(countOf(n, "suggested change", "suggested changes")+" "+icons.PhCaretRight).Keep()).
		Kind(c.ButtonKindTertiary).Extend().HoverText(tipNextSuggested).SendResp().HasPrimaryClicked() {
		inst.views.show(viewNotebook)
		inst.cells.nextSuggested()
	}
}
