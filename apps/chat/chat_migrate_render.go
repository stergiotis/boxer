package chat

import (
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
)

// The window's side of a migration (ADR-0428 §SD3, §SD4): the
// badge that always says the content's tier and which lane may receive it,
// the act in the Conversation menu and beside the lane's name in the
// inspector, and the panel under the bar that says what it involves before
// it is done.

// migrateAsk is the open panel: the lanes, and what the history would need,
// read again when the journal or what is known of the lane moved.
type migrateAsk struct {
	conversation string
	from, to     string
	forecast     historyForecast
	entries      uint32
	context      int32
	read         bool
}

const (
	tipMigrate       = "Let the other model go on with this conversation. A panel says first what that involves."
	tipMigrateFixed  = "This window's author set its lane, so its conversations do not migrate."
	tipMigrateBound  = "The app that opened this window set its lane, so its conversations do not migrate."
	tipMigrateNot    = "Available once the conversation has had a turn and while it takes messages."
	tipMigrateDo     = "Your next message goes to the other lane."
	tipMigrateResend = "Migrate, and send the message that was not answered again"
	tipMigrateStop   = "Cancel the running answer now. Retry then sends your message to the other lane."
	tipMigrateAfter  = "Let the running answer finish where it is. Your next message goes to the other lane."
)

// laneAhead is the lane the next message goes to as far as the window
// knows: a pin, or the lane the conversation is on.
func (inst *App) laneAhead() string {
	if pin := inst.fixedLane(); pin != "" {
		return pin
	}
	if inst.lanePin != "" {
		return inst.lanePin
	}
	if inst.coord == nil {
		return ""
	}
	return inst.coord.laneNow()
}

// migrationOffer is the lane the conversation can migrate to: offered on a
// host with two lanes, and why it cannot be done now, empty when it can.
func (inst *App) migrationOffer() (to string, why string, offered bool) {
	near, _ := inst.model.Lane(llm.RouteNear)
	far, _ := inst.model.Lane(llm.RouteFar)
	if inst.coord == nil || !near.Configured || !far.Configured {
		return "", "", false
	}
	to = llm.RouteFar
	if inst.laneAhead() == llm.RouteFar {
		to = llm.RouteNear
	}
	switch {
	case inst.preset != nil && inst.preset.Lane != "":
		why = tipMigrateFixed
	case inst.boundLane != "":
		why = tipMigrateBound
	case !inst.conv.started || inst.coord.laneNow() == "" || inst.conv.stranded || inst.conv.ended != "" || (inst.deleting != "" && inst.deleting == inst.conv.id):
		why = tipMigrateNot
	}
	return to, why, true
}

// renderMigrateItem is the act as a button, in the menu and the inspector;
// nothing on a host with one lane.
func (inst *App) renderMigrateItem(key string, small bool) {
	to, why, offered := inst.migrationOffer()
	if !offered {
		return
	}
	tip := tipMigrate
	if why != "" {
		tip = why
	}
	for range c.HoverText(tip).KeepIter() {
		for range c.EnabledUi(why == "").KeepIter() {
			b := c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(icons.PhArrowsLeftRight+" Migrate to "+to+"…").Keep())
			if small {
				b = b.Small()
			}
			if b.SendResp().HasPrimaryClicked() && why == "" {
				inst.openMigrate(to)
			}
		}
	}
}

// openMigrate opens the panel and asks the host again how the lanes do.
func (inst *App) openMigrate(to string) {
	inst.migrating = &migrateAsk{conversation: inst.conv.id, from: inst.coord.laneNow(), to: to}
	inst.askModel()
}

// migrate is the person's choice of lane, from the panel: their pin, as
// the Settings control sets it. The next turn migrates the conversation.
func (inst *App) migrate(to string) {
	inst.lanePin, inst.autoPin, inst.migrating = to, "", nil
}

// pendingMigration is a migration chosen and not made yet: the next
// message goes to another lane than the conversation is on.
func (inst *App) pendingMigration() (from string, to string, ok bool) {
	if inst.coord == nil || !inst.conv.started {
		return
	}
	from, to = inst.coord.laneNow(), inst.laneAhead()
	if inst.pending != nil && inst.coord.lanePinNow() == inst.lanePin {
		// The turn that migrates it is on its way.
		return from, to, false
	}
	return from, to, from != "" && to != "" && from != to
}

