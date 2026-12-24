package chat

import (
	"context"
	"encoding/json/v2"
	"errors"
	"github.com/stergiotis/boxer/public/keelson/runtime/inscribe"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/capture"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// A tiny participant: one note.
type note struct {
	text string
	// jobDone ends slow_job's work (asyncNoteOps).
	jobDone atomic.Bool
}

type noteSnap struct{ text string }

type setNoteArgs struct{ Text string }
type noteResult struct{ Text string }

// wordCount is count_words' result: a result id, as describe_result and
// sample_rows give one, and the count a cited claim is drawn from.
type wordCount struct {
	ResultId uint64
	Words    int
}

// checkArgs and checkRow are the shape play's check takes and returns
// (ADR-0340 §SD3), over a note: the statement is read as a tiny SQL —
// `SELECT words FROM note` for the count, `SELECT words = n FROM note`
// for a boolean; another table is outside the scope, no table is a
// tautology.
type checkArgs struct {
	ResultId  uint64
	Statement string
}
type checkRow struct {
	ResultId        uint64
	Columns         []string
	Cells           []string
	Rows            int64
	StatementDigest string
	SourceDigest    string
	Endpoint        string
}

// noteResultId is the one result a note holds.
const noteResultId = 7

var checkStatement = regexp.MustCompile(`^\s*SELECT\s+words(?:\s*=\s*(\d+))?\s+FROM\s+(\w+)\s*$`)

func noteCheck(sn noteSnap, in checkArgs) (out checkRow, err error) {
	if in.ResultId != noteResultId {
		return out, app.ConflictOperation("another result is held now: " + strconv.Itoa(noteResultId))
	}
	m := checkStatement.FindStringSubmatch(in.Statement)
	switch {
	case m == nil && !strings.Contains(strings.ToUpper(in.Statement), "FROM"):
		return out, app.RefuseOperation("the assertion names no table of the result's statement, so it checks nothing")
	case m == nil:
		return out, app.RefuseOperation("the assertion does not parse")
	case m[2] != "note":
		return out, app.RefuseOperation("the assertion names " + m[2] + ", which the result's statement did not read")
	}
	words := len(strings.Fields(sn.text))
	out = checkRow{ResultId: noteResultId, Columns: []string{"words"}, Rows: 1, StatementDigest: "stmt-" + m[0], SourceDigest: "src-note", Endpoint: "clickhouse:note:9000"}
	if m[1] == "" {
		out.Cells = []string{strconv.Itoa(words)}
		return
	}
	n, _ := strconv.Atoi(m[1])
	out.Cells = []string{strconv.FormatBool(words == n)}
	return
}

// publishNoteArgs names where publish_note publishes: a consequential
// command a grant destination publish:<prefix> consents to (ADR-0288
// §SD4).
type publishNoteArgs struct {
	Name string `json:"name"`
}

const notesId app.AppIdT = "github.com/x/apps/notes"

var noteOps = noteOpsSet()

// noteOpsSet is the notes' operations; those named in direct are direct.
func noteOpsSet(direct ...string) *appops.Set[*note, noteSnap] {
	s := appops.NewSet(func(n *note) noteSnap { return noteSnap{text: n.text} })
	s.Resource("text", "the note", func(n *note) any { return n.text })
	appops.Query(s, app.OperationSpec{Name: "get_note", Version: 1, Summary: "read the note", Reads: []string{"text"}, Agents: true, Untrusted: true,
		Direct: slices.Contains(direct, "get_note")},
		func(sn noteSnap, in appops.None) (noteResult, error) { return noteResult{Text: sn.text}, nil })
	appops.Query(s, app.OperationSpec{Name: "count_words", Version: 1, Summary: "count the note's words, as a result", Reads: []string{"text"}, Agents: true, Untrusted: true},
		func(sn noteSnap, in appops.None) (wordCount, error) {
			return wordCount{ResultId: noteResultId, Words: len(strings.Fields(sn.text))}, nil
		})
	appops.Query(s, app.OperationSpec{Name: "check", Version: 1, Summary: "run an assertion over the note's count", Reads: []string{"text"}, Agents: true, Untrusted: true}, noteCheck)
	appops.Command(s, app.OperationSpec{Name: "set_note", Version: 1, Summary: "replace the note", Effect: app.OperationEffectDocument,
		Writes: []string{"text"}, Agents: true, Direct: slices.Contains(direct, "set_note")},
		func(n *note, call app.OperationCall, in setNoteArgs) (appops.None, error) {
			n.text = in.Text
			return appops.None{}, nil
		})
	appops.Command(s, app.OperationSpec{Name: "publish_note", Version: 1, Summary: "publish the note under a name", Effect: app.OperationEffectConsequential,
		Reads: []string{"text"}, Agents: true, Consent: app.OperationConsent{Class: app.ConsentClassPublish, Arg: "name"}},
		func(n *note, call app.OperationCall, in publishNoteArgs) (appops.None, error) {
			return appops.None{}, nil
		})
	return s
}

// noteHost is a window host with note windows; a goroutine of its own
// stands in for the render goroutine and runs their frames.
type noteHost struct {
	// ops are the windows' operations; nil is noteOps.
	ops     *appops.Set[*note, noteSnap]
	mu      sync.Mutex
	engines map[uint64]*opengine.Engine
	notes   map[uint64]*note
	// sealed are the windows the host reports as holding sealed data.
	sealed map[uint64]bool
	scene  *inscribe.Scene
	// frameMu holds the frame goroutine still while the person changes a
	// note between frames.
	frameMu sync.Mutex
	// submitted are the operation calls the dispatcher handed the host, in
	// order: what the preservation harness records (chat_preserve_test.go).
	submitted []submittedOp
}

// submittedOp is one operation call as the host received it.
type submittedOp struct {
	window uint64
	op     string
	writer string
	// args are the call's arguments as canonical JSON.
	args string
}

// submit records the call and hands it to the window's engine.
func (inst *noteHost) submit(ctx context.Context, key uint64, op string, req opwire.CallRequest) (out opwire.Outcome) {
	args := "{}"
	if len(req.Args) > 0 {
		var v any
		if buscodec.NewCBOR().Decode(req.Args, &v) == nil {
			if b, err := json.Marshal(v, json.Deterministic(true)); err == nil {
				args = string(b)
			}
		}
	}
	inst.mu.Lock()
	inst.submitted = append(inst.submitted, submittedOp{window: key, op: op, writer: req.Writer, args: args})
	inst.mu.Unlock()
	return inst.eng(key).Submit(ctx, op, req)
}

// person changes a note as the person would, between two frames: the
// engine sees it as an observed change by the person, not a command.
func (inst *noteHost) person(key uint64, text string) {
	inst.frameMu.Lock()
	defer inst.frameMu.Unlock()
	inst.mu.Lock()
	n := inst.notes[key]
	inst.mu.Unlock()
	n.text = text
}

func (inst *noteHost) Marks() *inscribe.Scene {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.scene == nil {
		inst.scene = inscribe.NewScene()
	}
	return inst.scene
}

func (inst *noteHost) eng(k uint64) *opengine.Engine {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.engines[k]
}
func (inst *noteHost) OpsInstances() (out []opwire.InstanceInfo) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for k := range inst.engines {
		out = append(out, opwire.InstanceInfo{App: notesId, Alias: notesId.DerivedAlias(), Key: k, Title: "Notes", Ops: true, Confined: inst.sealed[k]})
	}
	return
}
func (inst *noteHost) OpsRenderGoroutine() uint64 { return 0 }
func (inst *noteHost) OpsStatus(k uint64, id string) (opwire.Outcome, bool) {
	return inst.eng(k).Status(id)
}
func (inst *noteHost) OpsCancel(k uint64, id string) (opwire.Outcome, bool) {
	return inst.eng(k).Cancel(id)
}
func (inst *noteHost) OpsExpire(k uint64, ids []string, reason string) {
	inst.eng(k).Expire(ids, reason)
}
func (inst *noteHost) OpsAttach(k uint64, a bool) bool { inst.eng(k).SetAttached(a); return true }
func (inst *noteHost) RenderSvg(k uint64, recheck func() bool) (string, error) {
	return "", nil
}
func (inst *noteHost) RenderPixels(k []uint64, recheck func() bool) (string, error) {
	return "", nil
}
func (inst *noteHost) RenderTree(k []uint64, recheck func() bool) (string, error) {
	return "", nil
}
func (inst *noteHost) OpsArrange(string, []uint64) error                         { return nil }
func (inst *noteHost) OpsRaise(uint64) error                                     { return nil }
func (inst *noteHost) OpsPlace(uint64, float32, float32, float32, float32) error { return nil }
func (inst *noteHost) OpsLayout(string, float32, int) error                      { return nil }
func (inst *noteHost) OpsFloat(uint64, bool) error                               { return nil }
func (inst *noteHost) OpsClose(uint64) error                                     { return nil }
func (inst *noteHost) SourceStatus(string) (capture.SourceResult, bool) {
	return capture.SourceResult{}, false
}
func (inst *noteHost) OpsRevisions(k uint64) (map[string]uint64, bool) {
	r, _ := inst.eng(k).SnapshotRevisions()
	return r, true
}
func (inst *noteHost) OpsUndo(k uint64, id string) bool { return inst.eng(k).Undo(id) }
func (inst *noteHost) OpsUndoStatus(k uint64, id string) (string, bool) {
	return inst.eng(k).UndoStatus(id)
}
func (inst *noteHost) OpsLogSince(k uint64, seq uint64) ([]opengine.LogEntry, uint64, bool) {
	e := inst.eng(k)
	return e.LogSince(seq), e.LogSeq(), true
}
func (inst *noteHost) OpsOpen(appId app.AppIdT, kind string, cfg []byte) (uint64, error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	key := uint64(100 + len(inst.engines))
	n := &note{text: "first"}
	ops := inst.ops
	if ops == nil {
		ops = noteOps
	}
	inst.engines[key], inst.notes[key] = opengine.New(context.Background(), ops.Catalog(), ops.Bind(n)), n
	return key, nil
}

