package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/ration"
	"github.com/stergiotis/boxer/public/keelson/runtime/queryengine"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// twoLanes is a host with both lanes: near on loopback, far on a remote
// host, each with its own scripted client.
func twoLanes(near *fakeProvider, far *fakeProvider) Config {
	cfg := localCfg(near)
	cfg.Far = LaneConfig{Endpoint: "https://far.example.net/v1", Model: "big", MaxTokens: 128, Client: far}
	return cfg
}

func TestEachLaneReachesOnlyItsOwnClient(t *testing.T) {
	near := &fakeProvider{resp: openaichat.CompletionResponse{Content: "n"}}
	far := &fakeProvider{resp: openaichat.CompletionResponse{Content: "f"}}
	cli, svc, _ := serve(t, twoLanes(near, far))
	ctx := context.Background()

	res, err := cli.Complete(ctx, Request{Route: RouteFar, Messages: userMessage()})
	require.NoError(t, err)
	assert.Equal(t, "f", res.Content)
	assert.EqualValues(t, 0, near.calls.Load())
	assert.EqualValues(t, 1, far.calls.Load())
	assert.Equal(t, "big", far.seen.ModelId)
	assert.EqualValues(t, 128, far.seen.MaxTokens, "the far lane's own ceiling")

	for _, route := range []string{"", RouteNear} {
		res, err = cli.Complete(ctx, Request{Route: route, Messages: userMessage()})
		require.NoError(t, err)
		assert.Equal(t, "n", res.Content)
	}
	assert.EqualValues(t, 2, near.calls.Load())
	assert.EqualValues(t, 1, far.calls.Load())

	calls := svc.Calls()
	require.Len(t, calls, 3)
	assert.Equal(t, RouteFar, calls[0].Route)
	assert.Equal(t, "far.example.net", calls[0].EndpointHost)
	assert.Equal(t, "big", calls[0].Model)
	assert.Equal(t, RouteNear, calls[1].Route, "an empty route is recorded as near")
	assert.Equal(t, RouteNear, calls[2].Route)
}

func TestAnUnconfiguredOrUnknownLaneIsRefusedByName(t *testing.T) {
	near := &fakeProvider{resp: openaichat.CompletionResponse{Content: "n"}}
	cli, svc, _ := serve(t, localCfg(near))
	ctx := context.Background()

	_, err := cli.Complete(ctx, Request{Route: RouteFar, Messages: userMessage()})
	var refused *RefusedError
	require.True(t, errors.As(err, &refused), "%v", err)
	assert.Contains(t, refused.Reason, "far lane is not configured")
	assert.Contains(t, refused.Reason, "BOXER_LLM_FAR_ENDPOINT and BOXER_LLM_FAR_MODEL")

	_, err = cli.Complete(ctx, Request{Route: "frontier", Messages: userMessage()})
	require.True(t, errors.As(err, &refused), "%v", err)
	assert.Contains(t, refused.Reason, `no lane is named "frontier"`)

	assert.EqualValues(t, 0, near.calls.Load(), "nothing went to the other lane")
	for _, c := range svc.Calls() {
		assert.True(t, c.Refused)
	}
}

func TestTheWallIsEvaluatedPerLane(t *testing.T) {
	near := &fakeProvider{resp: openaichat.CompletionResponse{Content: "n"}}
	far := &fakeProvider{resp: openaichat.CompletionResponse{Content: "f"}}
	cli, _, _ := serve(t, twoLanes(near, far))
	ctx := context.Background()
	secret := Request{Sensitivity: queryengine.SensitivityConfined, Messages: userMessage()}

	secret.Route = RouteFar
	_, err := cli.Complete(ctx, secret)
	var refused *RefusedError
	require.True(t, errors.As(err, &refused), "%v", err)
	assert.Contains(t, refused.Reason, "sealed data")
	assert.Contains(t, refused.Reason, "far.example.net")
	assert.EqualValues(t, 0, far.calls.Load())
	assert.EqualValues(t, 0, near.calls.Load(), "the wall does not reroute")

	secret.Route = RouteNear
	_, err = cli.Complete(ctx, secret)
	require.NoError(t, err, "the loopback lane takes confined content")
}

