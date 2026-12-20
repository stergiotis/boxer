package chat

import (
	"context"
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/chat/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
)

// twoLaneApp is a window over store on a host with both lanes. launch is
// the lane an app pins it to, empty for a window the person opened.
func twoLaneApp(t *testing.T, store agentrun.StoreI, launch string) (inst *App, near *sizedModel, far *sizedModel) {
	t.Helper()
	near, far = &sizedModel{answerBytes: 10}, &sizedModel{answerBytes: 10}
	bus := inprocbus.NewInst(zerolog.Nop())
	svc, err := llm.NewService(context.Background(), bus, zerolog.Nop(), llm.Config{Journal: llm.StoreJournal(store),
		Endpoint: "http://127.0.0.1:1234/v1", Model: "small", Client: near,
		Far: llm.LaneConfig{Endpoint: "https://far.example.net/v1", Model: "big", Client: far}})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	inst = newApp()
	if launch != "" {
		require.NoError(t, inst.adoptLaunch(launchcfg.ChatLaunch{Draft: "what is this?", Lane: launch}))
	}
	inst.bus = bus.NewClient(ManifestId, manifest.Caps)
	inst.ioCtx = t.Context()
	inst.cli = llm.NewClient(inst.bus)
	inst.cli.Timeout = 5 * time.Second
	inst.model, inst.answered = svc.Describe(), true
	inst.coord = inst.newCoordinator(inst.conv.id)
	inst.coord.store = store
	return
}

// farTurns puts the plain chat under the rule that sends its turns to far,
// so a call on near is the binding's doing.
func farTurns(t *testing.T) {
	t.Helper()
	p := defaultProfile()
	p.LaneRule = harness.LaneRuleFarTurns
	setProfileForTest(t, p)
}

func sayAndSettle(t *testing.T, inst *App, text string) {
	t.Helper()
	require.True(t, inst.startTurn(text))
	drainUntil(t, inst)
	settleTitle(t, inst)
}

func resumeIn(t *testing.T, inst *App, id string) {
	t.Helper()
	inst.resumeRun(id)
	require.Eventually(t, func() bool { inst.drain(); return inst.conv.id == id }, 5*time.Second, 5*time.Millisecond, "resume: %s", inst.problemText())
}

func TestABoundConversationKeepsItsLaneInAnotherWindow(t *testing.T) {
	farTurns(t)
	store := agentrun.NewMemStore()
	first, _, far := twoLaneApp(t, store, llm.RouteNear)
	sayAndSettle(t, first, "q1")
	assert.Empty(t, far.seen)
	id := first.conv.id

	plain, near, far := twoLaneApp(t, store, "")
	plain.lanePin = llm.RouteFar
	resumeIn(t, plain, id)
	require.False(t, plain.conv.stranded)
	assert.Equal(t, llm.RouteNear, plain.fixedLane())
	_, why, _ := plain.migrationOffer()
	assert.Equal(t, tipMigrateBound, why)
	plain.lanePin = llm.RouteFar
	sayAndSettle(t, plain, "q2")
	assert.NotEmpty(t, near.seen)
	assert.Empty(t, far.seen, "neither the rule nor the person's pin moves it")
	reqs := requestEntries(plain.coord)
	require.GreaterOrEqual(t, len(reqs), 2)
	for _, r := range reqs {
		// The title's call too.
		assert.Equal(t, []string{llm.RouteNear, laneByLaunch}, []string{r.Request.Route, r.Request.RouteBy})
	}

	// The binding was the conversation's: the window's next has none.
	plain.lanePin = ""
	plain.newConversation()
	assert.Empty(t, plain.fixedLane())
	sayAndSettle(t, plain, "q3")
	assert.NotEmpty(t, far.seen)
}

func TestAPinnedWindowResumesOnlyConversationsBoundToItsLane(t *testing.T) {
	farTurns(t)
	store := agentrun.NewMemStore()
	plain, _, _ := twoLaneApp(t, store, "")
	sayAndSettle(t, plain, "q1")
	unbound := plain.conv.id
	bound, _, _ := twoLaneApp(t, store, llm.RouteNear)
	sayAndSettle(t, bound, "q1")

	pinned, _, far := twoLaneApp(t, store, llm.RouteNear)
	own := pinned.conv.id
	before, _, _ := conversationRun(store, unbound)
	pinned.resumeRun(unbound)
	require.Eventually(t, func() bool { pinned.drain(); return pinned.problemText() != "" }, 5*time.Second, 5*time.Millisecond)
	assert.Contains(t, pinned.problemText(), "keeps it to near")
	assert.Equal(t, own, pinned.conv.id)
	after, _, _ := conversationRun(store, unbound)
	assert.Equal(t, before, after, "a refused run stays as it was")

	resumeIn(t, pinned, bound.conv.id)
	assert.False(t, pinned.conv.stranded)
	pinned.newConversation()
	assert.Equal(t, llm.RouteNear, pinned.fixedLane(), "the window's next conversation is bound as its first")
	sayAndSettle(t, pinned, "q2")
	assert.Empty(t, far.seen)
}

func TestARunWhoseBindingWasLostOrChangedStrands(t *testing.T) {
	for _, lane := range []string{"", llm.RouteFar, "middle"} {
		t.Run("to "+lane, func(t *testing.T) {
			store := agentrun.NewMemStore()
			first, _, _ := twoLaneApp(t, store, llm.RouteNear)
			sayAndSettle(t, first, "q1")
			run, _, _ := conversationRun(store, first.conv.id)
			var s journalSettings
			require.NoError(t, json.Unmarshal([]byte(run.Settings), &s))
			require.Equal(t, llm.RouteNear, s.BoundLane)
			s.BoundLane = lane
			b, err := json.Marshal(s)
			require.NoError(t, err)
			run.Settings = string(b)
			run.Version++
			require.NoError(t, store.UpdateRun(context.Background(), run))

			second, near, far := twoLaneApp(t, store, "")
			resumeIn(t, second, first.conv.id)
			assert.True(t, second.conv.stranded)
			assert.False(t, second.startTurn("q2"))
			assert.Zero(t, len(near.seen)+len(far.seen))
		})
	}
}

func TestTheRecordOfALaunchsCallsMustAgreeWithTheBinding(t *testing.T) {
	entries := []agentrun.Entry{{Kind: agentrun.KindRequest, Request: &agentrun.RequestMeta{Route: llm.RouteNear, RouteBy: laneByLaunch}}}
	assert.True(t, boundLaneHeld(llm.RouteNear, entries))
	assert.False(t, boundLaneHeld(llm.RouteFar, entries))
	assert.False(t, boundLaneHeld("", entries), "a run written before bindings were kept")
	assert.True(t, boundLaneHeld("", nil))
	assert.False(t, boundLaneHeld("middle", nil))
}
