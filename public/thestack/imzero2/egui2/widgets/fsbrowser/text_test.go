package fsbrowser

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// A cut keeps both ends, fits the width, and leaves a path its last element.
func TestElidePathKeepsBothEnds(t *testing.T) {
	f := textmetrics.Proportional(styletokens.BodyPt)
	long := "minutes of the long meeting about the budget (final) (2).md"
	for _, w := range []float32{60, 120, 200, 300} {
		cut := ElidePath(long, w)
		assert.LessOrEqual(t, textmetrics.Width(cut, f), w, "%q at %v", cut, w)
		assert.Contains(t, cut, textmetrics.Ellipsis)
	}
	cut := ElidePath(long, 200)
	assert.True(t, strings.HasPrefix(cut, "minutes"), cut)
	assert.True(t, strings.HasSuffix(cut, "(2).md"), cut)
	assert.NotEqual(t, cut, ElidePath(strings.Replace(long, "(2)", "(3)", 1), 200), "two versions read apart")

	p := "Documents/reports/2026/quarterly-report-v2.md"
	cut = ElidePath(p, textmetrics.Width(p, f)-20)
	assert.True(t, strings.HasSuffix(cut, "/quarterly-report-v2.md"), cut)
	assert.True(t, strings.HasPrefix(cut, "D"), cut)

	assert.Equal(t, "a.md", ElidePath("a.md", 200))
	assert.Equal(t, long, ElidePath(long, 0), "no room to cut to: the label truncates")
	assert.True(t, strings.HasSuffix(ElidePath("ααααααααααααααααααααααααααααα.md", 90), "α.md"), "cut between characters")
}

func TestEmptyText(t *testing.T) {
	st := &State{}
	in := Input{}
	e := func(names ...string) (l *listing) {
		l = &listing{}
		for _, n := range names {
			l.entries = append(l.entries, Entry{Name: n})
		}
		return
	}
	assert.Equal(t, "This folder is empty.", in.emptyText(st, e()))
	assert.Equal(t, "Nothing to show in this folder. 1 hidden name is not shown.", in.emptyText(st, e(".a")))
	in.KeepLabel = ".go files"
	assert.Equal(t, "No .go files in this folder. 2 other entries and 1 hidden name are not shown.", in.emptyText(st, e(".a", "b", "c")))
	in.ShowHidden = true
	assert.Equal(t, "No .go files in this folder. 1 other entry is not shown.", in.emptyText(st, e(".a")))
	assert.Equal(t, "Nothing in this folder or below it matches the filter. It looks for .go files only.", in.emptyText(st, nil))
}

func TestCannotRead(t *testing.T) {
	assert.Equal(t, "This folder cannot be read: you do not have permission.", CannotRead("This folder", &fs.PathError{Err: fs.ErrPermission}))
	assert.Equal(t, "This file does not exist any more.", CannotRead("This file", fmt.Errorf("x: %w", fs.ErrNotExist)))
	assert.Equal(t, "This file cannot be read.", CannotRead("This file", errors.New("io")))
}

// Under FollowLinks a link to a directory is one, a link to a file has the
// file's size, a broken one says so, and a search does not walk through any.
func TestFollowLinks(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "real"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "real", "a.txt"), make([]byte, 300), 0o644))
	for link, to := range map[string]string{"dir": "real", "file": "real/a.txt", "gone": "nowhere", "real/up": ".."} {
		require.NoError(t, os.Symlink(to, filepath.Join(root, link)))
	}
	fsys := os.DirFS(root)
	byName := func(l *listing) map[string]Entry {
		m := map[string]Entry{}
		for _, e := range l.entries {
			m[e.Name] = e
		}
		return m
	}
	st := &State{}
	assert.False(t, byName(st.read(fsys, "."))["dir"].IsDir, "as recorded")
	st.setFollowLinks(true)
	m := byName(st.read(fsys, "."))
	assert.True(t, m["dir"].IsDir)
	assert.True(t, m["dir"].IsSymlink)
	assert.EqualValues(t, 300, m["file"].Size)
	require.Error(t, m["gone"].InfoErr)
	assert.Zero(t, m["gone"].Size)
	assert.Len(t, st.read(fsys, "dir").entries, 2)

	res, err := walkSearch(t.Context(), fsys, ".", regexp.MustCompile(`a\.txt$`), false, true, nil, &searchFeed{}, func(uint64, uint64, string) {})
	require.NoError(t, err)
	require.Len(t, res.rows, 1, "the walk ends, and finds the file once")
	assert.Equal(t, "real/a.txt", res.rows[0].Path)
}

