package opengine

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// editor is a test app: one text resource bound to a widget, and a counter
// the app's own frame logic moves.
type editor struct {
	text     string
	focused  bool
	ticks    int
	disabled bool
}

type editorSnap struct {
	text     string
	disabled bool
}

type setTextArgs struct{ Text string }
type textResult struct{ Text string }

func editorSet() *appops.Set[*editor, editorSnap] {
	s := appops.NewSet(func(e *editor) editorSnap { return editorSnap{text: e.text, disabled: e.disabled} })
	s.Resource("text", "the text", func(e *editor) any { return e.text })
	s.Resource("ticks", "a counter the app moves", func(e *editor) any { return e.ticks })
	s.Editing("text", func(e *editor) bool { return e.focused })
	appops.Command(s, app.OperationSpec{Name: "set_text", Version: 1, Summary: "replace the text",
		Effect: app.OperationEffectDocument, Writes: []string{"text"}, Agents: true},
		func(e *editor, call app.OperationCall, in setTextArgs) (appops.None, error) {
			e.text = in.Text
			return appops.None{}, nil
		})
	appops.Query(s, app.OperationSpec{Name: "get_text", Version: 1, Summary: "read the text", Reads: []string{"text"}, Agents: true},
		func(sn editorSnap, in appops.None) (textResult, error) { return textResult{Text: sn.text}, nil })
	s.Available("set_text", func(sn editorSnap) (bool, string) { return !sn.disabled, "the editor is read-only" })
	return s
}

type harness struct {
	t   *testing.T
	ed  *editor
	eng *Engine
	n   int
}

func newHarness(t *testing.T) *harness {
	set := editorSet()
	ed := &editor{text: "start"}
	h := &harness{t: t, ed: ed, eng: New(context.Background(), set.Catalog(), set.Bind(ed))}
	h.eng.SetAttached(true) // a task works in the window, so each frame builds the view
	h.frame(nil)            // the first frame records the starting values
	return h
}

// frame runs one frame the way the window host does; during runs inside the
// app's Frame, writeBack after it, standing for the person's input that the
// frame's sync writes back.
func (inst *harness) frame(during func()) {
	inst.eng.BeginFrame()
	inst.eng.ApplyQueued()
	inst.eng.TakeSnapshot()
	if during != nil {
		during()
	}
	inst.eng.EndFrame()
}

func (inst *harness) call(op string, args any, expects map[string]uint64) opwire.Outcome {
	inst.n++
	var raw []byte
	if args != nil {
		var err error
		raw, err = buscodec.Encode(args)
		require.NoError(inst.t, err)
	}
	return inst.eng.Submit(inst.t.Context(), op, opwire.CallRequest{V: opwire.WireVersion, CallId: string(rune('a' + inst.n)), Args: raw,
		Expects: expects, Writer: opwire.WriterTask("t1")})
}

func (inst *harness) read() (text string, rev uint64) {
	out := inst.call("get_text", nil, nil)
	require.Equal(inst.t, opwire.PhaseCompleted, out.Phase)
	res, err := buscodec.Decode[textResult](out.Result)
	require.NoError(inst.t, err)
	return res.Text, out.Revisions["text"]
}

func TestCommandAppliesAfterTheFrameAndRendersInTheNext(t *testing.T) {
	h := newHarness(t)
	text, rev := h.read()
	assert.Equal(t, "start", text)
	out := h.call("set_text", setTextArgs{Text: "agent"}, map[string]uint64{"text": rev})
	assert.Equal(t, opwire.PhaseAccepted, out.Phase)
	assert.Equal(t, "start", h.ed.text, "nothing applies off the render goroutine")

	h.frame(nil)
	assert.Equal(t, "agent", h.ed.text)
	st, ok := h.eng.Status(string(rune('a' + h.n)))
	require.True(t, ok)
	assert.Equal(t, opwire.PhaseApplied, st.Phase)
	assert.Equal(t, rev+1, st.Revisions["text"])
	assert.Equal(t, opwire.WriterTask("t1"), h.eng.Writer("text"))

	h.frame(nil)
	st, _ = h.eng.Status(string(rune('a' + h.n)))
	assert.Equal(t, opwire.PhaseRendered, st.Phase)
	text, _ = h.read()
	assert.Equal(t, "agent", text)
}

