package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/config/env/envtest"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore/chstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/llm/openaichat"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	"github.com/stergiotis/boxer/public/storage/recordstore/chexec"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/chatview"
)

// fakeModel answers "a<n>" to the n-th call and records what it saw. The
// app's title job calls it beside a turn, so the record is locked.
type fakeModel struct {
	mu    sync.Mutex
	calls int
	seen  []openaichat.CompletionRequest
}

func (f *fakeModel) Complete(_ context.Context, req openaichat.CompletionRequest) (openaichat.CompletionResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.seen = append(f.seen, req)
	return openaichat.CompletionResponse{Content: "a" + string(rune('0'+f.calls)), FinishReason: "stop", InputTokens: 10, OutputTokens: 5}, nil
}
func (f *fakeModel) Close() (err error) { return }

// host is the llm service on an in-process bus and a client holding the
// app's manifest caps.
func host(t *testing.T, cfg llm.Config) (cli *llm.Client, svc *llm.Service, fm *fakeModel) {
	t.Helper()
	fm = &fakeModel{}
	cfg.Endpoint, cfg.Model, cfg.Client = "http://127.0.0.1:1234/v1", "m", fm
	bus := inprocbus.NewInst(zerolog.Nop())
	var err error
	cfg.Journal = llm.AcceptAnyJournal{}
	svc, err = llm.NewService(context.Background(), bus, zerolog.Nop(), cfg)
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	cli = llm.NewClient(bus.NewClient(ManifestId, manifest.Caps))
	// A turn under a durable trail writes through clickhouse-local, a
	// process per statement: seconds on a loaded machine, and a turn that
	// times out here reads as one that was not kept.
	cli.Timeout = 60 * time.Second
	return
}

// keeping is a conversation whose first send asked to keep it.
func keeping() (conv *conversation) {
	conv = newConversation()
	conv.keep = true
	return
}

// turn runs one turn the way the app does: the request, the turn loop
// over the journal, the landing. A conversation without a coordinator
// gets one over an in-process journal.
func turn(t *testing.T, cli *llm.Client, conv *conversation, text string) (res llm.Response) {
	t.Helper()
	if conv.coord == nil {
		conv.coord = newCoordinator(nil, nil, conv.id)
		conv.coord.offer(false, false)
	}
	req := conv.request(text)
	conv.begin(text, time.Now().UnixMilli(), false)
	out, err := runTurn(context.Background(), cli, conv.coord, req, nil)
	conv.landTurn(req, out, err, time.Now().UnixMilli())
	if err == nil && out != nil {
		res = out.final
	}
	return
}

// projected is what the journal projects now, as the next request would
// send it.
func projected(t *testing.T, conv *conversation) (msgs []openaichat.Message) {
	t.Helper()
	w := conv.coord.journalNow()
	require.NotNil(t, w)
	msgs, err := projection.Encode(projection.Fold(w.Entries(), sectionOrder()), nil)
	require.NoError(t, err)
	return
}

// ADR-0265 §SD3: the second turn names the first reply as parent and
// resends it verbatim; the manifest's grants are enough for both subjects.
func TestSecondTurnContinuesTheFirst(t *testing.T) {
	cli, svc, fm := host(t, llm.Config{Retain: llm.RetainRing})
	conv := keeping()
	r1 := turn(t, cli, conv, "q1")
	require.NotEmpty(t, r1.CallId)
	turn(t, cli, conv, "q2")

	require.Len(t, fm.seen, 2)
	second := fm.seen[1].Messages
	require.Len(t, second, 3)
	assert.Equal(t, openaichat.ChatRoleAssistant, second[1].Role)
	assert.Equal(t, "a1", second[1].Content, "the reply resent exactly as it came back")

	calls := svc.Calls()
	require.Len(t, calls, 2)
	assert.Equal(t, conv.id, calls[0].Conversation)
	assert.Empty(t, calls[0].ParentCallId, "the first turn has no parent")
	assert.Equal(t, calls[0].CallId, calls[1].ParentCallId)
	assert.Equal(t, "ring, not durable", strings.TrimPrefix(conv.notKept, "this host's BOXER_LLM_RETAIN is "))
	assert.EqualValues(t, 15, conv.lastIn+conv.lastOut)
}

