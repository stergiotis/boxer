package fsbrowser

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/fs/fsmatch"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/breadcrumbs"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/tree"
)

// ModeE selects how the current directory is shown.
type ModeE uint8

const (
	// ModeList is one directory as a sortable table, directories first.
	ModeList ModeE = iota
	// ModeOutline is the tree under the current directory, loaded on expand.
	ModeOutline
)

// SortByE is the column a listing is ordered by. Directories always sort
// before files whatever the column; the column orders within each group.
type SortByE uint8

const (
	SortByName SortByE = iota
	SortBySize
	SortByModTime
)

// Entry is one directory child as the browser shows it, read from the
// [fs.DirEntry] and its [fs.FileInfo] once per listing.
type Entry struct {
	// Name is the base name; Path the io/fs path from the root ("a/b/c").
	Name string
	Path string
	// IsDir and IsSymlink come off the entry's type bits — a symlink is
	// reported as recorded, not resolved, which is the Lstat reading an
	// [fs.ReadDirFS] gives. Under [Input.FollowLinks] a link has both when it
	// leads to a directory, and the size, time and mode of what it leads to.
	IsDir     bool
	IsSymlink bool
	Size      int64
	ModTime   time.Time
	Mode      fs.FileMode
	// InfoErr is the error [fs.DirEntry.Info] returned, when it did — or,
	// under [Input.FollowLinks], what asking for a link's target returned; the
	// entry still lists, with zero size and time, because a name that cannot
	// be stat'ed is still a name.
	InfoErr error
	// Ord is the entry's ordinal in its directory's listing, stable for as
	// long as the listing is cached. Widget ids key on it, so sorting and
	// filtering move rows without moving identities.
	Ord int
}

// Column is one host-supplied column beside the built-in three.
type Column struct {
	Header    string
	Width     float32
	Resizable bool
	// Cell draws the cell for e. Emit labels Selectable(false): the row's
	// click sense sits behind its cells, and a selectable label would take
	// the click.
	Cell func(e Entry)
	// WidthName names this column for width persistence where the header was
	// reworded and widths are stored under the old one; empty means Header.
	WidthName string
	// WidthType discriminates this column for width persistence (ADR-0151
	// keys the column tier on name and render type); empty means "host".
	WidthType string
}

// Input is one frame's rendering request.
type Input struct {
	Ids      *c.WidgetIdStack
	ScopeKey string
	// FS is the tree to browse. nil renders a placeholder.
	FS fs.FS
	// RootLabel names the root in the breadcrumb ("/" when empty).
	RootLabel string
	// CacheKey scopes the directory cache; a change drops it and the
	// selection and keeps the directory.
	CacheKey string
	State    *State
	Mode     ModeE
	Columns  []Column
	// ShowHidden includes dot-names.
	ShowHidden bool
	// Keep, when set, decides entry by entry what is a row at all: an entry
	// it refuses is listed in neither mode, and a refused directory is not
	// walked by the filter. While a filter is searching it is called from
	// the search's goroutine as well as the render thread, so it reads
	// nothing the render thread writes. It is the host's standing restriction — a dialog
	// that opens only some extensions, or lists only directories — where the
	// quick filter is the user's passing one. Keep it cheap, it runs per
	// entry per frame. Over a [fsmatch.FS] answer it sees each match alone,
	// so a match beneath a refused directory stays. The widget cannot see a
	// predicate change its mind: a host whose Keep starts answering
	// differently calls [State.Invalidate].
	Keep func(e Entry) bool
	// KeepLabel names what Keep lets through, as a plural noun phrase the
	// reader would use (".go or .md files", "folders"). The filter row says
	// that the listing holds only those, and a listing without rows says how
	// much it left out. Empty says neither.
	KeepLabel string
	// FollowLinks reads a symbolic link as what it leads to: a link to a
	// directory is entered as one, and a link's size and time are the
	// target's. It costs one [fs.Stat] per link. A filter's walk still does
	// not descend through a link, which might lead back above it. Off, a link
	// is the link as recorded, which is what a snapshot has to show; and a
	// host whose FS is a boundary leaves it off, since [os.DirFS] follows a
	// link out of its root.
	FollowLinks bool
	// CaptureEscape reports Escape as [Result.Escaped] while the listing or
	// an empty filter field has the focus, for a host the key closes. In a
	// filter that holds text, Escape clears the text first.
	CaptureEscape bool
	// SingleSelect makes every click replace the selection: ctrl and shift
	// are not read, and the selection never holds more than one path.
	SingleSelect bool
	// RowHeight, MaxHeight and Striped are passed to the table; zero means
	// the defaults (one text line; the table's own auto-fit, capped at
	// ETABLE_AUTOFIT_CAP_PX; plain). MaxHeight is a ceiling — a listing
	// shorter than it renders at its own size — so feed it the pane's
	// measured height to bound the browser by its pane. It bounds the whole
	// widget: what the breadcrumb and the filter row take comes off the
	// table's share.
	RowHeight float32
	MaxHeight float32
	Striped   bool
	// HideBreadcrumb and HideFilter drop those rows when the host draws its
	// own location and filter chrome.
	HideBreadcrumb bool
	HideFilter     bool
	// Widths persists the columns' widths (ADR-0151): the widget resolves
	// them through the resolver before the table is emitted and reports the
	// table's settled widths back after, under WidthTag (ScopeKey when
	// empty). The host flushes the resolver once per frame. nil keeps the
	// defaults and persists nothing.
	Widths   *colwidth.Resolver
	WidthTag string
	// Tasks, when set, publishes a filter's search as a keelson background
	// task (ADR-0038), so the host's task monitor lists it and can cancel
	// it. nil keeps the search a job of the widget's own: it still runs off
	// the render thread and shows its progress and Cancel in the filter row.
	Tasks task.TaskApiI
	// FillWidth makes the columns span the pane — what a dialog wants, where
	// fixed columns beside empty space read as unfinished. The name column
	// takes what the others leave and is the one that gives when the pane
	// is resized; a dragged edge takes from the column to its right, and
	// the last column's edge is the pane's. The name column's width is
	// therefore never persisted; the others' are. See fill.go. In a pane too
	// narrow for a readable name and all of them, columns are left out: the
	// time, the size, then the host's from the last, so a host puts the
	// column its reader needs most first.
	FillWidth bool

	// noSize and noTime are the built-in columns this frame's pane has no
	// room for (see Input.leaveOutColumns).
	noSize, noTime bool
}

