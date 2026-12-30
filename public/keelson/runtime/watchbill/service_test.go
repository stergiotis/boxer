package watchbill

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/watchbillreply"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/watchbillrequest"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// serviceFixture is a worker serving runtime.watchbill.job.* on an in-proc bus,
// with a handler that blocks until released, and a client with
// ClientCaps and nothing else.
type serviceFixture struct {
	bus     *inprocbus.Inst
	store   *MemStore
	w       *Worker
	client  *Client
	release chan struct{}
	fail    chan struct{}
}

func newServiceFixture(t *testing.T) (f *serviceFixture) {
	t.Helper()
	f = &serviceFixture{bus: inprocbus.NewInst(zerolog.Nop()), store: NewMemStore(), release: make(chan struct{}), fail: make(chan struct{})}
	reg := NewRegistry()
	require.NoError(t, reg.Register(HandlerFunc{KindName: "svc.kind", RunFunc: func(ctx context.Context, job watchbillstore.Job, h task.HandleI) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.release:
			return nil
		case <-f.fail:
			return errors.New("handler failed on purpose")
		}
	}}))
	var err error
	f.w, err = New(Config{
		Store: f.store, Handlers: reg, RunId: "run-svc", Bus: f.bus.NewClient(WorkerAppId, WorkerCaps()),
		Poll: time.Hour, Keep: time.Hour, AbandonAfter: time.Minute,
	})
	require.NoError(t, err)
	require.NoError(t, f.w.Start(context.Background()))
	t.Cleanup(f.w.Stop)
	f.client = NewClient(f.bus.NewClient("apps/consumer", ClientCapsFor("svc.kind")))
	return
}

func (f *serviceFixture) state(t *testing.T, id string) (state string) {
	t.Helper()
	j, found, err := f.store.Get(context.Background(), id)
	require.NoError(t, err)
	require.True(t, found)
	return j.State
}

func (f *serviceFixture) eventually(t *testing.T, id string, state string) {
	t.Helper()
	require.Eventually(t, func() bool { return f.state(t, id) == state }, 2*time.Second, 5*time.Millisecond, "job %s should reach %s", id, state)
}

// An app with ClientCapsFor and no store handle enqueues, and the worker
// claims within the wake rather than the poll; the row it gets back is
// attributed to the sender (ADR-0234 §SD1).
func TestClientEnqueueIsAttributedAndWakesTheWorker(t *testing.T) {
	f := newServiceFixture(t)
	job, err := f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Subject: "row-1", Queue: "bulk", Priority: 3, MaxAttempts: 2, Backoff: watchbillstore.BackoffLinear, BackoffBase: time.Second})
	require.NoError(t, err)
	assert.NotEmpty(t, job.ID)
	assert.Equal(t, "apps/consumer", job.OwnerAppId)
	assert.Equal(t, "run-svc", job.RequesterRun)
	assert.Equal(t, "bulk", job.Queue)
	assert.EqualValues(t, 3, job.Priority)
	assert.EqualValues(t, 2, job.MaxAttempts)
	assert.Equal(t, watchbillstore.BackoffLinear, job.Backoff)
	f.eventually(t, job.ID, watchbillstore.StateRunning)

	got, found, err := f.client.Get(t.Context(), job.ID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, watchbillstore.StateRunning, got.State)
	assert.Equal(t, "run-svc", got.WorkerRun)

	close(f.release)
	f.eventually(t, job.ID, watchbillstore.StateSucceeded)
}

// A cancel of a queued job lands at once; one on a running job is marked
// and honoured within the wake the service rings; a retry of a discarded
// job re-queues it with the sender in the event note.
func TestClientCancelAndRetry(t *testing.T) {
	f := newServiceFixture(t)
	later := time.Now().Add(time.Hour)
	queued, err := f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", RunAfter: later})
	require.NoError(t, err)
	ok, err := f.client.Cancel(t.Context(), queued.ID, "not needed")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, watchbillstore.StateCancelled, f.state(t, queued.ID))
	ok, err = f.client.Cancel(t.Context(), queued.ID, "again")
	require.NoError(t, err)
	assert.False(t, ok, "a second cancel does not apply")
	evs := f.store.Events(queued.ID)
	require.Len(t, evs, 1)
	assert.Equal(t, "asked by apps/consumer: not needed", evs[0].Event.Note)

	running, err := f.client.Enqueue(t.Context(), Request{Kind: "svc.kind"})
	require.NoError(t, err)
	f.eventually(t, running.ID, watchbillstore.StateRunning)
	ok, err = f.client.Cancel(t.Context(), running.ID, "")
	require.NoError(t, err)
	assert.True(t, ok)
	f.eventually(t, running.ID, watchbillstore.StateCancelled)

	ok, err = f.client.Retry(t.Context(), running.ID, "once more")
	require.NoError(t, err)
	assert.True(t, ok)
	f.eventually(t, running.ID, watchbillstore.StateRunning)
	close(f.release)
	f.eventually(t, running.ID, watchbillstore.StateSucceeded)
	assert.Equal(t, []string{"running", "cancel", "cancelled", "queued", "running", "succeeded"}, states(f.store.Events(running.ID)))

	ok, err = f.client.Retry(t.Context(), "no-such-job", "")
	require.NoError(t, err)
	assert.False(t, ok)
	_, found, err := f.client.Get(t.Context(), "no-such-job")
	require.NoError(t, err)
	assert.False(t, found)
}