// The person wins a tie: their change of frame N lands in the write-back,
// before the queued command is checked in frame N+1.
func TestSameFramePersonChangeWinsAndTheCommandConflicts(t *testing.T) {
	h := newHarness(t)
	_, rev := h.read()
	h.call("set_text", setTextArgs{Text: "agent"}, map[string]uint64{"text": rev})
	callId := string(rune('a' + h.n))
	h.ed.text = "person" // the write-back at the end of the frame the command was queued in
	h.frame(nil)
	assert.Equal(t, "person", h.ed.text)
	st, _ := h.eng.Status(callId)
	assert.Equal(t, opwire.PhaseConflict, st.Phase)
	assert.Equal(t, rev+1, st.Revisions["text"], "a conflict carries the current revision")
	assert.Equal(t, opwire.WriterPerson, h.eng.Writer("text"))
}

func TestCommandToAResourceBeingEditedConflicts(t *testing.T) {
	h := newHarness(t)
	_, rev := h.read()
	h.ed.focused = true
	h.call("set_text", setTextArgs{Text: "agent"}, map[string]uint64{"text": rev})
	h.frame(nil)
	st, _ := h.eng.Status(string(rune('a' + h.n)))
	assert.Equal(t, opwire.PhaseConflict, st.Phase)
	assert.Contains(t, st.Reason, "editing")
	assert.Equal(t, "start", h.ed.text)
}

func TestCommandWithoutAnExpectationAsksToReadFirst(t *testing.T) {
	h := newHarness(t)
	h.call("set_text", setTextArgs{Text: "agent"}, nil)
	h.frame(nil)
	st, _ := h.eng.Status(string(rune('a' + h.n)))
	assert.Equal(t, opwire.PhaseConflict, st.Phase)
	assert.Contains(t, st.Reason, "read first")
}

// A command that does not depend on what it writes staying as it was read
// needs no base revision, and the read-first conflict of one that does names
// the query that reports it.
func TestReadFirstNamesAQueryAndAnyRevisionSkipsTheCheck(t *testing.T) {
	h := newHarness(t)
	h.call("set_text", setTextArgs{Text: "agent"}, nil)
	h.frame(nil)
	st, _ := h.eng.Status(string(rune('a' + h.n)))
	assert.Contains(t, st.Reason, "get_text reports it")

	setAnyRevision(h, "set_text")
	h.call("set_text", setTextArgs{Text: "any"}, nil)
	h.frame(nil)
	assert.Equal(t, "any", h.ed.text)
}

// setAnyRevision marks an operation of the harness's catalog.
func setAnyRevision(h *harness, name string) {
	ops := h.eng.Catalog().Operations
	for i := range ops {
		if ops[i].Name == name {
			ops[i].AnyRevision = true
		}
	}
}

// A resource no query reports could never be read first, so a write to it is
// not held to a revision the caller has no way to learn.
func TestAWriteToAResourceNoQueryReportsGoesThrough(t *testing.T) {
	h := newHarness(t)
	ops := h.eng.Catalog().Operations
	for i := range ops {
		if ops[i].Name == "get_text" {
			ops[i].Reads = nil
		}
	}
	h.call("set_text", setTextArgs{Text: "agent"}, nil)
	h.frame(nil)
	assert.Equal(t, "agent", h.ed.text)
}

