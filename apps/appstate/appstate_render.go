package appstate

import (
	"fmt"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The window is a dock of two panes: the apps that keep something at the
// left, and the selected one at the right, what it keeps in a sentence and
// entry by entry.

const (
	paneApps uint64 = iota + 1
	paneApp
)

// appsShare is the part of the window the apps take when it opens.
const appsShare = 0.36

const (
	labelClear  = "Clear entry…"
	labelForget = "Forget everything…"

	tipClear   = "Clear the selected entry, after asking"
	tipForget  = "Clear every entry of the selected app, after asking"
	tipRefresh = "Read what the apps keep now"
	tipStatus  = "The window reads what the apps keep every few seconds, and at once from State, Refresh."

	whyNoEntry  = "Select an entry in the table to clear it alone."
	whyNoApp    = "Select an app."
	whyNothing  = "The app keeps nothing."
	whyInflight = "The last request is not answered."
)

func (inst *App) render() {
	snap := inst.snapshot()
	inst.settle(&snap)
	l := inst.listingOf(&snap)
	for range c.PanelBottomInside(inst.ids.PrepareStr("status")).Resizable(false).KeepIter() {
		inst.renderStatus(snap, len(l.apps))
	}
	for range c.PanelCentralInside().KeepIter() {
		for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
			root := dock.InitRoot(paneApp)
			dock.Split(root, c.DockLeft, appsShare, paneApps)
			dock.HideTabBarWhenAlone(paneApps)
			dock.HideTabBarWhenAlone(paneApp)
			for range dock.TabNoScroll(paneApps, "Apps") {
				inst.renderApps(snap, l)
			}
			for range dock.TabNoScroll(paneApp, "Selected app") {
				inst.renderApp(snap, l)
			}
		}
	}
}

// settle brings the window's own state in line with the read it draws: the
// first read that lists an app selects one, so that the window does not open
// on an empty pane, and an entry or a question is dropped when what it is
// about is no longer the selected app's or no longer there.
func (inst *App) settle(snap *snapshot) {
	if !inst.opened && snap.rows.Len() > 0 {
		inst.opened = true
		if inst.selected == "" {
			inst.selected = summarize(&snap.rows)[0].appId
		}
	}
	l := inst.listingOf(snap)
	if inst.picked != "" && l.entry(inst.picked) < 0 {
		inst.picked = ""
	}
	if a := inst.armed; a != nil {
		_, found := l.app(a.appId)
		if a.appId != inst.selected || !found || (a.entry != nil && a.entry.EntityId != inst.picked) {
			inst.armed = nil
		}
	}
}

// pick selects an entry of the selected app; a click on the selected one lets
// it go.
func (inst *App) pick(entityId string) {
	if inst.picked == entityId {
		entityId = ""
	}
	inst.picked = entityId
	inst.armed = nil
}

// renderStatus says how much is stored and how old that is, then what is
// wrong or what the last request did.
func (inst *App) renderStatus(snap snapshot, apps int) {
	for range c.Horizontal().KeepIter() {
		for range c.HoverText(tipStatus).KeepIter() {
			c.Label(statusText(snap, apps, inst.now())).Selectable(false).Send()
		}
		in := problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: inst.problems.Snapshot(), State: &inst.problemsChip}
		if snap.inflight == 0 {
			in.Note, in.NoteAt = snap.lastNote, snap.lastNoteAt
		}
		if snap.inflight > 0 || in.Note != "" || !in.Problems.Empty() {
			c.Separator().Vertical().Send()
		}
		if snap.inflight > 0 {
			badge.New(inst.ids.PrepareStr("busy"), "Clearing…").Tone(badge.ToneInfo).Variant(badge.VariantSoft).Send()
		}
		if r := problemview.RenderChip(in); r.Dismiss != 0 {
			inst.problems.Dismiss(r.Dismiss)
		}
	}
}

func (inst *App) renderApps(snap snapshot, l *listing) {
	if len(l.apps) > 0 {
		inst.renderAppsTable(l)
		return
	}
	switch {
	case !snap.refreshed.IsZero():
		c.Label("No app keeps anything. What an app stores to find again after a restart is listed here.").Wrap().Send()
		c.AddSpace(styletokens.PaddingInner(inst.density))
		c.Label("A program that runs without a ClickHouse server keeps such things in memory until it ends, and they are not listed.").Wrap().Send()
	case !inst.problems.Snapshot().Empty():
		c.Label("What the apps keep could not be read; the line at the foot of the window says why.").Wrap().Send()
	default:
		c.Label("Reading what the apps keep…").Send()
	}
}

