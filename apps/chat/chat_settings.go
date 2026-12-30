package chat

// The Settings panel (ADR-0280): every option of a chat window in one
// place, beside the transcript, and the scale of what the model may do.
//
// The scale is one ladder with two markers. "may" is the ceiling: the most
// the settings here let the model ask for, which the host enforces. "now" is
// what the running task was granted, by the person in the host's dialog,
// under that ceiling. The chat computes neither bound's effect: it relays the
// settings and draws what the host reports.

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bandscale"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// allowE is the highest action the settings let the model take in a window.
type allowE uint8

const (
	allowRead allowE = iota
	allowView
	allowEdit
	allowRun
	allowOutside
)

// changesE is whether a change waits for the person or applies at once.
type changesE uint8

const (
	changesAsk changesE = iota
	changesApply
)

// permissions are what the person lets the model do in app windows: the
// settings behind the ceiling.
type permissions struct {
	allow   allowE
	changes changesE
	launch  bool
	desktop bool
	reach   agent.ReachE
	// unpaced lets the model's changes land as fast as it makes them; off,
	// the host spaces them so each can be followed and stopped.
	unpaced bool
	// pixels is which of the artefact's screenshots the model may see, and
	// pixelsLocal keeps them to a local model (ADR-0287). The chat enforces
	// both; the host only sees the confined label.
	pixels      agent.PixelsE
	pixelsLocal bool
}

// AllowSeed is where the ceiling of a new chat window starts on a host that
// runs tasks which publish or export.
var AllowSeed = env.NewCategorialString(env.Spec{
	Name:        "BOXER_CHAT_ALLOW",
	Default:     "run",
	Description: "the highest action a new chat window's settings start at: read, view, edit, run or outside (publishes and exports, each still confirmed unless the grant lists its destination); the person can move it in the chat's Settings",
	Category:    env.CategoryE("boxer-chat"),
}, []string{"read", "view", "edit", "run", "outside"})

// allowOf is the setting an AllowSeed value names.
func allowOf(name string) (a allowE) {
	switch name {
	case "read":
		return allowRead
	case "view":
		return allowView
	case "edit":
		return allowEdit
	case "outside":
		return allowOutside
	}
	return allowRun
}

// defaultPermissions let the model do what a conversation with Apps on could
// do before there was a ceiling, short of acting outside the app unless
// AllowSeed says otherwise: read, edit and run, open windows and arrange
// them, and reach the data endpoints — at a pace the person can follow.
func defaultPermissions() (p permissions) {
	return permissions{allow: allowOf(AllowSeed.Get()), changes: changesApply, launch: true, desktop: true, reach: agent.ReachData}
}

// ceiling is the settings as the host takes them; without Apps the model
// only talks.
func (inst permissions) ceiling(apps bool) (ceil agent.Ceiling) {
	if !apps {
		return
	}
	if inst.allow == allowRead {
		return agent.Ceiling{Mode: agent.ModeObserve, Effect: app.OperationEffectNone, Reach: agent.ReachHost}
	}
	ceil = agent.Ceiling{Mode: agent.ModeObserve, Effect: app.OperationEffectNone, Launch: inst.launch, Desktop: inst.desktop, Reach: inst.reach,
		Unpaced: inst.unpaced}
	ceil.Mode = agent.ModeSuggest
	if inst.changes == changesApply {
		ceil.Mode = agent.ModeAct
	}
	switch inst.allow {
	case allowView:
		ceil.Effect = app.OperationEffectView
	case allowEdit:
		ceil.Effect = app.OperationEffectDocument
	case allowRun:
		ceil.Effect = app.OperationEffectRun
	case allowOutside:
		ceil.Effect = app.OperationEffectConsequential
	}
	return
}

