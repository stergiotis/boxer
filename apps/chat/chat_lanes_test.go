package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/tokenmeter"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// lanesRig is a conversation that offers the model no tools, over a model
// service with a scripted client per lane and the journal check over a
// store (ADR-0357), so a call reaches its lane only as its request entry
// recorded it. far is nil for a host with the near lane alone.
func lanesRig(t *testing.T, near *scriptedModel, far *scriptedModel) (coord *coordinator, cli *llm.Client, svc *llm.Service, conv *conversation) {
	t.Helper()
	bus := inprocbus.NewInst(zerolog.Nop())
	store := agentrun.NewMemStore()
	cfg := llm.Config{Journal: llm.StoreJournal(store), Endpoint: "http://127.0.0.1:1234/v1", Model: "small", Client: near}
	if far != nil {
		cfg.Far = llm.LaneConfig{Endpoint: "https://far.example.net/v1", Model: "big", Client: far}
	}
	svc, err := llm.NewService(context.Background(), bus, zerolog.Nop(), cfg)
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	chatBus := bus.NewClient(ManifestId, manifest.Caps)
	cli = llm.NewClient(chatBus)
	cli.Timeout = 10 * time.Second
	conv = newConversation()
	coord = newCoordinator(agent.NewClient(chatBus), nil, conv.id)
	coord.store = store
	coord.offer(false, false)
	d := svc.Describe()
	coord.setRoute(d.EndpointHost, d.Local, d.ContextTokens)
	coord.setLanes(d)
	return
}

// sizedLanesRig is lanesRig over two models whose answers fill the
// compaction tests' context, each lane with a context size of its own.
func sizedLanesRig(t *testing.T, near openaichat.ClientI, nearContext int32, far openaichat.ClientI, farContext int32) (coord *coordinator, cli *llm.Client, conv *conversation) {
	t.Helper()
	bus := inprocbus.NewInst(zerolog.Nop())
	store := agentrun.NewMemStore()
	svc, err := llm.NewService(context.Background(), bus, zerolog.Nop(), llm.Config{Journal: llm.StoreJournal(store),
		Endpoint: "http://127.0.0.1:1234/v1", Model: "small", Client: near, ContextTokens: nearContext,
		Far: llm.LaneConfig{Endpoint: "https://far.example.net/v1", Model: "big", Client: far, ContextTokens: farContext}})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	chatBus := bus.NewClient(ManifestId, manifest.Caps)
	cli = llm.NewClient(chatBus)
	cli.Timeout = 10 * time.Second
	conv = newConversation()
	coord = newCoordinator(agent.NewClient(chatBus), nil, conv.id)
	coord.store = store
	coord.offer(false, false)
	coord.setLanes(svc.Describe())
	return
}

// requestEntries are the run's request entries.
func requestEntries(coord *coordinator) (out []agentrun.Entry) {
	for _, e := range coord.journalNow().Entries() {
		if e.Kind == agentrun.KindRequest {
			out = append(out, e)
		}
	}
	return
}

func TestATurnPinnedToALaneReachesOnlyThatLanesClient(t *testing.T) {
	for _, pin := range []string{llm.RouteNear, llm.RouteFar} {
		t.Run(pin, func(t *testing.T) {
			near := &scriptedModel{replies: []openaichat.CompletionResponse{{Content: "from near", FinishReason: "stop"}}}
			far := &scriptedModel{replies: []openaichat.CompletionResponse{{Content: "from far", FinishReason: "stop"}}}
			coord, cli, svc, conv := lanesRig(t, near, far)
			coord.setLanePin(pin)
			out, err := runTurn(context.Background(), cli, coord, conv.request("hello"), nil)
			require.NoError(t, err)
			want, other := near, far
			if pin == llm.RouteFar {
				want, other = far, near
			}
			assert.Len(t, want.seen, 1)
			assert.Empty(t, other.seen, "the other lane's client is never called")
			assert.Equal(t, "from "+pin, out.final.Content)

			reqs := requestEntries(coord)
			require.Len(t, reqs, 1)
			require.NotNil(t, reqs[0].Request)
			assert.Equal(t, pin, reqs[0].Request.Route)
			assert.Equal(t, laneByPerson, reqs[0].Request.RouteBy)
			assert.Equal(t, pin, svc.Calls()[0].Route)
			assert.Equal(t, pin, coord.laneNow())
			assert.Contains(t, coord.laneReadout(), "chosen by pin:person")
		})
	}
}

