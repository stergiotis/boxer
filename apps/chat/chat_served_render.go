package chat

import (
	"context"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/playground"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// The Model server view (ADR-0420 (proposed) §SD5): for whoever runs the
// model's server, whether it kept this conversation's state or read its
// history again, whose doing that was, and how the lanes' states are taken.
// It draws the window's own record of its calls (chat_served.go) and asks
// the model service only for the number of other conversations in use.

const (
	// serverEvery is how old the service's count of the lanes may get
	// while the view is shown.
	serverEvery = 3 * time.Second
	// serverCallsShown bounds the notable calls the view lists.
	serverCallsShown = 12

	tipServerCalls = "Open play on this conversation's rows of the host's call record: every call, its sub-runs' and side calls' included, with what was read again and what the server said."
)

var atomsServerCalls = c.Atoms().Text(icons.PhTable + " Open the calls in play").Keep()

// serverView is the view's state: the records as last copied, and the
// service's count of each lane.
type serverView struct {
	conv   string
	calls  []servedCall
	totals servedTotals
	ver    uint64
	// job asks the model service how many other conversations are in use
	// on each lane; lanes is its last answer and at when it came.
	job   bgjob.Runner[[]llm.LaneStates]
	lanes []llm.LaneStates
	at    time.Time
}

// sync copies the conversation's records when they changed, and asks the
// service again when its answer is old.
func (inst *App) syncServerView() {
	sv := &inst.server
	if sv.conv != inst.conv.id {
		*sv = serverView{conv: inst.conv.id}
	}
	if calls, totals, ver, changed := inst.coord.served.snapshot(sv.ver); changed {
		sv.calls, sv.totals, sv.ver = calls, totals, ver
	}
	if res, _, ok := sv.job.TakeResult(); ok {
		sv.lanes, sv.at = *res, time.Now()
	} else if sv.job.Snapshot().State == bgjob.StateFailed {
		// Not asked again at once: the view draws what describe said.
		sv.job.Invalidate()
		sv.at = time.Now()
	}
	k := inst.coord.stateKeeper()
	if k == nil && inst.cli != nil {
		// Before the conversation's first turn the coordinator has no
		// completer; other windows' conversations are in use all the same.
		k = inst.cli
	}
	if k == nil || sv.job.Running() {
		return
	}
	if age := time.Since(sv.at); age < serverEvery {
		// The count moves without a frame of its own: a call of another
		// window, a state that is no longer wanted.
		c.RequestRepaintAfter((serverEvery - age).Seconds())
		return
	}
	conv := inst.conv.id
	// Not a task: it re-runs while the view is shown (see App.tasks).
	sv.job.Start(nil, bgjob.Spec{Kind: "chat-server-states", Title: "the lanes' states"},
		func(ctx context.Context) (lanes *[]llm.LaneStates, err error) {
			ctx, cancel := context.WithTimeout(ctx, statesAskWait)
			defer cancel()
			got, err := k.States(ctx, conv)
			if err != nil {
				return
			}
			return &got, nil
		})
}

// liveLane is the service's answer for a lane, false when it gave none.
func (inst *serverView) liveLane(lane string) (l llm.LaneStates, ok bool) {
	for _, l = range inst.lanes {
		if l.Lane == lane {
			return l, true
		}
	}
	return llm.LaneStates{}, false
}

// renderServerTab is the Model server view, in a scroll of its own: the
// calls that cost can be longer than the pane.
func (inst *App) renderServerTab() {
	if inst.coord == nil {
		weak("No conversation yet: this fills in with its first model call.")
		return
	}
	for range c.ScrollArea().Vscroll(true).Hscroll(false).KeepIter() {
		inst.renderServerBody()
	}
}

func (inst *App) renderServerBody() {
	inst.syncServerView()
	sv := &inst.server
	lanes := inst.coord.lanesNow()
	named := false
	for _, l := range lanes {
		named = named || l.info.header != ""
	}
	t := sv.totals
	c.Label(servedHeadline(t, len(inst.conv.entries) > 0)).Wrap().Send()
	if why := servedUntold(t, named); why != "" {
		weak(why)
	}

	if t.told > 0 {
		sectionhead.New("Read again").Send()
		for range c.HoverText(tipServedLost).KeepIter() {
			c.Label(servedLostLine(t)).Selectable(false).Send()
		}
		for range c.HoverText(tipServedChanged).KeepIter() {
			c.Label(servedChangedLine(t)).Selectable(false).Send()
		}
		if line := servedSmallLine(t); line != "" {
			for range c.HoverText(tipServedSmall).KeepIter() {
				c.Label(line).Selectable(false).Send()
			}
		}
		if line := servedServerLine(t); line != "" {
			for range c.HoverText(tipServedGaveUp).KeepIter() {
				c.Label(line).Wrap().Selectable(false).Send()
			}
		}
	}

	sectionhead.New("Lanes").Send()
	if len(lanes) == 0 {
		weak("The host has not said which lanes it has.")
	}
	for i, l := range lanes {
		for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
			inst.renderServerLane(l)
		}
	}

	sectionhead.New("Calls that cost").Send()
	shown := 0
	for i := len(sv.calls) - 1; i >= 0 && shown < serverCallsShown; i-- {
		call := &sv.calls[i]
		if !call.notable() {
			continue
		}
		shown++
		line, server := servedCallLine(call)
		for range c.HorizontalTop().KeepIter() {
			weak(call.at.Format("15:04:05"))
			c.Label(line).Wrap().Selectable(false).Send()
		}
		if server != "" {
			weak("    " + server)
		}
	}
	if shown == 0 {
		weak("None so far: no call read " + tokens(accountNoteTokens) + " tokens or more again, had a state given up for it, or waited for a place.")
	}
	if t.calls > 0 {
		c.Separator().Send()
		for range c.HoverText(tipServerCalls).KeepIter() {
			if c.Button(inst.ids.PrepareStr("server-calls"), atomsServerCalls).Kind(c.ButtonKindGhost).ReserveFrame().SendResp().HasPrimaryClicked() {
				inst.openPlay("the conversation's calls", playground.Launch{Sql: servedCallsSql(inst.conv.id), AutoRun: true, Endpoint: playground.EndpointIntrospection})
			}
		}
	}
}

