package docdoors

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

const sceneKey = "scene"

// scene renders the panel with no host behind it, one scripted frame at a
// time.
type scene struct {
	sm  *c.StateManager
	ids *c.WidgetIdStack
}

func newScene(t *testing.T) (s *scene) {
	t.Cleanup(egui2test.Install())
	return &scene{sm: c.CurrentApplicationState.StateManager, ids: c.NewWidgetIdStack()}
}

// head derives the handle of a command of the head, as the widget does.
func (s *scene) head(child string) (h widgethandle.WidgetHandle) {
	for range c.IdScope(s.ids.PrepareStr(sceneKey)) {
		h = widgethandle.Make(s.ids.PrepareStr(child).Derive())
	}
	return
}

// row derives the handle of a list's row.
func (s *scene) row(i int) (h widgethandle.WidgetHandle) {
	for range c.IdScope(s.ids.PrepareStr(sceneKey)) {
		for range c.IdScope(s.ids.PrepareSeq(uint64(i))) {
			h = widgethandle.Make(s.ids.PrepareStr("row").Derive())
		}
	}
	return
}

func (s *scene) frame(in Input, clicked ...string) Result {
	s.sm.ScriptReset()
	for _, child := range clicked {
		s.sm.ScriptResponse(s.head(child), c.PrimaryClickedResponseFlags)
	}
	in.Ids, in.ScopeKey = s.ids, sceneKey
	return Render(in)
}

func TestTheHeadReportsTheCommandThatWasClicked(t *testing.T) {
	s := newScene(t)
	src := SourceCommitted
	full := Input{Title: "Open a notebook", Source: &src, Stored: true, Refresh: true, File: true, FileTip: "one file"}
	assert.Equal(t, Result{}, s.frame(full))
	assert.Equal(t, Result{Refresh: true}, s.frame(full, "refresh"))
	assert.Equal(t, Result{File: true}, s.frame(full, "file"))
	assert.Equal(t, Result{Close: true}, s.frame(full, "close"))
	assert.Equal(t, SourceCommitted, src)
}

func TestACommandThatIsNotOfferedTakesNoClick(t *testing.T) {
	s := newScene(t)
	src := SourceCommitted
	bare := Input{Source: &src}
	assert.Equal(t, Result{}, s.frame(bare, "refresh", "file"))
	busy := Input{Source: &src, File: true, FileBusy: true}
	assert.Equal(t, Result{}, s.frame(busy, "file"), "a file is being read")
	require.NotPanics(t, func() {
		assert.Equal(t, Result{}, Render(Input{}), "no id stack")
		assert.Equal(t, Result{}, Render(Input{Ids: s.ids}), "no source")
	})
}

func TestASourceThatIsNotOfferedFallsBackToCommitted(t *testing.T) {
	s := newScene(t)
	src := SourceStored
	s.frame(Input{Source: &src})
	assert.Equal(t, SourceCommitted, src, "no store")
	src = SourceFile
	s.frame(Input{Source: &src, Stored: true})
	assert.Equal(t, SourceCommitted, src, "no file that holds several")
	src = SourceFile
	s.frame(Input{Source: &src, FileList: true})
	assert.Equal(t, SourceFile, src)
}

func TestAListReportsTheRowThatWasPicked(t *testing.T) {
	s := newScene(t)
	rows := []Row{{Title: "Ingest lag", Detail: "samples · report.md"}, {Title: "Minimal"}}
	list := func(clicked ...int) ListResult {
		s.sm.ScriptReset()
		for _, i := range clicked {
			s.sm.ScriptResponse(s.row(i), c.PrimaryClickedResponseFlags)
		}
		return RenderList(ListInput{Ids: s.ids, ScopeKey: sceneKey, Count: CountLine(len(rows), "notebooks"), Rows: rows})
	}
	assert.Equal(t, ListResult{}, list())
	assert.Equal(t, ListResult{Picked: true, Row: 1}, list(1))
	assert.Equal(t, ListResult{Picked: true, Row: 0}, list(0))

	s.sm.ScriptReset()
	require.NotPanics(t, func() {
		assert.Equal(t, ListResult{}, RenderList(ListInput{Ids: s.ids, ScopeKey: sceneKey, Empty: "nothing here"}))
		assert.Equal(t, ListResult{}, RenderList(ListInput{}))
	})
	assert.Equal(t, "3 notebooks", CountLine(3, "notebooks"))
}

// item derives the handle of an item of the menu, as the widget does.
func (s *scene) item(child string) widgethandle.WidgetHandle { return s.head(child) }

