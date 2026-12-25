// Package fsbrowser renders any [io/fs.FS] as a file browser: one directory at
// a time as a sortable list, or the tree below the current directory as an
// outline, with a breadcrumb above, a quick filter, a selection, a keyboard
// cursor, and host-supplied columns beside name, size and modification time
// (ADR-0200 §SD2).
//
// # What the host owns
//
// The host owns the [State] — current directory, filter, sort, selection,
// cursor, the directory cache and the outline's expansion — and the [io/fs.FS]
// the browser reads. The widget reads directories on demand through
// [io/fs.ReadDir] and caches each listing under the host's [Input.CacheKey];
// a host whose tree cannot change under it (a lading snapshot) keeps the key
// fixed and never pays a read twice, a host over a live tree calls
// [State.Invalidate] when it wants a re-read. A change of CacheKey drops the
// cache and the selection and keeps the directory, so two snapshots of one
// mount are browsed at the same path — synchronized browsing is the default
// the location model gives for free.
//
// The host also says what is a row at all. [Input.ShowHidden] admits
// dot-names, and [Input.Keep] is the host's standing restriction, a predicate
// over each entry: a dialog that opens only some extensions, or that lists
// directories alone, is a browser with a Keep (the filepicker package is that
// host). [Input.KeepLabel] names that restriction in words, in the filter row
// and in an empty listing. [Input.FollowLinks] shows a symbolic link as what it
// leads to, so that a link to a directory can be entered; it is off by default
// because a link may lead out of the directory a host has rooted its file
// system at. [Input.SingleSelect] holds the selection to one path.
// [Input.MaxHeight] bounds the whole widget, breadcrumb and filter included.
// [Input.FillWidth] makes the columns span the pane, the name column taking
// what the others leave; fill.go says why that has to be a splitter.
//
// # What the widget decides, and what it reports
//
// A click selects (ctrl toggles, shift extends from the cursor), a double
// click or Enter *activates*: a directory is entered (list mode) or toggled
// (outline mode), a file is reported in [Result.Activated] for the host to
// preview or open. Backspace goes up a directory and leaves the cursor, not
// the selection, on the one it came from; the arrows, Home, End, Page
// Up and Page Down move the cursor and the selection with it, and the table
// scrolls to a cursor that moved, by a key or by the host. In the filter field
// Enter and arrow down go on to the first match and Escape empties the field;
// with [Input.CaptureEscape] an Escape that has nothing to empty is the host's
// ([Result.Escaped]), which is how a dialog closes. Nothing here
// writes: the browser has no notion of copy, move, rename or delete, which is
// what makes it safe over a read-only store and over a capability grant.
//
// The quick filter is one case-insensitive RE2 pattern over the io/fs path
// of every entry under the current directory, at any depth, "/" the
// separator — `^src/` keeps a subtree, `\.go$` an extension wherever it is
// — typed in the regexedit box (ADR-0164 §SD4). Text that does not compile
// matches as a literal substring and the box says so. While a filter is
// set both modes show the matches as one list, each row named by its path
// under the current directory; a directory that matches is a row that can
// be entered. Where the pattern runs is the file system's choice: one that
// implements [fsmatch.FS] answers in one call — the lading adapter hands
// the pattern to ClickHouse's match() over the path column — and any other
// is walked. Both stop at a cap and say which: a pattern matching thousands
// of paths is one to refine, and a tree too big to walk is one to search
// from further down.
//
// Either way the search is a background job (search.go): it starts once the
// filter text has stood still, runs off the render thread, shows the
// standard job row — bar, share, time left, Cancel — in the filter row, and
// lists its matches as they are found. With [Input.Tasks] it is also a
// keelson task (ADR-0038) the host's task monitor lists and can cancel. Two
// things follow for a host: its file system is read from the job's goroutine
// as well as the render thread, and so is its [Input.Keep]; and a host that
// stops rendering a browser calls [State.StopSearch].
//
// A listing without rows says why under its header: an empty directory, one
// whose names are all hidden or kept out, a filter without a match, or a
// directory that cannot be read, with the error as it came below the sentence.
// A name or path too long for its column loses its middle ([ElidePath]), so
// two versions of a file stay apart; the hover has all of it.
//
// # Modes
//
// [ModeList] shows the current directory's children in an etable — directories
// first, then files — and is the mode a file-transfer client opens in.
// [ModeOutline] shows the tree under the current directory through
// widgets/tree (ADR-0176): children load when a node is opened and never
// before, an unread directory shows a disclosure control because it might
// have children, and an empty one turns into a leaf once read. Both modes
// share the State, the columns and the cursor.
package fsbrowser