func TestUnavailableCommandIsRefused(t *testing.T) {
	h := newHarness(t)
	_, rev := h.read()
	h.ed.disabled = true
	h.frame(nil) // the snapshot now says read-only
	h.call("set_text", setTextArgs{Text: "agent"}, map[string]uint64{"text": rev})
	h.frame(nil)
	st, _ := h.eng.Status(string(rune('a' + h.n)))
	assert.Equal(t, opwire.PhaseRefused, st.Phase)
	assert.Equal(t, "the editor is read-only", st.Reason)
}

func TestCancelAndExpireOnlyTouchQueuedCommands(t *testing.T) {
	h := newHarness(t)
	_, rev := h.read()
	h.call("set_text", setTextArgs{Text: "x"}, map[string]uint64{"text": rev})
	first := string(rune('a' + h.n))
	h.call("set_text", setTextArgs{Text: "y"}, map[string]uint64{"text": rev})
	second := string(rune('a' + h.n))
	out, ok := h.eng.Cancel(first)
	require.True(t, ok)
	assert.Equal(t, opwire.PhaseCancelled, out.Phase)
	h.eng.Expire(nil, "task stopped")
	st, _ := h.eng.Status(second)
	assert.Equal(t, opwire.PhaseExpired, st.Phase)
	h.frame(nil)
	assert.Equal(t, "start", h.ed.text)
	h.eng.SetAttached(false)
	assert.False(t, h.eng.Busy())
}

// A paused window refuses commands, those queued before the pause included,
// and answers queries from its last snapshot (ADR-0354 §SD3).
func TestAPausedEngineRefusesCommandsAndAnswersQueries(t *testing.T) {
	h := newHarness(t)
	_, rev := h.read()
	h.call("set_text", setTextArgs{Text: "queued"}, map[string]uint64{"text": rev})
	queued := string(rune('a' + h.n))
	h.eng.SetPaused("the person paused this window")
	st, _ := h.eng.Status(queued)
	assert.Equal(t, opwire.PhaseRefused, st.Phase)
	assert.Equal(t, "the person paused this window", st.Reason)
	out := h.call("set_text", setTextArgs{Text: "while paused"}, map[string]uint64{"text": rev})
	assert.Equal(t, opwire.PhaseRefused, out.Phase)
	text, _ := h.read()
	assert.Equal(t, "start", text, "a query answers")
	h.frame(nil)
	assert.Equal(t, "start", h.ed.text, "nothing was applied")

	h.eng.SetPaused("")
	out = h.call("set_text", setTextArgs{Text: "resumed"}, map[string]uint64{"text": rev})
	assert.Equal(t, opwire.PhaseAccepted, out.Phase)
	h.frame(nil)
	assert.Equal(t, "resumed", h.ed.text)
}

func TestTheAppsOwnChangesAndGesturesAreAttributed(t *testing.T) {
	h := newHarness(t)
	h.frame(func() { h.ed.ticks++ })
	assert.Equal(t, opwire.WriterApp, h.eng.Writer("ticks"))
	h.frame(func() {
		args, err := buscodec.Encode(setTextArgs{Text: "by hand"})
		require.NoError(t, err)
		_, err = h.eng.Gesture("set_text", args)
		require.NoError(t, err)
	})
	assert.Equal(t, opwire.WriterPerson, h.eng.Writer("text"))
	log := h.eng.Log()
	require.NotEmpty(t, log)
	last := log[len(log)-1]
	assert.Equal(t, "set_text", last.Op)
	assert.Equal(t, opwire.WriterPerson, last.Writer)
}

func TestQueryBeforeTheFirstSnapshotIsRefused(t *testing.T) {
	set := editorSet()
	eng := New(context.Background(), set.Catalog(), set.Bind(&editor{}))
	eng.queryWait = 10 * time.Millisecond
	out := eng.Submit(t.Context(), "get_text", opwire.CallRequest{CallId: "q"})
	assert.Equal(t, opwire.PhaseRefused, out.Phase)
	out = eng.Submit(t.Context(), "nope", opwire.CallRequest{CallId: "n"})
	assert.Equal(t, opwire.PhaseRefused, out.Phase)
}