func (inst *noteHost) frames(ctx context.Context) {
	for ctx.Err() == nil {
		inst.mu.Lock()
		engs := make([]*opengine.Engine, 0, len(inst.engines))
		for _, e := range inst.engines {
			engs = append(engs, e)
		}
		inst.mu.Unlock()
		inst.frameMu.Lock()
		for _, e := range engs {
			e.BeginFrame()
			e.ApplyQueued()
			e.TakeSnapshot()
			e.EndFrame()
		}
		inst.frameMu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
}

// scriptedModel answers with one scripted reply per call; past failAfter
// calls, when set, it fails them as a cancelled turn would.
type scriptedModel struct {
	mu        sync.Mutex
	replies   []openaichat.CompletionResponse
	seen      []openaichat.CompletionRequest
	failAfter int
	// fail, when set, answers every call past the script's end.
	fail error
}

func (inst *scriptedModel) Complete(_ context.Context, req openaichat.CompletionRequest) (openaichat.CompletionResponse, error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.seen = append(inst.seen, req)
	if inst.failAfter > 0 && len(inst.seen) > inst.failAfter {
		return openaichat.CompletionResponse{}, context.Canceled
	}
	if len(inst.replies) == 0 {
		if inst.fail != nil {
			return openaichat.CompletionResponse{}, inst.fail
		}
		return openaichat.CompletionResponse{Content: "nothing more", FinishReason: "stop"}, nil
	}
	r := inst.replies[0]
	inst.replies = inst.replies[1:]
	return r, nil
}
func (inst *scriptedModel) Close() (err error) { return }

func toolCall(id string, name string, args string) openaichat.CompletionResponse {
	return openaichat.CompletionResponse{FinishReason: "tool_calls",
		ToolCalls: []openaichat.ToolCall{{Id: id, Name: name, Arguments: args}}}
}

// ADR-0269 M5: one turn of the coordinator asks for access, opens a window
// it may open, reads it — untrusted, so delimited — and writes to it, every
// call through the host's dispatcher.
func TestTheCoordinatorsToolLoop(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("c1", "request_access", `{"plan":"tidy the note","open":[{"app":"notes"}]}`),
		toolCall("c2", "open_window", `{"app":"notes"}`),
		toolCall("c3", "call_operation", `{"window":100,"operation":"get_note","args":{}}`),
		toolCall("s1", "call_operation", `{"window":100,"operation":"set_note","text":"tidied"}`),
		toolCall("s2", "call_operation", `{"window":100,"operation":"set_note","reason":"tidy it"}`),
		toolCall("c4", "call_operation", `{"window":100,"operation":"set_note","args":{"text":"tidied"},"reason":"tidy it"}`),
		{Content: "done", FinishReason: "stop"},
	}}
	host, coord, cli, req, ctx := coordRig(t, bus, model, false)

	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	assert.Equal(t, "done", res.final.Content)
	assert.Equal(t, "tidied", host.notes[100].text, "the write went through the host to the window")
	require.Len(t, res.activity, 6)
	assert.Len(t, res.calls, 7, "every model call of the turn is recorded, the answering one included")
	assert.Contains(t, res.activity[1], "opened notes as window 100")
	assert.Contains(t, res.activity[5], "set_note in window 100")

	var readBack string
	replies := map[string]string{}
	for _, m := range res.messages {
		if m.Role == openaichat.ChatRoleTool {
			replies[m.ToolCallId] = m.Content
		}
	}
	readBack = replies["c3"]
	assert.Contains(t, replies["s1"], "put text under args", "a key beside window and operation is named, not dropped")
	assert.Contains(t, replies["s2"], "you sent no args", "a refusal of missing args says where they go")
	assert.True(t, strings.HasPrefix(readBack, untrustedOpen), "an untrusted result reaches the model delimited: %s", readBack)
	assert.Contains(t, readBack, `"text":"first"`)
	task, tainted, _ := coord.state()
	assert.NotEmpty(t, task)
	assert.True(t, tainted)
	model.mu.Lock()
	assert.Len(t, model.seen[0].Tools, 1+len((&coordinator{}).fixedTools()), "every call offers the fixed tools and recall")
	model.mu.Unlock()
}

