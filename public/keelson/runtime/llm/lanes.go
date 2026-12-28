package llm

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/llm/ration"
	"github.com/stergiotis/boxer/public/llm/openaichat"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Two lanes (ADR-0410 (proposed)): near and far, each a model route with the
// whole configuration surface a route needs. Config's top-level fields are
// the near lane, Config.Far the far one; Request.Route names the lane a call
// goes to, empty meaning near. A lane that is not configured is refused by
// name, never stood in for by the other.

// The lane ids, as Request.Route, the call row's route, the journal's
// request entry and the ration's route account spell them.
const (
	RouteNear = "near"
	RouteFar  = "far"
)

// The values of BOXER_LLM_REASONING_REPLAY and its far-lane twin.
const (
	ReasoningReplayAll  = "all"
	ReasoningReplayNone = "none"
)

// reasoningReplayOf is a variable's value as the route's member; anything
// but ReasoningReplayAll sends none.
func reasoningReplayOf(v string) openaichat.ReasoningReplayE {
	if v == ReasoningReplayAll {
		return openaichat.ReasoningReplayAll
	}
	return openaichat.ReasoningReplayNone
}

// ReasoningBudgetField is the request member that bounds a completion's reasoning in tokens: at the bound the
// server ends the reasoning and the model answers. It is no member of
// OpenAI's schema, so it is sent only to a lane whose deployment asked for
// it (LaneDescription.SummaryReasoningTokens).
const ReasoningBudgetField = "reasoning_budget_tokens"

// Routes lists the lane ids, near first.
var Routes = []string{RouteNear, RouteFar}

// LaneConfig is one lane's configuration: everything that describes a
// provider or a model. What is host-wide — trusted hosts, retain, the
// ledger, the trail, the checkers — stays on Config (ADR-0410 §SD1).
type LaneConfig struct {
	// Endpoint is the OpenAI-compatible base URL and Model the model id;
	// the lane is configured when both are set.
	Endpoint string
	Model    string
	ApiKey   string
	// MaxTokens is the ceiling when a request names none.
	MaxTokens int32
	// ReasoningEffort is sent as reasoning_effort on every call whose
	// request does not set that member in its Extra; empty sends none.
	ReasoningEffort string
	// SummaryReasoningTokens is what a summary's request may spend
	// reasoning beside its answer; zero is a lane that is asked for no
	// reasoning budget (LaneDescription.SummaryReasoningTokens).
	SummaryReasoningTokens int32
	// ContextTokens is the model's context size as the deployment states
	// it; zero asks the endpoint's model list once, unless Client replaces
	// the endpoint or Route declares one.
	ContextTokens int32
	// Route is the lane's declared capabilities (ADR-0310 §SD4). Its Id is
	// the lane's id whatever it is set to. A configuration read from the
	// environment replays reasoning unless the lane's variable says none
	// (ADR-0426 (proposed) §SD2); one built in code replays what its Route
	// says, by default none.
	Route openaichat.Route
	// Timeout bounds one completion on this lane; zero is DefaultTimeout.
	Timeout time.Duration
	// Streams is how many calls the lane carries at once (ADR-0410 §SD12);
	// zero sets no limit.
	Streams int32
	// States is how many conversations' states the lane's server keeps at
	// once (ADR-0420 (proposed) §SD1): a server that keeps what it has
	// read of a conversation under the conversation's name gives one of
	// them up when a call arrives under a name it holds none for. Zero
	// takes the number the server names on its model list (StatesField),
	// and leaves it unknown where the server names none. It limits
	// nothing in the service; an app reads it from the lane's description
	// to decide what it starts.
	States int32
	// SessionHeader names the header a completion names its conversation
	// with; empty is DefaultSessionHeader and SessionHeaderNone sends no
	// name.
	SessionHeader string
	// Client, when set, replaces the client the service would build — a
	// test's fake. Endpoint and Model still say whether the lane is
	// configured.
	Client openaichat.ClientI
}

// Configured says the lane offers a model: endpoint AND model.
func (inst LaneConfig) Configured() (yes bool) { return inst.Endpoint != "" && inst.Model != "" }

// Near is the near lane: Config's top-level fields.
func (inst Config) Near() (l LaneConfig) {
	return LaneConfig{Endpoint: inst.Endpoint, Model: inst.Model, ApiKey: inst.ApiKey, MaxTokens: inst.MaxTokens,
		ReasoningEffort: inst.ReasoningEffort, SummaryReasoningTokens: inst.SummaryReasoningTokens, ContextTokens: inst.ContextTokens, Route: inst.Route, Timeout: inst.Timeout, Streams: inst.Streams, States: inst.States, SessionHeader: inst.SessionHeader, Client: inst.Client}
}