func TestNoViewIsBuiltWhileNoOneCanReadIt(t *testing.T) {
	set := editorSet()
	views := 0
	ed := &editor{text: "start"}
	eng := New(context.Background(), set.Catalog(), countingHandler{OperationsHandlerI: set.Bind(ed), views: &views})
	for range 3 {
		eng.BeginFrame()
		eng.ApplyQueued()
		eng.TakeSnapshot()
		eng.EndFrame()
	}
	assert.Zero(t, views, "an instance no task works in builds no view")
	_, asOf := eng.SnapshotRevisions()
	assert.Equal(t, uint64(3), asOf, "the revisions are still taken each frame")
	eng.SetAttached(true)
	eng.BeginFrame()
	eng.ApplyQueued()
	eng.TakeSnapshot()
	assert.Equal(t, 1, views)
}

// A task's first query can arrive before the frame that follows its
// attachment; it waits for that frame instead of being refused.
func TestAQueryWaitsForTheNextFrameToBuildAView(t *testing.T) {
	set := editorSet()
	ed := &editor{text: "start"}
	eng := New(context.Background(), set.Catalog(), set.Bind(ed))
	eng.BeginFrame()
	eng.ApplyQueued()
	eng.TakeSnapshot()
	eng.EndFrame()
	done := make(chan opwire.Outcome)
	go func() { done <- eng.Submit(t.Context(), "get_text", opwire.CallRequest{CallId: "q"}) }()
	require.Eventually(t, eng.Busy, time.Second, time.Millisecond, "a waiting query asks for frames")
	eng.BeginFrame()
	eng.ApplyQueued()
	eng.TakeSnapshot()
	out := <-done
	require.Equal(t, opwire.PhaseCompleted, out.Phase)
	assert.Equal(t, uint64(2), out.AsOf)
	res, err := buscodec.Decode[textResult](out.Result)
	require.NoError(t, err)
	assert.Equal(t, "start", res.Text)
	assert.False(t, eng.Busy())
}

func TestAQueryThatNoFrameAnswersIsRefused(t *testing.T) {
	set := editorSet()
	eng := New(context.Background(), set.Catalog(), set.Bind(&editor{}))
	eng.queryWait = 10 * time.Millisecond
	eng.BeginFrame()
	eng.ApplyQueued()
	eng.TakeSnapshot()
	out := eng.Submit(t.Context(), "get_text", opwire.CallRequest{CallId: "q"})
	assert.Equal(t, opwire.PhaseRefused, out.Phase)
	assert.Contains(t, out.Reason, "the window has drawn no frame for", "a window that drew once says how long ago, not that it never drew")
	assert.False(t, eng.Busy())
}

// fakeClock is a settable clock for the engine.
type fakeClock struct{ now time.Time }

func (inst *fakeClock) Now() time.Time { return inst.now }

// A window whose frames stopped says so: in the status of a command still
// queued, in a query answered from the last frame's snapshot, and in
// Stalled, which the host's window list reports.
func TestAStalledWindowSaysHowLongItHasNotDrawn(t *testing.T) {
	h := newHarness(t)
	clock := &fakeClock{now: time.Unix(1_000_000, 0)}
	h.eng.clock = clock.Now
	h.frame(nil)
	_, rev := h.read()
	assert.Zero(t, h.eng.Stalled())

	out := h.call("set_text", setTextArgs{Text: "agent"}, map[string]uint64{"text": rev})
	require.Equal(t, opwire.PhaseAccepted, out.Phase)
	id := string(rune('a' + h.n))
	st, _ := h.eng.Status(id)
	assert.Empty(t, st.Reason, "a command queued behind a live window says nothing more")

	clock.now = clock.now.Add(4*time.Minute + 12*time.Second)
	assert.Equal(t, 4*time.Minute+12*time.Second, h.eng.Stalled())
	st, _ = h.eng.Status(id)
	assert.Equal(t, opwire.PhaseAccepted, st.Phase)
	assert.Contains(t, st.Reason, "queued for the window's next frame")
	assert.Contains(t, st.Reason, "no frame for 4m12s")

	q := h.call("get_text", nil, nil)
	require.Equal(t, opwire.PhaseCompleted, q.Phase, "the last frame's snapshot still answers")
	assert.Contains(t, q.Reason, "read as of the window's last frame")

	h.frame(nil)
	assert.Zero(t, h.eng.Stalled())
	st, _ = h.eng.Status(id)
	assert.Equal(t, opwire.PhaseApplied, st.Phase)
	assert.Empty(t, st.Reason)
	q = h.call("get_text", nil, nil)
	assert.Empty(t, q.Reason)
}

