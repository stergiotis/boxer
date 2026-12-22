// Package opengine is one instance's side of the app operations contract
// (ADR-0269 §SD4): the queue a command waits in, the per-resource revisions,
// the snapshot queries read, and the command log. It makes no imzero2 call;
// the window host drives it at fixed points of each frame:
//
//	frame N+1, on the render goroutine
//	BeginFrame     the write-back of frame N has landed: changed resources
//	               are bumped with the person as writer; commands applied
//	               in frame N are now rendered
//	ApplyQueued    queued commands, in order, each re-checked: expected
//	               revisions, the person editing, availability
//	TakeSnapshot   what queries read until the next frame (as_of N+1);
//	               the app's view is built only while a task is attached
//	               or a query waits for one
//	  … the app's Frame runs; gestures it routes through its catalog are
//	    applied with the person as writer …
//	EndFrame       changes the app's own frame logic made are bumped with
//	               the app as writer; then each running asynchronous
//	               command is asked whether it settled, and what its
//	               handler changed of the command's writes is bumped
//	               with the command's writer
//
// Submit, Status, Cancel, SinceDrawn and Stalled are safe from any
// goroutine; everything else runs on the render goroutine.
package opengine

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/entrypoint"
	"github.com/stergiotis/boxer/public/thestack/imzero2/hostwake"
)

// DefaultKeepCalls bounds how many finished calls the engine remembers for
// Status.
const DefaultKeepCalls = 4096

// DefaultKeepLog bounds the command log.
const DefaultKeepLog = 1024

// QueryWait bounds how long a query waits for a frame to build the view it
// reads; above the host's one-second idle heartbeat.
const QueryWait = 2 * time.Second

// StallAfter is how long a window may go without a frame before what the
// engine answers about it says so.
const StallAfter = 5 * time.Second

// LogEntry is one change in the command log: a command, a gesture, or a
// change the engine observed (a write-back, the app's frame logic).
type LogEntry struct {
	// Seq numbers the instance's entries from 1, without gaps.
	Seq    uint64
	Frame  uint64
	Writer string
	// Op is the operation, empty for an observed change.
	Op        string
	CallId    string
	Phase     opwire.PhaseE
	Reason    string
	Resources []string
	Revisions map[string]uint64
}

type call struct {
	id      string
	spec    app.OperationSpec
	args    []byte
	expects map[string]uint64
	call    app.OperationCall
	outcome opwire.Outcome
	// before holds the written resources' values before the command, and
	// after their revisions after it: what undo checks and puts back.
	before map[string]any
	after  map[string]uint64
	// applying is set as ApplyQueued starts the call, so a concurrent
	// withdraw cannot cancel a command that is already running.
	applying bool
	// undoQueued prevents duplicate Undo() calls before the next frame.
	undoQueued bool
	// undone says how an undo of the call ended; empty until one ran.
	undone string
}

type snapshot struct {
	asOf uint64
	at   time.Time
	// view is nil when no one could read it as the frame began.
	view   app.OperationsSnapshotI
	revs   map[string]uint64
	logSeq uint64
	label  windowLabel
}

// windowLabel is a window's label as its handler reports it: confined for
// every reader, except the task clearFor names when it is set.
type windowLabel struct {
	confined bool
	clearFor string
}

// labelOf asks h for its window's label. A handler that does not say for
// whom its label does not apply has one label for every reader.
func labelOf(h app.OperationsHandlerI) (l windowLabel) {
	if lf, ok := h.(app.OperationsLabelForI); ok {
		l.confined, l.clearFor = lf.LabelFor()
	} else {
		l.confined = h.Confined()
	}
	if !l.confined {
		l.clearFor = ""
	}
	return
}

// forCall is the label an outcome of call carries. The task the window is
// clear for is answered unlabelled, and so is the person at the window,
// whose gestures were answered with the window's label for that task
// before the label had a reader in it; a call of any other task is
// answered confined.
func (inst windowLabel) forCall(call app.OperationCall) (confined bool) {
	switch {
	case !inst.confined:
		return false
	case inst.clearFor == "":
		return true
	case agentCaused(call):
		return taskOf(call) != inst.clearFor
	}
	return call.Writer != opwire.WriterPerson
}

// taskOf is the task a call is work of: the one the dispatcher stamped on
// it, or the one its writer names; empty for a call that is no task's.
func taskOf(call app.OperationCall) (task string) {
	if call.OnBehalfOf != nil && call.OnBehalfOf.Task != "" {
		return call.OnBehalfOf.Task
	}
	task, _ = strings.CutPrefix(call.Writer, opwire.WriterTask(""))
	if task == call.Writer {
		task = ""
	}
	return
}