func TestDescribeListsBothLanesAndTheCellBothSinks(t *testing.T) {
	cli, svc, _ := serve(t, twoLanes(&fakeProvider{}, &fakeProvider{}))
	d, err := cli.Describe(context.Background())
	require.NoError(t, err)
	assert.True(t, d.Configured)
	assert.Equal(t, "m", d.Model, "the top-level fields are the near lane's")
	far, ok := d.Lane(RouteFar)
	require.True(t, ok)
	assert.True(t, far.Configured)
	assert.Equal(t, "big", far.Model)
	assert.False(t, far.Local)
	near, ok := d.Lane("")
	require.True(t, ok)
	assert.True(t, near.Local)

	var edges []string
	for _, s := range svc.Cell().Sinks() {
		edges = append(edges, s.Edge)
	}
	assert.Contains(t, edges, "far.example.net", "the remote far lane is a sink of the cell")
}

func TestTheJournalCheckHoldsTheCallToTheLaneItsEntryRecorded(t *testing.T) {
	store := agentrun.NewMemStore()
	near := &fakeProvider{resp: openaichat.CompletionResponse{Content: "n"}}
	far := &fakeProvider{resp: openaichat.CompletionResponse{Content: "f"}}
	cfg := twoLanes(near, far)
	cfg.Journal = StoreJournal(store)
	cli, _, _ := serve(t, cfg)
	ctx := context.Background()

	journal := func(req Request, route string) Request {
		w, err := agentrun.Open(ctx, store, agentrun.Run{Conversation: "c", OwnerApp: string(appId), Coordinator: "w"})
		require.NoError(t, err)
		digest, err := req.ContentDigest()
		require.NoError(t, err)
		written, err := w.Append(ctx, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t#0", Name: digest, Turn: "t",
			Request: &agentrun.RequestMeta{Digest: digest, Route: route, RouteBy: "pin:person"}})
		require.NoError(t, err)
		req.Run, req.Journal = w.Run().Id, JournalKey(w.Run().Id, written[0].Ordinal)
		return req
	}

	req := journal(aRequest("hi"), RouteFar)
	req.Route = RouteNear
	_, err := cli.Complete(ctx, req)
	var refused *RefusedError
	require.True(t, errors.As(err, &refused), "%v", err)
	assert.Contains(t, refused.Reason, "the call goes to another lane than its request entry recorded")
	assert.EqualValues(t, 0, near.calls.Load())

	req.Route = RouteFar
	_, err = cli.Complete(ctx, req)
	require.NoError(t, err)

	// An entry that records no lane records near.
	req = journal(aRequest("again"), "")
	req.Route = RouteFar
	_, err = cli.Complete(ctx, req)
	require.True(t, errors.As(err, &refused), "%v", err)
	req.Route = ""
	_, err = cli.Complete(ctx, req)
	require.NoError(t, err)
}

func TestARouteRuleSelectsByLane(t *testing.T) {
	near := &fakeProvider{resp: openaichat.CompletionResponse{Content: "n"}}
	far := &fakeProvider{resp: openaichat.CompletionResponse{Content: "f"}}
	cfg := twoLanes(near, far)
	cfg.Ledger = ration.NewLedger()
	require.NoError(t, cfg.Ledger.Set(ration.Rule{Id: "no-far", Select: ration.Selector{Kind: ration.AccountKindRoute, Key: RouteFar},
		Kind: ration.RuleKindDeny, Author: "person", Reason: "far is off today"}))
	cli, _, _ := serve(t, cfg)
	ctx := context.Background()

	_, err := cli.Complete(ctx, Request{Route: RouteFar, Messages: userMessage()})
	var refused *RefusedError
	require.True(t, errors.As(err, &refused), "%v", err)
	assert.Equal(t, "no-far", refused.Rule)
	assert.EqualValues(t, 0, far.calls.Load())
	_, err = cli.Complete(ctx, Request{Route: RouteNear, Messages: userMessage()})
	require.NoError(t, err, "the near lane is not on the rule's account")

	k, err := ration.ParseAccountKind("route")
	require.NoError(t, err)
	assert.Equal(t, ration.AccountKindRoute, k)
}

