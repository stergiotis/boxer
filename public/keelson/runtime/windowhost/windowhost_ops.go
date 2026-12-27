package windowhost

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/capture"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// The window host's side of the app operations contract (ADR-0269 §SD4):
// one opengine.Engine per window whose app serves a catalog, driven at fixed
// points of the window's frame, the subscription on the operation subjects,
// and what the dispatcher asks of the host directly — status, cancel, expiry,
// attachment and capture.

// opsRepaintIntervalSecs bounds how long a queued command waits for a frame
// while a task is attached or a command is queued (ADR-0269 §SD4).
const opsRepaintIntervalSecs = 0.1

// captureTimeout bounds how long a capture waits for the client.
const captureTimeout = 5 * time.Second

// startOps creates the window's engine after Mount, when the registered
// manifest keeps a catalog and the instance serves it. listener, when set,
// hears every change the engine logs.
func (w *window) startOps(logger zerolog.Logger, listener func(key uint64, e opengine.LogEntry), bracket OpsBracketFactory) {
	if w.opsTried {
		return
	}
	w.opsTried = true
	if w.manifest.Operations == nil {
		return
	}
	oa, ok := w.appInst.(app.OperationsAppI)
	if !ok {
		logger.Warn().Str("id", string(w.manifest.Id)).
			Msg("windowhost: the manifest declares operations but the instance does not implement app.OperationsAppI")
		return
	}
	h := oa.Operations()
	if h == nil {
		return
	}
	eng := opengine.New(app.ContextOf(w.mountCtx), w.manifest.Operations, h)
	key := uint64(w.key)
	eng.SetListener(func(e opengine.LogEntry) {
		w.noteCommand(e, time.Now())
		if listener != nil {
			listener(key, e)
		}
	})
	if bracket != nil {
		if b := bracket(w.manifest.Id, uint64(w.key)); b != nil {
			eng.SetApplyBracket(b)
		}
	}
	w.ops.Store(eng)
	w.frameCtx.SetOperationsGesture(eng.Gesture)
}

// beginOps runs the engine's command stage: after the previous frame's
// write-back, before the app's Frame.
func (w *window) beginOps() {
	if eng := w.ops.Load(); eng != nil {
		eng.BeginFrame()
		eng.ApplyQueued()
		eng.TakeSnapshot()
	}
}

// endOps attributes what the app's Frame changed.
func (w *window) endOps() {
	if eng := w.ops.Load(); eng != nil {
		eng.EndFrame()
	}
}

// openingFrames bounds how long a window that has not drawn its body asks
// for frames: a collapsed window never draws it.
const openingFrames = 5 * time.Second

// opsBusy reports whether any window wants frames soon: its engine does, or
// it is still opening and an agent's launch may be waiting on the frame that
// draws its body (ADR-0269 §SD3).
func opsBusy(windows []*window) (busy bool) {
	for _, w := range windows {
		if w.loaded.Load() == nil && time.Since(w.opened) < openingFrames {
			return true
		}
		if eng := w.ops.Load(); eng != nil && eng.Busy() {
			return true
		}
	}
	return
}

// engineOf returns the engine of the window keyed key whose app's subject
// alias is alias; alias "" matches any app.
func (inst *Inst) engineOf(alias string, key uint64) (eng *opengine.Engine, w *window) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, cand := range inst.windows {
		if uint64(cand.key) != key || cand.closeReq {
			continue
		}
		if alias != "" && cand.manifest.SubjectAlias() != alias {
			return
		}
		return cand.ops.Load(), cand
	}
	return
}

// OpsInstances lists the open windows for the dispatcher.
func (inst *Inst) OpsInstances() (out []opwire.InstanceInfo) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, w := range inst.windows {
		if w.closeReq {
			continue
		}
		eng := w.ops.Load()
		load, reason := w.loadState()
		out = append(out, opwire.InstanceInfo{
			App: w.manifest.Id, Alias: w.manifest.SubjectAlias(), Key: uint64(w.key),
			Title: w.manifest.WindowTitle(), Ops: eng != nil, Confined: eng != nil && eng.Confined(),
			Load: load, Reason: reason, Stalled: stalledOf(eng),
		})
	}
	return
}

// stalledOf is how long the window of eng has gone without a frame, once
// that holds up its calls.
func stalledOf(eng *opengine.Engine) (d time.Duration) {
	if eng != nil {
		d = eng.Stalled()
	}
	return
}

