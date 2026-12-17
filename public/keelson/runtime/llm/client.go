package llm

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/ration"
	"github.com/stergiotis/boxer/public/keelson/runtime/queryengine"
	"github.com/stergiotis/boxer/public/llm/openaichat"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Client is the family as an app sees it: two verbs over a bus client
// holding [ClientCaps], answered by the host's [Service]. The zero value is
// unusable; take one from [NewClient] with the bus the host minted for the
// app (its MountContextI.Bus()).
type Client struct {
	bus app.BusI
	// Timeout bounds one request. Zero waits as long as the service bounds
	// a completion (BOXER_LLM_TIMEOUT, learned from runtime.llm.describe) plus
	// [ReplyMargin], so the service's own timeout is the one a caller
	// sees; [DefaultTimeout] when the service cannot be asked.
	Timeout time.Duration
	// serviceTimeout is the service's completion bound as the last
	// describe reported it, in nanoseconds; 0 is not yet known.
	serviceTimeout atomic.Int64
	// farTimeout is the far lane's bound (ADR-0410 §SD5), the same way.
	farTimeout atomic.Int64
	// transcribeTimeout is its transcription bound, the same way.
	transcribeTimeout atomic.Int64
}

// ReplyMargin is how much longer than the service's completion bound a
// client waits by default: the time a timed-out completion's reply takes
// to arrive, so the caller gets the service's account (a timeout with its
// call id) rather than a bare bus timeout.
const ReplyMargin = 5 * time.Second

// deferred: ADR-0396 §9 makes a request/reply client free functions taking
// ctx and app.BusI first, with one capability helper per capability; this
// client type stays until the package is tiered Stable.

// NewClient wraps bus.
func NewClient(bus app.BusI) (inst *Client) {
	inst = &Client{bus: bus}
	return
}

// Description is what the host offers (ADR-0254 §SD1): whether a model is
// configured at all, which one, where it is, and whether that place is
// this box. An app renders its model surface only when Configured and
// shows EndpointHost beside the gesture.
type Description struct {
	Configured   bool
	Model        string
	EndpointHost string
	// Local says the sensitivity wall (§SD3) admits confined content to the
	// endpoint: it is loopback, or a host the deployment trusts.
	Local bool
	// Trusted says Local holds only because BOXER_LLM_TRUSTED_HOSTS lists
	// the endpoint's host.
	Trusted bool
	// MaxTokens is the host's ceiling when a request names none.
	MaxTokens int32
	// ContextTokens is the model's context size — what a whole request,
	// prompt and answer, has to fit — and 0 when the host does not know
	// it. ContextSource says where it came from: BOXER_LLM_CONTEXT_TOKENS,
	// or "endpoint: <field>" for the field of the endpoint's model list it
	// was read from.
	ContextTokens int32
	ContextSource string
	// Reason says why nothing is configured.
	Reason string
	// Timeout is the service's bound on one completion
	// (BOXER_LLM_TIMEOUT); 0 from a service that does not report it.
	Timeout time.Duration
	// Transcription is the transcription route (ADR-0383 §SD2), offered
	// apart from the chat model: either may be configured without the
	// other.
	Transcription TranscriptionDescription
	// Lanes are the lanes, near first (ADR-0410 §SD5); the fields above
	// are the near lane's, for readers of the shape before lanes.
	Lanes []LaneDescription
}

// AllLocal reports whether every configured chat model lane is local/trusted
// (so confined content cannot reach a remote lane via an agent data handle).
func (inst Description) AllLocal() bool {
	if !inst.Configured || !inst.Local {
		return false
	}
	for _, l := range inst.Lanes {
		if l.Configured && !l.Local {
			return false
		}
	}
	return true
}

