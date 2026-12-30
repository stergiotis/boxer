package notebook

// Drafts: the notebooks with work in them that outlive their window
// (ADR-0441). A closing window writes the text of each one it has, the one on
// screen and the ones set aside, with its changes, to the app's own state
// store, and Open edited in any later window brings one back.
//
// A draft is the launch config that opens the notebook, kept without the
// bound a launch config has. Its id stands for that one text: a window that
// took a draft over writes a new one when it closes, and only then removes
// the one it took.

import (
	"context"
	"encoding/json/v2"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/stergiotis/boxer/apps/notebook/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
)

const (
	// draftKeyPrefix and an id is a draft's key, draftIndexKey the list's:
	// the store has no listing. Changing one orphans what is kept.
	draftKeyPrefix = "draft-"
	draftIndexKey  = "drafts"

	// draftsMax bounds how many are kept; the oldest goes first.
	draftsMax = 30
	// draftHistoryMaxBytes bounds the changes kept with a draft.
	draftHistoryMaxBytes = 1 << 20
	// draftsTimeout bounds a closing window's writes as a whole.
	draftsTimeout = 5 * time.Second

	tipDraft = "As it was left when its window was closed, without the results of its runs."
)

// draftEntry is a draft in the list.
type draftEntry struct {
	Id     uint64 `json:"id"`
	Name   string `json:"name"`
	Origin string `json:"origin"`
	Handed bool   `json:"handed,omitzero"`
	LeftMs int64  `json:"leftMs"`
}

func (inst draftEntry) title() string {
	what := " (edited)"
	if inst.Handed {
		what = " (handed over)"
	}
	return inst.Name + what + " · left " + time.UnixMilli(inst.LeftMs).Format("2 Jan 15:04")
}

// draftsShared is what this process's windows share: the list is read,
// changed and written under mu, held are the drafts a window has open, which
// no other window offers, and changes counts the writes.
var draftsShared = struct {
	mu      sync.Mutex
	held    map[uint64]bool
	changes uint64
	lastId  uint64
}{held: make(map[uint64]bool), changes: 1}

// draftsState is a window's view of the drafts.
type draftsState struct {
	storage app.StorageI
	// held are the drafts whose text this window has.
	held []uint64

	// mu guards what the reading goroutine leaves.
	mu      sync.Mutex
	entries []draftEntry
	read    uint64 // the count of changes entries is as of
	reading bool
}

func draftKey(id uint64) string { return draftKeyPrefix + strconv.FormatUint(id, 10) }

func readDraftIndex(ctx context.Context, storage app.StorageI) (entries []draftEntry, err error) {
	raw, found, err := storage.Get(ctx, draftIndexKey)
	if err != nil || !found || len(raw) == 0 {
		return nil, err
	}
	if err = json.Unmarshal(raw, &entries); err != nil {
		return nil, eh.Errorf("read the list of drafts: %w", err)
	}
	return
}

// draft is one to write.
type draft struct {
	entry  draftEntry
	launch launchcfg.NotebookLaunch
}

