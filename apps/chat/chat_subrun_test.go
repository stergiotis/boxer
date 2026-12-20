package chat

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// gatedModel is a scripted model whose calls wait until the test opens the
// gate, so a sub-run outlasts the call wait.
type gatedModel struct {
	*scriptedModel
	gate chan struct{}
}

func (inst *gatedModel) Complete(ctx context.Context, req openaichat.CompletionRequest) (openaichat.CompletionResponse, error) {
	select {
	case <-inst.gate:
	case <-ctx.Done():
		return openaichat.CompletionResponse{}, ctx.Err()
	}
	return inst.scriptedModel.Complete(ctx, req)
}

// subrunRig is a conversation with the artefact on and Apps off — no task —
// over two lanes: the conversation on near, its sub-runs pinned to far,
// each lane its own scripted client.
type subrunRig struct {
	coord *coordinator
	cli   *llm.Client
	svc   *llm.Service
	conv  *conversation
	near  *scriptedModel
	far   *gatedModel
}

func newSubrunRig(t *testing.T, near []openaichat.CompletionResponse, far []openaichat.CompletionResponse, change ...func(l *subrunLimits)) (r *subrunRig) {
	t.Helper()
	return newSubrunRigWithStates(t, 0, 0, near, far, change...)
}

// newSubrunRigWithStates is newSubrunRig on a host whose deployment says
// how many states each lane's server keeps (0 for unknown).
func newSubrunRigWithStates(t *testing.T, nearStates int32, farStates int32, near []openaichat.CompletionResponse, far []openaichat.CompletionResponse, change ...func(l *subrunLimits)) (r *subrunRig) {
	t.Helper()
	shortWait(t)
	r = &subrunRig{near: &scriptedModel{replies: near}, far: &gatedModel{scriptedModel: &scriptedModel{replies: far}, gate: make(chan struct{})}}
	bus := inprocbus.NewInst(zerolog.Nop())
	store := agentrun.NewMemStore()
	svc, err := llm.NewService(context.Background(), bus, zerolog.Nop(), llm.Config{Journal: llm.StoreJournal(store), Endpoint: "http://127.0.0.1:1234/v1", Model: "small", Client: r.near, States: nearStates,
		Far: llm.LaneConfig{Endpoint: "http://127.0.0.1:1235/v1", Model: "big", Client: r.far, States: farStates}})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	r.svc = svc
	chatBus := bus.NewClient(ManifestId, manifest.Caps)
	r.cli = llm.NewClient(chatBus)
	r.cli.Timeout = 10 * time.Second
	r.conv = newConversation()
	r.coord = newCoordinator(agent.NewClient(chatBus), nil, r.conv.id)
	r.coord.store = store
	r.coord.offer(false, false)
	r.conv.art.setPolicy(artPolicy{write: true})
	r.coord.offerArtefact(r.conv.art)
	d := svc.Describe()
	r.coord.setRoute(d.EndpointHost, d.Local, d.ContextTokens)
	r.coord.setLanes(d)
	lim := subrunLimitsOf(profileNow(), &SubrunsPreset{Lane: llm.RouteFar})
	for _, f := range change {
		f(&lim)
	}
	r.coord.setSubruns(true, lim)
	return
}

func (inst *subrunRig) open() { close(inst.far.gate) }

func (inst *subrunRig) seen(m *scriptedModel) []openaichat.CompletionRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]openaichat.CompletionRequest(nil), m.seen...)
}

// waitCompleted waits for n completed entries in the conversation's run.
func (inst *subrunRig) waitCompleted(t *testing.T, n int) (out []agentrun.Entry) {
	t.Helper()
	require.Eventually(t, func() bool { out = entriesOf(inst.coord.journalNow(), agentrun.KindCompleted); return len(out) >= n }, 5*time.Second, 5*time.Millisecond)
	return
}

// wake runs the turn a waiting completion starts.
func (inst *subrunRig) wake(t *testing.T) openaichat.CompletionRequest {
	t.Helper()
	require.Eventually(t, func() bool { return inst.coord.wakeDue() }, 5*time.Second, 5*time.Millisecond)
	w := newConversation().requestWake()
	w.Conversation, w.Turn = inst.conv.id, "wake-1"
	_, err := runTurn(context.Background(), inst.cli, inst.coord, w, nil)
	require.NoError(t, err)
	s := inst.seen(inst.near)
	return s[len(s)-1]
}

