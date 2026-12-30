package mdedit

import (
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// The window's commands (ADR-0437). The menus hold every one of them, listed
// in every state and greyed with the reason in the hover where one does not
// apply (keelson-ux C4). The one row under the menu bar repeats what a writer
// uses all the time: Save, the view, the formatting and find. The status row
// at the bottom says which document this is and how it stands.

var _ app.MenuBarAppI = (*App)(nil)

var (
	atomsMenuFile   = c.Atoms().Text("File").Keep()
	atomsMenuEdit   = c.Atoms().Text("Edit").Keep()
	atomsMenuInsert = c.Atoms().Text("Insert").Keep()
	atomsMenuView   = c.Atoms().Text("View").Keep()
	atomsMenuFormat = c.Atoms().Text("Format").Keep()
)

// RenderMenus are the window's menus, in the menu bar the host draws. The
// host calls it just before Frame, so what an item does to the buffer is in
// everything Frame derives from it.
func (inst *App) RenderMenus(app.FrameContextI) {
	menu := func(key string, body func()) {
		for range c.IdScope(inst.ids.PrepareStr(key)) {
			body()
		}
	}
	for range c.MenuButton(atomsMenuFile).KeepIter() {
		menu("menu-file", inst.renderFileMenu)
	}
	for range c.MenuButton(atomsMenuEdit).KeepIter() {
		menu("menu-edit", inst.renderEditMenu)
	}
	for range c.MenuButton(atomsMenuInsert).KeepIter() {
		menu("menu-insert", inst.renderInsertMenu)
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		menu("menu-view", inst.renderViewMenu)
	}
}

const (
	whyFileBusy   = "A file is being chosen, read or written."
	whySending    = "The document is on its way to boxer.facts."
	whyCopying    = "A copy is under way."
	whyNotebook   = "This document is not a notebook: it holds no query with a name."
	whyNoSnapshot = "This document was not loaded from a snapshot."
	whyNoLink     = "A link names a document in a snapshot, and this one was not loaded from there."
)

func (inst *App) renderFileMenu() {
	why := ""
	if inst.fileUnsettled() {
		why = whyFileBusy
	}
	if cmdwidget.Item(inst.ids.PrepareStr("open"), icons.PhFolderOpen+" Open…").Tip(tipOpen).Why(why).SendResp() {
		inst.openFile()
	}
	if cmdwidget.Item(inst.ids.PrepareStr("save"), icons.PhFloppyDisk+" Save").Tip(tipSave).Why(why).SendResp() {
		inst.saveFile(false)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("saveas"), "Save as…").Tip(tipSaveAs).Why(why).SendResp() {
		inst.saveFile(true)
	}
	c.Separator().Send()
	copying := ""
	if inst.exportInFlight() {
		copying = whyCopying
	}
	if cmdwidget.Item(inst.ids.PrepareStr("copy"), "Copy the document").Tip(tipCopy).Why(copying).SendResp() {
		inst.exportClipboard()
	}
	why = copying
	if _, ok := inst.linkHere(); !ok {
		why = whyNoLink
	}
	if cmdwidget.Item(inst.ids.PrepareStr("copylink"), "Copy a link to this place").Tip(tipCopyLink).Why(why).SendResp() {
		if link, ok := inst.linkHere(); ok {
			// Composed by the app from the caret's place: the system's label.
			inst.copyToClipboard("the link", link, agentrun.Label{Level: agentrun.LevelSystem}, false)
		}
	}
	why = copying
	if inst.snapRef == nil {
		why = whyNoSnapshot
	}
	if cmdwidget.Item(inst.ids.PrepareStr("mountcmd"), "Copy the rclone mount command").Tip(tipMountCommand).Why(why).SendResp() {
		inst.copyMountCommand()
	}
	c.Separator().Send()
	why = ""
	if inst.sendInFlight() {
		why = whySending
	}
	if cmdwidget.Item(inst.ids.PrepareStr("upload"), "Upload to boxer.facts").Tip(tipUpload).Why(why).SendResp() {
		inst.sendDoc(false)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("sendplay"), "Send to play").Tip(tipSendPlay).Why(why).SendResp() {
		inst.sendDoc(true)
	}
	why = ""
	switch {
	case !inst.bufferIsNotebook():
		why = whyNotebook
	case inst.notebookBusy():
		why = "The notebook window is being opened."
	}
	if cmdwidget.Item(inst.ids.PrepareStr("opennotebook"), "Open in notebook").Tip(tipOpenNotebook).Why(why).SendResp() {
		inst.openInNotebook()
	}
}

const (
	whySourceUndo   = "The source pane keeps its own undo: Ctrl+Z in it. The Blocks view has one for the whole document."
	whyNothingUndo  = "Nothing has been changed in this view."
	whyNothingRedo  = "Nothing was undone."
	whyReading      = "The Read view changes nothing. Choose another view to edit."
	whyNoText       = "Open a block of text first: click it."
	whyNoQuery      = "Type what to find first."
	whyNoMatch      = "Nothing matches."
	whyNoReplace    = "Replacing works in the Split and Source views, where its matches are on screen."
	whyNoNumbering  = "Numbering works in the Split and Source views."
	whyNoHeadings   = "The document has no headings."
	tipReplaceField = "Show the row that replaces what find has matched."
)

func (inst *App) renderEditMenu() {
	undo, redo := whySourceUndo, whySourceUndo
	switch {
	case inst.viewMode == viewRead:
		undo, redo = whyReading, whyReading
	case inst.viewMode == viewBlocks && inst.blocks != nil:
		undo, redo = "", ""
		if !inst.blocks.CanUndo() {
			undo = whyNothingUndo
		}
		if !inst.blocks.CanRedo() {
			redo = whyNothingRedo
		}
	}
	if cmdwidget.Item(inst.ids.PrepareStr("undo"), "Undo").Shortcut("Ctrl+Z").Why(undo).SendResp() {
		inst.inBlocks(func() { inst.blocks.Undo() })
	}
	if cmdwidget.Item(inst.ids.PrepareStr("redo"), "Redo").Shortcut("Ctrl+Y").Why(redo).SendResp() {
		inst.inBlocks(func() { inst.blocks.Redo() })
	}
	c.Separator().Send()
	for range c.MenuButton(atomsMenuFormat).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("format")) {
			inst.renderFormatMenu()
		}
	}
	c.Separator().Send()
	step := ""
	switch {
	case inst.find.query == "":
		step = whyNoQuery
	case len(inst.find.matches) == 0:
		step = whyNoMatch
	}
	if cmdwidget.Item(inst.ids.PrepareStr("find-next"), "Find next").Shortcut("Enter").Tip(tipFindNext).Why(step).SendResp() {
		inst.gotoMatch(stepIndex(inst.find.idx, len(inst.find.matches), 1), true)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("find-prev"), "Find previous").Shortcut("Shift+Enter").Tip(tipFindPrev).Why(step).SendResp() {
		inst.gotoMatch(stepIndex(inst.find.idx, len(inst.find.matches), -1), true)
	}
	if cmdwidget.Check(inst.ids.PrepareStr("replace"), "Replace", inst.find.showReplace).Tip(tipReplaceField).Why(inst.whyNoReplace()).SendResp() {
		inst.find.showReplace = !inst.find.showReplace
	}
	c.Separator().Send()
	why := ""
	switch {
	case !inst.editorVisible():
		why = whyNoNumbering
	case inst.doc == nil || len(inst.doc.Headings()) == 0:
		why = whyNoHeadings
	}
	if cmdwidget.Item(inst.ids.PrepareStr("renumber"), "Number the headings").Tip(tipOutlineRenumber).Why(why).SendResp() {
		inst.numberAction = numberActRenumber
	}
	if cmdwidget.Item(inst.ids.PrepareStr("unnumber"), "Remove the heading numbers").Tip(tipOutlineStripNumbers).Why(why).SendResp() {
		inst.numberAction = numberActStrip
	}
}

