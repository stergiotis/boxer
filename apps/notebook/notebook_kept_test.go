package notebook

import (
	"io/fs"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// edit appends a paragraph to the window's text, as an edit of it.
func edit(t *testing.T, inst *App, line string) (text string) {
	t.Helper()
	require.NotNil(t, inst.doc)
	text = string(inst.doc.text) + "\n" + line + "\n"
	changed(t, inst, text)
	return
}

func keptNames(inst *App) (names []string) {
	for _, d := range inst.kept.docs {
		names = append(names, d.name)
	}
	return
}

// An edited notebook another one takes the place of — opened by an agent
// here — is kept, listed in the menu and to an agent, and comes back as it
// was left. One nobody edited is not kept.
func TestAnEditedNotebookOutlivesTheNextOneOpened(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	h := inst.Operations()
	require.NoError(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "minimal"}))
	require.NoError(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "report"}))
	assert.Empty(t, inst.kept.docs, "an unedited sample is opened again from where it is")

	report := edit(t, inst, "More of the report.")
	require.NoError(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "minimal"}))
	assert.Contains(t, inst.note, "report.md is kept")
	minimal := edit(t, inst, "More of the minimal one.")

	list, err := query[Edited](t, h, opListEdited)
	require.NoError(t, err)
	require.Len(t, list.Notebooks, 1, "the one on screen is not in the list")
	assert.Equal(t, EditedNotebook{Id: list.Notebooks[0].Id, Name: "report.md", Origin: "sample report.md"}, list.Notebooks[0])

	require.ErrorContains(t, command(t, h, opOpenEdited, OpenEditedArgs{Id: 777}), "list_edited")
	require.NoError(t, command(t, h, opOpenEdited, OpenEditedArgs{Id: list.Notebooks[0].Id}))
	assert.Equal(t, report, string(inst.doc.text))
	assert.True(t, inst.doc.edited)
	assert.Equal(t, []string{"minimal.md"}, keptNames(inst), "the two change places")

	// The person takes the other one from the menu.
	var row widgethandle.WidgetHandle
	for range c.IdScope(inst.ids.PrepareStr("menu-notebook")) {
		for range c.IdScope(inst.ids.PrepareStr("edited")) {
			for range c.IdScope(inst.ids.PrepareSeq(inst.kept.docs[0].keptId)) {
				row = widgethandle.Make(inst.ids.PrepareStr("row").Derive())
			}
		}
	}
	chooseInMenu(inst, row)
	assert.Equal(t, minimal, string(inst.doc.text))
	assert.Equal(t, []string{"report.md"}, keptNames(inst))
	require.NoError(t, inst.Unmount(nil))
}

// The same edit of the same notebook is kept once; another edit of it is
// another notebook.
func TestTheSameEditIsKeptOnce(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	for _, line := range []string{"One.", "One.", "Two."} {
		require.NoError(t, inst.openSample("minimal"))
		edit(t, inst, line)
	}
	require.NoError(t, inst.openSample("report"))
	assert.Equal(t, []string{"minimal.md", "minimal.md"}, keptNames(inst))
	require.NoError(t, inst.Unmount(nil))
}

// A text a launch handed over is of no snapshot, book or file, so the
// window holds the only copy and keeps it; one handed over for a snapshot
// that is given up is kept too, and is not laid over the next one.
func TestAHandedOverTextIsKept(t *testing.T) {
	t.Cleanup(egui2test.Install())
	text, err := fs.ReadFile(samples.FS(), "minimal.md")
	require.NoError(t, err)
	inst := newApp()
	inst.setDocument(&document{name: "mine.md", origin: "handed over as mine.md", text: text, fsys: emptyFS{}, handed: true})
	require.NoError(t, inst.openSample("report"))
	require.Equal(t, []string{"mine.md"}, keptNames(inst))
	assert.Contains(t, inst.kept.docs[0].keptTitle(), "mine.md (handed over)")

	inst.opening = &snapshotRef{mount: 1, snap: time.Unix(0, 1), path: "a.md"}
	inst.handed, inst.handedName = "# Text for a.md\n", "a.md"
	inst.openSnapshot(snapshotRef{mount: 1, snap: time.Unix(0, 1), path: "b.md"})
	assert.Empty(t, inst.handed)
	assert.Equal(t, "b.md", inst.opening.path)
	assert.Equal(t, []string{"mine.md", "a.md"}, keptNames(inst))
	inst.opening = nil
	require.NoError(t, inst.Unmount(nil))
}