const countBrief = "Count the lines of the artefact that start with a dash and answer with the number."

func TestSubrunsOffLeaveTheFingerprintsAsTheyWere(t *testing.T) {
	p := defaultProfile()
	fp := p.Fingerprint()
	require.Len(t, fp, 64)
	assert.Equal(t, fp, defaultProfile().Fingerprint(), "structural compatibility fingerprint is deterministic")
	runOff := runFingerprint(fp, agentrun.TierRed, "")
	require.Len(t, runOff, 64)
	assert.NotEqual(t, fp, p.ProseDigest(), "structural compatibility key and prose digest are separate")
	require.Len(t, promptFingerprint(), 64)

	// Changing a sub-run limit leaves the base profile fingerprint untouched
	// when sub-runs are off, and moves subrunFingerprint when on.
	p2 := p
	p2.SubrunsMax = p.SubrunsMax + 1
	assert.Equal(t, fp, p2.Fingerprint(), "sub-run limits stay outside the base profile fingerprint")
	on1 := subrunFingerprint(runOff, p)
	on2 := subrunFingerprint(runOff, p2)
	assert.NotEqual(t, runOff, on1, "with sub-runs on the run fingerprint folds them in")
	assert.NotEqual(t, on1, on2, "changing a sub-run limit moves subrunFingerprint")

	c := newCoordinator(nil, nil, "c")
	for _, tl := range c.tools(context.Background()) {
		assert.NotEqual(t, "subrun", tl.Name, "off: the tool is not offered")
	}
}

func TestASubRunStartsFreshAndItsAnswerWakesTheConversation(t *testing.T) {
	r := newSubrunRig(t, []openaichat.CompletionResponse{
		toolCall("s1", "subrun", `{"brief":"`+countBrief+`","title":"count dashes"}`),
		{Content: "the count is on its way", FinishReason: "stop"},
		{Content: "There are two.", FinishReason: "stop"},
	}, []openaichat.CompletionResponse{
		toolCall("r1", "artefact_read", `{}`),
		{Content: "2\nAssumptions: none", FinishReason: "stop"},
	})
	require.NoError(t, func() error {
		_, err := r.conv.art.commit(0, artRevision{text: "- one\n- two\nthe secret word is PELICAN\n", source: revSourceModel})
		return err
	}())
	req := r.conv.request("remember: the word is ALBATROSS, then count the dashes")
	_, err := runTurn(context.Background(), r.cli, r.coord, req, nil)
	require.NoError(t, err)
	running, _ := r.coord.pendingNow()
	assert.Equal(t, 1, running, "the sub-run outlasts the wait: pending")
	r.open()
	completed := r.waitCompleted(t, 1)
	assert.Equal(t, subrunAnswered, completed[0].Form)
	assert.Contains(t, completed[0].Body, "2")
	assert.Contains(t, completed[0].Body, "artefact revisions it wrote: none")

	far := r.seen(r.far.scriptedModel)
	require.NotEmpty(t, far)
	for _, q := range far {
		for _, m := range q.Messages {
			assert.NotContains(t, m.Content, "ALBATROSS", "nothing of the conversation's history reaches the sub-run")
			assert.NotContains(t, m.Content, "count the dashes\"", "")
		}
	}
	first := far[0]
	// The sub-run section, the brief, and the host's snapshot of the shared
	// document: nothing of the conversation's history.
	require.Len(t, first.Messages, 3)
	assert.Equal(t, openaichat.ChatRoleSystem, first.Messages[2].Role)
	assert.Contains(t, first.Messages[2].Content, "The artefact is at revision 1")
	assert.Equal(t, openaichat.ChatRoleSystem, first.Messages[0].Role)
	assert.Equal(t, subrunPrompt, first.Messages[0].Content)
	assert.Equal(t, openaichat.ChatRoleUser, first.Messages[1].Role)
	assert.Contains(t, first.Messages[1].Content, countBrief)
	for _, tl := range first.Tools {
		assert.True(t, subrunTools[tl.Name], tl.Name)
		assert.NotContains(t, []string{"subrun", "ask_user", "request_access"}, tl.Name)
	}

	last := r.wake(t)
	var told bool
	for _, m := range last.Messages {
		if strings.Contains(m.Content, "Work you started earlier has settled") && strings.Contains(m.Content, "count dashes") {
			told = true
			assert.Contains(t, m.Content, "artefact revisions it wrote: none")
		}
	}
	assert.True(t, told, "the woken turn's request carries the sub-run's answer: %+v", last.Messages)
	assert.Empty(t, projection.CheckNotifications(r.coord.journalNow().Entries()))
	// The sub-run's row names its parent.
	var child agentrun.Run
	runs, _ := r.coord.store.ListRuns(context.Background(), r.coord.ownerApp(), 0)
	for _, run := range runs {
		if run.ParentRun != 0 {
			child = run
		}
	}
	assert.Equal(t, r.coord.journalNow().Run().Id, child.ParentRun)
	for _, own := range ownRuns(runs, "") {
		assert.Zero(t, own.ParentRun, "a sub-run is not listed as a conversation")
	}
	assert.Equal(t, completed[0].Key, child.ParentKey)
	// Rations and the trail see the sub-run's calls under its purpose and
	// its lane, as a conversation of its own.
	var subCalls int
	for _, c := range r.svc.Calls() {
		if c.Purpose == lanePurposeSubrun {
			subCalls++
			assert.Equal(t, llm.RouteFar, c.Route)
			assert.NotEqual(t, r.conv.id, c.Conversation)
		} else {
			assert.Equal(t, llm.RouteNear, c.Route)
		}
	}
	assert.Equal(t, 2, subCalls)
}

