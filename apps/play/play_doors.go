package play

// The doors of a play window (ADR-0415 §SD7): where a buffer is opened
// from. Open… lists the applets the build ships and the ones the applet
// store keeps, and opens one as its buffer; File… reads a .sql file or a
// notebook. The buffer is kept the other way by Save as applet….
//
// Play imports no applet: the catalog names the entries and their family
// says what an applet's buffer is (appbook.BaseTextI).

import (
	"context"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/observability/eh"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/docdoors"
)

const (
	tipOpenBuffer = "Open a buffer: an applet this build ships, one the applet store keeps, or a file."
	tipOpenFile   = "Open a .sql file as the buffer. A notebook is opened as the buffer of its records."
)

// doorEntry is one applet the panel lists.
type doorEntry struct {
	entry appbook.Entry
	title string
}

// doorsState is the Open… panel: whether it is shown, which list, and the
// applets read from the catalog when it was opened.
type doorsState struct {
	shown     bool
	source    docdoors.SourceE
	committed []doorEntry
	stored    []doorEntry
	// catalog and titles stand in for the process-wide registries in a
	// test; nil takes those.
	catalog *appbook.Registry
	titles  func(id app.AppIdT) (title string, ok bool)
}

func (inst *doorsState) registry() (r *appbook.Registry) {
	if inst.catalog != nil {
		return inst.catalog
	}
	return appbook.Default
}

// list reads the catalog's applets, committed and stored, each by the title
// its launcher entry shows.
func (inst *doorsState) list() {
	inst.committed, inst.stored = inst.committed[:0], inst.stored[:0]
	titleOf := inst.titles
	if titleOf == nil {
		titleOf = func(id app.AppIdT) (title string, ok bool) {
			m, ok := app.DefaultRegistry.LookupManifest(id)
			return m.Display, ok
		}
	}
	for _, e := range inst.registry().Entries(app.KindApplet) {
		title, ok := titleOf(e.AppId)
		if !ok || title == "" {
			title = e.Slug
		}
		if e.Origin == appbook.OriginBook {
			inst.committed = append(inst.committed, doorEntry{entry: e, title: title})
		} else {
			inst.stored = append(inst.stored, doorEntry{entry: e, title: title})
		}
	}
}

// showDoors opens or closes the panel; opening reads the catalog again, so
// an applet saved since is listed.
func (inst *PlayApp) showDoors(shown bool) {
	inst.doors.shown = shown
	if shown {
		inst.doors.list()
	}
}

// renderDoors draws the Open… panel under the top bar while it is open.
func (inst *PlayApp) renderDoors() {
	d := &inst.doors
	if !d.shown {
		return
	}
	inst.pickMu.Lock()
	busy := inst.pickInFlight
	inst.pickMu.Unlock()
	for range c.Horizontal().KeepIter() {
		r := docdoors.Render(docdoors.Input{Ids: inst.ids, ScopeKey: "doors", Title: "Open a buffer", Source: &d.source,
			Stored: true, Refresh: true, File: inst.bus != nil && inst.client != nil, FileTip: tipOpenFile, FileBusy: busy})
		if r.Refresh {
			d.list()
		}
		if r.File {
			inst.client.Go(func(context.Context) { inst.loadFromPicker() })
		}
		if r.Close {
			d.shown = false
		}
	}
	rows, count, empty := d.committed, "applets this build ships; one opens as its buffer",
		"This build ships no applet. File… opens a .sql file or a notebook."
	if d.source == docdoors.SourceStored {
		rows, count, empty = d.stored, "applets in the store; one opens as its buffer",
			"The applet store keeps nothing yet. Save as applet… puts the buffer there."
	}
	list := make([]docdoors.Row, 0, len(rows))
	for _, row := range rows {
		list = append(list, docdoors.Row{Title: row.title, Detail: row.entry.Provenance()})
	}
	if r := docdoors.RenderList(docdoors.ListInput{Ids: inst.ids, ScopeKey: "doorList", Rows: list,
		Count: docdoors.CountLine(len(list), count), Empty: empty}); r.Picked && !busy {
		inst.openEntry(rows[r.Row].entry)
	}
	c.Separator().Send()
}

// openEntry reads an applet's buffer off the frame and hands it to the
// render thread, the way a picked file lands (consumePickedSql). A failure
// is the board's load condition.
func (inst *PlayApp) openEntry(e appbook.Entry) {
	registry := inst.doors.registry()
	read := func(ctx context.Context) {
		inst.setLoadBusy(true)
		defer inst.setLoadBusy(false)
		text, err := registry.BaseText(ctx, e)
		if err != nil {
			inst.setLoadErr("The applet's buffer could not be read, so nothing was opened.", eh.Errorf("open %s: %w", e.Provenance(), err))
			return
		}
		inst.pickMu.Lock()
		inst.pickedSql = &text
		inst.pickMu.Unlock()
		inst.setLoadErr("", nil)
	}
	inst.doors.shown = false
	if inst.client == nil {
		// A window with no client has no lane; the read is a book's file.
		read(context.Background())
		return
	}
	inst.client.Go(read)
}