// A turn that called tools and stopped without an answer keeps its calls
// in the transcript and marks the person's message unanswered; the journal
// drops it from the projection, since an unanswered turn is not resent
// (ADR-0265 §SD3).
func TestAStoppedTurnKeepsItsCallsShown(t *testing.T) {
	conv := newConversation()
	req := conv.request("go")
	conv.begin("go", 1, false)
	conv.landTurn(req, &turnResult{activity: []string{"get_note in window 100 · completed"}, stopped: "the model kept calling tools past 24 rounds"}, nil, 2)
	require.Len(t, conv.entries, 2)
	assert.True(t, conv.entries[0].failed)
	assert.Contains(t, conv.entries[0].reason, "24 rounds")
	assert.Equal(t, speakerTool, conv.entries[1].speaker)
}

// coordRig wires a coordinator to a note host through the dispatcher under
// test grants, with model answering; opTools turns operation tools on.
func coordRig(t *testing.T, bus *inprocbus.Inst, model *scriptedModel, opTools bool) (host *noteHost, coord *coordinator, cli *llm.Client, req llm.Request, ctx context.Context) {
	t.Helper()
	return coordRigWith(t, bus, model, opTools, noteOps, nil)
}

// coordRigWith is coordRig over the given operations. With store, the host's
// services check the journal over it as a real host's do (ADR-0357, ADR-0358
// §SD7), and the coordinator journals there.
func coordRigWith(t *testing.T, bus *inprocbus.Inst, model *scriptedModel, opTools bool, ops *appops.Set[*note, noteSnap], store agentrun.StoreI) (host *noteHost, coord *coordinator, cli *llm.Client, req llm.Request, ctx context.Context) {
	t.Helper()
	return coordRigCfg(t, bus, model, opTools, ops, store, nil)
}

