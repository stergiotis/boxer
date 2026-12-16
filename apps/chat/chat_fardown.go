package chat

import (
	"context"
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"
	"sync"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
)

// When the lane a conversation is on stops answering (ADR-0428 (proposed)
// §SD6). The window hears of it from the model service, says so under the
// bar and offers the migration. What happens unasked is the person's setting
// for far: nothing, or the harness migrates the conversation to near and
// starts the turn that was not answered again. It never migrates one from
// near to far, nor back to far: either sends content to a party nobody
// chose for it.

// farDownE is what a conversation does when far is down.
type farDownE string

const (
	farDownAsk     farDownE = "ask"
	farDownMigrate farDownE = "migrate"
	farDownStay    farDownE = "stay"
)

// FarDownSeed is the setting a new window starts with (ADR-0009 seed
// variable).
var FarDownSeed = env.NewString(env.Spec{
	Name:        "BOXER_CHAT_FAR_DOWN",
	Default:     string(farDownAsk),
	Description: "what a conversation in a new chat window does when the far lane is down (ADR-0428): ask offers to migrate it to near, migrate does so by itself where near may receive the content, stay says nothing; any other value is ask",
	Category:    env.CategoryE("boxer-chat"),
})

// farDownOf reads a setting; what it does not know is ask.
func farDownOf(s string) farDownE {
	switch v := farDownE(strings.TrimSpace(s)); v {
	case farDownMigrate, farDownStay:
		return v
	}
	return farDownAsk
}

// recorded is the setting as the run row keeps it: empty for the default.
func (inst farDownE) recorded() string {
	if inst == farDownAsk {
		return ""
	}
	return string(inst)
}

// setFarDown takes the person's setting; the next turn records it.
func (inst *coordinator) setFarDown(v farDownE) {
	inst.mu.Lock()
	inst.farDown = v
	inst.mu.Unlock()
}

// keepFarDown writes the setting to the run row when it is not the one the
// row has, so that a resume goes by what the person last chose. A store that
// refuses is asked again by the next turn.
func (inst *coordinator) keepFarDown(ctx context.Context, w *agentrun.Writer, v farDownE) {
	var s journalSettings
	if json.Unmarshal([]byte(w.Run().Settings), &s) != nil || s.FarDown == v.recorded() {
		return
	}
	s.FarDown = v.recorded()
	b, err := json.Marshal(s)
	if err != nil {
		return
	}
	_ = w.Update(ctx, func(r *agentrun.Run) { r.Settings = string(b) })
}

// laneWatch is what the window knows of the lanes' health beyond describe,
// and what it owes a turn the lane did not answer.
type laneWatch struct {
	mu sync.Mutex
	// heard are the latest events not taken yet, by lane, from the bus's
	// goroutine.
	heard map[string]llm.LaneHealth
	unsub func()

	// failed says the last turn ended on the lane's failure and nothing
	// was done about it yet, failedWoken that nobody had asked for that
	// turn, and described that describe answered since.
	failed      bool
	failedWoken bool
	described   bool
	// dismissed is the notice the person put away (laneNotice.key).
	dismissed string
	// pinBefore is the person's pin before the harness set its own.
	pinBefore string
	// ask is the question in the host's queue, when an unattended
	// conversation waits for the person.
	ask bgjob.Runner[askReply]
	fit laneFit
}

// laneFit is whether the history fits near, kept until what it was read
// from moves.
type laneFit struct {
	conversation string
	entries      uint32
	context      int32
	fits         bool
}

// forget drops what belongs to the conversation the window leaves.
func (inst *laneWatch) forget() {
	inst.failed, inst.failedWoken, inst.dismissed = false, false, ""
	inst.ask.Invalidate()
}

func (inst *App) startLaneWatch() {
	if inst.bus == nil {
		return
	}
	l := &inst.lanes
	unsub, err := llm.SubscribeLanes(inst.bus, func(e llm.LaneEvent) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.heard == nil {
			l.heard = map[string]llm.LaneHealth{}
		}
		l.heard[e.Lane] = e.Health
	})
	if err != nil {
		inst.log.Debug().Err(err).Msg("chat: no lane events; the lanes' health is what describe says")
		return
	}
	l.unsub = unsub
}

func (inst *App) stopLaneWatch() {
	if inst.lanes.unsub != nil {
		inst.lanes.unsub()
		inst.lanes.unsub = nil
	}
	inst.lanes.ask.Cancel()
}

// takeLaneEvents brings what the service said since the last frame to the
// window's and the conversation's copies.
func (inst *App) takeLaneEvents() {
	l := &inst.lanes
	l.mu.Lock()
	heard := l.heard
	l.heard = nil
	l.mu.Unlock()
	for lane, h := range heard {
		for i := range inst.model.Lanes {
			if inst.model.Lanes[i].Id == lane {
				inst.model.Lanes[i].Health = h
			}
		}
		if inst.coord != nil {
			inst.coord.setLaneHealth(lane, h)
		}
	}
}

