package agent

import (
	"bytes"
	"context"
	"errors"
	"github.com/stergiotis/boxer/public/keelson/runtime/capture"
	"image/png"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

func TestConfinedContentStaysAHandleForARemoteModel(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	r.host.person(7, func(d *doc) { d.confined = true })
	r.host.frame(7)
	g := r.grant(ModeAct)
	q := r.call(g, "q", "get_text", "{}")
	require.Equal(t, "completed", q.Phase)
	assert.True(t, q.Confined)
	res, err := r.cli.Read(ctx, g.Handle, q.ResultRef)
	require.NoError(t, err)
	assert.Empty(t, res.Text, "no text of a confined result for a remote model")
	assert.Equal(t, q.ResultRef, res.DataHandle)
	assert.True(t, res.Confined)

	insts, err := r.cli.List(ctx, g.Handle)
	require.NoError(t, err)
	require.Len(t, insts, 1)
	assert.Empty(t, insts[0].Title, "a confined window's title is withheld")
}

func TestConfinedContentReachesALocalModel(t *testing.T) {
	r := newRigWith(t, func(cfg *Config) {
		cfg.TestGrants = true
		cfg.ModelLocal = func() bool { return true }
	})
	r.host.person(7, func(d *doc) { d.confined = true })
	r.host.frame(7)
	g := r.grant(ModeAct)
	q := r.call(g, "q", "get_text", "{}")
	res, err := r.cli.Read(context.Background(), g.Handle, q.ResultRef)
	require.NoError(t, err)
	assert.Equal(t, `{"text":"start"}`, res.Text)
}

func TestUntrustedContentIsAttributedAndTaints(t *testing.T) {
	r := newRig(t, true)
	g := r.grant(ModeAct)
	q := r.call(g, "q", "get_text", "{}")
	res, err := r.cli.Read(context.Background(), g.Handle, q.ResultRef)
	require.NoError(t, err)
	assert.True(t, res.Untrusted)
	assert.Contains(t, res.Source, "window 7")
	assert.Contains(t, res.Source, "get_text")

	r.call(g, "q2", "get_text", "{}")
	var tainted bool
	for _, a := range r.svc.Actions() {
		if a.Key == "q2" {
			tainted = tainted || a.Tainted
		}
	}
	assert.True(t, tainted, "every action after the read records the taint")
}

// A capture taints the conversation when it is read, as any untrusted result
// does: it shows whatever the window holds (ADR-0269 §SD7). Taking it reads
// nothing.
func TestReadingACaptureTaints(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	g := r.grant(ModeObserve)
	out, err := r.cli.Capture(ctx, g.Handle, 7, Asked{Key: "cap"})
	require.NoError(t, err)
	require.Equal(t, "completed", out.Phase, out.Reason)
	r.call(g, "before", "get_text", "{}")
	res, err := r.cli.Read(ctx, g.Handle, out.Job)
	require.NoError(t, err)
	assert.True(t, res.Untrusted)
	r.call(g, "after", "get_text", "{}")

	tainted := map[string]bool{}
	for _, a := range r.svc.Actions() {
		tainted[a.Key] = tainted[a.Key] || a.Tainted
	}
	assert.False(t, tainted["before"], "a capture nobody read taints nothing")
	assert.True(t, tainted["after"], "every action after the read records the taint")
}

func TestAReferenceArgumentIsResolvedForTheApp(t *testing.T) {
	r := newRig(t, true)
	g := r.grant(ModeAct)
	q := r.call(g, "q", "get_text", "{}")
	out := r.call(g, "u", "use_ref", `{"source":"`+q.ResultRef+`"}`)
	require.Equal(t, "accepted", out.Phase, out.Reason)
	r.host.frame(7)
	got, err := buscodec.Decode[textResult](r.host.docs[7].gotRef)
	require.NoError(t, err)
	assert.Equal(t, "start", got.Text, "the app reads what the reference names")

	out = r.call(g, "u2", "use_ref", `{"source":"ref-nothing"}`)
	assert.Equal(t, "refused", out.Phase)
	assert.Contains(t, out.Reason, "names no result")
}

func TestTheCallCarriesTheOnBehalfOfContext(t *testing.T) {
	r := newRig(t, true)
	g, err := r.cli.Request(context.Background(), GrantRequest{Destinations: []string{"http:tiles"},
		Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}}})
	require.NoError(t, err)
	ok, why := r.svc.AllowDestination(g.Task, 1, "http:tiles")
	assert.True(t, ok, why)
	ok, why = r.svc.AllowDestination(g.Task, 1, "llm")
	assert.False(t, ok)
	assert.Contains(t, why, "does not list")
	ok, _ = r.svc.AllowDestination(g.Task, 2, "http:tiles")
	assert.False(t, ok, "a moved epoch refuses")
	assert.True(t, r.svc.TaskLive(g.Task))
	assert.False(t, r.svc.TaskLive("no-such-task"))
	require.NoError(t, r.cli.Stop(context.Background(), g.Handle))
	assert.False(t, r.svc.TaskLive(g.Task), "an ended task is not live at any epoch")
	ok, why = r.svc.AllowDestination(g.Task, 2, "http:tiles")
	assert.False(t, ok)
	assert.Contains(t, why, "ended")
}