// Result is what one Render reports.
type Result struct {
	// Rows is what was shown: the sorted listing in list mode, one entry per
	// outline node in outline mode, and in either mode the search rows — the
	// subtree's matches, sorted — while a filter is set. Indices below refer
	// to it. The slice is the State's scratch and is valid until the next
	// Render; a host that keeps entries copies them.
	Rows []Entry
	// Clicked is the row clicked this frame, -1 for none.
	Clicked int
	// Activated is the file row double-clicked or Enter-ed, -1 for none. A
	// directory activation is consumed by the widget (entered or toggled)
	// and reported as Navigated instead.
	Activated int
	// Navigated is true when the current directory changed this frame.
	Navigated bool
	// SelectionChanged is true when the selection or cursor moved.
	SelectionChanged bool
	// Escaped is true when Escape was pressed under [Input.CaptureEscape].
	Escaped bool
	Err     error
}

// listing is one cached directory read.
type listing struct {
	entries []Entry
	err     error
}

// State is the host-owned view state. Its zero value is a browser at the root
// with no filter, sorted by name, nothing selected.
type State struct {
	dir      string
	filter   string
	sortBy   SortByE
	sortDesc bool
	selected map[string]struct{}
	cursor   string

	cache    map[string]*listing
	cacheKey string

	// the path trail's model, refilled from dir every frame, and its state
	crumbs      breadcrumbs.Model
	crumbsState breadcrumbs.State

	// filter, compiled: filterSrc is the trimmed text filterRe was built
	// from, filterLiteral whether that text failed to compile and matches
	// as a quoted literal instead (ADR-0164 §SD2's degradation). filterHl
	// is the filter box's highlight-job cache (regexedit); render-thread
	// confined like the text it colours.
	filterSrc     string
	filterRe      *regexp.Regexp
	filterLiteral bool
	filterHl      regexedit.Cache
	found         searchT
	// job runs the filter's search off the render thread (search.go). A
	// pointer, made in ensure: the runner holds a mutex, and a State is
	// reset by assignment in places.
	job *bgjob.Runner[searchResult]

	// the height of what stands above the table and the width the table
	// has, measured by two probes (see Input.probeTable), and their slots
	chromeH  float32
	tableW   float32
	topSeq   uint64
	tableSeq uint64
	// FillWidth: the layout per view
	fillList    fillT
	fillOutline fillT

	// list-mode scratch and the key capture's id
	keyFrameID      uint64
	lastVisibleRows int
	rows            []Entry
	// revealed is the cursor the table was last scrolled to
	revealed string
	// the last file activated, so one gesture is reported once
	activated   string
	activatedAt time.Time

	// the filter field: its id, whether it is to take the focus, and whether
	// the reader asked to go on into the listing (Enter, arrow down), with
	// the text that was asked for
	filterID    uint64
	focusFilter bool
	enterList   bool
	enterFor    string

	// names cut to their column, and the outline's name column as the table
	// last had it
	elided       map[elideKey]string
	outlineNameW float32

	// what the listings in the cache were read under
	followLinks bool

	// outline mode
	tree     tree.State
	nodes    []Entry
	outlineT tree.Tree

	// width persistence (ADR-0151): per view, whether a report was seen and
	// the column signature the resolver last saw
	widthsSeenList    bool
	widthsSeenOutline bool
	widthSigList      string
	widthSigOutline   string
	// without a resolver: whether the view has had its first frame, which
	// is when the seed generation moves (see seedWidthEpoch)
	widthSeededList    bool
	widthSeededOutline bool
}