// laneMayBeDown says a turn's error is one the lane's health counts.
func laneMayBeDown(err error) bool {
	var failed *llm.CallError
	return errors.As(err, &failed) && failed.SpeaksOfLane()
}

// laneOf is what is known of a lane.
func (inst *coordinator) laneOf(id string) laneInfo {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.lanes[id]
}

// downKey names an outage, so that putting its notice away holds for that
// outage and not for the next.
func downKey(lane string, h llm.LaneHealth) string {
	return "down:" + lane + ":" + strconv.FormatInt(h.Since.UnixNano(), 10)
}

// farDownMigrates says the harness would migrate the conversation to near
// now, without asking: the person's setting says so, far is down and is
// where the conversation is, and near answers, may receive the content
// without a question and holds the history.
func (inst *App) farDownMigrates() bool {
	if inst.farDown != farDownMigrate {
		return false
	}
	to, why, offered := inst.migrationOffer()
	if !offered || why != "" || to != llm.RouteNear || inst.coord.laneNow() != llm.RouteFar {
		return false
	}
	far, near := inst.coord.laneOf(llm.RouteFar), inst.coord.laneOf(llm.RouteNear)
	if far.health.State != llm.HealthDown || near.health.State == llm.HealthDown || inst.lanes.dismissed == downKey(llm.RouteFar, far.health) {
		return false
	}
	f := inst.coord.labelFacts()
	return near.admission(f.tier, f.confined) == llm.AdmissionFree && inst.fitsNear(near.context)
}

func (inst *App) fitsNear(size int32) bool {
	w := inst.coord.journalNow()
	if w == nil {
		return false
	}
	fit := &inst.lanes.fit
	if fit.conversation != inst.conv.id || fit.entries != w.Len() || fit.context != size {
		*fit = laneFit{conversation: inst.conv.id, entries: w.Len(), context: size,
			fits: inst.coord.forecastHistory(llm.RouteNear).prep != prepImpossible}
	}
	return fit.fits
}

// pinForFarDown sets the pin for the turn about to start when the harness is
// to migrate the conversation. The turn then migrates as under a pin of the
// person's, and the journal says which of them it was.
func (inst *App) pinForFarDown() {
	if inst.farDownMigrates() {
		inst.lanes.pinBefore = inst.lanePin
		inst.lanePin, inst.autoPin = llm.RouteNear, llm.RouteNear
	}
}

// syncFarDown does, once, what the setting says after a turn the lane did
// not answer: the turn starts again, on near, or the person is asked where
// nobody is at the window. It waits for the lane to be found down, and gives
// up when describe, asked after the failure, says it is not. A turn that had
// called tools is not started again by itself: near is not shown those calls
// and could make them a second time.
func (inst *App) syncFarDown() {
	inst.takeFarDownAnswer()
	l := &inst.lanes
	if !l.failed || inst.pending != nil || inst.coord == nil {
		return
	}
	if inst.coord.laneNow() != llm.RouteFar || inst.farDown == farDownStay {
		l.failed = false
		return
	}
	if inst.coord.laneOf(llm.RouteFar).health.State != llm.HealthDown {
		l.failed = !l.described
		return
	}
	if inst.editing != nil {
		return
	}
	l.failed = false
	if i := inst.conv.lastUser(); inst.farDownMigrates() && i >= 0 && inst.conv.entries[i].failed && toolCallsOfLastTurn(inst.coord) == 0 {
		inst.retryLast()
		return
	}
	if l.failedWoken || inst.coord.unattended() {
		inst.askFarDown()
	}
}

// unattended says the host granted the conversation's task with nobody
// there.
func (inst *coordinator) unattended() bool {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.grant.Unattended
}