// Launch says how far the window had loaded rather than reporting it
// opened: a Mount that failed, or one that had not returned within the
// bound, reaches the caller and the window list (ADR-0269 §SD3).
func TestLaunchReportsAWindowThatFailedOrIsStillOpening(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{Launches: []GrantLaunch{{App: "doc", Mode: ModeAct, Count: 2}}})
	require.NoError(t, err)

	r.host.mu.Lock()
	r.host.openAs, r.host.openReason = opwire.LoadFailed, "no database"
	r.host.mu.Unlock()
	got, err := r.cli.Launch(ctx, g.Handle, "l1", "doc", "", nil)
	require.NoError(t, err, "the window exists: it shows the person the failure")
	assert.Equal(t, "failed", got.Load)
	assert.Equal(t, "no database", got.LoadReason)

	r.host.mu.Lock()
	r.host.openAs, r.host.openReason = opwire.LoadOpening, ""
	r.host.mu.Unlock()
	start := time.Now()
	got2, err := r.cli.Launch(ctx, g.Handle, "l2", "doc", "", nil)
	require.NoError(t, err)
	assert.Equal(t, "opening", got2.Load)
	assert.GreaterOrEqual(t, time.Since(start), launchSettle, "launch waited its bound")

	insts, err := r.cli.List(ctx, g.Handle)
	require.NoError(t, err)
	loads := map[uint64]string{}
	for _, i := range insts {
		loads[i.Instance] = i.Load
	}
	assert.Equal(t, "failed", loads[got.Instance])
	assert.Equal(t, "opening", loads[got2.Instance])
}

func TestATaskOpensTheWindowsItsGrantAllows(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{Launches: []GrantLaunch{{App: "doc", Mode: ModeAct, Count: 1}}})
	require.NoError(t, err)
	got, err := r.cli.Launch(ctx, g.Handle, "l3", "doc", "", nil)
	require.NoError(t, err)
	key := got.Instance
	assert.Equal(t, "ready", got.Load, "a host that does not track loading reports its windows ready")
	r.host.frame(key)
	out, err := r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: key, Operation: "get_text", Args: "{}", Key: "q"})
	require.NoError(t, err)
	assert.Equal(t, "completed", out.Phase, "the opened window joins the task")

	again, err := r.cli.Launch(ctx, g.Handle, "l3", "doc", "", nil)
	require.NoError(t, err, "a repeated key answers with the first launch")
	assert.Equal(t, key, again.Instance, "and opens nothing")

	_, err = r.cli.Launch(ctx, g.Handle, "l4", "doc", "", nil)
	var refused *RefusedError
	require.True(t, errors.As(err, &refused), "one window was allowed")

	_, err = r.cli.Launch(ctx, g.Handle, "", "doc", "", nil)
	require.True(t, errors.As(err, &refused))
	assert.Contains(t, refused.Reason, "key")

	require.NoError(t, r.cli.Stop(ctx, g.Handle))
	assert.Equal(t, g.Task, r.svc.leftByTask(key), "the window passes to the person")
}

// A capture of several windows names each one the grant lacks; a crop
// reaches the capture service; and a capture is labelled by the most
// sensitive window it draws, so a confined one stays a handle for a remote
// model (ADR-0281 §SD6).
func TestACaptureIsScopedAndLabelledByItsWindows(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	g := r.grant(ModeObserve)
	out, err := r.cli.CaptureWith(ctx, CaptureRequest{Handle: g.Handle, Instances: []uint64{7, 99}, Format: CaptureFormatPng, Key: "two"})
	require.NoError(t, err)
	assert.Equal(t, "input_required", out.Phase)
	assert.Contains(t, out.Reason, "window 99")

	crop := [4]float32{0, 0, 1, 1}
	out, err = r.cli.CaptureWith(ctx, CaptureRequest{Handle: g.Handle, Instances: []uint64{7}, Format: CaptureFormatPng, Crop: &crop, Key: "crop"})
	require.NoError(t, err)
	require.Equal(t, "completed", out.Phase, out.Reason)
	res, err := r.cli.Read(ctx, g.Handle, out.Job)
	require.NoError(t, err)
	b := res.Data
	img, err := png.Decode(bytes.NewReader(b))
	require.NoError(t, err)
	assert.Equal(t, 1, img.Bounds().Dx(), "the crop, one point at one pixel per point")

	r.host.person(7, func(d *doc) { d.confined = true })
	r.host.frame(7)
	out, err = r.cli.CaptureWith(ctx, CaptureRequest{Handle: g.Handle, Instances: []uint64{7}, Format: CaptureFormatPng, Key: "confined"})
	require.NoError(t, err)
	require.Equal(t, "completed", out.Phase, out.Reason)
	assert.True(t, out.Confined)
	_, err = r.cli.Read(ctx, g.Handle, out.Job)
	var refused *RefusedError
	require.True(t, errors.As(err, &refused))
	assert.Contains(t, refused.Reason, "confined capture")
}