// Request is one completion as a Go value: the caller's declaration of
// purpose and sensitivity, and the completion request minus the model
// (the host's) and the endpoint (the host's).
type Request struct {
	// Purpose names why, for the audit row and the call table — the
	// prompt slug, the pane, the transformation.
	Purpose string
	// OnBehalfOf is set when the completion is work an agent's call
	// started: the service then refuses it unless the task's grant lists
	// the model service (ADR-0269 §SD6). Carry OperationCall.OnBehalfOf
	// here; a coordinator's own turns carry none.
	OnBehalfOf *app.OnBehalfOf
	// Sensitivity is what the content was composed from (ADR-0145 §SD3):
	// SensitivityConfined when any of it derives from a sealed dataset.
	// The caller's declaration; the service cannot see provenance.
	Sensitivity queryengine.SensitivityE
	// Tier is the content's TLP tier (ADR-0311 §SD1, as agentrun.TierE):
	// the caller's declaration, checked against the route's clearance at
	// the sensitivity wall (ADR-0312 §SD2). Zero is CLEAR; confined
	// content carries at least the deployment's confined tier whatever is
	// declared.
	Tier uint8
	// Profile names the harness profile the caller runs under and Route
	// the lane the call goes to (ADR-0410 §SD3: RouteNear, RouteFar, or
	// empty for near), both recorded on the call's row (ADR-0310 §SD4,
	// §SD7); a route that names no lane, or a lane the host does not
	// configure, is refused. Approval is
	// the key of the journal's approval entry when the content is above
	// the route's clearance and the person approved the exit (ADR-0312
	// §SD3); the service lets such a call through where its policy asks
	// the person, and records the key.
	Profile  string
	Route    string
	Approval string

	Messages       []openaichat.Message
	Temperature    *float32
	MaxTokens      int32
	Seed           *int64
	Stop           []string
	EnableThinking bool
	Tools          []openaichat.Tool
	ToolChoice     string
	ResponseFormat *openaichat.ResponseFormat
	// Extra holds provider-specific members merged verbatim into the
	// provider's request, as openaichat.CompletionRequest.Extra does:
	// llama.cpp sampler knobs such as dry_multiplier, or
	// chat_template_kwargs. A member the request already sets fails the
	// call, and so does a provider that rejects members it does not know.
	Extra map[string]any

	// Retain sends the request on runtime.llm.retain.complete (ADR-0264): the host
	// keeps the conversation where its BOXER_LLM_RETAIN ceiling is durable.
	// Needs [RetainCaps] beside [ClientCaps]; the bus refuses it otherwise.
	Retain bool
	// Conversation is the app's id for the conversation, required with
	// Retain and recorded on either subject (ADR-0277 §SD5). Turn is the
	// app's id for the turn — one message the person sent and all that
	// answering it took — and Round the call's place in the turn's tool
	// loop, from 0; Round is read only beside a Turn. ParentCallId is the
	// CallId of the reply this call continues, empty on the first; the host
	// then writes only the messages that are new.
	Conversation string
	Turn         string
	Round        uint32
	ParentCallId string
	// SideCall names a call that belongs to the conversation without
	// continuing its messages: a title, a classification, any prompt of
	// its own. Records keep Conversation; a server that keeps a
	// conversation's state under its name (DefaultSessionHeader) is told
	// Conversation/SideCall, so the call is not taken for the
	// conversation's own history and does not displace it. Empty for a
	// call that continues the conversation.
	SideCall string
	// Final says the name this call goes by (Conversation, or
	// Conversation/SideCall) is not used again: a server that keeps state
	// per name need not keep this one (ADR-0420 (proposed) §SD3). Set it
	// only on a call made exactly once under its name; a wrong Final costs
	// the next call under the name a full read.
	Final bool
	// Run is the journal run the call belongs to (ADR-0325 §SD5), the run
	// an approval key must name.
	Run uint64
	// Journal is the key of the request entry written before this call
	// (JournalKey); the service refuses a call whose key does not name one
	// that records this content (ADR-0357).
	Journal string
	// OmitFrom and OmitTo declare that the request leaves out messages
	// [OmitFrom, OmitTo) of the conversation — positions in the whole
	// conversation, not in Messages — to fit the model's context. Messages
	// is then the conversation with that range removed, followed by what is
	// new, and the host still keeps only what is new; an omission that does
	// not match keeps the whole request. OmitTo 0 declares none.
	OmitFrom int
	OmitTo   int
}

