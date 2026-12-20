// Package docdoors draws the doors of a base tool: where a document of its
// family is opened from (ADR-0415 §SD7).
//
// A base tool — the window a minted document is worked on in — offers the
// same sources under the same words: Committed, the documents the build
// ships; Stored, the ones its store keeps; and a file the person chooses.
// What a source holds and how a document is opened is the tool's.
//
// A tool with a menu bar draws the doors as items of its document menu
// ([RenderMenu]): the file dialog one click into the menu, the committed
// documents a submenu, and the store's list a command that shows it in the
// window, under [RenderListHead]; the documents of a file that holds
// several are a submenu, the one open checked. A tool without one draws the Open… panel:
// its head ([Render]) switches between the lists and holds the file
// command. Either way a list of documents is [RenderList].
//
// All of it is immediate-mode and keeps no state: the tool holds what is
// shown and gives it by pointer.
package docdoors

import (
	"strconv"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// The words every base tool uses for its doors.
const (
	// LabelOpen is the command that shows the panel.
	LabelOpen = "Open…"
	// LabelCommitted names the list of the documents the build ships.
	LabelCommitted = "Committed"
	// LabelStored names the list of the documents the store keeps.
	LabelStored = "Stored"
	// LabelFromFile names the list of a file that holds several documents.
	LabelFromFile = "File"
	// LabelFile is the command that opens the host's file dialog.
	LabelFile = "File…"
	// LabelFileBusy is what the file command reads while a file is read.
	LabelFileBusy = "Opening…"
	// LabelRefresh is the command that reads the shown list again.
	LabelRefresh = "Refresh"
	// LabelClose is the command that puts the panel away.
	LabelClose = "Close"

	// TipCommitted says what the committed list holds.
	TipCommitted = "The documents this build ships, each in a book of a package."
	// TipStored says what the stored list holds.
	TipStored = "The documents the store keeps: written while a host ran."

	// LabelOpenFile is the menu's command that opens the host's file dialog.
	LabelOpenFile = "Open file…"
	// LabelOpenFileBusy is what that command reads while a file is read.
	LabelOpenFileBusy = "Opening a file…"
	// LabelOpenFromFile is the menu's submenu of the documents of the file
	// read last, where it holds more than one.
	LabelOpenFromFile = "Open from the file"
	// LabelOpenStored is the menu's command that shows the store's list.
	LabelOpenStored = "Open from the store…"
	// LabelOpenCommitted is the menu's submenu of the documents the build
	// ships.
	LabelOpenCommitted = "Open committed"

	// WhyFileBusy is why the file command is greyed while a file is read.
	WhyFileBusy = "A file is being opened."
)

// SourceE is which list the panel shows.
type SourceE uint8

const (
	// SourceCommitted lists the documents of the registered books.
	SourceCommitted SourceE = iota
	// SourceStored lists the documents of the tool's store.
	SourceStored
	// SourceFile lists the documents of the file last read, where it holds
	// more than one.
	SourceFile
)

// Input is the panel's head for one frame.
type Input struct {
	Ids      *c.WidgetIdStack
	ScopeKey string
	// Title says what is opened: "Open a notebook".
	Title string
	// Source is the list shown; the choice is written through it.
	Source *SourceE
	// Stored offers the store's list; a tool without a store leaves it
	// out. FileList offers the list of the file last read.
	Stored   bool
	FileList bool
	// Refresh offers reading the shown list again.
	Refresh bool
	// File offers the file command, with FileTip saying what a file may
	// be; FileBusy says one is being read.
	File     bool
	FileTip  string
	FileBusy bool
}

// Result is what the person did in the head this frame.
type Result struct {
	Refresh bool
	File    bool
	Close   bool
}

// Render draws the head into the row the caller has open: the title, the
// choice of list, and the commands. A choice that is not offered is not
// kept: the source falls back to Committed.
func Render(in Input) (res Result) {
	if in.Ids == nil || in.Source == nil {
		return
	}
	if (*in.Source == SourceStored && !in.Stored) || (*in.Source == SourceFile && !in.FileList) {
		*in.Source = SourceCommitted
	}
	for range c.IdScope(in.Ids.PrepareStr(in.ScopeKey)) {
		if in.Title != "" {
			c.Label(in.Title).Send()
		}
		if in.Stored || in.FileList {
			sel := selector.Segmented(in.Ids, "source", in.Source).
				OptionIcon(SourceCommitted, "", LabelCommitted, TipCommitted)
			if in.Stored {
				sel = sel.OptionIcon(SourceStored, "", LabelStored, TipStored)
			}
			if in.FileList {
				sel = sel.Option(SourceFile, LabelFromFile)
			}
			sel.Send()
		}
		if in.Refresh {
			if c.Button(in.Ids.PrepareStr("refresh"), c.Atoms().Text(LabelRefresh).Keep()).SendResp().HasPrimaryClicked() {
				res.Refresh = true
			}
		}
		if in.File {
			label := LabelFile
			if in.FileBusy {
				label = LabelFileBusy
			}
			for range c.EnabledUi(!in.FileBusy).KeepIter() {
				b := c.Button(in.Ids.PrepareStr("file"), c.Atoms().Text(label).Keep())
				if in.FileTip != "" {
					b = b.HoverText(in.FileTip)
				}
				if b.SendResp().HasPrimaryClicked() && !in.FileBusy {
					res.File = true
				}
			}
		}
		if c.Button(in.Ids.PrepareStr("close"), c.Atoms().Text(LabelClose).Keep()).SendResp().HasPrimaryClicked() {
			res.Close = true
		}
	}
	return
}

// Row is one document of a list.
type Row struct {
	// Title is what the person picks by.
	Title string
	// Detail says where it lies or what it is of, beside the title.
	Detail string
}

// ListInput is one list of documents for one frame.
type ListInput struct {
	Ids      *c.WidgetIdStack
	ScopeKey string
	// Count is the line above the rows: how many, of what, with what.
	Count string
	Rows  []Row
	// Empty is what the list says when it holds nothing: what would be
	// here, and where else to look.
	Empty string
	// MaxHeight bounds the rows; zero takes DefaultListHeight.
	MaxHeight float32
}

// DefaultListHeight is the height a list scrolls past.
const DefaultListHeight float32 = 220

// ListResult is the row the person picked this frame.
type ListResult struct {
	// Picked says a row was clicked, and Row which.
	Picked bool
	Row    int
}

// RenderList draws a list of documents, each a button the person picks it
// by with its detail beside it.
func RenderList(in ListInput) (res ListResult) {
	if in.Ids == nil {
		return
	}
	if len(in.Rows) == 0 {
		if in.Empty != "" {
			c.Label(in.Empty).Wrap().Send()
		}
		return
	}
	if in.Count != "" {
		c.Label(in.Count).Send()
	}
	h := in.MaxHeight
	if h <= 0 {
		h = DefaultListHeight
	}
	for range c.IdScope(in.Ids.PrepareStr(in.ScopeKey)) {
		for range c.ScrollArea().Vscroll(true).MaxHeight(h).AutoShrink(false, true).KeepIter() {
			for i, row := range in.Rows {
				for range c.IdScope(in.Ids.PrepareSeq(uint64(i))) {
					for range c.Horizontal().KeepIter() {
						if c.Button(in.Ids.PrepareStr("row"), c.Atoms().Text(row.Title).Keep()).SendResp().HasPrimaryClicked() {
							res.Picked, res.Row = true, i
						}
						if row.Detail != "" {
							for rt := range c.RichTextLabel(row.Detail) {
								rt.Weak()
							}
						}
					}
				}
			}
		}
	}
	return
}

// CountLine is the usual line above a list: "3 notebooks committed with
// this build".
func CountLine(n int, what string) (line string) {
	return strconv.Itoa(n) + " " + what
}

// MenuInput is the doors as items of a tool's document menu, for one frame.
type MenuInput struct {
	Ids      *c.WidgetIdStack
	ScopeKey string
	// FileTip says what a file may be. FileWhy greys the file command and
	// says why in its hover: the host has no file dialog, another round trip
	// is under way. FileBusy says a file is being read.
	FileTip  string
	FileWhy  string
	FileBusy bool
	// FileList offers the submenu of the documents of the file read last,
	// FileRows, with FileCurrent the one open (-1 for none); a tool whose
	// files hold one document leaves it out. FileListTip says which file
	// that is, as the submenu's first line. Where FileRows is empty one greyed
	// item stands for the submenu, with FileListWhy in its hover.
	FileList    bool
	FileListTip string
	FileListWhy string
	FileRows    []Row
	FileCurrent int
	// Stored offers the command that shows the store's list, with
	// StoredTip saying what the store holds; a tool without a store leaves
	// it out.
	Stored    bool
	StoredTip string
	// Committed are the documents the build ships, each an item of the
	// submenu with its detail in its hover. CommittedEmpty is why there is
	// none, the hover of the greyed item that stands for the submenu then.
	Committed      []Row
	CommittedEmpty string
}

// MenuResult is the item the person chose this frame.
type MenuResult struct {
	// File says the file command was chosen, Stored the store's. FileList
	// says a document of the last file's submenu was picked, and FileRow
	// which.
	File     bool
	FileList bool
	FileRow  int
	Stored   bool
	// Committed says a committed document was picked, and Row which.
	Committed bool
	Row       int
}

// RenderMenu draws the doors into the menu the caller has open: the file
// command, the documents of the file read last and the committed documents
// as submenus, and the store's command. The items
// are the same in every state; one that does not apply is greyed with the
// reason in its hover.
func RenderMenu(in MenuInput) (res MenuResult) {
	if in.Ids == nil {
		return
	}
	for range c.IdScope(in.Ids.PrepareStr(in.ScopeKey)) {
		label, tip, why := LabelOpenFile, in.FileTip, in.FileWhy
		if in.FileBusy {
			label, why = LabelOpenFileBusy, WhyFileBusy
		}
		res.File = menuItem(in.Ids.PrepareStr("file"), label, tip, why)
		if in.FileList {
			res.FileList, res.FileRow = renderFileMenu(in)
		}
		if in.Stored {
			res.Stored = menuItem(in.Ids.PrepareStr("stored"), LabelOpenStored, in.StoredTip, "")
		}
		if len(in.Committed) == 0 {
			why = in.CommittedEmpty
			if why == "" {
				why = "This build ships no document."
			}
			_ = menuItem(in.Ids.PrepareStr("committedNone"), LabelOpenCommitted, "", why)
			return
		}
		for range c.MenuButton(c.Atoms().Text(LabelOpenCommitted).Keep()).KeepIter() {
			for range c.IdScope(in.Ids.PrepareStr("committed")) {
				for i, row := range in.Committed {
					for range c.IdScope(in.Ids.PrepareSeq(uint64(i))) {
						if menuItem(in.Ids.PrepareStr("row"), row.Title, row.Detail, "") {
							res.Committed, res.Row = true, i
						}
					}
				}
			}
		}
	}
	return
}

// renderFileMenu draws the submenu of the last file's documents, or the
// greyed item that stands for it where there are none.
func renderFileMenu(in MenuInput) (picked bool, row int) {
	if len(in.FileRows) == 0 {
		why := in.FileListWhy
		if why == "" {
			why = "No file that holds several documents was opened."
		}
		_ = menuItem(in.Ids.PrepareStr("fileList"), LabelOpenFromFile, in.FileListTip, why)
		return
	}
	for range c.MenuButton(c.Atoms().Text(LabelOpenFromFile).Keep()).KeepIter() {
		if in.FileListTip != "" {
			for rt := range c.RichTextLabel(in.FileListTip) {
				rt.Weak()
			}
		}
		for range c.IdScope(in.Ids.PrepareStr("fileRows")) {
			for i, r := range in.FileRows {
				for range c.IdScope(in.Ids.PrepareSeq(uint64(i))) {
					b := c.Button(in.Ids.PrepareStr("row"), c.Atoms().Text(r.Title).Keep()).Selected(i == in.FileCurrent)
					if r.Detail != "" {
						b = b.HoverText(r.Detail)
					}
					if b.SendResp().HasPrimaryClicked() {
						picked, row = true, i
					}
				}
			}
		}
	}
	return
}

// menuItem draws one command of a menu, greyed with why in its hover when
// why is not ""; it says whether the command was chosen.
func menuItem(id c.WidgetIdCreatorI, label string, tip string, why string) (chosen bool) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		b := c.Button(id, c.Atoms().Text(label).Keep())
		if tip != "" {
			b = b.HoverText(tip)
		}
		chosen = b.SendResp().HasPrimaryClicked() && why == ""
	}
	return
}

