package remoteview

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

func TestConforms(t *testing.T) {
	apptest.ManifestOK(t, manifest)
	apptest.HelpCorpus(t, AppId)
	apptest.FrameHeadless(t, app.DefaultRegistry, AppId, apptest.FrameOpts{Strict: true})
}

func TestThePhaseFollowsTheWatcher(t *testing.T) {
	lost := errors.New("gone")
	for _, tc := range []struct {
		watching bool
		st       carrierwatch.Status
		want     phaseE
	}{
		{false, carrierwatch.Status{State: carrierwatch.StateWatching}, phaseIdle},
		{true, carrierwatch.Status{State: carrierwatch.StateConnecting}, phaseConnecting},
		{true, carrierwatch.Status{State: carrierwatch.StateConnecting, Err: lost}, phaseUnreachable},
		{true, carrierwatch.Status{State: carrierwatch.StateLost, Err: lost}, phaseUnreachable},
		{true, carrierwatch.Status{State: carrierwatch.StateConnecting, Err: lost, Connects: 1}, phaseLost},
		{true, carrierwatch.Status{State: carrierwatch.StateWaiting, Err: lost}, phaseWaiting},
		{true, carrierwatch.Status{State: carrierwatch.StateWatching}, phaseWatching},
		{true, carrierwatch.Status{State: carrierwatch.StateLost, Err: lost, Connects: 1}, phaseLost},
		{true, carrierwatch.Status{State: carrierwatch.StateStopped, Err: lost}, phaseRefused},
		{true, carrierwatch.Status{State: carrierwatch.StateStopped, Err: errors.Join(carrierwatch.ErrNoDecoder, lost)}, phaseFailed},
		{true, carrierwatch.Status{State: carrierwatch.StateStopped}, phaseIdle},
	} {
		assert.Equal(t, tc.want, observePhase(tc.watching, tc.st), "%v %v", tc.watching, tc.st.State)
	}
}

func TestEveryPhaseIsReachable(t *testing.T) {
	m := newPhaseMachine()
	for _, ph := range allPhases[1:] {
		assert.True(t, m.CanReach(phaseIdle, ph), ph.String())
		assert.True(t, m.CanReach(ph, phaseIdle), ph.String())
	}
}

func TestOwnScreenIsRefused(t *testing.T) {
	const listen = "127.0.0.1:8089"
	require.NoError(t, ownScreen("tcp://127.0.0.1:9000", listen))
	require.NoError(t, ownScreen("tcp://127.0.0.1:8089", ""), "not served")
	require.NoError(t, ownScreen("ssh://lab/127.0.0.1:8089", listen), "the port of another machine")
	assert.Error(t, ownScreen("tcp://localhost:8089", listen))
	assert.Error(t, ownScreen("tcp://127.0.0.1:8090", listen), "the carrier's second port")
}

func TestSeed(t *testing.T) {
	hosts := []streamegress.EndpointRecord{{Name: "local"}, {Name: "lab"}}
	for seed, want := range map[string]target{
		"lab":            {endpoint: "lab", port: defaultPort},
		"127.0.0.1:9000": {endpoint: "local", port: "9000"},
		"localhost:9000": {endpoint: "local", port: "9000"},
	} {
		got, err := parseSeed(seed, hosts)
		require.NoError(t, err, seed)
		assert.Equal(t, want, got)
	}
	for _, seed := range []string{"other", "local", "192.0.2.1:9000", "example.org:9000"} {
		_, err := parseSeed(seed, hosts)
		assert.Error(t, err, seed)
	}
}

func TestPort(t *testing.T) {
	port, err := target{port: " 8089 "}.parsePort()
	require.NoError(t, err)
	assert.EqualValues(t, 8089, port)
	for _, p := range []string{"", "0", "-1", "65536", "x", "127.0.0.1:1"} {
		_, err = target{port: p}.parsePort()
		assert.Error(t, err, p)
	}
}

// A host that is offered but not usable is refused with its reason.
func TestAnUnusableEndpointIsRefused(t *testing.T) {
	inst := newApp()
	inst.hosts = []streamegress.EndpointRecord{{Name: "local"}, {Name: "Lab", Error: "the name has capitals"}}
	_, err := inst.opener(target{endpoint: "Lab"}, "")
	assert.ErrorContains(t, err, "the name has capitals")
}

// The host starts its stream anew while it is operated, and the input stays.
func TestInputStaysWhileAStreamStarts(t *testing.T) {
	inst := newApp()
	inst.session, inst.status.InControl = &session{}, true
	inst.machine.Mirror(phaseWaiting)
	assert.False(t, inst.operating(), "nothing to point at yet")
	inst.picture = &videodecode.Picture{W: 2, H: 2}
	assert.True(t, inst.operating())
	inst.machine.Mirror(phaseLost)
	assert.False(t, inst.operating())
}