func (st *State) ensure() {
	if st.selected == nil {
		st.selected = make(map[string]struct{}, 8)
	}
	if st.cache == nil {
		st.cache = make(map[string]*listing, 16)
	}
	if st.dir == "" {
		st.dir = "."
	}
	if st.job == nil {
		st.job = &bgjob.Runner[searchResult]{}
	}
}

// Dir is the current directory as an io/fs path; "." is the root.
func (st *State) Dir() string {
	if st.dir == "" {
		return "."
	}
	return st.dir
}

// SetDir changes the current directory and clears the selection and the
// cursor — selection is per directory, as in every file manager. The path is
// cleaned; "" and "/" mean the root. It is not checked against the tree: a
// directory that does not exist lists as an error row.
func (st *State) SetDir(dir string) {
	st.ensure()
	dir = path.Clean(strings.TrimPrefix(dir, "/"))
	if dir == "" || dir == "/" {
		dir = "."
	}
	if dir == st.dir {
		return
	}
	st.dir = dir
	st.clearSelection()
}

// Up moves to the parent directory; false at the root. The cursor is left on
// the directory just left, with nothing selected, so that a reader looking
// through several directories finds the place again.
func (st *State) Up() bool {
	st.ensure()
	if st.dir == "." {
		return false
	}
	st.climb(path.Dir(st.dir))
	return true
}

// climb moves to dir, one of the current directory's ancestors, and leaves
// the cursor on the directory in it that leads back down.
func (st *State) climb(dir string) {
	from := st.dir
	st.SetDir(dir)
	below := relTo(st.dir, from)
	if i := strings.IndexByte(below, '/'); i >= 0 {
		below = below[:i]
	}
	st.cursor = joinPath(st.dir, below)
}

// FocusFilter gives the filter field the keyboard on the next frame: for a
// host that opens the browser to find something.
func (st *State) FocusFilter() { st.focusFilter = true }

// Filter is the quick filter text; SetFilter replaces it. The text is one
// case-insensitive RE2 pattern matched anywhere in the io/fs path of every
// entry under the current directory, at any depth ("src/util/u.go", "/" the
// separator, no leading slash), so `^src/` keeps a subtree and `\.go$` an
// extension wherever it is. A pattern that does not compile matches as a
// literal substring instead (ADR-0164 §SD2), and [State.FilterLiteral]
// reports that it did. Where the pattern runs is [State.search]'s concern.
func (st *State) Filter() string     { return st.filter }
func (st *State) SetFilter(s string) { st.filter = s }

// FilterLiteral reports whether the filter text failed to compile as a
// regex and is matching as a quoted literal.
func (st *State) FilterLiteral() bool {
	st.matcher()
	return st.filterLiteral
}