// Engine serves one instance's catalog.
type Engine struct {
	catalog *app.OperationsCatalog
	h       app.OperationsHandlerI
	// life is the window's lifetime: what bounds a queued command, whose
	// request was answered before it ran.
	life context.Context
	// gestureCall is the call a gesture hands its handler: the person, under
	// the window's lifetime.
	gestureCall app.OperationCall

	mu       sync.Mutex
	queue    []*call
	undos    []string
	calls    map[string]*call
	order    []string
	attached int
	// paused, when set, is why every command is refused: the person paused
	// the window (ADR-0354 §SD3).
	paused   string
	log      []LogEntry
	logHead  int
	logSeq   uint64
	listener func(e LogEntry)
	// bracket, when set, surrounds each queued command's handler call
	// (ADR-0343 §SD5). Render goroutine only.
	bracket ApplyBracketI
	// waiting counts queries waiting for a view; viewed is closed, and
	// replaced, when a snapshot with one is taken.
	waiting      int
	runningCount int
	viewed       chan struct{}
	queryWait    time.Duration

	snap atomic.Pointer[snapshot]
	// drawnAt is when the last frame began, in Unix nanoseconds; zero
	// before the first.
	drawnAt atomic.Int64
	clock   func() time.Time

	// running are the Async commands applied and not settled (ADR-0358
	// §SD1). Render goroutine only.
	running []*call

	// Render goroutine only.
	frame       uint64
	started     bool
	values      map[string]any
	revs        map[string]uint64
	writers     map[string]string
	toBeDrawn   []*call
	resourceSet []string
}

// New serves catalog through h for a window whose lifetime is life — the
// instance's app.ContextOf.
func New(life context.Context, catalog *app.OperationsCatalog, h app.OperationsHandlerI) (inst *Engine) {
	inst = &Engine{
		catalog: catalog, h: h, life: life,
		gestureCall: app.OperationCall{Writer: opwire.WriterPerson}.WithContext(life),
		calls:       make(map[string]*call),
		values:      make(map[string]any),
		revs:        make(map[string]uint64),
		writers:     make(map[string]string),
		viewed:      make(chan struct{}), queryWait: QueryWait, clock: time.Now,
	}
	for _, r := range catalog.Resources {
		inst.resourceSet = append(inst.resourceSet, r.Name)
	}
	return
}

// Catalog is the catalog the engine serves.
func (inst *Engine) Catalog() (c *app.OperationsCatalog) { return inst.catalog }

// ApplyBracketI surrounds one queued command's handler call on the render
// goroutine (ADR-0343 §SD5): Begin runs just before the app's handler,
// End just after it returns, with what the command was. Nothing is called
// for a command whose apply ended before the handler ran — a conflict, an
// unavailable operation — nor for the person's gestures and undos.
type ApplyBracketI interface {
	Begin(frame uint64)
	End(a Applied)
}

// Applied is what ApplyBracketI.End learns about the command whose handler
// just ran.
type Applied struct {
	Frame     uint64
	CallId    string
	Writer    string
	Operation string
	// Phase is the handler's outcome: applied, or the failure it returned.
	Phase opwire.PhaseE
	// OnBehalfOf is the task the dispatcher stamped on the command; nil when
	// the command carried none.
	OnBehalfOf *app.OnBehalfOf
}

// SetApplyBracket installs the bracket; set it before the first Frame.
func (inst *Engine) SetApplyBracket(b ApplyBracketI) { inst.bracket = b }

// Submit takes a call off the render goroutine, under ctx — the request's
// (app.Msg.Context). A command is queued and answers accepted; its handler
// later sees the request's values (the call identity) under the window's
// lifetime, since the request has ended by then. A query or an external
// read is answered from the latest snapshot within the request, under ctx
// itself (ADR-0396 §4).
func (inst *Engine) Submit(ctx context.Context, op string, req opwire.CallRequest) (out opwire.Outcome) {
	spec, ok := inst.catalog.Lookup(op)
	if !ok {
		out = opwire.Outcome{Phase: opwire.PhaseRefused, Reason: "no such operation"}
		return
	}
	if spec.Class != app.OperationClassCommand {
		out = inst.query(ctx, spec, req)
		return
	}
	c := &call{id: req.CallId, spec: spec, args: req.Args, expects: req.Expects,
		call:    callOf(commandContext{Context: inst.life, values: ctx}, req),
		outcome: opwire.Outcome{Phase: opwire.PhaseAccepted}}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.paused != "" {
		out = opwire.Outcome{Phase: opwire.PhaseRefused, Reason: inst.paused}
		return
	}
	if _, dup := inst.calls[c.id]; dup {
		out = opwire.Outcome{Phase: opwire.PhaseRefused, Reason: "call id reused"}
		return
	}
	inst.queue = append(inst.queue, c)
	inst.remember(c)
	out = c.outcome
	// The queue is applied in a frame, and under the reactive cadence the
	// next frame may be a heartbeat away (ADR-0363 §M4, proposed).
	hostwake.Wake()
	return
}

