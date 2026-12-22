package notebook

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/externaledit"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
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

// menuItem draws one command of a menu, greyed with why in its hover when
// why is not ""; it says whether the command was chosen.
func (inst *App) menuItem(key string, label string, tip string, why string) (chosen bool) {
	return menuItem(inst.ids, key, label, tip, why)
}

func menuItem(ids *c.WidgetIdStack, key string, label string, tip string, why string) (chosen bool) {
	return menuItemKeyed(ids, key, label, tip, "", why)
}

func menuItemKeyed(ids *c.WidgetIdStack, key string, label string, tip string, shortcut string, why string) (chosen bool) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		b := c.Button(ids.PrepareStr(key), c.Atoms().Text(label).Keep())
		if shortcut != "" {
			b = b.ShortcutText(shortcut)
		}
		if tip != "" {
			b = b.HoverText(tip)
		}
		chosen = b.SendResp().HasPrimaryClicked() && why == ""
	}
	return
}

const whyNoNotebook = "No notebook is open."

const (
	labelNew = "New notebook"
	tipNew   = "Begin a notebook with a query to write. An edited one that is open is kept, under Open edited."
)

func (inst *App) renderNotebookMenu(ctx app.FrameContextI) {
	if inst.menuItem("new", labelNew, tipNew, "") {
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
	if inst.menuItem("ask", labelAskChat, tip, why) {
		inst.askChat()
	}
	c.Separator().Send()
	why = inst.whyNoStore()
	switch {
	case inst.nb == nil:
	case inst.collect.armed:
		why = "Above the notebook the window asks how confidential the results are."
	}
	if inst.menuItem("collect", labelCollect, tipCollect, why) {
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
	if inst.menuItem("export", label, tipExport, why) {
		inst.exportFile()
	}
	why = ""
	if inst.nb == nil {
		why = whyNoNotebook
	}
	if inst.menuItem("export-html", labelExportHTML, tipExportHTML, why) {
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
		if menuItemKeyed(inst.ids, key, label, tip, shortcut, why) {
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
		_ = inst.menuItem("addNone", "Add a cell", "", none)
	} else {
		for range c.MenuButton(c.Atoms().Text("Add a cell").Keep()).KeepIter() {
			for range c.IdScope(inst.ids.PrepareStr("add")) {
				st.addItems(st.after(key))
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
			changed, err := inst.setText(thePerson, []byte(r.Text), "saved in the editor")
			switch {
			case err != nil:
				inst.setNote("The editor's save was not taken: " + errorBrief(err) + ".")
			case changed:
				inst.setNote("The editor's save is the notebook's text now.")
			}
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
	if inst.menuItem("editInMdedit", labelEditInMdedit, tipEditInMdedit, why) {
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
		if inst.menuCheck("view-"+v.String(), v.label(), v.tip(), on, why) {
			inst.toggleView(v, !on)
		}
	}
	c.Separator().Send()
	if inst.nb == nil && why == "" {
		why = "The text is not a notebook."
	}
	if inst.menuCheck("showQueries", labelShowQueries, tipShowQueries, inst.cells.queriesUnfolded, why) {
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
	if inst.menuItem("showStored", labelStoredShown, tipStoredShown, why) {
		gesture(inst.frame, opShowStored, appops.None{}, func() { _ = inst.cells.showStoredResults() })
	}
}

// menuCheck draws a setting as a checked item; it says whether it was
// clicked.
func (inst *App) menuCheck(key string, label string, tip string, on bool, why string) (clicked bool) {
	if why != "" {
		tip = why
	}
	box := on
	for range c.EnabledUi(why == "").KeepIter() {
		for range c.HoverText(tip).KeepIter() {
			clicked = c.Checkbox(inst.ids.PrepareStr(key), on, label).SendRespVal(&box).HasPrimaryClicked() && why == ""
		}
	}
	return
}