// A conversation begun on far goes on on near once the person's pin moves
// between turns (ADR-0410 §SD6, §SD10): near is sent what was said on far,
// far is not called again, and each request entry keeps the lane it went to.
func TestAConversationMovedFromFarToNearGoesOnWithItsHistory(t *testing.T) {
	near := &scriptedModel{replies: []openaichat.CompletionResponse{{Content: "from near", FinishReason: "stop"}}}
	far := &scriptedModel{replies: []openaichat.CompletionResponse{{Content: "from far", FinishReason: "stop"}}}
	coord, cli, svc, conv := lanesRig(t, near, far)
	coord.setLanePin(llm.RouteFar)
	_, err := runTurn(context.Background(), cli, coord, conv.request("first question"), nil)
	require.NoError(t, err)
	require.Len(t, far.seen, 1)
	require.Empty(t, near.seen)
	before := coord.journalNow().Entries()

	coord.setLanePin(llm.RouteNear)
	out, err := runTurn(context.Background(), cli, coord, conv.request("second question"), nil)
	require.NoError(t, err)
	assert.Equal(t, "from near", out.final.Content)
	assert.Len(t, far.seen, 1, "far is not called after the move")
	require.Len(t, near.seen, 1)
	sent := near.seen[0].Messages
	first := far.seen[0].Messages
	require.Len(t, sent, len(first)+2, "far's request, its answer and the new question")
	assert.Equal(t, first, sent[:len(first)])
	assert.Equal(t, openaichat.ChatRoleAssistant, sent[len(first)].Role)
	assert.Equal(t, "from far", sent[len(first)].Content)
	assert.Equal(t, "second question", sent[len(first)+1].Content)

	entries := coord.journalNow().Entries()
	require.Greater(t, len(entries), len(before))
	assert.Equal(t, before, entries[:len(before)], "the move rewrites no entry")
	reqs := requestEntries(coord)
	require.Len(t, reqs, 2)
	for i, lane := range []string{llm.RouteFar, llm.RouteNear} {
		require.NotNil(t, reqs[i].Request)
		assert.Equal(t, lane, reqs[i].Request.Route)
		assert.Equal(t, laneByPerson, reqs[i].Request.RouteBy)
	}
	assert.Len(t, svc.Calls(), 2)
	assert.Equal(t, llm.RouteNear, coord.laneNow())
	coord.mu.Lock()
	local := coord.route.local
	coord.mu.Unlock()
	assert.True(t, local, "the marks read near's route")
}

// A history that far's context holds easily and that is over the trigger of
// near's smaller one is compacted on the first turn after the move, by near
// (ADR-0410 §SD6, §SD10): the trigger and the summariser are the new lane's.
func TestAMoveToASmallerNearCompactsOnItsFirstTurn(t *testing.T) {
	p := defaultProfile()
	p.CompactTargetPercent = p.CompactTriggerPercent
	setProfileForTest(t, p)
	near, far := &sizedModel{answerBytes: 10}, &sizedModel{answerBytes: 16000}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 4*compactContext)
	coord.setLanePin(llm.RouteFar)
	for _, q := range []string{"q1", "q2", "q3"} {
		_, err := runTurn(context.Background(), cli, coord, conv.request(q), nil)
		require.NoError(t, err)
	}
	require.Len(t, far.seen, 3)
	require.Zero(t, far.summaries, "far's context holds the history")

	coord.setLanePin(llm.RouteNear)
	_, err := runTurn(context.Background(), cli, coord, conv.request("q4"), nil)
	require.NoError(t, err)
	assert.Len(t, far.seen, 3, "far neither answers nor summarises after the move")
	assert.Zero(t, far.summaries)
	require.Len(t, near.seen, 2, "the summariser's call, then the turn's")
	assert.Equal(t, 1, near.summaries)
	turn := near.seen[1].Messages
	assert.Contains(t, turn[0].Content, "SUMMARY of the earlier turns")
	assert.Equal(t, "q4", turn[len(turn)-1].Content)
	trigger, _, _ := coord.compactState()
	assert.Less(t, tokenmeter.Estimate(turn), trigger, "the turn's request is under near's trigger")

	var summaries int
	for _, e := range requestEntries(coord) {
		if strings.HasPrefix(e.Key, "compact#") {
			summaries++
			assert.Equal(t, llm.RouteNear, e.Request.Route)
			assert.Equal(t, laneByPerson, e.Request.RouteBy)
		}
	}
	assert.Equal(t, 1, summaries)
}

func TestTheRuleChoosesWhenNothingIsPinned(t *testing.T) {
	near := &scriptedModel{}
	far := &scriptedModel{}
	coord, cli, _, conv := lanesRig(t, near, far)
	_, err := runTurn(context.Background(), cli, coord, conv.request("hello"), nil)
	require.NoError(t, err)
	assert.Len(t, near.seen, 1, "the default rule is near")
	assert.Empty(t, far.seen)
	reqs := requestEntries(coord)
	require.Len(t, reqs, 1)
	assert.Equal(t, llm.RouteNear, reqs[0].Request.Route)
	assert.Equal(t, laneByRule+harness.LaneRuleNear, reqs[0].Request.RouteBy)
}