// agentCaused says whether a call is an agent's: the dispatcher stamped an
// on-behalf-of context on it, or its writer is a task (ADR-0344 §SD1).
func agentCaused(call app.OperationCall) (yes bool) {
	return call.OnBehalfOf != nil || strings.HasPrefix(call.Writer, opwire.WriterTask(""))
}

// callOf is the call context req carries to a command or an external read,
// run under ctx.
func callOf(ctx context.Context, req opwire.CallRequest) (oc app.OperationCall) {
	oc = app.OperationCall{Writer: req.Writer, Key: req.Key, Reason: req.Reason, RefData: req.RefData,
		OnBehalfOf: req.OnBehalfOf, Link: req.Link}.WithContext(ctx)
	return
}

// commandContext is a queued command's context: the window's lifetime for
// its deadline and cancellation, the request's values — the call identity —
// first for its values. The request was answered "accepted" before the
// command ran, so its own cancellation has fired by then.
type commandContext struct {
	context.Context
	values context.Context
}

func (inst commandContext) Value(key any) (v any) {
	if v = inst.values.Value(key); v != nil {
		return
	}
	return inst.Context.Value(key)
}

func (inst *Engine) query(ctx context.Context, spec app.OperationSpec, req opwire.CallRequest) (out opwire.Outcome) {
	s := inst.snap.Load()
	if s == nil || s.view == nil {
		s = inst.awaitView(ctx, inst.queryWait)
	}
	if s == nil || s.view == nil {
		out = opwire.Outcome{Phase: opwire.PhaseRefused, Reason: inst.notDrawn()}
		return
	}
	var result []byte
	var confined bool
	var err error
	call := callOf(ctx, req)
	if spec.Class == app.OperationClassExternalRead {
		result, confined, err = s.view.ExternalRead(call, spec.Name, req.Args)
	} else {
		result, err = s.view.Query(spec.Name, req.Args)
	}
	out = outcomeOfError(err)
	if out.Phase == opwire.PhaseUnspecified {
		out = opwire.Outcome{Phase: opwire.PhaseCompleted, Result: result}
	}
	out.AsOf, out.Seq, out.Confined = s.asOf, s.logSeq, s.label.forCall(call) || confined
	out.Revisions = pick(s.revs, spec.Reads)
	if age := inst.clock().Sub(s.at); out.Phase == opwire.PhaseCompleted && age >= StallAfter {
		out.Reason = "read as of the window's last frame; " + stallNote(age)
	}
	return
}

// SinceDrawn is how long ago the window's last frame began; drawn is false
// before its first.
func (inst *Engine) SinceDrawn() (d time.Duration, drawn bool) {
	at := inst.drawnAt.Load()
	if at == 0 {
		return
	}
	d, drawn = inst.clock().Sub(time.Unix(0, at)), true
	return
}

// Stalled is how long the window has gone without a frame, once that is
// StallAfter or longer; zero otherwise.
func (inst *Engine) Stalled() (d time.Duration) {
	if since, drawn := inst.SinceDrawn(); drawn && since >= StallAfter {
		d = since
	}
	return
}

// notDrawn is why no frame answered a query.
func (inst *Engine) notDrawn() (reason string) {
	d, drawn := inst.SinceDrawn()
	if !drawn {
		return "the window has not drawn yet"
	}
	return stallNote(d)
}

// stallNote says that the window has drawn no frame for d, and what that
// means for a call.
func stallNote(d time.Duration) (note string) {
	return "the window has drawn no frame for " + d.Round(time.Second).String() +
		"; the desktop may have stopped drawing the host. A queued call applies on its next frame, and is lost if the window is closed before"
}

