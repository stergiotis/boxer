package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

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

	assert.Equal(t, []string{"Bearer near-key"}, nearSrv.seen())
	assert.Equal(t, []string{"Bearer far-key"}, farSrv.seen())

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
