package llm

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/cell"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/ration"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/tokenmeter"
	"github.com/stergiotis/boxer/public/keelson/runtime/queryengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/llm/openaichat"
	"github.com/stergiotis/boxer/public/net/loopback"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Config is the host's model service (ADR-0254 §SD2): its top-level
// provider fields are the near lane, Far the far lane (ADR-0410
// (proposed)), and the rest is host-wide.
type Config struct {
	// Endpoint is the OpenAI-compatible base URL; empty means no model.
	Endpoint string
	// Model is the model id; empty means no model.
	Model  string
	ApiKey string
	// MaxTokens is the ceiling when a request names none.
	MaxTokens int32
	// ReasoningEffort is sent as reasoning_effort on every call whose
	// request does not set that member in its Extra; empty sends none.
	ReasoningEffort string
	// SummaryReasoningTokens is the near lane's reasoning allowance for a
	// summary (LaneConfig.SummaryReasoningTokens).
	SummaryReasoningTokens int32
	// ContextTokens is the model's context size as the deployment states
	// it; zero asks the endpoint's model list once (ProbeContextTokens),
	// unless Client replaces the endpoint or Route declares one.
	ContextTokens int32
	// Route is the endpoint's declared capabilities (ADR-0310 §SD4); the
	// zero value is the client's unconditional behaviour, and a route that
	// declares no context size leaves the probe as the fallback.
	Route openaichat.Route
	// Timeout bounds one completion on the service side.
	Timeout time.Duration
	// SessionHeader names the header the near lane names a conversation
	// with (LaneConfig.SessionHeader).
	SessionHeader string
	// SessionPrefix is the host's label, the first segment of every name
	// either lane sends (ADR-0420 §SD2); empty sends the conversation's
	// name alone.
	SessionPrefix string
	// Streams is how many calls the near lane carries at once (ADR-0410
	// §SD12); zero sets no limit.
	Streams int32
	// States is how many conversations' states the near lane's server
	// keeps at once (ADR-0420 §SD1); zero is unknown.
	States int32
	// TrustedHosts are endpoint hosts treated like loopback by the
	// sensitivity wall; matched case-insensitively against the endpoint's
	// host name, without port.
	TrustedHosts []string
	// Retain is the ceiling on keeping text (ADR-0264 §SD1): ring keeps
	// prompt and completion on the in-process records, durable also keeps
	// the messages of retained requests on boxer.facts. Empty is off.
	Retain RetainE
	// KeepCalls bounds the in-process call record; zero is
	// DefaultKeepCalls.
	KeepCalls int
	// Client, when set, replaces the client the service would build from
	// Endpoint and ApiKey — a test's fake. Endpoint and Model still say
	// whether a model is configured.
	Client openaichat.ClientI
	// Trail is the host's audit trail (ADR-0277): every call and each of its
	// new messages lands there as a row, beside the in-process record. Nil,
	// or a recorder without a backend, keeps the record alone — the
	// in-memory host's case.
	Trail *trail.Recorder
	// Moderators are the app ids that may use runtime.llm.ration.* (ADR-0300 §SD7).
	Moderators []string
	// Unruled decides calls when the ledger could not be rebuilt from the
	// trail; empty is allow.
	Unruled UnruledE
	// Ledger, when set, replaces the ledger the service would build — a
	// test's, with its own clock.
	Ledger *ration.Ledger
	// Cell is the deployment's declared boundary (ADR-0307 §SD1): the
	// route's clearance and the tier confined content carries at the
	// sensitivity wall (ADR-0312 §SD2). Nil is cell.Defaults, the
	// compile-date walls in tiers.
	Cell *cell.Declaration
	// Approvals verifies the approval key of a resent exit against the
	// run journal (ADR-0312 §SD3). Nil refuses every approved exit.
	Approvals ApprovalCheckerI
	// Journal verifies the request entry a call names (ADR-0357). Nil
	// refuses every completion; a test of what lies behind the check names
	// AcceptAnyJournal.
	Journal JournalCheckerI
	// Transcribe is the transcription route (ADR-0383 §SD2), configured
	// apart from the chat route; the zero value offers none.
	Transcribe TranscribeConfig
	// Far is the far lane (ADR-0410 §SD2); the zero value is a host with
	// the near lane alone.
	Far LaneConfig
}

// ConfigFromEnv resolves the config from the ADR-0009 registry.
func ConfigFromEnv() (cfg Config) {
	cfg = Config{
		Endpoint: Endpoint.Get(), Model: Model.Get(), ApiKey: ApiKey.Get(),
		MaxTokens: int32(MaxTokens.Get()), ReasoningEffort: ReasoningEffort.Get(), SummaryReasoningTokens: tokensOf(SummaryReasoning.Get()), ContextTokens: int32(ContextTokens.Get()), Route: openaichat.Route{ReasoningReplay: reasoningReplayOf(ReasoningReplay.Get())}, Timeout: Timeout.Get(), Streams: streamsOf(Streams.Get()), States: streamsOf(States.Get()), SessionHeader: SessionHeader.Get(), SessionPrefix: SessionPrefix.Get(), Retain: RetainE(Retain.Get()),
		TrustedHosts: ParseTrustedHosts(TrustedHosts.Get()),
		Moderators:   ParseTrustedHosts(Moderators.Get()), Unruled: UnruledE(Unruled.Get()),
		Transcribe: TranscribeConfigFromEnv(), Far: FarConfigFromEnv(),
	}
	decl := cell.FromEnv(cfg.TrustedHosts)
	cfg.Cell = &decl
	return
}