// awaitView waits up to wait (or until ctx is cancelled) for a snapshot that
// carries a view, and returns the latest snapshot.
func (inst *Engine) awaitView(ctx context.Context, wait time.Duration) (s *snapshot) {
	inst.mu.Lock()
	if s = inst.snap.Load(); s != nil && s.view != nil {
		inst.mu.Unlock()
		return
	}
	inst.waiting++
	viewed := inst.viewed
	inst.mu.Unlock()
	hostwake.Wake()
	timer := time.NewTimer(wait)
	select {
	case <-viewed:
	case <-ctx.Done():
	case <-timer.C:
	}
	timer.Stop()
	inst.mu.Lock()
	s = inst.snap.Load()
	inst.waiting--
	inst.mu.Unlock()
	return
}

// outcomeOfError maps a handler's error; a nil error maps to the zero
// outcome.
func outcomeOfError(err error) (out opwire.Outcome) {
	if err == nil {
		return
	}
	var refusal *app.OperationRefusal
	if errors.As(err, &refusal) {
		out.Reason = refusal.Reason
		out.Phase = opwire.PhaseRefused
		if refusal.Conflict {
			out.Phase = opwire.PhaseConflict
		}
		if len(refusal.Destinations) > 0 {
			out.Remedy = &opwire.Remedy{Destinations: slices.Clone(refusal.Destinations)}
		}
		return
	}
	out = opwire.Outcome{Phase: opwire.PhaseFailed, Reason: err.Error()}
	return
}

// readerOf names a query agents may call that reports resource r's revision,
// empty when none does.
func (inst *Engine) readerOf(r string) (query string) {
	for _, spec := range inst.catalog.Operations {
		if spec.Class != app.OperationClassCommand && spec.Agents && slices.Contains(spec.Reads, r) {
			return spec.Name
		}
	}
	return ""
}

func pick(revs map[string]uint64, names []string) (out map[string]uint64) {
	if len(names) == 0 {
		return
	}
	out = make(map[string]uint64, len(names))
	for _, n := range names {
		out[n] = revs[n]
	}
	return
}

// remember records a call for Status; the caller holds mu.
func (inst *Engine) remember(c *call) {
	inst.calls[c.id] = c
	inst.order = append(inst.order, c.id)
	for len(inst.order) > DefaultKeepCalls {
		old := inst.order[0]
		if oc, ok := inst.calls[old]; ok && !oc.outcome.Phase.Final() {
			break
		}
		delete(inst.calls, old)
		inst.order = inst.order[1:]
	}
}

// Status returns a call's outcome by call id.
func (inst *Engine) Status(id string) (out opwire.Outcome, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	c, ok := inst.calls[id]
	if ok {
		out = c.outcome
		if d := inst.Stalled(); out.Phase == opwire.PhaseAccepted && out.Reason == "" && d > 0 {
			out.Reason = "queued for the window's next frame; " + stallNote(d)
		}
	}
	return
}

// Cancel withdraws a queued command; a call past the queue keeps its phase,
// which is returned.
func (inst *Engine) Cancel(id string) (out opwire.Outcome, ok bool) {
	return inst.withdraw(id, opwire.PhaseCancelled, "withdrawn by cancel")
}

// Expire ends queued commands — every one when ids is empty — because their
// task or instance went away.
func (inst *Engine) Expire(ids []string, reason string) {
	inst.mu.Lock()
	queued := slices.Clone(inst.queue)
	inst.mu.Unlock()
	for _, c := range queued {
		if len(ids) == 0 || slices.Contains(ids, c.id) {
			inst.withdraw(c.id, opwire.PhaseExpired, reason)
		}
	}
}

func (inst *Engine) withdraw(id string, phase opwire.PhaseE, reason string) (out opwire.Outcome, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	c, ok := inst.calls[id]
	if !ok {
		return
	}
	if c.outcome.Phase == opwire.PhaseAccepted && !c.applying {
		c.outcome = opwire.Outcome{Phase: phase, Reason: reason}
		inst.queue = slices.DeleteFunc(inst.queue, func(q *call) bool { return q.id == id })
	}
	out = c.outcome
	return
}

// SetPaused refuses every command with reason while reason is set, those
// already queued included; queries keep answering from the last snapshot
// (ADR-0354 §SD3). An empty reason accepts commands again.
func (inst *Engine) SetPaused(reason string) {
	inst.mu.Lock()
	inst.paused = reason
	queued := slices.Clone(inst.queue)
	inst.mu.Unlock()
	if reason == "" {
		return
	}
	for _, c := range queued {
		inst.withdraw(c.id, opwire.PhaseRefused, reason)
	}
}