// The options Settings offers for the ladder and for reach, least first.
var (
	allowOptions = []struct {
		level allowE
		label string
	}{{allowRead, "Read"}, {allowView, "View"}, {allowEdit, "Edit"}, {allowRun, "Run"}, {allowOutside, "Outside"}}
	reachOptions = []struct {
		reach agent.ReachE
		label string
	}{{agent.ReachHost, "This host"}, {agent.ReachData, "Data endpoints"}, {agent.ReachNetwork, "Network"}}
)

// artPolicy is what the settings let the model do to the artefact
// (ADR-0282 §SD3): Edit and above write, Ask first makes each write a
// proposal. The chat enforces it; the host never sees an artefact call.
func (inst permissions) artPolicy() (p artPolicy) {
	return artPolicy{write: inst.allow >= allowEdit, ask: inst.changes == changesAsk}
}

// artCeiling is the artefact's place on the ladder: edit when it may be
// written, read when it may only be read.
func (inst permissions) artCeiling() (ceil agent.Ceiling) {
	p := inst.artPolicy()
	if !p.write {
		return agent.Ceiling{Mode: agent.ModeObserve, Effect: app.OperationEffectNone}
	}
	ceil = agent.Ceiling{Mode: agent.ModeAct, Effect: app.OperationEffectDocument}
	if p.ask {
		ceil.Mode = agent.ModeSuggest
	}
	return
}

// pixelsIn is the Pixels level in force for a conversation: images live in
// the artefact. They need no Apps, since the person adds files to the set
// too (ADR-0385 §SD4).
func (inst permissions) pixelsIn(artefact bool) (p agent.PixelsE) {
	if !artefact {
		return agent.PixelsNone
	}
	return inst.pixels
}

// withArtefact raises a ceiling to what the artefact allows, for the scale;
// what goes to the host stays the windows' ceiling alone.
func withArtefact(ceil agent.Ceiling, art agent.Ceiling) (out agent.Ceiling) {
	out = ceil
	if art.Level() <= ceil.Level() {
		return
	}
	out.Mode, out.Effect = max(out.Mode, art.Mode), max(out.Effect, art.Effect)
	return
}

// artefactOn says whether the conversation at hand has an artefact: its own
// choice once it started, the setting before.
func (inst *App) artefactOn() (on bool) {
	if inst.coord == nil {
		return false
	}
	if inst.conv.started {
		return inst.conv.artefact
	}
	return inst.artefact
}

// authorityAsk is what the last question to the host was about; a change in
// any part asks again.
type authorityAsk struct {
	handle  string
	ceiling agent.Ceiling
	tick    int64
}