// Response is one completion's answer. Tool calls come back unexecuted
// (ADR-0254 §SD5): the caller runs them under its own grants and continues
// the conversation.
type Response struct {
	Content      string
	Reasoning    string
	FinishReason string
	ToolCalls    []openaichat.ToolCall
	InputTokens  int32
	OutputTokens int32
	// Incomplete marks a completion that hit the token ceiling with content
	// already produced — the client's own contract, kept: Content is what
	// there is, and err is nil.
	Incomplete bool
	Elapsed    time.Duration
	// CallId is the call's identity: the next turn's ParentCallId.
	CallId string
	// Retention says whether a retained request's messages were kept, and
	// RetentionReason why not (ADR-0264 §SD4).
	Retention       RetentionE
	RetentionReason string
	// CachedInputTokens and ReasoningTokens are the provider's breakdown of
	// the counts, absent when it reports none (ADR-0300 §SD2).
	CachedInputTokens option.Option[int32]
	ReasoningTokens   option.Option[int32]
	// Account is what the server said about its own work on the call
	// (ADR-0420 (proposed) §SD5): whether it held the conversation's
	// state, restored it or read the prompt again, how long the call
	// waited for its place, and how long reading and answering took. Zero
	// when the server said nothing, as hosted providers do.
	Account openaichat.ServerAccount
	// RereadTokens is how many tokens of the conversation's previous
	// prompt the server read again for this call though the request
	// continued that prompt: its state was given up, or the server could
	// not go back to it. ChangedTokens is the same for a request that did
	// not continue it, as after a compaction. They are the service's own
	// count, from the cached tokens the server reports (ADR-0420
	// (proposed) §SD5): absent for a name's first call, for a server that
	// reports none, and on a lane that sends no name.
	RereadTokens  option.Option[int64]
	ChangedTokens option.Option[int64]
	// Admission is how the metering rules decided the call — admitted,
	// clamped (MaxTokens lowered) or queued — Rule the rule that did, and
	// Queued how long the call waited for a slot (ADR-0300 §SD5).
	Admission string
	Rule      string
	Queued    time.Duration
	// Remaining is what each budget and rate rule on the call's accounts
	// leaves after it: what a loop reads to slow down before it is refused.
	Remaining []ration.Remaining
}

// RetentionE is the verdict on a request's text.
type RetentionE uint8

const (
	// RetentionNotAsked is a request sent on runtime.llm.complete.
	RetentionNotAsked RetentionE = 0
	// RetentionKept means the messages were flushed to boxer.facts before
	// the reply was sent.
	RetentionKept RetentionE = 1
	// RetentionNotKept carries the reason: the ceiling, no durable backend,
	// or a failed write.
	RetentionNotKept RetentionE = 2
)

// RefusedError is a reply the service declined: no model, a confined
// request against a remote endpoint, a malformed request. Provider
// failures are not refusals; they come back wrapped in the openaichat
// sentinel they correspond to so a caller's existing classification
// keeps working.
type RefusedError struct {
	Reason string
	// CallId names the refusal's row in the call record
	// (keelson('llm_calls')); empty for a request the service could not
	// read.
	CallId string
	// Refusal is set when a metering rule refused the call (ADR-0300
	// §SD5): RefusalWait for a rate or a full queue — RetryAfter says when
	// trying again may succeed — and RefusalStop for a spent budget or a
	// deny rule. Rule names the rule.
	Refusal    ration.RefusalE
	Rule       string
	RetryAfter time.Duration
	// ApprovalPath is set when the content is above the route's clearance
	// and the cell's policy names a path for the exit (ADR-0312 §SD3):
	// "person", the one path the route can verify today (the organisation
	// path denies until an approver outside the host is wired). Sink names
	// the edge, Tier the content's tier and Digest the request bytes the
	// route refused; a request resent, byte for byte, with Approval set to
	// the journal key of the approval entry goes through once.
	ApprovalPath string
	Sink         string
	Tier         string
	Digest       string
}

func (inst *RefusedError) Error() string { return "llm: refused: " + inst.Reason }