func (inst *App) renderApp(snap snapshot, l *listing) {
	if inst.selected == "" {
		if len(l.apps) > 0 {
			c.Label("Select an app at the left to see what it keeps.").Wrap().Send()
		}
		return
	}
	s, found := l.app(inst.selected)
	for range c.HoverText(inst.selected).KeepIter() {
		c.LabelAtoms(c.Atoms().BeginRichText(appName(inst.selected)).Heading().End().Keep()).Send()
	}
	c.LabelAtoms(c.Atoms().BeginRichText(inst.selected).Monospace().Small().Weak().End().Keep()).Send()
	if !found {
		c.Label("It keeps nothing now, and starts from its defaults the next time it opens.").Wrap().Send()
		return
	}
	keeps := "Keeps " + kindsText(s.kinds) + "."
	if !s.written.IsZero() {
		keeps += " The newest was stored " + humanfmt.Away(s.written, inst.now()) + "."
	}
	c.Label(keeps).Wrap().Send()
	c.AddSpace(styletokens.PaddingInner(inst.density))
	if inst.armed != nil {
		inst.renderQuestion(s)
	} else {
		inst.renderCommands(snap, l, s)
	}
	c.AddSpace(styletokens.PaddingInner(inst.density))
	inst.renderEntriesTable(l)
}

func (inst *App) renderCommands(snap snapshot, l *listing, s appSummary) {
	for range c.Horizontal().KeepIter() {
		whyClear := inst.whyNoClear(l, snap.inflight)
		if inst.button("clear", labelClear, tipClear, whyClear) {
			inst.armClear(l.entries[l.entry(inst.picked)])
		}
		if inst.button("forget", labelForget, tipForget, inst.whyNoForget(l, snap.inflight)) {
			inst.armForget(s)
		}
		if whyClear != "" {
			c.LabelAtoms(c.Atoms().BeginRichText(whyClear).Weak().End().Keep()).Selectable(false).Send()
		}
	}
}

// button draws a clearing command, greyed with its reason in the hover where
// why says it does not apply.
func (inst *App) button(key, label, tip, why string) (clicked bool) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		clicked = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Kind(c.ButtonKindDangerGhost).ReserveFrame().
			HoverText(tip).SendResp().HasPrimaryClicked() && why == ""
	}
	return
}

func (inst *App) whyNoClear(l *listing, inflight int) string {
	switch {
	case inflight > 0:
		return whyInflight
	case l.entry(inst.picked) < 0:
		return whyNoEntry
	}
	return ""
}

func (inst *App) whyNoForget(l *listing, inflight int) string {
	_, found := l.app(inst.selected)
	switch {
	case inst.selected == "":
		return whyNoApp
	case !found:
		return whyNothing
	case inflight > 0:
		return whyInflight
	}
	return ""
}

const (
	answerClear  = "clear"
	answerCancel = "cancel"
)

// renderQuestion asks before anything is cleared (ADR-0185 M3): it names what
// was armed and says what follows, and only its own button clears.
func (inst *App) renderQuestion(s appSummary) {
	switch decision.Render(inst.question(s)).Chosen {
	case answerClear:
		inst.confirm()
	case answerCancel:
		inst.cancelArmed()
	}
}

// question is the armed request as a decision (ADR-0404 §SD3); s is what the
// app keeps now.
func (inst *App) question(s appSummary) (in decision.Input) {
	a := inst.armed
	in = decision.Input{Ids: inst.ids, ScopeKey: "question", Origin: decision.OriginConfirm}
	verb := "Clear entry"
	if r := a.entry; r != nil {
		in.Title = "Clear this entry?"
		in.Subject = fmt.Sprintf("The %s %q of %s", kindWords[kindOf(r.Kind)].one, entryName(*r), s.name)
		if kindOf(r.Kind) == kindWidth {
			in.Subject = "The width of " + entryName(*r) + ", in " + s.name
		}
		in.Follows = []string{clearFollows(*r, s.name)}
	} else {
		verb = "Forget " + counted(a.entries, "entry", "entries")
		in.Title = "Forget everything " + s.name + " keeps?"
		in.Subject = kindsText(a.kinds)
		in.Follows = []string{s.name + " starts from its defaults the next time it opens."}
		if s.entries != a.entries {
			in.Notes = []decision.Note{{Text: "The app keeps " + counted(s.entries, "entry", "entries") + " now; all of them are cleared.", Tone: styletokens.ToneWarning}}
		}
	}
	in.Follows = append(in.Follows,
		"A window of it that is open keeps what it has read, and may store it again.",
		"The store keeps the old rows in its history; this is not an erasure.")
	in.Options = []decision.Option{
		{Key: answerClear, Label: verb, Role: decision.RoleAffirm, Destroys: true},
		{Key: answerCancel, Label: "Cancel", Role: decision.RoleDecline},
	}
	return
}

// clearFollows is what clearing r means for its app.
func clearFollows(r entryRow, name string) string {
	switch kindOf(r.Kind) {
	case kindWindow:
		return "The next window of " + name + " does not start from it."
	case kindWidth:
		return "The column goes back to the width the table gives it."
	}
	return name + " does not find it the next time it looks, and uses its default."
}

// now is the time the window reckons from; the tour holds it still.
func (inst *App) now() time.Time {
	if inst.clock != nil {
		return inst.clock()
	}
	return time.Now()
}