// AgentChromeI draws the host chrome of the app operations contract
// (ADR-0269 §SD5), on the render goroutine. The host owns these surfaces, so
// an app cannot draw over them and an agent cannot reach them.
type AgentChromeI interface {
	// WindowStatus is what the name of a window's Window menu adds while a
	// task works in the window, else empty; items is whether
	// RenderWindowItems draws anything.
	WindowStatus(key uint64) (status string, items bool)
	// RenderWindowItems draws the tasks' items at the end of a window's
	// Window menu.
	RenderWindowItems(key uint64, ids *c.WidgetIdStack)
	// RenderDialogs draws the host's dialogs at top level: approvals,
	// confirmations. modal is whether it drew a modal, which hides the
	// mark overlay this frame (ADR-0297 §SD8).
	RenderDialogs(ids *c.WidgetIdStack) (modal bool)
}

// SetAgentChrome installs the agent chrome; call it before the first Frame.
func (inst *Inst) SetAgentChrome(ch AgentChromeI) { inst.agentChrome = ch }

// CardsChromeI draws the cards of the person's queue at top level, non-modal
// and above every app window (ADR-0324), on the render goroutine. open is true
// when any host decision card is open this frame, which hides the mark overlay
// (ADR-0297 §SD8).
type CardsChromeI interface {
	RenderCards(ids *c.WidgetIdStack) (open bool)
}

// SetCardsChrome installs the queue's cards; call it before the first Frame.
func (inst *Inst) SetCardsChrome(ch CardsChromeI) { inst.cards = ch }

// OpsRenderGoroutine is the id of the goroutine that last ran Frame; zero
// before the first frame.
func (inst *Inst) OpsRenderGoroutine() (id uint64) { return inst.renderGoroutine.Load() }

// OpsStatus returns a call's outcome by call id.
func (inst *Inst) OpsStatus(key uint64, callId string) (out opwire.Outcome, ok bool) {
	if eng, _ := inst.engineOf("", key); eng != nil {
		out, ok = eng.Status(callId)
	}
	return
}

// OpsSubmit hands a call to a window's operations engine from off the
// render goroutine, as the operations service does for the dispatcher: the
// host's own callers — a followed link (ADR-0409) — reach a
// window this way, never over the operation subjects, which only the
// dispatcher publishes on. ok is false when the window has no engine: it is
// gone, not yet mounted, or serves no catalog. The caller mints a CallId
// unique within the host and reads the outcome with OpsStatus.
func (inst *Inst) OpsSubmit(ctx context.Context, key uint64, op string, req opwire.CallRequest) (out opwire.Outcome, ok bool) {
	eng, w := inst.engineOf("", key)
	if w == nil || eng == nil {
		return
	}
	return eng.Submit(ctx, op, req), true
}

// OpsCancel withdraws a queued command.
func (inst *Inst) OpsCancel(key uint64, callId string) (out opwire.Outcome, ok bool) {
	if eng, _ := inst.engineOf("", key); eng != nil {
		out, ok = eng.Cancel(callId)
	}
	return
}

// OpsExpire ends queued commands of a window; every one when ids is empty.
func (inst *Inst) OpsExpire(key uint64, ids []string, reason string) {
	if eng, _ := inst.engineOf("", key); eng != nil {
		eng.Expire(ids, reason)
	}
}

// OpsAttach counts a task attached to a window, or detached from it.
func (inst *Inst) OpsAttach(key uint64, attached bool) (ok bool) {
	eng, _ := inst.engineOf("", key)
	if eng == nil {
		return
	}
	eng.SetAttached(attached)
	ok = true
	return
}

// OpsRevisions returns a window's revisions as of its latest snapshot.
func (inst *Inst) OpsRevisions(key uint64) (revs map[string]uint64, ok bool) {
	eng, _ := inst.engineOf("", key)
	if eng == nil {
		return
	}
	revs, _ = eng.SnapshotRevisions()
	ok = true
	return
}

// OpsUndo asks for a command of a window to be undone at its next command
// stage.
func (inst *Inst) OpsUndo(key uint64, callId string) (ok bool) {
	if eng, _ := inst.engineOf("", key); eng != nil {
		ok = eng.Undo(callId)
	}
	return
}

// OpsUndoStatus reports how an undo ended; empty while none ran.
func (inst *Inst) OpsUndoStatus(key uint64, callId string) (status string, ok bool) {
	if eng, _ := inst.engineOf("", key); eng != nil {
		status, ok = eng.UndoStatus(callId)
	}
	return
}

// SetOpsListener installs a function that hears every change any window's
// engine logs, on the render goroutine; it must not block. Set it before
// the first Frame.
func (inst *Inst) SetOpsListener(fn func(key uint64, e opengine.LogEntry)) { inst.opsListener = fn }

// OpsBracketFactory gives a window's engine its apply bracket (ADR-0343
// §SD5) when the engine is created, from the window's app and key; nil
// leaves the engine without one.
type OpsBracketFactory func(appId app.AppIdT, key uint64) opengine.ApplyBracketI