// A failed turn stays in the transcript and is never resent or a parent:
// the journal drops it from the projection.
func TestFailedTurnIsNotAParent(t *testing.T) {
	fm := &failingModel{failOn: 2}
	cli, _, _ := hostWith(t, llm.Config{Retain: llm.RetainRing}, fm)
	conv := keeping()
	r1 := turn(t, cli, conv, "q1")
	turn(t, cli, conv, "q2")
	require.Len(t, conv.entries, 3)
	assert.True(t, conv.entries[2].failed)
	assert.Contains(t, conv.entries[2].reason, "boom")

	next := conv.request("q3")
	assert.Equal(t, r1.CallId, next.ParentCallId, "continues from the last reply")
	msgs := projected(t, conv)
	require.Len(t, msgs, 2, "q1, a1 — the failed q2 is not resent")
	assert.Equal(t, "q1", msgs[0].Content)
	assert.Equal(t, "cancelled", failureReason(context.Canceled))
}

// failingModel fails its failOn-th call and answers the others.
type failingModel struct {
	fakeModel
	failOn int
}

func (f *failingModel) Complete(ctx context.Context, req openaichat.CompletionRequest) (openaichat.CompletionResponse, error) {
	f.mu.Lock()
	n := f.calls + 1
	f.mu.Unlock()
	if n == f.failOn {
		f.mu.Lock()
		f.calls++
		f.mu.Unlock()
		return openaichat.CompletionResponse{}, errors.New("boom")
	}
	return f.fakeModel.Complete(ctx, req)
}

// hostWith is host with a model of the caller's.
func hostWith(t *testing.T, cfg llm.Config, model openaichat.ClientI) (cli *llm.Client, svc *llm.Service, fm openaichat.ClientI) {
	t.Helper()
	cfg.Endpoint, cfg.Model, cfg.Client = "http://127.0.0.1:1234/v1", "m", model
	bus := inprocbus.NewInst(zerolog.Nop())
	var err error
	cfg.Journal = llm.AcceptAnyJournal{}
	svc, err = llm.NewService(context.Background(), bus, zerolog.Nop(), cfg)
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	cli = llm.NewClient(bus.NewClient(ManifestId, manifest.Caps))
	cli.Timeout = 5 * time.Second
	return cli, svc, model
}

// Keep off sends on runtime.llm.complete: the text is not asked to be kept, and the
// call still says which conversation and turn it belongs to (ADR-0277 §SD5).
func TestKeepOffIsNotRetained(t *testing.T) {
	cli, svc, _ := host(t, llm.Config{Retain: llm.RetainDurable})
	conv := newConversation()
	res := turn(t, cli, conv, "q1")
	assert.Equal(t, llm.RetentionNotAsked, res.Retention)
	require.Len(t, svc.Calls(), 1)
	call := svc.Calls()[0]
	assert.False(t, call.RetainAsked)
	assert.Equal(t, conv.id, call.Conversation)
	assert.True(t, strings.HasPrefix(call.Turn, "turn-"), call.Turn)
	assert.Empty(t, conv.notKept)
}

// New conversations get fresh ids.
func TestNewConversationMintsAFreshId(t *testing.T) {
	a, b := newConversation(), newConversation()
	assert.NotEqual(t, a.id, b.id)
	assert.True(t, strings.HasPrefix(a.id, "chat-"))
}

