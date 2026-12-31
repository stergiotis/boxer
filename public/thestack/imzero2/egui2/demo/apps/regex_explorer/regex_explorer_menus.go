package regex_explorer

import (
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// The menus list every command of their subject, those with a control in the
// window included. SQL belongs to the advanced mode and comes and goes with
// it.
var (
	atomsMenuExamples = c.Atoms().Text("Examples").Keep()
	atomsMenuInsert   = c.Atoms().Text("Insert").Keep()
	atomsMenuSQL      = c.Atoms().Text("SQL").Keep()
	atomsMenuView     = c.Atoms().Text("View").Keep()
)

func (inst *App) renderMenuButtons() {
	menu := func(key string, body func()) {
		for range c.IdScope(inst.ids.PrepareStr(key)) {
			body()
		}
	}
	for range c.MenuButton(atomsMenuExamples).KeepIter() {
		menu("menu-examples", inst.renderExamplesMenu)
	}
	for range c.MenuButton(atomsMenuInsert).KeepIter() {
		menu("menu-insert", inst.renderInsertMenu)
	}
	if inst.mode == modeAdvanced {
		for range c.MenuButton(atomsMenuSQL).KeepIter() {
			menu("menu-sql", inst.renderSQLMenu)
		}
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		menu("menu-view", inst.renderViewMenu)
	}
}

// button draws one command, greyed with the reason in its hover when why is
// not "", and says whether it was pressed.
func (inst *App) button(key, label, tip, why string, kind c.ButtonKindE) (pressed bool) {
	if why != "" {
		tip = why
	}
	draw := func() {
		b := c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Kind(kind).Extend()
		if tip != "" {
			b = b.HoverText(tip)
		}
		pressed = b.SendResp().HasPrimaryClicked() && why == ""
	}
	if why == "" {
		draw()
		return
	}
	for range c.EnabledUi(false).KeepIter() {
		draw()
	}
	return
}

func (inst *App) renderExamplesMenu() {
	for i := range showcaseCases {
		inst.exampleButton(i, c.ButtonKindSecondary)
	}
}

// exampleButton loads example i in place of the pattern and the text.
func (inst *App) exampleButton(i int, kind c.ButtonKindE) {
	sc := showcaseCases[i]
	for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
		if inst.button("example", sc.Title, "Replaces the pattern and the text. Pattern: "+sc.Pattern, "", kind) {
			gesture(inst, opApplyShowcase, ApplyShowcaseArgs{Name: sc.Title}, func() { inst.applyShowcase(sc.Pattern, sc.Haystack) })
		}
	}
}

func (inst *App) renderInsertMenu() {
	for si, sec := range cheatSections {
		if sec.Reference {
			continue
		}
		for range c.IdScope(inst.ids.PrepareSeq(uint64(si))) {
			for range c.MenuButton(c.Atoms().Text(sec.Title).Keep()).KeepIter() {
				for i, row := range sec.Rows {
					for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
						if c.Button(inst.ids.PrepareStr("tok"), c.Atoms().BeginRichText(row.Token).Monospace().End().Keep()).
							RightText(row.Desc).SendResp().HasPrimaryClicked() {
							inst.insertToken(row.Token)
						}
					}
				}
			}
		}
	}
}

func (inst *App) renderSQLMenu() {
	if inst.button("copy", "Copy SQL of "+inst.selectedFn.name(), tipCopySQL, inst.whyNoCopy(), c.ButtonKindSecondary) {
		inst.copyToClipboard(inst.selectedFn.expr(inst.analysis().pattern, inst.replacement))
	}
	if inst.button("play", labelOpenInPlay, tipOpenInPlay, inst.whyNoHandoff(), c.ButtonKindSecondary) {
		inst.startEvalHandoff()
	}
}

// renderViewMenu lists every view in both modes: choosing one of the
// advanced mode's turns the mode on, and its hover says so.
func (inst *App) renderViewMenu() {
	for m, label := range [...]string{modeRegex: "Regex mode", modeAdvanced: "Advanced mode"} {
		on := inst.mode == modeE(m)
		if c.Checkbox(inst.ids.PrepareStr("mode-"+modeNames[m]), on, label).SendRespVal(&on).HasPrimaryClicked() {
			gesture(inst, opSetMode, SetModeArgs{Mode: modeNames[m]}, func() { inst.setMode(modeE(m)) })
		}
	}
	c.Separator().Horizontal().Send()
	for _, t := range dockTabs {
		tip := ""
		if !inst.offers(t) {
			tip = "Turns on the Advanced mode"
		}
		if inst.button("show-"+tabNames[t], "Show "+t.title(), tip, "", c.ButtonKindSecondary) {
			gesture(inst, opShowTab, ShowTabArgs{Tab: tabNames[t]}, func() { inst.showTab(t) })
		}
	}
}