// ownWanted says the conversation wants a state on lane now, by the model
// service's rule: a call of it runs, or its last answer is younger than
// llm.StateWantedFor.
func (inst *App) ownWanted(lane string) bool {
	now := inst.coord.laneNow()
	if now == "" {
		// No turn has chosen a lane yet: the conversation's is the near one.
		now = llm.RouteNear
	}
	if now != lane {
		return false
	}
	if inst.pending != nil {
		return true
	}
	calls := inst.server.calls
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].holdsState() && calls[i].lane == lane {
			return time.Since(calls[i].at) < llm.StateWantedFor
		}
	}
	return false
}

// renderServerLane is one lane: its model, whether its server is told
// names, its calls at once, its states, and who wants one now.
func (inst *App) renderServerLane(l laneRow) {
	states, source, others := int(l.info.states), l.info.statesSource, 0
	if live, ok := inst.server.liveLane(l.id); ok {
		states, source, others = int(live.States), live.Source, live.Wanted
	}
	named := l.info.header != ""
	line, n, over := laneUse(inst.ownWanted(l.id), inst.coord.runningSubrunsOn(l.id), others, states)
	// The verdict leads the lane's row, where a narrow pane does not cut it.
	for range c.HorizontalWrapped().KeepIter() {
		for rt := range c.RichTextLabel(l.id) {
			rt.Strong()
		}
		switch {
		case !named || states <= 0 || n == 0:
		case over > 0:
			badge.New(inst.ids.PrepareStr("over"), plural(over, "state")+" short").Tone(badge.ToneWarning).Variant(badge.VariantSoft).Size(badge.SizeSm).Send()
		default:
			badge.New(inst.ids.PrepareStr("fits"), "fits").Tone(badge.ToneSuccess).Variant(badge.VariantSoft).Size(badge.SizeSm).Send()
		}
		weak(l.info.model + " at " + l.info.host)
	}
	if !named {
		for range c.HoverText(tipLaneUnnamed).KeepIter() {
			c.Label(laneNamesLine(l.info)).Selectable(false).Send()
		}
		c.Label(laneStreamsLine(l.info)).Selectable(false).Send()
		return
	}
	c.Label(laneNamesLine(l.info)).Wrap().Selectable(false).Send()
	c.Label(laneStreamsLine(l.info)).Selectable(false).Send()
	c.Label(laneStatesLine(states, source)).Wrap().Selectable(false).Send()
	for range c.HoverText(tipLaneUse).KeepIter() {
		c.Label(line).Wrap().Selectable(false).Send()
	}
	if over > 0 {
		weak("The server gives a state up when a call arrives that it holds none for; that conversation reads its history again.")
	}
}