const (
	// settingsPanelW is the width the Settings tab draws its scale at.
	settingsPanelW float32 = 380
	tipAllow               = "The most the model may do in a window you share. The host refuses anything above it, whatever a task was granted.\n" +
		"Read: read what windows hold and show.\n" +
		"View: also change what a window shows — a selection, a camera.\n" +
		"Edit: also change what it holds — text, parameters — and write the artefact.\n" +
		"Run: also run against a data source.\n" +
		"Outside: also act outside the app — publish, export — confirmed by you each time."
	tipChanges = "Ask first: every change waits as a proposal you accept or reject — in the window it changes, or beside the chat in Artefact. Apply directly: changes land as the model makes them. Reads never wait — except a screenshot's pixels under Pixels' Ask levels — and a change outside the app is confirmed each time either way."
	tipLaunch  = "Let the model ask to open windows of apps. You still decide which, in the host's dialog."
	tipDesktop = "Let the model ask to arrange every window on the desktop."
	tipReach   = "How far the model's work may reach beyond the windows. The task's grant names each place, and you approve the list.\n" +
		"This host: reads of this host's keelson() tables, one table at a time — apps, windows, desktop, app_state and the like, and datasets the apps publish — and its local git repositories.\n" +
		"Data endpoints: also the ClickHouse servers the apps query; At most decides whether the work only reads them.\n" +
		"Network: also HTTP fetches to the destinations this host declares, and calls to a model service. Anything the host does not recognise counts as network."
	tipPace     = "At a pace I can follow: the host spaces the model's changes — an edit, a run, a window opened or moved — so you can see each one and stop the task. As fast as it can: they land as the model makes them, faster than you can read or intervene."
	tipSubruns  = "Let the model hand a brief to a sub-run: a fresh context that sees only the brief, the artefact and, read-only, your task's windows, and whose answer comes back in a note. Each sub-run's model calls count like the conversation's; Stop ends them all."
	tipArtefact = "Give this conversation one markdown document the model reads and edits through tools, shown beside the chat as Artefact. At most and Changes above decide whether it may write and whether each change waits for you."
	tipScore    = "The hollow marker is what these settings allow, the filled one what the running task was granted, each on a scale of 0–100: the level picks the band, and what else is allowed — listed below — moves it within the band."
	tipRounds   = "How many model calls one turn may make before it must answer: each round is a model call and the tool calls it asks for, and the last round offers no tools. A change applies from the next turn."
	tipPixels   = "Which of the artefact's images the model may see as pixels, sent to the model with the turn.\n" +
		"Metadata only: names, sizes and where each came from; you see the pixels, the model does not.\n" +
		"Ask each time: each view waits beside the chat in Artefact, showing the image and the model it would go to, until you allow or decline it.\n" +
		"Ask once per image: as above, and an image you allowed is shown again without asking; a crop or a new capture asks.\n" +
		"This chat's captures: any screenshot the model captured in this conversation, without asking — the windows were shared with the task. A file you added asks once, as above.\n" +
		"Above Metadata only you can also send any image with your next message, from Artefact's Images.\n" +
		"A shown image stays in the model's context for its turn only. What was sent cannot be called back; lowering this binds from the next request on."
	tipPixelsLocal = "Send screenshots only to a model on this machine, or one this host trusts with sealed data: every request carrying pixels is labelled confined, and the host refuses it elsewhere."
	tipThinking    = "While a model call reasons, draw what it writes under the step. Off, the step only says it is reasoning. Either way the text is kept under the step's details once the call ends."
	tipTyped       = "Offer each operation of the task's windows to the model as a tool of its own, instead of one call_operation tool. More tools in every request; some models call them more reliably."
)

var (
	// ladder is the scale's bands, one per level of agent.AllLevels.
	ladder = []bandscale.Band{
		{Label: "talk", Tone: styletokens.ToneNeutral},
		{Label: "read", Tone: styletokens.ToneInfo},
		{Label: "view", Tone: styletokens.ToneSuccess},
		{Label: "edit", Tone: styletokens.ToneWarning, Shade: bandscale.ShadeStrong},
		{Label: "run", Tone: styletokens.ToneWarning},
		{Label: "outside", Tone: styletokens.ToneError},
	}
)

// appsOn says whether the conversation at hand works with Apps: its own
// choice once it started, the setting before.
func (inst *App) appsOn() (on bool) {
	if inst.coord == nil {
		return false
	}
	if inst.conv.started {
		return inst.conv.apps
	}
	return inst.apps
}

// activeModel is the description of the lane the conversation is heading to
// (or the near lane when no lane map is populated yet).
func (inst *App) activeModel() (m llm.Description) {
	m = inst.model
	if inst.coord == nil {
		return m
	}
	if lane := inst.laneAhead(); lane != "" {
		if info := inst.coord.laneOf(lane); info.configured {
			m.Configured = true
			m.Model = info.model
			m.EndpointHost = info.host
			m.Local = info.local
			m.Trusted = info.trusted
		}
	}
	return m
}

// remoteModel says the active lane's model is reached off this machine.
func (inst *App) remoteModel() (remote bool) {
	m := inst.activeModel()
	return inst.answered && m.Configured && !m.Local
}