// coordRigCfg is coordRigWith with the host's agent service configured by
// configure, after the rig's own settings, and with more apps registered
// beside the notes.
func coordRigCfg(t *testing.T, bus *inprocbus.Inst, model *scriptedModel, opTools bool, ops *appops.Set[*note, noteSnap], store agentrun.StoreI,
	configure func(cfg *agent.Config), more ...app.Manifest) (host *noteHost, coord *coordinator, cli *llm.Client, req llm.Request, ctx context.Context) {
	t.Helper()
	var llmJournal llm.JournalCheckerI = llm.AcceptAnyJournal{}
	var intents agent.IntentCheckerI = agent.AcceptAnyIntent{}
	if store != nil {
		llmJournal, intents = llm.StoreJournal(store), agent.StoreIntents(store)
	}
	svc, err := llm.NewService(context.Background(), bus, zerolog.Nop(), llm.Config{Journal: llmJournal, Endpoint: "http://127.0.0.1:1234/v1", Model: "m", Client: model})
	require.NoError(t, err)
	t.Cleanup(svc.Close)

	reg := app.NewRegistry()
	require.NoError(t, reg.RegisterFactory(app.Manifest{Id: notesId, Display: "Notes", Summary: "keep a note",
		Surface: app.SurfaceWindowed, Topics: []app.TopicT{app.Topics()[0]}, Operations: ops.Catalog(), Notifications: notesNotifications,
		Help: fstest.MapFS{"overview.md": {Data: []byte("# Notes\n\nA note holds one text.\n\n## Tidying\n\nTidy a note by replacing its text with set_note.\n")}}},
		func() (app.AppI, error) { return nil, nil }))
	for _, m := range more {
		require.NoError(t, reg.RegisterFactory(m, func() (app.AppI, error) { return nil, nil }))
	}
	host = &noteHost{ops: ops, engines: map[uint64]*opengine.Engine{}, notes: map[uint64]*note{}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go host.frames(ctx)
	hostClient := bus.NewClient(opwire.HostOpsAppId, []app.SubjectFilter{
		{Pattern: opwire.Pattern, Direction: app.CapDirectionSub},
		{Pattern: inprocbus.InboxPrefix + ">", Direction: app.CapDirectionPub},
	})
	_, err = hostClient.Subscribe(opwire.Pattern, func(msg *app.Msg) {
		_, key, op, _ := opwire.ParseSubject(msg.Subject)
		req, _ := buscodec.Decode[opwire.CallRequest](msg.Payload)
		_ = buscodec.Reply(hostClient.Publish, msg.Reply, opwire.CallReply{V: opwire.WireVersion, Outcome: host.submit(msg.Context(), key, op, req)})
	})
	require.NoError(t, err)
	acfg := agent.Config{Journal: intents, Registry: reg, Host: host, TestGrants: true, Pace: time.Millisecond}
	if configure != nil {
		configure(&acfg)
	}
	asvc, err := agent.NewService(ctx, bus, zerolog.Nop(), acfg)
	require.NoError(t, err)
	t.Cleanup(asvc.Close)

	chatBus := bus.NewClient(ManifestId, manifest.Caps)
	cli = llm.NewClient(chatBus)
	cli.Timeout = 10 * time.Second
	conv := newConversation()
	coord = newCoordinator(agent.NewClient(chatBus), nil, conv.id)
	if store != nil {
		coord.store = store
	}
	req = conv.request("please tidy my note")
	req.Messages = append([]openaichat.Message{{Role: openaichat.ChatRoleSystem, Content: coordinatorPrompt}}, req.Messages...)
	coord.opTools = opTools
	coord.offer(true, false)
	return
}

func toolReplies(msgs []openaichat.Message) (replies map[string]string) {
	replies = map[string]string{}
	for _, m := range msgs {
		if m.Role == openaichat.ChatRoleTool {
			replies[m.ToolCallId] = m.Content
		}
	}
	return
}

// A refusal says what to do next; the same refused call is not made again
// until something else went through; describe_app gives schemas as objects.
func TestRefusalsSayWhatToDoNextAndARepeatIsNotMade(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("r1", "request_access", `{"plan":"tidy the note"}`),
		toolCall("r2", "request_access", `{"plan":"tidy the note"}`),
		toolCall("r3", "request_access", `{"plan":"tidy the note","open":[{"app":"notes"}]}`),
		toolCall("o1", "open_window", `{"app":"notes"}`),
		toolCall("s1", "call_operation", `{"window":100,"operation":"set_note","args":{}}`),
		toolCall("s2", "call_operation", `{"window":100,"operation":"set_note","args":{}}`),
		toolCall("d1", "describe_app", `{"app":"notes","operation":"set_note"}`),
		{Content: "done", FinishReason: "stop"},
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	replies := toolReplies(res.messages)

	assert.Contains(t, replies["r1"], `next: {"tool":"request_access"`, "a grant with nothing to open says to name the app")
	assert.Contains(t, replies["r2"], "same call that was just refused")
	assert.Contains(t, replies["r3"], "access granted")
	assert.Contains(t, replies["r3"], "the task may make ", "the answer states the grant's bounds")
	var s1 callOutcome
	require.NoError(t, json.Unmarshal([]byte(replies["s1"]), &s1))
	assert.Equal(t, "refused", s1.Phase)
	require.NotNil(t, s1.Next)
	assert.Equal(t, "call_operation", s1.Next.Tool)
	assert.Contains(t, string(s1.Next.ArgsSchema), `"properties"`, "a schema refusal carries the schema")
	assert.Contains(t, replies["s2"], "same call that was just refused")
	assert.Contains(t, replies["d1"], `"args_schema":{`, "schemas are JSON objects, not text")
}

// A refused call is not made again within its turn, and is made again in
// the next one: the person's message is a change, and a request that
// expired while they were away reaches their dialog again.
func TestARefusalIsForgottenWhenTheNextTurnStarts(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	_, coord, _, _, ctx := coordRig(t, bus, &scriptedModel{}, false)
	call := openaichat.ToolCall{Id: "r", Name: "request_access", Arguments: `{"plan":"tidy the note"}`}
	first, _ := coord.exec(ctx, toolOrigin{}, call)
	require.Contains(t, first, "next:", "a grant with nothing to open is refused")
	again, _ := coord.exec(ctx, toolOrigin{}, call)
	assert.Contains(t, again, "same call that was just refused")
	coord.forgetRefusals()
	next, _ := coord.exec(ctx, toolOrigin{}, call)
	assert.NotContains(t, next, "same call that was just refused")
}

// With operation tools on, a window's operations are typed tools of their
// own, and calling one goes through the dispatcher like call_operation.
func TestOperationToolsCallAWindowsOperationDirectly(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("r1", "request_access", `{"plan":"tidy the note","open":[{"app":"notes"}]}`),
		toolCall("o1", "open_window", `{"app":"notes"}`),
		toolCall("g1", "w100_get_note", `{}`),
		toolCall("t1", "w100_set_note", `{"text":"typed","reason":"tidy it"}`),
		{Content: "done", FinishReason: "stop"},
	}}
	host, coord, cli, req, ctx := coordRig(t, bus, model, true)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	assert.Equal(t, "done", res.final.Content)
	host.mu.Lock()
	assert.Equal(t, "typed", host.notes[100].text)
	host.mu.Unlock()

	model.mu.Lock()
	defer model.mu.Unlock()
	assert.Len(t, model.seen[0].Tools, 1+len((&coordinator{}).fixedTools()), "no window, no operation tools")
	var names []string
	for _, tl := range model.seen[len(model.seen)-1].Tools {
		names = append(names, tl.Name)
	}
	assert.Contains(t, names, "w100_set_note")
	assert.Contains(t, names, "call_operation", "the fixed tools stay")
}

func TestARemedyOfDestinationsAsksForThem(t *testing.T) {
	coord := newCoordinator(nil, nil, "c")
	n := coord.nextFor(2, "run", &agent.Remedy{Destinations: []string{"clickhouse:localhost:8123"}})
	require.NotNil(t, n)
	assert.Equal(t, "request_access", n.Tool)
	assert.Equal(t, []string{"clickhouse:localhost:8123"}, n.Args["destinations"])
	assert.Contains(t, n.Then, "run in window 2 again")
	assert.Nil(t, coord.nextFor(2, "run", nil))
}