// NeedsApproval says the refusal is an exit the person may approve.
func (inst *RefusedError) NeedsApproval() bool { return inst.ApprovalPath == "person" }

// CallError is a provider failure: the call reached the endpoint and did
// not come back answered. Kind is the failure class as the service named
// it ("auth", "rate_limited", "server", …), Reason the provider's own
// account, CallId the call's row in the call record and Elapsed how long
// the provider took. It unwraps to the openaichat sentinel of its kind, so
// errors.Is classifies it as before.
type CallError struct {
	Kind    string
	Reason  string
	CallId  string
	Elapsed time.Duration
	// Reasoning is what the model reasoned before the call failed — on an
	// answer cut off at the ceiling, where its budget went.
	Reasoning string
	// FinishReason is how the provider ended a call that came back without
	// an answer, verbatim ("length", "content_filter"), and OutputTokens
	// what it had written by then; empty and zero where the call never
	// came back.
	FinishReason string
	OutputTokens int32
	sentinel     error
}

// SpeaksOfLane says the failure is one a lane's health counts against it
// (ADR-0428 §SD1), and not the request's or the caller's.
func (inst *CallError) SpeaksOfLane() bool {
	switch inst.Kind {
	case errKindServer, errKindTimeout, errKindOther, errKindAuth, errKindPayment, errKindModelNotFound:
		return true
	}
	return false
}

func (inst *CallError) Error() string {
	if inst.sentinel == nil {
		return "llm: " + inst.Reason
	}
	return "llm: " + inst.Reason + ": " + inst.sentinel.Error()
}

func (inst *CallError) Unwrap() error { return inst.sentinel }

// Unclassified says the service named no failure class for the call: the
// provider was not reached, or its reply broke off, in a way none of the
// named kinds covers.
func (inst *CallError) Unclassified() bool { return inst.Kind == errKindOther || inst.Kind == "" }

// RateLimited says the provider refused the call for its rate (HTTP 429).
func (inst *CallError) RateLimited() bool { return inst.Kind == errKindRateLimited }

// CallIdOf is the call id a failed Complete carries, "" when the failure
// never reached the service's call record (a bus timeout, a cancel before
// the reply).
func CallIdOf(err error) (id string) {
	var refused *RefusedError
	if errors.As(err, &refused) {
		return refused.CallId
	}
	var failed *CallError
	if errors.As(err, &failed) {
		return failed.CallId
	}
	return
}

// Describe asks what the host offers.
func (inst *Client) Describe(ctx context.Context) (d Description, err error) {
	if inst == nil || inst.bus == nil {
		return d, eh.Errorf("llm: client without a bus")
	}
	if err = ctx.Err(); err != nil {
		return d, eh.Errorf("llm: before request: %w", err)
	}
	raw, err := app.RequestWithin(ctx, inst.bus, inst.wait(ctx, 5*time.Second), SubjectDescribe, nil)
	if err != nil {
		return d, eh.Errorf("runtime.llm.describe request: %w", err)
	}
	w, err := decode[wireDescribe](raw)
	if err != nil {
		return
	}
	d = Description{Configured: w.Configured, Model: w.Model, EndpointHost: w.EndpointHost, Local: w.Local, Trusted: w.Trusted,
		MaxTokens: w.MaxTokens, ContextTokens: w.ContextTokens, ContextSource: w.ContextSource, Reason: w.Reason,
		Timeout: time.Duration(w.TimeoutNs), Lanes: lanesOfWire(w.Lanes)}
	d.Transcription = TranscriptionDescription{Configured: w.TranscribeConfigured, Model: w.TranscribeModel, DiarizeModel: w.TranscribeDiarizeModel,
		EndpointHost: w.TranscribeEndpointHost, Local: w.TranscribeLocal, Trusted: w.TranscribeTrusted, MaxBytes: w.TranscribeMaxBytes,
		Timeout: time.Duration(w.TranscribeTimeoutNs), Reason: w.TranscribeReason}
	if d.Timeout > 0 {
		inst.serviceTimeout.Store(int64(d.Timeout))
	}
	if far, ok := d.Lane(RouteFar); ok && far.Timeout > 0 {
		inst.farTimeout.Store(int64(far.Timeout))
	}
	if d.Transcription.Timeout > 0 {
		inst.transcribeTimeout.Store(int64(d.Transcription.Timeout))
	}
	return
}