// SetAttached counts the tasks attached to the instance; while any is, the
// host repaints at a bounded interval so a queued command does not wait for
// the person to move the mouse.
func (inst *Engine) SetAttached(attached bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if attached {
		inst.attached++
	} else if inst.attached > 0 {
		inst.attached--
	}
}

// Busy reports whether the instance needs frames soon: a task is attached,
// a command or an undo is queued, an async command is settling, or a query
// waits for a view.
func (inst *Engine) Busy() (busy bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	busy = inst.attached > 0 || len(inst.queue) > 0 || len(inst.undos) > 0 || inst.waiting > 0 || inst.runningCount > 0
	return
}

// Waiting reports whether a query waits for a frame to build its view.
func (inst *Engine) Waiting() (waiting bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	waiting = inst.waiting > 0
	return
}

// --- render goroutine ---------------------------------------------------

// BeginFrame runs once the previous frame's write-back has landed.
func (inst *Engine) BeginFrame() {
	inst.frame++
	inst.drawnAt.Store(inst.clock().UnixNano())
	if len(inst.toBeDrawn) > 0 {
		inst.mu.Lock()
		for _, c := range inst.toBeDrawn {
			if c.outcome.Phase == opwire.PhaseApplied {
				c.outcome.Phase = opwire.PhaseRendered
			}
		}
		inst.mu.Unlock()
		inst.toBeDrawn = inst.toBeDrawn[:0]
	}
	if !inst.started {
		for _, r := range inst.resourceSet {
			inst.values[r] = inst.h.ResourceValue(r)
		}
		inst.started = true
		return
	}
	if changed := inst.observe(opwire.WriterPerson, inst.resourceSet); len(changed) > 0 {
		inst.appendLog(LogEntry{Frame: inst.frame, Writer: opwire.WriterPerson, Phase: opwire.PhaseApplied,
			Resources: changed, Revisions: pick(inst.revs, changed)})
	}
}

// ApplyQueued runs the undos the person asked for, then applies the queued
// commands in order.
func (inst *Engine) ApplyQueued() {
	inst.mu.Lock()
	queue := inst.queue
	inst.queue = nil
	undos := inst.undos
	inst.undos = nil
	inst.mu.Unlock()
	for _, id := range undos {
		inst.undo(id)
	}
	for _, c := range queue {
		inst.mu.Lock()
		withdrawn := c.outcome.Phase != opwire.PhaseAccepted
		c.applying = !withdrawn
		inst.mu.Unlock()
		if withdrawn {
			// Cancelled or expired while the calls ahead of it applied.
			continue
		}
		out := inst.apply(c)
		held := out
		async := out.Phase == opwire.PhaseApplied && c.spec.Async
		if async {
			// The command applied; its work has not settled. The result
			// is the settlement's.
			held.Phase, held.Result = opwire.PhaseRunning, nil
		}
		inst.mu.Lock()
		c.applying = false
		c.outcome = held
		if async {
			inst.runningCount++
		}
		inst.mu.Unlock()
		switch {
		case async:
			inst.running = append(inst.running, c)
		case out.Phase == opwire.PhaseApplied:
			inst.toBeDrawn = append(inst.toBeDrawn, c)
		}
		inst.appendLog(LogEntry{Frame: inst.frame, Writer: c.call.Writer, Op: c.spec.Name, CallId: c.id,
			Phase: out.Phase, Reason: out.Reason, Resources: c.spec.Writes, Revisions: out.Revisions})
	}
}