// SetOpsBracket installs the factory every window's engine is given its
// bracket from. Set it before the first Frame.
func (inst *Inst) SetOpsBracket(fn OpsBracketFactory) { inst.opsBracket = fn }

// OpsLogSince returns a window's log entries after seq, and the latest seq.
func (inst *Inst) OpsLogSince(key uint64, seq uint64) (entries []opengine.LogEntry, latest uint64, ok bool) {
	eng, _ := inst.engineOf("", key)
	if eng == nil {
		return
	}
	entries, latest, ok = eng.LogSince(seq), eng.LogSeq(), true
	return
}

// OpsOpen opens a window for a task's launch (ADR-0269 §SD3), with an
// optional launch config (ADR-0135).
func (inst *Inst) OpsOpen(appId app.AppIdT, kind string, cfg []byte) (key uint64, err error) {
	k, err := inst.openBy(Opener{By: factsstore.OpenerAgent}, appId, kind, cfg)
	key = uint64(k)
	return
}

// OpsLog returns a window's command log.
func (inst *Inst) OpsLog(key uint64) (entries []opengine.LogEntry, ok bool) {
	eng, _ := inst.engineOf("", key)
	if eng == nil {
		return
	}
	entries, ok = eng.Log(), true
	return
}

// --- capture -------------------------------------------------------------

// A capture job: one replay of granted windows for the capture service
// (ADR-0281). Nothing of it reaches a file here; the service seals what it
// hands out.
type captureJob struct {
	id        string
	requested time.Time
	status    opwire.CaptureStatus
	pixel     *pixelJob
	// result is a completed render.
	result capture.SourceResult
	// stage marks a stage (windowhost_stage.go), whose pictures are held
	// here only until the capture service takes them.
	stage bool
}

type captures struct {
	mu   sync.Mutex
	jobs map[string]*captureJob
	// pixelQueue are captures waiting their turn; pixelActive is the one in
	// flight, one at a time.
	pixelQueue    []*captureJob
	pixelActive   *captureJob
	nextRequestId uint64
}

// SourceStatus reports a render to the capture service.
func (inst *Inst) SourceStatus(job string) (r capture.SourceResult, ok bool) {
	inst.caps.mu.Lock()
	defer inst.caps.mu.Unlock()
	j, ok := inst.caps.jobs[job]
	if !ok {
		return
	}
	if j.status.Phase == opwire.PhaseRunning && time.Since(j.requested) > 4*captureTimeout {
		j.status = opwire.CaptureStatus{Phase: opwire.PhaseFailed, Reason: "the capture did not complete in time"}
	}
	if j.status.Phase == opwire.PhaseCompleted {
		r = j.result
	} else {
		r = capture.SourceResult{Phase: j.status.Phase, Reason: j.status.Reason}
	}
	if j.status.Phase != opwire.PhaseRunning {
		// The capture service settles the job once SourceStatus reports a
		// non-running phase and never polls it again.
		delete(inst.caps.jobs, job)
	}
	return
}

// --- the operation subjects ------------------------------------------------

// OpsService answers the operation subjects app.{alias}.{instance}.op.{name}
// for every window of the host. It accepts a call only from the dispatcher's
// identity (ADR-0269 §SD3).
type OpsService struct {
	host      *Inst
	busClient *inprocbus.Client
	unsub     func()
	log       zerolog.Logger
	closeOnce sync.Once
}

// OpsServiceCaps is what the window host's operation service holds.
func OpsServiceCaps() (caps []app.SubjectFilter) {
	caps = []app.SubjectFilter{
		{Pattern: opwire.Pattern, Direction: app.CapDirectionSub, Reason: "windowhost: serve operation calls"},
		{Pattern: inprocbus.InboxPrefix + ">", Direction: app.CapDirectionPub, Reason: "windowhost: reply to inboxes"},
	}
	return
}

// NewOpsService subscribes the window host on the operation subjects. The
// caller MUST invoke Close.
func NewOpsService(bus *inprocbus.Inst, host *Inst, log zerolog.Logger) (s *OpsService, err error) {
	if bus == nil || host == nil {
		err = eh.Errorf("windowhost: ops service needs a bus and a host")
		return
	}
	s = &OpsService{host: host, log: log.With().Str("app", string(opwire.HostOpsAppId)).Logger()}
	s.busClient = bus.NewClient(opwire.HostOpsAppId, OpsServiceCaps())
	s.unsub, err = s.busClient.Subscribe(opwire.Pattern, s.handle)
	if err != nil {
		_ = s.busClient.Close()
		err = eh.Errorf("windowhost: ops subscribe: %w", err)
		return nil, err
	}
	return
}