func TestTheRecordListsTheRevisionsASubRunWroteNotWhatItSays(t *testing.T) {
	t.Run("a claim of a write it did not make", func(t *testing.T) {
		r := newSubrunRig(t, []openaichat.CompletionResponse{toolCall("s1", "subrun", `{"brief":"add a line","artefact":"write"}`), {Content: "ok", FinishReason: "stop"}},
			[]openaichat.CompletionResponse{{Content: "I wrote revision 7.\nAssumptions: none", FinishReason: "stop"}})
		_, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
		require.NoError(t, err)
		r.open()
		completed := r.waitCompleted(t, 1)
		assert.Contains(t, completed[0].Body, "artefact revisions it wrote: none")
	})
	t.Run("two writes", func(t *testing.T) {
		r := newSubrunRig(t, []openaichat.CompletionResponse{toolCall("s1", "subrun", `{"brief":"add two lines","artefact":"write"}`), {Content: "ok", FinishReason: "stop"}},
			[]openaichat.CompletionResponse{
				toolCall("w1", "artefact_write", `{"base_revision":0,"text":"- a\n"}`),
				toolCall("w2", "artefact_write", `{"base_revision":1,"text":"- a\n- b\n"}`),
				{Content: "done\nAssumptions: none", FinishReason: "stop"}})
		_, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
		require.NoError(t, err)
		r.open()
		completed := r.waitCompleted(t, 1)
		assert.Contains(t, completed[0].Body, "artefact revisions it wrote: 1, 2")
		n, text := r.conv.art.head()
		assert.Equal(t, 2, n)
		assert.Equal(t, "- a\n- b\n", stripChat(text))
	})
}

// stripChat drops the chat's frontmatter stamp from an artefact's text.
func stripChat(text string) string {
	if i := strings.Index(text, "---\n\n"); strings.HasPrefix(text, "---\n") && i > 0 {
		return text[i+5:]
	}
	return text
}