// replaceDrafts writes add, lists them, and only then removes the drafts of
// drop and the oldest ones past the bound. The ids are add's, in order.
func replaceDrafts(ctx context.Context, storage app.StorageI, add []draft, drop []uint64) (ids []uint64, err error) {
	sh := &draftsShared
	sh.mu.Lock()
	defer sh.mu.Unlock()
	entries, err := readDraftIndex(ctx, storage)
	if err != nil {
		return nil, err
	}
	for i := range add {
		// Microseconds stay exact in a JSON number, which is how an agent
		// is given the id.
		id := max(uint64(time.Now().UnixMicro()), sh.lastId+1)
		sh.lastId = id
		add[i].entry.Id = id
		var raw []byte
		if raw, err = buscodec.Encode(add[i].launch); err != nil {
			return nil, eh.Errorf("encode the draft: %w", err)
		}
		if err = storage.Set(ctx, draftKey(id), raw); err != nil {
			return nil, eh.Errorf("write the draft: %w", err)
		}
		entries = append(entries, add[i].entry)
		ids = append(ids, id)
	}
	gone := slices.Clone(drop)
	entries = slices.DeleteFunc(entries, func(e draftEntry) bool { return slices.Contains(drop, e.Id) })
	for i := 0; i < len(entries) && len(entries) > draftsMax; {
		if id := entries[i].Id; sh.held[id] || slices.Contains(ids, id) {
			i++
			continue
		}
		gone = append(gone, entries[i].Id)
		entries = slices.Delete(entries, i, i+1)
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return nil, eh.Errorf("encode the list of drafts: %w", err)
	}
	if err = storage.Set(ctx, draftIndexKey, raw); err != nil {
		return nil, eh.Errorf("write the list of drafts: %w", err)
	}
	sh.changes++
	for _, id := range gone {
		delete(sh.held, id)
		// One that stays is no longer listed, and takes room only.
		_ = storage.Delete(ctx, draftKey(id)) //boxer:lint disable=CS002 reason="an unlisted draft that stays takes room only"
	}
	return ids, nil
}

// hold makes the draft id this window's, false where another window has it.
func (inst *draftsState) hold(id uint64) (held bool) {
	sh := &draftsShared
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.held[id] {
		return slices.Contains(inst.held, id)
	}
	sh.held[id] = true
	inst.held = append(inst.held, id)
	return true
}

// release lets other windows have the drafts this one holds.
func (inst *draftsState) release() {
	sh := &draftsShared
	sh.mu.Lock()
	defer sh.mu.Unlock()
	for _, id := range inst.held {
		delete(sh.held, id)
	}
	if len(inst.held) > 0 {
		sh.changes++
	}
	inst.held = nil
}

// list is the drafts no window has open, the one left last at the end.
func (inst *draftsState) list() (entries []draftEntry) {
	inst.mu.Lock()
	entries = slices.Clone(inst.entries)
	inst.mu.Unlock()
	sh := &draftsShared
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return slices.DeleteFunc(entries, func(e draftEntry) bool { return sh.held[e.Id] })
}

// pollDrafts reads the list off the frame when a window of this process
// changed it; busy while it is being read.
func (inst *App) pollDrafts() (busy bool) {
	d := &inst.drafts
	if d.storage == nil || inst.scope == nil {
		return
	}
	draftsShared.mu.Lock()
	changes := draftsShared.changes
	draftsShared.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.reading || d.read == changes {
		return d.reading
	}
	d.reading = inst.scope.Go(func(ctx context.Context) {
		entries, err := readDraftIndex(ctx, d.storage)
		if err != nil {
			inst.log.Warn().Err(err).Msg("notebook: the drafts of closed windows cannot be listed")
		}
		d.mu.Lock()
		// One that cannot be read is not asked for again until it changed.
		d.entries, d.read, d.reading = entries, changes, false
		d.mu.Unlock()
	})
	return d.reading
}

// launchOf is the launch config that opens doc again, with at most
// historyRoom bytes of the changes dr has. A text its origin holds is left
// out.
func launchOf(doc *document, history func(room int) (string, error), historyRoom func(l *launchcfg.NotebookLaunch) int) (l launchcfg.NotebookLaunch, err error) {
	l.Name = doc.name
	switch {
	case doc.ref != nil:
		l.Mount, l.SnapNanos, l.Path = doc.ref.mount.Value(), doc.ref.snap.UnixNano(), doc.ref.path
	case doc.book != nil:
		l.Book, l.Path = doc.book.Book, doc.book.Path
	}
	if (doc.ref == nil && doc.book == nil) || doc.edited {
		l.Text = string(doc.text)
		if room := historyRoom(&l); room > 0 {
			l.History, err = history(room)
		}
	}
	return
}