func (inst *Engine) apply(c *call) (out opwire.Outcome) {
	// An authorless link's call is the person's click on text someone else
	// wrote (ADR-0409 §SD5): it read nothing, so it expects no
	// revision, as a gesture expects none; the person editing still wins.
	authorlessLink := c.call.Link != nil && c.call.OnBehalfOf == nil
	if !c.spec.AnyRevision && !authorlessLink {
		for _, r := range c.spec.Writes {
			exp, ok := c.expects[r]
			if !ok {
				reader := inst.readerOf(r)
				if reader == "" {
					// No query reports it, so no caller could ever have read
					// it: a conflict here would never clear.
					continue
				}
				return opwire.Outcome{Phase: opwire.PhaseConflict, Reason: "read first: no revision of " + r + " is known; " + reader + " reports it",
					Revisions: pick(inst.revs, c.spec.Writes)}
			}
			if inst.revs[r] != exp {
				return opwire.Outcome{Phase: opwire.PhaseConflict, Reason: r + " moved since it was read",
					Revisions: pick(inst.revs, c.spec.Writes)}
			}
		}
	}
	for _, r := range c.spec.Writes {
		if inst.h.Editing(r) {
			return opwire.Outcome{Phase: opwire.PhaseConflict, Reason: "the person is editing " + r,
				Revisions: pick(inst.revs, c.spec.Writes)}
		}
	}
	// Availability is read off the instance as it is now. The frame's stored
	// view was taken before the previous frame's body and its settlements,
	// so it still says "a run is in flight" of a run that landed and settled
	// in that frame, and a command sent on that settlement would be refused
	// for it.
	if ok, reason := inst.h.Snapshot().Available(c.spec.Name); !ok {
		return opwire.Outcome{Phase: opwire.PhaseRefused, Reason: reason}
	}
	before := make(map[string]any, len(c.spec.Writes))
	for _, r := range c.spec.Writes {
		before[r] = inst.values[r]
	}
	var result []byte
	var err error
	func() {
		returned := false
		br := inst.bracket
		if br != nil {
			br.Begin(inst.frame)
			defer func() {
				phase := outcomeOfError(err).Phase
				switch {
				case !returned:
					// The handler panicked; the panic goes on.
					phase = opwire.PhaseFailed
				case phase == opwire.PhaseUnspecified:
					phase = opwire.PhaseApplied
				}
				br.End(Applied{Frame: inst.frame, CallId: c.id, Writer: c.call.Writer, Operation: c.spec.Name,
					Phase: phase, OnBehalfOf: c.call.OnBehalfOf})
			}()
		}
		// The handler runs under the entry frame its writer earns (ADR-0344
		// §SD1): a task's command is agentic, anything else is not. The
		// bracket stays outside the frame so the two reads see the same code.
		entrypoint.For(agentCaused(c.call))(func() {
			result, err = inst.h.ApplyCommand(c.call, c.spec.Name, c.args)
		})
		returned = true
	}()
	out = outcomeOfError(err)
	if out.Phase != opwire.PhaseUnspecified {
		if out.Phase == opwire.PhaseConflict {
			out.Revisions = pick(inst.revs, c.spec.Writes)
		}
		return
	}
	inst.observe(c.call.Writer, c.spec.Writes)
	after := pick(inst.revs, c.spec.Writes)
	inst.mu.Lock()
	c.before, c.after = before, after
	inst.mu.Unlock()
	out = opwire.Outcome{Phase: opwire.PhaseApplied, AsOf: inst.frame, Revisions: pick(inst.revs, c.spec.Writes), Result: result,
		Confined: labelOf(inst.h).forCall(c.call)}
	return
}

// Undo asks for a command to be undone at the next command stage
// (ADR-0269 §SD8). UndoStatus reports how it ended.
func (inst *Engine) Undo(id string) (ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	c, found := inst.calls[id]
	if !found || c.after == nil || c.undone != "" || c.undoQueued {
		return
	}
	c.undoQueued = true
	inst.undos = append(inst.undos, id)
	ok = true
	return
}

// UndoStatus reports how an undo of a call ended; empty while none ran.
func (inst *Engine) UndoStatus(id string) (status string, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	c, ok := inst.calls[id]
	if ok {
		status = c.undone
	}
	return
}

// undo restores each resource a command wrote while its revision is still
// the one the command left; later work by anyone is never overwritten.
func (inst *Engine) undo(id string) {
	inst.mu.Lock()
	c := inst.calls[id]
	inst.mu.Unlock()
	if c == nil || c.after == nil {
		return
	}
	var restored, moved, fixed []string
	for _, r := range c.spec.Writes {
		switch {
		case inst.revs[r] != c.after[r]:
			moved = append(moved, r)
		case !inst.h.Restore(r, c.before[r]):
			fixed = append(fixed, r)
		default:
			restored = append(restored, r)
		}
	}
	inst.observe(opwire.WriterPerson, restored)
	status := "undone"
	switch {
	case len(restored) == 0 && len(moved) > 0:
		status = "not undone: " + strings.Join(moved, ", ") + " moved since"
	case len(restored) == 0:
		status = "not undone: the app cannot restore " + strings.Join(fixed, ", ")
	case len(moved)+len(fixed) > 0:
		status = "partly undone: " + strings.Join(append(moved, fixed...), ", ") + " kept"
	}
	inst.mu.Lock()
	c.undone = status
	inst.mu.Unlock()
	inst.appendLog(LogEntry{Frame: inst.frame, Writer: opwire.WriterPerson, Op: "undo " + c.spec.Name, CallId: id,
		Phase: opwire.PhaseApplied, Reason: status, Resources: restored, Revisions: pick(inst.revs, restored)})
}