// The transcript model validates, marks a failure on its own bubble and
// shows the waiting bubble last; ordinal i is entry i.
func TestTranscriptModel(t *testing.T) {
	conv := keeping()
	conv.entries = []entry{
		{speaker: speakerUser, text: "q1", atMs: 10},
		{speaker: speakerModel, text: "a1", atMs: 5},
		{speaker: speakerUser, text: "q2", atMs: 20, failed: true, reason: "boom", edited: true},
	}
	m, kinds := transcriptModel(conv, -1, true, 30)
	require.NoError(t, m.Validate(), "times are kept ascending")
	require.Equal(t, 4, m.Len())
	assert.EqualValues(t, 1, m.Sender[1])
	assert.Equal(t, chatview.StatusFailed, m.Status[2])
	assert.NotZero(t, m.Flags[2]&chatview.FlagEdited)
	assert.Equal(t, 2, kinds[2].entry)
	assert.True(t, kinds[3].pending)
	assert.Equal(t, "q2", m.Body[2], "the thread layout measures nothing, so a body is its text alone")

	m, kinds = transcriptModel(conv, 1, false, 30)
	require.NoError(t, m.Validate())
	require.Equal(t, 4, m.Len(), "the mark is a row of its own")
	assert.True(t, kinds[1].mark)
	assert.Equal(t, 1, kinds[2].entry)
	assert.EqualValues(t, 0, ordinalOf(0, 1))
	assert.EqualValues(t, 2, ordinalOf(1, 1), "from the mark on, one more")
	assert.EqualValues(t, 2, ordinalOf(2, -1))
}

// Regenerate and Edit take the last answered turn back: the next request
// is the one that turn sent, from the same parent — a branch.
func TestTheLastTurnCanBeTakenBack(t *testing.T) {
	cli, _, fm := host(t, llm.Config{Retain: llm.RetainRing})
	conv := keeping()
	r1 := turn(t, cli, conv, "q1")
	turn(t, cli, conv, "q2")
	require.Len(t, conv.entries, 4)
	require.True(t, conv.canRewind())
	want := fm.seen[1].Messages

	text, undo, ok := conv.rewind()
	require.True(t, ok)
	assert.Equal(t, "q2", text)
	assert.Len(t, conv.entries, 2)
	assert.False(t, conv.canRewind(), "one turn back, not two")
	again := conv.request(text)
	assert.Equal(t, r1.CallId, again.ParentCallId)
	assert.Equal(t, want[:len(want)-1], projected(t, conv), "the projection stands as before the turn")

	require.True(t, conv.restore(undo))
	assert.Len(t, conv.entries, 4)
	assert.True(t, conv.canRewind())
	assert.Equal(t, "a2", conv.entries[3].text)
	assert.Len(t, projected(t, conv), 4, "the turn is back in the projection")

	_, undo, _ = conv.rewind()
	turn(t, cli, conv, "q2 edited")
	assert.False(t, conv.restore(undo), "a turn sent since leaves nothing to put back")
	assert.Equal(t, want[:2], fm.seen[2].Messages[:2], "the edited turn was sent from the same prefix")
	assert.Equal(t, "q2 edited", fm.seen[2].Messages[2].Content)
}

// A failed turn is taken back from the transcript alone; it is no
// answered turn to rewind.
func TestAFailedTurnIsDroppedNotRewound(t *testing.T) {
	conv := keeping()
	req := conv.request("q1")
	conv.begin("q1", 1, false)
	conv.land(req, &llm.Response{Content: "a1", CallId: "call-1"}, nil, 2)
	req = conv.request("q2")
	conv.begin("q2", 3, false)
	conv.land(req, nil, &llm.CallError{Kind: "server", Reason: "HTTP 503: overloaded", CallId: "call-2"}, 4)
	assert.False(t, conv.canRewind(), "a failure after a turn leaves it in place")
	f := conv.entries[2].fail
	assert.Equal(t, "server", f.kind)
	assert.Equal(t, "call-2", f.callId)
	assert.Contains(t, f.detail, "HTTP 503")

	text, ok := conv.dropFailed()
	require.True(t, ok)
	assert.Equal(t, "q2", text)
	assert.Len(t, conv.entries, 2)
	_, ok = conv.dropFailed()
	assert.False(t, ok, "the answered turn is not dropped")
}