// landMigration puts the line of a migration the running turn made above
// the message that began it.
func (inst *App) landMigration(nowMs int64) {
	if inst.coord == nil {
		return
	}
	m := inst.coord.takeMigrated()
	if m == nil {
		return
	}
	i := max(inst.conv.lastUser(), 0)
	es := inst.conv.entries
	out := make([]entry, 0, len(es)+1)
	out = append(out, es[:i]...)
	out = append(out, entry{speaker: speakerTool, text: m.line(), atMs: nowMs})
	inst.conv.entries = append(out, es[i:]...)
	inst.conv.migrated = m
	// What was seen and the marker move with the entries they count.
	if inst.looked.to >= i {
		inst.looked.to++
	}
	if inst.looked.mark >= i {
		inst.looked.mark++
	}
}

// tierTip is the badge's hover: what the tier means, what raised it, and
// what each lane may receive.
func tierTip(f labelFacts, lanes []laneRow) string {
	lines := []string{labelTierLine(f.tier)}
	if f.tierBy != "" {
		lines = append(lines, "Raised by "+f.tierBy+".")
	}
	if f.confined {
		lines = append(lines, tipConfined)
	}
	if len(lanes) > 0 {
		lines = append(lines, "")
	}
	for _, l := range lanes {
		lines = append(lines, admissionLine(l.id, l.info, f.tier, f.confined))
	}
	return strings.Join(lines, "\n")
}

// renderTier is the conversation's sensitivity, from its first message on.
// On single-lane ordinary chats (TLP:CLEAR and not confined), it stays in the
// state chip's inspector rather than cluttering the top bar.
func (inst *App) renderTier() {
	if !inst.conv.started {
		return
	}
	f := inst.coord.labelFacts()
	lanes := inst.coord.lanesNow()
	if !f.confined && f.tier <= agentrun.TierClear && len(lanes) < 2 {
		return
	}
	text, tone := "TLP:"+f.tier.String(), badge.ToneNeutral
	if f.confined {
		text, tone = text+" · confined", badge.ToneWarning
	}
	badge.New(inst.ids.PrepareStr("tier"), text).Tone(tone).Variant(badge.VariantSoft).Size(badge.SizeSm).Tooltip(tierTip(f, lanes)).Send()
}

// renderMigration is the open panel, or the line that says the next
// message migrates the conversation; false when there is neither.
func (inst *App) renderMigration() (drawn bool) {
	if a := inst.migrating; a != nil {
		if _, why, offered := inst.migrationOffer(); a.conversation == inst.conv.id && offered && why == "" {
			inst.renderMigrateAsk(a)
			return true
		}
		inst.migrating = nil
	}
	from, to, ok := inst.pendingMigration()
	if !ok || inst.fixedLane() != "" {
		return false
	}
	for range c.HorizontalWrapped().KeepIter() {
		c.Label(icons.PhArrowsLeftRight + " Your next message migrates this conversation to " + to + ".").Send()
		if c.Button(inst.ids.PrepareStr("migrate-stay"), c.Atoms().Text("Stay on "+from).Keep()).Kind(c.ButtonKindGhost).Small().Extend().SendResp().HasPrimaryClicked() {
			inst.lanePin = inst.coord.stoodPinNow()
		}
	}
	return true
}