// syncAuthority hands the settings to the coordinator and keeps the host's
// account of the task's two bounds current: it asks when the task, the
// ceiling or — while a turn runs and may be widening the grant — the second
// changes. Asking is also what moves the task's ceiling in the host.
func (inst *App) syncAuthority() {
	inst.perms = inst.perms.capped(inst.limitNow())
	ceil := inst.perms.ceiling(inst.appsOn())
	inst.conv.art.setPolicy(inst.perms.artPolicy())
	inst.conv.art.setMeta(inst.artMeta())
	if inst.coord == nil {
		inst.authority = agent.Authority{Limited: true}
		return
	}
	inst.coord.setOptions(ceil, inst.opTools)
	inst.coord.setPixels(inst.pixelPolicy())
	if a, _, ok := inst.authJob.TakeResult(); ok {
		inst.authority = *a
	} else if inst.authJob.Snapshot().State == bgjob.StateFailed {
		// The task is gone or the host did not answer: nothing is granted.
		inst.authJob.Invalidate()
		inst.authority.Granted = agent.Ceiling{}
	}
	inst.authority.Limited, inst.authority.Ceiling = true, ceil
	ask := authorityAsk{handle: inst.coord.handle(), ceiling: ceil}
	if ask.handle == "" {
		inst.authority.Granted = agent.Ceiling{}
		inst.authAsked = ask
		return
	}
	if inst.pending != nil {
		ask.tick = time.Now().Unix()
	}
	if ask == inst.authAsked || inst.authJob.Running() {
		return
	}
	cli := inst.agentCli
	// Not a task: during a turn it re-asks every second (see App.tasks).
	if inst.authJob.Start(nil, bgjob.Spec{Kind: "chat-authority", Title: "what the model may do"},
		func(ctx context.Context) (a *agent.Authority, err error) {
			got, err := cli.Authority(ctx, ask.handle, &ask.ceiling)
			if err != nil {
				return
			}
			a = &got
			return
		}) {
		inst.authAsked = ask
	}
}

// pixelPolicy is the Pixels setting as the coordinator applies it.
func (inst *App) pixelPolicy() (p pixelPolicy) {
	perms := inst.perms.pixelsCapped()
	p = pixelPolicy{level: perms.pixelsIn(inst.artefactOn()), localOnly: perms.pixelsLocal, chosen: perms.pixels}
	if m := inst.activeModel(); inst.answered && m.Configured {
		p.modelLocal = m.Local
		p.endpoint = m.Model + " · " + m.EndpointHost + " · " + modelWhere(m.Local, m.Trusted)
	}
	return
}

// modelWhere says where a model runs, as Settings words it.
func modelWhere(local bool, trusted bool) string {
	switch {
	case trusted:
		return "off this machine, trusted with sealed data"
	case local:
		return "on this machine"
	}
	return "off this machine"
}

// scores are the two markers' places. Pixels moves may within its band
// when they can reach the model; now is the task's grant, which does not
// hold them.
func (inst *App) scores() (may agent.Score, now agent.Score) {
	remote := inst.remoteModel()
	ceil := inst.authority.Ceiling
	if inst.artefactOn() {
		ceil = withArtefact(ceil, inst.perms.artCeiling())
	}
	beside := agent.Beside{RemoteModel: remote}
	if p := inst.pixelPolicy(); p.reaches() {
		beside.Pixels, beside.PixelsLocalOnly = p.level, p.localOnly
	}
	may = ceil.ScoreBeside(beside)
	return may, inst.authority.Granted.Score(remote)
}

func markers(may agent.Score, now agent.Score) (ms []bandscale.Marker) {
	return []bandscale.Marker{
		{Position: may.Position, Label: "settings: " + may.Level.String(), Hollow: true},
		{Position: now.Position, Label: "granted: " + now.Level.String()},
	}
}

func heading(text string) {
	for rt := range c.RichTextLabel(text) {
		rt.Heading()
	}
}

func weak(text string) {
	for rt := range c.RichTextLabel(text) {
		rt.Small().Weak()
	}
}

func (inst *App) renderSettings() {
	heading("Settings")
	if inst.coord != nil {
		// Above the scale: it is what the person wants mid-turn, and the
		// sections below run past the fold.
		for range c.HoverText(tipThinking).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("thinking"), inst.thinking, "Show the model's reasoning as it writes").SendRespVal(&inst.thinking)
		}
	}
	inst.renderMaySection()
	inst.renderConversationSection()
	inst.renderModelSection()
	inst.renderHarnessSection()
}