// cellOf is the service's declaration: the config's, or the defaults, with
// the route's host and locality filled in.
func (inst *Service) cellOf() (d cell.Declaration) {
	d = cell.Defaults()
	if inst.cfg.Cell != nil {
		d = *inst.cfg.Cell
	}
	if d.TrustedHosts == nil {
		d.TrustedHosts = inst.cfg.TrustedHosts
	}
	if inst.near.cfg.Configured() {
		d.ModelHost, d.ModelLocal = inst.near.exit.host, inst.near.exit.local
	}
	if inst.far.cfg.Configured() {
		d.FarHost, d.FarLocal = inst.far.exit.host, inst.far.exit.local
	}
	d.TranscribeHost, d.TranscribeLocal = inst.speech.host, inst.speech.local
	return
}

// Cell is the declaration the service enforces, with its route filled in,
// for keelson('sinks').
func (inst *Service) Cell() cell.Declaration { return inst.cellOf() }

// ParseTrustedHosts splits TrustedHosts' value, and Moderators'.
func ParseTrustedHosts(s string) (hosts []string) {
	for _, h := range strings.Split(s, ",") {
		if h = strings.TrimSpace(h); h != "" {
			hosts = append(hosts, h)
		}
	}
	return
}

// Configured says a model is offered: endpoint AND model, neither with a
// default.
func (inst Config) Configured() (yes bool) { return inst.Endpoint != "" && inst.Model != "" }

// DefaultKeepCalls bounds the in-process call record.
const DefaultKeepCalls = 1000

// Service answers `llm.<verb>`. Without a configured model it still
// subscribes and answers describe with the reason and complete with a
// refusal, so a consumer is told rather than left to a timeout.
type Service struct {
	// delegation checks agent-caused completions (ADR-0269 §SD6); set once
	// the host's dispatcher runs.
	delegation atomic.Pointer[delegationRef]
	// windows orders the queue (ADR-0300 §SD6) and asker puts a
	// moderator's questions to the person (§SD9); both set once the host's
	// window host runs.
	windows atomic.Pointer[windowsRef]
	asker   atomic.Pointer[askerRef]
	// ledger meters and admits every call (ADR-0300 §SD3–§SD5).
	ledger *ration.Ledger
	cfg    Config
	// near and far are the lanes (ADR-0410); never nil, configured or not.
	near *lane
	far  *lane
	// transcriber, speech and speechLane are the transcription route's client,
	// place and health tracker (ADR-0383 §SD2); nil and zero when none is
	// configured.
	transcriber openaichat.TranscriberI
	speech      exitRoute
	speechLane  *lane
	// transcribeBroken is why a configured transcription route is not
	// offered; empty when it is.
	transcribeBroken string
	busClient        *inprocbus.Client
	unsubs           []func()
	log              zerolog.Logger
	// base parents every completion's context; Close cancels it, then
	// waits on inflight before it releases the clients the calls use.
	base       context.Context
	cancelBase context.CancelFunc
	inflight   sync.WaitGroup

	mu    sync.Mutex
	calls []CallRecord
	next  uint64
	// minted salts the call ids this process mints.
	minted uint64
	// closed refuses completions that arrive once Close has begun, so
	// inflight is never added to while Close waits on it.
	closed bool
	// running holds the cancel of each completion in flight, by its
	// sender's cancel key (runtime.llm.cancel).
	running map[cancelKey]*cancelEntry
	// seen remembers the calls whose rows landed, by call id, so a
	// continuing call writes only what is new (ADR-0264 §SD3); seenOrder
	// bounds it to KeepCalls. In-process: after a restart the first turn
	// of a conversation keeps its whole history again.
	seen      map[string]seen
	seenOrder []string
	// active holds each call between admission and its reply, by call id,
	// for runtime.llm.ration.cancel.
	active map[string]activeCall
	// moderatorTasks are the agent tasks each moderator's own calls were
	// charged to: rules on them hold the moderator too (ADR-0300 §SD7).
	moderatorTasks map[app.AppIdT]map[string]bool
	// pending holds the exits refused for the person's approval, by call
	// id, for ApprovalTTL (approval.go).
	pending *pendingExits
	// states is what each lane's server was sent a name for (ADR-0420
	// (proposed) §SD4).
	states           stateTable
	approvalsUnwired sync.Once
	journalUnwired   sync.Once
}