func (inst *App) whyNoReplace() string {
	if inst.editorVisible() {
		return ""
	}
	return whyNoReplace
}

// headingItems are the levels the Format menu offers; Ctrl+4 to Ctrl+6 set
// the ones below.
var headingItems = []struct {
	key, label, shortcut string
	level                int
}{
	{"h1", "Heading 1", "Ctrl+1", 1}, {"h2", "Heading 2", "Ctrl+2", 2}, {"h3", "Heading 3", "Ctrl+3", 3}, {"h0", "Paragraph", "Ctrl+0", 0},
}

func (inst *App) renderFormatMenu() {
	why := inst.whyNoFormat()
	for _, act := range formatActions {
		if cmdwidget.Item(inst.ids.PrepareStr(act.key), act.name).Shortcut(act.shortcut).Tip(act.tip).Why(why).SendResp() {
			inst.format(act)
		}
	}
	c.Separator().Send()
	if why == "" && inst.viewMode == viewBlocks && !inst.blocks.CanSetHeading() {
		why = "A table's cell is no heading."
	}
	for _, h := range headingItems {
		if cmdwidget.Item(inst.ids.PrepareStr(h.key), h.label).Shortcut(h.shortcut).Tip("Make the line the caret is in one.").Why(why).SendResp() {
			inst.setHeading(h.level)
		}
	}
}