// The summariser extends the turn's request, so it goes to the lane the
// turn runs on, where the prefix is cached (ADR-0410 §SD6): neither the
// rule nor a pin moved during the turn sends it elsewhere, and a wall the
// turn's lane no longer passes refuses it instead of rerouting it.
func TestTheSummariserGoesToTheTurnsLane(t *testing.T) {
	p := defaultProfile()
	p.LaneRule = harness.LaneRuleFarTurns
	p.CompactTargetPercent = p.CompactTriggerPercent
	setProfileForTest(t, p)
	near, far := &sizedModel{answerBytes: 16000}, &sizedModel{answerBytes: 16000}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, compactContext)
	for _, q := range []string{"q1", "q2", "q3", "q4"} {
		_, err := runTurn(context.Background(), cli, coord, conv.request(q), nil)
		require.NoError(t, err)
	}
	assert.NotZero(t, far.summaries, "the rule sends turns to far, and the summary follows them")
	assert.Empty(t, near.seen, "nothing of the conversation reached the other lane")
	var found bool
	for _, e := range requestEntries(coord) {
		if strings.HasPrefix(e.Key, "compact#") {
			found = true
			assert.Equal(t, llm.RouteFar, e.Request.Route)
			assert.Equal(t, laneByRule+harness.LaneRuleFarTurns, e.Request.RouteBy)
			assert.Contains(t, e.Request.RouteReason, "cached prefix")
		}
	}
	assert.True(t, found, "the summariser's request entry records the lane")

	coord.setLanePin(llm.RouteNear)
	c, err := coord.turnLane(lanePurposeSummariser, agentrun.Label{}, false)
	require.NoError(t, err)
	assert.Equal(t, llm.RouteFar, c.lane, "a pin moved during a turn applies from the next one")

	_, err = coord.turnLane(lanePurposeSummariser, agentrun.Label{}, true)
	var refused *LaneRefusedError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, llm.RouteFar, refused.Lane)
}

