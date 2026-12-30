package agent

import (
	"context"
	"iter"
	"strconv"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore/chstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	"github.com/stergiotis/boxer/public/storage/recordstore"
	"github.com/stergiotis/boxer/public/storage/recordstore/chexec"
)

// trailOnLocal is a trail recorder over a fresh boxer.facts on
// clickhouse-local; the test is skipped where there is no clickhouse.
func trailOnLocal(t *testing.T) (rec *trail.Recorder) {
	t.Helper()
	exec, err := chexec.NewLocalExecutor(t.TempDir(), nil)
	if err != nil {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	ctx := context.Background()
	setup, err := chstore.ComposeSetupSQL(chstore.Config{Database: factsschema.DatabaseName, Table: factsschema.TableName}, "")
	require.NoError(t, err)
	for stmt := range strings.SplitSeq(setup, ";") {
		if stmt = strings.TrimSpace(stmt); stmt != "" {
			require.NoError(t, exec.Exec(ctx, stmt))
		}
	}
	rec = trail.NewRecorder(exec, "run-test", zerolog.Nop())
	t.Cleanup(rec.Close)
	return
}

// Over clickhouse-local: every decision and every final phase lands as an
// agentAction row on the trail (ADR-0269 §SD9), flushed off the call's
// path and at shutdown, each with the context components that join it to
// the rest (ADR-0277 §SD1); and the grant leaves its events.
func TestActionRecordLandsOnTheTrail(t *testing.T) {
	ctx := context.Background()
	rec := trailOnLocal(t)
	r := newRigWith(t, func(cfg *Config) { cfg.TestGrants, cfg.Trail = true, rec })
	require.True(t, r.svc.Durable())
	g, err := r.cli.Request(ctx, GrantRequest{Plan: "edit the doc", Conversation: "chat-1",
		Entries: []GrantEntry{{Instance: r.docKey, Mode: ModeAct}}})
	require.NoError(t, err)
	r.call(g, "q", "get_text", "{}")
	// A model's tool call: keyed by the coordinator, with the model call
	// that asked for it and the provider's own id beside the key.
	key := trail.ToolKey("llm-1", 0)
	_, err = r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: r.docKey, Operation: "set_text", Args: `{"text":"agent"}`,
		Key: key, Turn: "turn-1", ModelCall: "llm-1", ToolCall: "call_0", ToolIndex: 0})
	require.NoError(t, err)
	r.host.frame(7)
	r.host.frame(7)
	_, err = r.cli.Status(ctx, g.Handle, key, 0)
	require.NoError(t, err)
	require.NoError(t, r.cli.Stop(ctx, g.Handle))
	want := len(r.svc.Actions())
	r.svc.Close() // flushes what is buffered

	rows, err := rec.Scan(func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error] {
		return st.ScanAgentAction(ctx, recordstore.ScanOpts{})
	})
	require.NoError(t, err)
	assert.Len(t, rows, want)
	var finals, caused int
	for _, ent := range rows {
		row := ent.AgentAction.Val
		assert.Equal(t, "agentAction", row.Kind)
		assert.True(t, row.Test)
		require.True(t, ent.Origin.Has)
		assert.Equal(t, "run-test", ent.Origin.Val.Run, "the run is on every row")
		assert.NotEmpty(t, ent.Origin.Val.App, "the coordinator is the row's origin")
		require.True(t, ent.Delegation.Has)
		assert.Equal(t, g.Task, ent.Delegation.Val.Task)
		require.True(t, ent.Conversation.Has)
		assert.Equal(t, "chat-1", ent.Conversation.Val.Conversation)
		if row.Decision == "final" {
			finals++
			assert.True(t, ent.Delegation.Val.Call.Has, "a routed call names the dispatcher's call id")
		}
		if row.Key == key {
			caused++
			require.True(t, ent.Cause.Has)
			assert.Equal(t, "llm-1", ent.Cause.Val.ModelCall)
			assert.Equal(t, "call_0", ent.Cause.Val.ToolCall.Val)
			assert.Equal(t, "turn-1", ent.Conversation.Val.Turn.Val)
		} else {
			assert.False(t, ent.Cause.Has)
		}
	}
	assert.Equal(t, 2, finals, "the query and the command each reached a final phase")
	assert.Equal(t, 2, caused, "the tool call's dispatch row and its final row")

	grants, err := rec.Scan(func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error] {
		return st.ScanAgentGrant(ctx, recordstore.ScanOpts{})
	})
	require.NoError(t, err)
	var events []string
	for _, ent := range grants {
		row := ent.AgentGrant.Val
		events = append(events, row.Event)
		assert.Equal(t, "edit the doc", row.Plan)
		assert.Equal(t, trail.ContentDigest("edit the doc"), row.PlanDigest)
		assert.Equal(t, "chat-1", ent.Conversation.Val.Conversation)
		assert.Equal(t, g.Task, ent.Delegation.Val.Task)
		if row.Event == trail.GrantEventApproved {
			assert.Equal(t, "host", row.DecidedBy, "a test grant stands in for the person")
			assert.Len(t, row.Entries, 1)
		}
	}
	assert.ElementsMatch(t, []string{trail.GrantEventApproved, trail.GrantEventEnded}, events)
}