// Confined is the window's label as of the latest snapshot, for a reader
// that is no call of a task: a capture of the window, its title, its row in
// a listing. A window whose content is unlabelled for one task alone is
// confined here. Safe from any goroutine.
func (inst *Engine) Confined() (confined bool) {
	if s := inst.snap.Load(); s != nil {
		confined = s.label.confined
	}
	return
}

// SnapshotRevisions returns the revisions as of the latest snapshot; safe
// from any goroutine. A proposal is stale when one it expects has moved.
func (inst *Engine) SnapshotRevisions() (revs map[string]uint64, asOf uint64) {
	if s := inst.snap.Load(); s != nil {
		revs, asOf = maps.Clone(s.revs), s.asOf
	}
	return
}

// TakeSnapshot captures what queries read until the next frame. The app's
// view is built only when someone could read it: a task is attached or a
// query waits.
func (inst *Engine) TakeSnapshot() {
	s := &snapshot{asOf: inst.frame, at: inst.clock(), revs: maps.Clone(inst.revs), logSeq: inst.LogSeq(), label: labelOf(inst.h)}
	inst.mu.Lock()
	wanted := inst.attached > 0 || inst.waiting > 0
	inst.mu.Unlock()
	if wanted {
		s.view = inst.h.Snapshot()
	}
	inst.mu.Lock()
	inst.snap.Store(s)
	if s.view != nil {
		close(inst.viewed)
		inst.viewed = make(chan struct{})
	}
	inst.mu.Unlock()
}

// Gesture applies a command the person asked for through the app's own UI,
// on the render goroutine, inside the app's Frame (ADR-0269 §SD8 "One
// path"). It is applied at once and logged with the person as writer.
func (inst *Engine) Gesture(op string, args []byte) (result []byte, err error) {
	spec, ok := inst.catalog.Lookup(op)
	if !ok || spec.Class != app.OperationClassCommand {
		err = app.RefuseOperation("no such command")
		return
	}
	entrypoint.Human(func() {
		result, err = inst.h.ApplyCommand(inst.gestureCall, op, args)
	})
	out := outcomeOfError(err)
	if out.Phase == opwire.PhaseUnspecified {
		inst.observe(opwire.WriterPerson, spec.Writes)
		out = opwire.Outcome{Phase: opwire.PhaseApplied, Revisions: pick(inst.revs, spec.Writes)}
	}
	inst.appendLog(LogEntry{Frame: inst.frame, Writer: opwire.WriterPerson, Op: op, Phase: out.Phase,
		Reason: out.Reason, Resources: spec.Writes, Revisions: out.Revisions})
	return
}

// EndFrame runs after the app's Frame: what changed since the command
// stage, other than through a gesture, is the app's own doing. It is
// observed before the running commands settle, so a command that completes
// carries the revisions its work left, and the caller's next write is not
// a conflict with that work.
func (inst *Engine) EndFrame() {
	if changed := inst.observe(opwire.WriterApp, inst.resourceSet); len(changed) > 0 {
		inst.appendLog(LogEntry{Frame: inst.frame, Writer: opwire.WriterApp, Phase: opwire.PhaseApplied,
			Resources: changed, Revisions: pick(inst.revs, changed)})
	}
	inst.settleRunning()
}

// errNoSettler fails an Async command whose handler cannot say it settled.
var errNoSettler = errors.New("the handler cannot settle an asynchronous command")

// settleRunning asks the handler about each Async command still running,
// after the app's Frame: a run the frame started is in flight by then. A
// command that completes carries the revisions its handler's changes left.
func (inst *Engine) settleRunning() {
	if len(inst.running) == 0 {
		return
	}
	h, ok := inst.h.(app.OperationsAsyncI)
	still := inst.running[:0]
	for _, c := range inst.running {
		var settled bool
		var result []byte
		var err error
		if ok {
			settled, result, err = h.SettleAsync(c.call, c.spec.Name, c.args)
			inst.observeSettle(c)
		} else {
			err = errNoSettler
		}
		if err == nil && !settled {
			still = append(still, c)
			continue
		}
		out := outcomeOfError(err)
		if out.Phase == opwire.PhaseUnspecified {
			out = opwire.Outcome{Phase: opwire.PhaseCompleted, AsOf: inst.frame, Revisions: pick(inst.revs, c.spec.Writes), Result: result, Confined: labelOf(inst.h).forCall(c.call)}
		}
		inst.mu.Lock()
		c.outcome = out
		inst.mu.Unlock()
		inst.appendLog(LogEntry{Frame: inst.frame, Writer: c.call.Writer, Op: c.spec.Name, CallId: c.id, Phase: out.Phase, Reason: out.Reason})
	}
	clear(inst.running[len(still):])
	inst.running = still
	inst.mu.Lock()
	inst.runningCount = len(inst.running)
	inst.mu.Unlock()
}

