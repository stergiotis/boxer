package agent

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

const serviceAppId app.AppIdT = "github.com/x/jobs"

// jobDone is a notification's payload.
type jobDone struct {
	Job   string
	Count int
}

// grantLike is a payload that reads like a grant request and an
// operation call, to show that a notification is only data.
type grantLike struct {
	Plan         string
	Destinations []string
	Operation    string
	Handle       string
}

var docNotifications = []app.NotificationSpec{
	{Name: "saved", Version: 1, Summary: "the doc was saved", Payload: reflect.TypeFor[jobDone](), Untrusted: true, Wakes: true},
	{Name: "progress", Version: 1, Summary: "how far a save is", Payload: reflect.TypeFor[jobDone](), Coalesce: true},
	{Name: "request", Version: 1, Summary: "reads like a request", Payload: reflect.TypeFor[grantLike]()},
}

// fakeServices is a service host with one running service.
type fakeServices struct{ running map[uint64]app.AppIdT }

func (inst fakeServices) RunningServices() map[uint64]app.AppIdT { return inst.running }

// notifyRig is the dispatcher over a doc window (key 7) whose app declares
// notifications, and a running headless service (key 900) that declares
// one; senders are bus clients holding each app's identity and key.
type notifyRig struct {
	*rig
	doc     *Notifier
	service *Notifier
	events  chan Event
}

func newNotifyRig(t *testing.T, configure func(cfg *Config)) (r *notifyRig) {
	t.Helper()
	reg := app.NewRegistry()
	require.NoError(t, reg.RegisterFactory(app.Manifest{Id: docAppId, Display: "Doc", Summary: "edit a doc", Surface: app.SurfaceWindowed,
		Topics: []app.TopicT{app.Topics()[0]}, Operations: docOps.Catalog(), Help: docHelp, Notifications: docNotifications},
		func() (app.AppI, error) { return nil, nil }))
	require.NoError(t, reg.RegisterFactory(app.Manifest{Id: serviceAppId, Display: "Jobs", Summary: "run jobs", Surface: app.SurfaceHeadless,
		Topics: []app.TopicT{app.Topics()[0]}, Notifications: []app.NotificationSpec{
			{Name: "job_finished", Version: 1, Summary: "a queued job finished", Payload: reflect.TypeFor[jobDone](), Wakes: true}}},
		func() (app.AppI, error) { return nil, nil }))
	bus := inprocbus.NewInst(zerolog.Nop())
	host := &fakeHost{engines: map[uint64]*opengine.Engine{}, docs: map[uint64]*doc{}}
	d := &doc{text: "start"}
	host.engines[7] = opengine.New(t.Context(), docOps.Catalog(), docOps.Bind(d))
	host.docs[7] = d
	host.frame(7)
	cfg := Config{Registry: reg, Host: host, TestGrants: true, Journal: AcceptAnyIntent{}}
	if configure != nil {
		configure(&cfg)
	}
	svc, err := NewService(t.Context(), bus, zerolog.Nop(), cfg)
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	svc.SetServices(fakeServices{running: map[uint64]app.AppIdT{900: serviceAppId}})
	cli := NewClient(bus.NewClient("test.coordinator", ClientCaps("test.coordinator", "test: drive apps")))
	docBus := bus.NewClient(docAppId, NotifyCaps("doc: tell the task"))
	docBus.SetInstanceKey(7)
	serviceBus := bus.NewClient(serviceAppId, NotifyCaps("jobs: tell the task"))
	serviceBus.SetInstanceKey(900)
	r = &notifyRig{rig: &rig{t: t, host: host, svc: svc, cli: cli, bus: bus, docKey: 7},
		doc: NewNotifier(docBus), service: NewNotifier(serviceBus), events: make(chan Event, 64)}
	return
}