// FarConfigFromEnv resolves the far lane from the ADR-0009 registry.
func FarConfigFromEnv() (l LaneConfig) {
	return LaneConfig{Endpoint: FarEndpoint.Get(), Model: FarModel.Get(), ApiKey: FarApiKey.Get(), MaxTokens: int32(FarMaxTokens.Get()),
		ReasoningEffort: FarReasoningEffort.Get(), SummaryReasoningTokens: tokensOf(FarSummaryReasoning.Get()), ContextTokens: int32(FarContextTokens.Get()), Route: openaichat.Route{ReasoningReplay: reasoningReplayOf(FarReasoningReplay.Get())}, Timeout: FarTimeout.Get(), Streams: streamsOf(FarStreams.Get()), States: streamsOf(FarStates.Get()), SessionHeader: FarSessionHeader.Get()}
}

// LaneVariables names the variables that configure the lane, for a
// refusal that says how to configure it.
func LaneVariables(id string) string {
	if id == RouteFar {
		return "BOXER_LLM_FAR_ENDPOINT and BOXER_LLM_FAR_MODEL"
	}
	return "BOXER_LLM_ENDPOINT and BOXER_LLM_MODEL"
}

// LaneDescription is one lane as runtime.llm.describe reports it.
type LaneDescription struct {
	Id           string
	Configured   bool
	Model        string
	EndpointHost string
	Local        bool
	Trusted      bool
	MaxTokens    int32
	// SummaryReasoningTokens is how many tokens the lane's model may reason
	// when it is asked for a summary. An app that asks for one adds it to
	// the answer's ceiling and sends it as ReasoningBudgetField in the
	// request's Extra; 0 is a lane whose server is sent no such member.
	SummaryReasoningTokens int32
	// ContextTokens is the lane's context size, 0 unknown, and
	// ContextSource where it came from.
	ContextTokens int32
	ContextSource string
	Timeout       time.Duration
	// Streams is how many calls the lane carries at once, 0 for no limit
	// (ADR-0410 §SD12).
	Streams int32
	// States is how many conversations' states the lane's server keeps at
	// once, 0 for unknown (ADR-0420 §SD1). It is reported only for a lane
	// that names conversations to its server. StatesSource says where the
	// number came from: the deployment's variable, or the server's own
	// word on its model list, which arrives a moment after the service
	// starts.
	States       int32
	StatesSource string
	// SessionHeader is the header the lane names a call's conversation
	// with, empty for a lane that sends no name (ADR-0420 §SD2, §SD7).
	SessionHeader string
	// Reason says why the lane is not configured.
	Reason string
	// Health is how the lane has been answering (ADR-0428
	// §SD1); unknown for a lane that is not configured.
	Health LaneHealth
	// Admits says what the lane's walls do with content of each tier
	// (ADR-0428 §SD3); empty for a lane that is not configured.
	Admits LaneAdmissions
}

// Lane is the description of the lane id names, false when the description
// lists no such lane.
func (inst Description) Lane(id string) (l LaneDescription, ok bool) {
	if id == "" {
		id = RouteNear
	}
	for _, d := range inst.Lanes {
		if d.Id == id {
			return d, true
		}
	}
	return
}

// AnyConfigured says some lane offers a model.
func (inst Description) AnyConfigured() bool {
	if inst.Configured {
		return true
	}
	for _, l := range inst.Lanes {
		if l.Configured {
			return true
		}
	}
	return false
}

// lane is one lane as the service holds it: its configuration, the client
// built from it, its place for the walls, and its context size.
type lane struct {
	id      string
	cfg     LaneConfig
	client  openaichat.ClientI
	exit    exitRoute
	context atomic.Pointer[contextSize]
	// states is the number of states the lane's server reported on its
	// model list, 0 when it said none or was not asked: the deployment's
	// own number comes first (ADR-0420 (proposed) §SD1).
	states atomic.Int32
	// health counts how the lane's calls end (ADR-0428 §SD1),
	// and relist asks its endpoint's model list while it is down; nil for
	// a scripted client, which has no endpoint to ask.
	health healthTrack
	relist func(ctx context.Context) (err error)
	// otherConfigured says the other lane is configured, for reason.
	otherConfigured bool
}