// Retry sends the failed turn again; Edit puts an answered one in the
// composer and marks the resend edited.
func TestRetryAndEditOnTheApp(t *testing.T) {
	inst := appOn(t, &fakeModel{})
	inst.conv.begin("q0", 1, false)
	inst.conv.land(inst.conv.request("q0"), nil, errors.New("boom"), 2)
	inst.retry()
	drainUntil(t, inst)
	require.Len(t, inst.conv.entries, 2)
	assert.False(t, inst.conv.entries[0].failed)
	assert.Equal(t, "q0", inst.conv.entries[0].text)

	inst.edit()
	assert.Equal(t, "q0", inst.draft)
	require.NotNil(t, inst.editing)
	assert.Empty(t, inst.conv.entries)
	require.True(t, inst.startTurn("q0 edited"))
	drainUntil(t, inst)
	assert.True(t, inst.conv.entries[0].edited)
	assert.Nil(t, inst.editing)

	require.True(t, inst.startTurn("q1"))
	inst.regenerate()
	_, busy := inst.problem("turn_running")
	assert.True(t, busy, "an action during a turn says why it did nothing")
	drainUntil(t, inst)
}

// A failure's call opens in play on its row.
func TestCallRecordSql(t *testing.T) {
	assert.Equal(t, "SELECT *\nFROM keelson('llm_calls')\nWHERE call_id = 'run-1\\'x'", callRecordSql("run-1'x"))
}

// Over clickhouse-local with the host's ceiling durable: the second turn
// keeps only its new messages — what breaks if the app appends the reply
// differently from how it came back (ADR-0265 verification plan).
func TestKeptTurnsStoreOnlyWhatIsNew(t *testing.T) {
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
	t.Cleanup(rec.Close)
	cli, svc, _ := host(t, llm.Config{Retain: llm.RetainDurable, Trail: rec})
	conv := keeping()
	r1 := turn(t, cli, conv, "q1")
	require.Equal(t, llm.RetentionKept, r1.Retention, r1.RetentionReason)
	r2 := turn(t, cli, conv, "q2")
	require.Equal(t, llm.RetentionKept, r2.Retention, r2.RetentionReason)
	assert.Empty(t, conv.notKept)

	calls := svc.Calls()
	require.Len(t, calls, 2)
	assert.Equal(t, 0, calls[0].MessagesFrom)
	assert.Equal(t, 2, calls[1].MessagesFrom, "q1 and a1 were kept by the first turn")
	assert.Equal(t, conv.id, calls[1].Conversation)
	assert.NotEmpty(t, calls[1].Turn)
	assert.NotEqual(t, calls[0].Turn, calls[1].Turn, "each message the person sends is a turn of its own")
}

// A turn that ran out of rounds sent lastRoundNote on its last call only,
// so the projection the next turn sends lacks a message the host saw: the
// next request declares it left out, and the host still keeps only what is
// new instead of the whole conversation again (ADR-0264 §SD3).
func TestTheLastRoundNoteIsDeclaredLeftOut(t *testing.T) {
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
	t.Cleanup(rec.Close)
	model := &scriptedModel{replies: []openaichat.CompletionResponse{toolCall("l1", "list_windows", `{}`), {Content: "a1", FinishReason: "stop"}, {Content: "a2", FinishReason: "stop"}}}
	cli, svc, _ := hostWith(t, llm.Config{Retain: llm.RetainDurable, Trail: rec}, model)
	conv := keeping()
	conv.coord = newCoordinator(nil, nil, conv.id)
	conv.coord.offer(false, false)
	// Two rounds: the first calls a tool it was not offered, the second is
	// the last and carries the note.
	p := defaultProfile()
	p.RoundsMin = 2
	setProfileForTest(t, p)
	conv.coord.setRounds(2)
	turn(t, cli, conv, "q1")
	require.Len(t, model.seen, 2)
	last := model.seen[1].Messages
	assert.Equal(t, lastRoundNote, last[len(last)-1].Content)
	assert.Empty(t, model.seen[1].ToolChoice, "no tool was offered, so no choice is named; the wire form refuses one without tools")

	next := conv.request("q2")
	assert.Equal(t, len(last)-1, next.OmitFrom)
	assert.Equal(t, len(last), next.OmitTo)
	turn(t, cli, conv, "q2")

	calls := svc.Calls()
	require.Len(t, calls, 3)
	assert.Equal(t, len(last)+1, calls[2].MessagesFrom, "the second call's messages, the note and a1 were written already; only q2 is new")
	for _, m := range projected(t, conv) {
		assert.NotEqual(t, lastRoundNote, m.Content, "the note is not resent")
	}
}

