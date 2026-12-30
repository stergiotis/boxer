package notebook

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/externaledit"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/editexternally"
)

var (
	atomsMenuNotebook = c.Atoms().Text("Notebook").Keep()
	atomsMenuEdit     = c.Atoms().Text("Edit").Keep()
	atomsMenuView     = c.Atoms().Text("View").Keep()
)

// RenderMenus are the window's menus, in the menu bar the host draws. Every
// item is listed in every state; one that does not apply is greyed with the
// reason in its hover (keelson-ux C4).
func (inst *App) RenderMenus(ctx app.FrameContextI) {
	inst.frame = ctx
	defer func() { inst.frame = nil }()
	for range c.MenuButton(atomsMenuNotebook).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-notebook")) {
			inst.renderNotebookMenu(ctx)
		}
	}
	for range c.MenuButton(atomsMenuEdit).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-edit")) {
			inst.renderEditMenu()
		}
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-view")) {
			inst.renderViewMenu()
		}
	}
}

const whyNoNotebook = "No notebook is open."

const (
	labelNew = "New notebook"
	tipNew   = "Begin a notebook with a query to write. An edited one that is open is kept, under Open edited."
)

func (inst *App) renderNotebookMenu(ctx app.FrameContextI) {
	if cmdwidget.Item(inst.ids.PrepareStr("new"), labelNew).Tip(tipNew).SendResp() {
		inst.beginNotebook()
	}
	inst.renderOpenMenu(ctx)
	c.Separator().Send()
	tip, why := tipAskFirst, ""
	if inst.nb != nil {
		tip = tipAskAbout
	}
	if inst.bus == nil {
		why = "A chat needs a host."
	}
	if cmdwidget.Item(inst.ids.PrepareStr("ask"), labelAskChat).Tip(tip).Why(why).SendResp() {
		inst.askChat()
	}
	c.Separator().Send()
	why = inst.whyNoStore()
	switch {
	case inst.nb == nil:
	case inst.collect.armed:
		why = "Above the notebook the window asks how confidential the results are."
	}
	if cmdwidget.Item(inst.ids.PrepareStr("collect"), labelCollect).Tip(tipCollect).Why(why).SendResp() {
		inst.collect.armed = true
	}
	// The other way to keep a notebook: one file, with what it names.
	why = ""
	label := labelExport
	switch {
	case inst.nb == nil:
		why = whyNoNotebook
	case inst.bus == nil:
		why = "Export needs a host."
	case inst.doorBusy() == doorExporting:
		label, why = labelExporting, whyDoorExports
	case inst.doorBusy() != "":
		why = whyDoorOpens
	}
	if cmdwidget.Item(inst.ids.PrepareStr("export"), label).Tip(tipExport).Why(why).SendResp() {
		inst.exportFile()
	}
	why = ""
	if inst.nb == nil {
		why = whyNoNotebook
	}
	if cmdwidget.Item(inst.ids.PrepareStr("export-html"), labelExportHTML).Tip(tipExportHTML).Why(why).SendResp() {
		inst.showPage()
	}
}

// beginNotebook begins a notebook with a query to write, as the person.
func (inst *App) beginNotebook() {
	gesture(inst.frame, opNewNotebook, appops.None{}, func() {
		inst.newNotebook()
		inst.cells.add(0, mdnotebook.CellKindRecord, "")
	})
}

const (
	labelUndo     = "Undo"
	labelRedo     = "Redo"
	labelMoveUp   = "Move up"
	labelMoveDown = "Move down"
	labelRemove   = "Remove cell"
	tipUndo       = "Take back your last change. A change of an agent's has Revert beside its cell."
	tipRedo       = "Make the change you took back again."
	whySelect     = "Select a cell first: click it."
	whyTyping     = "The cell being edited has an undo of its own: ctrl+Z in it."
)