// observeSettle takes what c's settlement handler changed of the resources
// c declares it writes as c's work, with c's writer (ADR-0358 §SD1,
// ADR-0269 §SD8): the handler runs after the frame's end observed the
// app's changes, so without this the next frame's start would take a
// change it made, such as a run it started for the call, for the person's
// edit. A resource c does not declare is left to the next frame's start:
// a goroutine may move it at any time, and c is not its writer.
//
// An undo of c covers what the handler changed, unless someone else moved
// the resource between the command and the handler: then the value before c
// is not the one to put back, and the resource stays moved for undo.
func (inst *Engine) observeSettle(c *call) {
	writer := c.call.Writer
	if writer == "" {
		writer = opwire.WriterApp
	}
	before := pick(inst.revs, c.spec.Writes)
	if changed := inst.observe(writer, c.spec.Writes); len(changed) > 0 {
		inst.mu.Lock()
		for _, r := range changed {
			if c.after != nil && c.after[r] == before[r] {
				c.after[r] = inst.revs[r]
			}
		}
		inst.mu.Unlock()
		inst.appendLog(LogEntry{Frame: inst.frame, Writer: writer, Op: c.spec.Name, CallId: c.id, Phase: opwire.PhaseApplied,
			Resources: changed, Revisions: pick(inst.revs, changed)})
	}
}

// Revisions returns the current revisions; render goroutine only.
func (inst *Engine) Revisions() (revs map[string]uint64) { return maps.Clone(inst.revs) }

// Writer returns the last writer of a resource; render goroutine only.
func (inst *Engine) Writer(resource string) (writer string) { return inst.writers[resource] }

// Frame is the engine's frame counter; render goroutine only.
func (inst *Engine) Frame() (frame uint64) { return inst.frame }

// observe bumps the revision of every named resource whose value changed,
// with writer as its writer, and returns those that did.
func (inst *Engine) observe(writer string, names []string) (changed []string) {
	for _, r := range names {
		v := inst.h.ResourceValue(r)
		if same(inst.values[r], v) {
			continue
		}
		inst.values[r] = v
		inst.revs[r]++
		inst.writers[r] = writer
		changed = append(changed, r)
	}
	return
}

// same compares two resource values: with == when the type allows it,
// deeply otherwise.
func same(a any, b any) (eq bool) {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return false
	}
	if ta.Comparable() {
		defer func() {
			if recover() != nil {
				eq = reflect.DeepEqual(a, b)
			}
		}()
		return a == b
	}
	return reflect.DeepEqual(a, b)
}

func (inst *Engine) appendLog(e LogEntry) {
	inst.mu.Lock()
	inst.logSeq++
	e.Seq = inst.logSeq
	if len(inst.log) < DefaultKeepLog {
		inst.log = append(inst.log, e)
	} else {
		inst.log[inst.logHead] = e
		inst.logHead = (inst.logHead + 1) % DefaultKeepLog
	}
	listener := inst.listener
	inst.mu.Unlock()
	if listener != nil {
		listener(e)
	}
}

// SetListener installs a function called with every log entry, on the
// render goroutine; it must not block.
func (inst *Engine) SetListener(fn func(e LogEntry)) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.listener = fn
}

// LogSeq is the sequence number of the latest log entry; 0 before any.
func (inst *Engine) LogSeq() (seq uint64) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.logSeq
}

// LogSince returns the entries after seq, oldest first. Entries older than
// the log keeps are gone.
func (inst *Engine) LogSince(seq uint64) (entries []LogEntry) {
	for _, e := range inst.Log() {
		if e.Seq > seq {
			entries = append(entries, e)
		}
	}
	return
}

// Log returns the command log, oldest first.
func (inst *Engine) Log() (entries []LogEntry) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	entries = make([]LogEntry, 0, len(inst.log))
	entries = append(entries, inst.log[inst.logHead:]...)
	entries = append(entries, inst.log[:inst.logHead]...)
	return
}