// A repeated key returns the first outcome, so a coordinator keys a tool
// call by the model call and its index: two replies that carry the same
// provider id are still two calls (ADR-0277 §SD6).
func TestToolKeysDifferAcrossReplies(t *testing.T) {
	r := newRig(t, true)
	g := r.grant(ModeAct)
	ctx := context.Background()
	call := func(modelCall string) Outcome {
		out, err := r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: r.docKey, Operation: "get_text", Args: "{}",
			Key: trail.ToolKey(modelCall, 0), ModelCall: modelCall, ToolCall: "call_0"})
		require.NoError(t, err)
		return out
	}
	call("llm-1")
	call("llm-2")
	var keys []string
	for _, a := range r.svc.Actions() {
		if a.Decision == "dispatch" {
			keys = append(keys, a.Key)
			assert.Equal(t, "call_0", a.ToolCallId)
		}
	}
	assert.Equal(t, []string{"llm-1#0", "llm-2#0"}, keys, "the same provider id, two dispatches")
}

// Over clickhouse-local: what the model asked for outside a window — a
// describe, a help read, a grant — names the model call that asked; a
// call's title and reason ride its dispatch row; the person's change
// pauses the task once and the next turn resumes it; a stop from the
// coordinator's button is the person's (ADR-0277 §SD1).
func TestTheTrailNamesWhatAskedAndWhoDecided(t *testing.T) {
	ctx := context.Background()
	rec := trailOnLocal(t)
	r := newRigWith(t, func(cfg *Config) { cfg.Coordinators, cfg.Trail = []string{"test.coordinator"}, rec })
	ask := func(i int) Asked {
		return Asked{Key: trail.ToolKey("llm-1", i), Conversation: "chat-1", Turn: "turn-1", ModelCall: "llm-1",
			ToolCall: "call_" + strconv.Itoa(i), ToolIndex: uint32(i)}
	}
	_, err := r.cli.Describe(ctx, DescribeRequest{Asked: ask(0)})
	require.NoError(t, err)
	_, err = r.cli.Describe(ctx, DescribeRequest{})
	require.NoError(t, err, "the coordinator's own read")
	_, err = r.cli.Help(ctx, HelpRequest{App: string(docAppId), Asked: ask(1)})
	require.NoError(t, err)
	got := make(chan Grant, 1)
	go func() {
		g, gerr := r.cli.Request(ctx, GrantRequest{Plan: "edit the doc", Conversation: "chat-1",
			Entries: []GrantEntry{{Instance: r.docKey, Mode: ModeAct}}, Asked: ask(2)})
		assert.NoError(t, gerr)
		got <- g
	}()
	r.person(true, nil)
	g := <-got
	a := ask(3)
	_, err = r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: r.docKey, Operation: "get_text", Args: "{}", Key: a.Key,
		Title: "Reading\nthe doc", Reason: "to see what is there", Turn: a.Turn, ModelCall: a.ModelCall, ToolCall: a.ToolCall, ToolIndex: a.ToolIndex})
	require.NoError(t, err)
	r.host.person(r.docKey, func(d *doc) { d.text = "the person's" })
	r.host.frame(r.docKey)
	r.host.person(r.docKey, func(d *doc) { d.text = "the person's again" })
	r.host.frame(r.docKey)
	_, err = r.cli.TurnAsked(ctx, g.Handle, Asked{Conversation: "chat-1", Turn: "turn-2"})
	require.NoError(t, err)
	require.NoError(t, r.cli.Detach(ctx, g.Handle, r.docKey))
	require.NoError(t, r.cli.StopWith(ctx, g.Handle, StopRequest{ByPerson: true, Reason: "the person stopped it in the chat"}))
	r.svc.Close()

	actions, err := rec.Scan(func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error] {
		return st.ScanAgentAction(ctx, recordstore.ScanOpts{})
	})
	require.NoError(t, err)
	byOp := map[string][]*trail.TrailEntity{}
	for _, ent := range actions {
		byOp[ent.AgentAction.Val.Operation] = append(byOp[ent.AgentAction.Val.Operation], ent)
	}
	for i, op := range []string{"describe", "help"} {
		require.Len(t, byOp[op], 1, "%s: one row, and none for the coordinator's own read", op)
		ent := byOp[op][0]
		assert.Equal(t, "final", ent.AgentAction.Val.Decision)
		assert.Equal(t, "completed", ent.AgentAction.Val.Phase)
		require.True(t, ent.Cause.Has)
		assert.Equal(t, "llm-1", ent.Cause.Val.ModelCall)
		assert.Equal(t, uint32(i), ent.Cause.Val.ToolIndex)
		require.True(t, ent.Conversation.Has)
		assert.Equal(t, "chat-1", ent.Conversation.Val.Conversation)
		assert.Equal(t, "turn-1", ent.Conversation.Val.Turn.Val)
		assert.False(t, ent.Delegation.Has, "no task held it")
	}
	for _, ent := range byOp["get_text"] {
		row := ent.AgentAction.Val
		if row.Decision == "dispatch" {
			assert.Equal(t, []string{"Reading the doc"}, row.CallTitle, "one line")
			assert.Equal(t, []string{"to see what is there"}, row.CallReason)
		} else {
			assert.Empty(t, row.CallTitle, "the final row does not repeat it")
		}
	}

	grants, err := rec.Scan(func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error] {
		return st.ScanAgentGrant(ctx, recordstore.ScanOpts{})
	})
	require.NoError(t, err)
	byEvent := map[string][]*trail.TrailEntity{}
	for _, ent := range grants {
		byEvent[ent.AgentGrant.Val.Event] = append(byEvent[ent.AgentGrant.Val.Event], ent)
	}
	require.Len(t, byEvent[trail.GrantEventRequested], 1)
	req := byEvent[trail.GrantEventRequested][0]
	require.True(t, req.Cause.Has, "the request names the model call that asked")
	assert.Equal(t, uint32(2), req.Cause.Val.ToolIndex)
	assert.Equal(t, "turn-1", req.Conversation.Val.Turn.Val)
	require.True(t, req.AgentGrant.Val.Request.Has, "the request names itself")
	assert.False(t, req.Delegation.Has, "no task yet")
	require.Len(t, byEvent[trail.GrantEventApproved], 1)
	approved := byEvent[trail.GrantEventApproved][0]
	assert.Equal(t, req.AgentGrant.Val.Request, approved.AgentGrant.Val.Request, "the decision names the request it answers")
	require.True(t, approved.Cause.Has, "and the model call that asked")
	assert.Equal(t, uint32(2), approved.Cause.Val.ToolIndex)
	require.True(t, approved.Delegation.Has)
	assert.Equal(t, g.Task, approved.Delegation.Val.Task, "so the request joins the task it started")
	assert.Equal(t, "edit the doc", approved.AgentGrant.Val.Plan)
	require.Len(t, byEvent[trail.GrantEventPaused], 1, "two changes, one pause")
	paused := byEvent[trail.GrantEventPaused][0].AgentGrant.Val
	assert.Equal(t, "person", paused.DecidedBy)
	assert.Contains(t, paused.Reason[0], "window "+strconv.FormatUint(r.docKey, 10))
	require.Len(t, byEvent[trail.GrantEventResumed], 1)
	resumed := byEvent[trail.GrantEventResumed][0]
	assert.Equal(t, "coordinator", resumed.AgentGrant.Val.DecidedBy)
	assert.Equal(t, "turn-2", resumed.Conversation.Val.Turn.Val)
	require.Len(t, byEvent[trail.GrantEventDetached], 1, "the window left the grant")
	detached := byEvent[trail.GrantEventDetached][0].AgentGrant.Val
	assert.Equal(t, "coordinator", detached.DecidedBy)
	assert.Empty(t, detached.Entries, "the grant as it stands after")
	require.Len(t, byEvent[trail.GrantEventEnded], 1)
	ended := byEvent[trail.GrantEventEnded][0].AgentGrant.Val
	assert.Equal(t, "person", ended.DecidedBy)
	assert.Equal(t, []string{"the person stopped it in the chat"}, ended.Reason)
}