// reason says why the lane offers no model. A host that configures the far
// lane alone hears that the near lane is the one missing: the chat offers a
// model from the near lane (ADR-0410 §SD5), so without this it would look
// like a host with no model at all.
func (inst *lane) reason() string {
	if inst.id == RouteNear {
		if inst.otherConfigured {
			return "the far lane is configured and the near lane is not; set " + LaneVariables(RouteNear)
		}
		return "no model is configured on this host (" + LaneVariables(RouteNear) + ")"
	}
	return "the " + inst.id + " lane is not configured on this host (" + LaneVariables(inst.id) + ")"
}

// sendsNames says the lane's server is told the names of its calls.
func (inst *lane) sendsNames() bool { return inst.exit.local && inst.exit.sessionHeader != "" }

// describe is the lane's description.
func (inst *lane) describe() (d LaneDescription) {
	d = LaneDescription{Id: inst.id, Configured: inst.cfg.Configured(), Timeout: inst.cfg.Timeout}
	if !d.Configured {
		d.Reason = inst.reason()
		return
	}
	d.Model, d.EndpointHost, d.Local, d.Trusted, d.MaxTokens = inst.cfg.Model, inst.exit.host, inst.exit.local, inst.exit.trusted, inst.cfg.MaxTokens
	d.Streams = max(inst.cfg.Streams, 0)
	d.SummaryReasoningTokens = max(inst.cfg.SummaryReasoningTokens, 0)
	d.Health = inst.health.at(time.Now())
	if inst.sendsNames() {
		d.SessionHeader = inst.exit.sessionHeader
		// A server that is told no names keeps no state by name. The
		// deployment's number comes before the server's own: on a server
		// several hosts share it is this host's share.
		switch {
		case inst.cfg.States > 0:
			d.States, d.StatesSource = inst.cfg.States, StatesVariable(inst.id)
		case inst.states.Load() > 0:
			d.States, d.StatesSource = inst.states.Load(), statesSourceEndpoint
		}
	}
	if cs := inst.context.Load(); cs != nil {
		d.ContextTokens, d.ContextSource = cs.tokens, cs.source
	}
	return
}

// laneOf is the lane a request's route names: empty is near. refusal is
// set for a route that names no lane, or a lane that is not configured.
func (inst *Service) laneOf(route string) (l *lane, refusal string) {
	switch strings.TrimSpace(route) {
	case "", RouteNear:
		l = inst.near
	case RouteFar:
		l = inst.far
	default:
		return nil, "no lane is named " + strconvQuote(route) + ": a call names " + RouteNear + ", " + RouteFar + " or none (ADR-0410)"
	}
	if !l.cfg.Configured() {
		return l, l.reason()
	}
	return
}

// lanes are the service's lanes, near first.
func (inst *Service) lanes() []*lane { return []*lane{inst.near, inst.far} }

func strconvQuote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

// buildLane builds one lane: its place for the walls and its client. A lane
// that is not configured holds neither.
func (inst *Service) buildLane(id string, cfg LaneConfig) (l *lane, err error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	cfg.Route.Id = id
	l = &lane{id: id, cfg: cfg}
	if !cfg.Configured() {
		return
	}
	l.exit = exitRoute{endpoint: cfg.Endpoint, host: EndpointHost(cfg.Endpoint), local: isLocalEndpoint(cfg.Endpoint)}
	if l.exit.sessionHeader, err = resolveSessionHeader(cfg.SessionHeader); err != nil {
		return nil, eb.Build().Str("lane", id).Str("variable", SessionHeaderVariable(id)).Errorf("llm: a lane's session header (BOXER_LLM_SESSION_HEADER, BOXER_LLM_FAR_SESSION_HEADER) cannot be sent: %w", err)
	}
	if !l.exit.local && isTrustedEndpoint(cfg.Endpoint, inst.cfg.TrustedHosts) {
		l.exit.local, l.exit.trusted = true, true
		inst.log.Warn().Str("lane", id).Str("host", l.exit.host).
			Msg("llm: the endpoint is not loopback but BOXER_LLM_TRUSTED_HOSTS lists it; confined content may be sent to it")
	}
	l.client = cfg.Client
	if l.client == nil {
		// No retry policy on purpose: this backs interactive gestures,
		// and a failed attempt should surface as a line the reader can
		// act on rather than as half a minute of silent backoff.
		if l.client, err = openaichat.NewClient(cfg.Endpoint, cfg.ApiKey, openaichat.WithRoute(cfg.Route)); err != nil {
			return nil, err
		}
		l.relist = modelListOf(cfg)
	}
	return
}

