package agent

import (
	"context"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// DefaultTimeout bounds one request when the context names no earlier
// deadline.
const DefaultTimeout = 10 * time.Second

// Client is the family as a caller sees it, over a bus client holding
// [ClientCaps]. Take one from [NewClient] with the bus the host minted for
// the caller.
type Client struct {
	bus app.BusI
	// Timeout bounds one request when the context has no earlier deadline;
	// zero is DefaultTimeout.
	Timeout time.Duration
}

// deferred: ADR-0396 §9 makes a request/reply client free functions taking
// ctx and app.BusI first, with one capability helper per capability; this
// client type stays until the package is tiered Stable.

// NewClient wraps bus.
func NewClient(bus app.BusI) (inst *Client) {
	inst = &Client{bus: bus}
	return
}

// DescribeRequest asks for the operations agents may call. App names one
// app by id or subject alias; Search matches app and operation names and
// summaries; Operation names one operation of App and returns its schemas.
type DescribeRequest struct {
	App       string
	Search    string
	Operation string
	// Asked names the model's tool call, when one asked: the describe then
	// leaves an action row. A coordinator's own reads leave it zero.
	Asked Asked
}

// Asked names the model's tool call behind a request (ADR-0277 §SD1, §SD6),
// as the coordinator states it: its key for the call, the conversation and
// turn, the model call whose reply asked, the provider's id for the tool
// call and its index in that reply. The zero value is a request no model
// call made.
type Asked struct {
	Key          string
	Conversation string
	Turn         string
	ModelCall    string
	ToolCall     string
	ToolIndex    uint32
	Journal      string
}

func (inst Asked) wire() (w wireCause) {
	return wireCause{Turn: inst.Turn, ModelCall: inst.ModelCall, ToolCall: inst.ToolCall, ToolIndex: inst.ToolIndex, Journal: inst.Journal}
}

// Resource is a resource an operation reads or writes.
type Resource struct {
	Name    string
	Summary string
}

// Operation is one operation as a caller sees it. The schemas are set only
// when the request named the operation.
type Operation struct {
	Name      string
	Version   uint16
	Summary   string
	Class     string
	Effect    string
	Reads     []string
	Writes    []string
	Refs      []string
	Follows   []string
	Untrusted bool
	// Fork is the operation's fork class when it declares one (ADR-0315
	// §SD5): what a derived task may call, and where.
	Fork string
	// Direct says the app offers the operation to a model as a tool of its
	// own, which opens a window of the app when the task has none.
	Direct  bool
	Gesture string
	// Consent is the grant destination under which a consequential call is
	// applied without the person's confirmation: "publish:<bundle prefix>".
	Consent      string
	ArgsSchema   string
	ResultSchema string
	// LinkExamples are the operation's link codec's examples spelled as
	// links, with its schemas: how a model learns the app's spelling
	// (ADR-0409).
	LinkExamples []string
}

// AppOperations is one app's operations agents may call. WhenToUse is the
// app's advice on when to use it; Help says the app ships inline help, read
// with [Client.Help].
type AppOperations struct {
	App        string
	Display    string
	Summary    string
	WhenToUse  string
	Help       bool
	Resources  []Resource
	Operations []Operation
	// Notifications are what the app may tell a task unasked, each with
	// the grant destination that admits it (ADR-0411 §SD1).
	Notifications []NotificationInfo
}

// NotificationInfo is one declared notification as describe lists it: its
// payload's JSON schema, its marks, and the destination that admits it.
type NotificationInfo struct {
	Name        string
	Summary     string
	Payload     string
	Untrusted   bool
	Wakes       bool
	Destination string
}

// RefusedError is a request the service declined, with the reason.
type RefusedError struct {
	Reason string
}

func (inst *RefusedError) Error() string { return "agent: refused: " + inst.Reason }

func (inst *Client) wait(ctx context.Context) (d time.Duration) {
	d = inst.Timeout
	if d <= 0 {
		d = DefaultTimeout
	}
	if deadline, ok := ctx.Deadline(); ok {
		if until := time.Until(deadline); until < d {
			d = until
		}
	}
	return
}

func roundTrip[Req any, Rep any](ctx context.Context, inst *Client, subject string, req Req) (rep Rep, err error) {
	if inst == nil || inst.bus == nil {
		err = eh.Errorf("agent: client without a bus")
		return
	}
	if err = ctx.Err(); err != nil {
		return
	}
	payload, err := encode(req)
	if err != nil {
		return
	}
	raw, err := app.RequestWithin(ctx, inst.bus, inst.wait(ctx), subject, payload)
	if err != nil {
		err = eb.Build().Str("subject", subject).Errorf("agent: request: %w", err)
		return
	}
	rep, err = decode[Rep](raw)
	return
}

// Describe lists operations agents may call; it needs no grant.
func (inst *Client) Describe(ctx context.Context, r DescribeRequest) (apps []AppOperations, err error) {
	rep, err := roundTrip[wireDescribeRequest, wireDescribeReply](ctx, inst, SubjectDescribe,
		wireDescribeRequest{V: wireVersion, App: r.App, Search: r.Search, Operation: r.Operation,
			Key: r.Asked.Key, Conversation: r.Asked.Conversation, wireCause: r.Asked.wire()})
	if err != nil {
		return
	}
	if !rep.Ok {
		err = &RefusedError{Reason: rep.Reason}
		return
	}
	for _, a := range rep.Apps {
		out := AppOperations{App: a.App, Display: a.Display, Summary: a.Summary, WhenToUse: a.WhenToUse, Help: a.Help}
		for _, res := range a.Resources {
			out.Resources = append(out.Resources, Resource(res))
		}
		for _, o := range a.Operations {
			out.Operations = append(out.Operations, Operation(o))
		}
		for _, n := range a.Notifications {
			out.Notifications = append(out.Notifications, NotificationInfo(n))
		}
		apps = append(apps, out)
	}
	return
}

// GrantEntry names one instance a task may work in, its mode, and the
// operations it may call there; none means every operation the app exposes
// to agents.
type GrantEntry struct {
	Instance   uint64
	Mode       ModeE
	Operations []string
}

// GrantRequest asks for a task grant, or with Handle for the widening of
// one.
type GrantRequest struct {
	Handle string
	// Conversation names the coordinator's conversation; taint belongs to
	// it.
	Conversation string
	Plan         string
	// Purpose is the app's own sentence on what it is for, shown in the
	// dialog as the app's and kept apart from the model's plan. It widens
	// nothing.
	Purpose      string
	Entries      []GrantEntry
	Destinations []string
	// Calls is the call budget asked for; zero is DefaultCallBudget. The
	// host clamps it into its range (CallsMinEnv, CallsMaxEnv) and the
	// person picks the budget in the dialog.
	Calls uint32
	// Deadline is how long the task may run; zero is DefaultDeadline.
	Deadline time.Duration
	// Rounds asks for that many more rounds of the running turn. The host
	// shows it in the dialog; the coordinator keeps the count and its bound.
	Rounds uint32
	// Launches are the apps the task may open windows of.
	Launches []GrantLaunch
	// Desktop asks for a mode over the desktop as a whole; act lets the
	// task arrange every window (ADR-0276 §SD4). ModeUnspecified asks for
	// none.
	Desktop ModeE
	// Ceiling is the most the person's settings let the model ask for
	// (ADR-0280): the dispatcher refuses a request above it before the
	// person is asked, and every later call, launch and destination above
	// it. Nil sets none.
	Ceiling *Ceiling
	// Asked names the model's tool call that asked for the grant; the
	// request's events carry it.
	Asked Asked
}

// GrantLaunch lets a task open up to Count windows of App (an id or a
// subject alias); each starts in Mode.
type GrantLaunch struct {
	App   string
	Mode  ModeE
	Count uint32
}

// Grant is what a caller holds: the task id for the record and the handle
// it presents. The handle is honoured only from the requesting instance.
// Terms are the task's bounds when the grant was answered; nil when the
// host did not report them.
type Grant struct {
	Task   string
	Handle string
	Terms  *GrantTerms
	// Unattended says the host approved it in the person's place
	// (ADR-0298): nobody may be there to answer what it leaves to the
	// person.
	Unattended bool
}

// GrantTerms are an approved task's bounds as the person left them, which
// may be less than the request asked for.
type GrantTerms struct {
	// CallsBudget is how many calls the task may make; CallsUsed how many
	// it has made.
	CallsBudget int
	CallsUsed   int
	// Deadline is when the task ends; zero when it has none.
	Deadline time.Time
	// Destinations are what the task's calls may reach beyond its windows.
	Destinations []string
}

func termsOfWire(w *wireGrantTerms) (t *GrantTerms) {
	if w == nil {
		return nil
	}
	t = &GrantTerms{CallsBudget: int(w.Calls), CallsUsed: int(w.CallsUsed), Destinations: w.Destinations}
	if w.DeadlineMs > 0 {
		t.Deadline = time.UnixMilli(w.DeadlineMs)
	}
	return
}

// Request asks for a grant and waits until the person decides or ctx ends.
// Test grants, where the host enables them, are issued at once.
func (inst *Client) Request(ctx context.Context, r GrantRequest) (g Grant, err error) {
	key, g, err := inst.RequestKey(ctx, r)
	if err != nil || g.Handle != "" {
		return
	}
	g, err = inst.AwaitGrant(ctx, key)
	if err == nil && g.Handle == "" && r.Handle != "" {
		// A widening keeps the task's handle.
		g.Handle = r.Handle
	}
	return
}

// RequestKey sends a request and returns its key without waiting; a test
// grant comes back at once as g.
func (inst *Client) RequestKey(ctx context.Context, r GrantRequest) (key string, g Grant, err error) {
	req := wireGrantRequest{V: wireVersion, Handle: r.Handle, Conversation: r.Conversation, Plan: r.Plan, Purpose: r.Purpose, Destinations: r.Destinations, Calls: r.Calls,
		DeadlineSecs: uint32(r.Deadline / time.Second), Rounds: r.Rounds, wireCause: r.Asked.wire()}
	if r.Ceiling != nil {
		w := wireOfCeiling(*r.Ceiling)
		req.Ceiling = &w
	}
	for _, e := range r.Entries {
		req.Entries = append(req.Entries, wireGrantEntry{Instance: e.Instance, Mode: e.Mode.String(), Operations: e.Operations})
	}
	for _, l := range r.Launches {
		req.Launches = append(req.Launches, wireLaunchEntry{App: l.App, Mode: l.Mode.String(), Count: l.Count})
	}
	if r.Desktop != ModeUnspecified {
		req.Desktop = r.Desktop.String()
	}
	rep, err := roundTrip[wireGrantRequest, wireGrantReply](ctx, inst, SubjectRequest, req)
	if err != nil {
		return
	}
	if !rep.Ok {
		err = &RefusedError{Reason: rep.Reason}
		return
	}
	key, g = rep.Key, Grant{Task: rep.Task, Handle: rep.Handle, Terms: termsOfWire(rep.Terms), Unattended: rep.Unattended}
	return
}

// Outcome is where a call stands; Phase is one of the phase names of
// ADR-0269 §SD4.
type Outcome struct {
	Phase     string
	Reason    string
	AsOf      uint64
	Revisions map[string]uint64
	// ResultRef names the call's result, to read with Read.
	ResultRef string
	// Job names a capture, to read with Read once completed.
	Job string
	// Held marks an input_required call that waits on the person.
	Held bool
	// Confined is the label of what the call returned.
	Confined bool
	// Task and Handle answer an approved request's key, and Terms are the
	// task's bounds.
	Task   string
	Handle string
	Terms  *GrantTerms
	// Remedy, on a refusal, is what would let the call through.
	Remedy *Remedy
}

// Remedy is what the caller can change for a refused call to go through:
// destinations to add to the grant, or arguments of the given schema.
type Remedy struct {
	Destinations []string
	ArgsSchema   string
}

// Final reports whether no later phase can follow.
func (inst Outcome) Final() (final bool) {
	if inst.Held {
		return false
	}
	for _, p := range opwire.AllPhases {
		if p.String() == inst.Phase {
			return p.Final()
		}
	}
	return
}

// CallRequest is one command or query. Args is JSON in the operation's
// argument schema; Expects are the revisions a command expects of what it
// writes, defaulting to those the task last read.
type CallRequest struct {
	Handle    string
	Instance  uint64
	Operation string
	Args      string
	Expects   map[string]uint64
	// Key is the caller's key for the call: a repeat under one task returns
	// the first outcome. A coordinator keys a model's tool call with
	// trail.ToolKey, never with the provider's id (ADR-0277 §SD6).
	Key    string
	Reason string
	// Title is the model's one-line title for the call, as the person is
	// shown it: the action row keeps it, the app never sees it.
	Title string
	// Turn is the conversation's turn the call belongs to; ModelCall,
	// ToolCall and ToolIndex the model call whose reply asked for it, the
	// provider's id for the tool call and its index in that reply.
	Turn      string
	ModelCall string
	ToolCall  string
	ToolIndex uint32
	// Journal is the key of the intent entry written before the call, which
	// a call stating a ModelCall must name (ADR-0358 §SD7).
	Journal string
	// Tier is the run's current TLP tier (agentrun.TierE), which the
	// coordinator declares on every call so that the work the call causes
	// carries it to the walls that read one (ADR-0312 §SD4).
	Tier uint8
	// Run is the tagged id of the run journal the coordinator writes for
	// the conversation (agentrun.Run.Id); 0 when it keeps none. A window
	// that records what the call caused names it.
	Run uint64
}

func outcomeOfWire(w wireOutcome) (out Outcome) {
	out = Outcome{Phase: w.Phase, Reason: w.Reason, AsOf: w.AsOf, Revisions: w.Revisions, ResultRef: w.ResultRef, Job: w.Job,
		Held: w.Held, Confined: w.Confined, Task: w.Task, Handle: w.Handle, Terms: termsOfWire(w.Terms)}
	if w.Remedy != nil {
		out.Remedy = &Remedy{Destinations: w.Remedy.Destinations, ArgsSchema: w.Remedy.ArgsSchema}
	}
	return
}

func callReply(rep wireCallReply, err error) (out Outcome, rerr error) {
	if err != nil {
		rerr = err
		return
	}
	if !rep.Ok {
		rerr = &RefusedError{Reason: rep.Reason}
		return
	}
	out = outcomeOfWire(rep.Outcome)
	return
}

// Call calls one command or query.
func (inst *Client) Call(ctx context.Context, r CallRequest) (out Outcome, err error) {
	return callReply(roundTrip[wireCall, wireCallReply](ctx, inst, SubjectCall, wireCall{V: wireVersion, Handle: r.Handle,
		Instance: r.Instance, Operation: r.Operation, Args: r.Args, Expects: r.Expects, Key: r.Key, Reason: r.Reason, Title: r.Title,
		Turn: r.Turn, ModelCall: r.ModelCall, ToolCall: r.ToolCall, ToolIndex: r.ToolIndex, Tier: r.Tier, Journal: r.Journal, Run: r.Run}))
}

// Status reads a call's or a capture's phase by key, waiting up to wait
// (at most MaxStatusWait) for a final one.
func (inst *Client) Status(ctx context.Context, handle string, key string, wait time.Duration) (out Outcome, err error) {
	sub := *inst
	sub.Timeout = inst.wait(ctx) + wait
	return callReply(roundTrip[wireStatus, wireCallReply](ctx, &sub, SubjectStatus,
		wireStatus{V: wireVersion, Handle: handle, Key: key, WaitMs: uint32(wait / time.Millisecond)}))
}

// Cancel withdraws a queued call by key; a call past the queue keeps its
// phase, which is returned.
func (inst *Client) Cancel(ctx context.Context, handle string, key string) (out Outcome, err error) {
	return callReply(roundTrip[wireCancel, wireCallReply](ctx, inst, SubjectCancel, wireCancel{V: wireVersion, Handle: handle, Key: key}))
}

// Capture captures an instance's window as SVG; the outcome's Job names it.
// asked.Key is the call's key.
func (inst *Client) Capture(ctx context.Context, handle string, instance uint64, asked Asked) (out Outcome, err error) {
	return inst.CaptureAs(ctx, handle, instance, asked, CaptureFormatSvg)
}

// The capture formats (ADR-0281).
const (
	// CaptureFormatSvg is the window's shapes as SVG.
	CaptureFormatSvg = "svg"
	// CaptureFormatPng is the windows' pixels as PNG.
	CaptureFormatPng = "png"
	// CaptureFormatJpeg is the windows' pixels as JPEG, at the request's
	// Quality.
	CaptureFormatJpeg = "jpeg"
	// CaptureFormatTree is the windows' widgets under the messages that drew
	// them, with their rects, roles and names (ADR-0301).
	CaptureFormatTree = "tree"
)

// CaptureRequest is a capture of one or more windows (ADR-0281).
type CaptureRequest struct {
	Handle string
	// Instances are the windows captured together; a PNG or a tree draws
	// them all, an SVG is of one.
	Instances []uint64
	Format    string
	// Crop keeps x, y, w, h of the frame, in logical points; nil keeps it
	// all.
	Crop *[4]float32
	// Quality is a JPEG's quality, 1 to 100; zero is the host's default.
	Quality int
	Key     string
	// Asked names what asked for the capture; its Key is not used.
	Asked Asked
}

// CaptureWith captures windows as a CaptureRequest says; the outcome's Job
// names the capture.
func (inst *Client) CaptureWith(ctx context.Context, r CaptureRequest) (out Outcome, err error) {
	w := wireCapture{V: wireVersion, Handle: r.Handle, Instances: r.Instances, Key: r.Key, Format: r.Format, Quality: r.Quality, wireCause: r.Asked.wire()}
	if len(r.Instances) > 0 {
		w.Instance = r.Instances[0]
	}
	if c := r.Crop; c != nil {
		w.Crop = &wireRect{X: c[0], Y: c[1], W: c[2], H: c[3]}
	}
	return callReply(roundTrip[wireCapture, wireCallReply](ctx, inst, SubjectCapture, w))
}

// CaptureAs captures an instance's window in a format; the outcome's Job
// names it. asked.Key is the call's key.
func (inst *Client) CaptureAs(ctx context.Context, handle string, instance uint64, asked Asked, format string) (out Outcome, err error) {
	return callReply(roundTrip[wireCapture, wireCallReply](ctx, inst, SubjectCapture,
		wireCapture{V: wireVersion, Handle: handle, Instance: instance, Key: asked.Key, Format: format, wireCause: asked.wire()}))
}

// Arrange arranges windows with an ADR-0275 arrangement named by its ident
// ("cascade", "columns", "rows", "gather"): instances, or every
// window when instances is empty. It needs the grant's desktop mode act.
// asked.Key is the call's key, as for the other window verbs.
func (inst *Client) Arrange(ctx context.Context, handle string, asked Asked, command string, instances []uint64) (out Outcome, err error) {
	return callReply(roundTrip[wireWindowAct, wireCallReply](ctx, inst, SubjectArrange,
		wireWindowAct{V: wireVersion, Handle: handle, Key: asked.Key, Command: command, Instances: instances, wireCause: asked.wire()}))
}

// Raise brings one of the task's windows to the front. It needs act mode on
// the window.
func (inst *Client) Raise(ctx context.Context, handle string, asked Asked, instance uint64) (out Outcome, err error) {
	return callReply(roundTrip[wireWindowAct, wireCallReply](ctx, inst, SubjectRaise,
		wireWindowAct{V: wireVersion, Handle: handle, Key: asked.Key, Instance: instance, wireCause: asked.wire()}))
}

// Place sets the outer rect of one of the task's windows, in logical
// points. It needs act mode on the window.
func (inst *Client) Place(ctx context.Context, handle string, asked Asked, instance uint64, x, y, w, h float32) (out Outcome, err error) {
	return callReply(roundTrip[wireWindowAct, wireCallReply](ctx, inst, SubjectPlace,
		wireWindowAct{V: wireVersion, Handle: handle, Key: asked.Key, Instance: instance, X: x, Y: y, W: w, H: h, wireCause: asked.wire()}))
}

// CloseWindow closes a window the task opened. It needs act mode on the
// window; a window the person opened stays theirs.
func (inst *Client) CloseWindow(ctx context.Context, handle string, asked Asked, instance uint64) (out Outcome, err error) {
	return callReply(roundTrip[wireWindowAct, wireCallReply](ctx, inst, SubjectClose,
		wireWindowAct{V: wireVersion, Handle: handle, Key: asked.Key, Instance: instance, wireCause: asked.wire()}))
}

// SetLayout sets the desktop's layout by its ident (floating, main-stack,
// tile, columns, rows, monocle) and the main ratio and count, each left as
// it is when empty or zero (ADR-0346 §SD6). It needs the grant's desktop
// mode act.
func (inst *Client) SetLayout(ctx context.Context, handle string, asked Asked, layout string, ratio float32, count int) (out Outcome, err error) {
	return callReply(roundTrip[wireWindowAct, wireCallReply](ctx, inst, SubjectLayout,
		wireWindowAct{V: wireVersion, Handle: handle, Key: asked.Key, Layout: layout, Ratio: ratio, Count: count, wireCause: asked.wire()}))
}

// FloatWindow takes a window out of the layout or puts it back as the main
// (ADR-0346 §SD4). It needs the grant's desktop mode act.
func (inst *Client) FloatWindow(ctx context.Context, handle string, asked Asked, instance uint64, floating bool) (out Outcome, err error) {
	return callReply(roundTrip[wireWindowAct, wireCallReply](ctx, inst, SubjectLayout,
		wireWindowAct{V: wireVersion, Handle: handle, Key: asked.Key, Instance: instance, Floating: &floating, wireCause: asked.wire()}))
}

// Target is a mark's target (ADR-0297 §SD2): a window (Window
// alone); a rect relative to a window's top-left corner (Window and Rect);
// or a rect of the viewport (Viewport and Rect, Window zero). Rect is x, y,
// w, h in logical points.
type Target struct {
	Window   uint64
	Rect     *[4]float32
	Viewport bool
}

// MarkRequest is one mark: Op is highlight, callout, arrow, step
// or spotlight; Id names it within the task, and marking an Id again
// replaces it.
type MarkRequest struct {
	Handle  string
	Asked   Asked
	Id      string
	Op      string
	Targets []Target
	Text    string
}

// Mark puts a mark on the host's overlay. It needs suggest mode
// on every window it points at, and the desktop in suggest mode for a
// viewport rect.
func (inst *Client) Mark(ctx context.Context, r MarkRequest) (out Outcome, err error) {
	anchors := make([]wireAnchor, 0, len(r.Targets))
	for _, t := range r.Targets {
		a := wireAnchor{Window: t.Window, Viewport: t.Viewport}
		if t.Rect != nil {
			a.Rect = !t.Viewport
			a.X, a.Y, a.W, a.H = t.Rect[0], t.Rect[1], t.Rect[2], t.Rect[3]
		}
		anchors = append(anchors, a)
	}
	return callReply(roundTrip[wireMark, wireCallReply](ctx, inst, SubjectMark,
		wireMark{V: wireVersion, Handle: r.Handle, Key: r.Asked.Key, Id: r.Id, Op: r.Op, Anchors: anchors, Text: r.Text,
			wireCause: r.Asked.wire()}))
}

// Unmark removes the task's mark by id, or all of the
// task's with an empty id.
func (inst *Client) Unmark(ctx context.Context, handle string, asked Asked, id string) (out Outcome, err error) {
	return callReply(roundTrip[wireMark, wireCallReply](ctx, inst, SubjectUnmark,
		wireMark{V: wireVersion, Handle: handle, Key: asked.Key, Id: id, wireCause: asked.wire()}))
}

// ReadResult is a result as JSON, or an artifact by media type and path.
// Untrusted content comes with its Source; a coordinator delimits it and
// tells its model it is data, never instruction (ADR-0269 §SD7). Confined
// content the model may not see comes back as a DataHandle in place of
// Text.
type ReadResult struct {
	MediaType string
	Text      string
	Path      string
	// Data is a capture's bytes (ADR-0281 §SD6).
	Data       []byte
	Untrusted  bool
	Source     string
	DataHandle string
	Confined   bool
}

// Read reads a result reference or a completed capture.
func (inst *Client) Read(ctx context.Context, handle string, ref string) (res ReadResult, err error) {
	rep, err := roundTrip[wireRead, wireReadReply](ctx, inst, SubjectRead, wireRead{V: wireVersion, Handle: handle, Ref: ref})
	if err != nil {
		return
	}
	if !rep.Ok {
		err = &RefusedError{Reason: rep.Reason}
		return
	}
	res = ReadResult{MediaType: rep.MediaType, Text: rep.Text, Path: rep.Path, Data: rep.Data, Untrusted: rep.Untrusted, Source: rep.Source,
		DataHandle: rep.DataHandle, Confined: rep.Confined}
	return
}

// Instance is one window of the task. Title is untrusted text, empty for a
// confined window.
type Instance struct {
	Instance uint64
	App      string
	Title    string
	Mode     string
	Ops      bool
	Confined bool
	// Load is opening, ready or failed: a window is opening until its app
	// has mounted, and only a ready window takes calls. LoadReason says
	// why it failed.
	Load       string
	LoadReason string
	// StalledSecs is how long a ready window has drawn no frame, once that
	// holds up its calls: a command waits queued and a query reads the last
	// frame until it draws again.
	StalledSecs uint64 `json:",omitzero"`
}

// List lists the task's open instances.
func (inst *Client) List(ctx context.Context, handle string) (out []Instance, err error) {
	return inst.ListAsked(ctx, handle, Asked{})
}

// ListAsked is List for the model's tool call asked names; it leaves an
// action row.
func (inst *Client) ListAsked(ctx context.Context, handle string, asked Asked) (out []Instance, err error) {
	rep, err := roundTrip[wireHandle, wireListReply](ctx, inst, SubjectList, wireHandle{V: wireVersion, Handle: handle, Key: asked.Key,
		wireCause: asked.wire()})
	if err != nil {
		return
	}
	if !rep.Ok {
		err = &RefusedError{Reason: rep.Reason}
		return
	}
	for _, i := range rep.Instances {
		out = append(out, Instance(i))
	}
	return
}

func ack(rep wireAck, err error) (rerr error) {
	if err != nil {
		return err
	}
	if !rep.Ok {
		return &RefusedError{Reason: rep.Reason}
	}
	return
}

// Detach removes one instance from the task; its queued calls expire.
func (inst *Client) Detach(ctx context.Context, handle string, instance uint64) (err error) {
	return ack(roundTrip[wireHandle, wireAck](ctx, inst, SubjectDetach, wireHandle{V: wireVersion, Handle: handle, Instance: instance}))
}

// Stop ends the task, as the coordinator's own decision.
func (inst *Client) Stop(ctx context.Context, handle string) (err error) {
	return inst.StopWith(ctx, handle, StopRequest{})
}

// StopRequest says who stops a task and why: ByPerson for the person's
// press in the coordinator, otherwise the coordinator; Asked names the
// model's tool call when the model asked.
type StopRequest struct {
	ByPerson bool
	Reason   string
	Asked    Asked
}

// StopWith ends the task; the grant's record names who stopped it, as the
// coordinator says.
func (inst *Client) StopWith(ctx context.Context, handle string, r StopRequest) (err error) {
	w := wireHandle{V: wireVersion, Handle: handle, Key: r.Asked.Key, wireCause: r.Asked.wire(), Reason: r.Reason}
	if r.ByPerson {
		w.By = "person"
	}
	return ack(roundTrip[wireHandle, wireAck](ctx, inst, SubjectStop, w))
}

// Change is one change by another writer since the task's previous turn:
// the person, the app, or another task.
type Change struct {
	Instance  uint64
	Seq       uint64
	Writer    string
	Op        string
	Phase     string
	Reason    string
	Resources []string
	Revisions map[string]uint64
}

// Turn starts a model turn: it returns the changes by other writers since
// the previous one and lifts the task's pauses (ADR-0269 §SD3, §SD8).
func (inst *Client) Turn(ctx context.Context, handle string) (changes []Change, err error) {
	return inst.TurnAsked(ctx, handle, Asked{})
}

// TurnAsked is Turn naming the conversation's turn and the model call the
// turn starts with; a lifted pause's record carries them.
func (inst *Client) TurnAsked(ctx context.Context, handle string, asked Asked) (changes []Change, err error) {
	rep, err := roundTrip[wireHandle, wireTurnReply](ctx, inst, SubjectTurn, wireHandle{V: wireVersion, Handle: handle, wireCause: asked.wire()})
	if err != nil {
		return
	}
	if !rep.Ok {
		err = &RefusedError{Reason: rep.Reason}
		return
	}
	for _, c := range rep.Changes {
		changes = append(changes, Change(c))
	}
	return
}

// Event is one announcement on a task's event subject: what changed where,
// never the content.
type Event struct {
	Task      string
	Instance  uint64
	Seq       uint64
	Writer    string
	Op        string
	Phase     string
	Resources []string
	Pauses    bool
	// Kind is empty for a change and EventKindNotification for a
	// notification (ADR-0411 §SD6), which names the notification, the
	// reference Read reads it by, and its label and flags.
	Kind      string
	App       string
	Name      string
	Ref       string
	Tier      uint8
	Confined  bool
	Untrusted bool
	Coalesce  bool
	Wakes     bool
}

type busAppIdI interface {
	AppId() app.AppIdT
}

// SubscribeEvents delivers a task's events to fn, on the publisher's
// goroutine; fn must not block. A coordinator that misses events reads
// again.
func (inst *Client) SubscribeEvents(task string, fn func(ev Event)) (unsubscribe func(), err error) {
	if inst == nil || inst.bus == nil {
		err = eh.Errorf("agent: client without a bus")
		return
	}
	idBus, ok := inst.bus.(busAppIdI)
	if !ok || idBus.AppId() == "" {
		err = eh.Errorf("agent: bus client carries no coordinator identity for task events")
		return
	}
	subj := EventSubjectFor(idBus.AppId(), task)
	if subj == "" {
		err = eh.Errorf("agent: invalid coordinator identity or task for event subscription")
		return
	}
	unsubscribe, err = inst.bus.Subscribe(subj, func(msg *app.Msg) {
		ev, derr := decode[wireEvent](msg.Payload)
		if derr != nil {
			return
		}
		fn(Event{Task: ev.Task, Instance: ev.Instance, Seq: ev.Seq, Writer: ev.Writer, Op: ev.Op, Phase: ev.Phase,
			Resources: ev.Resource, Pauses: ev.Pauses, Kind: ev.Kind, App: ev.App, Name: ev.Name, Ref: ev.Ref, Tier: ev.Tier, Confined: ev.Confined,
			Untrusted: ev.Untrusted, Coalesce: ev.Coalesce, Wakes: ev.Wakes})
	})
	return
}