// The question about control stands only while the host is watched again, and
// not while the switch is on.
func TestAsksForControlAfterALoss(t *testing.T) {
	defer egui2test.Install()()
	inst := newApp()
	require.NoError(t, inst.Mount(apptest.MountContext(t, AppId)))
	defer func() { _ = inst.Unmount(nil) }()
	inst.machine.Mirror(phaseWatching)
	inst.session = &session{}
	assert.False(t, inst.asksForControl(), "nothing was lost")
	inst.status.ControlLost = true
	assert.True(t, inst.asksForControl())
	inst.renderControlLost()
	inst.status.Active = true
	inst.renderControlLost()
	inst.status.Control = true
	assert.False(t, inst.asksForControl())
	inst.status.Control = false
	inst.machine.Mirror(phaseLost)
	assert.False(t, inst.asksForControl(), "there is no host to operate")
	inst.session = nil
}

func TestScreenSize(t *testing.T) {
	for name, tc := range map[string]struct {
		w, h         int
		perPoint     float32
		paneW, paneH float32
		actual       bool
		dw, dh       float32
	}{
		"smaller than the pane": {400, 200, 1, 1000, 1000, false, 400, 200},
		"wide":                  {2000, 500, 1, 1000, 1000, false, 1000, 250},
		"tall":                  {500, 2000, 1, 1000, 1000, false, 250, 1000},
		"dense":                 {2000, 1000, 2, 1000, 1000, false, 1000, 500},
		"actual size":           {2000, 500, 1, 1000, 1000, true, 2000, 500},
		"unknown density":       {400, 200, 0, 1000, 1000, false, 400, 200},
		"pane not measured":     {2000, 500, 1, 0, 0, false, 2000, 500},
	} {
		dw, dh := screenSize(tc.w, tc.h, tc.perPoint, tc.paneW, tc.paneH, tc.actual)
		assert.InDelta(t, tc.dw, dw, 0.01, name)
		assert.InDelta(t, tc.dh, dh, 0.01, name)
	}
}

// Every phase draws, with and without a picture, and says something.
func TestEveryPhaseDraws(t *testing.T) {
	defer egui2test.Install()()
	inst := newApp()
	require.NoError(t, inst.Mount(apptest.MountContext(t, AppId)))
	defer func() { _ = inst.Unmount(nil) }()
	for i, ph := range allPhases {
		// With configured hosts, and with this machine alone.
		inst.hosts = []streamegress.EndpointRecord{{Name: "local"}, {Name: "lab"}, {Name: "lab", Error: "given twice"}}[:1+2*(i%2)]
		inst.target.endpoint = inst.hosts[min(1, len(inst.hosts)-1)].Name
		inst.machine.Mirror(ph)
		headline, body := inst.emptyText()
		assert.NotEmpty(t, headline, ph.String())
		assert.NotEmpty(t, body, ph.String())
		for _, pic := range []*videodecode.Picture{nil, {W: 2, H: 2, Pixels: make([]uint32, 4)}} {
			inst.picture, inst.keyboard = pic, true
			inst.status.HostCodecs = videodecode.Codecs()[:3*(i%2)]
			inst.RenderMenus(tourFrameCtx)
			inst.renderControls()
			inst.renderStatus()
			inst.renderScreen()
			assert.False(t, inst.keyboard, "keys go nowhere without control")
		}
	}
}

// A pause ends a running session and its end opens a new one; a window that
// was not connected stays so.
func TestAPauseEndsTheSession(t *testing.T) {
	defer egui2test.Install()()
	inst := newApp()
	require.NoError(t, inst.Mount(apptest.MountContext(t, AppId)))
	defer func() { _ = inst.Unmount(nil) }()
	inst.SetPaused(true)
	inst.SetPaused(false)
	assert.Nil(t, inst.session)

	w, err := carrierwatch.New(carrierwatch.Config{Open: func(ctx context.Context) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	require.NoError(t, err)
	first := &session{watcher: w, scope: lifetime.New(inst.scope), held: &hostCopy{}}
	require.True(t, first.scope.Go(func(work context.Context) { _ = w.Run(work) }))
	inst.session, inst.target.port = first, "1"
	inst.SetPaused(true)
	assert.Nil(t, inst.session)
	assert.True(t, first.scope.IsRetired())
	inst.SetPaused(false)
	require.NotNil(t, inst.session)

	// This window has no bus, so the new session ends for good, and a pause
	// does not bring it back.
	require.Eventually(t, func() bool { return !inst.live() }, 10*time.Second, time.Millisecond)
	inst.SetPaused(true)
	inst.SetPaused(false)
	assert.Nil(t, inst.session)
}

func TestARefusedPortIsAProblem(t *testing.T) {
	defer egui2test.Install()()
	inst := newApp()
	require.NoError(t, inst.Mount(apptest.MountContext(t, AppId)))
	defer func() { _ = inst.Unmount(nil) }()
	inst.target.port = "example.org:8089"
	inst.connect()
	assert.Nil(t, inst.session)
	require.Len(t, inst.problems.Snapshot().Entries, 1)
	inst.target.port = "1"
	inst.connect()
	assert.Empty(t, inst.problems.Snapshot().Entries)
}

func TestTheTourDraws(t *testing.T) {
	defer egui2test.Install()()
	ids := c.NewWidgetIdStack()
	state := tourInit(ids)
	tourRender(ids, state)
	inst := state.(*App)
	assert.Nil(t, inst.session, "a tour connects to nothing")
	assert.Equal(t, "last picture from 15:04:05", inst.summary())
}