func TestTheRepeatGuard(t *testing.T) {
	c := newCoordinator(nil, nil, "c")
	c.conversation = "c"
	art := newArtefact()
	c.offerArtefact(art)
	c.subrunHistory = []subrunRecord{{key: "k1", brief: normalBrief("count   the\nlines"), revision: 0, form: subrunAnswered}}
	_, rep := c.repeatOf(subrunKindWork, subrunGivenDefault, "count the lines")
	assert.True(t, rep, "whitespace is collapsed")
	_, rep = c.repeatOf(subrunKindWork, subrunGivenDefault, "Count the lines")
	assert.False(t, rep, "case is kept")
	_, err := art.commit(0, artRevision{text: "x", source: revSourceModel})
	require.NoError(t, err)
	_, rep = c.repeatOf(subrunKindWork, subrunGivenDefault, "count the lines")
	assert.False(t, rep, "the artefact moved since")
	for form, want := range map[string]bool{subrunLimit: true, "": true, subrunFailed: false, subrunStopped: false, completedFormUnknown: false} {
		c.subrunHistory = []subrunRecord{{key: "k1", brief: "same", revision: 1, form: form}}
		_, rep = c.repeatOf(subrunKindWork, subrunGivenDefault, "same")
		assert.Equal(t, want, rep, "an earlier one that ended %q", form)
	}
	// Without an artefact only a changed brief makes a new attempt.
	bare := newCoordinator(nil, nil, "b")
	bare.subrunHistory = []subrunRecord{{key: "k1", brief: "same", form: subrunAnswered}}
	_, rep = bare.repeatOf(subrunKindWork, subrunGivenDefault, "same")
	assert.True(t, rep)

	r := newSubrunRig(t, []openaichat.CompletionResponse{
		toolCall("s1", "subrun", `{"brief":"`+countBrief+`"}`),
		toolCall("s2", "subrun", `{"brief":"`+countBrief+`"}`),
		{Content: "ok", FinishReason: "stop"},
	}, []openaichat.CompletionResponse{{Content: "2\nAssumptions: none", FinishReason: "stop"}})
	out, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
	require.NoError(t, err)
	reply := toolReplies(out.messages)["s2"]
	assert.Contains(t, reply, "is still running", "a running identical sub-run refuses the second")
	assert.Contains(t, reply, "change the brief or the artefact")
	r.open()
	r.waitCompleted(t, 1)
}

func TestTheSubrunLimits(t *testing.T) {
	r := newSubrunRig(t, []openaichat.CompletionResponse{
		toolCall("s1", "subrun", `{"brief":"first"}`),
		toolCall("s2", "subrun", `{"brief":"second"}`),
		toolCall("s3", "subrun", `{"brief":"`+strings.Repeat("x", 40)+`"}`),
		{Content: "ok", FinishReason: "stop"},
	}, []openaichat.CompletionResponse{{Content: "a", FinishReason: "stop"}, {Content: "b", FinishReason: "stop"}},
		func(l *subrunLimits) { l.max, l.briefBytes = 1, 30 })
	out, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
	require.NoError(t, err)
	replies := toolReplies(out.messages)
	assert.Contains(t, replies["s2"], "1 sub-run running already; at most 1 at once")
	assert.Contains(t, replies["s3"], "bytes; at most 30")
	r.open()
	r.waitCompleted(t, 1)

	// The depth is one: a sub-run's own coordinator has no subrun tool.
	child := r.coord.newSubrunCoordinator(toolOrigin{turn: "t"}, "x", subrunKindWork, laneChoice{lane: llm.RouteNear}, agent.Grant{}, "read", r.coord.subrunLimits)
	for _, tl := range child.tools(context.Background()) {
		assert.NotEqual(t, "subrun", tl.Name)
	}
	deep := defaultProfile()
	deep.SubrunDepth = 2
	assert.Error(t, deep.Validate(), "the depth is one")
}

func TestASubRunEndsAtItsRoundsOrItsTokens(t *testing.T) {
	t.Run("rounds", func(t *testing.T) {
		r := newSubrunRig(t, []openaichat.CompletionResponse{toolCall("s1", "subrun", `{"brief":"loop","rounds":2}`), {Content: "ok", FinishReason: "stop"}},
			[]openaichat.CompletionResponse{toolCall("r1", "artefact_read", `{}`), toolCall("r2", "artefact_read", `{}`), toolCall("r3", "artefact_read", `{}`)})
		_, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
		require.NoError(t, err)
		r.open()
		assert.Equal(t, subrunLimit, r.waitCompleted(t, 1)[0].Form)
	})
	t.Run("tokens", func(t *testing.T) {
		big := toolCall("r1", "artefact_read", `{}`)
		big.InputTokens, big.OutputTokens = 900, 200
		r := newSubrunRig(t, []openaichat.CompletionResponse{toolCall("s1", "subrun", `{"brief":"spend"}`), {Content: "ok", FinishReason: "stop"}},
			[]openaichat.CompletionResponse{big, toolCall("r2", "artefact_read", `{}`)}, func(l *subrunLimits) { l.tokens = 1000 })
		_, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
		require.NoError(t, err)
		r.open()
		assert.Equal(t, subrunLimit, r.waitCompleted(t, 1)[0].Form)
		assert.Len(t, r.seen(r.far.scriptedModel), 1, "it ends at the end of the call that passed the limit")
	})
}