// historyOf gives the changes of a document set aside.
func (inst *document) historyOf(room int) (encoded string, err error) {
	if inst.sheet != nil {
		return inst.sheet.draft.History(room)
	}
	if len(inst.history) <= room {
		encoded = inst.history
	}
	return
}

func draftHistoryRoom(*launchcfg.NotebookLaunch) int { return draftHistoryMaxBytes }

// keepDrafts writes every notebook this window has the only copy of, in place
// of the drafts it took over. shown is the draft of the one on screen, 0 for
// none.
func (inst *App) keepDrafts() (shown uint64, err error) {
	if inst.drafts.storage == nil {
		return 0, nil
	}
	now := time.Now()
	var add []draft
	put := func(doc *document, left time.Time, history func(int) (string, error)) error {
		l, lErr := launchOf(doc, history, draftHistoryRoom)
		if lErr != nil {
			return lErr
		}
		add = append(add, draft{launch: l, entry: draftEntry{Name: doc.name, Origin: doc.origin, Handed: !doc.edited, LeftMs: left.UnixMilli()}})
		return nil
	}
	for _, doc := range inst.kept.docs {
		if err = put(doc, doc.keptAt, doc.historyOf); err != nil {
			return
		}
	}
	if inst.handed != "" {
		// Its snapshot is still being read.
		doc := &document{name: inst.handedName, origin: "handed over as " + inst.handedName, text: []byte(inst.handed), ref: inst.opening, edited: true, history: inst.handedHistory}
		if err = put(doc, now, doc.historyOf); err != nil {
			return
		}
	}
	onScreen := inst.doc != nil && inst.doc.unsaved() && len(inst.doc.text) > 0
	if onScreen {
		if err = put(inst.doc, now, inst.cells.draft.History); err != nil {
			return
		}
	}
	if len(add) == 0 && len(inst.drafts.held) == 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(inst.ioCtx), draftsTimeout)
	defer cancel()
	ids, err := replaceDrafts(ctx, inst.drafts.storage, add, inst.drafts.held)
	if err != nil {
		return 0, err
	}
	inst.drafts.held = nil
	for _, id := range ids {
		inst.drafts.hold(id)
	}
	if onScreen {
		shown = ids[len(ids)-1]
	}
	return shown, nil
}

// openDraft opens a draft in place of the window's document. The store is
// asked on the frame, once per click, as the host asks it for the notebook a
// plain open restores.
func (inst *App) openDraft(id uint64) (err error) {
	raw, found, err := inst.drafts.storage.Get(inst.ioCtx, draftKey(id))
	if err == nil && !found {
		return app.RefuseOperation("that notebook is no longer kept; list_edited lists the ones there are")
	}
	if err != nil {
		inst.fail(sourceHandOver, problems.Problem{Code: codeDraftUnreadable, Cause: err,
			Message: "The notebook could not be read from the store, so nothing was opened. It is still kept; try again."})
		return app.RefuseOperation("the kept notebook could not be read; what was open stays open")
	}
	inst.dropOpening()
	inst.browse.shown = false
	inst.touched = true
	return inst.takeDraft(id, raw)
}

// takeDraft opens the draft raw is. It is held only once it is open: what a
// window holds is removed when the window closes.
func (inst *App) takeDraft(id uint64, raw []byte) (err error) {
	handed, err := inst.handOver(raw)
	if err != nil {
		return err
	}
	if handed {
		inst.drafts.hold(id)
	}
	return nil
}

// renderDrafts draws the rows of the drafts, below the documents this window
// set aside.
func (inst *App) renderDrafts(ctx app.FrameContextI, entries []draftEntry) {
	for _, e := range entries {
		for range c.IdScope(inst.ids.PrepareSeq(e.Id)) {
			if cmdwidget.Item(inst.ids.PrepareStr("row"), e.title()).Tip(tipDraft + " From: " + e.Origin).SendResp() {
				gesture(ctx, opOpenEdited, OpenEditedArgs{Id: e.Id}, func() { _ = inst.openEdited(e.Id) })
			}
		}
	}
}