// startContext sets the lane's context size from its declaration, or asks
// its endpoint once.
func (inst *Service) startContext(l *lane) {
	if !l.cfg.Configured() {
		return
	}
	wantContext := false
	switch {
	case l.cfg.Route.ContextTokens > 0:
		l.context.Store(&contextSize{tokens: l.cfg.Route.ContextTokens, source: "route " + l.id})
	case l.cfg.ContextTokens > 0:
		source := "BOXER_LLM_CONTEXT_TOKENS"
		if l.id == RouteFar {
			source = "BOXER_LLM_FAR_CONTEXT_TOKENS"
		}
		l.context.Store(&contextSize{tokens: l.cfg.ContextTokens, source: source})
	default:
		wantContext = true
	}
	// One question to the endpoint's model list for what the deployment
	// did not set; a scripted client has no endpoint to ask.
	wantStates := l.cfg.States <= 0 && l.sendsNames()
	if l.cfg.Client == nil && (wantContext || wantStates) {
		inst.inflight.Add(1)
		go func() {
			defer inst.inflight.Done()
			inst.probeLane(l, wantContext, wantStates)
		}()
	}
}

// closeLanes releases the lanes' clients.
func (inst *Service) closeLanes() {
	for _, l := range []*lane{inst.near, inst.far} {
		if l != nil && l.client != nil {
			_ = l.client.Close()
			l.client = nil
		}
	}
}

// Streams (ADR-0410 (proposed) §SD12): how many calls a lane carries at
// once is a fact about its engine that the deployment states. The service
// holds it as a concurrency rule of its own on the lane's account, so a call
// past it waits in the ledger's queue (ADR-0300 §SD5) like one a
// moderator's rule holds, and the rule tables show it. The rule is the
// host's: no moderator and no answer of the person's sets or removes it.

// StreamsRulePrefix starts the id of the rule that holds a lane to its
// streams; the lane's id follows.
const StreamsRulePrefix = "lane-streams:"

// StatesVariable names the variable that states how many conversations'
// states a lane's server keeps.
func StatesVariable(id string) string {
	if id == RouteFar {
		return "BOXER_LLM_FAR_STATES"
	}
	return "BOXER_LLM_STATES"
}

// StreamsVariable names the variable that states a lane's streams.
func StreamsVariable(id string) string {
	if id == RouteFar {
		return "BOXER_LLM_FAR_STREAMS"
	}
	return "BOXER_LLM_STREAMS"
}

// streamsRuleReason is why a rule under the streams prefix is not a bus
// caller's to set, remove or ask for.
func streamsRuleReason(ruleId string) (reason string) {
	reason = "the rule " + strconv.Quote(ruleId) + " is the host's: a lane's streams are set by the host's environment"
	if lane := strings.TrimPrefix(ruleId, StreamsRulePrefix); lane == RouteNear || lane == RouteFar {
		reason += " (" + StreamsVariable(lane) + ")"
	}
	return
}

// streamsOf is a streams setting as a lane holds it: none below one, and
// no wrap past what the field holds.
func streamsOf(v int64) int32 { return int32(min(max(v, 0), math.MaxInt32)) }

// tokensOf is a variable's token count as a lane holds it: a negative one
// is none.
func tokensOf(v int64) int32 { return int32(min(max(v, 0), math.MaxInt32)) }

// isStreamsRule says id names a lane's streams rule.
func isStreamsRule(id string) bool { return strings.HasPrefix(id, StreamsRulePrefix) }

// streamsRule is the rule that holds lane id to n calls at once.
func streamsRule(id string, n int32) ration.Rule {
	return ration.Rule{Id: StreamsRulePrefix + id, Select: ration.Selector{Kind: ration.AccountKindRoute, Key: id},
		Kind: ration.RuleKindConcurrency, Limit: int64(n), Author: "host",
		Reason: "the " + id + " lane carries " + strconv.Itoa(int(n)) + " at once (" + StreamsVariable(id) + ")"}
}

// setStreams installs the streams rule of every configured lane that
// states one.
func (inst *Service) setStreams() (err error) {
	for _, l := range inst.lanes() {
		if !l.cfg.Configured() || l.cfg.Streams <= 0 {
			continue
		}
		if err = inst.ledger.Set(streamsRule(l.id, l.cfg.Streams)); err != nil {
			return
		}
	}
	return
}

// DefaultSessionHeader is the header a completion names its conversation
// with (sessionName) when the lane's configuration names none (ADR-0420
// (proposed) §SD7). A server that keeps state per name can label its
// records with the name and keep a conversation's state for the requests
// under it; a server that does not read the header ignores it. A
// deployment whose server reads another name sets the lane's variable
// (SessionHeaderVariable).
const DefaultSessionHeader = "X-Boxer-Session"