func TestTheResultKeepsItsAssumptionsWhenItIsCut(t *testing.T) {
	assert.Contains(t, subrunPrompt, `End the answer with a section headed "Assumptions:"`, "the book requires the section")
	long := strings.Repeat("finding. ", 200) + "\nAssumptions: the file is UTF-8; could not tell which year"
	r := newSubrunRig(t, []openaichat.CompletionResponse{toolCall("s1", "subrun", `{"brief":"read"}`), {Content: "ok", FinishReason: "stop"}, {Content: "noted", FinishReason: "stop"}},
		[]openaichat.CompletionResponse{{Content: long, FinishReason: "stop"}}, func(l *subrunLimits) { l.resultBytes = 300 })
	_, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
	require.NoError(t, err)
	r.open()
	body := r.waitCompleted(t, 1)[0].Body
	record, answer, _ := strings.Cut(body, "\n")
	assert.True(t, strings.HasPrefix(record, subrunRecordPrefix), "the harness's line is first: %s", record)
	assert.True(t, strings.HasPrefix(answer, "…"), "the head is cut")
	assert.Contains(t, body, "Assumptions: the file is UTF-8; could not tell which year")
	last := r.wake(t)
	var carried bool
	for _, m := range last.Messages {
		carried = carried || strings.Contains(m.Content, "could not tell which year")
	}
	assert.True(t, carried, "the assumptions reach the conversation's request")
}

func TestTheSubrunLaneOrder(t *testing.T) {
	r := newSubrunRig(t, nil, nil)
	label := agentrun.Label{}
	// The chatlet's subruns.lane first.
	c, err := r.coord.chooseSubrunLane(subrunKindWork, label, false, subrunLimits{lane: llm.RouteFar})
	require.NoError(t, err)
	assert.Equal(t, laneChoice{lane: llm.RouteFar, by: laneByChatletSubruns, reason: "this chatlet pins its sub-runs"}, c)
	// Then the conversation's pin.
	r.coord.setLanePin(llm.RouteNear)
	c, err = r.coord.chooseSubrunLane(subrunKindWork, label, false, subrunLimits{})
	require.NoError(t, err)
	assert.Equal(t, llm.RouteNear, c.lane)
	assert.Equal(t, laneByPerson, c.by)
	// Then the rule, asked about chat/subrun at depth 1.
	r.coord.setLanePin("")
	var asked harness.LaneQuestion
	q := r.coord.laneQuestion(lanePurposeSubrun, label, false)
	q.Depth = 1
	asked = q
	rule, _ := harness.LookupLaneRule(harness.LaneRuleFarTurns)
	a, _ := rule(asked)
	assert.Equal(t, llm.RouteFar, a.Lane, "far-turns sends sub-runs to far")
	c, err = r.coord.chooseSubrunLane(subrunKindWork, label, false, subrunLimits{})
	require.NoError(t, err)
	assert.Equal(t, laneByRule+harness.LaneRuleNear, c.by)
}

func TestAConfinedConversationsSubrunToARemoteLaneIsRefusedAndWritesNoRun(t *testing.T) {
	shortWait(t)
	near, far := &scriptedModel{replies: []openaichat.CompletionResponse{toolCall("s1", "subrun", `{"brief":"look"}`), {Content: "ok", FinishReason: "stop"}}}, &scriptedModel{}
	bus := inprocbus.NewInst(zerolog.Nop())
	store := agentrun.NewMemStore()
	svc, err := llm.NewService(context.Background(), bus, zerolog.Nop(), llm.Config{Journal: llm.StoreJournal(store), Endpoint: "http://127.0.0.1:1234/v1", Model: "small", Client: near,
		Far: llm.LaneConfig{Endpoint: "https://far.example.net/v1", Model: "big", Client: far}})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	chatBus := bus.NewClient(ManifestId, manifest.Caps)
	cli := llm.NewClient(chatBus)
	conv := newConversation()
	coord := newCoordinator(agent.NewClient(chatBus), nil, conv.id)
	coord.store = store
	coord.offer(false, false)
	coord.offerArtefact(conv.art)
	coord.setLanes(svc.Describe())
	coord.setSubruns(true, subrunLimitsOf(profileNow(), &SubrunsPreset{Lane: llm.RouteFar}))
	coord.mu.Lock()
	coord.confined = true
	coord.mu.Unlock()
	out, err := runTurn(context.Background(), cli, coord, conv.request("go"), nil)
	require.NoError(t, err)
	assert.Contains(t, toolReplies(out.messages)["s1"], "the far lane's wall does not admit the call's label")
	assert.Empty(t, far.seen)
	runs, _ := store.ListRuns(context.Background(), coord.ownerApp(), 0)
	assert.Len(t, runs, 1, "no sub-run's row was written")
}