// Going up leaves the cursor on the way back down, and the table is scrolled
// to a cursor once per move.
func TestUpLeavesTheCursorOnTheWayBack(t *testing.T) {
	st := &State{}
	st.SetDir("a/b/c")
	require.True(t, st.Up())
	assert.Equal(t, "a/b", st.Dir())
	assert.Equal(t, "a/b/c", st.Cursor())
	assert.Empty(t, st.Selection())
	st.climb(".")
	assert.Equal(t, "a", st.Cursor())

	rows := []Entry{{Path: "0"}, {Path: "a"}}
	assert.Equal(t, 1, st.reveal(rows))
	assert.Equal(t, -1, st.reveal(rows), "a scroll by the reader stands")
	st.SetCursor("elsewhere")
	assert.Equal(t, -1, st.reveal(rows))
	assert.Equal(t, 0, st.reveal(append(rows[:0:0], Entry{Path: "elsewhere"})), "asked again until the row is there")
}

func TestSortDirectionOfAFirstClick(t *testing.T) {
	st := &State{}
	for _, tc := range []struct {
		by   SortByE
		desc bool
		hint string
	}{
		{SortByName, true, "Sort by name, Z to A"},
		{SortByModTime, true, "Sort by time, newest first"},
		{SortByModTime, false, "Sort by time, oldest first"},
		{SortBySize, true, "Sort by size, largest first"},
		{SortByName, false, "Sort by name, A to Z"},
	} {
		assert.Equal(t, tc.hint, st.sortHint(tc.by))
		by, desc := st.nextSort(tc.by)
		assert.Equal(t, tc.by, by)
		assert.Equal(t, tc.desc, desc, tc.hint)
		st.SetSort(by, desc)
	}
}

// The direction is the column's: what is equal in it stays in name order, and
// directories have no size to be sorted by.
func TestSortKeepsNameOrderAmongEquals(t *testing.T) {
	es := []Entry{{Name: "z", IsDir: true, Size: 1}, {Name: "a", IsDir: true, Size: 9},
		{Name: "d", Size: 5}, {Name: "b", Size: 5}, {Name: "c", Size: 7}}
	order := func(by SortByE, desc bool) (s string) {
		got := append(es[:0:0], es...)
		sortEntries(got, by, desc, false)
		for _, e := range got {
			s += e.Name
		}
		return
	}
	assert.Equal(t, "azcbd", order(SortBySize, true))
	assert.Equal(t, "azbdc", order(SortBySize, false))
	assert.Equal(t, "azbcd", order(SortByModTime, true))
	assert.Equal(t, "zadcb", order(SortByName, true))
}

// The filter's keys: Enter selects the first match and gives the listing the
// keyboard, Escape clears the text and then is the host's.
func TestFilterKeys(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager
	st := &State{}
	in := Input{Ids: c.NewWidgetIdStack(), State: st, CaptureEscape: true,
		FS: fstest.MapFS{"a.md": {}, "b.md": {}}}
	frame := func(at uint64, code keycodes.Code) Result {
		sm.ScriptReset()
		if code != keycodes.Unknown {
			sm.ScriptCapturedKeys(widgethandle.Make(at), []c.CapturedKey{{Code: code, Edges: 1}})
		}
		in.Ids.Reset()
		return Render(in)
	}
	frame(0, keycodes.Unknown)
	res := frame(st.filterID, keycodes.Enter)
	assert.True(t, res.SelectionChanged)
	assert.Equal(t, []string{"a.md"}, st.Selection())

	res = frame(st.keyFrameID, keycodes.Enter)
	assert.Equal(t, 0, res.Activated)
	res = frame(st.keyFrameID, keycodes.Enter)
	assert.Equal(t, -1, res.Activated, "one gesture is one activation")

	st.SetFilter("b")
	res = frame(st.filterID, keycodes.Escape)
	assert.False(t, res.Escaped)
	assert.Empty(t, st.Filter())
	res = frame(st.filterID, keycodes.Escape)
	assert.True(t, res.Escaped)
	assert.True(t, frame(st.keyFrameID, keycodes.Escape).Escaped)

	in.CaptureEscape = false
	assert.False(t, frame(st.filterID, keycodes.Escape).Escaped)
}

// Entering a directory found through the filter shows the directory.
func TestEnteringAMatchClearsTheFilter(t *testing.T) {
	t.Cleanup(egui2test.Install())
	st := &State{}
	st.SetFilter("docs")
	var res Result
	Input{State: st}.activate(st, []Entry{{Path: "docs", IsDir: true}}, 0, &res)
	assert.True(t, res.Navigated)
	assert.Empty(t, st.Filter())
	assert.Equal(t, "docs", st.Dir())
}