// FilterMatches reports whether the quick filter lists p, an io/fs path
// from the root, as a match: p lies under the current directory, every
// directory on the way there and p itself are rows (dot-names only with
// showHidden, nothing keep refuses), and p matches the pattern as
// [State.Filter] reads it. It is false while no filter is set. It answers
// for any path, listed or not, so a host can hold paths it knows from
// elsewhere to the filter the reader typed; the entries keep sees carry
// Name, Path and IsDir only, p being taken for a file.
func (st *State) FilterMatches(p string, showHidden bool, keep func(Entry) bool) bool {
	re := st.matcher()
	if re == nil {
		return false
	}
	dir := st.Dir()
	rel := relTo(dir, p)
	if dir != "." && rel == p {
		return false
	}
	segs := strings.Split(rel, "/")
	cur := dir
	for _, seg := range segs[:len(segs)-1] {
		cur = joinPath(cur, seg)
		if !shown(Entry{Name: seg, Path: cur, IsDir: true}, showHidden, keep) {
			return false
		}
	}
	return shown(Entry{Name: segs[len(segs)-1], Path: p}, showHidden, keep) && re.MatchString(p)
}

// matcher returns the compiled filter, nil for an empty one, rebuilding
// only when the text changed since the previous call.
func (st *State) matcher() *regexp.Regexp {
	src := strings.TrimSpace(st.filter)
	if src == "" {
		st.filterSrc, st.filterRe, st.filterLiteral = "", nil, false
		return nil
	}
	if src == st.filterSrc && st.filterRe != nil {
		return st.filterRe
	}
	re, err := regexp.Compile("(?i)" + src)
	st.filterLiteral = err != nil
	if err != nil {
		re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(src))
	}
	st.filterSrc, st.filterRe = src, re
	return re
}

// Sort is the current order; SetSort replaces it.
func (st *State) Sort() (by SortByE, desc bool) { return st.sortBy, st.sortDesc }
func (st *State) SetSort(by SortByE, desc bool) {
	st.sortBy, st.sortDesc = by, desc
}

