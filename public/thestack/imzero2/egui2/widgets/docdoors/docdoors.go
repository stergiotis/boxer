// Package docdoors draws the Open… panel of a base tool: where a document
// of its family is opened from (ADR-0415 §SD7).
//
// A base tool — the window a minted document is worked on in — offers the
// same sources under the same words: Committed, the documents the build
// ships; Stored, the ones its store keeps; and File…, one file the person
// chooses. This package draws the panel's head ([Render]) and a list of
// documents ([RenderList]); what a source holds and how a document is
// opened is the tool's.
//
// Both are immediate-mode and keep no state: the tool holds the chosen
// source and gives it by pointer.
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