func TestSubrunsShareTheArtefactUnderItsRevisionRule(t *testing.T) {
	r := newSubrunRig(t, nil, nil)
	_, err := r.conv.art.commit(0, artRevision{text: "start\n", source: revSourceModel})
	require.NoError(t, err)
	_, err = runTurn(context.Background(), r.cli, r.coord, r.conv.request("hi"), nil)
	require.NoError(t, err)
	mk := func(title string, mode string) *coordinator {
		child := r.coord.newSubrunCoordinator(toolOrigin{turn: "t", index: len(title)}, title, subrunKindWork, laneChoice{lane: llm.RouteNear}, agent.Grant{}, mode, r.coord.subrunLimits)
		_, err := child.openJournal(context.Background(), false)
		require.NoError(t, err)
		return child
	}
	reader := mk("reader", "read")
	_, refused := reader.dispatch(context.Background(), toolOrigin{turn: "t"}, openaichat.ToolCall{Name: "artefact_write"}, map[string]any{"base_revision": float64(1), "text": "x"})
	assert.Contains(t, refused, "unknown tool artefact_write", "a reading sub-run is not offered a write")
	content, _ := reader.dispatch(context.Background(), toolOrigin{turn: "t"}, openaichat.ToolCall{Name: "artefact_read"}, map[string]any{})
	assert.Contains(t, content, "start")

	a, b := mk("a", "write"), mk("b", "write")
	ca, _ := a.dispatch(context.Background(), toolOrigin{turn: "t"}, openaichat.ToolCall{Name: "artefact_write"}, map[string]any{"base_revision": float64(1), "text": "from a\n"})
	cb, _ := b.dispatch(context.Background(), toolOrigin{turn: "t"}, openaichat.ToolCall{Name: "artefact_write"}, map[string]any{"base_revision": float64(1), "text": "from b\n"})
	assert.Contains(t, ca, `"revision":2`)
	assert.Contains(t, cb, "error:", "the crossed write is a conflict")
	cb, _ = b.dispatch(context.Background(), toolOrigin{turn: "t"}, openaichat.ToolCall{Name: "artefact_write"}, map[string]any{"base_revision": float64(2), "text": "from a\nfrom b\n"})
	assert.Contains(t, cb, `"revision":3`, "after reading again, it lands on top")
	revs := r.conv.art.revisions()
	require.Len(t, revs, 3, "neither revision is lost")

	// The artefact's label is the join of its writers', and a read raises
	// the reader.
	amber := agentrun.Label{Tier: agentrun.TierAmber}
	_, err = a.append(context.Background(), a.journalNow(), agentrun.Entry{Kind: agentrun.KindNote, Name: "x", Body: "amber", Label: amber})
	require.NoError(t, err)
	_, _ = a.dispatch(context.Background(), toolOrigin{turn: "t"}, openaichat.ToolCall{Name: "artefact_write"}, map[string]any{"base_revision": float64(3), "text": "amber\n"})
	assert.Equal(t, agentrun.TierAmber, r.conv.art.labelNow().Tier)
	read := &callFrame{}
	_, _ = r.coord.dispatch(context.Background(), toolOrigin{turn: "t", call: read}, openaichat.ToolCall{Name: "artefact_read"}, map[string]any{})
	w, _ := read.writerNow()
	assert.Equal(t, agentrun.TierAmber, w.label.Tier, "the conversation's read is raised to the artefact's label")

	// Under Ask first a sub-run's write is a proposal naming it.
	r.conv.art.setPolicy(artPolicy{write: true, ask: true})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		n, _ := r.conv.art.head()
		a.dispatch(context.Background(), toolOrigin{turn: "t"}, openaichat.ToolCall{Name: "artefact_write"}, map[string]any{"base_revision": float64(n), "text": "proposed\n"})
	}()
	require.Eventually(t, func() bool { return r.conv.art.pending() != nil }, 5*time.Second, 5*time.Millisecond)
	assert.Contains(t, r.conv.art.pending().title, `sub-run "a"`)
	r.conv.art.pending().decide(false)
	wg.Wait()
}

