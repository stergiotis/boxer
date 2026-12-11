package llm

import (
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/llm/ration"
	"github.com/stergiotis/boxer/public/llm/openaichat"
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
	// ContextTokens is the model's context size as the deployment states
	// it; zero asks the endpoint's model list once, unless Client replaces
	// the endpoint or Route declares one.
	ContextTokens int32
	// Route is the lane's declared capabilities (ADR-0310 §SD4). Its Id is
	// the lane's id whatever it is set to.
	Route openaichat.Route
	// Timeout bounds one completion on this lane; zero is DefaultTimeout.
	Timeout time.Duration
	// Streams is how many calls the lane carries at once (ADR-0410 §SD12);
	// zero sets no limit.
	Streams int32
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
		ReasoningEffort: inst.ReasoningEffort, ContextTokens: inst.ContextTokens, Route: inst.Route, Timeout: inst.Timeout, Streams: inst.Streams, Client: inst.Client}
}

// FarConfigFromEnv resolves the far lane from the ADR-0009 registry.
func FarConfigFromEnv() (l LaneConfig) {
	return LaneConfig{Endpoint: FarEndpoint.Get(), Model: FarModel.Get(), ApiKey: FarApiKey.Get(), MaxTokens: int32(FarMaxTokens.Get()),
		ReasoningEffort: FarReasoningEffort.Get(), ContextTokens: int32(FarContextTokens.Get()), Timeout: FarTimeout.Get(), Streams: streamsOf(FarStreams.Get())}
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
	// ContextTokens is the lane's context size, 0 unknown, and
	// ContextSource where it came from.
	ContextTokens int32
	ContextSource string
	Timeout       time.Duration
	// Streams is how many calls the lane carries at once, 0 for no limit
	// (ADR-0410 §SD12).
	Streams int32
	// Reason says why the lane is not configured.
	Reason string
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

// describe is the lane's description.
func (inst *lane) describe() (d LaneDescription) {
	d = LaneDescription{Id: inst.id, Configured: inst.cfg.Configured(), Timeout: inst.cfg.Timeout}
	if !d.Configured {
		d.Reason = inst.reason()
		return
	}
	d.Model, d.EndpointHost, d.Local, d.Trusted, d.MaxTokens = inst.cfg.Model, inst.exit.host, inst.exit.local, inst.exit.trusted, inst.cfg.MaxTokens
	d.Streams = max(inst.cfg.Streams, 0)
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
	}
	return
}

// startContext sets the lane's context size from its declaration, or asks
// its endpoint once.
func (inst *Service) startContext(l *lane) {
	if !l.cfg.Configured() {
		return
	}
	switch {
	case l.cfg.Route.ContextTokens > 0:
		l.context.Store(&contextSize{tokens: l.cfg.Route.ContextTokens, source: "route " + l.id})
	case l.cfg.ContextTokens > 0:
		source := "BOXER_LLM_CONTEXT_TOKENS"
		if l.id == RouteFar {
			source = "BOXER_LLM_FAR_CONTEXT_TOKENS"
		}
		l.context.Store(&contextSize{tokens: l.cfg.ContextTokens, source: source})
	case l.cfg.Client == nil:
		go inst.probeContext(l)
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

// SessionHeader labels a completion with the conversation it belongs to.
// The ds4 server labels a request's records with it, so a conversation's
// MoE expert use can be followed turn by turn; other servers ignore it.
const SessionHeader = "X-DS4-Session"

// sessionHeaders are the headers a completion carries to exit: the
// conversation as SessionHeader, and only to an endpoint on this box or a
// host the deployment trusts, so a conversation id does not leave for a
// provider that has no use for it. Nil when there is no conversation, or
// when it holds a control character, which no header value may carry: the
// label is dropped rather than failing the call.
func sessionHeaders(exit exitRoute, conversation string) (h map[string]string) {
	if conversation == "" || !exit.local {
		return
	}
	for _, c := range conversation {
		if c < 0x20 || c == 0x7f {
			return
		}
	}
	h = map[string]string{SessionHeader: conversation}
	return
}