func (inst *App) renderInsertMenu() {
	why := ""
	if inst.viewMode == viewRead {
		why = whyReading
	}
	for i, t := range mdline.BlockTypes {
		if i == 3 || i == 6 || i == 9 {
			c.Separator().Send()
		}
		if cmdwidget.Item(inst.ids.PrepareStr(t.Name), t.Name).Tip("Put one below the block the caret is in.").Why(why).SendResp() {
			inst.insertBlock(t)
		}
	}
}

func (inst *App) renderViewMenu() {
	for _, m := range viewModes {
		selector.RadioValue(inst.ids.PrepareStr(m.key), &inst.viewMode, m.mode).Text(m.label).Tooltip(m.tip).Send()
	}
	c.Separator().Send()
	for _, v := range sideViews {
		if open := inst.sideOpen(v.tab); cmdwidget.Check(inst.ids.PrepareStr(v.key), v.title, *open).Tip(v.tip).SendResp() {
			*open = !*open
		}
	}
}

// --- what the items do ---

// inBlocks runs a command of the block editor's between two of its renders,
// which report only what happens within them.
func (inst *App) inBlocks(do func()) {
	inst.ensureBlocks()
	if inst.blocks.Source() != inst.src {
		inst.blocks.SetSource(inst.src)
	}
	do()
	if next := inst.blocks.Source(); next != inst.src {
		inst.src, inst.rebindSrc = next, true
	}
}

// whyNoFormat says why there is no text to format, "" when there is.
func (inst *App) whyNoFormat() string {
	switch {
	case inst.viewMode == viewRead:
		return whyReading
	case inst.viewMode == viewBlocks && (inst.blocks == nil || !inst.blocks.CanFormat()):
		return whyNoText
	}
	return ""
}

// format wraps the selection of the text being edited.
func (inst *App) format(act formatAction) {
	if inst.viewMode == viewBlocks {
		inst.inBlocks(func() { inst.blocks.Format(act.key) })
		return
	}
	lo, hi := c.UnpackCursorRange(inst.cursor)
	snippet := formatSnippet(inst.src, act, lo, hi)
	inst.srcEdit = sourceEdit{src: inst.src, lo: lo, hi: hi, text: snippet, caret: lo + utf8.RuneCountInString(snippet)}
}

func (inst *App) setHeading(level int) {
	if inst.viewMode == viewBlocks {
		inst.inBlocks(func() { inst.blocks.SetHeading(level) })
		return
	}
	lo, _ := c.UnpackCursorRange(inst.cursor)
	if act := mdline.SetHeading(inst.src, mdline.CharToByte(inst.src, lo), level); act.Rebind && inst.rebindBuffer(act.Next) {
		inst.requestCaret(act.Caret, act.Caret, true)
	}
}

// insertBlock puts a block below the one the caret is in and the caret in it.
func (inst *App) insertBlock(t mdline.BlockType) {
	if inst.viewMode == viewBlocks {
		inst.inBlocks(func() { inst.blocks.InsertBlock(t) })
		return
	}
	lo, _ := c.UnpackCursorRange(inst.cursor)
	inst.srcEdit = blockEdit(inst.src, blockStop(inst.doc, mdline.CharToByte(inst.src, lo)), t)
}

// blockStop is where the block that at is in ends; at itself between blocks.
func blockStop(doc *markdown.Doc, at int) int {
	if doc == nil {
		return at
	}
	if start, stop, ok := doc.FrontmatterSpan(); ok && at >= start && at <= stop {
		return stop
	}
	for _, b := range doc.Blocks() {
		if !b.Synthetic && at >= b.Start && at <= b.Stop {
			return b.Stop
		}
	}
	return at
}

func blockEdit(src string, at int, t mdline.BlockType) sourceEdit {
	lo, hi, ins, head := mdline.InsertBlock(src, at, t.Text)
	from := mdline.ByteToChar(src, lo)
	return sourceEdit{src: src, lo: from, hi: mdline.ByteToChar(src, hi), text: ins, caret: from + utf8.RuneCountInString(ins[:head+t.Caret])}
}

// sourceEdit is an edit a menu or a button asks the source pane to make: text
// in place of the characters lo to hi, the caret at caret after it. The pane
// makes it in the field's own edit path, which splices at the field's caret;
// so one frame places the caret and the next one splices.
type sourceEdit struct {
	src           string
	lo, hi, caret int
	text          string
	placed        bool
}

