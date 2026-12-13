package llm

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

func stateNamed(rows []State, name string) (s State, found bool) {
	for _, r := range rows {
		if r.Name == name {
			return r, true
		}
	}
	return
}

// The table of states is the service's: two windows' conversations and a
// sub-run are counted where every call passes, an asker is told how many
// names beside its own are wanted and no name of another window, and a
// final call leaves no row (ADR-0420 §SD4).
func TestTheServiceCountsEveryWindowsStates(t *testing.T) {
	msg := []openaichat.Message{{Role: openaichat.ChatRoleUser, Content: "hi"}}
	p := &fakeProvider{resp: openaichat.CompletionResponse{Content: "x", InputTokens: 100}}
	cfg := localCfg(p)
	cfg.States = 2
	bus := inprocbus.NewInst(zerolog.Nop())
	svc, err := NewService(context.Background(), bus, zerolog.Nop(), cfg)
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	window := func(instance uint64) (cli *Client) {
		bc := bus.NewClient(appId, ClientCaps("test: ask"))
		bc.SetInstanceKey(instance)
		cli = NewClient(bc)
		cli.Timeout = 5 * time.Second
		return
	}
	a, b := window(1), window(2)

	for _, call := range []struct {
		cli *Client
		req Request
	}{
		{a, Request{Conversation: "conv-a", Messages: msg}},
		{a, Request{Conversation: "conv-a", SideCall: "title", Final: true, Messages: msg}},
		{a, Request{Conversation: "conv-a/subrun/k", Messages: msg}},
		{b, Request{Conversation: "conv-b", Messages: msg}},
	} {
		_, err = call.cli.Complete(context.Background(), call.req)
		require.NoError(t, err)
	}

	rows := svc.States()
	require.Len(t, rows, 3, "the final title call keeps no state")
	sub, found := stateNamed(rows, "conv-a/subrun/k")
	require.True(t, found)
	assert.Equal(t, "conv-a", sub.Parent)
	assert.Equal(t, uint64(1), sub.Instance)
	assert.True(t, sub.Wanted)
	assert.Equal(t, int32(2), sub.LaneStates)
	assert.Equal(t, int64(100), sub.PromptTokens)

	forA, err := a.States(context.Background(), "conv-a")
	require.NoError(t, err)
	require.Len(t, forA, 1, "the far lane is not configured")
	assert.Equal(t, LaneStates{Lane: RouteNear, States: 2, Source: "BOXER_LLM_STATES", Wanted: 1}, forA[0], "conv-b, and neither conv-a nor its sub-run")
	forB, err := b.States(context.Background(), "conv-b")
	require.NoError(t, err)
	assert.Equal(t, 2, forB[0].Wanted)

	// A window releases what it called under, and what is below it; the
	// other window's name is not its to release.
	b.Release("conv-a")
	assert.Len(t, svc.States(), 3)
	a.Release("conv-a")
	rows = svc.States()
	require.Len(t, rows, 1)
	assert.Equal(t, "conv-b", rows[0].Name)

	// The other window's next call tells the server.
	_, err = b.Complete(context.Background(), Request{Conversation: "conv-b", Messages: msg})
	require.NoError(t, err)
	assert.Equal(t, "conv-a,conv-a/subrun/k", p.seen.Headers[DefaultSessionHeader+SessionReleasedSuffix])

	reg := introspect.NewRegistry()
	require.NoError(t, RegisterIntrospect(reg, svc))
	prov, found := reg.Lookup(TableStates)
	require.True(t, found)
	rec, err := prov.Snapshot(context.Background(), introspect.Projection{})
	require.NoError(t, err)
	defer rec.Release()
	assert.Equal(t, int64(1), rec.NumRows())
}

// A lane that sends no name keeps no table: the server was told nothing
// it could keep a state under.
func TestALaneThatSendsNoNameCountsNoStates(t *testing.T) {
	msg := []openaichat.Message{{Role: openaichat.ChatRoleUser, Content: "hi"}}
	cfg := localCfg(&fakeProvider{resp: openaichat.CompletionResponse{Content: "x"}})
	cfg.SessionHeader = SessionHeaderNone
	cli, svc, _ := serve(t, cfg)
	_, err := cli.Complete(context.Background(), Request{Conversation: "conv-1", Messages: msg})
	require.NoError(t, err)
	assert.Empty(t, svc.States())
}