// The apps' help reaches the model: describe_app marks an app that has
// some, and read_help searches it, lists it and reads a section.
func TestReadHelpGivesTheModelTheAppsDocumentation(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("d1", "describe_app", `{}`),
		toolCall("h1", "read_help", `{"search":"tidy"}`),
		toolCall("h2", "read_help", `{"app":"notes"}`),
		toolCall("h3", "read_help", `{"app":"notes","doc":"overview","section":"tidying"}`),
		toolCall("h4", "read_help", `{"app":"notes","doc":"nope"}`),
		{Content: "done", FinishReason: "stop"},
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	replies := toolReplies(res.messages)

	assert.Contains(t, replies["d1"], `"help":true`)
	assert.Contains(t, replies["h1"], `"section":"tidying"`)
	assert.Contains(t, replies["h2"], `"doc":"overview"`)
	assert.Contains(t, replies["h3"], "replacing its text with set_note")
	assert.False(t, strings.HasPrefix(replies["h3"], untrustedOpen), "an app's own help is not untrusted content")
	assert.Contains(t, replies["h4"], "no help document")
	_, tainted, _ := coord.state()
	assert.False(t, tainted, "reading help taints nothing")
}

// A model that would call tools forever is asked, on the last round, to
// answer without them; the turn ends with that answer, and the note asking
// for it stays out of the history.
func TestTheLastRoundAsksForAnAnswer(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	var replies []openaichat.CompletionResponse
	for i := 0; i < defaultRounds-1; i++ {
		replies = append(replies, toolCall("l"+strconv.Itoa(i), "list_windows", `{}`))
	}
	replies = append(replies, openaichat.CompletionResponse{Content: "Here is what I found.", FinishReason: "stop"})
	model := &scriptedModel{replies: replies}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	var rounds []int
	res, err := runTurn(ctx, cli, coord, req, func(round int, doing string) {
		if len(rounds) == 0 || rounds[len(rounds)-1] != round {
			rounds = append(rounds, round)
		}
	})
	require.NoError(t, err)
	assert.Empty(t, res.stopped)
	assert.Equal(t, "Here is what I found.", res.final.Content)
	assert.Len(t, rounds, defaultRounds, "every round is reported")

	model.mu.Lock()
	defer model.mu.Unlock()
	require.Len(t, model.seen, defaultRounds)
	last := model.seen[defaultRounds-1]
	// The note is all that marks the last round: the request begins as
	// the round before it did, tools and choice included, so what a
	// server kept of that round still holds.
	before := model.seen[defaultRounds-2]
	assert.Empty(t, last.ToolChoice, "the choice is not forced: the note says it")
	assert.Equal(t, before.Tools, last.Tools)
	require.Greater(t, len(last.Messages), len(before.Messages))
	assert.Equal(t, before.Messages, last.Messages[:len(before.Messages)], "the last round extends the round before it")
	assert.Equal(t, lastRoundNote, last.Messages[len(last.Messages)-1].Content)
	assert.Empty(t, model.seen[0].ToolChoice, "earlier rounds leave the choice to the model")
	for _, m := range res.messages {
		assert.NotEqual(t, lastRoundNote, m.Content, "the note is not resent next turn")
	}
}

// A turn that keeps calling tools is told, roundsLowAt rounds before its
// end, how many it has left and how to ask for more, once, while it can
// still call request_access; the notice stays in the history after.
func TestRoundsRunningLowAreToldOnce(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	var replies []openaichat.CompletionResponse
	for i := 0; i < defaultRounds-1; i++ {
		replies = append(replies, toolCall("l"+strconv.Itoa(i), "list_windows", `{}`))
	}
	replies = append(replies, openaichat.CompletionResponse{Content: "Here is what I found.", FinishReason: "stop"})
	model := &scriptedModel{replies: replies}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	_, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)

	model.mu.Lock()
	defer model.mu.Unlock()
	require.Len(t, model.seen, defaultRounds)
	left := roundsLowAt(defaultRounds)
	want := "This turn has " + strconv.Itoa(left) + " of its " + strconv.Itoa(defaultRounds) + " rounds of tool calls left"
	count := func(msgs []openaichat.Message) (n int) {
		for _, m := range msgs {
			if strings.Contains(m.Content, want) {
				n++
			}
		}
		return
	}
	at := defaultRounds - left
	assert.Zero(t, count(model.seen[at-1].Messages), "not before the mark")
	assert.Equal(t, 1, count(model.seen[at].Messages), "told at the mark")
	assert.Equal(t, 1, count(model.seen[defaultRounds-1].Messages), "kept, and told once")
	assert.Contains(t, roundsLowNote, "request_access with rounds")
}

// A call's title is the person's: shown while it runs and in the
// transcript, never dispatched, and no part of what makes a call the same.
func TestATitleIsShownAndNotDispatched(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("r1", "request_access", `{"plan":"tidy the note","open":[{"app":"notes"}],"title":"Asking for the notes"}`),
		toolCall("o1", "open_window", `{"app":"notes","title":"Opening notes"}`),
		toolCall("g1", "call_operation", `{"window":100,"operation":"get_note","args":{},"title":"Reading the note\nnow"}`),
		toolCall("s1", "call_operation", `{"window":100,"operation":"set_note","args":{},"title":"Writing it"}`),
		toolCall("s2", "call_operation", `{"window":100,"operation":"set_note","args":{},"title":"Writing it, again"}`),
		{Content: "done", FinishReason: "stop"},
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	var doing []string
	res, err := runTurn(ctx, cli, coord, req, func(round int, d string) {
		if d != "" {
			doing = append(doing, d)
		}
	})
	require.NoError(t, err)
	replies := toolReplies(res.messages)
	assert.Contains(t, res.activity[2], "Reading the note now · get_note in window 100", "one line, before the call's own line")
	assert.NotContains(t, replies["g1"], "error", "the title is no stray key")
	assert.Contains(t, replies["s2"], "same call that was just refused", "a new title does not make a new call")
	assert.Equal(t, []string{"Asking for the notes", "Opening notes", "Reading the note now", "Writing it", "Writing it, again"}, doing)

	model.mu.Lock()
	defer model.mu.Unlock()
	for _, tl := range model.seen[0].Tools {
		assert.Contains(t, string(tl.Parameters), `"title"`, tl.Name)
	}
}

