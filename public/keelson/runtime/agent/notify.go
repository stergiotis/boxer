package agent

import (
	"context"
	"reflect"
	"strconv"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opjson"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// Notifications (ADR-0411, proposed): an app tells the tasks that hold it
// something nobody asked for. The app declares each notification on its
// manifest (app.NotificationSpec) and sends it on SubjectNotify from any
// goroutine. The host checks the sender by the identity the bus stamps,
// decodes the payload against the declared type, and delivers it only to
// the live tasks whose grant names the destination notify:<app id> — and,
// for a windowed sender, hold its instance as an entry. The content is kept
// as a result reference of each such task and announced on the task's
// event subject without content; the coordinator reads it through read,
// which applies the labels, budgets and untrusted marking every read does.
// A notification carries no call, destination or reference the
// coordinator could pass on, so it cannot widen a grant.

// SubjectNotify is where an app sends a notification.
const SubjectNotify = SubjectPrefix + "notify"

// NotifyDestinationPrefix precedes the app id in the grant destination that
// admits an app's notifications to a task.
const NotifyDestinationPrefix = "notify:"

// NotifyDestination is the destination that admits id's notifications.
func NotifyDestination(id app.AppIdT) string { return NotifyDestinationPrefix + string(id) }

// EventKindNotification is the task event that announces a notification.
const EventKindNotification = "notification"

// NotifyCaps is what an app declares in Manifest.Caps to send
// notifications, and nothing else of the agent services.
func NotifyCaps(reason string) (caps []app.SubjectFilter) {
	return []app.SubjectFilter{{Pattern: SubjectNotify, Direction: app.CapDirectionPub, Reason: reason}}
}

// The host's bounds on unsolicited input (ADR-0411 §SD4): starting values,
// to be set by measurement.
var (
	NotifyRateEnv = env.NewInt(env.Spec{
		Name:        "BOXER_AGENT_NOTIFY_RATE",
		Default:     "30",
		Description: "how many notifications one app instance may send a minute before the host refuses the rest (ADR-0411); every decision is an action row",
		Category:    env.CategoryDev,
	})
	NotifyQueueEnv = env.NewInt(env.Spec{
		Name:        "BOXER_AGENT_NOTIFY_QUEUE",
		Default:     "16",
		Description: "how many unread notifications the host holds for one agent task; past it a coalescing notification replaces the oldest of its name and any other is refused (ADR-0411)",
		Category:    env.CategoryDev,
	})
)

// ServicesI lists the headless apps a service host runs (ADR-0352): the
// running instance's key and its app. *servicehost.Inst implements it.
type ServicesI interface {
	RunningServices() (running map[uint64]app.AppIdT)
}

// SetServices tells the dispatcher which services run, so a task whose
// grant names notify:<service> hears from the service's instance. A
// service host starts after the dispatcher, hence a setter.
func (inst *Service) SetServices(s ServicesI) {
	inst.services.Store(&servicesRef{s: s})
}

type servicesRef struct{ s ServicesI }

// The notification phases the action record writes.
const (
	notifyDelivered = "delivered"
	notifyCoalesced = "coalesced"
	notifyRefused   = "refused"
)

// reasonNoListener is the one refusal a sender reads for every case of a
// task that does not hear it: none exists, none names the destination, or
// none holds the window. A sender cannot tell them apart, so it cannot use
// the reply to learn which tasks exist (ADR-0411 §SD3).
const reasonNoListener = "no task hears this app's notifications"

// reasonNotAnnounced is a delivery the dispatcher's event queue could not
// take: nothing was delivered, and the sender may send again.
const reasonNotAnnounced = "the host could not announce the notification now"

// wireNotify is a notification as a sender sends it.
type wireNotify struct {
	V    uint8  `json:"v"`
	Name string `json:"name"`
	// Payload is CBOR of the spec's payload type.
	Payload []byte `json:"payload"`
	// Tier and Confined are the sender's declaration of the content's label
	// (ADR-0311): the floor, which a window's own label raises.
	Tier     uint8 `json:"tier,omitempty"`
	Confined bool  `json:"confined,omitempty"`
}

// wireNotifyReply is the sender's answer: how many tasks received the
// notification, how many of those it replaced an unread one in, and why
// none did. It names no task.
type wireNotifyReply struct {
	V         uint8  `json:"v"`
	Ok        bool   `json:"ok"`
	Delivered int    `json:"delivered,omitempty"`
	Coalesced int    `json:"coalesced,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// NotifyResult is what the host made of one notification: Delivered tasks
// received it, Coalesced of them had it replace an older unread one, and
// Reason says why it reached none. Nothing in it names a task.
type NotifyResult struct {
	Delivered int
	Coalesced int
	Reason    string
}

// Notification is what a sender hands Notify: the declared name, a value
// of the declared payload type, and the content's label.
type Notification struct {
	Name     string
	Payload  any
	Tier     uint8
	Confined bool
}

// Notifier sends notifications for the app whose bus it holds.
type Notifier struct {
	bus     app.BusI
	Timeout time.Duration
}

// NewNotifier wraps bus, which holds NotifyCaps.
func NewNotifier(bus app.BusI) (inst *Notifier) { return &Notifier{bus: bus} }

// Notify sends one notification. A refusal is in the result's Reason, not
// an error; an error is a transport failure or a payload that does not
// encode.
func (inst *Notifier) Notify(ctx context.Context, n Notification) (res NotifyResult, err error) {
	payload, err := buscodec.Encode(n.Payload)
	if err != nil {
		return res, eh.Errorf("agent: encode the notification's payload: %w", err)
	}
	req, err := buscodec.Encode(wireNotify{V: wireVersion, Name: n.Name, Payload: payload, Tier: n.Tier, Confined: n.Confined})
	if err != nil {
		return res, eh.Errorf("agent: encode the notification: %w", err)
	}
	wait := inst.Timeout
	if wait <= 0 {
		wait = DefaultTimeout
	}
	raw, err := app.RequestWithin(ctx, inst.bus, wait, SubjectNotify, req)
	if err != nil {
		return res, eh.Errorf("agent: notify: %w", err)
	}
	rep, err := decode[wireNotifyReply](raw)
	if err != nil {
		return
	}
	res = NotifyResult{Delivered: rep.Delivered, Coalesced: rep.Coalesced, Reason: rep.Reason}
	return
}

// unreadNote is a notification a task holds that its coordinator has not
// read.
type unreadNote struct {
	ref      string
	instance uint64
	name     string
}

// notifyRate counts each sender instance's notifications over the last
// minute.
type notifyRate struct {
	mu   sync.Mutex
	sent map[notifySender][]time.Time
}

type notifySender struct {
	app      app.AppIdT
	instance uint64
}

// admit says the sender may send one more now, counting it if so.
func (inst *notifyRate) admit(s notifySender, limit int, now time.Time) (ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.sent == nil {
		inst.sent = map[notifySender][]time.Time{}
	}
	kept := inst.sent[s][:0]
	for _, t := range inst.sent[s] {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	if len(kept) >= limit {
		inst.sent[s] = kept
		return false
	}
	inst.sent[s] = append(kept, now)
	return true
}

func (inst *Service) notifyRateLimit() int {
	if inst.cfg.NotifyRate > 0 {
		return inst.cfg.NotifyRate
	}
	return int(max(NotifyRateEnv.Get(), 1))
}

func (inst *Service) notifyQueueLimit() int {
	if inst.cfg.NotifyQueue > 0 {
		return inst.cfg.NotifyQueue
	}
	return int(max(NotifyQueueEnv.Get(), 1))
}

// senderLive says the sender's instance is live, and whether it is a
// window, with the window's label.
func (inst *Service) senderLive(sender app.AppIdT, key uint64) (live bool, windowed bool, confined bool) {
	if inst.cfg.Host != nil {
		if info, ok := inst.openInstance(key); ok && info.App == sender {
			return true, true, info.Confined
		}
	}
	src := inst.cfg.Services
	if ref := inst.services.Load(); ref != nil && ref.s != nil {
		src = ref.s
	}
	if src != nil {
		if id, ok := src.RunningServices()[key]; ok && id == sender {
			return true, false, false
		}
	}
	return
}

// notify takes one notification from an app.
func (inst *Service) notify(msg *app.Msg) (rep wireNotifyReply) {
	rep.V = wireVersion
	req, err := decode[wireNotify](msg.Payload)
	if err != nil {
		rep.Reason = "a malformed notification: " + err.Error()
		return
	}
	sender := notifySender{app: msg.Sender, instance: msg.SenderInstance}
	refuse := func(reason string) wireNotifyReply {
		inst.recordNotify(nil, sender, req.Name, "", notifyRefused, reason)
		rep.Reason = reason
		return rep
	}
	// The sender's own faults first, and the rate, which is the sender's
	// alone: none of them depends on which tasks exist.
	m, known := inst.cfg.Registry.LookupManifest(msg.Sender)
	if !known {
		return refuse("the sender is not a registered app")
	}
	spec, declared := m.Notification(req.Name)
	if !declared {
		return refuse("the app declares no notification named " + strconv.Quote(req.Name))
	}
	ptr := reflect.New(spec.Payload)
	if err = buscodec.Default().Decode(req.Payload, ptr.Interface()); err != nil {
		return refuse("the payload is not the declared " + spec.Payload.String() + ": " + err.Error())
	}
	data, err := buscodec.Encode(ptr.Elem().Interface())
	if err != nil {
		return refuse("the payload does not encode: " + err.Error())
	}
	live, windowed, windowConfined := inst.senderLive(msg.Sender, msg.SenderInstance)
	if !live {
		return refuse(reasonNoListener)
	}
	if !inst.notifyRates.admit(sender, inst.notifyRateLimit(), time.Now()) {
		return refuse("this instance sent more than " + strconv.Itoa(inst.notifyRateLimit()) + " notifications in a minute")
	}
	confined := req.Confined || windowConfined
	destination := NotifyDestination(msg.Sender)
	queueLimit := inst.notifyQueueLimit()
	var evs []wireEvent
	type decided struct {
		t      *task
		ref    string
		phase  string
		reason string
	}
	var decisions []decided
	inst.mu.Lock()
	for _, t := range inst.tasks {
		// A derived task never hears notifications: its conversation's task
		// does (ADR-0412 §SD4). Kept apart from derive's dropping of the
		// destinations, so either guard alone holds.
		if t.revoked != "" || t.parent != nil || !containsString(t.destinations, destination) {
			continue
		}
		if windowed && t.entries[msg.SenderInstance] == nil {
			continue
		}
		phase := notifyDelivered
		if len(t.unread) >= queueLimit {
			if !spec.Coalesce || !t.dropOldestUnread(msg.SenderInstance, req.Name) {
				decisions = append(decisions, decided{t: t, phase: notifyRefused, reason: "the task holds " + strconv.Itoa(queueLimit) + " unread notifications"})
				if rep.Reason == "" {
					rep.Reason = "a task that hears this app holds as many unread notifications as it may"
				}
				continue
			}
			phase = notifyCoalesced
			rep.Coalesced++
		}
		ref := "n" + randomHex(8)
		t.refs[ref] = &resultRef{instance: msg.SenderInstance, typ: spec.Payload, data: data, confined: confined, untrusted: spec.Untrusted,
			tier: agentrun.TierE(req.Tier), source: string(msg.Sender) + " · notification " + req.Name, notification: true}
		t.unread = append(t.unread, unreadNote{ref: ref, instance: msg.SenderInstance, name: req.Name})
		rep.Delivered++
		evs = append(evs, wireEvent{actor: t.actor, V: wireVersion, Task: t.id, Instance: msg.SenderInstance, Kind: EventKindNotification, App: string(msg.Sender),
			Name: req.Name, Ref: ref, Tier: req.Tier, Confined: confined, Untrusted: spec.Untrusted, Coalesce: spec.Coalesce, Wakes: spec.Wakes})
		decisions = append(decisions, decided{t: t, ref: ref, phase: phase})
	}
	inst.mu.Unlock()
	// An announcement the event queue cannot take is not a delivery: the
	// coordinator would never read it, and its unread slot would hold the
	// task's queue until the epoch moved. It is taken back, recorded as
	// refused, and the sender is told it may send again.
	dropped := map[string]bool{}
	for _, ev := range evs {
		select {
		case inst.events <- ev:
		default:
			dropped[ev.Ref] = true
			inst.log.Warn().Str("task", ev.Task).Msg("agent: event queue full; a notification was not announced and is taken back")
		}
	}
	if len(dropped) > 0 {
		inst.mu.Lock()
		for i, d := range decisions {
			if d.ref == "" || !dropped[d.ref] {
				continue
			}
			delete(d.t.refs, d.ref)
			d.t.readNotification(d.ref)
			rep.Delivered--
			if d.phase == notifyCoalesced {
				rep.Coalesced--
			}
			decisions[i].phase, decisions[i].reason = notifyRefused, reasonNotAnnounced
		}
		inst.mu.Unlock()
		if rep.Delivered == 0 && rep.Reason == "" {
			rep.Reason = reasonNotAnnounced + "; send it again"
		}
	}
	for _, d := range decisions {
		inst.recordNotify(d.t, sender, req.Name, d.ref, d.phase, d.reason)
	}
	switch {
	case rep.Delivered > 0:
		rep.Ok, rep.Reason = true, ""
	case rep.Reason == "":
		rep.Reason = reasonNoListener
		inst.recordNotify(nil, sender, req.Name, "", notifyRefused, reasonNoListener)
	}
	return
}

// dropOldestUnread removes the oldest unread notification of name from
// instance, for a coalescing one to take its place. The caller holds mu.
func (inst *task) dropOldestUnread(instance uint64, name string) (dropped bool) {
	for i, u := range inst.unread {
		if u.instance == instance && u.name == name {
			delete(inst.refs, u.ref)
			inst.unread = append(inst.unread[:i], inst.unread[i+1:]...)
			return true
		}
	}
	return false
}

// readNotification marks a notification read: it leaves the task's
// unread queue. The caller holds mu.
func (inst *task) readNotification(ref string) {
	for i, u := range inst.unread {
		if u.ref == ref {
			inst.unread = append(inst.unread[:i], inst.unread[i+1:]...)
			return
		}
	}
}

// discardNotifications drops what the task holds: at the end of a task its
// epoch moves, and nothing it held is read again. The caller holds mu.
func (inst *task) discardNotifications() {
	for _, u := range inst.unread {
		delete(inst.refs, u.ref)
	}
	inst.unread = nil
}

// recordNotify writes one notification decision as an action row
// (ADR-0411 §SD4): the sender as the app, the notification's name as the
// operation, decision notify.
func (inst *Service) recordNotify(t *task, sender notifySender, name string, ref string, phase string, reason string) {
	r := ActionRecord{At: time.Now(), Key: ref, Instance: sender.instance, App: sender.app, Operation: name, Effect: "notify",
		Decision: "notify", Phase: phase, Reason: reason}
	if t != nil {
		inst.mu.Lock()
		r.Task, r.Actor, r.ActorInstance, r.Test = t.id, t.actor, t.actorInstance, t.test
		r.Epoch, r.Conversation = t.epoch, t.conversation
		inst.mu.Unlock()
	}
	inst.keepRecord(r, "")
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// wireNotificationsOf is the app's declared notifications as describe
// lists them.
func wireNotificationsOf(m app.Manifest) (out []wireNotification) {
	for _, n := range m.Notifications {
		w := wireNotification{Name: n.Name, Summary: n.Summary, Untrusted: n.Untrusted, Wakes: n.Wakes, Destination: NotifyDestination(m.Id)}
		if schema, err := opjson.Schema(n.Payload); err == nil {
			w.Payload = string(schema)
		}
		out = append(out, w)
	}
	return
}