// ListHeadInput is the row above a list the window shows by itself, for
// one frame.
type ListHeadInput struct {
	Ids      *c.WidgetIdStack
	ScopeKey string
	// Title says what the list holds: "Notebooks in the store".
	Title string
	// Refresh offers reading the list again.
	Refresh bool
}

// ListHeadResult is what the person did in the row this frame.
type ListHeadResult struct {
	Refresh bool
	Close   bool
}

// RenderListHead draws the head of one list into the row the caller has
// open: what it lists, reading it again, and putting it away. It is the
// head of a list a menu's command shows; the panel that switches between
// lists has [Render].
func RenderListHead(in ListHeadInput) (res ListHeadResult) {
	if in.Ids == nil {
		return
	}
	for range c.IdScope(in.Ids.PrepareStr(in.ScopeKey)) {
		if in.Title != "" {
			for rt := range c.RichTextLabel(in.Title) {
				rt.Strong()
			}
		}
		if in.Refresh {
			if c.Button(in.Ids.PrepareStr("refresh"), c.Atoms().Text(LabelRefresh).Keep()).Kind(c.ButtonKindGhost).SendResp().HasPrimaryClicked() {
				res.Refresh = true
			}
		}
		if c.Button(in.Ids.PrepareStr("close"), c.Atoms().Text(LabelClose).Keep()).Kind(c.ButtonKindGhost).SendResp().HasPrimaryClicked() {
			res.Close = true
		}
	}
	return
}