// A snapshot's files are read through its connection, which lives as long
// as a document that reads through it: the one on screen or a kept one.
func TestAKeptSnapshotKeepsItsConnection(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	land := func(name string) (sc *storeConn) {
		sc = &storeConn{}
		inst.stores = append(inst.stores, sc)
		inst.setDocument(&document{name: name, origin: "snapshot " + name, text: []byte("# " + name + "\n"), fsys: emptyFS{}, store: sc})
		inst.releaseStores()
		return
	}
	land("a.md")
	b := land("b.md")
	assert.Equal(t, []*storeConn{b}, inst.stores, "nothing reads through the first any more")
	edit(t, inst, "Edited.")
	d := land("d.md")
	assert.Equal(t, []*storeConn{b, d}, inst.stores, "the kept notebook's results are still read")
	require.NoError(t, inst.openEdited(inst.kept.docs[0].keptId))
	inst.releaseStores()
	assert.Equal(t, []*storeConn{b}, inst.stores)
	require.NoError(t, inst.Unmount(nil))
	assert.Empty(t, inst.stores)
}

// A stored notebook is not kept beside its snapshot, whether it is on screen
// or another one took its place; an edit made while it was stored is.
func TestAStoredNotebookIsNotKept(t *testing.T) {
	t.Cleanup(egui2test.Install())
	for _, tc := range []struct {
		name      string
		meanwhile func(t *testing.T, inst *App)
		kept      int
		origin    string
		edited    bool
	}{
		{"as it was", func(*testing.T, *App) {}, 0, "snapshot 2a@1731500000000000000:minimal.md", false},
		{"edited meanwhile", func(t *testing.T, inst *App) { edit(t, inst, "And again.") }, 0, "sample minimal.md", true},
		{"left meanwhile", func(t *testing.T, inst *App) { require.NoError(t, inst.openSample("report")) }, 0, "sample report.md", false},
		{"edited and left", func(t *testing.T, inst *App) {
			edit(t, inst, "And again.")
			require.NoError(t, inst.openSample("report"))
		}, 1, "sample report.md", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inst := newApp()
			require.NoError(t, inst.openSample("minimal"))
			read(t, inst)
			edit(t, inst, "Edited.")
			read(t, inst)
			inst.publish = func(req ladingpublish.Request) (ladingpublish.Result, error) {
				return ladingpublish.Result{Mount: 0x2a, SnapNanos: 1731500000000000000, Files: uint64(len(req.Files))}, nil
			}
			require.NoError(t, inst.startCollect(agentrun.TierGreen))
			tc.meanwhile(t, inst)
			storing(t, inst)
			require.Empty(t, inst.collect.lastErr)
			assert.Len(t, inst.kept.docs, tc.kept)
			assert.Equal(t, tc.origin, inst.doc.origin)
			assert.Equal(t, tc.edited, inst.doc.edited)
			require.NoError(t, inst.Unmount(nil))
		})
	}
}

// A kept notebook comes back with its revisions, and the marks of what an
// agent changed in it.
func TestAKeptNotebookKeepsItsRevisions(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	h := inst.Operations()
	require.NoError(t, inst.openSample("minimal"))
	read(t, inst)
	require.NoError(t, command(t, h, opEditDraft, nbdraft.EditDraftArgs{OldText: "numbers(24)", NewText: "numbers(12)", Note: "half the day"}))
	require.Len(t, inst.cells.marks, 1)
	require.NoError(t, inst.openSample("report"))
	require.Len(t, inst.kept.docs, 1)
	require.NoError(t, inst.openEdited(inst.kept.docs[0].keptId))
	revs, err := query[nbdraft.Revisions](t, h, opListRevisions)
	require.NoError(t, err)
	require.Len(t, revs.Revisions, 2)
	assert.Equal(t, "half the day", revs.Revisions[0].Note)
	assert.Len(t, inst.cells.marks, 1)
	require.NoError(t, inst.Unmount(nil))
}