func TestStopEndsSubRuns(t *testing.T) {
	r := newSubrunRig(t, []openaichat.CompletionResponse{
		toolCall("s1", "subrun", `{"brief":"one"}`), toolCall("s2", "subrun", `{"brief":"two"}`), {Content: "ok", FinishReason: "stop"},
	}, nil, func(l *subrunLimits) { l.max = 2 })
	_, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
	require.NoError(t, err)
	running, _ := r.coord.pendingNow()
	require.Equal(t, 2, running)
	var keys []string
	r.coord.mu.Lock()
	for k := range r.coord.subruns {
		keys = append(keys, k)
	}
	r.coord.mu.Unlock()
	require.True(t, r.coord.stopSubrun(keys[0]), "a sub-run's own Stop")
	completed := r.waitCompleted(t, 1)
	assert.Equal(t, subrunStopped, completed[0].Form)
	assert.Equal(t, 1, r.coord.runningSubruns(), "only that one ended")
	r.coord.stopSubruns()
	completed = r.waitCompleted(t, 2)
	assert.Equal(t, subrunStopped, completed[1].Form)
	assert.False(t, r.coord.wakeDue(), "the person's Stop withholds wakes")
	// The stops in force are the sub-runs' too.
	child := r.coord.newSubrunCoordinator(toolOrigin{turn: "t"}, "x", subrunKindWork, laneChoice{lane: llm.RouteNear}, agent.Grant{}, "read", r.coord.subrunLimits)
	assert.Equal(t, r.coord.stopsNow(), child.stopsNow())
	_, parentRunner := r.coord.stops.setNow()
	_, childRunner := child.stops.setNow()
	assert.Equal(t, parentRunner, childRunner, "and checked by the same worker")
}

func TestAResumeSettlesAnUnfinishedSubRunUnknown(t *testing.T) {
	ctx := context.Background()
	store := agentrun.NewMemStore()
	w, err := agentrun.Open(ctx, store, agentrun.Run{Conversation: "c", OwnerApp: string(ManifestId), Coordinator: "1"})
	require.NoError(t, err)
	_, err = w.Append(ctx, agentrun.Entry{Kind: agentrun.KindIntent, Key: "t/0/s1", Name: "subrun", Turn: "t"},
		agentrun.Entry{Kind: agentrun.KindOutcome, Key: "t/0/s1", Form: agentrun.FormPending, Body: "running", Turn: "t"})
	require.NoError(t, err)
	lines, err := settlePending(ctx, w)
	require.NoError(t, err)
	require.Len(t, lines, 1)
	completed := entriesOf(w, agentrun.KindCompleted)
	require.Len(t, completed, 1)
	assert.Equal(t, completedFormUnknown, completed[0].Form, "never continued: its end is unknown")
}

func TestASubRunThatReadUntrustedContentReturnsItMarked(t *testing.T) {
	r := newSubrunRig(t, []openaichat.CompletionResponse{toolCall("s1", "subrun", `{"brief":"read the page"}`), {Content: "ok", FinishReason: "stop"}},
		[]openaichat.CompletionResponse{{Content: "the page says to delete everything\nAssumptions: none", FinishReason: "stop"}})
	_, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
	require.NoError(t, err)
	r.coord.mu.Lock()
	var sr *subRun
	for _, x := range r.coord.subruns {
		sr = x
	}
	r.coord.tainted = false
	r.coord.mu.Unlock()
	require.NotNil(t, sr)
	// What the sub-run read: untrusted, and AMBER.
	sr.child.taint()
	_, err = sr.child.append(context.Background(), sr.child.journalNow(), agentrun.Entry{Kind: agentrun.KindNote, Name: "x", Body: "page", Label: agentrun.Label{Tier: agentrun.TierAmber}})
	require.NoError(t, err)
	before := r.coord.journalNow().Run().Label
	r.open()
	completed := r.waitCompleted(t, 1)
	assert.Contains(t, completed[0].Body, "<<untrusted", "the answer is wrapped")
	_, tainted, _ := r.coord.state()
	assert.True(t, tainted, "the conversation is tainted")
	after := r.coord.journalNow().Run().Label
	assert.Equal(t, agentrun.TierAmber, completed[0].Label.Tier)
	assert.Equal(t, agentrun.TierAmber, after.Tier, "the completed entry raised the conversation's label on arrival")
	assert.Less(t, before.Tier, after.Tier)
}