// Close unsubscribes.
func (inst *OpsService) Close() {
	inst.closeOnce.Do(func() {
		if inst.unsub != nil {
			inst.unsub()
		}
		_ = inst.busClient.Close()
	})
}

func (inst *OpsService) handle(msg *app.Msg) {
	if msg.Sender != opwire.DispatcherAppId {
		inst.log.Warn().Str("sender", string(msg.Sender)).Str("subject", msg.Subject).
			Msg("windowhost: an operation call from someone other than the dispatcher; dropped")
		return
	}
	if msg.Reply == "" {
		return
	}
	rep := opwire.CallReply{V: opwire.WireVersion}
	alias, key, op, ok := opwire.ParseSubject(msg.Subject)
	if !ok {
		rep.Outcome = opwire.Outcome{Phase: opwire.PhaseRefused, Reason: "not an operation subject"}
		inst.reply(msg.Reply, rep)
		return
	}
	eng, w := inst.host.engineOf(alias, key)
	switch {
	case w == nil:
		rep.Outcome = opwire.Outcome{Phase: opwire.PhaseRefused, Reason: "no open window of that app by that key"}
	case eng == nil:
		rep.Outcome = opwire.Outcome{Phase: opwire.PhaseRefused, Reason: "the window serves no catalog"}
	default:
		req, err := buscodec.Decode[opwire.CallRequest](msg.Payload)
		if err != nil {
			rep.Outcome = opwire.Outcome{Phase: opwire.PhaseFailed, Reason: "undecodable call"}
			break
		}
		rep.Outcome = eng.Submit(msg.Context(), op, req)
	}
	inst.reply(msg.Reply, rep)
}

func (inst *OpsService) reply(subject string, v opwire.CallReply) {
	if err := buscodec.Reply(inst.busClient.Publish, subject, v); err != nil {
		inst.log.Warn().Err(err).Msg("windowhost: ops reply failed")
	}
}

// OpsArrange is ArrangeWindows for the agent service, the command named by
// its Ident (ADR-0276 §SD3).
func (inst *Inst) OpsArrange(command string, keys []uint64) (err error) {
	cmd := ParseArrange(command)
	if cmd == ArrangeNone {
		err = eb.Build().Str("command", command).Errorf("windowhost: unknown arrangement")
		return
	}
	ks := make([]WindowKeyT, 0, len(keys))
	for _, k := range keys {
		ks = append(ks, WindowKeyT(k))
	}
	err = inst.ArrangeWindows(cmd, ks)
	return
}

// OpsRaise is Raise for the agent service.
func (inst *Inst) OpsRaise(key uint64) (err error) {
	return inst.Raise(WindowKeyT(key))
}

// OpsLayout is SetLayout and SetLayoutParams for the agent service
// (ADR-0346 §SD6): the layout by its ident, the ratio and the count, each
// unchanged when empty or zero.
func (inst *Inst) OpsLayout(layout string, ratio float32, count int) (err error) {
	if layout != "" {
		l, ok := ParseLayout(layout)
		if !ok {
			err = eb.Build().Str("layout", layout).Errorf("windowhost: unknown layout; one of %v", LayoutIdents()) //boxer:lint disable=CS013 reason="the agent service replies with err.Error() as text; the layout idents are what the caller picks from"
			return
		}
		if err = inst.SetLayout(l); err != nil {
			return
		}
	}
	if ratio != 0 || count != 0 {
		p := inst.LayoutParams()
		if ratio != 0 {
			p.MainRatio = ratio
		}
		if count != 0 {
			p.MainCount = count
		}
		inst.SetLayoutParams(p)
	}
	return
}

// OpsFloat is FloatWindow for the agent service.
func (inst *Inst) OpsFloat(key uint64, floating bool) (err error) {
	return inst.FloatWindow(WindowKeyT(key), floating)
}

// OpsPinTiled holds a coordinator's window in view under a tiled layout
// while its task runs.
func (inst *Inst) OpsPinTiled(key uint64, pinned bool) { inst.PinTiled(WindowKeyT(key), pinned) }

// OpsClose asks a window to close, as its title bar's button does.
func (inst *Inst) OpsClose(key uint64) (err error) {
	inst.mu.Lock()
	open := inst.openWindowLocked(WindowKeyT(key)) != nil
	inst.mu.Unlock()
	if !open {
		return eb.Build().Uint64("window", key).Errorf("no such window")
	}
	inst.Close(WindowKeyT(key), "closed by the task that opened it")
	return
}

// OpsPlace is Place for the agent service: an outer rect by its top-left
// corner and size, in logical points.
func (inst *Inst) OpsPlace(key uint64, x, y, w, h float32) (err error) {
	return inst.Place(WindowKeyT(key), rectAt(x, y, w, h))
}