// A command is checked for availability even when no view was built.
func TestUnavailableCommandIsRefusedWithoutAView(t *testing.T) {
	set := editorSet()
	ed := &editor{text: "start", disabled: true}
	eng := New(context.Background(), set.Catalog(), set.Bind(ed))
	eng.BeginFrame()
	eng.ApplyQueued()
	eng.TakeSnapshot()
	eng.EndFrame()
	revs, _ := eng.SnapshotRevisions()
	args, err := buscodec.Encode(setTextArgs{Text: "agent"})
	require.NoError(t, err)
	eng.Submit(t.Context(), "set_text", opwire.CallRequest{CallId: "c", Args: args, Expects: map[string]uint64{"text": revs["text"]},
		Writer: opwire.WriterTask("t1")})
	eng.BeginFrame()
	eng.ApplyQueued()
	st, _ := eng.Status("c")
	assert.Equal(t, opwire.PhaseRefused, st.Phase)
	assert.Equal(t, "start", ed.text)
}

// A command is checked against the instance as it is when it applies: what
// the previous frame's body changed after its view was taken counts, in
// both directions.
func TestAvailabilityIsReadWhenTheCommandApplies(t *testing.T) {
	h := newHarness(t)
	h.ed.disabled = true
	h.frame(func() { h.ed.disabled = false }) // the view says read-only; the frame then lifts it
	_, rev := h.read()
	out := h.call("set_text", setTextArgs{Text: "agent"}, map[string]uint64{"text": rev})
	require.Equal(t, opwire.PhaseAccepted, out.Phase)
	h.frame(func() { h.ed.disabled = true }) // the view says writable; the frame then locks it
	st, ok := h.eng.Status(string(rune('a' + h.n)))
	require.True(t, ok)
	assert.Equal(t, opwire.PhaseApplied, st.Phase, st.Reason)
	assert.Equal(t, "agent", h.ed.text)

	_, rev = h.read()
	out = h.call("set_text", setTextArgs{Text: "again"}, map[string]uint64{"text": rev})
	require.Equal(t, opwire.PhaseAccepted, out.Phase)
	h.frame(nil)
	st, ok = h.eng.Status(string(rune('a' + h.n)))
	require.True(t, ok)
	assert.Equal(t, opwire.PhaseRefused, st.Phase)
	assert.Equal(t, "agent", h.ed.text)
}

type countingHandler struct {
	app.OperationsHandlerI
	views *int
}

func (inst countingHandler) Snapshot() app.OperationsSnapshotI {
	*inst.views++
	return inst.OperationsHandlerI.Snapshot()
}

func TestSameComparesUncomparableValuesDeeply(t *testing.T) {
	assert.True(t, same([]int{1}, []int{1}))
	assert.False(t, same([]int{1}, []int{2}))
	assert.True(t, same("a", "a"))
	assert.False(t, same("a", 1))
	assert.True(t, same(nil, nil))
	assert.True(t, same(struct{ A any }{A: []int{1}}, struct{ A any }{A: []int{1}}))
}