// NewService constructs and subscribes a Service. ctx is the service's
// lifetime: every call it makes runs under it, and ends when it does or at
// Close. The caller MUST invoke Close.
func NewService(ctx context.Context, bus *inprocbus.Inst, log zerolog.Logger, cfg Config) (s *Service, err error) {
	if bus == nil {
		err = eh.Errorf("llm: nil bus")
		return
	}
	if cfg.KeepCalls <= 0 {
		cfg.KeepCalls = DefaultKeepCalls
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	s = &Service{cfg: cfg, log: log.With().Str("app", string(ServiceAppId)).Logger(), seen: map[string]seen{}, running: map[cancelKey]*cancelEntry{},
		active: map[string]activeCall{}, moderatorTasks: map[app.AppIdT]map[string]bool{}, ledger: cfg.Ledger, pending: newPendingExits()}
	if s.ledger == nil {
		s.ledger = ration.NewLedger()
	}
	s.base, s.cancelBase = context.WithCancel(ctx)
	if rows, rerr := s.rebuildLedger(); rerr != nil {
		if cfg.Unruled == UnruledRefuse {
			s.ledger.SetRefuseAll("the usage ledger could not be rebuilt from boxer.facts and BOXER_LLM_RATION_UNRULED is refuse: " + rerr.Error())
			s.log.Error().Err(rerr).Msg("llm: the usage ledger could not be rebuilt; every model call is refused until restart")
		} else {
			s.log.Warn().Err(rerr).Msg("llm: the usage ledger could not be rebuilt; it counts from zero")
		}
	} else if rows > 0 {
		s.log.Info().Int("calls", rows).Msg("llm: the usage ledger was rebuilt from the trail")
	}
	if !isSessionSegment(cfg.SessionPrefix) {
		s.cancelBase()
		return nil, eb.Build().Str("prefix", cfg.SessionPrefix).Errorf("llm: the host's session prefix (BOXER_LLM_SESSION_PREFIX) is one segment of a name, without a slash, a comma, a space or a control character: %w", ErrSessionHeader)
	}
	if s.near, err = s.buildLane(RouteNear, cfg.Near()); err != nil {
		s.cancelBase()
		return nil, err
	}
	if s.far, err = s.buildLane(RouteFar, cfg.Far); err != nil {
		s.closeLanes()
		s.cancelBase()
		return nil, err
	}
	s.near.otherConfigured, s.far.otherConfigured = s.far.cfg.Configured(), s.near.cfg.Configured()
	if err = s.setStreams(); err != nil {
		s.closeLanes()
		s.cancelBase()
		return nil, err
	}
	if cfg.Transcribe.Timeout <= 0 {
		cfg.Transcribe.Timeout = DefaultTranscribeTimeout
	}
	if cfg.Transcribe.MaxBytes <= 0 {
		cfg.Transcribe.MaxBytes = DefaultTranscribeMaxBytes
	}
	s.cfg.Transcribe = cfg.Transcribe
	if tc := cfg.Transcribe; tc.Configured() {
		s.speech = exitRoute{endpoint: tc.Endpoint, host: EndpointHost(tc.Endpoint), local: isLocalEndpoint(tc.Endpoint)}
		s.speechLane = &lane{id: VerbTranscribe, cfg: LaneConfig{Endpoint: tc.Endpoint, Model: tc.Model, Timeout: tc.Timeout}, exit: s.speech}
		if !s.speech.local && isTrustedEndpoint(tc.Endpoint, cfg.TrustedHosts) {
			s.speech.local, s.speech.trusted = true, true
			s.speechLane.exit = s.speech
			s.log.Warn().Str("host", s.speech.host).
				Msg("llm: the transcription endpoint is not loopback but BOXER_LLM_TRUSTED_HOSTS lists it; confined recordings may be sent to it")
		}
		var terr error
		if s.transcriber, terr = newTranscriber(tc); terr != nil {
			// The chat route stands without it: describe says why.
			s.transcribeBroken = "the transcription route could not be built: " + terr.Error()
			s.log.Warn().Err(terr).Msg("llm: transcription route not offered")
		}
	}
	for _, l := range s.lanes() {
		s.startContext(l)
	}
	s.busClient = bus.NewClient(ServiceAppId, ServiceCaps())
	for _, pattern := range []string{SubjectAll, SubjectRetainAll, SubjectRationAll} {
		handler := s.handleRequest
		if pattern == SubjectRationAll {
			handler = s.handleRation
		}
		var unsub func()
		unsub, err = s.busClient.Subscribe(pattern, s.whileOpen(handler))
		if err != nil {
			s.Close()
			err = eb.Build().Str("pattern", pattern).Errorf("llm: subscribe: %w", err)
			return nil, err
		}
		s.unsubs = append(s.unsubs, unsub)
	}
	return
}

// whileOpen counts a handler's run as in flight, so that Close does not
// release the clients under one that is still replying: unsubscribing does
// not wait for a handler already running, and the bus runs a request's
// handler on a goroutine of its own. A message that arrives once Close has
// begun is dropped, as start drops a call.
func (inst *Service) whileOpen(handler app.MsgHandlerFunc) app.MsgHandlerFunc {
	return func(msg *app.Msg) {
		inst.mu.Lock()
		if inst.closed {
			inst.mu.Unlock()
			return
		}
		inst.inflight.Add(1)
		inst.mu.Unlock()
		defer inst.inflight.Done()
		handler(msg)
	}
}

// Close releases the subscription, cancels the completions in flight, waits
// for them and for the handlers still running, then releases the bus client
// and the provider client. Safe to call more than once.
func (inst *Service) Close() {
	for _, unsub := range inst.unsubs {
		unsub()
	}
	inst.unsubs = nil
	inst.mu.Lock()
	inst.closed = true
	inst.mu.Unlock()
	inst.cancelBase()
	inst.inflight.Wait()
	if inst.busClient != nil {
		if err := inst.busClient.Close(); err != nil {
			inst.log.Warn().Err(err).Msg("llm: closing the bus client")
		}
		inst.busClient = nil
	}
	inst.closeLanes()
	if inst.transcriber != nil {
		closeTranscriber(inst.transcriber)
		inst.transcriber = nil
	}
}

// Durable says the calls land on boxer.facts as well as in the record.
func (inst *Service) Durable() (yes bool) {
	return inst.cfg.Trail.Durable()
}

// Describe is the describe reply as a Go value, for the host's own use.
func (inst *Service) Describe() (d Description) {
	defer func() {
		d.Transcription = inst.describeTranscription()
		for _, l := range inst.lanes() {
			ld := l.describe()
			if ld.Configured {
				ld.Admits = admissionsOf(inst.cellOf(), l.exit)
			}
			d.Lanes = append(d.Lanes, ld)
		}
	}()
	n := inst.near.describe()
	if !n.Configured {
		d.Reason, d.Timeout = n.Reason, n.Timeout
		return
	}
	d = Description{Configured: true, Model: n.Model, EndpointHost: n.EndpointHost, Local: n.Local, Trusted: n.Trusted,
		MaxTokens: n.MaxTokens, Timeout: n.Timeout, ContextTokens: n.ContextTokens, ContextSource: n.ContextSource}
	return
}

func (inst *Service) handleRequest(msg *app.Msg) {
	switch msg.Subject {
	case SubjectCancel:
		inst.handleCancel(msg)
		return
	case SubjectRelease:
		inst.handleRelease(msg)
		return
	}
	if msg.Reply == "" {
		inst.log.Warn().Str("subject", msg.Subject).Msg("llm: request without reply, dropping")
		return
	}
	switch msg.Subject {
	case SubjectDescribe:
		d := inst.Describe()
		tr := d.Transcription
		inst.reply(msg.Reply, wireDescribe{Configured: d.Configured, Model: d.Model, EndpointHost: d.EndpointHost, Local: d.Local,
			Trusted: d.Trusted, MaxTokens: d.MaxTokens, ContextTokens: d.ContextTokens, ContextSource: d.ContextSource, Reason: d.Reason,
			TimeoutNs:            int64(d.Timeout),
			TranscribeConfigured: tr.Configured, TranscribeModel: tr.Model, TranscribeDiarizeModel: tr.DiarizeModel,
			TranscribeEndpointHost: tr.EndpointHost, TranscribeLocal: tr.Local, TranscribeTrusted: tr.Trusted,
			TranscribeMaxBytes: tr.MaxBytes, TranscribeTimeoutNs: int64(tr.Timeout), TranscribeReason: tr.Reason, Lanes: wireOfLanes(d.Lanes)})
	case SubjectComplete, SubjectRetainComplete:
		inst.startComplete(msg, msg.Subject == SubjectRetainComplete)
	case SubjectTranscribe:
		inst.start(msg, inst.handleTranscribe)
	case SubjectStates:
		q, err := decode[wireStatesRequest](msg.Payload)
		if err != nil {
			inst.reply(msg.Reply, wireStatesReply{Reason: "malformed request: " + err.Error()})
			return
		}
		inst.reply(msg.Reply, wireStatesReply{Ok: true, Lanes: wireOfLaneStates(inst.statesBeside(q.Conversation))})
	default:
		inst.reply(msg.Reply, wireReply{ErrorKind: errKindRefused, Reason: "unknown verb " + strings.TrimPrefix(msg.Subject, SubjectPrefix)})
	}
}

// startComplete answers off the requester's goroutine. The in-process bus
// runs a handler on the publisher's goroutine, so a completion answered
// inline would hold the requester for the whole provider call, and the
// requester's own wait (Client.Timeout, its context) would never take
// effect. msg is the bus's and is not retained, so it is copied first.
func (inst *Service) startComplete(msg *app.Msg, retained bool) {
	inst.start(msg, func(m *app.Msg) { inst.handleComplete(m, retained) })
}

// start answers a call off the requester's goroutine, for startComplete's
// reason.
func (inst *Service) start(msg *app.Msg, handle func(m *app.Msg)) {
	m := *msg
	m.Payload = bytes.Clone(msg.Payload)
	inst.mu.Lock()
	if inst.closed {
		inst.mu.Unlock()
		return
	}
	inst.inflight.Add(1)
	inst.mu.Unlock()
	go func() {
		defer inst.inflight.Done()
		handle(&m)
	}()
}

// cancelKey is a completion's cancel handle: the key the requester minted,
// scoped to the requester, so one app cannot stop another's call.
type cancelKey struct {
	sender   app.AppIdT
	instance uint64
	key      string
}

type cancelEntry struct {
	cancel context.CancelFunc
}

// handleCancel stops the completion the sender's key names. Unknown keys
// are ignored: the call may already have been answered.
func (inst *Service) handleCancel(msg *app.Msg) {
	c, err := decode[wireCancel](msg.Payload)
	if err != nil || c.Key == "" {
		return
	}
	inst.mu.Lock()
	entry := inst.running[cancelKey{sender: msg.Sender, instance: msg.SenderInstance, key: c.Key}]
	inst.mu.Unlock()
	if entry != nil && entry.cancel != nil {
		entry.cancel()
	}
}

// handleRelease forgets the names the sender says it has finished with,
// and has the lane's next call say so to the server (ADR-0420 (proposed)
// §SD3). Only names the sender's own window called under are released.
func (inst *Service) handleRelease(msg *app.Msg) {
	r, err := decode[wireRelease](msg.Payload)
	if err != nil || len(r.Names) == 0 {
		return
	}
	n := inst.states.release(r.Names, msg.Sender, msg.SenderInstance)
	inst.log.Debug().Str("sender", string(msg.Sender)).Int("asked", len(r.Names)).Int("released", n).Msg("llm: release")
}

func (inst *Service) handleComplete(msg *app.Msg, retained bool) {
	req, err := decode[wireRequest](msg.Payload)
	if err != nil {
		inst.refuse(msg, "malformed request: "+err.Error(), CallRecord{Verb: VerbComplete}, nil)
		return
	}
	var extra map[string]any
	if len(req.Extra) > 0 {
		if err = json.Unmarshal(req.Extra, &extra); err != nil {
			inst.refuse(msg, "malformed request: extra: "+err.Error(), CallRecord{Verb: VerbComplete}, nil)
			return
		}
	}
	l, laneRefusal := inst.laneOf(req.Route)
	rec := CallRecord{
		CallId: inst.mintCallId(), At: time.Now().UTC(), Sender: msg.Sender, SenderInstance: msg.SenderInstance,
		Purpose: req.Purpose, Sensitivity: queryengine.SensitivityE(req.Sensitivity),
		Messages: len(req.Messages), Tools: len(req.Tools),
		ToolsDigest:  toolsDigest(req.Tools),
		Conversation: req.Conversation, Turn: req.Turn, Round: int(req.Round), ParentCallId: req.ParentCallId,
		OmitFrom: int(req.OmitFrom), OmitTo: int(req.OmitTo), RetainAsked: retained,
		Profile: req.Profile, Route: req.Route, Tier: req.Tier, Verb: VerbComplete,
	}
	if l == nil {
		// A route that names no lane: nothing of a lane to record.
		inst.refuse(msg, laneRefusal, rec, &turn{conversation: req.Conversation, parent: req.ParentCallId, messages: req.Messages,
			omitFrom: int(req.OmitFrom), omitTo: int(req.OmitTo)})
		return
	}
	rec.Route, rec.Model, rec.EndpointHost = l.id, l.cfg.Model, l.exit.host
	// The call's messages reach the trail whether it is answered, refused or
	// fails (ADR-0277 §SD3); a retained request adds their text (ADR-0264).
	t := &turn{conversation: req.Conversation, parent: req.ParentCallId, messages: req.Messages,
		omitFrom: int(req.OmitFrom), omitTo: int(req.OmitTo)}
	if retained && req.Conversation == "" {
		inst.refuse(msg, "a retained request names its conversation", rec, t)
		return
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = l.cfg.MaxTokens
	}
	rec.MaxTokens = maxTokens
	creq := openaichat.CompletionRequest{
		ModelId: l.cfg.Model, Messages: req.Messages, Temperature: req.Temperature, MaxTokens: maxTokens,
		Seed: req.Seed, Stop: req.Stop, EnableThinking: req.EnableThinking, Tools: req.Tools,
		ToolChoice: req.ToolChoice, ResponseFormat: req.ResponseFormat, Extra: extra,
	}
	// The host's reasoning level, unless the request sets its own through
	// the extra: both would put the member on the wire twice, which the
	// encoder refuses.
	if _, own := extra["reasoning_effort"]; !own {
		creq.ReasoningEffort = l.cfg.ReasoningEffort
	}
	creq.Headers = sessionHeaders(l.exit, inst.cfg.SessionPrefix, req)
	// The prompt's size is the request body as the route sends it: the
	// messages and their images, the tool schemas, the arguments of earlier
	// tool calls, the response format and the provider-specific extra. It
	// is what the exit budget reserves (ADR-0312 §SD5), what the canaries
	// read (§SD6) and what an approval binds to (§SD3).
	body, berr := encodeRequest(l.cfg.Route, creq)
	if berr != nil {
		inst.refuse(msg, "malformed request: "+berr.Error(), rec, t)
		return
	}
	rec.PromptBytes = len(body)
	if inst.cfg.Retain.atLeast(RetainRing) {
		rec.Prompt = joinMessages(req.Messages)
	}
	if laneRefusal != "" {
		inst.refuse(msg, laneRefusal, rec, t)
		return
	}
	if len(req.Messages) == 0 {
		inst.refuse(msg, "the request carries no messages", rec, t)
		return
	}
	p := inst.gate(msg, gateIn{
		route: l.exit, lane: l.id, run: req.Run, journalKey: req.Journal, approval: req.Approval,
		digestOf:     func() (string, error) { return req.content().digest() },
		onBehalfTask: req.OnBehalfTask, onBehalfEpoch: req.OnBehalfEpoch, onBehalfCall: req.OnBehalfCall,
		body: body, leaks: leakSurface(body, creq),
		cancelKey: req.CancelKey, deadline: req.DeadlineUnixNanos, timeout: l.cfg.Timeout,
		estimatedInput: tokenmeter.EstimateSent(req.Messages, l.cfg.Route.ReasoningReplay == openaichat.ReasoningReplayAll) + tokenmeter.EstimateTools(req.Tools), maxOutput: int64(maxTokens),
		admitted: func(d ration.Decision) {
			if d.MaxOutput > 0 && (maxTokens <= 0 || d.MaxOutput < int64(maxTokens)) {
				maxTokens = int32(d.MaxOutput)
				rec.MaxTokens, creq.MaxTokens = maxTokens, maxTokens
			}
		},
	}, &rec, t)
	if p == nil {
		return
	}
	defer p.close()
	decision, chain, class := p.decision, p.chain, p.class
	// A call the lane's server is told the name of is counted in the
	// lane's states, and carries the names the host has finished with
	// there since the lane's last call (ADR-0420 (proposed) §SD3, §SD4).
	// Only now: a call that admission refused was never sent.
	stateName, named := sessionName(req.Conversation, req.SideCall), creq.Headers != nil
	var released []string
	if named {
		released = inst.states.begin(l.id, stateName, req.Final, msg.Sender, msg.SenderInstance, time.Now())
		addReleased(creq.Headers, l.exit, inst.cfg.SessionPrefix, released)
	}
	started := time.Now()
	resp, cerr := inst.completeMaybeStreamed(p.ctx, l.client, creq, req, msg)
	rec.Elapsed = time.Since(started)
	inst.noteHealth(l, cerr, rec.Elapsed, p.ctx.Err())
	var again readAgain
	if named {
		// A call that failed without a usage may not have reached the
		// server, so what it carried is carried again.
		answered := cerr == nil || resp.InputTokens > 0
		if !answered {
			inst.states.requeue(l.id, released)
		}
		again = inst.states.end(l.id, stateName, req.Final, answered, int64(resp.InputTokens), resp.CachedInputTokens,
			messageHashes(req.Messages), rec.ToolsDigest, time.Now())
		if again.Known {
			rec.RereadTokens, rec.ChangedTokens = option.Some(again.Reread), option.Some(again.Changed)
		}
	}
	rec.InputTokens, rec.OutputTokens = resp.InputTokens, resp.OutputTokens
	rec.CachedInputTokens, rec.ReasoningTokens = resp.CachedInputTokens, resp.ReasoningTokens
	used := usageOf(resp, rec.Elapsed)
	p.settle(used)
	rec.CompletionBytes = len(resp.Content)
	rec.ToolCalls = len(resp.ToolCalls)
	rec.FinishReason = resp.FinishReason
	rec.ProviderId, rec.ReportedModel = resp.Id, resp.Model
	rec.Account = resp.Account
	if inst.cfg.Retain.atLeast(RetainRing) {
		rec.Completion = resp.Content
	}
	rep := wireReply{
		Ok: true, Content: resp.Content, Reasoning: resp.Reasoning, FinishReason: resp.FinishReason, ToolCalls: resp.ToolCalls,
		InputTokens: resp.InputTokens, OutputTokens: resp.OutputTokens, ElapsedNs: int64(rec.Elapsed), CallId: rec.CallId,
		Admission: decision.Outcome.String(), Rule: decision.Rule, QueuedNs: int64(decision.Queued),
		Remaining: wireOfRemaining(decision.Remaining),
	}
	if resp.CachedInputTokens.Has {
		rep.CachedInputTokens = &resp.CachedInputTokens.Val
	}
	if resp.ReasoningTokens.Has {
		rep.ReasoningTokens = &resp.ReasoningTokens.Val
	}
	rep.Account = wireOfAccount(resp.Account)
	if again.Known {
		rep.RereadTokens, rep.ChangedTokens = &again.Reread, &again.Changed
	}
	if cerr != nil {
		if errors.Is(cerr, openaichat.ErrIncompleteCompletion) && resp.Content != "" {
			// A truncated completion still carries its content (the
			// client's documented contract): hand it over marked rather
			// than losing work the provider already did.
			rep.Incomplete, rec.Incomplete = true, true
		} else {
			rep.Ok, rep.Reason, rep.ErrorKind = false, cerr.Error(), kindOf(cerr)
			if errors.Is(cerr, openaichat.ErrIncompleteCompletion) {
				// Truncated with nothing to hand over: incomplete, and
				// failed — the row's Error says so.
				rep.Reason, rec.Incomplete = incompleteReason(resp, maxTokens), true
			}
			rec.Error = rep.Reason
		}
	}
	if rep.Ok {
		// The reply as the app will echo it back: what the next turn's
		// prefix is hashed against.
		t.reply = option.Some(openaichat.Message{Role: openaichat.ChatRoleAssistant, Content: resp.Content, ToolCalls: resp.ToolCalls})
		t.reasoning = resp.Reasoning
	}
	rep.Retention, rep.RetentionReason = inst.record(context.WithoutCancel(msg.Context()), rec, t)
	inst.publishCall(rec, chain, class, decision, used)
	lg := inst.log.Debug()
	if !rep.Ok {
		lg = inst.log.Warn()
	}
	lg.Str("sender", string(msg.Sender)).Str("purpose", req.Purpose).Bool("ok", rep.Ok).Str("reason", rep.Reason).
		Int32("in", resp.InputTokens).Int32("out", resp.OutputTokens).Dur("elapsed", rec.Elapsed).Msg("llm: complete")
	p.close()
	inst.reply(msg.Reply, rep)
}

// completeMaybeStreamed is the provider call. A request naming an inbox
// its sender holds, to a provider that streams, has the answer's deltas
// published there as it is written (ADR-0286 §SD2); the stream is closed
// before this returns, so the reply comes after the last delta. A
// cancelled or expired call's waiting text is dropped. Anything else is
// the plain call.
func (inst *Service) completeMaybeStreamed(ctx context.Context, client openaichat.ClientI, creq openaichat.CompletionRequest, req wireRequest, msg *app.Msg) (resp openaichat.CompletionResponse, err error) {
	sc, ok := client.(openaichat.StreamingClientI)
	if !ok || req.StreamInbox == "" {
		return client.Complete(ctx, creq)
	}
	if rc, hasRoute := client.(interface{ Route() openaichat.Route }); hasRoute && rc.Route().DisableStreaming {
		return client.Complete(ctx, creq)
	}
	if !inst.busClient.InboxHeldBy(req.StreamInbox, msg.Sender, msg.SenderInstance) {
		inst.log.Warn().Str("sender", string(msg.Sender)).Str("inbox", req.StreamInbox).Msg("llm: stream inbox not the sender's; answering without deltas")
		return client.Complete(ctx, creq)
	}
	st := newDeltaStream(req.CancelKey, func(payload []byte) error {
		return inst.busClient.Publish(req.StreamInbox, payload)
	})
	resp, err = sc.CompleteStream(ctx, creq, st.add)
	st.close(ctx.Err() == nil)
	return
}

// refuse answers with the reason and records the refusal: a refused call
// is a call the table should show, and a retained turn's messages are kept
// with it (ADR-0264 §SD4).
func (inst *Service) refuse(msg *app.Msg, reason string, rec CallRecord, t *turn) {
	inst.refuseWith(msg, reason, rec, t, wireReply{}, "llm: refused")
}

// refuseForApproval is refuse for an exit above the route's clearance
// that the named path may approve: the reply says so, typed.
func (inst *Service) refuseForApproval(msg *app.Msg, reason string, path string, sink string, tier string, digest string, rec CallRecord, t *turn) {
	inst.refuseWith(msg, reason, rec, t, wireReply{ApprovalPath: path, Sink: sink, Tier: tier, Digest: digest}, "llm: refused pending approval")
}

// refuseWith records the refusal and answers with rep, its reason, kind
// and call id filled in.
func (inst *Service) refuseWith(msg *app.Msg, reason string, rec CallRecord, t *turn, rep wireReply, logMsg string) {
	rec.Refused, rec.Error = true, reason
	if rec.At.IsZero() {
		rec.At, rec.Sender, rec.SenderInstance = time.Now().UTC(), msg.Sender, msg.SenderInstance
	}
	if rec.CallId == "" {
		rec.CallId = inst.mintCallId()
	}
	inst.record(context.WithoutCancel(msg.Context()), rec, t)
	inst.log.Warn().Str("sender", string(msg.Sender)).Str("purpose", rec.Purpose).Str("reason", reason).Str("path", rep.ApprovalPath).Msg(logMsg)
	inst.publishCall(rec, ration.Chain{App: string(rec.Sender), Instance: rec.SenderInstance, Purpose: rec.Purpose, Route: rec.Route, Task: rec.Task}, ration.ClassFocused, ration.Decision{Outcome: ration.OutcomeRefused, Reason: reason}, nil)
	rep.ErrorKind, rep.Reason, rep.CallId = errKindRefused, reason, rec.CallId
	inst.reply(msg.Reply, rep)
}

// refuseAdmission is refuse for a call the metering rules refused: the
// reply says whether to wait or stop, which rule, and when to retry.
func (inst *Service) refuseAdmission(msg *app.Msg, d ration.Decision, rec CallRecord, t *turn, chain ration.Chain, class ration.ClassE) {
	rec.Refused, rec.Error = true, d.Reason
	inst.record(context.WithoutCancel(msg.Context()), rec, t)
	inst.log.Info().Str("sender", string(msg.Sender)).Str("purpose", rec.Purpose).Str("rule", d.Rule).Str("refusal", d.Refusal.String()).
		Str("reason", d.Reason).Msg("llm: refused by a metering rule")
	inst.publishCall(rec, chain, class, d, nil)
	inst.reply(msg.Reply, wireReply{ErrorKind: errKindRefused, Reason: d.Reason, CallId: rec.CallId, Admission: d.Outcome.String(),
		Rule: d.Rule, Refusal: refusalName(d.Refusal), RetryAfterNs: int64(d.RetryAfter)})
}

func (inst *Service) reply(inbox string, v any) {
	payload, err := encode(v)
	if err != nil {
		inst.log.Error().Err(err).Msg("llm: encode reply")
		return
	}
	if err = inst.busClient.Publish(inbox, payload); err != nil {
		inst.log.Warn().Err(err).Str("inbox", inbox).Msg("llm: publish reply")
	}
}

// EndpointHost is the endpoint reduced to its host, for the visibility
// label an app shows beside the gesture: where text goes should be
// readable where it is sent from.
func EndpointHost(endpoint string) (host string) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return endpoint
	}
	return u.Host
}