// renderMaySection is the scale and the options that move it.
func (inst *App) renderMaySection() {
	sectionhead.New("What the model may do").Send()
	may, now := inst.scores()
	bandscale.Render(bandscale.Input{Ids: inst.ids, ScopeKey: "scale", Bands: ladder, Markers: markers(may, now),
		Width: settingsPanelW - 36})
	// The scale's two markers in sentences; their places on the 0–100 scale
	// are in the hover.
	for range c.HoverText(tipScore + " Settings: " + strconv.Itoa(may.Value()) + "; granted: " + strconv.Itoa(now.Value()) + ".").KeepIter() {
		c.Label("These settings let the model " + mayLevelWords[may.Level] + ".").Wrap().Send()
		if task, _, _ := inst.coord.stateOrNone(); task != "" {
			c.Label("Its task was granted: " + mayLevelWords[now.Level] + ".").Wrap().Send()
		}
	}
	if len(may.Factors) > 0 {
		weak("Also, within that: " + strings.Join(may.Factors, " · "))
	}
	switch task, _, _ := inst.coord.stateOrNone(); {
	case inst.coord == nil:
		weak("This host offers the chat no app windows: the model only talks.")
	case !inst.appsOn() && inst.artefactOn():
		weak("Apps is off: the model works only in the artefact.")
	case !inst.appsOn():
		weak("Apps is off: the model only talks.")
	case task == "":
		weak("No task yet: nothing is shared until the model asks and you decide.")
	default:
		weak("The filled marker is what the running task was granted, under these settings.")
	}
	if inst.coord == nil {
		return
	}
	c.AddSpace(styletokens.PaddingTight(styletokens.ActiveDensity()))
	if inst.conv.started {
		state := "off"
		if inst.conv.apps {
			state = "on"
		}
		for range c.HoverText(tipApps).KeepIter() {
			c.Label("Apps: " + state + " for this conversation").Selectable(false).Send()
		}
	} else {
		for range c.HoverText(tipApps).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("apps"), inst.apps, "Apps — let the model work in app windows").SendRespVal(&inst.apps)
		}
	}
	c.AddSpace(styletokens.PaddingInner(styletokens.ActiveDensity()))
	for range c.HoverText(tipAllow).KeepIter() {
		c.Label("At most").Selectable(false).Send()
	}
	limit := inst.limitNow()
	allow := selector.Segmented(inst.ids, "allow", &inst.perms.allow).Style(selector.StyleRadio)
	for _, o := range allowOptions {
		if o.level <= limit.allow {
			allow = allow.Option(o.level, o.label)
		}
	}
	allow.Send()
	for range c.HoverText(tipChanges).KeepIter() {
		c.Label("Changes").Selectable(false).Send()
	}
	changes := selector.Segmented(inst.ids, "changes", &inst.perms.changes).Style(selector.StyleRadio).
		Option(changesAsk, "Ask first")
	if limit.changes >= changesApply {
		changes = changes.Option(changesApply, "Apply directly")
	}
	changes.Send()
	for range c.HoverText(tipReach).KeepIter() {
		c.Label("Reach").Selectable(false).Send()
	}
	reach := selector.Segmented(inst.ids, "reach", &inst.perms.reach).Style(selector.StyleRadio)
	for _, o := range reachOptions {
		if o.reach <= limit.reach {
			reach = reach.Option(o.reach, o.label)
		}
	}
	reach.Send()
	for range c.HoverText(tipPace).KeepIter() {
		c.Label("Pace").Selectable(false).Send()
	}
	pace := selector.Segmented(inst.ids, "pace", &inst.perms.unpaced).Style(selector.StyleRadio).Vertical().
		Option(false, "At a pace I can follow")
	if limit.unpaced {
		pace = pace.Option(true, "As fast as it can")
	}
	pace.Send()
	c.AddSpace(styletokens.PaddingInner(styletokens.ActiveDensity()))
	if limit.launch {
		for range c.HoverText(tipLaunch).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("launch"), inst.perms.launch, "Open windows").SendRespVal(&inst.perms.launch)
		}
	}
	if limit.desktop {
		for range c.HoverText(tipDesktop).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("desktop"), inst.perms.desktop, "Arrange the desktop").SendRespVal(&inst.perms.desktop)
		}
	}
	c.AddSpace(styletokens.PaddingInner(styletokens.ActiveDensity()))
	for range c.HoverText(tipPixels).KeepIter() {
		c.Label("Pixels").Selectable(false).Send()
	}
	capLevel, localRequired := pixelsCap()
	sel := selector.Segmented(inst.ids, "pixels", &inst.perms.pixels).Style(selector.StyleRadio).Vertical()
	for _, l := range agent.AllPixels {
		if l <= capLevel && l <= limit.pixels {
			sel = sel.Option(l, pixelsLabel(l))
		}
	}
	sel.Send()
	if localRequired {
		for range c.HoverText(tipPixelsLocal).KeepIter() {
			c.Label("Only to a local model: required by this host").Selectable(false).Send()
		}
	} else {
		for range c.HoverText(tipPixelsLocal).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("pixels-local"), inst.perms.pixelsLocal, "Only to a local model").SendRespVal(&inst.perms.pixelsLocal)
		}
	}
	if capLevel < agent.PixelsCaptures {
		weak("This host allows at most " + pixelsLabel(capLevel) + ".")
	}
	inst.perms = inst.perms.pixelsCapped()
	switch p := inst.pixelPolicy(); {
	case inst.perms.pixels == agent.PixelsNone:
	case !inst.artefactOn():
		weak("Images are the artefact's: this conversation has none to show.")
	case !inst.answered || !inst.model.Configured:
	case !p.reaches():
		weak("This conversation's model is off this machine and not trusted with sealed data: it sees no pixels.")
	}
}