// Over clickhouse-local: a capture leaves one agentCapture row (ADR-0281
// §SD6) — a permitted one with its decision, obligations and digests, a
// denied one with the reason — joined to the task like an action.
func TestTheCaptureRecordLandsOnTheTrail(t *testing.T) {
	exec, err := chexec.NewLocalExecutor(t.TempDir(), nil)
	if err != nil {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	ctx := context.Background()
	setup, err := chstore.ComposeSetupSQL(chstore.Config{Database: factsschema.DatabaseName, Table: factsschema.TableName}, "")
	require.NoError(t, err)
	for stmt := range strings.SplitSeq(setup, ";") {
		if stmt = strings.TrimSpace(stmt); stmt != "" {
			require.NoError(t, exec.Exec(ctx, stmt))
		}
	}
	rec := trail.NewRecorder(exec, "run-test", zerolog.Nop())
	defer rec.Close()
	r := newRigWith(t, func(cfg *Config) { cfg.TestGrants, cfg.Trail = true, rec })
	g := r.grant(ModeObserve)
	out, err := r.cli.CaptureWith(ctx, CaptureRequest{Handle: g.Handle, Instances: []uint64{7}, Format: CaptureFormatPng, Key: "png",
		Asked: Asked{Conversation: "chat-1", Turn: "turn-1", ModelCall: "llm-1", ToolCall: "call_0", ToolIndex: 1}})
	require.NoError(t, err)
	require.Equal(t, "completed", out.Phase, out.Reason)
	out, err = r.cli.CaptureWith(ctx, CaptureRequest{Handle: g.Handle, Instances: []uint64{7}, Format: "gif", Key: "gif"})
	require.NoError(t, err)
	require.Equal(t, "refused", out.Phase)
	r.svc.Close()

	rows, err := rec.Scan(func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error] {
		return st.ScanAgentCapture(ctx, recordstore.ScanOpts{})
	})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	byFormat := map[string]trail.AgentCapture{}
	for _, ent := range rows {
		byFormat[ent.AgentCapture.Val.Format] = ent.AgentCapture.Val
		require.True(t, ent.Delegation.Has)
		assert.Equal(t, g.Task, ent.Delegation.Val.Task)
	}
	png := byFormat["png"]
	// The capture row joins its action rows on the dispatcher's call, and
	// the model call that asked through its Cause.
	actions, err := rec.Scan(func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error] {
		return st.ScanAgentAction(ctx, recordstore.ScanOpts{})
	})
	require.NoError(t, err)
	for _, ent := range rows {
		if ent.AgentCapture.Val.Format != CaptureFormatPng {
			continue
		}
		require.True(t, ent.Delegation.Val.Call.Has, "the capture names the dispatcher's call")
		require.True(t, ent.Cause.Has)
		assert.Equal(t, "llm-1", ent.Cause.Val.ModelCall)
		assert.Equal(t, uint32(1), ent.Cause.Val.ToolIndex)
		var joined int
		for _, a := range actions {
			if a.AgentAction.Val.Key == "png" {
				require.True(t, a.Delegation.Val.Call.Has)
				assert.Equal(t, ent.Delegation.Val.Call.Val, a.Delegation.Val.Call.Val)
				joined++
			}
		}
		assert.Positive(t, joined, "the capture's action rows share its call")
	}
	assert.Equal(t, "permit", png.Decision)
	assert.Equal(t, "grant", png.Policy)
	assert.Equal(t, []string{"scope@1"}, png.Obligations)
	assert.Equal(t, []uint64{7}, png.Windows)
	assert.Equal(t, "completed", png.Phase)
	assert.Len(t, png.Digest, 64)
	assert.Positive(t, png.Bytes)
	gif := byFormat["gif"]
	assert.Equal(t, "deny", gif.Decision)
	assert.Equal(t, "refused", gif.Phase)
	require.Len(t, gif.Reason, 1)
	assert.Contains(t, gif.Reason[0], "svg, png, jpeg or tree")
}

