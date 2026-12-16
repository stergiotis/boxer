package chat

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// outage is a model that answers until down is set, then fails as a server
// does.
type outage struct {
	sizedModel
	mu    sync.Mutex
	down  bool
	calls int
}

func (inst *outage) set(down bool) {
	inst.mu.Lock()
	inst.down = down
	inst.mu.Unlock()
}

func (inst *outage) Complete(ctx context.Context, req openaichat.CompletionRequest) (openaichat.CompletionResponse, error) {
	inst.mu.Lock()
	inst.calls++
	down := inst.down
	inst.mu.Unlock()
	if down {
		return openaichat.CompletionResponse{}, openaichat.ErrServer
	}
	return inst.sizedModel.Complete(ctx, req)
}

// farDownApp is a window over a model service with two lanes, its
// conversation pinned to far, the store its runs are in, and a way to fail
// calls of another caller's, which is how a lane goes down between turns.
func farDownApp(t *testing.T, setting farDownE) (inst *App, near *outage, far *outage, svc *llm.Service) {
	t.Helper()
	near, far = &outage{sizedModel: sizedModel{answerBytes: 100}}, &outage{sizedModel: sizedModel{answerBytes: 100}}
	bus := inprocbus.NewInst(zerolog.Nop())
	store := agentrun.NewMemStore()
	svc, err := llm.NewService(context.Background(), bus, zerolog.Nop(), llm.Config{Journal: llm.StoreJournal(store),
		Endpoint: "http://127.0.0.1:1234/v1", Model: "small", Client: near, ContextTokens: compactContext, Retain: llm.RetainRing,
		Far: llm.LaneConfig{Endpoint: "https://far.example.net/v1", Model: "big", Client: far, ContextTokens: 8 * compactContext}})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	inst = newApp()
	inst.bus = bus.NewClient(ManifestId, manifest.Caps)
	inst.ioCtx = t.Context()
	inst.cli = llm.NewClient(inst.bus)
	inst.cli.Timeout = 5 * time.Second
	inst.coord = inst.newCoordinator(inst.conv.id)
	inst.coord.store = store
	inst.startLaneWatch()
	t.Cleanup(inst.stopLaneWatch)
	inst.model, inst.answered = svc.Describe(), true
	inst.coord.setLanes(inst.model)
	inst.farDown, inst.lanePin = setting, llm.RouteFar
	return
}

// say sends a message and waits until its turn, and whatever the window
// starts by itself after it, has landed.
func say(t *testing.T, inst *App, text string) {
	t.Helper()
	require.True(t, inst.startTurn(text))
	settle(t, inst)
	// The title's call counts for the lane's health too.
	require.Eventually(t, func() bool { inst.drain(); return !inst.titleJob.Running() }, 10*time.Second, 5*time.Millisecond)
}

func settle(t *testing.T, inst *App) {
	t.Helper()
	quiet := 0
	require.Eventually(t, func() bool {
		inst.drain()
		if inst.pending != nil || inst.lanes.failed || inst.describe.Running() {
			quiet = 0
			return false
		}
		quiet++
		return quiet > 3
	}, 10*time.Second, 5*time.Millisecond, "%s", inst.problemText())
}

func lastFailed(inst *App) bool { return inst.conv.entries[inst.conv.lastUser()].failed }

func farState(inst *App) llm.HealthE { return inst.coord.laneOf(llm.RouteFar).health.State }

// By default the harness migrates nothing: the window says far is down once
// the service has found it so, and offers.
func TestFarDownIsSaidAndOffered(t *testing.T) {
	inst, near, far, _ := farDownApp(t, farDownAsk)
	say(t, inst, "q1")
	_, show := inst.laneNoticeNow()
	assert.False(t, show, "a lane that answers")
	far.set(true)
	say(t, inst, "q2")
	assert.True(t, lastFailed(inst))
	_, show = inst.laneNoticeNow()
	assert.False(t, show, "one failure is no outage")
	for range 2 {
		inst.retry()
		settle(t, inst)
	}
	require.Equal(t, llm.HealthDown, farState(inst))
	n, show := inst.laneNoticeNow()
	require.True(t, show)
	assert.Contains(t, n.text, "Far is not answering since ")
	assert.Contains(t, n.text, "3 server errors")
	assert.Equal(t, "Migrate to near…", n.act)
	_, atMessage := inst.failedOnDownLane()
	assert.True(t, atMessage)
	assert.Zero(t, near.calls, "nothing went to near unasked")
	assert.Equal(t, llm.RouteFar, inst.lanePin)

	inst.lanes.dismissed = n.key
	_, show = inst.laneNoticeNow()
	assert.False(t, show)
	inst.lanes.dismissed = ""

	// The person migrates; far recovers; the way back is offered and not
	// taken.
	inst.migrate(llm.RouteNear)
	inst.retryLast()
	settle(t, inst)
	require.False(t, lastFailed(inst))
	_, show = inst.laneNoticeNow()
	assert.False(t, show, "the conversation is on a lane that answers")
	inst.coord.setLaneHealth(llm.RouteFar, llm.LaneHealth{State: llm.HealthOk})
	n, show = inst.laneNoticeNow()
	require.True(t, show)
	assert.Equal(t, "Far answers again.", n.text)
	assert.Equal(t, "Migrate back to far…", n.act)
	far.set(false)
	calls := far.calls
	say(t, inst, "q3")
	assert.Equal(t, calls, far.calls, "never back to far unasked")
	assert.Equal(t, llm.RouteNear, inst.coord.laneNow())
}