// committed derives the handle of a document of the menu's submenu.
func (s *scene) committed(i int) (h widgethandle.WidgetHandle) {
	for range c.IdScope(s.ids.PrepareStr(sceneKey)) {
		for range c.IdScope(s.ids.PrepareStr("committed")) {
			for range c.IdScope(s.ids.PrepareSeq(uint64(i))) {
				h = widgethandle.Make(s.ids.PrepareStr("row").Derive())
			}
		}
	}
	return
}

// fileRow derives the handle of a document of the file's submenu.
func (s *scene) fileRow(i int) (h widgethandle.WidgetHandle) {
	for range c.IdScope(s.ids.PrepareStr(sceneKey)) {
		for range c.IdScope(s.ids.PrepareStr("fileRows")) {
			for range c.IdScope(s.ids.PrepareSeq(uint64(i))) {
				h = widgethandle.Make(s.ids.PrepareStr("row").Derive())
			}
		}
	}
	return
}

func (s *scene) menu(in MenuInput, clicked ...widgethandle.WidgetHandle) MenuResult {
	s.sm.ScriptReset()
	for _, h := range clicked {
		s.sm.ScriptResponse(h, c.PrimaryClickedResponseFlags)
	}
	in.Ids, in.ScopeKey = s.ids, sceneKey
	return RenderMenu(in)
}

func TestTheMenuReportsTheItemThatWasChosen(t *testing.T) {
	s := newScene(t)
	full := MenuInput{FileTip: "one file", FileList: true, FileListTip: "the 3 notebooks in x", Stored: true, StoredTip: "the store",
		FileRows: []Row{{Title: "a.md"}, {Title: "more/b.md"}, {Title: "c.md"}}, FileCurrent: 1,
		Committed: []Row{{Title: "Ingest lag", Detail: "samples · report.md"}, {Title: "Minimal"}}}
	assert.Equal(t, MenuResult{}, s.menu(full))
	assert.Equal(t, MenuResult{File: true}, s.menu(full, s.item("file")))
	assert.Equal(t, MenuResult{FileList: true, FileRow: 2}, s.menu(full, s.fileRow(2)))
	assert.Equal(t, MenuResult{FileList: true, FileRow: 0}, s.menu(full, s.fileRow(0)))
	assert.Equal(t, MenuResult{}, s.menu(full, s.item("fileList")), "with documents, the file's item is a submenu")
	assert.Equal(t, MenuResult{Stored: true}, s.menu(full, s.item("stored")))
	assert.Equal(t, MenuResult{Committed: true, Row: 1}, s.menu(full, s.committed(1)))
	assert.Equal(t, MenuResult{Committed: true, Row: 0}, s.menu(full, s.committed(0)))
}

func TestAMenuItemThatDoesNotApplyIsGreyedAndTakesNoClick(t *testing.T) {
	s := newScene(t)
	noHost := MenuInput{FileWhy: "This host gives the window no file dialog.", FileList: true, FileListWhy: "No file was opened.", Stored: true}
	assert.Equal(t, MenuResult{}, s.menu(noHost, s.item("file"), s.item("fileList"), s.fileRow(0)), "each says why in its hover")
	assert.Equal(t, MenuResult{Stored: true}, s.menu(noHost, s.item("stored")), "the store's command still applies")
	assert.Equal(t, MenuResult{}, s.menu(MenuInput{FileBusy: true}, s.item("file")), "a file is being read")
	assert.Equal(t, MenuResult{}, s.menu(MenuInput{CommittedEmpty: "This build ships none."}, s.item("committedNone"), s.committed(0)),
		"no committed document: one greyed item stands for the submenu")
	bare := MenuInput{}
	assert.Equal(t, MenuResult{}, s.menu(bare, s.item("stored"), s.item("fileList")), "a command that is not offered is not drawn")
	s.sm.ScriptReset()
	require.NotPanics(t, func() { assert.Equal(t, MenuResult{}, RenderMenu(MenuInput{}), "no id stack") })
}

func TestAListHeadReportsRefreshAndClose(t *testing.T) {
	s := newScene(t)
	head := func(refresh bool, clicked ...string) ListHeadResult {
		s.sm.ScriptReset()
		for _, child := range clicked {
			s.sm.ScriptResponse(s.head(child), c.PrimaryClickedResponseFlags)
		}
		return RenderListHead(ListHeadInput{Ids: s.ids, ScopeKey: sceneKey, Title: "Notebooks in the store", Refresh: refresh})
	}
	assert.Equal(t, ListHeadResult{}, head(true))
	assert.Equal(t, ListHeadResult{Refresh: true}, head(true, "refresh"))
	assert.Equal(t, ListHeadResult{Close: true}, head(true, "close"))
	assert.Equal(t, ListHeadResult{}, head(false, "refresh"), "a list that is not read again offers no Refresh")
	s.sm.ScriptReset()
	require.NotPanics(t, func() { assert.Equal(t, ListHeadResult{}, RenderListHead(ListHeadInput{}), "no id stack") })
}