// isLocalEndpoint says the endpoint's host is loopback, by loopback.IsHost.
func isLocalEndpoint(endpoint string) (yes bool) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	return loopback.IsHost(u.Hostname())
}

// isTrustedEndpoint says the endpoint's host is one the deployment lists in
// TrustedHosts.
func isTrustedEndpoint(endpoint string, trusted []string) (yes bool) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return false
	}
	h := u.Hostname()
	for _, t := range trusted {
		if strings.EqualFold(strings.Trim(t, "[]"), h) {
			return true
		}
	}
	return false
}

func joinMessages(ms []openaichat.Message) (s string) {
	var b strings.Builder
	for i, m := range ms {
		if i > 0 {
			b.WriteString("\n---\n")
		}
		b.WriteString(m.Role.String())
		b.WriteString(": ")
		b.WriteString(m.Content)
	}
	return b.String()
}

// mintCallId is the call's identity: this process's run-scoped counter
// behind the answer instant, unique on the box the way a run id is, and
// the natural key of the facts row.
func (inst *Service) mintCallId() (id string) {
	inst.mu.Lock()
	inst.minted++
	n := inst.minted
	inst.mu.Unlock()
	return "llm-" + strconv.FormatInt(time.Now().UTC().UnixNano(), 36) + "-" + strconv.FormatUint(n, 36)
}