func TestAPinToAnUnconfiguredLaneFailsTheTurnAndCallsNoOtherLane(t *testing.T) {
	near := &scriptedModel{}
	coord, cli, svc, conv := lanesRig(t, near, nil)
	coord.setLanePin(llm.RouteFar)
	_, err := runTurn(context.Background(), cli, coord, conv.request("hello"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the far lane is not configured on this host")
	assert.Contains(t, err.Error(), "BOXER_LLM_FAR_ENDPOINT and BOXER_LLM_FAR_MODEL")
	assert.Contains(t, err.Error(), "chosen by pin:person")
	assert.Empty(t, near.seen, "no call is made on the near lane instead")
	assert.Empty(t, svc.Calls(), "no call reached the service at all")
}

func TestConfinedContentPinnedToARemoteLaneIsRefusedBeforeTheCall(t *testing.T) {
	near := &scriptedModel{}
	far := &scriptedModel{}
	coord, cli, svc, conv := lanesRig(t, near, far)
	coord.mu.Lock()
	coord.confined = true
	coord.mu.Unlock()
	coord.setLanePin(llm.RouteFar)
	_, err := runTurn(context.Background(), cli, coord, conv.request("hello"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the far lane's wall does not admit the call's label")
	assert.Empty(t, far.seen)
	assert.Empty(t, near.seen, "the harness does not reroute")
	assert.Empty(t, svc.Calls(), "the pre-check refused before the service saw it")

	// The same content to the loopback lane goes.
	coord.setLanePin(llm.RouteNear)
	_, err = runTurn(context.Background(), cli, coord, conv.request("hello again"), nil)
	require.NoError(t, err)
	assert.Len(t, near.seen, 1)
}

func TestAChatletsPinBindsOverThePersons(t *testing.T) {
	q := harness.LaneQuestion{Purpose: lanePurposeTurn, Lanes: []harness.LaneView{
		{Id: llm.RouteNear, Configured: true, Local: true, Clears: true}, {Id: llm.RouteFar, Configured: true, Clears: true}}}
	p := &Preset{Lane: llm.RouteFar}
	lane, by, _, err := ResolveLane(p, llm.RouteNear, harness.LaneRuleNear, q)
	require.NoError(t, err)
	assert.Equal(t, llm.RouteFar, lane)
	assert.Equal(t, laneByChatlet, by)
	options, fixed := laneOptions(llm.Description{Configured: true, Lanes: []llm.LaneDescription{{Id: llm.RouteNear, Configured: true}, {Id: llm.RouteFar, Configured: true}}}, p, "", harness.LaneRuleNear)
	assert.Empty(t, options, "the person is offered no other lane")
	assert.Contains(t, fixed, "set by this chatlet")

	lane, by, _, err = ResolveLane(nil, llm.RouteFar, harness.LaneRuleNear, q)
	require.NoError(t, err)
	assert.Equal(t, llm.RouteFar, lane)
	assert.Equal(t, laneByPerson, by)

	assert.False(t, ValidLanePin("mid"), "a preset pins near, far or none")
}

func TestAnUnregisteredLaneRuleLeavesTheWindowOfferingNoModel(t *testing.T) {
	p := profileNow()
	p.LaneRule = "no-such-rule"
	setProfileForTest(t, p)
	d := withLaneRule(llm.Description{Configured: true, Model: "m"})
	assert.False(t, d.Configured)
	assert.Contains(t, d.Reason, "no lane rule is registered as no-such-rule (BOXER_CHAT_LANE_RULE)")
	assert.Contains(t, d.Reason, "far-turns, near")
}

func TestALaneRuleRegisteredAfterTheProfileIsRefused(t *testing.T) {
	_ = profiles()
	err := harness.RegisterLaneRule("too-late", func(harness.LaneQuestion) (harness.LaneAnswer, error) {
		return harness.LaneAnswer{Lane: llm.RouteFar}, nil
	})
	require.Error(t, err)
	_, ok := harness.LookupLaneRule("too-late")
	assert.False(t, ok)
}

func TestTheDefaultLaneRulesLeaveTheFingerprint(t *testing.T) {
	p := defaultProfile()
	require.Equal(t, harness.LaneRuleNear, p.LaneRule)
	require.Equal(t, harness.LaneRuleNear, p.ChatletLaneRule)
	base := p.Fingerprint()
	p.ChatletLaneRule = harness.LaneRuleFarTurns
	assert.NotEqual(t, base, p.Fingerprint(), "a rule other than near is part of the fingerprint")
}

func TestAResumeRestoresThePersonsPin(t *testing.T) {
	req := func(route string, by string) agentrun.Entry {
		return agentrun.Entry{Kind: agentrun.KindRequest, Request: &agentrun.RequestMeta{Route: route, RouteBy: by}}
	}
	pin, decided := lanePinOf([]agentrun.Entry{req(llm.RouteNear, laneByRule+"near"), req(llm.RouteFar, laneByPerson)})
	assert.True(t, decided)
	assert.Equal(t, llm.RouteFar, pin)
	pin, decided = lanePinOf([]agentrun.Entry{req(llm.RouteFar, laneByPerson), req(llm.RouteNear, laneByRule+"near")})
	assert.True(t, decided)
	assert.Empty(t, pin, "the person unpinned before the latest request")
	_, decided = lanePinOf([]agentrun.Entry{{Kind: agentrun.KindRequest, Request: &agentrun.RequestMeta{}}})
	assert.False(t, decided, "a run written before lanes leaves the run row's setting")
}

func TestSettingsOffersAutomaticAndEachConfiguredLane(t *testing.T) {
	two := llm.Description{Configured: true, Model: "small", Lanes: []llm.LaneDescription{
		{Id: llm.RouteNear, Configured: true, Model: "small"}, {Id: llm.RouteFar, Configured: true, Model: "big"}}}
	options, fixed := laneOptions(two, nil, "", harness.LaneRuleFarTurns)
	assert.Empty(t, fixed)
	require.Len(t, options, 3)
	assert.Equal(t, laneOption{pin: "", label: "Automatic (rule far-turns)"}, options[0])
	assert.Equal(t, laneOption{pin: llm.RouteNear, label: "Near — small"}, options[1])
	assert.Equal(t, laneOption{pin: llm.RouteFar, label: "Far — big"}, options[2])

	one := llm.Description{Configured: true, Model: "small", Lanes: []llm.LaneDescription{{Id: llm.RouteNear, Configured: true, Model: "small"}, {Id: llm.RouteFar}}}
	options, _ = laneOptions(one, nil, "", harness.LaneRuleNear)
	assert.Len(t, options, 2, "with one lane there is nothing to choose; the control is not drawn")

	_, fixed = laneOptions(one, &Preset{Lane: llm.RouteFar}, "", harness.LaneRuleNear)
	assert.Contains(t, fixed, "the host does not configure it (BOXER_LLM_FAR_ENDPOINT and BOXER_LLM_FAR_MODEL), so nothing is sent")
}