// States asks the service for each lane's number of states and how many
// names beside conversation and what is below it are wanted there
// (ADR-0420 (proposed) §SD4). An app counts its own conversation's states
// itself: it knows of those it has started and not yet called under.
func (inst *Client) States(ctx context.Context, conversation string) (lanes []LaneStates, err error) {
	if inst == nil || inst.bus == nil {
		return nil, eh.Errorf("llm: client without a bus")
	}
	payload, err := encode(wireStatesRequest{V: wireVersion, Conversation: conversation})
	if err != nil {
		return
	}
	raw, err := app.RequestWithin(ctx, inst.bus, inst.wait(ctx, 5*time.Second), SubjectStates, payload)
	if err != nil {
		return nil, eh.Errorf("runtime.llm.states request: %w", err)
	}
	w, err := decode[wireStatesReply](raw)
	if err != nil {
		return
	}
	if !w.Ok {
		return nil, eb.Build().Str("reason", w.Reason).Errorf("llm: the service refused the states request: %w", ErrStatesRefused)
	}
	for _, l := range w.Lanes {
		lanes = append(lanes, LaneStates{Lane: l.Lane, States: l.States, Source: l.Source, Wanted: int(l.Wanted)})
	}
	return
}

// ErrStatesRefused is a states request the service declined.
var ErrStatesRefused = errors.New("llm: states request refused")

// Release tells the service this window has finished with names and what
// is below them: a sub-run that ended, a conversation whose window closes.
// The service forgets them and has the lane's next call, whichever window
// makes it, say so to a server that keeps state by name (ADR-0420
// (proposed) §SD3). A name this window never called under is ignored.
func (inst *Client) Release(names ...string) {
	if inst == nil || inst.bus == nil || len(names) == 0 {
		return
	}
	if payload, err := encode(wireRelease{V: wireVersion, Names: names}); err == nil {
		_ = inst.bus.Publish(SubjectRelease, payload)
	}
}

// Complete runs one completion. A refusal is a *RefusedError; a provider
// failure wraps the openaichat sentinel it maps to; a transport failure is
// neither. Cancelling ctx returns at once with its error and asks the
// service to stop the provider call (runtime.llm.cancel).
func (inst *Client) Complete(ctx context.Context, r Request) (res Response, err error) {
	return inst.complete(ctx, r, nil)
}

// CompleteStreaming is Complete with the answer's deltas handed to onDelta
// as the provider writes it (ADR-0286 §SD4), on a goroutine of the
// client's, in order and contiguous; onDelta is not called after it
// returns. The response is the reply, as Complete's: the deltas only show
// it coming. A bus without a private inbox ([app.BusInboxI]), a service
// or provider that does not stream, or a gap in the deltas means onDelta
// hears less or nothing, never something else.
func (inst *Client) CompleteStreaming(ctx context.Context, r Request, onDelta func(Delta)) (res Response, err error) {
	return inst.complete(ctx, r, onDelta)
}