// migrateInput is the panel's question, apart from its drawing.
func (inst *App) migrateInput(a *migrateAsk) (in decision.Input) {
	coord := inst.coord
	var from, to laneInfo
	for _, l := range coord.lanesNow() {
		switch l.id {
		case a.from:
			from = l.info
		case a.to:
			to = l.info
		}
	}
	f := coord.labelFacts()
	if w := coord.journalNow(); w != nil && (!a.read || a.entries != w.Len() || a.context != to.context) {
		a.forecast, a.entries, a.context, a.read = coord.forecastHistory(a.to), w.Len(), to.context, true
	}
	place := func(l laneInfo) string { return l.model + " at " + l.host + ", " + modelWhere(l.local, l.trusted) }
	in = decision.Input{Ids: inst.ids, ScopeKey: "migrate", Origin: decision.OriginConfirm,
		Title:   "Migrate this conversation to " + a.to + "?",
		Subject: "from " + a.from + " (" + place(from) + ") to " + a.to + " (" + place(to) + ")"}
	in.Follows = append(in.Follows, admissionLine(a.to, to, f.tier, f.confined)+".")
	if a.forecast.size > 0 {
		in.Follows = append(in.Follows, a.forecast.words(a.to))
	}
	if !to.local {
		in.Follows = append(in.Follows, "The whole conversation is sent to "+to.host+".")
	} else if containsStr(f.sentTo, from.host) {
		in.Follows = append(in.Follows, "What "+from.host+" has received stays there.")
	}
	if n := coord.runningSubrunsOn(a.from); n > 0 {
		in.Follows = append(in.Follows, plural(n, "running sub-run")+" "+finish(n)+" on "+a.from+".")
	}
	if a.forecast.size > 0 {
		in.Follows = append(in.Follows, "The first answer takes longer: "+a.to+" reads the conversation from the start.")
	}
	if to.health.State == llm.HealthDown {
		in.Notes = append(in.Notes, decision.Note{Text: a.to + " is not answering: " + to.health.Reason + ".", Tone: styletokens.ToneWarning})
	}
	cancel := decision.Option{Key: "cancel", Label: "Cancel", Icon: icons.PhX, Role: decision.RoleDecline, Tooltip: "Stay on " + a.from}
	do := decision.Option{Key: "migrate", Label: "Migrate", Icon: icons.PhArrowsLeftRight, Role: decision.RoleAffirm, Tooltip: tipMigrateDo}
	var also []decision.Option
	last := inst.conv.lastUser()
	switch {
	case inst.pending != nil:
		do.Label, do.Tooltip = "Migrate after this turn", tipMigrateAfter
		also = append(also, decision.Option{Key: "stop", Label: "Stop this turn and migrate", Icon: icons.PhStop, Role: decision.RoleOther, Tooltip: tipMigrateStop})
	case last >= 0 && inst.conv.entries[last].failed:
		do.Key, do.Label, do.Tooltip = "resend", "Migrate and send again", tipMigrateResend
		also = append(also, decision.Option{Key: "migrate", Label: "Migrate only", Role: decision.RoleOther, Tooltip: tipMigrateDo})
		if n := toolCallsOfLastTurn(coord); n > 0 {
			in.Follows = append(in.Follows, "The turn that was not answered made "+plural(n, "tool call")+". What they did stands, but "+a.to+" is not shown them and may make them again.")
		}
	}
	why := ""
	switch {
	case to.admission(f.tier, f.confined) == llm.AdmissionRefused:
		why = a.to + " may not receive this conversation."
	case a.forecast.prep == prepImpossible:
		why = "The conversation does not fit " + a.to + "."
	}
	if why != "" {
		do.Disabled, do.Why = true, why
		for i := range also {
			also[i].Disabled, also[i].Why = true, why
		}
	}
	in.Options = append(append([]decision.Option{do}, also...), cancel)
	return
}

func finish(n int) string {
	if n == 1 {
		return "finishes"
	}
	return "finish"
}

// toolCallsOfLastTurn is how many tool calls the run's latest turn had
// answered.
func toolCallsOfLastTurn(coord *coordinator) (n int) {
	w := coord.journalNow()
	if w == nil {
		return
	}
	entries := w.Entries()
	turn := ""
	for i := len(entries) - 1; i >= 0 && turn == ""; i-- {
		if entries[i].Kind == agentrun.KindTurn {
			turn = entries[i].Turn
		}
	}
	for _, e := range entries {
		if turn != "" && e.Turn == turn && e.Kind == agentrun.KindOutcome && e.Role != "" {
			n++
		}
	}
	return
}

func (inst *App) renderMigrateAsk(a *migrateAsk) {
	inst.answerMigrate(a, decision.Render(inst.migrateInput(a)).Chosen)
}

// answerMigrate is what a choice in the panel does.
func (inst *App) answerMigrate(a *migrateAsk, chosen string) {
	switch chosen {
	case "migrate":
		inst.migrate(a.to)
	case "stop":
		inst.migrate(a.to)
		inst.cancelTurn()
	case "resend":
		inst.migrate(a.to)
		inst.retryLast()
	case "cancel":
		inst.migrating = nil
	}
}
