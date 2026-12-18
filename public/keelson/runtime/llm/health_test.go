package llm

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/queryengine"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// How each way a call ends counts (ADR-0428 §SD1).
func TestWhatACallsEndSaysAboutItsLane(t *testing.T) {
	const bound = 100 * time.Second
	wrap := func(err error) error { return fmt.Errorf("provider: %w", err) }
	for _, c := range []struct {
		name    string
		err     error
		elapsed time.Duration
		ctxErr  error
		want    callEndE
	}{
		{"answered", nil, time.Second, nil, callEndAnswered},
		{"ended early by the provider", wrap(openaichat.ErrIncompleteCompletion), time.Second, nil, callEndAnswered},
		{"server error", wrap(openaichat.ErrServer), time.Second, nil, callEndFailed},
		{"refused connection", errors.New("dial tcp: connection refused"), 0, nil, callEndFailed},
		{"rate limit", wrap(openaichat.ErrRateLimited), 0, nil, callEndRateLimited},
		{"key", wrap(openaichat.ErrAuth), 0, nil, callEndRepeats},
		{"credit", wrap(openaichat.ErrPaymentRequired), 0, nil, callEndRepeats},
		{"model", wrap(openaichat.ErrModelNotFound), 0, nil, callEndRepeats},
		{"the lane's whole bound", wrap(context.DeadlineExceeded), bound, context.DeadlineExceeded, callEndTimeout},
		{"a caller's shorter deadline, or a wait for a stream", wrap(context.DeadlineExceeded), bound / 2, context.DeadlineExceeded, callEndNotCounted},
		{"the connection's own timeout", wrap(context.DeadlineExceeded), time.Second, nil, callEndTimeout},
		{"cancelled", wrap(context.Canceled), time.Second, context.Canceled, callEndNotCounted},
		{"broken by a cancel", errors.New("read: use of closed connection"), time.Second, context.Canceled, callEndNotCounted},
		{"the request's fault", wrap(openaichat.ErrBadRequest), 0, nil, callEndNotCounted},
		{"an answer over the byte limit", wrap(openaichat.ErrResponseTooLarge), 0, nil, callEndNotCounted},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, callEndOf(c.err, c.elapsed, bound, c.ctxErr))
		})
	}
}

// healthKinds are the calls of the sequences below: a answered, s server
// error, t timeout, r rate limit, k key, n not counted.
var healthKinds = map[rune]countedCall{
	'a': {end: callEndAnswered}, 's': {end: callEndFailed, kind: errKindServer}, 't': {end: callEndTimeout, kind: errKindTimeout},
	'r': {end: callEndRateLimited, kind: errKindRateLimited}, 'k': {end: callEndRepeats, kind: errKindAuth}, 'n': {end: callEndNotCounted, kind: errKindCancelled},
}

// play counts seq on h, a second apart from at, and returns the last health.
func play(h *healthTrack, at time.Time, seq string) (got LaneHealth) {
	for i, r := range seq {
		k := healthKinds[r]
		got, _ = h.note(at.Add(time.Duration(i)*time.Second), k.end, k.kind)
	}
	return
}

func TestALanesHealthFollowsItsCalls(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		seq    string
		want   HealthE
		reason string
	}{
		{"", HealthUnknown, ""},
		{"n", HealthUnknown, ""},
		{"s", HealthUnknown, ""},
		{"a", HealthOk, ""},
		{"as", HealthOk, ""},
		{"ass", HealthOk, ""},
		{"asss", HealthDown, "the last 3 calls failed: 3 server errors"},
		{"at", HealthOk, ""},
		{"att", HealthDown, "the last 2 calls failed: 2 timeouts"},
		{"atst", HealthDown, "the last 3 calls failed: 2 timeouts, 1 server error"},
		{"aannsnns", HealthOk, ""},
		{"ak", HealthDown, "the provider does not accept the key"},
		{"aks", HealthDown, "the provider does not accept the key"},
		{"aaaas", HealthDegraded, "1 of the last 5 calls failed: 1 server error"},
		{"aaaaas", HealthOk, ""},
		{"asasas", HealthDown, "3 of the last 6 calls failed: 3 server errors"},
		{"asasasa", HealthDegraded, "3 of the last 7 calls failed: 3 server errors"},
		{"ar", HealthDegraded, "the provider limits the rate of calls"},
		{"rrrrrr", HealthDegraded, "the provider limits the rate of calls"},
		{"araaaa", HealthDegraded, "the provider limits the rate of calls"},
		{"raaaaa", HealthOk, ""},
		{"ssrss", HealthDegraded, "4 of the last 5 calls failed: 4 server errors"},
		{"ssssssssa", HealthOk, ""},
		{"kkkkkka", HealthOk, ""},
	} {
		t.Run(c.seq, func(t *testing.T) {
			var h healthTrack
			play(&h, t0, c.seq)
			got := h.at(t0.Add(time.Minute))
			assert.Equal(t, c.want.String(), got.State.String())
			assert.Equal(t, c.reason, got.Reason)
		})
	}
}