// What a name's call read again is the part of its previous prompt the
// server did not serve from state. It is the server's doing where the
// request continued the previous one, and the harness's where it did not;
// a first call, a server that reports no cached tokens and a final call
// read nothing again that could be told.
func TestATablesRereadIsThePreviousPromptNotServedFromState(t *testing.T) {
	var tab stateTable
	t0 := time.Unix(1000, 0)
	msgs := []string{"sys", "u1"}
	call := func(name string, prompt int64, cached option.Option[int32], messages []string, tools string) readAgain {
		tab.begin("near", name, false, "app", 1, t0)
		return tab.end("near", name, false, true, prompt, cached, messages, tools, t0)
	}
	grown := func(more ...string) []string { msgs = append(slices.Clone(msgs), more...); return msgs }

	assert.Equal(t, readAgain{}, call("c", 30000, option.Some(int32(0)), msgs, "t1"), "a first call reads, not again")
	assert.Equal(t, readAgain{Known: true}, call("c", 31000, option.Some(int32(30000)), grown("a1", "u2"), "t1"), "the state was held")
	assert.Equal(t, readAgain{Known: true, Reread: 31000}, call("c", 32000, option.Some(int32(0)), grown("a2", "u3"), "t1"), "the state was gone")
	msgs = []string{"sys", "summary", "u3"}
	assert.Equal(t, readAgain{Known: true, Changed: 9000}, call("c", 20000, option.Some(int32(11000)), msgs, "t1"),
		"after a cut: the request changed, and the shorter prompt bounds what counts")
	assert.Equal(t, readAgain{Known: true, Changed: 20000}, call("c", 20500, option.Some(int32(0)), grown("a3"), "t2"), "other tools change the request too")
	assert.Equal(t, readAgain{}, call("c", 21000, option.None[int32](), grown("u4"), "t2"), "nothing reported")

	rows := tab.snapshot(t0.Add(StateWantedFor-time.Second), func(string) int32 { return 0 })
	require.Len(t, rows, 1)
	assert.Equal(t, int64(31000), rows[0].RereadTokens)
	assert.Equal(t, uint64(1), rows[0].Rereads)
	assert.Equal(t, int64(29000), rows[0].ChangedTokens)
	assert.Equal(t, uint64(2), rows[0].Changes)
	assert.True(t, rows[0].Wanted)
	rows = tab.snapshot(t0.Add(StateWantedFor), func(string) int32 { return 0 })
	assert.False(t, rows[0].Wanted, "quiet for the whole time")

	// A call in flight is wanted however old, and a call that never
	// reached the server leaves no row.
	tab.begin("near", "d", false, "app", 1, t0)
	assert.Equal(t, 1, tab.wantedBeside("near", "c", t0.Add(time.Hour)))
	tab.end("near", "d", false, false, 0, option.None[int32](), nil, "", t0)
	assert.Equal(t, 0, tab.wantedBeside("near", "c", t0.Add(time.Hour)))

	// What a call took and did not deliver is carried again, first.
	tab.release([]string{"c"}, "app", 1)
	took := tab.begin("near", "e", true, "app", 1, t0)
	assert.Equal(t, []string{"c"}, took)
	tab.requeue("near", took)
	assert.Equal(t, []string{"c"}, tab.begin("near", "e", true, "app", 1, t0))

	// A name released while its call runs is told to the server when that
	// call has ended, and not before: the server's place is still in use.
	tab.begin("near", "f", false, "app", 1, t0)
	assert.Equal(t, 1, tab.release([]string{"f"}, "app", 1))
	assert.Empty(t, tab.begin("near", "e", true, "app", 1, t0))
	assert.Equal(t, 1, tab.wantedBeside("near", "c", t0), "still running")
	tab.end("near", "f", false, true, 500, option.Some(int32(0)), nil, "", t0)
	assert.Equal(t, []string{"f"}, tab.begin("near", "e", true, "app", 1, t0))
	assert.Equal(t, 0, tab.wantedBeside("near", "c", t0))
}