func (inst *App) renderEditMenu() {
	st := inst.cells
	none, noCell, typing := "", "", ""
	if inst.nb == nil {
		none = whyNoNotebook
		noCell, typing = none, none
	} else {
		if st.indexOf(st.selected) < 0 {
			noCell = whySelect
		}
		if st.openKey() != 0 {
			typing = whyTyping
		}
	}
	item := func(key string, label string, tip string, shortcut string, why string, do func()) {
		if cmdwidget.Item(inst.ids.PrepareStr(key), label).Shortcut(shortcut).Tip(tip).Why(why).SendResp() {
			inst.views.show(viewNotebook)
			do()
		}
	}
	nothing := func(n int, why string) string {
		if typing != "" {
			return typing
		}
		if n == 0 {
			return why
		}
		return ""
	}
	key := st.selected
	item("undo", labelUndo, tipUndo, "Ctrl+Z", nothing(len(st.undone), "You have changed nothing."), func() { st.step(false) })
	item("redo", labelRedo, tipRedo, "Ctrl+Shift+Z", nothing(len(st.redone), "Nothing was undone."), func() { st.step(true) })
	c.Separator().Send()
	if none != "" {
		_ = cmdwidget.Item(inst.ids.PrepareStr("addNone"), "Add a cell").Why(none).SendResp()
	} else {
		for range c.MenuButton(c.Atoms().Text("Add a cell").Keep()).KeepIter() {
			for range c.IdScope(inst.ids.PrepareStr("add")) {
				if st.addItems(st.after(key)) {
					inst.views.show(viewNotebook)
				}
			}
		}
	}
	item("up", labelMoveUp, "Put the selected cell before the one above it.", "Ctrl+Shift+↑", noCell, func() { st.move(key, -1) })
	item("down", labelMoveDown, "Put the selected cell after the one below it.", "Ctrl+Shift+↓", noCell, func() { st.move(key, 1) })
	item("remove", labelRemove, "Take the selected cell out of the notebook. Undo puts it back.", "Delete", noCell, func() { st.remove(key) })
	c.Separator().Send()
	inst.renderEditMenuItem()
}

// renderEditMenuItem is the way to edit the text elsewhere: in the host's
// editor app where it registers one (ADR-0365), else in mdedit.
func (inst *App) renderEditMenuItem() {
	if _, ok := externaledit.Editor(); ok && inst.doc != nil && inst.bus != nil {
		if r := editexternally.Render(editexternally.Input{
			Ids: inst.ids, ScopeKey: "editExternally", Editing: &inst.externalEdit, Bus: inst.bus, BusCtx: inst.scope.TailContext(),
			Name: inst.doc.name, Text: string(inst.doc.text), Disabled: inst.collect.job.Running(),
		}); r.Replace {
			inst.applyExternalSave(r.Text)
		}
		return
	}
	why := ""
	switch {
	case inst.doc == nil:
		why = whyNoNotebook
	case inst.bus == nil:
		why = "Another editor needs a host."
	}
	if cmdwidget.Item(inst.ids.PrepareStr("editInMdedit"), labelEditInMdedit).Tip(tipEditInMdedit).Why(why).SendResp() {
		inst.editInMdedit()
	}
}

const (
	labelShowQueries = "Show every query"
	tipShowQueries   = "Show each query's text above its result. A query cell shows its own when it is opened."
	labelStoredShown = "Show stored results"
	tipStoredShown   = "Let the results of your runs go and show what the notebook stores."
)

func (inst *App) renderViewMenu() {
	why := ""
	if inst.doc == nil {
		why = whyNoNotebook
	}
	for _, v := range menuViews {
		if v == viewSource {
			c.Separator().Send()
		}
		on := inst.views.shown[v]
		if cmdwidget.Check(inst.ids.PrepareStr("view-"+v.String()), v.label(), on).Tip(v.tip()).Why(why).SendResp() {
			inst.toggleView(v, !on)
		}
	}
	c.Separator().Send()
	if inst.nb == nil && why == "" {
		why = "The text is not a notebook."
	}
	if cmdwidget.Check(inst.ids.PrepareStr("showQueries"), labelShowQueries, inst.cells.queriesUnfolded).Tip(tipShowQueries).Why(why).SendResp() {
		inst.cells.queriesUnfolded = !inst.cells.queriesUnfolded
	}
	if why == "" {
		switch {
		case inst.cells.runBusy():
			why = "A run is under way."
		case !inst.cells.hasRunResults():
			why = "What is on screen is what the notebook stores."
		}
	}
	if cmdwidget.Item(inst.ids.PrepareStr("showStored"), labelStoredShown).Tip(tipStoredShown).Why(why).SendResp() {
		gesture(inst.frame, opShowStored, appops.None{}, func() { _ = inst.cells.showStoredResults() })
	}
}