// askFarDown puts the offer in the host's queue, once the person is not in
// this window: the bar says the same there. Not where near may not take the
// conversation, or does not answer either; the bar's panel says why.
func (inst *App) askFarDown() {
	coord := inst.coord
	to, why, offered := inst.migrationOffer()
	near, f := coord.laneOf(llm.RouteNear), coord.labelFacts()
	host := coord.ask.host
	if host == nil || !offered || why != "" || to != llm.RouteNear || near.health.State == llm.HealthDown ||
		near.admission(f.tier, f.confined) == llm.AdmissionRefused || !inst.fitsNear(near.context) {
		return
	}
	then := "near answers the turn that was not answered"
	if i := inst.conv.lastUser(); i < 0 || !inst.conv.entries[i].failed {
		then = "the turn stopped partway; your next message goes to near"
	}
	qs := []askQuestion{{Header: "Far is down", Question: downLine(llm.RouteFar, coord.laneOf(llm.RouteFar).health) + " Migrate this conversation to near?",
		Options: []askOption{{Label: "Migrate to near", Description: then}, {Label: "Stay on far", Description: "the conversation waits for your next message"}}}}
	via, focused := coord.hostAsk(attention.KindQuestion), inst.windowFocused.Load
	inst.lanes.ask.Start(nil, bgjob.Spec{Kind: "chat-far-down", Title: "far is down"}, func(ctx context.Context) (*askReply, error) {
		reply := make(chan askReply, 1)
		watchHost(ctx, host, qs, via, focused, reply)
		select {
		case r := <-reply:
			return &r, nil
		default:
			return nil, ctx.Err()
		}
	})
}

// takeFarDownAnswer does what the person chose in the queue, and takes the
// question back once it no longer stands: a turn runs, or far is not down.
func (inst *App) takeFarDownAnswer() {
	l := &inst.lanes
	if r, _, ok := l.ask.TakeResult(); ok {
		if r == nil || inst.pending != nil || r.Skipped || len(r.Answers) == 0 || len(r.Answers[0].Chosen) == 0 {
			return
		}
		if r.Answers[0].Chosen[0].Label != "Migrate to near" {
			l.dismissed = downKey(llm.RouteFar, inst.coord.laneOf(llm.RouteFar).health)
			return
		}
		inst.migrate(llm.RouteNear)
		inst.retryLast()
		return
	}
	if !l.ask.Running() {
		return
	}
	if inst.pending != nil || inst.coord == nil || inst.laneAhead() != llm.RouteFar || inst.coord.laneOf(llm.RouteFar).health.State != llm.HealthDown {
		l.ask.Invalidate()
	}
}

// lastMigrationOf is a run's latest migration that was made, nil for none.
func lastMigrationOf(entries []agentrun.Entry) (last *migration) {
	for _, e := range entries {
		if m, stayed, ok := migrationOf(e); ok && !stayed {
			last = &m
		}
	}
	return
}

// settingPinned says the latest lane choice a run records was the harness's,
// under the person's setting.
func settingPinned(entries []agentrun.Entry) bool {
	for i := len(entries) - 1; i >= 0; i-- {
		if _, stayed, ok := migrationOf(entries[i]); ok && stayed {
			return false
		}
		if r := entries[i].Request; entries[i].Kind == agentrun.KindRequest && r != nil && r.RouteBy != "" {
			return r.RouteBy == laneBySetting
		}
	}
	return false
}

// laneNotice is what the bar says of the lanes' health: the text, the lane
// it offers to migrate to, the words of the two buttons, and the key that
// putting it away is remembered under.
type laneNotice struct {
	key     string
	text    string
	to      string
	act     string
	dismiss string
	warning bool
}

// laneNoticeNow is the notice to show, if any.
func (inst *App) laneNoticeNow() (n laneNotice, show bool) {
	to, why, offered := inst.migrationOffer()
	if !offered || why != "" {
		return
	}
	on := inst.laneAhead()
	h := inst.coord.laneOf(on).health
	if h.State == llm.HealthDown {
		if on == llm.RouteFar && inst.farDown == farDownStay {
			return
		}
		n = laneNotice{key: downKey(on, h), text: downLine(on, h), to: to, act: "Migrate to " + to + "…", dismiss: "Not now", warning: true}
		if inst.farDownMigrates() {
			n.text += " Your next message migrates this conversation to near."
			n.act, n.dismiss = "", "Stay on far"
		}
		return n, n.key != inst.lanes.dismissed
	}
	m := inst.conv.migrated
	if m == nil || m.To != on || m.From != to || m.Health != llm.HealthDown.String() {
		return
	}
	n = laneNotice{key: "back:" + to, to: to, act: "Migrate back to " + to + "…", dismiss: "Stay on " + on}
	switch inst.coord.laneOf(to).health.State {
	case llm.HealthOk:
		n.text = capitalised(to) + " answers again."
	case llm.HealthDegraded:
		// No message has been answered yet: the service's word for a lane
		// whose endpoint alone is back.
		n.text = capitalised(to) + " may be answering again."
	default:
		return laneNotice{}, false
	}
	return n, n.key != inst.lanes.dismissed
}

// downLine says a lane is down, why and since when.
func downLine(lane string, h llm.LaneHealth) (s string) {
	s = capitalised(lane) + " is not answering"
	if !h.Since.IsZero() {
		s += " since " + h.Since.Local().Format("15:04")
	}
	if h.Reason != "" {
		s += ": " + h.Reason
	}
	return s + "."
}

func capitalised(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