func TestAnOperationsOwnTitleArgumentStaysItsOwn(t *testing.T) {
	_, titled := withReason(`{"type":"object","properties":{"title":{"type":"string"}},"required":["title"]}`)
	assert.False(t, titled)
	v, titled := withReason(`{"type":"object","properties":{"text":{"type":"string"}}}`)
	assert.True(t, titled)
	assert.Contains(t, string(v), `"reason"`)
	assert.Equal(t, strings.Repeat("x", maxTitleRunes-1)+"…", cleanTitle(strings.Repeat("x", 100)))
}

// A task that is gone does not strand the conversation: the call says so,
// the grant is forgotten, and the next request_access starts a new task.
func TestAnEndedTaskIsReplacedByTheNextRequest(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("r1", "request_access", `{"plan":"tidy the note","open":[{"app":"notes"}]}`),
		{Content: "asked", FinishReason: "stop"},
		toolCall("g1", "list_windows", `{}`),
		toolCall("r2", "request_access", `{"plan":"tidy the note again","open":[{"app":"notes"}]}`),
		toolCall("o1", "open_window", `{"app":"notes"}`),
		toolCall("g2", "call_operation", `{"window":100,"operation":"get_note","args":{}}`),
		{Content: "done", FinishReason: "stop"},
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	_, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	first, _, _ := coord.state()
	require.NotEmpty(t, first)
	coord.mu.Lock()
	coord.grant.Handle = "no-such-handle" // the task is gone
	coord.mu.Unlock()

	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	replies := toolReplies(res.messages)
	assert.Contains(t, replies["g1"], "request_access starts a new one")
	assert.Contains(t, replies["r2"], "access granted")
	assert.NotContains(t, replies["g2"], "denied")
	second, _, _ := coord.state()
	assert.NotEmpty(t, second)
	assert.NotEqual(t, first, second, "a new task")
}

// A window the conversation opened is left to the person when its task
// ends, and a later task takes it up again by its key: stop_task names the
// key, and request_access shares it. A window the conversation did not open
// is not asked for by key.
func TestALaterTaskTakesUpAWindowTheConversationOpened(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("r1", "request_access", `{"plan":"tidy the note","open":[{"app":"notes"}]}`),
		toolCall("o1", "open_window", `{"app":"notes"}`),
		toolCall("s1", "stop_task", `{}`),
		{Content: "done", FinishReason: "stop"},
		toolCall("r2", "request_access", `{"plan":"someone else's window","windows":[7]}`),
		toolCall("r3", "request_access", `{"plan":"tidy the note again","windows":[100]}`),
		toolCall("w1", "list_windows", `{}`),
		toolCall("g1", "call_operation", `{"window":100,"operation":"get_note","args":{}}`),
		{Content: "done again", FinishReason: "stop"},
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	replies := toolReplies(res.messages)
	require.Contains(t, replies["o1"], `"window":100`)
	assert.Contains(t, replies["s1"], "100 (notes)")
	assert.Contains(t, replies["s1"], "windows: [key]")
	assert.Contains(t, coord.noTaskText(), "100 (notes)", "a model without a task is told of them")

	res, err = runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	replies = toolReplies(res.messages)
	assert.Contains(t, replies["r2"], "window 7 is not one this conversation opened")
	assert.Contains(t, replies["r3"], "access granted")
	assert.Contains(t, replies["w1"], "100")
	assert.NotContains(t, replies["g1"], "denied")
	assert.NotContains(t, replies["g1"], "error")
}

// A model names the apps to open as it likes — a bare string, the display
// name — and the window opens; the grant's reply says what open_window may
// open. An item naming no app is refused by name, and nothing is asked.
func TestOpenTakesTheShapesModelsWrite(t *testing.T) {
	for _, open := range []string{`["notes"]`, `[{"app":"Notes"}]`, `"notes"`} {
		bus := inprocbus.NewInst(zerolog.Nop())
		model := &scriptedModel{replies: []openaichat.CompletionResponse{
			toolCall("c1", "request_access", `{"plan":"p","open":`+open+`}`),
			toolCall("c2", "open_window", `{"app":"notes"}`),
			{Content: "done", FinishReason: "stop"},
		}}
		_, coord, cli, req, ctx := coordRig(t, bus, model, false)
		res, err := runTurn(ctx, cli, coord, req, nil)
		require.NoError(t, err)
		r := toolReplies(res.messages)
		assert.Contains(t, r["c1"], "open_window may now open:", open)
		assert.Contains(t, r["c2"], `"window":100`, open)
	}

	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("c1", "request_access", `{"plan":"p","open":[{"name":"notes"}]}`),
		{Content: "done", FinishReason: "stop"},
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	assert.Contains(t, toolReplies(res.messages)["c1"], "this item names no app")
	task, _, _ := coord.state()
	assert.Empty(t, task, "nothing was asked")
}

// A refused open_window says what to do: ask for the app when the grant
// does not name it, look it up when no app answers to the name.
func TestARefusedOpenSaysWhatToDoNext(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("c1", "request_access", `{"plan":"p","open":["notes"]}`),
		toolCall("c2", "open_window", `{"app":"notepad"}`),
		{Content: "done", FinishReason: "stop"},
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	r := toolReplies(res.messages)
	assert.Contains(t, r["c2"], `no app named "notepad"`)
	assert.Contains(t, r["c2"], `next: {"tool":"describe_app"`)
	assert.Contains(t, openNext("notes", "the grant does not let the task open windows of x"), `"tool":"request_access"`)
}