// keyServer is an OpenAI-compatible endpoint that answers every completion
// and records the Authorization header each request carried.
type keyServer struct {
	mu   sync.Mutex
	auth []string
	srv  *httptest.Server
}

func newKeyServer(t *testing.T) (inst *keyServer) {
	inst = &keyServer{}
	inst.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		inst.mu.Lock()
		inst.auth = append(inst.auth, r.Header.Get("Authorization"))
		inst.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"x","model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	t.Cleanup(inst.srv.Close)
	return
}

func (inst *keyServer) seen() []string {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return append([]string(nil), inst.auth...)
}

func TestEachLaneSendsOnlyItsOwnKey(t *testing.T) {
	nearSrv, farSrv := newKeyServer(t), newKeyServer(t)
	cfg := Config{Endpoint: nearSrv.srv.URL + "/v1", Model: "m", ApiKey: "near-key", ContextTokens: 8192, Journal: AcceptAnyJournal{},
		Far: LaneConfig{Endpoint: farSrv.srv.URL + "/v1", Model: "big", ApiKey: "far-key", ContextTokens: 8192}}
	cli, _, _ := serve(t, cfg)
	ctx := context.Background()

	_, err := cli.Complete(ctx, Request{Route: RouteNear, Messages: userMessage()})
	require.NoError(t, err)
	_, err = cli.Complete(ctx, Request{Route: RouteFar, Messages: userMessage()})
	require.NoError(t, err)

	// Each server hears its lane's key and no other, on the completion and
	// on the question to its model list.
	for _, c := range []struct {
		srv *keyServer
		key string
	}{{nearSrv, "Bearer near-key"}, {farSrv, "Bearer far-key"}} {
		seen := c.srv.seen()
		require.NotEmpty(t, seen)
		for _, a := range seen {
			assert.Equal(t, c.key, a)
		}
	}

	// A far lane with no key of its own sends none, not the near lane's.
	noKey := newKeyServer(t)
	cfg.Far = LaneConfig{Endpoint: noKey.srv.URL + "/v1", Model: "big", ContextTokens: 8192}
	cli, _, _ = serve(t, cfg)
	_, err = cli.Complete(ctx, Request{Route: RouteFar, Messages: userMessage()})
	require.NoError(t, err)
	for _, a := range noKey.seen() {
		assert.NotContains(t, a, "near-key")
	}
}

func TestAHostWithTheFarLaneAloneSaysTheNearLaneIsMissing(t *testing.T) {
	far := &fakeProvider{resp: openaichat.CompletionResponse{Content: "f"}}
	cli, _, _ := serve(t, Config{Far: LaneConfig{Endpoint: "https://far.example.net/v1", Model: "big", Client: far}})
	ctx := context.Background()
	d, err := cli.Describe(ctx)
	require.NoError(t, err)
	assert.False(t, d.Configured, "the window offers a model from the near lane")
	assert.Equal(t, "the far lane is configured and the near lane is not; set BOXER_LLM_ENDPOINT and BOXER_LLM_MODEL", d.Reason)
	_, err = cli.Complete(ctx, Request{Messages: userMessage()})
	var refused *RefusedError
	require.True(t, errors.As(err, &refused), "%v", err)
	assert.Contains(t, refused.Reason, "the near lane is not")
	_, err = cli.Complete(ctx, Request{Route: RouteFar, Messages: userMessage()})
	require.NoError(t, err, "the far lane itself answers")
}