// Under Migrate to near the harness migrates the conversation once far is
// down and sends the unanswered message again; the record says the setting
// did it, and a later conversation starts where the person left the lane.
func TestFarDownMigratesUnderTheSetting(t *testing.T) {
	inst, near, far, _ := farDownApp(t, farDownMigrate)
	say(t, inst, "q1")
	far.set(true)
	say(t, inst, "q2")
	inst.retry()
	settle(t, inst)
	require.True(t, lastFailed(inst), "far is not down yet")
	inst.retry()
	settle(t, inst)

	require.False(t, lastFailed(inst))
	assert.Equal(t, llm.RouteNear, inst.coord.laneNow())
	assert.Positive(t, near.calls)
	done, _ := migrationsOf(inst.coord)
	require.Len(t, done, 1)
	assert.Equal(t, laneBySetting, done[0].By)
	assert.Equal(t, "by your setting, since far was not answering", done[0].Why)
	require.NotNil(t, inst.conv.migrated)
	entries := inst.coord.journalNow().Entries()
	assert.True(t, settingPinned(entries))
	pin, decided := lanePinOf(entries)
	assert.True(t, decided)
	assert.Equal(t, llm.RouteNear, pin, "a resume stays on near")
	assert.Contains(t, inst.coord.journalNow().Run().Settings, `"far_down":"migrate"`)

	// The person changes the setting: the run row follows with the next turn.
	inst.farDown = farDownStay
	say(t, inst, "q3")
	assert.Contains(t, inst.coord.journalNow().Run().Settings, `"far_down":"stay"`)

	inst.newConversation()
	assert.Equal(t, llm.RouteFar, inst.lanePin)
}

// Far going down between turns migrates with the next message, so that it
// does not wait for far to fail it; Stay on far holds for the outage.
func TestANextMessageMigratesWhenFarIsDownAlready(t *testing.T) {
	inst, near, _, _ := farDownApp(t, farDownMigrate)
	say(t, inst, "q1")
	down := llm.LaneHealth{State: llm.HealthDown, Reason: "2 timeouts", Since: time.Now()}
	inst.coord.setLaneHealth(llm.RouteFar, down)
	n, show := inst.laneNoticeNow()
	require.True(t, show)
	assert.Contains(t, n.text, "Your next message migrates this conversation to near.")
	assert.Equal(t, "Stay on far", n.dismiss)

	inst.lanes.dismissed = n.key
	say(t, inst, "q2")
	assert.Equal(t, llm.RouteFar, inst.coord.laneNow())
	assert.Zero(t, near.calls)

	inst.lanes.dismissed = ""
	inst.coord.setLaneHealth(llm.RouteFar, down)
	say(t, inst, "q3")
	assert.Equal(t, llm.RouteNear, inst.coord.laneNow())
}

// What the setting does not do, whatever its value.
func TestTheHarnessMigratesOnlyToNearAndOnlyWhatNearMayReceive(t *testing.T) {
	down := llm.LaneHealth{State: llm.HealthDown, Since: time.Now()}
	for _, setting := range []farDownE{farDownAsk, farDownMigrate, farDownStay} {
		t.Run(string(setting), func(t *testing.T) {
			inst, _, far, _ := farDownApp(t, setting)
			inst.lanePin = llm.RouteNear
			say(t, inst, "q1")
			inst.coord.setLaneHealth(llm.RouteNear, down)
			assert.False(t, inst.farDownMigrates())
			n, show := inst.laneNoticeNow()
			assert.True(t, show, "near down is said")
			assert.Equal(t, llm.RouteFar, n.to)
			say(t, inst, "q2")
			assert.Zero(t, far.calls, "never from near to far")
		})
	}
	inst, _, _, _ := farDownApp(t, farDownMigrate)
	say(t, inst, "q1")
	inst.coord.setLaneHealth(llm.RouteFar, down)
	require.True(t, inst.farDownMigrates())
	inst.coord.setLaneHealth(llm.RouteNear, down)
	assert.False(t, inst.farDownMigrates(), "near is down too")
	inst.coord.setLaneHealth(llm.RouteNear, llm.LaneHealth{})
	inst.coord.mu.Lock()
	info := inst.coord.lanes[llm.RouteNear]
	info.admits = llm.LaneAdmissions{Ordinary: []llm.AdmissionE{llm.AdmissionAsks}}
	inst.coord.lanes[llm.RouteNear] = info
	inst.coord.mu.Unlock()
	assert.False(t, inst.farDownMigrates(), "near asks first: so does the window")
	inst.coord.mu.Lock()
	info.admits, info.context = llm.LaneAdmissions{Ordinary: []llm.AdmissionE{llm.AdmissionFree}}, 1
	inst.coord.lanes[llm.RouteNear] = info
	inst.coord.mu.Unlock()
	assert.False(t, inst.farDownMigrates(), "the history does not fit near")
	inst.coord.mu.Lock()
	info.context = compactContext
	inst.coord.lanes[llm.RouteNear] = info
	inst.coord.mu.Unlock()
	require.True(t, inst.farDownMigrates())
	inst.preset = &Preset{Lane: llm.RouteFar}
	assert.False(t, inst.farDownMigrates(), "a chatlet's lane is fixed")
	inst.preset = nil
	inst.farDown = farDownStay
	_, show := inst.laneNoticeNow()
	assert.False(t, show)
}