// arrange_windows needs the desktop: refused with the request_access that
// asks for it, and completed once that is granted (ADR-0276 §SD4).
func TestArrangeWindowsAsksForTheDesktop(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("r1", "request_access", `{"plan":"tidy the desktop","open":["notes"]}`),
		toolCall("a1", "arrange_windows", `{"command":"cascade"}`),
		toolCall("r2", "request_access", `{"plan":"tidy the desktop","desktop":true}`),
		toolCall("a2", "arrange_windows", `{"command":"columns","windows":[100]}`),
		toolCall("x1", "raise_window", `{"window":7}`),
		toolCall("l1", "set_layout", `{"layout":"main-stack","main_ratio":0.5}`),
		toolCall("f1", "float_window", `{"window":100,"floating":true}`),
		{Content: "done", FinishReason: "stop"},
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	replies := toolReplies(res.messages)
	assert.Contains(t, replies["a1"], "input_required")
	assert.Contains(t, replies["a1"], `"desktop":true`, "the refusal names the request that lifts it")
	assert.Contains(t, replies["r2"], "access granted")
	assert.Contains(t, replies["a2"], "completed")
	assert.Contains(t, replies["x1"], "does not cover", "a window outside the task is not raised")
	assert.Contains(t, replies["l1"], "completed", "the layout rides on the desktop grant (ADR-0346 §SD6)")
	assert.Contains(t, replies["f1"], "completed")
}

// The settings are a ceiling the host enforces (ADR-0280): a model asking
// for more than they allow is refused before anyone is asked, and is told
// what they allow on the turn they change.
func TestTheSettingsCeilingBindsTheModel(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("r1", "request_access", `{"plan":"tidy the note","open":[{"app":"notes"}]}`),
		{Content: "I may only read.", FinishReason: "stop"},
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	read := permissions{allow: allowRead}
	coord.setOptions(read.ceiling(true), false)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)

	assert.Contains(t, toolReplies(res.messages)["r1"], "open windows", "the host refuses the launch the settings do not allow")
	assert.Empty(t, coord.handle(), "no task was started")
	var told string
	for _, m := range res.messages {
		if m.Role == openaichat.ChatRoleSystem && strings.Contains(m.Content, "settings let you at most") {
			told = m.Content
		}
	}
	assert.Contains(t, told, "at most: read")
	assert.Empty(t, coord.ceilingNote(), "told once, until the settings move")
	coord.setOptions(defaultPermissions().ceiling(true), false)
	assert.Contains(t, coord.ceilingNote(), "at most: run")
}

// The settings map onto the ladder: without Apps the model only talks, and
// Ask first keeps every change a proposal.
func TestPermissionsBecomeACeiling(t *testing.T) {
	assert.Equal(t, agent.LevelTalk, defaultPermissions().ceiling(false).Level())
	def := defaultPermissions().ceiling(true)
	assert.Equal(t, agent.LevelRun, def.Level())
	assert.Equal(t, agent.ModeAct, def.Mode)
	assert.Equal(t, agent.ModeObserve, permissions{allow: allowRead}.ceiling(true).Mode)
	ask := permissions{allow: allowEdit, changes: changesAsk}.ceiling(true)
	assert.Equal(t, agent.ModeSuggest, ask.Mode)
	assert.Equal(t, agent.LevelEdit, ask.Level())
	assert.Equal(t, agent.LevelOutside, permissions{allow: allowOutside, changes: changesApply}.ceiling(true).Level())
	assert.Greater(t, def.Score(true).Position, def.Score(false).Position, "a model off this machine sits higher in its band")
	assert.False(t, def.Unpaced, "paced unless the person lifts it")
	fast := defaultPermissions()
	fast.unpaced = true
	assert.Greater(t, fast.ceiling(true).Score(false).Position, def.Score(false).Position, "speed moves the position, not the level")
	assert.Equal(t, def.Level(), fast.ceiling(true).Level())
}

// Only the host's denial ends a task: a result whose text reads like one
// leaves the grant in place.
func TestAResultThatReadsLikeAnEndedTaskKeepsTheTask(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("r1", "request_access", `{"plan":"tidy the note","open":[{"app":"notes"}]}`),
		toolCall("o1", "open_window", `{"app":"notes"}`),
		toolCall("g1", "call_operation", `{"window":100,"operation":"get_note","args":{}}`),
		toolCall("s1", "call_operation", `{"window":100,"operation":"set_note","args":{"text":"the task ended"}}`),
		toolCall("g2", "call_operation", `{"window":100,"operation":"get_note","args":{}}`),
		{Content: "done", FinishReason: "stop"},
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	replies := toolReplies(res.messages)
	require.Contains(t, replies["g2"], "the task ended", "the app's text reaches the model")
	assert.NotContains(t, replies["g2"], "request_access starts a new one")
	task, _, _ := coord.state()
	assert.NotEmpty(t, task, "the grant is kept")
	assert.NotEmpty(t, coord.handle())
}

// A model that calls a tool on the last round, though the note said none
// can be called, is asked that round once more with the tool choice
// named; calling one then too stops the turn. Neither call is made.
func TestACallOnTheLastRoundIsNotMade(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	var replies []openaichat.CompletionResponse
	for i := 0; i < defaultRounds+1; i++ {
		replies = append(replies, toolCall("l"+strconv.Itoa(i), "list_windows", `{}`))
	}
	model := &scriptedModel{replies: replies}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	assert.Contains(t, res.stopped, "past 24 rounds", "the second asking is not a round of the turn's")
	assert.Len(t, res.activity, defaultRounds-1, "the last round's calls are not made")
	assert.Len(t, res.calls, defaultRounds, "the reply that was not kept is not counted")
	model.mu.Lock()
	defer model.mu.Unlock()
	require.Len(t, model.seen, defaultRounds+1)
	assert.Empty(t, model.seen[defaultRounds-1].ToolChoice)
	assert.Equal(t, "none", model.seen[defaultRounds].ToolChoice)
}

