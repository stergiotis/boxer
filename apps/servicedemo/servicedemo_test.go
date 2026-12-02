package servicedemo

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

type memStorage struct{ m map[string][]byte }

func (s *memStorage) Get(ctx context.Context, key string) (value []byte, found bool, err error) {
	value, found = s.m[key]
	return
}
func (s *memStorage) Set(ctx context.Context, key string, value []byte) (err error) {
	s.m[key] = value
	return
}
func (s *memStorage) Delete(ctx context.Context, key string) (err error) { delete(s.m, key); return }

func TestManifestIsAHeadlessApp(t *testing.T) {
	require.NoError(t, manifest.Validate())
	assert.Equal(t, app.SurfaceHeadless, manifest.Surface)
	_, ok := app.DefaultRegistry.LookupManifest(ManifestId)
	assert.True(t, ok)
}

func TestTicksResumeFromStorageAndStopOnCancel(t *testing.T) {
	st := &memStorage{m: map[string][]byte{TickKey: []byte("41")}}
	stop := make(chan struct{})
	ctx := app.NewStaticMountContext(ManifestId, zerolog.Nop(), st, nil, stop)
	scope := lifetime.New(nil)
	ctx.SetLifetime(scope)
	a := New(5 * time.Millisecond)
	require.NoError(t, a.Mount(ctx))
	require.Eventually(t, func() bool { return a.Ticks() >= 43 }, time.Second, time.Millisecond)
	close(stop)
	scope.Retire()
	select {
	case <-a.Stopped():
	case <-time.After(time.Second):
		t.Fatal("ticker did not stop on Cancel")
	}
	n := a.Ticks()
	stored, found, _ := st.Get(t.Context(), TickKey)
	require.True(t, found)
	assert.Equal(t, strconv.FormatUint(n, 10), string(stored))
	require.NoError(t, a.Unmount(ctx))
}

// fakeBus answers every request and keeps what was sent.
type fakeBus struct {
	sent chan []byte
}

func (b *fakeBus) Publish(string, []byte) error { return nil }
func (b *fakeBus) Subscribe(string, app.MsgHandlerFunc) (func(), error) {
	return func() {}, nil
}
func (b *fakeBus) Request(_ context.Context, subject string, payload []byte) ([]byte, error) {
	if subject == agent.SubjectNotify {
		b.sent <- payload
	}
	return buscodec.Encode(struct {
		V      uint8  `json:"v"`
		Reason string `json:"reason"`
	}{V: 1, Reason: "no task hears this app's notifications"})
}

func TestTheMilestoneIsDeclaredAndSentFromTheServicesGoroutine(t *testing.T) {
	spec, ok := manifest.Notification(MilestoneNotification)
	require.True(t, ok)
	assert.True(t, spec.Wakes)
	bus := &fakeBus{sent: make(chan []byte, 4)}
	stop := make(chan struct{})
	ctx := app.NewStaticMountContext(ManifestId, zerolog.Nop(), &memStorage{m: map[string][]byte{}}, bus, stop)
	a := New(time.Millisecond)
	a.every = 3
	require.NoError(t, a.Mount(ctx))
	defer close(stop)
	var raw []byte
	select {
	case raw = <-bus.sent:
	case <-time.After(2 * time.Second):
		t.Fatal("no milestone sent")
	}
	n, err := buscodec.Decode[struct {
		V       uint8  `json:"v"`
		Name    string `json:"name"`
		Payload []byte `json:"payload"`
	}](raw)
	require.NoError(t, err)
	assert.Equal(t, MilestoneNotification, n.Name)
	m, err := buscodec.Decode[Milestone](n.Payload)
	require.NoError(t, err)
	assert.Equal(t, uint64(3), m.Ticks)
}

// flakyStorage refuses writes while fail is set.
type flakyStorage struct {
	fail atomic.Bool
}

func (s *flakyStorage) Get(context.Context, string) (value []byte, found bool, err error) { return }
func (s *flakyStorage) Set(context.Context, string, []byte) (err error) {
	if s.fail.Load() {
		err = errors.New("store away")
	}
	return
}
func (s *flakyStorage) Delete(context.Context, string) (err error) { return }

// TestARefusedTickIsListedAndClears: a service has no window, yet a tick the
// store refuses is a condition on its board, listed in the host's registry,
// and the next stored tick clears it.
func TestARefusedTickIsListedAndClears(t *testing.T) {
	st := &flakyStorage{}
	st.fail.Store(true)
	stop := make(chan struct{})
	ctx := app.NewStaticMountContext(ManifestId, zerolog.Nop(), st, nil, stop)
	reg := problems.NewRegistry()
	ctx.SetMountValue(problems.MountKey{}, reg)
	scope := lifetime.New(nil)
	ctx.SetLifetime(scope)
	a := New(2 * time.Millisecond)
	require.NoError(t, a.Mount(ctx))
	t.Cleanup(func() { close(stop); scope.Retire(); <-a.Stopped() })

	require.Eventually(t, func() bool {
		rows := reg.Rows()
		return len(rows) == 1 && rows[0].Code == "tick_not_stored" && rows[0].AppId == ManifestId
	}, time.Second, time.Millisecond)
	e, _ := a.Problems().Snapshot().Worst()
	assert.Equal(t, problems.SeverityWarning, e.Severity)
	assert.Equal(t, "store away", e.CauseText)

	st.fail.Store(false)
	require.Eventually(t, func() bool { return a.Problems().Snapshot().Empty() }, time.Second, time.Millisecond)
}

func TestAPausedServiceKeepsItsCount(t *testing.T) {
	st := &memStorage{m: map[string][]byte{}}
	stop := make(chan struct{})
	ctx := app.NewStaticMountContext(ManifestId, zerolog.Nop(), st, nil, stop)
	scope := lifetime.New(nil)
	ctx.SetLifetime(scope)
	a := New(2 * time.Millisecond)
	require.NoError(t, a.Mount(ctx))
	require.Eventually(t, func() bool { return a.Ticks() >= 2 }, time.Second, time.Millisecond)

	a.SetPaused(true)
	// A tick already past the flag may still land; after it the count holds.
	time.Sleep(20 * time.Millisecond)
	held := a.Ticks()
	time.Sleep(40 * time.Millisecond)
	assert.Equal(t, held, a.Ticks(), "a paused service does not count")

	a.SetPaused(false)
	require.Eventually(t, func() bool { return a.Ticks() > held }, time.Second, time.Millisecond)
	close(stop)
	scope.Retire()
	<-a.Stopped()
}