// Old calls say nothing of a lane that works; a lane that is down stays so
// in silence, which is no sign of recovery.
func TestHealthAgesUnlessTheLaneIsDown(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)
	later := t0.Add(healthKeepFor + time.Minute)
	var ok, down healthTrack
	play(&ok, t0, "aaaas")
	assert.Equal(t, HealthUnknown, ok.at(later).State)

	play(&down, t0, "att")
	h := down.at(later)
	assert.Equal(t, HealthDown, h.State)
	assert.Equal(t, t0.Add(2*time.Second), h.Since, "since the call that made it so")
	assert.Equal(t, t0, h.LastAnswer)
	assert.Equal(t, errKindTimeout, h.LastFailure)

	h, changed := down.note(later, callEndAnswered, "")
	assert.True(t, changed)
	assert.Equal(t, HealthOk, h.State)
	assert.Equal(t, 1, h.Counted, "the run that ended does not count against the lane")
}

// A model list that answers makes a lane degraded, never ok, and says
// nothing about a key.
func TestAModelListThatAnswersIsNotAnAnsweredCall(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)
	var h healthTrack
	play(&h, t0, "asss")
	got, changed := h.answersAgain(t0.Add(time.Minute))
	assert.True(t, changed)
	assert.Equal(t, HealthDegraded, got.State)
	assert.Contains(t, got.Reason, "answers again")
	assert.Equal(t, HealthDegraded, h.at(t0.Add(2*healthKeepFor)).State, "until a call says more")

	got = play(&h, t0.Add(2*time.Minute), "s")
	assert.Equal(t, HealthDown, got.State, "the next call failed as before")

	var key healthTrack
	play(&key, t0, "ak")
	assert.False(t, key.claimProbe(), "nothing to learn from the list")
	got, changed = key.answersAgain(t0.Add(time.Minute))
	assert.False(t, changed)
	assert.Equal(t, HealthDown, got.State)
}

// The probe of a lane that is down starts late, doubles its waits up to the
// longest, runs once however many calls fail, and ends when the list
// answers.
func TestALaneThatIsDownIsProbedUntilItsListAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		svc := &Service{log: zerolog.Nop(), base: ctx}
		bus := inprocbus.NewInst(zerolog.Nop())
		svc.busClient = bus.NewClient(ServiceAppId, ServiceCaps())
		t0 := time.Now()
		var asked []time.Duration
		l := &lane{id: RouteFar, cfg: LaneConfig{Timeout: time.Minute}}
		l.relist = func(context.Context) error {
			asked = append(asked, time.Since(t0))
			if len(asked) < 6 {
				return errors.New("connection refused")
			}
			return nil
		}
		for range 5 {
			svc.noteHealth(l, openaichat.ErrServer, time.Second, nil)
		}
		svc.inflight.Wait()
		sec := time.Second
		assert.Equal(t, []time.Duration{30 * sec, 90 * sec, 210 * sec, 450 * sec, 750 * sec, 1050 * sec}, asked)
		assert.Equal(t, HealthDegraded, l.health.at(time.Now()).State)
		assert.False(t, l.health.probing)
	})
}

func TestTheProbeEndsWithTheServiceAndWithAnAnsweredCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		bus := inprocbus.NewInst(zerolog.Nop())
		svc := &Service{log: zerolog.Nop(), base: ctx, busClient: bus.NewClient(ServiceAppId, ServiceCaps())}
		asked := 0
		l := &lane{id: RouteFar, cfg: LaneConfig{Timeout: time.Minute}, relist: func(context.Context) error { asked++; return nil }}
		down := func() {
			for range 3 {
				svc.noteHealth(l, openaichat.ErrServer, time.Second, nil)
			}
		}
		down()
		svc.noteHealth(l, nil, time.Second, nil)
		svc.inflight.Wait()
		assert.Zero(t, asked, "a completion was answered before the first probe")
		assert.Equal(t, HealthOk, l.health.at(time.Now()).State)

		down()
		cancel()
		svc.inflight.Wait()
		assert.Zero(t, asked)
	})
}