// The list verb filters by state and kind and honours the limit; an admin
// client sees every kind while a kind-scoped client sees only its declared kinds.
func TestClientList(t *testing.T) {
	f := newServiceFixture(t)
	later := time.Now().Add(time.Hour)
	for i := 0; i < 3; i++ {
		_, err := f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", RunAfter: later})
		require.NoError(t, err)
	}
	require.NoError(t, f.store.Enqueue(context.Background(), watchbillstore.Job{ID: "other", Kind: "other.kind", State: watchbillstore.StateDiscarded, Queue: "default"}))

	// Kind-scoped consumer sees only svc.kind rows.
	mine, err := f.client.List(t.Context(), nil, nil, 0)
	require.NoError(t, err)
	assert.Len(t, mine, 3)

	// Admin client sees all kinds.
	admin := NewClient(f.bus.NewClient("apps/admin", AdminCaps()))
	all, err := admin.List(t.Context(), nil, nil, 0)
	require.NoError(t, err)
	assert.Len(t, all, 4)
	queued, err := admin.List(t.Context(), []string{watchbillstore.StateQueued}, nil, 0)
	require.NoError(t, err)
	assert.Len(t, queued, 3)
	two, err := f.client.List(t.Context(), nil, []string{"svc.kind"}, 2)
	require.NoError(t, err)
	assert.Len(t, two, 2)
	other, err := admin.List(t.Context(), []string{watchbillstore.StateDiscarded}, []string{"other.kind"}, 0)
	require.NoError(t, err)
	require.Len(t, other, 1)
	assert.Equal(t, "other", other[0].ID)
}

// A client without ClientCapsFor is refused by the bus before the worker
// hears anything; a payload whose op disagrees with its subject, or an
// unknown backoff class, is refused with a reason rather than dropped.
func TestServiceRefusals(t *testing.T) {
	f := newServiceFixture(t)
	bare := NewClient(f.bus.NewClient("apps/bare", nil))
	_, err := bare.Enqueue(t.Context(), Request{Kind: "svc.kind"})
	require.Error(t, err)
	assert.ErrorIs(t, err, inprocbus.ErrPermissionViolation)

	raw := f.bus.NewClient("apps/raw", ClientCapsFor("svc.kind"))
	payload, err := buscodec.Encode(watchbillrequest.WatchbillRequest{Op: watchbillrequest.OpCancel, Id: "x"})
	require.NoError(t, err)
	b, err := raw.Request(t.Context(), SubjectJob(watchbillrequest.OpGet), payload)
	require.NoError(t, err)
	r, err := buscodec.Decode[watchbillreply.WatchbillReply](b)
	require.NoError(t, err)
	assert.False(t, r.Ok)
	assert.Contains(t, r.Reason, "disagree")

	_, err = f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Backoff: "fibonacci"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "backoff")
	_, err = f.client.Enqueue(t.Context(), Request{})
	require.Error(t, err)
}