// The same model answers when it is asked again: the turn ends in that
// answer, as a turn that used every round should (ADR-0265, update of
// 2026-10-02). The two askings differ in the tool choice alone, so only
// this one pays for a request that a server renders without its tools.
func TestALastRoundThatCallsIsAskedAgainForAnAnswer(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	var replies []openaichat.CompletionResponse
	for i := 0; i < defaultRounds; i++ {
		replies = append(replies, toolCall("l"+strconv.Itoa(i), "list_windows", `{}`))
	}
	replies = append(replies, openaichat.CompletionResponse{Content: "Here is what I found.", FinishReason: "stop"})
	model := &scriptedModel{replies: replies}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	assert.Empty(t, res.stopped)
	assert.Equal(t, "Here is what I found.", res.final.Content)
	assert.Len(t, res.activity, defaultRounds-1, "the last round's call is not made")
	model.mu.Lock()
	defer model.mu.Unlock()
	require.Len(t, model.seen, defaultRounds+1)
	first, again := model.seen[defaultRounds-1], model.seen[defaultRounds]
	assert.Empty(t, first.ToolChoice)
	assert.Equal(t, "none", again.ToolChoice)
	assert.Equal(t, first.Tools, again.Tools)
	assert.Equal(t, first.Messages, again.Messages, "the reply that called a tool is not kept")
	for _, m := range res.messages {
		assert.NotEqual(t, lastRoundNote, m.Content, "the note is not resent next turn")
		for _, c := range m.ToolCalls {
			assert.NotEqual(t, "l"+strconv.Itoa(defaultRounds-1), c.Id, "nor is the call that was not made")
		}
	}
}

// A turn stopped after a round answered keeps that round's call in the
// statistics: the host's trail holds it, and the panel must not drop it.
func TestAStoppedTurnKeepsItsAnsweredCalls(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{failAfter: 1, replies: []openaichat.CompletionResponse{
		toolCall("c1", "request_access", `{"plan":"tidy the note","open":[{"app":"notes"}]}`),
	}}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)

	_, err := runTurn(ctx, cli, coord, req, nil)
	require.ErrorIs(t, err, context.Canceled)
	answered := coord.answeredCalls()
	require.Len(t, answered, 1, "the round that answered")

	var st chatStats
	st.addTurn("conv", "turn-1", time.Now(), time.Now().UnixMilli(), &turnResult{calls: answered}, context.Canceled)
	require.Len(t, st.turns, 1)
	assert.Equal(t, outcomeCancelled, st.turns[0].outcome)
	assert.Equal(t, 1, st.turns[0].rounds)
	assert.Len(t, st.calls, 1)
}

// The hint that arguments go under args follows only a refusal of an
// operation that takes some: a window that cannot answer refuses get_state
// for a reason no argument changes.
func TestTheArgsHintFollowsOnlyAnOperationThatTakesArgs(t *testing.T) {
	assert.False(t, schemaTakesArgs(`{"type":"object","properties":{},"additionalProperties":false}`))
	assert.False(t, schemaTakesArgs(`{"type":"object"}`))
	assert.False(t, schemaTakesArgs(""))
	assert.True(t, schemaTakesArgs(`{"type":"object","properties":{"text":{"type":"string"}}}`))

	inst := &coordinator{windowApps: map[uint64]string{}, opCache: map[string][]agent.Operation{
		"notes": {{Name: "get_note", ArgsSchema: `{"type":"object","properties":{}}`},
			{Name: "set_note", ArgsSchema: `{"type":"object","properties":{"text":{"type":"string"}}}`}},
	}}
	inst.windowApps[7] = "notes"
	ctx := context.Background()
	assert.False(t, inst.takesArgs(ctx, 7, "get_note", nil))
	assert.True(t, inst.takesArgs(ctx, 7, "set_note", nil))
	assert.False(t, inst.takesArgs(ctx, 8, "set_note", nil), "an operation it cannot look up takes none")
	assert.True(t, inst.takesArgs(ctx, 8, "set_note", &agent.Remedy{ArgsSchema: `{}`}), "a refusal naming a schema answers it")
}

// A turn that ends without an answer leaves the projection with its notes,
// so the snapshots it told are told again on the next turn; a compaction
// in between clears every watermark instead of restoring it.
func TestAnUnansweredTurnTellsTheSnapshotsAgain(t *testing.T) {
	coord := newCoordinator(nil, nil, "c")
	coord.offer(true, false)
	coord.setOptions(defaultPermissions().ceiling(true), false)
	coord.offerArtefact(newArtefact())
	assert.Contains(t, coord.ceilingNote(), "at most: run")
	assert.Contains(t, coord.artefactNote(), "revision 0")

	marks := coord.toldNow()
	assert.Empty(t, coord.ceilingNote(), "told")
	assert.Empty(t, coord.artefactNote(), "told")
	coord.untell(marks)
	assert.Empty(t, coord.ceilingNote(), "the marks were taken after the notes were composed: nothing to put back")

	marks = coord.toldNow()
	coord.setOptions(permissions{allow: allowRead}.ceiling(true), false)
	assert.Contains(t, coord.ceilingNote(), "at most: read")
	_, _ = coord.artefactOf().commit(0, artRevision{text: "a\n"})
	assert.Contains(t, coord.artefactNote(), "revision 1")
	coord.untell(marks)
	assert.Contains(t, coord.ceilingNote(), "at most: read", "the failed turn's note is composed again")
	assert.Contains(t, coord.artefactNote(), "revision 1")

	marks = coord.toldNow()
	coord.mu.Lock()
	coord.cuts++
	coord.mu.Unlock()
	coord.untell(marks)
	assert.Contains(t, coord.ceilingNote(), "at most: read", "a cut in the turn makes every snapshot news")
	assert.Contains(t, coord.artefactNote(), "revision 1")
}

// Through the turn: a provider failure before any activity drops the turn,
// and the next turn's request carries the ceiling note again.
func TestAFailedTurnsNotesReachTheNextTurn(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	model := &scriptedModel{fail: errors.New("provider down")}
	_, coord, cli, req, ctx := coordRig(t, bus, model, false)
	_, err := runTurn(ctx, cli, coord, req, nil)
	require.Error(t, err)
	model.mu.Lock()
	model.replies, model.fail = []openaichat.CompletionResponse{{Content: "hello", FinishReason: "stop"}}, nil
	model.mu.Unlock()
	req.Turn = newTurn()
	res, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	var told int
	for _, m := range res.messages {
		if m.Role == openaichat.ChatRoleSystem && strings.Contains(m.Content, "settings let you at most") {
			told++
		}
	}
	assert.Equal(t, 1, told, "the failed turn's note left the projection; the next turn's carries it")
}
