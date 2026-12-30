package notebook

// Notebooks that hold work nothing else holds. The window shows one
// document, and every door — the person's and an agent's — puts another in
// its place. One that was edited here, or whose text was handed over and is
// of no snapshot, book or file, would be lost with that: it is kept instead,
// as it was left, and Open edited in the Notebook menu brings it back.
//
// What is kept is the text with its changes, marks and undo; the results of
// its runs are let go. One whose text was stored is no longer kept. When the
// window closes, the text and its changes go on as a draft
// (notebook_drafts.go).

import (
	"bytes"
	"slices"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
)

const (
	labelOpenEdited = "Open edited"
	whyNoEdited     = "No edited notebook was left for another one."
	tipEdited       = "As it was left, without the results of its runs."
)

// keptState is the documents set aside, oldest first.
type keptState struct {
	docs []*document
	// seq is the last id given out.
	seq uint64
}

// unsaved says the document holds a text that is nowhere else.
func (inst *document) unsaved() bool { return inst.edited || inst.handed }

// keptTitle names a kept document in a list: two of one name are told apart
// by when they were left.
func (inst *document) keptTitle() string {
	what := " (edited)"
	if !inst.edited {
		what = " (handed over)"
	}
	return inst.name + what + " · left " + inst.keptAt.Format("15:04")
}

// keepUnsaved sets the window's document aside when next takes its place
// and it holds work nothing else holds.
func (inst *App) keepUnsaved(next *document) {
	cur := inst.doc
	if cur == nil || cur == next || !cur.unsaved() || len(cur.text) == 0 {
		return
	}
	if inst.nb != nil {
		sh := inst.cells.sheet
		sh.setOpen(0)
		cur.sheet = &sh
	}
	inst.keep(cur)
	what := "edited"
	if !cur.edited {
		what = "handed-over"
	}
	inst.setNote("The " + what + " " + cur.name + " is kept. " + labelOpenEdited + ", in the Notebook menu, brings it back.")
}

// keep adds doc to the kept documents. One that is the same text from the
// same place takes the earlier one's place, so opening and editing the same
// way again adds nothing. It compares doc with each of the k kept: O(k)
// texts, k being what a person or an agent edited in one window.
func (inst *App) keep(doc *document) {
	inst.kept.docs = slices.DeleteFunc(inst.kept.docs, func(have *document) bool {
		return have == doc || (have.origin == doc.origin && have.file == doc.file && bytes.Equal(have.text, doc.text))
	})
	if doc.keptId == 0 {
		inst.kept.seq++
		doc.keptId = inst.kept.seq
	}
	doc.keptAt = time.Now()
	inst.kept.docs = append(inst.kept.docs, doc)
}

// dropKept lets doc go from the kept documents.
func (inst *App) dropKept(doc *document) {
	inst.kept.docs = slices.DeleteFunc(inst.kept.docs, func(have *document) bool { return have == doc })
}

// keptInFile is the kept notebook at p of f's snapshot, nil for none.
func (inst *App) keptInFile(f *fileOpened, p string) *document {
	for _, d := range inst.kept.docs {
		if d.file != nil && d.file == f && d.inFile == p {
			return d
		}
	}
	return nil
}

// keptOfFile says a notebook of f was edited and set aside.
func (inst *App) keptOfFile(f *fileOpened) bool {
	return f != nil && slices.ContainsFunc(inst.kept.docs, func(d *document) bool { return d.file == f })
}

// openEdited brings the kept document of that id back as the window's.
func (inst *App) openEdited(id uint64) (err error) {
	for _, d := range inst.kept.docs {
		if d.keptId == id {
			inst.openKept(d)
			return nil
		}
	}
	if slices.ContainsFunc(inst.drafts.list(), func(e draftEntry) bool { return e.Id == id }) {
		return inst.openDraft(id)
	}
	return app.RefuseOperation("no edited notebook of that id is kept; list_edited lists the ones there are")
}

// openKept makes a kept document the window's again.
func (inst *App) openKept(doc *document) {
	inst.dropOpening()
	inst.browse.shown = false
	inst.touched = true
	inst.dropKept(doc)
	inst.setDocument(doc)
}

// dropOpening gives up the snapshot being opened, since something else was
// asked for. A text a launch carried for it is kept: it must not be laid
// over whatever snapshot is opened next.
func (inst *App) dropOpening() {
	inst.opening = nil
	if inst.handed == "" {
		inst.handedHistory = ""
		return
	}
	inst.keep(&document{name: inst.handedName, origin: "handed over as " + inst.handedName, text: []byte(inst.handed), fsys: emptyFS{}, handed: true, history: inst.handedHistory})
	inst.handed, inst.handedHistory = "", ""
}

// releaseStores closes the store connections no document reads its files
// through any more: not the one on screen, a kept one, or the one that is
// being stored.
func (inst *App) releaseStores() {
	inst.stores = slices.DeleteFunc(inst.stores, func(sc *storeConn) bool {
		uses := func(d *document) bool { return d != nil && d.store == sc }
		if uses(inst.doc) || slices.ContainsFunc(inst.kept.docs, uses) || (inst.collect.job.Running() && uses(inst.collect.from)) {
			return false
		}
		sc.close()
		return true
	})
}

var atomsMenuEdited = c.Atoms().Text(labelOpenEdited).Keep()

// renderEditedMenu draws the kept documents as a submenu of the Notebook
// menu, or the greyed item that stands for it where there are none.
func (inst *App) renderEditedMenu(ctx app.FrameContextI) {
	drafts := inst.drafts.list()
	if len(inst.kept.docs) == 0 && len(drafts) == 0 {
		_ = cmdwidget.Item(inst.ids.PrepareStr("editedNone"), labelOpenEdited).Why(whyNoEdited).SendResp()
		return
	}
	for range c.MenuButton(atomsMenuEdited).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("edited")) {
			// A click changes the list, so it is walked as it stood.
			for _, d := range slices.Clone(inst.kept.docs) {
				for range c.IdScope(inst.ids.PrepareSeq(d.keptId)) {
					if cmdwidget.Item(inst.ids.PrepareStr("row"), d.keptTitle()).Tip(tipEdited + " From: " + d.origin).SendResp() {
						gesture(ctx, opOpenEdited, OpenEditedArgs{Id: d.keptId}, func() { _ = inst.openEdited(d.keptId) })
					}
				}
			}
			inst.renderDrafts(ctx, drafts)
		}
	}
}