func TestUndoRestoresOnlyWhatStillHoldsTheCommandsValue(t *testing.T) {
	set := editorSet()
	set.Restorable("text", func(e *editor, v any) bool {
		s, ok := v.(string)
		if ok {
			e.text = s
		}
		return ok
	})
	ed := &editor{text: "start"}
	h := &harness{t: t, ed: ed, eng: New(context.Background(), set.Catalog(), set.Bind(ed))}
	h.eng.SetAttached(true)
	h.frame(nil)
	_, rev := h.read()
	h.call("set_text", setTextArgs{Text: "agent"}, map[string]uint64{"text": rev})
	first := string(rune('a' + h.n))
	h.frame(nil)
	require.True(t, h.eng.Undo(first))
	h.frame(nil)
	assert.Equal(t, "start", ed.text)
	st, _ := h.eng.UndoStatus(first)
	assert.Equal(t, "undone", st)
	assert.False(t, h.eng.Undo(first), "an undo runs once")

	_, rev = h.read()
	h.call("set_text", setTextArgs{Text: "agent again"}, map[string]uint64{"text": rev})
	second := string(rune('a' + h.n))
	h.frame(nil)
	ed.text = "the person built on it" // the write-back moves the revision
	h.frame(nil)
	require.True(t, h.eng.Undo(second))
	h.frame(nil)
	assert.Equal(t, "the person built on it", ed.text, "later work is never overwritten")
	st, _ = h.eng.UndoStatus(second)
	assert.Contains(t, st, "moved since")
}

func TestUndoWithoutRestoreLeavesTheResource(t *testing.T) {
	h := newHarness(t)
	_, rev := h.read()
	h.call("set_text", setTextArgs{Text: "agent"}, map[string]uint64{"text": rev})
	id := string(rune('a' + h.n))
	h.frame(nil)
	require.True(t, h.eng.Undo(id))
	h.frame(nil)
	assert.Equal(t, "agent", h.ed.text)
	st, _ := h.eng.UndoStatus(id)
	assert.Contains(t, st, "cannot restore")
}

func TestQueryHonoursContextCancellation(t *testing.T) {
	set := editorSet()
	eng := New(context.Background(), set.Catalog(), set.Bind(&editor{text: "start"}))
	eng.queryWait = 5 * time.Second
	eng.BeginFrame()
	eng.ApplyQueued()
	eng.TakeSnapshot()
	eng.EndFrame()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan opwire.Outcome, 1)
	go func() { done <- eng.Submit(ctx, "get_text", opwire.CallRequest{CallId: "q-cancel"}) }()
	require.Eventually(t, eng.Busy, time.Second, time.Millisecond)
	cancel()
	select {
	case out := <-done:
		assert.Equal(t, opwire.PhaseRefused, out.Phase)
	case <-time.After(time.Second):
		t.Fatal("awaitView ignored context cancellation")
	}
	assert.False(t, eng.Busy())
}

func TestApplyQueuedDoesNotRaceWithCancel(t *testing.T) {
	h := newHarness(t)
	_, rev := h.read()
	out := h.call("set_text", setTextArgs{Text: "agent"}, map[string]uint64{"text": rev})
	require.Equal(t, opwire.PhaseAccepted, out.Phase)
	id := string(rune('a' + h.n))

	// Run ApplyQueued and Cancel concurrently under -race; either Cancel wins
	// before ApplyQueued picks it up, or ApplyQueued runs it and Cancel sees a non-cancelled phase.
	var cancelOut opwire.Outcome
	var found bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		cancelOut, found = h.eng.Cancel(id)
	}()
	h.frame(nil)
	<-done
	require.True(t, found)
	if cancelOut.Phase == opwire.PhaseCancelled {
		assert.Equal(t, "start", h.ed.text, "if Cancel withdrew the call, ApplyQueued must not have mutated state")
	} else {
		assert.Equal(t, "agent", h.ed.text, "if ApplyQueued won, state must be mutated")
	}
}