// A lane that states its streams carries that many calls at once: the next
// one waits in the ledger's queue, the other lane is not held, and describe
// reports the figure (ADR-0410 §SD12).
func TestALaneCarriesNoMoreCallsThanItsStreams(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 4)
	near := &fakeProvider{resp: openaichat.CompletionResponse{Content: "n"}, during: func() {
		entered <- struct{}{}
		<-release
	}}
	far := &fakeProvider{resp: openaichat.CompletionResponse{Content: "f"}}
	cfg := twoLanes(near, far)
	cfg.Streams = 1
	h := serveRation(t, cfg)
	ctx := context.Background()

	d, err := h.cli.Describe(ctx)
	require.NoError(t, err)
	nearLane, _ := d.Lane(RouteNear)
	farLane, _ := d.Lane(RouteFar)
	assert.EqualValues(t, 1, nearLane.Streams)
	assert.EqualValues(t, 0, farLane.Streams, "a lane that states none has no limit")
	rule, ok := h.svc.Ledger().Rule(StreamsRulePrefix + RouteNear)
	require.True(t, ok, "the host's rule on the near lane's account")
	assert.Equal(t, "host", rule.Author)
	_, ok = h.svc.Ledger().Rule(StreamsRulePrefix + RouteFar)
	assert.False(t, ok)

	done := make(chan Response, 2)
	for range 2 {
		go func() {
			res, cerr := h.cli.Complete(ctx, Request{Route: RouteNear, Messages: hi()})
			assert.NoError(t, cerr)
			done <- res
		}()
	}
	<-entered
	require.Eventually(t, func() bool {
		for _, a := range h.svc.Ledger().Accounts() {
			if a.Account.Kind == ration.AccountKindRoute && a.Account.Key == RouteNear && a.Waiting == 1 {
				return true
			}
		}
		return false
	}, 2*time.Second, time.Millisecond, "the second near call waits for the stream")
	assert.EqualValues(t, 1, near.calls.Load(), "one call reached the near lane's provider")

	res, err := h.cli.Complete(ctx, Request{Route: RouteFar, Messages: hi()})
	require.NoError(t, err, "the far lane is not held by the near lane's streams")
	assert.Equal(t, "f", res.Content)

	close(release)
	var queued int
	for range 2 {
		if r := <-done; r.Admission == ration.OutcomeQueued.String() {
			queued++
			assert.Equal(t, StreamsRulePrefix+RouteNear, r.Rule)
		}
	}
	assert.Equal(t, 1, queued, "one of the two waited in the queue")
	assert.EqualValues(t, 2, near.calls.Load())
}

// The streams rule is the host's: a moderator neither sets nor removes it,
// and the person is not asked to.
func TestALanesStreamsRuleIsNotAModerators(t *testing.T) {
	cfg := localCfg(&fakeProvider{resp: openaichat.CompletionResponse{Content: "ok"}})
	cfg.Streams = 1
	h := serveRation(t, cfg)
	ctx := context.Background()
	id := StreamsRulePrefix + RouteNear
	loose := ration.Rule{Id: id, Select: ration.Selector{Kind: ration.AccountKindRoute, Key: RouteNear}, Kind: ration.RuleKindConcurrency, Limit: 8}

	err := h.mod.Set(ctx, loose)
	require.ErrorIs(t, err, ErrModeratorRefused)
	assert.Contains(t, err.Error(), "BOXER_LLM_STREAMS")
	require.ErrorIs(t, h.mod.Remove(ctx, id), ErrModeratorRefused)
	_, _, err = h.mod.Ask(ctx, loose, "more streams?")
	require.ErrorIs(t, err, ErrModeratorRefused)

	rule, ok := h.svc.Ledger().Rule(id)
	require.True(t, ok)
	assert.EqualValues(t, 1, rule.Limit, "the rule stands as the deployment stated it")

	// A moderator may still hold the lane tighter with a rule of its own.
	require.NoError(t, h.mod.Set(ctx, ration.Rule{Id: "near-hold", Select: ration.Selector{Kind: ration.AccountKindRoute, Key: RouteNear},
		Kind: ration.RuleKindConcurrency, Limit: 0}))
}