// A turn finished work started is asked again after a migration, and what
// the work came to is still in what the model reads.
func TestAWokenTurnIsAskedAgainOnNear(t *testing.T) {
	inst, near, far, _ := farDownApp(t, farDownMigrate)
	say(t, inst, "q1")
	far.set(true)
	inst.coord.mu.Lock()
	inst.coord.inbox = append(inst.coord.inbox, completion{key: "k1", body: completionBody("a job", "42 rows"), label: harnessLabel(), own: true})
	inst.coord.mu.Unlock()
	settle(t, inst)
	require.True(t, lastFailed(inst))
	inst.coord.setLaneHealth(llm.RouteFar, llm.LaneHealth{State: llm.HealthDown, Since: time.Now()})
	inst.lanes.failed, inst.lanes.failedWoken = true, true
	settle(t, inst)
	require.False(t, lastFailed(inst))
	assert.True(t, inst.conv.entries[inst.conv.lastUser()].woken)
	require.NotEmpty(t, near.seen)
	said := ""
	for _, m := range near.seen[len(near.seen)-1].Messages {
		said += m.Content
	}
	assert.Contains(t, said, "42 rows")
}

// Where nobody is at the window the offer waits in the host's queue, like a
// question, and the answer does what the bar's buttons do. With the person
// there, or after a turn they sent, it is the bar's alone.
func TestAnAbsentPersonIsAskedInTheQueue(t *testing.T) {
	rig := func(t *testing.T, woken bool) (inst *App, q *fakeQueue, posted func() int) {
		inst, _, far, _ := farDownApp(t, farDownAsk)
		q = &fakeQueue{}
		inst.coord.ask.host = q
		say(t, inst, "q1")
		far.set(true)
		say(t, inst, "q2")
		inst.coord.setLaneHealth(llm.RouteFar, llm.LaneHealth{State: llm.HealthDown, Reason: "2 timeouts", Since: time.Now()})
		inst.lanes.failed, inst.lanes.failedWoken = true, woken
		return inst, q, func() int {
			q.mu.Lock()
			defer q.mu.Unlock()
			return len(q.posted)
		}
	}
	waiting := func(inst *App, posted func() int) func() bool {
		return func() bool { inst.drain(); return posted() == 1 }
	}

	t.Run("migrate", func(t *testing.T) {
		inst, q, posted := rig(t, true)
		require.Eventually(t, waiting(inst, posted), 5*time.Second, 5*time.Millisecond)
		assert.Contains(t, q.posted[0].Text, "Migrate this conversation to near?")
		assert.True(t, q.posted[0].Quick(), "a card answers it")
		q.decide(attention.Answer{Phase: attention.PhaseAnswered, Choices: [][]int{{0}}})
		require.Eventually(t, func() bool { inst.drain(); return inst.pending == nil && !lastFailed(inst) }, 5*time.Second, 5*time.Millisecond)
		assert.Equal(t, llm.RouteNear, inst.coord.laneNow())
		done, _ := migrationsOf(inst.coord)
		require.Len(t, done, 1)
		assert.Equal(t, laneByPerson, done[0].By, "they chose it")
	})
	t.Run("stay", func(t *testing.T) {
		inst, q, posted := rig(t, true)
		require.Eventually(t, waiting(inst, posted), 5*time.Second, 5*time.Millisecond)
		q.decide(attention.Answer{Phase: attention.PhaseAnswered, Choices: [][]int{{1}}})
		require.Eventually(t, func() bool { inst.drain(); return inst.lanes.dismissed != "" }, 5*time.Second, 5*time.Millisecond)
		assert.True(t, lastFailed(inst))
		assert.Equal(t, llm.RouteFar, inst.lanePin)
	})
	t.Run("recovered", func(t *testing.T) {
		inst, q, posted := rig(t, true)
		require.Eventually(t, waiting(inst, posted), 5*time.Second, 5*time.Millisecond)
		inst.coord.setLaneHealth(llm.RouteFar, llm.LaneHealth{State: llm.HealthOk})
		require.Eventually(t, func() bool {
			inst.drain()
			q.mu.Lock()
			defer q.mu.Unlock()
			return q.withdrawn == 1
		}, 5*time.Second, 5*time.Millisecond, "the question no longer stands")
	})
	t.Run("their own message", func(t *testing.T) {
		inst, _, posted := rig(t, false)
		settle(t, inst)
		assert.False(t, inst.lanes.ask.Running())
		assert.Zero(t, posted())
	})
}