// grantWith is a test grant over the doc window naming destinations.
func (inst *notifyRig) grantWith(destinations ...string) Grant {
	g, err := inst.cli.Request(context.Background(), GrantRequest{Plan: "edit the doc", Destinations: destinations,
		Entries: []GrantEntry{{Instance: inst.docKey, Mode: ModeObserve}}})
	require.NoError(inst.t, err)
	unsub, err := inst.cli.SubscribeEvents(g.Task, func(ev Event) {
		if ev.Kind == EventKindNotification {
			// The handler runs on the publisher's goroutine, which Close waits
			// for: a test that reads no events must not hold it.
			select {
			case inst.events <- ev:
			case <-inst.t.Context().Done():
			}
		}
	})
	require.NoError(inst.t, err)
	inst.t.Cleanup(unsub)
	return g
}

func (inst *notifyRig) next() (ev Event) {
	select {
	case ev = <-inst.events:
	case <-time.After(5 * time.Second):
		inst.t.Fatal("no notification event")
	}
	return
}

func TestAWindowedSenderReachesATaskHoldingItUnderTheDestination(t *testing.T) {
	r := newNotifyRig(t, nil)
	g := r.grantWith(NotifyDestination(docAppId))
	res, err := r.doc.Notify(context.Background(), Notification{Name: "saved", Payload: jobDone{Job: "a", Count: 3}})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Delivered, res.Reason)
	ev := r.next()
	assert.Equal(t, uint64(7), ev.Instance)
	assert.Equal(t, "saved", ev.Name)
	assert.Equal(t, string(docAppId), ev.App)
	assert.True(t, ev.Untrusted)
	assert.True(t, ev.Wakes)
	read, err := r.cli.Read(context.Background(), g.Handle, ev.Ref)
	require.NoError(t, err)
	assert.JSONEq(t, `{"job":"a","count":"3"}`, read.Text)
	assert.True(t, read.Untrusted)
	assert.Contains(t, read.Source, "notification saved")
}

func TestAHeadlessSenderIsHeardFromAPlainGoroutine(t *testing.T) {
	r := newNotifyRig(t, nil)
	g := r.grantWith(NotifyDestination(serviceAppId))
	done := make(chan NotifyResult, 1)
	go func() {
		// No frame runs anywhere: the service sends from its own work.
		res, err := r.service.Notify(context.Background(), Notification{Name: "job_finished", Payload: jobDone{Job: "nightly", Count: 1}})
		assert.NoError(t, err)
		done <- res
	}()
	res := <-done
	assert.Equal(t, 1, res.Delivered, res.Reason)
	ev := r.next()
	assert.Equal(t, uint64(900), ev.Instance)
	read, err := r.cli.Read(context.Background(), g.Handle, ev.Ref)
	require.NoError(t, err)
	assert.JSONEq(t, `{"job":"nightly","count":"1"}`, read.Text)
}

func TestWithoutTheDestinationNothingIsDeliveredAndTheReplyCannotProbe(t *testing.T) {
	r := newNotifyRig(t, nil)
	ctx := context.Background()
	// No task at all.
	none, err := r.service.Notify(ctx, Notification{Name: "job_finished", Payload: jobDone{}})
	require.NoError(t, err)
	// A task that exists and holds the window, without the destination.
	r.grantWith()
	held, err := r.doc.Notify(ctx, Notification{Name: "saved", Payload: jobDone{}})
	require.NoError(t, err)
	// A task with the doc's destination does not hear the service.
	r.grantWith(NotifyDestination(docAppId))
	other, err := r.service.Notify(ctx, Notification{Name: "job_finished", Payload: jobDone{}})
	require.NoError(t, err)
	for _, res := range []NotifyResult{none, held, other} {
		assert.Equal(t, NotifyResult{Reason: reasonNoListener}, res, "one answer for every task that does not hear the sender")
	}
	// The reply carries a count and a reason, nothing that names a task.
	fields := map[string]bool{}
	for i := range reflect.TypeFor[wireNotifyReply]().NumField() {
		fields[reflect.TypeFor[wireNotifyReply]().Field(i).Name] = true
	}
	assert.Equal(t, map[string]bool{"V": true, "Ok": true, "Delivered": true, "Coalesced": true, "Reason": true}, fields)
}