func (inst *Client) complete(ctx context.Context, r Request, onDelta func(Delta)) (res Response, err error) {
	if inst == nil || inst.bus == nil {
		return res, eh.Errorf("llm: client without a bus")
	}
	if err = ctx.Err(); err != nil {
		return res, eh.Errorf("llm: before request: %w", err)
	}
	req := wireRequest{
		V: wireVersion, Purpose: r.Purpose, Sensitivity: uint8(r.Sensitivity), Tier: r.Tier, Profile: r.Profile, Route: r.Route, Approval: r.Approval,
		Messages: r.Messages, Temperature: r.Temperature, MaxTokens: r.MaxTokens, Seed: r.Seed, Stop: r.Stop,
		EnableThinking: r.EnableThinking, Tools: r.Tools, ToolChoice: r.ToolChoice, ResponseFormat: r.ResponseFormat,
		CancelKey: strconv.FormatUint(rand.Uint64(), 36),
	}
	if req.Extra, err = encodeExtra(r.Extra); err != nil {
		return res, err
	}
	if r.OnBehalfOf != nil {
		req.OnBehalfTask, req.OnBehalfEpoch, req.OnBehalfCall = r.OnBehalfOf.Task, r.OnBehalfOf.Epoch, r.OnBehalfOf.Call
	}
	req.Conversation, req.Turn, req.Round, req.ParentCallId, req.Run, req.Journal = r.Conversation, r.Turn, r.Round, r.ParentCallId, r.Run, r.Journal
	req.SideCall, req.Final = r.SideCall, r.Final
	req.OmitFrom, req.OmitTo = uint32(max(r.OmitFrom, 0)), uint32(max(r.OmitTo, 0))
	subject := SubjectComplete
	if r.Retain {
		subject = SubjectRetainComplete
	}
	if deadline, ok := ctx.Deadline(); ok {
		req.DeadlineUnixNanos = deadline.UnixNano()
	}
	var receiver *deltaReceiver
	if ib, ok := inst.bus.(app.BusInboxI); ok && onDelta != nil {
		receiver = newDeltaReceiver(req.CancelKey, onDelta)
		inbox, unsubscribe, ierr := ib.SubscribeInbox(receiver.handle)
		if ierr != nil {
			// No inbox, no stream: the call goes ahead plain.
			receiver.finish(false)
			receiver = nil
		} else {
			req.StreamInbox = inbox
			defer func() {
				unsubscribe()
				receiver.finish(err == nil)
			}()
		}
	}
	payload, err := encode(req)
	if err != nil {
		return
	}
	raw, err := inst.request(ctx, subject, payload, req.CancelKey, inst.completionWait(ctx, req.Route))
	if err != nil {
		return res, eb.Build().Str("purpose", r.Purpose).Errorf("runtime.llm.complete request: %w", err)
	}
	w, err := decode[wireReply](raw)
	if err != nil {
		return
	}
	if !w.Ok {
		return res, failureOf(w)
	}
	res = Response{
		Content: w.Content, Reasoning: w.Reasoning, FinishReason: w.FinishReason, ToolCalls: w.ToolCalls,
		InputTokens: w.InputTokens, OutputTokens: w.OutputTokens, Incomplete: w.Incomplete,
		Elapsed: time.Duration(w.ElapsedNs), CallId: w.CallId,
		Retention: RetentionE(w.Retention), RetentionReason: w.RetentionReason,
		Admission: w.Admission, Rule: w.Rule, Queued: time.Duration(w.QueuedNs), Remaining: remainingOfWire(w.Remaining),
	}
	if w.CachedInputTokens != nil {
		res.CachedInputTokens = option.Some(*w.CachedInputTokens)
	}
	if w.ReasoningTokens != nil {
		res.ReasoningTokens = option.Some(*w.ReasoningTokens)
	}
	res.Account = accountOfWire(w.Account)
	res.RereadTokens, res.ChangedTokens = optOf(w.RereadTokens), optOf(w.ChangedTokens)
	return
}

// request sends payload and waits for the reply or for ctx, whichever
// comes first. On cancellation it publishes runtime.llm.cancel with key so the
// service stops the provider call rather than finishing it for no one;
// the abandoned request's goroutine ends when the reply or its wait does.
func (inst *Client) request(ctx context.Context, subject string, payload []byte, key string, callWait time.Duration) (raw []byte, err error) {
	type result struct {
		raw []byte
		err error
	}
	done := make(chan result, 1)
	wait := inst.wait(ctx, callWait)
	go func() {
		r, e := app.RequestWithin(ctx, inst.bus, wait, subject, payload)
		done <- result{raw: r, err: e}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			// The wait ran out, or the bus failed: no one will read the
			// answer, so the provider call should not run on for it.
			inst.cancel(key)
		}
		return r.raw, r.err
	case <-ctx.Done():
		inst.cancel(key)
		return nil, eh.Errorf("llm: waiting for the reply: %w", ctx.Err())
	}
}