// appOn is the app mounted on a host whose model is fm, without a frame:
// startTurn and drain touch no UI.
func appOn(t *testing.T, fm openaichat.ClientI) (inst *App) {
	t.Helper()
	bus := inprocbus.NewInst(zerolog.Nop())
	svc, err := llm.NewService(context.Background(), bus, zerolog.Nop(), llm.Config{Journal: llm.AcceptAnyJournal{}, Endpoint: "http://127.0.0.1:1234/v1", Model: "m", Client: fm, Retain: llm.RetainRing})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	inst = newApp()
	inst.cli = llm.NewClient(bus.NewClient(ManifestId, manifest.Caps))
	inst.cli.Timeout = 5 * time.Second
	inst.coord = inst.newCoordinator(inst.conv.id)
	return
}

// drainUntil drains until the turn in flight has landed.
func drainUntil(t *testing.T, inst *App) {
	t.Helper()
	require.Eventually(t, func() bool { inst.drain(); return inst.pending == nil }, 5*time.Second, 5*time.Millisecond)
}

// blockingModel answers only when its context ends.
type blockingModel struct{}

func (blockingModel) Complete(ctx context.Context, _ openaichat.CompletionRequest) (openaichat.CompletionResponse, error) {
	<-ctx.Done()
	return openaichat.CompletionResponse{}, ctx.Err()
}
func (blockingModel) Close() (err error) { return }

// Cancel lands the turn as failed and frees the composer: bgjob resets a
// cancelled run to idle, with neither a result nor an error.
func TestCancelLandsAndFreesTheComposer(t *testing.T) {
	inst := appOn(t, blockingModel{})
	require.True(t, inst.startTurn("q1"))
	assert.False(t, inst.startTurn("q2"), "one turn at a time")
	inst.turn.Cancel()
	drainUntil(t, inst)
	require.Len(t, inst.conv.entries, 1)
	assert.True(t, inst.conv.entries[0].failed)
	assert.Equal(t, "cancelled", inst.conv.entries[0].reason)
	assert.Empty(t, liveMessages(inst.coord.journalNow().Entries()), "a cancelled turn is not resent")
}

// The first send takes the Keep toggle; later changes do not reach the
// started conversation. New conversation drops a turn in flight.
func TestKeepIsFixedAtTheFirstSendAndNewConversationStartsOver(t *testing.T) {
	inst := appOn(t, &fakeModel{})
	inst.keep = false
	require.True(t, inst.startTurn("q1"))
	drainUntil(t, inst)
	inst.keep = true
	require.True(t, inst.startTurn("q2"))
	drainUntil(t, inst)
	assert.False(t, inst.conv.keep)
	label, _ := keepBadge(inst.conv)
	assert.Equal(t, "not kept", label)

	inst = appOn(t, blockingModel{})
	old := inst.conv
	require.True(t, inst.startTurn("q1"))
	inst.newConversation()
	assert.NotSame(t, old, inst.conv)
	assert.Nil(t, inst.pending)
	assert.True(t, inst.startTurn("q2"), "the invalidated run no longer blocks a new one")
	assert.False(t, inst.startTurn("   "), "a blank draft is not sent")
}