// Kind-prefix capabilities isolate unrelated apps while letting collaborating
// apps share a declared kind namespace across enqueue, get, list, cancel, and retry.
func TestKindIsolationEnforcedAcrossAllVerbs(t *testing.T) {
	f := newServiceFixture(t)
	later := time.Now().Add(time.Hour)

	mailA := NewClient(f.bus.NewClient("apps/mail", ClientCapsFor("mail.")))
	mailB := NewClient(f.bus.NewClient("apps/mailsync", ClientCapsFor("mail.")))
	other := NewClient(f.bus.NewClient("apps/other", ClientCapsFor("other.")))
	unscoped := NewClient(f.bus.NewClient("apps/unscoped", ClientCapsFor()))

	// Collaborating apps sharing "mail." can enqueue, inspect, list, cancel, and retry each other's mail.* jobs.
	job, err := mailA.Enqueue(t.Context(), Request{Kind: "mail.sync", Subject: "acct-1", RunAfter: later})
	require.NoError(t, err)
	got, found, err := mailB.Get(t.Context(), job.ID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "mail.sync", got.Kind)

	// Unrelated app cannot enqueue into mail.*, nor get, list, cancel, or retry the mail job.
	_, err = other.Enqueue(t.Context(), Request{Kind: "mail.sync", RunAfter: later})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not authorised")

	_, _, err = other.Get(t.Context(), job.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not authorised")
	assert.NotContains(t, err.Error(), "mail.sync", "refused get must not leak the job's kind")

	_, err = other.List(t.Context(), nil, []string{"mail.sync"}, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not authorised")

	listed, err := other.List(t.Context(), nil, nil, 0)
	require.NoError(t, err)
	assert.Empty(t, listed, "unfiltered list excludes kinds the sender is not authorised for")

	_, err = other.Cancel(t.Context(), job.ID, "hijack")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not authorised")
	assert.NotContains(t, err.Error(), "mail.sync", "refused cancel must not leak the job's kind")
	assert.Equal(t, watchbillstore.StateQueued, f.state(t, job.ID), "refused cancel must not mutate job")

	// Collaborator cancels the job, then unrelated app cannot retry it.
	ok, err := mailB.Cancel(t.Context(), job.ID, "legit")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, watchbillstore.StateCancelled, f.state(t, job.ID))

	_, err = other.Retry(t.Context(), job.ID, "hijack")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not authorised")
	assert.NotContains(t, err.Error(), "mail.sync", "refused retry must not leak the job's kind")
	assert.Equal(t, watchbillstore.StateCancelled, f.state(t, job.ID), "refused retry must not mutate job")

	// Empty ClientCapsFor() grants no kind access (fail-closed), and SubjectKindPattern("") is empty.
	assert.Empty(t, SubjectKindPattern(""))
	_, err = unscoped.Enqueue(t.Context(), Request{Kind: "mail.sync", RunAfter: later})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not authorised")
}

// keelson('watchbill_worker') is one row for this process's worker: what
// it drains, what it holds, whether it serves and sweeps.
func TestWorkerIntrospectionTable(t *testing.T) {
	f := newServiceFixture(t)
	job, err := f.client.Enqueue(t.Context(), Request{Kind: "svc.kind"})
	require.NoError(t, err)
	f.eventually(t, job.ID, watchbillstore.StateRunning)

	s := f.w.Status()
	assert.Equal(t, "run-svc", s.RunId)
	assert.Equal(t, []string{"svc.kind"}, s.Kinds)
	assert.Equal(t, []string{job.ID}, s.Running)
	assert.True(t, s.Serving)
	assert.False(t, s.Sweeping)
	assert.NotZero(t, s.Ticks)

	reg := introspect.NewRegistry()
	require.NoError(t, RegisterIntrospect(reg, IntrospectDeps{Lister: f.store, Status: f.w}))
	p, ok := reg.Lookup("watchbill_worker")
	require.True(t, ok)
	rec, err := p.Snapshot(t.Context(), introspect.Projection{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, rec.NumRows())
	rec.Release()

	empty := introspect.NewRegistry()
	require.NoError(t, RegisterIntrospect(empty, IntrospectDeps{}))
	p, ok = empty.Lookup("watchbill_worker")
	require.True(t, ok)
	rec, err = p.Snapshot(t.Context(), introspect.Projection{})
	require.NoError(t, err)
	assert.EqualValues(t, 0, rec.NumRows())
	rec.Release()
	close(f.release)
}

// The store's list filter, on the memory double: every empty field
// matches, and each set field narrows.
func TestMemStoreList(t *testing.T) {
	store := NewMemStore()
	ctx := context.Background()
	require.NoError(t, store.Enqueue(ctx, watchbillstore.Job{ID: "a", Kind: "k1", Queue: "q1", State: watchbillstore.StateQueued, OwnerAppId: "app.x"}))
	require.NoError(t, store.Enqueue(ctx, watchbillstore.Job{ID: "b", Kind: "k2", Queue: "q1", State: watchbillstore.StateRunning, OwnerAppId: "app.y"}))
	require.NoError(t, store.Enqueue(ctx, watchbillstore.Job{ID: "c", Kind: "k1", Queue: "q2", State: watchbillstore.StateDiscarded, OwnerAppId: "app.x"}))
	ids := func(jobs []watchbillstore.Job) (out []string) {
		for _, j := range jobs {
			out = append(out, j.ID)
		}
		return
	}
	all, err := store.List(ctx, watchbillstore.ListFilter{}, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"c", "b", "a"}, ids(all), "newest first")
	byKind, err := store.List(ctx, watchbillstore.ListFilter{Kinds: []string{"k1"}}, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"c", "a"}, ids(byKind))
	byQueueAndOwner, err := store.List(ctx, watchbillstore.ListFilter{Queues: []string{"q1"}, OwnerAppId: "app.x"}, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, ids(byQueueAndOwner))
	limited, err := store.List(ctx, watchbillstore.ListFilter{States: []string{watchbillstore.StateQueued, watchbillstore.StateRunning}}, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"b"}, ids(limited))
}