// Over clickhouse-local: a coordinator's report of a view leaves one
// agentDisclosure row (ADR-0287 §SD6) — the image's digest and its
// capture's, the level and who decided, joined to the task and the model
// call that asked; a report from an app that is no coordinator, or one that
// claims a shown view the chat decided, is refused and leaves none.
func TestTheDisclosureRecordLandsOnTheTrail(t *testing.T) {
	exec, err := chexec.NewLocalExecutor(t.TempDir(), nil)
	if err != nil {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	ctx := context.Background()
	setup, err := chstore.ComposeSetupSQL(chstore.Config{Database: factsschema.DatabaseName, Table: factsschema.TableName}, "")
	require.NoError(t, err)
	for stmt := range strings.SplitSeq(setup, ";") {
		if stmt = strings.TrimSpace(stmt); stmt != "" {
			require.NoError(t, exec.Exec(ctx, stmt))
		}
	}
	rec := trail.NewRecorder(exec, "run-test", zerolog.Nop())
	defer rec.Close()
	r := newRigWith(t, func(cfg *Config) {
		cfg.TestGrants, cfg.Trail, cfg.Coordinators = true, rec, []string{"test.coordinator"}
	})
	g := r.grant(ModeObserve)
	shown := Disclosure{Handle: g.Handle, Conversation: "conv-1", Asked: Asked{Turn: "turn-1", ModelCall: "call-1", ToolCall: "v1", ToolIndex: 2},
		Image: "corner.png", Digest: strings.Repeat("a", 64), RootDigest: strings.Repeat("b", 64), Source: "crop",
		Width: 240, Height: 120, Bytes: 999, Level: PixelsAskOnce, LocalOnly: true,
		Decision: DisclosureShown, DecidedBy: DecidedByConsent, Endpoint: "m · 127.0.0.1 · on this machine"}
	require.NoError(t, r.cli.Disclose(ctx, shown))
	declined := Disclosure{Conversation: "conv-1", Asked: Asked{Turn: "turn-1"}, Image: "screenshot-1.png",
		Digest: strings.Repeat("c", 64), RootDigest: strings.Repeat("c", 64), Source: "capture", Level: PixelsAskEach,
		Decision: DisclosureDeclined, DecidedBy: DecidedByPerson}
	require.NoError(t, r.cli.Disclose(ctx, declined))

	bad := shown
	bad.DecidedBy = DecidedByChat
	assert.Error(t, r.cli.Disclose(ctx, bad), "a shown view is let through by the person, a consent or the setting")
	other := NewClient(r.bus.NewClient("test.other", ClientCaps("test.other", "test: not a coordinator")))
	err = other.Disclose(ctx, shown)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "coordinator")
	odd := declined
	odd.DecidedBy = DecidedBySetting
	assert.Error(t, r.cli.Disclose(ctx, odd), "only the person declines")
	var refusedReports []ActionRecord
	for _, a := range r.svc.Actions() {
		if a.Operation == "disclose" {
			refusedReports = append(refusedReports, a)
		}
	}
	require.Len(t, refusedReports, 3, "every refused report is a row of the actions file")
	assert.Equal(t, "refused", refusedReports[1].Phase)
	assert.Equal(t, "test.other", string(refusedReports[1].Actor))
	assert.Contains(t, refusedReports[1].Reason, "coordinator")
	r.svc.Close()

	rows, err := rec.Scan(func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error] {
		return st.ScanAgentDisclosure(ctx, recordstore.ScanOpts{})
	})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	byDecision := map[string]*trail.TrailEntity{}
	for _, ent := range rows {
		byDecision[ent.AgentDisclosure.Val.Decision] = ent
	}
	s := byDecision[DisclosureShown]
	require.NotNil(t, s)
	d := s.AgentDisclosure.Val
	assert.Equal(t, "corner.png", d.Image)
	assert.Equal(t, strings.Repeat("b", 64), d.RootDigest)
	assert.Equal(t, "crop", d.Source)
	assert.Equal(t, "ask once per image", d.Level)
	assert.True(t, d.LocalOnly)
	assert.Equal(t, DecidedByConsent, d.DecidedBy)
	assert.Equal(t, []string{"m · 127.0.0.1 · on this machine"}, d.Endpoint)
	require.True(t, s.Delegation.Has)
	assert.Equal(t, g.Task, s.Delegation.Val.Task)
	require.True(t, s.Cause.Has)
	assert.Equal(t, "call-1", s.Cause.Val.ModelCall)
	assert.Equal(t, uint32(2), s.Cause.Val.ToolIndex)
	require.True(t, s.Conversation.Has)
	assert.Equal(t, "conv-1", s.Conversation.Val.Conversation)
	dd := byDecision[DisclosureDeclined]
	require.NotNil(t, dd)
	assert.False(t, dd.Delegation.Has, "no task named: none joined")
	assert.Equal(t, DecidedByPerson, dd.AgentDisclosure.Val.DecidedBy)
}