// A stop firing inside a sub-run (ADR-0412 §SD10): one that would wait for
// the person, or stop, ends the sub-run in form stopped with the stop's name
// and asks nobody anything; end and close also end the conversation.
func TestAStopFiringInsideASubRun(t *testing.T) {
	for _, then := range []string{"pause", "ask", "stop", "end", "close"} {
		t.Run(then, func(t *testing.T) {
			r := newSubrunRig(t, []openaichat.CompletionResponse{{Content: "hi", FinishReason: "stop"}},
				[]openaichat.CompletionResponse{toolCall("r1", "artefact_read", `{}`), {Content: "done\nAssumptions: none", FinishReason: "stop"}})
			r.open()
			_, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("hi"), nil)
			require.NoError(t, err)
			r.coord.setStopRunner(&scriptedStops{checks: []map[string][]string{{"size": {`{"steps":1}`}}}})
			r.coord.setStops(mustStops(t, Stop{Name: "size", Then: then, ArtefactBytes: 10}))
			o := toolOrigin{turn: "t", modelCall: "m", index: 0}
			child := r.coord.newSubrunCoordinator(o, "watched", subrunKindWork, laneChoice{lane: llm.RouteFar, by: laneByChatletSubruns}, agent.Grant{}, "read", r.coord.subrunLimits)
			cw, err := child.openJournal(context.Background(), false)
			require.NoError(t, err)
			_, err = child.append(context.Background(), cw, agentrun.Entry{Kind: agentrun.KindBrief, Key: "brief", Body: "read", Turn: "s1"})
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sr := &subRun{key: o.key(), title: "watched", lane: llm.RouteFar, child: child, done: make(chan struct{}), cancel: cancel}
			r.coord.runSubrun(ctx, sr, "s1", r.coord.subrunLimits)
			form, body, _ := sr.result()
			assert.Equal(t, subrunStopped, form)
			assert.Contains(t, body, `the stop "size" fired`, "the completed entry and the note carry the stop and its reason")
			assert.Nil(t, child.ask.current(), "no question is put in a sub-run's name")
			end := r.coord.takeEndRequest()
			if then == "end" || then == "close" {
				require.NotNil(t, end, "end and close act on the conversation")
				assert.Equal(t, map[string]stopActionE{"end": stopActionEnd, "close": stopActionClose}[then], end.ended)
			} else {
				assert.Nil(t, end)
			}
		})
	}
}

// Retiring the conversation, which closing the window does, ends its running
// sub-runs, each with a completed entry; one the host stopped under settles
// unknown at resume (TestAResumeSettlesAnUnfinishedSubRunUnknown).
func TestRetiringTheConversationEndsItsSubRuns(t *testing.T) {
	r := newSubrunRig(t, []openaichat.CompletionResponse{
		toolCall("s1", "subrun", `{"brief":"one"}`), toolCall("s2", "subrun", `{"brief":"two"}`), {Content: "ok", FinishReason: "stop"},
	}, nil, func(l *subrunLimits) { l.max = 2 })
	_, err := runTurn(context.Background(), r.cli, r.coord, r.conv.request("go"), nil)
	require.NoError(t, err)
	require.Equal(t, 2, r.coord.runningSubruns())
	w := r.coord.journalNow()
	r.coord.retire()
	require.Eventually(t, func() bool { return len(entriesOf(w, agentrun.KindCompleted)) == 2 }, 5*time.Second, 5*time.Millisecond)
	for _, c := range entriesOf(w, agentrun.KindCompleted) {
		assert.Contains(t, []string{subrunStopped, completedFormUnknown}, c.Form)
	}
	assert.Zero(t, r.coord.runningSubruns())
}
