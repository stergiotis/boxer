package play

import (
	"context"
	"time"

	"github.com/stergiotis/boxer/apps/sqlappletcreator/appletcreatecfg"
	tallylaunch "github.com/stergiotis/boxer/apps/tally/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/externaledit"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/docdoors"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/editexternally"
)

// play_menus.go is the window's menus (ADR-0434 (proposed) §SD7, ADR-0416):
// Query holds what is done with the statement and its result, View what the
// window shows. An item is listed in every state and is
// greyed with the reason in its hover where it does not apply. An embedded
// play with the minimal bar has none of them.

var (
	atomsMenuQuery = c.Atoms().Text("Query").Keep()
	atomsMenuView  = c.Atoms().Text("View").Keep()
)

const (
	labelOpenTally  = "Open in tally"
	tipOpenTally    = "Browse this query's rows as files: tally opens on the paths it returns, with preview, recorded attributes and history for the one you select."
	tipRun          = "Send the query to the server."
	tipRunSubquery  = "Runs just the query the caret is in, with the WITH items and SET prelude it needs carried along. With the caret at statement level there is nothing narrower, and this runs the whole query."
	tipSaveApplet   = "Keep this query as an applet: a window of its own that others open by name."
	tipCopyNotebook = "Copy the query as a notebook's text: each WITH query a record, and one table over the result."
	tipHidePrelude  = "Leave the SET lines that hold the parameters' values out of the editor. They are still sent."
	tipSubquery     = "Marks the query the caret is in: its extent, the WITH items and SET prelude it closes over, and any reference to an outer table alias that would not resolve if it ran alone. The gutter's | says when running it alone would differ from Run. Adds a Run subquery button; changes nothing about what Run or Ctrl+Enter do."
	tipConditions   = "Adds a column per condition of the query's WHERE, saying which of them each row meets. The rows stay the same; the statement that is sent changes, which Preview shows."
	whyRunning      = "A run is under way."
)

func (inst *PlayApp) renderMenus() {
	// Pushed every frame rather than on an observed change: SendRespVal does
	// not write the field synchronously, so comparing it against a value
	// read moments earlier never sees the flip. The store is an atomic.
	if inst.client != nil && inst.client.conditionsPass.Apply != nil {
		inst.client.SetExposeConditions(inst.exposeConditions)
	}
	for range c.MenuButton(atomsMenuQuery).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-query")) {
			inst.renderQueryMenu()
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
func (inst *PlayApp) menuItem(key string, label string, tip string, shortcut string, why string) (chosen bool) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		b := c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).HoverText(tip)
		if shortcut != "" {
			b = b.ShortcutText(shortcut)
		}
		chosen = b.SendResp().HasPrimaryClicked() && why == ""
	}
	return
}

// menuCheck draws a setting bound to val as a checked item.
func (inst *PlayApp) menuCheck(key string, label string, tip string, val *bool, why string) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		for range c.HoverText(tip).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr(key), *val, label).SendRespVal(val)
		}
	}
}

func (inst *PlayApp) renderQueryMenu() {
	running := ""
	if inst.graph.MainLoading() {
		running = whyRunning
	}
	if inst.menuItem("run", "Run", tipRun, "Ctrl+Enter", running) {
		inst.personRun(false)
	}
	if inst.menuItem("runSubquery", "Run subquery", tipRunSubquery, "Ctrl+Shift+Enter", running) {
		inst.personRun(true)
	}
	if inst.client != nil && inst.client.conditionsPass.Apply != nil {
		inst.menuCheck("conditions", "Show conditions as columns", tipConditions, &inst.exposeConditions, "")
	}
	c.Separator().Send()
	noHost := ""
	if inst.bus == nil {
		noHost = "This needs a host."
	}
	if !inst.bufferHosted {
		if inst.menuItem("open", docdoors.LabelOpen, tipOpenBuffer, "", "") {
			inst.showDoors(true)
			inst.publish.shown = false
		}
	}
	if _, ok := externaledit.Editor(); ok && inst.editorTabPresent() && inst.bus != nil &&
		!inst.externalEdit.Active() && !inst.externalEdit.Conflict() {
		inst.renderEditExternally()
	}
	c.Separator().Send()
	if !inst.bufferHosted {
		inst.saveAppletMu.Lock()
		busy := inst.saveAppletBusy
		inst.saveAppletMu.Unlock()
		why := noHost
		if busy {
			why = "The applet creator is opening."
		}
		if inst.menuItem("saveApplet", "Save as applet…", tipSaveApplet, "", why) {
			inst.saveAsApplet()
		}
		if inst.menuItem("copyNotebook", "Copy as notebook", tipCopyNotebook, "", noHost) {
			inst.personCopyNotebook()
		}
	}
	why := ""
	if inst.publish.last == nil {
		why = whyNoPublish
	}
	if inst.menuItem("publish", "Publish the result…", tipPublish, "", why) {
		inst.publish.shown = true
		inst.doors.shown = false
	}
	why = noHost
	switch {
	case inst.tallyBusy():
		why = "Tally is opening."
	case why == "" && !inst.offerOpenInTally(inst.sql):
		why = "Tally browses files, and this query reads no stored file tree."
	}
	if inst.menuItem("openTally", labelOpenTally, tipOpenTally, "", why) {
		inst.openInTally()
	}
}