// A window tree goes through the same capture path as pixels: observe
// suffices, and what the model reads is untrusted, under the tree's media
// type (ADR-0301).
func TestATreeCaptureIsReadAsAnUntrustedWindowTree(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	g := r.grant(ModeObserve)
	out, err := r.cli.CaptureWith(ctx, CaptureRequest{Handle: g.Handle, Instances: []uint64{7}, Format: CaptureFormatTree, Key: "tree"})
	require.NoError(t, err)
	require.Equal(t, "completed", out.Phase, out.Reason)
	res, err := r.cli.Read(ctx, g.Handle, out.Job)
	require.NoError(t, err)
	assert.True(t, res.Untrusted)
	assert.Equal(t, capture.MediaTypeTree, res.MediaType)
	tr, err := capture.ParseTree(res.Data)
	require.NoError(t, err)
	require.Len(t, tr.Ops, 1)
	assert.Equal(t, "Save", tr.Ops[0].Widgets[0].Name)
}

// A host service asking about a call gets the dispatcher's record of it —
// conversation, turn and cause as the coordinator stated them — and only
// for the window the call was sent to, in a live task (ADR-0288
// §SD5).
func TestCallContextIsTheDispatchersRecord(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{Conversation: "conv-1", Entries: []GrantEntry{{Instance: r.docKey, Mode: ModeAct}}})
	require.NoError(t, err)
	out, err := r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: r.docKey, Operation: "get_text", Args: "{}", Key: "k1",
		Turn: "turn-3", ModelCall: "llm-5", ToolCall: "call_x", ToolIndex: 2, Tier: 3, Run: 317811000007})
	require.NoError(t, err)
	require.Equal(t, "completed", out.Phase, out.Reason)
	var callId string
	for _, a := range r.svc.Actions() {
		if a.Key == "k1" && a.CallId != "" {
			callId = a.CallId
		}
	}
	require.NotEmpty(t, callId)

	cc, ok, why := r.svc.CallContext(g.Task, 1, callId, docAppId, r.docKey)
	require.True(t, ok, why)
	assert.Equal(t, "conv-1", cc.Conversation)
	assert.Equal(t, "turn-3", cc.Turn)
	assert.Equal(t, "llm-5", cc.ModelCall)
	assert.Equal(t, "call_x", cc.ToolCall)
	assert.Equal(t, uint32(2), cc.ToolIndex)
	assert.Equal(t, "get_text", cc.Operation)
	assert.Equal(t, uint8(3), cc.Tier, "the tier the coordinator declared, attested")
	assert.Equal(t, uint64(317811000007), cc.Run, "the run journal the coordinator declared, attested")
	assert.False(t, cc.InFlight, "the call was answered before the service asked")

	_, ok, why = r.svc.CallContext(g.Task, 1, callId, docAppId, r.docKey+1)
	assert.False(t, ok, "another window cannot claim the call")
	assert.Contains(t, why, "another window")
	_, ok, _ = r.svc.CallContext(g.Task, 1, callId, "github.com/x/apps/other", r.docKey)
	assert.False(t, ok, "nor another app")
	_, ok, why = r.svc.CallContext(g.Task, 1, g.Task+"-999", docAppId, r.docKey)
	assert.False(t, ok, "a call the dispatcher never sent")
	assert.Contains(t, why, "no call")
	_, ok, _ = r.svc.CallContext(g.Task, 2, callId, docAppId, r.docKey)
	assert.False(t, ok, "a moved epoch refuses")
	require.NoError(t, r.cli.Stop(ctx, g.Handle))
	_, ok, why = r.svc.CallContext(g.Task, 1, callId, docAppId, r.docKey)
	assert.False(t, ok)
	assert.Contains(t, why, "ended")
}