var _ app.BusI = (*inprocbus.Client)(nil)

// attester is a dispatcher stand-in: it confirms one (task, epoch, call)
// for one sender and refuses everything else.
type attester struct {
	task   string
	epoch  uint64
	call   string
	sender app.AppIdT
	asked  int
}

func (a *attester) CallContext(task string, epoch uint64, call string, sender app.AppIdT, _ uint64) (cc app.CallContext, ok bool, reason string) {
	a.asked++
	if task != a.task || epoch != a.epoch || call != a.call || sender != a.sender {
		return cc, false, "no such call for this sender"
	}
	return app.CallContext{Task: task, Epoch: epoch, Call: call, App: sender}, true, ""
}

// An enqueue that names an on-behalf-of context is written only once the
// dispatcher confirms the call for the sender; without a dispatcher, or
// with a call the dispatcher does not know, it is refused and no row is
// written (ADR-0344 §SD2).
func TestClientEnqueueWithDelegationIsAttested(t *testing.T) {
	f := newServiceFixture(t)
	obo := &app.OnBehalfOf{Task: "task-7", Epoch: 2, Call: "call-3"}

	_, err := f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Subject: "unattested", OnBehalfOf: obo})
	require.Error(t, err, "no dispatcher is installed")
	assert.Contains(t, err.Error(), "not attested")
	rows, lerr := f.store.List(context.Background(), watchbillstore.ListFilter{}, 10)
	require.NoError(t, lerr)
	assert.Empty(t, rows, "a refused enqueue writes nothing")

	a := &attester{task: "task-7", epoch: 2, call: "call-3", sender: "apps/consumer"}
	f.w.SetDelegation(a)
	_, err = f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Subject: "wrong call", OnBehalfOf: &app.OnBehalfOf{Task: "task-7", Epoch: 2, Call: "other"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not attested")

	job, err := f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Subject: "attested", OnBehalfOf: obo})
	require.NoError(t, err)
	assert.Equal(t, 2, a.asked)
	row, found, err := f.store.Get(context.Background(), job.ID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "task-7", row.Task)
	assert.EqualValues(t, 2, row.TaskEpoch)
	assert.Equal(t, "call-3", row.Call)
	assert.True(t, row.AgentCaused())

	plain, err := f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Subject: "plain"})
	require.NoError(t, err)
	assert.Equal(t, 2, a.asked, "a request without a delegation asks nothing")
	row, _, err = f.store.Get(context.Background(), plain.ID)
	require.NoError(t, err)
	assert.False(t, row.AgentCaused())
	close(f.release)
}

// With the lane on, an attested agent-caused enqueue lands on the reserved
// lane whatever queue it asked for, a plain enqueue keeps its queue, and a
// request may not name the lane itself (ADR-0344 §SD3).
func TestLaneRoutingAtTheEnqueueDoor(t *testing.T) {
	f := newServiceFixture(t)
	f.w.cfg.IsolateAgentJobs = true
	f.w.SetDelegation(&attester{task: "task-7", epoch: 2, call: "call-3", sender: "apps/consumer"})
	obo := &app.OnBehalfOf{Task: "task-7", Epoch: 2, Call: "call-3"}

	agent, err := f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Subject: "agent", Queue: "bulk", OnBehalfOf: obo})
	require.NoError(t, err)
	assert.Equal(t, watchbillstore.QueueLane, agent.Queue)
	plain, err := f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Subject: "plain", Queue: "bulk"})
	require.NoError(t, err)
	assert.Equal(t, "bulk", plain.Queue)
	_, err = f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Subject: "parked", Queue: watchbillstore.QueueLane})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "reserved lane")
	// An attested delegation may not name the lane either, with the
	// switch on or off: the lane is routed into, never asked for.
	_, err = f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Subject: "parked-agent", Queue: watchbillstore.QueueLane, OnBehalfOf: obo})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "reserved lane")
	f.w.cfg.IsolateAgentJobs = false
	_, err = f.client.Enqueue(t.Context(), Request{Kind: "svc.kind", Subject: "parked-agent-off", Queue: watchbillstore.QueueLane, OnBehalfOf: obo})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "reserved lane")
	rows, err := f.store.List(context.Background(), watchbillstore.ListFilter{Queues: []string{watchbillstore.QueueLane}}, 10)
	require.NoError(t, err)
	assert.Len(t, rows, 1, "only the routed job is on the lane; nothing parked itself there")
	f.w.cfg.IsolateAgentJobs = true

	// The worker's own poll runs the plain job and leaves the lane row.
	f.eventually(t, plain.ID, watchbillstore.StateRunning)
	assert.Equal(t, watchbillstore.StateQueued, f.state(t, agent.ID))
	close(f.release)
}