type delegationRef struct{ d app.DelegationI }

// DelegationDestination is how a grant names the model service.
const DelegationDestination = "llm"

// SetDelegation installs the check for agent-caused completions: the host's
// dispatcher (ADR-0269 §SD6). Until it is set, such completions are
// refused.
func (inst *Service) SetDelegation(d app.DelegationI) { inst.delegation.Store(&delegationRef{d: d}) }

// incompleteReason says why an answer the provider ended early has no text:
// how it ended, what it spent against the ceiling the call had, and whether
// the model spent it reasoning — what a person needs to tell a reasoning
// model's budget from a filter.
func incompleteReason(resp openaichat.CompletionResponse, maxTokens int32) (s string) {
	s = "the provider ended the answer early (finish_reason " + strconv.Quote(resp.FinishReason) + ") after " +
		strconv.FormatInt(int64(resp.OutputTokens), 10) + " output tokens"
	if maxTokens > 0 {
		s += " of the call's ceiling of " + strconv.FormatInt(int64(maxTokens), 10) + " (BOXER_LLM_MAXTOKENS when the request names none)"
	}
	s += ", with no answer text"
	if resp.Reasoning != "" {
		s += "; the model spent them reasoning (" + strconv.Itoa(len(resp.Reasoning)) + " bytes of reasoning)"
	}
	return
}