// renderViewMenu lists what the window can show beside the views, which have
// a list of their own.
func (inst *PlayApp) renderViewMenu() {
	specs := inst.tabs.all()
	for i := range specs {
		spec := &specs[i]
		if inst.viewListed(spec) || !inst.closable(spec) {
			continue
		}
		open := inst.openViews[spec.ID]
		box := open
		if c.Checkbox(inst.ids.PrepareStr("tool-"+spec.ID), open, spec.Title).SendRespVal(&box).HasPrimaryClicked() {
			if open {
				inst.closeView(spec)
			} else {
				inst.personShowPane(spec.ID)
			}
		}
	}
	c.Separator().Send()
	if inst.editorTabPresent() {
		inst.menuCheck("subqueryMode", "Mark the subquery at the caret", tipSubquery, &inst.subqueryMode, "")
	}
	why := ""
	if len(inst.paramSlots) == 0 {
		why = "The query has no parameters."
	}
	inst.menuCheck("hidePrelude", "Hide the SET lines", tipHidePrelude, &inst.paramHidePrelude, why)
}

// renderEditExternally draws the gesture that hands the buffer to the host's
// editor app; each save replaces it, unless the buffer was edited here
// meanwhile. It is drawn in one place per frame.
func (inst *PlayApp) renderEditExternally() {
	current := inst.sql
	if inst.pendingSnippetReplace != "" {
		current = inst.pendingSnippetReplace
	}
	if r := editexternally.Render(editexternally.Input{
		Ids: inst.ids, ScopeKey: "editExternally", Editing: &inst.externalEdit, Bus: inst.bus, BusCtx: inst.ioCtx,
		Name: "query.sql", Text: current,
	}); r.Replace {
		inst.ReplaceSql(r.Text)
	}
}

func (inst *PlayApp) tallyBusy() (busy bool) {
	inst.openTallyMu.Lock()
	busy = inst.openTallyBusy
	inst.openTallyMu.Unlock()
	return
}

// openInTally opens tally on the buffer's rows, the mirror of tally's own
// "Open in play" (ADR-0222 §SD6). It is offered where the buffer names a
// lading macro, which is what makes its rows describe files.
func (inst *PlayApp) openInTally() {
	sql := inst.sql
	inst.client.Go(func(context.Context) {
		inst.requestOpenTally(tallylaunch.TallyLaunch{
			At:       time.Now().UTC(),
			Sql:      sql,
			SqlLabel: "from play",
			Tab:      tallylaunch.TabResults,
			Target:   "A",
		})
	})
}

// saveAsApplet opens the authoring window (apps/sqlappletcreator) on the
// buffer. It carries the endpoint, so that a buffer written against the
// in-process introspection endpoint composes with the right frontmatter;
// classified off the frame goroutine, see runsOnIntrospection.
func (inst *PlayApp) saveAsApplet() {
	sql := inst.sql
	inst.client.Go(func(context.Context) {
		endpoint := ""
		if inst.runsOnIntrospection(sql) {
			endpoint = appletcreatecfg.EndpointIntrospection
		}
		inst.requestSaveApplet(appletcreatecfg.AppletCreate{
			At:       time.Now().UTC(),
			Sql:      sql,
			Endpoint: endpoint,
		})
	})
}