// laneEvents hears the lane events the service publishes on bus.
func laneEvents(t *testing.T, bus *inprocbus.Inst) (events func() []LaneEvent) {
	t.Helper()
	var mu sync.Mutex
	var got []LaneEvent
	cli := bus.NewClient("test.hears", []app.SubjectFilter{{Pattern: SubjectEventLane, Direction: app.CapDirectionSub, Reason: "test"}})
	unsub, err := cli.Subscribe(SubjectEventLane, func(msg *app.Msg) {
		e, derr := DecodeLaneEvent(msg.Payload)
		assert.NoError(t, derr)
		mu.Lock()
		got = append(got, e)
		mu.Unlock()
	})
	require.NoError(t, err)
	t.Cleanup(unsub)
	return func() []LaneEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]LaneEvent(nil), got...)
	}
}

// Failed calls take the far lane down for every reader — describe over the
// bus, the event and the table — leave near alone, and stop nothing: a call
// to the lane still reaches its provider and an answer brings it back.
func TestFailedCallsTakeALaneDownAndRefuseNothing(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	near := &fakeProvider{resp: openaichat.CompletionResponse{Content: "n"}}
	secret := "sk-not-a-real-key"
	far := &fakeProvider{err: fmt.Errorf("HTTP 503 %s: %w", secret, openaichat.ErrServer)}
	svc, err := NewService(context.Background(), bus, zerolog.Nop(), twoLanes(near, far))
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	events := laneEvents(t, bus)
	cli := NewClient(bus.NewClient(appId, ClientCaps("test: ask")))
	cli.Timeout = 5 * time.Second
	ctx := context.Background()
	lanes := func() (n LaneHealth, f LaneHealth) {
		d, derr := cli.Describe(ctx)
		require.NoError(t, derr)
		nl, _ := d.Lane(RouteNear)
		fl, _ := d.Lane(RouteFar)
		return nl.Health, fl.Health
	}

	_, err = cli.Complete(ctx, Request{Route: RouteNear, Messages: userMessage()})
	require.NoError(t, err)
	for range 3 {
		_, err = cli.Complete(ctx, Request{Route: RouteFar, Messages: userMessage()})
		require.Error(t, err)
	}
	n, f := lanes()
	assert.Equal(t, HealthOk, n.State)
	assert.Equal(t, HealthDown, f.State)
	assert.Equal(t, 3, f.Failed)
	assert.Equal(t, "the last 3 calls failed: 3 server errors", f.Reason)
	assert.NotContains(t, f.Reason, secret, "never the provider's own words")
	assert.False(t, f.Since.IsZero())

	far.err, far.resp = nil, openaichat.CompletionResponse{Content: "f"}
	_, err = cli.Complete(ctx, Request{Route: RouteFar, Messages: userMessage()})
	require.NoError(t, err, "a lane that is down refuses nothing")
	assert.EqualValues(t, 4, far.calls.Load())
	_, f = lanes()
	assert.Equal(t, HealthOk, f.State)

	require.Eventually(t, func() bool { return len(events()) == 3 }, time.Second, 5*time.Millisecond)
	var seen []string
	for _, e := range events() {
		seen = append(seen, e.Lane+" "+e.Health.State.String())
	}
	assert.Equal(t, []string{"near ok", "far down", "far ok"}, seen, "one event per change")

	reg := introspect.NewRegistry()
	require.NoError(t, RegisterIntrospect(reg, svc))
	prov, found := reg.Lookup(TableLanes)
	require.True(t, found)
	rec, err := prov.Snapshot(ctx, introspect.Projection{})
	require.NoError(t, err)
	defer rec.Release()
	assert.EqualValues(t, 2, rec.NumRows())
}

// What says nothing about the lane leaves it alone: a wall's refusal and
// the caller's own deadline.
func TestRefusalsAndShortDeadlinesAreNotTheLanes(t *testing.T) {
	far := &fakeProvider{err: context.DeadlineExceeded, during: func() { time.Sleep(300 * time.Millisecond) }}
	cli, svc, _ := serve(t, twoLanes(&fakeProvider{}, far))
	for i := range 4 {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		_, err := cli.Complete(ctx, Request{Route: RouteFar, Messages: userMessage()})
		cancel()
		require.Error(t, err)
		require.Eventually(t, func() bool { return len(svc.Calls()) == i+1 }, time.Second, time.Millisecond)
	}
	require.EqualValues(t, 4, far.calls.Load(), "the calls reached the provider")
	for range 3 {
		_, err := cli.Complete(context.Background(), Request{Route: RouteFar, Sensitivity: queryengine.SensitivityConfined, Messages: userMessage()})
		var refused *RefusedError
		require.ErrorAs(t, err, &refused)
	}
	l, _ := svc.Describe().Lane(RouteFar)
	assert.Equal(t, HealthUnknown, l.Health.State)
	assert.Zero(t, l.Health.Counted)
}