// applyTo puts the edit's next step on the field; a source that moved in
// between drops it.
func (e *sourceEdit) applyTo(te c.TextEditFluid, src string) c.TextEditFluid {
	switch {
	case e.text == "":
	case e.src != src:
		*e = sourceEdit{}
	case !e.placed:
		te = te.SetCursor(c.PackCursorRange(e.lo, e.hi), true)
		e.placed = true
		c.RequestRepaint()
	default:
		te = te.InsertAtCursor(e.text).SetCursor(c.PackCursorRange(e.caret, e.caret), true)
		*e = sourceEdit{}
	}
	return te
}

// --- the row under the menu bar ---

// The window widths from which the row has room for the formatting buttons and
// for a find field of full width, with a query's count beside it. Without the
// buttons the formatting is in the Edit menu and on the keys.
const (
	barFormatWindowPx = float32(1120)
	barFindWindowPx   = float32(860)
	barRowHeight      = float32(36)
)

func (inst *App) barFits(windowPx float32) bool { return inst.winW <= 0 || inst.winW >= windowPx }

// renderBar draws the toolbar, and under it the rows that come and go: the
// question an Open over unsaved changes raises, and the replace row.
// Horizontal and not HorizontalCentered, which takes all the height there is:
// with a second row under it the bar would grow until it filled the window.
func (inst *App) renderBar() {
	d := styletokens.ActiveDensity()
	group := func() {
		c.AddSpace(styletokens.GapInline(d))
		c.Separator().Vertical().Send()
		c.AddSpace(styletokens.GapInline(d))
	}
	for range c.Horizontal().KeepIter() {
		// The view switch is the tallest thing in the row and Save comes before
		// it: the height is stated up front, or Save is centred in a lower row.
		c.UiSetMinHeight(barRowHeight)
		if c.Button(inst.ids.PrepareStr("save"), atomsSave).Kind(c.ButtonKindPrimary).HoverText(tipSave).
			SendResp().HasPrimaryClicked() && !inst.fileUnsettled() {
			inst.saveFile(false)
		}
		group()
		modes := selector.Segmented(inst.ids, "mode", &inst.viewMode)
		for _, m := range viewModes {
			modes = modes.OptionIcon(m.mode, m.icon, m.label, m.tip)
		}
		modes.Send()
		group()
		if inst.barFits(barFormatWindowPx) {
			inst.renderFormatBar()
			group()
		}
		inst.renderFindRow()
	}
	if inst.discardArmed(discardOpen) {
		for range c.Horizontal().KeepIter() {
			c.Label("This document has unsaved changes.").Send()
			if c.Button(inst.ids.PrepareStr("discard-open"), atomsDiscardOpen).Kind(c.ButtonKindDanger).SendResp().HasPrimaryClicked() {
				inst.openFile()
			}
			if c.Button(inst.ids.PrepareStr("discard-keep"), atomsDiscardKeep).SendResp().HasPrimaryClicked() {
				inst.confirmDiscard = false
				inst.setStatus("")
			}
		}
	}
	// Only while the editor renders: rewriting text the reader cannot see is
	// a trap, so the row goes and its setting stays.
	if inst.find.showReplace && inst.editorVisible() {
		for range c.Horizontal().KeepIter() {
			inst.renderReplaceRow()
		}
	}
}

var (
	atomsDiscardOpen = c.Atoms().Text("Discard them and open…").Keep()
	atomsDiscardKeep = c.Atoms().Text("Keep them").Keep()
)

// --- the status row ---

const statusStatsWindowPx = float32(560)

// renderStatus draws the window's one status row: which document this is,
// its phase, the readout, and what the last gesture came to or what is wrong.
func (inst *App) renderStatus() {
	for range c.Horizontal().KeepIter() {
		// Which file, never where: the broker names the basename in its
		// dialog replies and keeps the path (ADR-0026 §SD7).
		if label, tip, show := inst.fileBadge(); show {
			badge.New(inst.ids.PrepareStr("file"), label).
				Tone(badge.ToneNeutral).Variant(badge.VariantSoft).Size(badge.SizeSm).
				Tooltip(tip).Send()
		}
		inst.renderPhase()
		// In a very narrow window the count gives its room to the note.
		if inst.barFits(statusStatsWindowPx) {
			for range c.HoverText(tipStats).KeepIter() {
				c.Label(inst.statsLine()).Send()
			}
		}
		inst.renderStatusNote()
	}
}