// renderHarnessSection is how the harness runs a turn: tuning a person
// rarely moves, folded under Settings' last header.
func (inst *App) renderHarnessSection() {
	c.AddSpace(styletokens.PaddingOuter(styletokens.ActiveDensity()))
	for range c.CollapsingHeader(inst.ids.PrepareStr("harness"), c.WidgetText().Text("Harness").Keep()).KeepIter() {
		if inst.coord != nil {
			for range c.HoverText(tipTyped).KeepIter() {
				c.Checkbox(inst.ids.PrepareStr("typed"), inst.opTools, "A tool per operation").SendRespVal(&inst.opTools)
			}
		}
		c.Checkbox(inst.ids.PrepareStr("advanced"), inst.advanced, "Show Analytics (flow, surface, token statistics)").SendRespVal(&inst.advanced)
		p := inst.activeProfile()
		lo, hi := p.RoundsMin, p.RoundsMax
		for range c.HorizontalTop().KeepIter() {
			for range c.HoverText(tipRounds).KeepIter() {
				c.SliderF64(inst.ids.PrepareStr("rounds"), inst.rounds, float64(lo), float64(hi)).
					Integer().Text("rounds per turn").SendRespVal(&inst.rounds)
			}
			weak("(" + strconv.Itoa(lo) + "–" + strconv.Itoa(hi) + ")")
		}
	}
}