// SessionHeaderNone, as a lane's session header, sends no name.
const SessionHeaderNone = "none"

// SessionHeaderVariable names the variable that sets a lane's session
// header.
func SessionHeaderVariable(id string) string {
	if id == RouteFar {
		return "BOXER_LLM_FAR_SESSION_HEADER"
	}
	return "BOXER_LLM_SESSION_HEADER"
}

// ErrSessionHeader is the error of a session header that cannot be sent.
var ErrSessionHeader = errors.New("not a usable header name")

// resolveSessionHeader turns a lane's configured session header into the
// header its calls carry: the default for an empty setting, none for
// SessionHeaderNone, and otherwise the name as written. A name that is not
// an HTTP token is refused, and so is one the client sets itself, which
// would never arrive.
func resolveSessionHeader(configured string) (header string, err error) {
	switch configured {
	case "":
		return DefaultSessionHeader, nil
	case SessionHeaderNone:
		return "", nil
	}
	for i := 0; i < len(configured); i++ {
		if !isHeaderTokenByte(configured[i]) {
			return "", eb.Build().Str("header", configured).Errorf("a header name holds letters, digits and a few signs only: %w", ErrSessionHeader)
		}
	}
	switch strings.ToLower(configured) {
	case "content-type", "accept", "authorization", "host", "content-length":
		return "", eb.Build().Str("header", configured).Errorf("the client sets this header itself: %w", ErrSessionHeader)
	}
	return configured, nil
}

// isHeaderTokenByte says c may stand in an HTTP header name (RFC 9110
// §5.6.2, tchar).
func isHeaderTokenByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}

// sessionName is the name a completion's history goes by on a server that
// keeps state per name: the conversation, and for a side call the
// conversation, a slash and the call's name. A side call repeats neither the
// conversation's messages nor its tools, and a server that took it for the
// conversation would give the conversation's state to it and read the history
// again on the next turn. The slash form is the one sub-runs' conversations
// already have, so a server may read "name/…" as a child of "name".
func sessionName(conversation string, sideCall string) string {
	if conversation == "" || sideCall == "" {
		return conversation
	}
	return conversation + "/" + sideCall
}

// Suffixes of the lane's session header that carry the lifetime hints
// (ADR-0420 (proposed) §SD3, §SD7).
const (
	// SessionFinalSuffix names the header that says the call's name is not
	// used again; its value is "1".
	SessionFinalSuffix = "-Final"
	// SessionReleasedSuffix names the header that lists, separated by
	// commas, the names the host has finished with on the lane.
	SessionReleasedSuffix = "-Released"
)

// isSessionSegment says s can be the host's prefix: empty, or one segment
// of a name.
func isSessionSegment(s string) bool {
	return isSessionValue(s) && !strings.ContainsAny(s, "/")
}

// isSessionValue says s can travel as a name in a header: no control
// character, which no header value may carry, and neither a comma nor a
// space, which separate the names of a list.
func isSessionValue(s string) bool {
	for _, c := range s {
		if c < 0x20 || c == 0x7f || c == ',' || c == ' ' {
			return false
		}
	}
	return true
}

// sessionHeaders are the headers a completion carries to exit: the name of
// the conversation under the lane's session header, with the host's prefix
// before it, and the word that the name is not used again beside it. They
// go only to an endpoint on this box or a host the deployment trusts, so a
// conversation id does not leave for a provider that has no use for it.
// Nil when the lane sends no name, when there is no conversation, or when
// its name cannot travel in a header: the label is dropped rather than
// failing the call.
func sessionHeaders(exit exitRoute, prefix string, req wireRequest) (h map[string]string) {
	name := sessionName(req.Conversation, req.SideCall)
	if name == "" || !exit.local || exit.sessionHeader == "" || !isSessionValue(name) {
		return
	}
	if prefix != "" {
		prefix += "/"
	}
	h = map[string]string{exit.sessionHeader: prefix + name}
	if req.Final {
		h[exit.sessionHeader+SessionFinalSuffix] = "1"
	}
	return
}

// addReleased puts the names the host has finished with on the lane beside
// the call's own name in h, which names the call. A name that cannot
// travel in a header is left out of the list.
func addReleased(h map[string]string, exit exitRoute, prefix string, names []string) {
	if prefix != "" {
		prefix += "/"
	}
	released := make([]string, 0, len(names))
	for _, r := range names {
		if r != "" && isSessionValue(r) {
			released = append(released, prefix+r)
		}
	}
	if len(released) > 0 {
		h[exit.sessionHeader+SessionReleasedSuffix] = strings.Join(released, ",")
	}
}