// Selection is the selected paths, sorted.
func (st *State) Selection() (paths []string) {
	if len(st.selected) == 0 {
		return nil
	}
	paths = make([]string, 0, len(st.selected))
	for p := range st.selected {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return
}

// IsSelected reports whether p is selected.
func (st *State) IsSelected(p string) bool {
	_, ok := st.selected[p]
	return ok
}

// Select sets p's selection; SelectOnly makes p the whole selection and the
// cursor; ClearSelection empties it.
func (st *State) Select(p string, on bool) {
	st.ensure()
	if on {
		st.selected[p] = struct{}{}
	} else {
		delete(st.selected, p)
	}
}

func (st *State) SelectOnly(p string) {
	st.ensure()
	clear(st.selected)
	st.selected[p] = struct{}{}
	st.cursor = p
}

func (st *State) ClearSelection() { st.clearSelection() }

func (st *State) clearSelection() {
	st.ensure()
	clear(st.selected)
	st.cursor = ""
}

// Cursor is the keyboard cursor's path, "" for none.
func (st *State) Cursor() string     { return st.cursor }
func (st *State) SetCursor(p string) { st.cursor = p }

// Invalidate drops every cached listing, so the next frame re-reads what it
// shows. The selection and the directory stay.
func (st *State) Invalidate() {
	st.cache = nil
	st.StopSearch()
	st.ensure()
}

// rekey adopts a new cache key: the cache goes, the selection goes, the
// directory stays (ADR-0200 §SD3: the same path across two snapshots).
func (st *State) rekey(key string) (changed bool) {
	st.ensure()
	if key == st.cacheKey {
		return false
	}
	st.cacheKey = key
	st.cache = make(map[string]*listing, 16)
	st.clearSelection()
	return true
}

// read returns dir's listing, from the cache or from fsys.
func (st *State) read(fsys fs.FS, dir string) *listing {
	st.ensure()
	if l, ok := st.cache[dir]; ok {
		return l
	}
	l := readListing(fsys, dir, st.followLinks)
	st.cache[dir] = l
	return l
}

// setFollowLinks adopts the host's reading of links, dropping the listings
// read under the other one.
func (st *State) setFollowLinks(on bool) {
	if st.followLinks != on {
		st.followLinks = on
		st.Invalidate()
	}
}

// readListing reads one directory: every child with its info, in the order
// fs.ReadDir returns them (by name, which is what Ord then indexes).
// follow resolves links ([Input.FollowLinks]).
func readListing(fsys fs.FS, dir string, follow bool) (l *listing) {
	l = &listing{}
	if fsys == nil {
		l.err = errors.New("fsbrowser: no file system")
		return
	}
	des, err := fs.ReadDir(fsys, dir)
	if err != nil {
		l.err = err
		return
	}
	l.entries = make([]Entry, 0, len(des))
	for i, de := range des {
		e := Entry{
			Name:      de.Name(),
			Path:      joinPath(dir, de.Name()),
			IsDir:     de.IsDir(),
			IsSymlink: de.Type()&fs.ModeSymlink != 0,
			Mode:      de.Type(),
			Ord:       i,
		}
		if info, ierr := de.Info(); ierr != nil {
			e.InfoErr = ierr
		} else {
			e.Size = info.Size()
			e.ModTime = info.ModTime()
			e.Mode = info.Mode()
		}
		if follow && e.IsSymlink {
			e.resolve(fsys)
		}
		l.entries = append(l.entries, e)
	}
	return
}

// resolve gives a link's entry what the link leads to. One that leads nowhere
// keeps no size and no time: those of the link itself read as a file's.
func (inst *Entry) resolve(fsys fs.FS) {
	info, err := fs.Stat(fsys, inst.Path)
	if err != nil {
		inst.InfoErr, inst.Size, inst.ModTime = err, 0, time.Time{}
		return
	}
	inst.IsDir = info.IsDir()
	inst.Size, inst.ModTime, inst.Mode, inst.InfoErr = info.Size(), info.ModTime(), info.Mode(), nil
}

func joinPath(dir, name string) string {
	if dir == "." || dir == "" {
		return name
	}
	return dir + "/" + name
}

// shown reports whether e is a row at all, before any quick filter: a
// dot-name only when asked for, and nothing the host's Keep refuses.
func shown(e Entry, showHidden bool, keep func(Entry) bool) bool {
	if !showHidden && strings.HasPrefix(e.Name, ".") {
		return false
	}
	return keep == nil || keep(e)
}

// view filters and sorts a listing into dst: what [shown] refuses is out,
// then the quick filter as a regex over the entry's path (see
// [State.Filter]), directories first, then the chosen order. A directory
// whose path does not match is out along with its subtree, in both modes.
func (st *State) view(l *listing, showHidden bool, keep func(Entry) bool, dst []Entry) []Entry {
	dst = dst[:0]
	if l == nil {
		return dst
	}
	re := st.matcher()
	for _, e := range l.entries {
		if !shown(e, showHidden, keep) {
			continue
		}
		if re != nil && !re.MatchString(e.Path) {
			continue
		}
		dst = append(dst, e)
	}
	sortEntries(dst, st.sortBy, st.sortDesc, false)
	return dst
}

// entryOfMatch is an [Entry] for a match the file system answered. The
// ordinal is the match's index: unique across the answer, which is what the
// row's widget ids need, and stable while the answer is.
func entryOfMatch(m fsmatch.Match, ord int) Entry {
	e := Entry{Name: path.Base(m.Path), Path: m.Path, Ord: ord}
	if m.Info != nil {
		e.Mode = m.Info.Mode()
		e.IsDir = e.Mode.IsDir()
		e.IsSymlink = e.Mode&fs.ModeSymlink != 0
		e.Size = m.Info.Size()
		e.ModTime = m.Info.ModTime()
	}
	return e
}

// relTo is p as a search row shows it: relative to the directory searched.
func relTo(dir, p string) string {
	if dir == "." || dir == "" {
		return p
	}
	return strings.TrimPrefix(p, dir+"/")
}

// sortEntries orders a view: directories first, then the column, then the
// name — or the whole path, which is what search rows from several
// directories order by. The direction is the column's: entries equal in it,
// and directories by size, which they do not have, are in name order either
// way.
func sortEntries(es []Entry, by SortByE, desc bool, byPath bool) {
	slices.SortStableFunc(es, func(a, b Entry) int {
		// Directories first, whatever the column and the direction.
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		var c int
		switch by {
		case SortBySize:
			if !a.IsDir {
				c = cmp.Compare(a.Size, b.Size)
			}
		case SortByModTime:
			c = a.ModTime.Compare(b.ModTime)
		}
		if c != 0 && desc {
			return -c
		}
		if c == 0 {
			an, bn := a.Name, b.Name
			if byPath {
				an, bn = a.Path, b.Path
			}
			c = cmp.Compare(strings.ToLower(an), strings.ToLower(bn))
			if c == 0 {
				c = cmp.Compare(an, bn)
			}
		}
		if desc && by == SortByName {
			c = -c
		}
		return c
	})
}

// SizeText is a size as the size column shows it, for a host that names one
// beside the listing: IEC units, one decimal above a kibibyte.
func SizeText(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 5; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// TimeText is a modification time as the time column shows it: local date and
// time to the minute, empty for the zero time.
func TimeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}