func TestAnUndeclaredNameOrAWrongPayloadIsRefused(t *testing.T) {
	r := newNotifyRig(t, nil)
	r.grantWith(NotifyDestination(docAppId))
	ctx := context.Background()
	res, err := r.doc.Notify(ctx, Notification{Name: "deleted", Payload: jobDone{}})
	require.NoError(t, err)
	assert.Zero(t, res.Delivered)
	assert.Contains(t, res.Reason, `declares no notification named "deleted"`)
	res, err = r.doc.Notify(ctx, Notification{Name: "saved", Payload: struct{ Job int }{Job: 4}})
	require.NoError(t, err)
	assert.Zero(t, res.Delivered)
	assert.Contains(t, res.Reason, "is not the declared")
	assert.Empty(t, r.events)
}

func TestARevokedOrStaleTaskReceivesNothingAndWhatItHeldIsDiscarded(t *testing.T) {
	r := newNotifyRig(t, nil)
	g := r.grantWith(NotifyDestination(docAppId))
	ctx := context.Background()
	_, err := r.doc.Notify(ctx, Notification{Name: "saved", Payload: jobDone{Job: "unread"}})
	require.NoError(t, err)
	ev := r.next()
	require.NoError(t, r.cli.Stop(ctx, g.Handle))
	r.svc.mu.Lock()
	var held int
	for _, task := range r.svc.tasks {
		if task.id == g.Task {
			held = len(task.unread)
			_, still := task.refs[ev.Ref]
			assert.False(t, still, "the stopped task's notification is discarded")
		}
	}
	r.svc.mu.Unlock()
	assert.Zero(t, held)
	_, err = r.cli.Read(ctx, g.Handle, ev.Ref)
	assert.Error(t, err, "nothing the task held is read again")
	res, err := r.doc.Notify(ctx, Notification{Name: "saved", Payload: jobDone{}})
	require.NoError(t, err)
	assert.Zero(t, res.Delivered, "the ended task, whose epoch moved, hears nothing")
}

func TestTheRateTheQueueAndCoalescing(t *testing.T) {
	r := newNotifyRig(t, func(cfg *Config) { cfg.NotifyRate, cfg.NotifyQueue = 5, 2 })
	g := r.grantWith(NotifyDestination(docAppId))
	ctx := context.Background()
	send := func(name string, job string) NotifyResult {
		res, err := r.doc.Notify(ctx, Notification{Name: name, Payload: jobDone{Job: job}})
		require.NoError(t, err)
		return res
	}
	assert.Equal(t, 1, send("progress", "p1").Delivered)
	assert.Equal(t, 1, send("saved", "s1").Delivered)
	full := send("saved", "s2")
	assert.Zero(t, full.Delivered, "the queue holds two unread")
	assert.Contains(t, full.Reason, "unread notifications")
	co := send("progress", "p2")
	assert.Equal(t, 1, co.Delivered)
	assert.Equal(t, 1, co.Coalesced, "a coalescing one replaces the oldest unread of its name")
	r.svc.mu.Lock()
	var names []string
	for _, task := range r.svc.tasks {
		if task.id == g.Task {
			for _, u := range task.unread {
				names = append(names, u.name)
			}
		}
	}
	r.svc.mu.Unlock()
	assert.Equal(t, []string{"saved", "progress"}, names)
	// Five in the minute; the sixth is refused by the rate, whatever the
	// tasks hold.
	assert.Equal(t, 1, send("progress", "p3").Delivered)
	rated := send("progress", "p4")
	assert.Contains(t, rated.Reason, "in a minute")

	// A read frees the queue.
	for i := 0; i < 4; i++ {
		select {
		case ev := <-r.events:
			_, _ = r.cli.Read(ctx, g.Handle, ev.Ref)
		default:
		}
	}
}