// cancel asks the service to stop the completion that carried key. An
// unknown key is ignored there, so a call already answered is unharmed.
func (inst *Client) cancel(key string) {
	if cancelPayload, err := encode(wireCancel{V: wireVersion, Key: key}); err == nil {
		_ = inst.bus.Publish(SubjectCancel, cancelPayload)
	}
}

// completionWait is the default wait for a completion: the service's
// bound plus ReplyMargin. The bound is learned once from runtime.llm.describe;
// a client that cannot ask falls back to DefaultTimeout.
func (inst *Client) completionWait(ctx context.Context, route string) (d time.Duration) {
	if inst.Timeout > 0 {
		return inst.Timeout
	}
	held := &inst.serviceTimeout
	if route == RouteFar {
		held = &inst.farTimeout
	}
	st := time.Duration(held.Load())
	if st <= 0 {
		if desc, err := inst.Describe(ctx); err == nil {
			st = desc.Timeout
			if l, ok := desc.Lane(route); ok && route != "" {
				st = l.Timeout
			}
		}
	}
	if st <= 0 {
		st = DefaultTimeout
	}
	return st + ReplyMargin
}

// wait is the request wait: Timeout, else fallback, shortened to the
// context's deadline.
func (inst *Client) wait(ctx context.Context, fallback time.Duration) (d time.Duration) {
	d = inst.Timeout
	if d <= 0 {
		d = fallback
	}
	if deadline, ok := ctx.Deadline(); ok {
		if until := time.Until(deadline); until < d {
			d = until
		}
	}
	return
}

// failureOf maps a failed reply back onto an error a caller can classify.
func failureOf(w wireReply) (err error) {
	var sentinel error
	switch w.ErrorKind {
	case errKindRefused, "":
		return &RefusedError{Reason: w.Reason, CallId: w.CallId, Refusal: ration.ParseRefusal(w.Refusal), Rule: w.Rule,
			RetryAfter: time.Duration(w.RetryAfterNs), ApprovalPath: w.ApprovalPath, Sink: w.Sink, Tier: w.Tier, Digest: w.Digest}
	case errKindAuth:
		sentinel = openaichat.ErrAuth
	case errKindModelNotFound:
		sentinel = openaichat.ErrModelNotFound
	case errKindRateLimited:
		sentinel = openaichat.ErrRateLimited
	case errKindPayment:
		sentinel = openaichat.ErrPaymentRequired
	case errKindBadRequest:
		sentinel = openaichat.ErrBadRequest
	case errKindServer:
		sentinel = openaichat.ErrServer
	case errKindTimeout:
		sentinel = context.DeadlineExceeded
	case errKindCancelled:
		sentinel = context.Canceled
	case errKindIncomplete:
		sentinel = openaichat.ErrIncompleteCompletion
	}
	// The reason is the provider's own account — a status and its message —
	// so it stays in the text, where a caller showing the error reads it.
	return &CallError{Kind: w.ErrorKind, Reason: w.Reason, CallId: w.CallId, Elapsed: time.Duration(w.ElapsedNs), Reasoning: w.Reasoning,
		FinishReason: w.FinishReason, OutputTokens: w.OutputTokens, sentinel: sentinel}
}

// kindOf is failureOf's inverse on the service side.
func kindOf(err error) (kind string) {
	switch {
	case errors.Is(err, openaichat.ErrAuth):
		return errKindAuth
	case errors.Is(err, openaichat.ErrModelNotFound):
		return errKindModelNotFound
	case errors.Is(err, openaichat.ErrRateLimited):
		return errKindRateLimited
	case errors.Is(err, openaichat.ErrPaymentRequired):
		return errKindPayment
	case errors.Is(err, openaichat.ErrBadRequest):
		return errKindBadRequest
	case errors.Is(err, openaichat.ErrServer):
		return errKindServer
	case errors.Is(err, context.DeadlineExceeded):
		return errKindTimeout
	case errors.Is(err, context.Canceled):
		return errKindCancelled
	case errors.Is(err, openaichat.ErrIncompleteCompletion):
		return errKindIncomplete
	default:
		return errKindOther
	}
}