// A read-only conversation refuses a send, and the board says why; New
// conversation, the way out it names, clears it.
func TestNewConversationClearsTheReadOnlyNote(t *testing.T) {
	inst := appOn(t, &fakeModel{})
	inst.conv.stranded = true
	require.False(t, inst.startTurn("q1"))
	inst.syncProblems()
	e, ok := inst.problem("read_only")
	require.True(t, ok)
	require.Contains(t, e.Message, "read-only")

	inst.newConversation()
	inst.syncProblems()
	_, ok = inst.problem("read_only")
	assert.False(t, ok, "the warning about the conversation left behind is gone")
	assert.True(t, inst.startTurn("q1"), "the new conversation takes a send")
	drainUntil(t, inst)
}

// The badge says what the host did.
func TestKeepBadge(t *testing.T) {
	conv := keeping()
	label, _ := keepBadge(conv)
	assert.Equal(t, "keep asked", label, "no verdict yet")
	conv.kept = true
	label, _ = keepBadge(conv)
	assert.Equal(t, "kept", label)
	conv.notKept = "ring"
	label, _ = keepBadge(conv)
	assert.Equal(t, "not kept", label, "a decline wins over an earlier keep")
}

func TestAnOutOfCreditFailureSaysSo(t *testing.T) {
	err := fmt.Errorf("llm: HTTP 402: This request requires more credits: %w", openaichat.ErrPaymentRequired)
	assert.Equal(t, "the model provider is out of credit or quota for this account (HTTP 402: This request requires more credits)", failureReason(err))
	err = fmt.Errorf("llm: openaichat: non-2xx response: HTTP 503: overloaded: %w", openaichat.ErrServer)
	assert.Equal(t, "the model provider answered HTTP 503: overloaded", failureReason(err))
}

// An answer cut off before any text says so in its own words, not the
// client's generic sentence.
func TestACutOffAnswerSaysWhy(t *testing.T) {
	err := &llm.CallError{Kind: "incomplete", Reason: "the provider ended the answer early (finish_reason \"length\") after 4096 output tokens"}
	assert.Contains(t, failureReason(fmt.Errorf("wrapped: %w", err)), "after 4096 output tokens")
}

// A chat the person registered as a coordinator starts with Apps on: the
// registration is the intent Apps serves.
func TestARegisteredCoordinatorStartsWithAppsOn(t *testing.T) {
	envtest.Set(t, agent.CoordinatorsEnv, "")
	assert.False(t, newApp().apps)
	envtest.Set(t, agent.CoordinatorsEnv, "other, chat")
	assert.True(t, newApp().apps)
	envtest.Set(t, agent.CoordinatorsEnv, string(ManifestId))
	assert.True(t, newApp().apps)
}

// A landed turn is read from its answer, past its tool lines; a turn that
// got no answer from its question.
func TestALandedTurnIsReadFromItsAnswer(t *testing.T) {
	inst := newApp()
	inst.looked.mark = -1
	inst.conv.entries = []entry{{speaker: speakerUser, text: "q"}, {speaker: speakerTool, text: "a call"}, {speaker: speakerTool, text: "another"}, {speaker: speakerModel, text: "the answer"}}
	assert.Equal(t, int32(3), inst.answerStart(0))
	inst.conv.entries = inst.conv.entries[:3]
	assert.Equal(t, int32(0), inst.answerStart(0), "no answer: the question")
	inst.conv.entries = append(inst.conv.entries, entry{speaker: speakerModel, failed: true})
	assert.Equal(t, int32(0), inst.answerStart(0))
	inst.conv.entries = []entry{{speaker: speakerUser}, {speaker: speakerModel, text: "a"}}
	inst.looked.mark = 1
	assert.Equal(t, int32(2), inst.answerStart(0), "the marker row before it counts")
}