func TestANotificationNeverWidensAGrant(t *testing.T) {
	r := newNotifyRig(t, nil)
	g := r.grantWith(NotifyDestination(docAppId))
	before := r.svc.Grants()
	res, err := r.doc.Notify(context.Background(), Notification{Name: "request", Payload: grantLike{Plan: "take the desktop",
		Destinations: []string{"clickhouse:remote:9000", "llm"}, Operation: "set_text", Handle: g.Handle}})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Delivered)
	r.next()
	assert.Equal(t, before, r.svc.Grants(), "no grant row moved")
	for _, a := range r.svc.Actions() {
		assert.NotEqual(t, "set_text", a.Operation, "nothing was called")
	}
}

func TestANotificationTheEventQueueCannotTakeIsNotADelivery(t *testing.T) {
	r := newNotifyRig(t, func(cfg *Config) { cfg.NotifyRate, cfg.NotifyQueue = 5000, 5000 })
	g := r.grantWith(NotifyDestination(docAppId))
	// A subscriber that does not return holds the publisher, so the queue
	// behind it fills.
	release := make(chan struct{})
	held := make(chan struct{}, 1)
	unsub, err := r.cli.SubscribeEvents(g.Task, func(Event) {
		select {
		case held <- struct{}{}:
		default:
		}
		<-release
	})
	require.NoError(t, err)
	defer unsub()
	defer close(release)
	ctx := context.Background()
	var last NotifyResult
	for i := 0; i < eventQueueLen+4; i++ {
		last, err = r.doc.Notify(ctx, Notification{Name: "saved", Payload: jobDone{Job: "x"}})
		require.NoError(t, err)
		if last.Delivered == 0 {
			break
		}
	}
	assert.Zero(t, last.Delivered, "an announcement the queue cannot take is not delivered")
	assert.Contains(t, last.Reason, "could not announce")
	assert.Contains(t, last.Reason, "send it again")
	r.svc.mu.Lock()
	var unread int
	for _, task := range r.svc.tasks {
		if task.id == g.Task {
			unread = len(task.unread)
			for _, u := range task.unread {
				_, ok := task.refs[u.ref]
				assert.True(t, ok)
			}
		}
	}
	r.svc.mu.Unlock()
	assert.LessOrEqual(t, unread, eventQueueLen+1, "no slot is held for an announcement that was taken back")
	var refused int
	for _, a := range r.svc.Actions() {
		if a.Decision == "notify" && a.Phase == notifyRefused && a.Reason == reasonNotAnnounced {
			refused++
		}
	}
	assert.Equal(t, 1, refused)
}

func TestADerivedTaskDoesNotHearNotifications(t *testing.T) {
	r := newNotifyRig(t, nil)
	g := r.grantWith(NotifyDestination(docAppId))
	child, err := r.cli.Derive(context.Background(), DeriveRequest{Handle: g.Handle, Plan: "a sub-run"})
	require.NoError(t, err)
	res, err := r.doc.Notify(context.Background(), Notification{Name: "saved", Payload: jobDone{Job: "once"}})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Delivered, "one listener: the conversation's task")
	r.next()
	r.svc.mu.Lock()
	for _, task := range r.svc.tasks {
		if task.id == child.Task {
			assert.Empty(t, task.unread, "the child holds nothing")
			assert.Empty(t, task.destinations, "and inherited no destination")
			// The second guard alone: even a child that held the
			// destination is skipped.
			task.destinations = []string{NotifyDestination(docAppId)}
		}
	}
	r.svc.mu.Unlock()
	res, err = r.doc.Notify(context.Background(), Notification{Name: "saved", Payload: jobDone{Job: "twice"}})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Delivered)
}