func (inst *App) renderConversationSection() {
	sectionhead.New("Conversation").Send()
	conv := inst.conv
	for range c.HorizontalTop().KeepIter() {
		c.Label("Id").Selectable(false).Send()
		inst.renderConvId("conv-id-settings")
	}
	if conv.started {
		label, _ := keepBadge(conv)
		for range c.HoverText(tipKeep).KeepIter() {
			c.Label("Keep: " + label).Selectable(false).Send()
		}
		if conv.questions {
			for range c.HoverText(tipQuestions).KeepIter() {
				c.Label("Questions: on for this conversation").Selectable(false).Send()
			}
		}
		if conv.artefact {
			for range c.HoverText(tipArtefact).KeepIter() {
				c.Label("Artefact: on for this conversation").Selectable(false).Send()
			}
		}
		if conv.subruns {
			for range c.HoverText(tipSubruns).KeepIter() {
				c.Label("Sub-runs: on for this conversation").Selectable(false).Send()
			}
		}
		weak("Keep, Apps, Questions, Artefact and Sub-runs are fixed at a conversation's first message; New conversation takes the settings above.")
		return
	}
	for range c.HoverText(tipKeep).KeepIter() {
		c.Checkbox(inst.ids.PrepareStr("keep"), inst.keep, "Keep this conversation").SendRespVal(&inst.keep)
	}
	if inst.coord != nil {
		for range c.HoverText(tipQuestions).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("questions"), inst.questions, "Questions — let the model ask you with a form").SendRespVal(&inst.questions)
		}
		for range c.HoverText(tipArtefact).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("artefact"), inst.artefact, "Artefact — a markdown document the model edits").SendRespVal(&inst.artefact)
		}
		if inst.subrunsOffered() {
			for range c.HoverText(tipSubruns).KeepIter() {
				c.Checkbox(inst.ids.PrepareStr("subruns"), inst.subruns, "Sub-runs — let the model hand briefs to fresh contexts").SendRespVal(&inst.subruns)
			}
		}
	}
}

// subrunsOffered says Settings offers the Sub-runs switch: always in the
// plain chat, in a chatlet only when its document turns sub-runs on, since
// a preset only narrows.
func (inst *App) subrunsOffered() bool {
	return inst.preset == nil || inst.preset.Subruns != nil
}

func (inst *App) renderModelSection() {
	sectionhead.New("Model").Send()
	switch {
	case !inst.answered:
		weak("Asking the host for a model…")
	case !inst.model.Configured:
		weak("The host offers no model: " + inst.model.Reason)
	default:
		m := inst.model
		c.Label(m.Model + " · " + m.EndpointHost).Selectable(false).Send()
		weak(modelWhere(m.Local, m.Trusted))
		if m.ContextTokens > 0 {
			weak("context " + tokens(int64(m.ContextTokens)) + " tokens (" + m.ContextSource + ") · answers up to " + tokens(int64(m.MaxTokens)))
		}
		inst.renderLaneChoice()
	}
}

// renderLaneChoice is the person's pin of the lane (ADR-0410 §SD8): the
// configured lanes and Automatic, or the chatlet's pin, fixed.
func (inst *App) renderLaneChoice() {
	options, fixed := laneOptions(inst.model, inst.preset, inst.conv.boundLane, LaneRuleFor(inst.preset != nil))
	if fixed != "" {
		weak(fixed)
		return
	}
	if len(options) <= 2 {
		// Automatic and near alone: nothing to choose between.
		return
	}
	c.Label("Lane").Selectable(false).Send()
	sel := selector.Segmented(inst.ids, "lane", &inst.lanePin).Style(selector.StyleRadio).Vertical()
	for _, o := range options {
		sel = sel.Option(o.pin, o.label)
	}
	sel.Send()
	for _, id := range llm.Routes {
		inst.renderLaneHealth("lane-health-"+id, id)
	}
	inst.renderFarDownChoice()
}

// withPixels is the permissions with the Pixels level p and its switch.
func (inst permissions) withPixels(p agent.PixelsE, localOnly bool) (out permissions) {
	out = inst
	out.pixels, out.pixelsLocal = p, localOnly
	return out.pixelsCapped()
}

// pixelsCapped is the permissions under the host's cap (the profile's
// PixelsMax and PixelsLocalRequired): what the panel shows is what binds.
func (inst permissions) pixelsCapped() (out permissions) {
	out = inst
	out.pixels, out.pixelsLocal = capPixels(inst.pixels, inst.pixelsLocal)
	return
}