// What a call read again reaches the caller's reply, the call's event for
// moderators, the call record and its durable row; a request that changed
// what the server had read is counted apart from a state the server lost
// (ADR-0420 §SD5).
func TestWhatACallReadAgainReachesTheReplyTheEventAndTheRow(t *testing.T) {
	p := &fakeProvider{resp: openaichat.CompletionResponse{Content: "x", InputTokens: 30000, CachedInputTokens: option.Some(int32(0))}}
	h := serveRation(t, localCfg(p))
	ask := func(ms []openaichat.Message) (Response, CallEvent) {
		res, err := h.cli.Complete(context.Background(), Request{Conversation: "conv-1", Messages: ms})
		require.NoError(t, err)
		e, err := DecodeCallEvent(nextEvent(t, h.events, SubjectEventCall).Payload)
		require.NoError(t, err)
		return res, e
	}
	user := func(s string) openaichat.Message {
		return openaichat.Message{Role: openaichat.ChatRoleUser, Content: s}
	}
	ms := []openaichat.Message{user("one")}

	res, e := ask(ms)
	assert.False(t, res.RereadTokens.Has, "a first call: nothing to tell")
	assert.Equal(t, int64(0), e.RereadTokens)

	// The request continues the last one and the server read it all again.
	p.resp.Account = openaichat.ServerAccount{Served: option.Some(openaichat.ServedRead), EvictedTokens: option.Some(int32(4096))}
	ms = append(ms, openaichat.Message{Role: openaichat.ChatRoleAssistant, Content: "x"}, user("two"))
	res, e = ask(ms)
	assert.Equal(t, option.Some(int64(30000)), res.RereadTokens)
	assert.Equal(t, option.Some(int64(0)), res.ChangedTokens)
	assert.Equal(t, int64(30000), e.RereadTokens)
	assert.Equal(t, int64(0), e.ChangedTokens)
	assert.Equal(t, openaichat.ServedRead, e.Served)
	assert.Equal(t, int64(4096), e.EvictedTokens)

	// The request no longer begins as the last one did: the harness's doing.
	res, e = ask([]openaichat.Message{user("a summary"), user("three")})
	assert.Equal(t, option.Some(int64(0)), res.RereadTokens)
	assert.Equal(t, option.Some(int64(30000)), res.ChangedTokens)
	assert.Equal(t, int64(0), e.RereadTokens)
	assert.Equal(t, int64(30000), e.ChangedTokens)

	recs := h.svc.Calls()
	rec := recs[len(recs)-1]
	assert.Equal(t, option.Some(int64(30000)), rec.ChangedTokens)
	row := RowOf(rec, false)
	assert.Equal(t, option.Some(uint64(0)), row.RereadTokens)
	assert.Equal(t, option.Some(uint64(30000)), row.ChangedTokens)
	assert.False(t, RowOf(recs[0], false).RereadTokens.Has, "the first call's row says nothing")
}

// A lane whose deployment sets no states number takes the one its server
// reports on the model list; the deployment's own number comes first, and
// a server that says nothing leaves it unknown (ADR-0420 §SD1).
func TestALanesStatesComeFromTheModelListWhereNoneIsSet(t *testing.T) {
	url := modelList(t, `{"data":[{"id":"m","context_length":65536,"states":2}]}`)
	n, err := ProbeStates(context.Background(), http.DefaultClient, url, "k", "m")
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	for _, body := range []string{`{"data":[{"id":"m"}]}`, `{"data":[{"id":"m","states":0}]}`, `{"data":[{"id":"m","states":1.5}]}`, `{"data":[{"id":"m","states":"2"}]}`} {
		n, err = ProbeStates(context.Background(), http.DefaultClient, modelList(t, body), "k", "m")
		require.NoError(t, err)
		assert.EqualValues(t, 0, n, body)
	}

	near := func(cfg Config) LaneDescription {
		svc, err := NewService(context.Background(), inprocbus.NewInst(zerolog.Nop()), zerolog.Nop(), cfg)
		require.NoError(t, err)
		t.Cleanup(svc.Close)
		var d LaneDescription
		require.Eventually(t, func() bool {
			d, _ = svc.Describe().Lane(RouteNear)
			return d.ContextTokens > 0
		}, 5*time.Second, 10*time.Millisecond, "the probes answered")
		require.Eventually(t, func() bool {
			d, _ = svc.Describe().Lane(RouteNear)
			return d.States > 0
		}, 5*time.Second, 10*time.Millisecond)
		return d
	}
	// The test's model list is on loopback, so the lane sends names.
	d := near(Config{Endpoint: url, Model: "m", ApiKey: "k", Journal: AcceptAnyJournal{}})
	assert.EqualValues(t, 2, d.States)
	assert.Equal(t, "endpoint: states", d.StatesSource)
	assert.Equal(t, DefaultSessionHeader, d.SessionHeader, "the lane says which header names its calls")
	d = near(Config{Endpoint: url, Model: "m", ApiKey: "k", States: 1, Journal: AcceptAnyJournal{}})
	assert.EqualValues(t, 1, d.States)
	assert.Equal(t, "BOXER_LLM_STATES", d.StatesSource)
}
