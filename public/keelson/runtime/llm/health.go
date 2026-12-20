package llm

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/llm/openaichat"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Lane health (ADR-0428 §SD1, §SD2): each lane keeps how its
// recent calls ended, every caller's together, and derives one state from
// them. The state informs: describe carries it, an event says when a call or
// a probe changed it, and keelson('llm_lanes') lists it. Nothing in the
// service refuses or reroutes a call because of it. A reason names kinds of
// failure and counts, never the provider's own words, which may quote the
// request.

// HealthE is how a lane has been answering.
type HealthE uint8

const (
	// HealthUnknown: nothing recent to judge by.
	HealthUnknown HealthE = iota
	HealthOk
	// HealthDegraded: some calls fail, the provider limits the rate, or a
	// lane that was down answers its model list again.
	HealthDegraded
	// HealthDown: calls to the lane are not expected to be answered.
	HealthDown
)

var healthNames = [...]string{"unknown", "ok", "degraded", "down"}

func (inst HealthE) String() string {
	if int(inst) < len(healthNames) {
		return healthNames[inst]
	}
	return healthNames[HealthUnknown]
}

// ParseHealth is String's inverse; a name it does not know is unknown.
func ParseHealth(s string) (h HealthE) {
	for i, n := range healthNames {
		if n == s {
			return HealthE(i)
		}
	}
	return HealthUnknown
}

// LaneHealth is a lane's health and the counts behind it.
type LaneHealth struct {
	State HealthE
	// Reason is one line of why, empty for a lane that is ok or unknown.
	Reason string
	// Since is when the lane entered State, zero before its first counted
	// call.
	Since time.Time
	// Counted is the calls the state was judged by, Failed those of them
	// that failed and Timeouts the failures that were timeouts.
	Counted  int
	Failed   int
	Timeouts int
	// LastFailure is the kind of the latest failure counted, as a reply
	// names it, and LastAnswer when the lane last answered a completion;
	// empty and zero for none since the service started.
	LastFailure string
	LastAnswer  time.Time
}

// The thresholds. Starting values chosen by reasoning, not measured
// (ADR-0428 §SD1).
const (
	healthKeepCalls       = 20
	healthKeepFor         = 10 * time.Minute
	healthDownFailures    = 3
	healthDownTimeouts    = 2
	healthDownMinCalls    = 6
	healthDegradeMinCalls = 5
	healthRateLimitCalls  = 5
)

// The probe of a lane that is down: its first wait, and what the doubling
// waits stop at.
const (
	healthProbeFirst = 30 * time.Second
	healthProbeMax   = 5 * time.Minute
)

// callEndE is how a call ended, as health counts it.
type callEndE uint8

const (
	// callEndNotCounted says nothing about the lane.
	callEndNotCounted callEndE = iota
	callEndAnswered
	// callEndRateLimited is a lane that works and says slow down.
	callEndRateLimited
	callEndFailed
	callEndTimeout
	// callEndRepeats is a failure another try meets again: a key, a
	// payment or a model name that is wrong.
	callEndRepeats
)

func (inst callEndE) failed() bool { return inst >= callEndFailed }

// callEndOf says how a call that returned err counts. elapsed is the time
// the provider had, timeout the lane's bound, and ctxErr the error of the
// context the call ran under. A call whose time ran out before the provider
// had nearly all of the lane's bound — its caller allowed less, or it waited
// for a stream — says nothing about the lane.
func callEndOf(err error, elapsed time.Duration, timeout time.Duration, ctxErr error) callEndE {
	if err == nil {
		return callEndAnswered
	}
	switch kindOf(err) {
	case errKindIncomplete:
		return callEndAnswered
	case errKindRateLimited:
		return callEndRateLimited
	case errKindAuth, errKindPayment, errKindModelNotFound:
		return callEndRepeats
	case errKindServer:
		return callEndFailed
	case errKindTimeout:
		if ctxErr != nil && elapsed < timeout/10*9 {
			return callEndNotCounted
		}
		return callEndTimeout
	case errKindOther:
		// No usable answer: a refused connection, a broken stream, a body
		// that does not decode. An answer over the byte limit is one.
		if ctxErr != nil || errors.Is(err, openaichat.ErrResponseTooLarge) {
			return callEndNotCounted
		}
		return callEndFailed
	}
	// A cancel, and a request the provider rejects for what it says.
	return callEndNotCounted
}

// countedCall is one call health counts.
type countedCall struct {
	at   time.Time
	end  callEndE
	kind string
}

// healthTrack is a lane's counted calls and the state they give. The zero
// value is ready to use.
type healthTrack struct {
	mu    sync.Mutex
	calls []countedCall
	// now is the state as last judged. While it is down the calls do not
	// age: a lane nobody calls gives no sign of recovering, so silence is
	// not read as one.
	now LaneHealth
	// listed says the lane's model list answered since the latest call.
	listed bool
	// probing says a probe of the lane runs.
	probing bool
}

// note counts a call that ended at at, and reports the health after it and
// whether the state changed.
func (inst *healthTrack) note(at time.Time, end callEndE, kind string) (h LaneHealth, changed bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if end == callEndNotCounted {
		return inst.judgeLocked(at)
	}
	inst.ageLocked(at)
	if end == callEndAnswered {
		if _, over := downRun(inst.calls); over {
			// The run of failures is over, and what came before it does not
			// keep the lane down.
			inst.calls = inst.calls[:0]
		}
		inst.now.LastAnswer = at
	}
	if end.failed() {
		inst.now.LastFailure = kind
	}
	inst.calls = append(inst.calls, countedCall{at: at, end: end, kind: kind})
	if n := len(inst.calls) - healthKeepCalls; n > 0 {
		inst.calls = append(inst.calls[:0], inst.calls[n:]...)
	}
	inst.listed = false
	return inst.judgeLocked(at)
}

// answersAgain says the lane's model list answered at at: a lane that was
// down is degraded until a completion is answered.
func (inst *healthTrack) answersAgain(at time.Time) (h LaneHealth, changed bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.now.State == HealthDown && !repeats(inst.calls) {
		inst.listed = true
	}
	return inst.judgeLocked(at)
}

// at is the health at t.
func (inst *healthTrack) at(t time.Time) (h LaneHealth) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.ageLocked(t)
	h, _ = inst.judgeLocked(t)
	return
}

// claimProbe says the caller is to probe the lane: it is down for a reason
// that can pass, and no other probe runs.
func (inst *healthTrack) claimProbe() (claimed bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.probing || !inst.wantsProbeLocked() {
		return false
	}
	inst.probing = true
	return true
}

// keepProbing says the claimed probe goes on; a false answer ends the claim.
func (inst *healthTrack) keepProbing() (on bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.probing = inst.wantsProbeLocked()
	return inst.probing
}

func (inst *healthTrack) dropProbe() {
	inst.mu.Lock()
	inst.probing = false
	inst.mu.Unlock()
}

// wantsProbeLocked leaves out a failure that repeats: a model list some
// providers serve without a key or a credit says nothing about either.
func (inst *healthTrack) wantsProbeLocked() bool {
	return inst.now.State == HealthDown && !repeats(inst.calls)
}

// ageLocked drops the calls older than healthKeepFor, unless the lane is
// down, or was and has only its model list to show for itself since.
func (inst *healthTrack) ageLocked(t time.Time) {
	if inst.now.State == HealthDown || inst.listed {
		return
	}
	n := 0
	for n < len(inst.calls) && t.Sub(inst.calls[n].at) > healthKeepFor {
		n++
	}
	if n > 0 {
		inst.calls = append(inst.calls[:0], inst.calls[n:]...)
	}
}

func (inst *healthTrack) judgeLocked(t time.Time) (h LaneHealth, changed bool) {
	h = judge(inst.calls, inst.listed)
	h.LastFailure, h.LastAnswer, h.Since = inst.now.LastFailure, inst.now.LastAnswer, inst.now.Since
	if changed = h.State != inst.now.State; changed {
		h.Since = t
	}
	inst.now = h
	return
}

// judge derives a state from calls, oldest first.
func judge(calls []countedCall, listed bool) (h LaneHealth) {
	h.Counted = len(calls)
	answered, limited := false, false
	for i, k := range calls {
		switch {
		case k.end.failed():
			h.Failed++
			if k.end == callEndTimeout {
				h.Timeouts++
			}
		case k.end == callEndAnswered:
			answered = true
		case k.end == callEndRateLimited:
			limited = limited || len(calls)-i <= healthRateLimitCalls
		}
	}
	run, down := downRun(calls)
	share := strconv.Itoa(h.Failed) + " of the last " + strconv.Itoa(h.Counted) + " calls failed: " + kindCounts(calls)
	switch {
	case down:
		h.State, h.Reason = HealthDown, runReason(run)
	case h.Counted >= healthDownMinCalls && h.Failed*2 >= h.Counted:
		h.State, h.Reason = HealthDown, share
	case h.Counted >= healthDegradeMinCalls && h.Failed*5 >= h.Counted:
		h.State, h.Reason = HealthDegraded, share
	case limited:
		h.State, h.Reason = HealthDegraded, "the provider limits the rate of calls"
	case answered:
		h.State = HealthOk
	}
	if listed && h.State == HealthDown {
		h.State, h.Reason = HealthDegraded, "the endpoint answers again, and no call has been answered since: "+h.Reason
	}
	return
}

// failureRun is the failures calls ends with.
func failureRun(calls []countedCall) (run []countedCall) {
	n := len(calls)
	for n > 0 && calls[n-1].end.failed() {
		n--
	}
	return calls[n:]
}

// repeats says the failures calls ends with include one another try meets
// again.
func repeats(calls []countedCall) bool {
	for _, k := range failureRun(calls) {
		if k.end == callEndRepeats {
			return true
		}
	}
	return false
}

// downRun is the failures calls ends with and whether they alone make the
// lane down.
func downRun(calls []countedCall) (run []countedCall, down bool) {
	run = failureRun(calls)
	if len(run) >= healthDownFailures || repeats(calls) {
		return run, true
	}
	if len(run) < healthDownTimeouts {
		return run, false
	}
	for _, k := range run[len(run)-healthDownTimeouts:] {
		if k.end != callEndTimeout {
			return run, false
		}
	}
	return run, true
}

// repeatWords are the failures that repeat, as a reason says them.
var repeatWords = map[string]string{
	errKindAuth:          "the provider does not accept the key",
	errKindPayment:       "the account is out of credit or quota",
	errKindModelNotFound: "the provider does not know the model or the address",
}

func runReason(run []countedCall) string {
	for i := len(run) - 1; i >= 0; i-- {
		if w := repeatWords[run[i].kind]; w != "" {
			return w
		}
	}
	return "the last " + strconv.Itoa(len(run)) + " calls failed: " + kindCounts(run)
}

// failureWords are the other failures, one and several.
var failureWords = []struct {
	kind      string
	one, many string
}{
	{errKindTimeout, "timeout", "timeouts"},
	{errKindServer, "server error", "server errors"},
	{errKindOther, "without a usable answer", "without a usable answer"},
	{errKindAuth, "key not accepted", "keys not accepted"},
	{errKindPayment, "out of credit", "out of credit"},
	{errKindModelNotFound, "model not found", "models not found"},
}

// kindCounts lists the failures among calls by kind, "2 timeouts, 1 server
// error".
func kindCounts(calls []countedCall) string {
	counts := map[string]int{}
	for _, k := range calls {
		if k.end.failed() {
			counts[k.kind]++
		}
	}
	var parts []string
	for _, w := range failureWords {
		switch n := counts[w.kind]; {
		case n == 1:
			parts = append(parts, "1 "+w.one)
		case n > 1:
			parts = append(parts, strconv.Itoa(n)+" "+w.many)
		}
	}
	return strings.Join(parts, ", ")
}

// noteHealth counts a call that ended on l, says so when the lane's state
// changed, and starts the probe of a lane that went down.
func (inst *Service) noteHealth(l *lane, err error, elapsed time.Duration, ctxErr error) {
	kind := ""
	if err != nil {
		kind = kindOf(err)
	}
	h, changed := l.health.note(time.Now(), callEndOf(err, elapsed, l.cfg.Timeout, ctxErr), kind)
	inst.healthMoved(l, h, changed)
	if l.relist == nil || !l.health.claimProbe() {
		return
	}
	inst.mu.Lock()
	closed := inst.closed
	if !closed {
		inst.inflight.Add(1)
	}
	inst.mu.Unlock()
	if closed {
		l.health.dropProbe()
		return
	}
	go func() {
		defer inst.inflight.Done()
		inst.probeHealth(l)
	}()
}

// probeHealth asks the model list of a lane that is down until it answers,
// a completion does, or the service closes. The list carries no content, so
// the probe tells a provider nothing a call did not.
func (inst *Service) probeHealth(l *lane) {
	for wait := healthProbeFirst; ; wait = min(wait*2, healthProbeMax) {
		t := time.NewTimer(wait)
		select {
		case <-inst.base.Done():
			t.Stop()
			l.health.dropProbe()
			return
		case <-t.C:
		}
		if !l.health.keepProbing() {
			return
		}
		ctx, cancel := context.WithTimeout(inst.base, probeWait)
		err := l.relist(ctx)
		cancel()
		if err != nil {
			inst.log.Debug().Err(err).Str("lane", l.id).Msg("llm: the lane is down and its model list does not answer")
			continue
		}
		h, changed := l.health.answersAgain(time.Now())
		inst.healthMoved(l, h, changed)
		if !l.health.keepProbing() {
			return
		}
	}
}

// healthMoved logs, audits on the trail, and publishes a change of a lane's state.
func (inst *Service) healthMoved(l *lane, h LaneHealth, changed bool) {
	if !changed {
		return
	}
	lg := inst.log.Info()
	outcome := trail.OutcomeOk
	if h.State == HealthDown {
		lg = inst.log.Warn()
		outcome = trail.OutcomeError
	}
	lg.Str("lane", l.id).Str("health", h.State.String()).Str("reason", h.Reason).Msg("llm: a lane's health changed")
	if inst.cfg.Trail.Keeps() {
		row := trail.AuditEvent{
			Domain:     "llm",
			Action:     "lane-health",
			Outcome:    outcome,
			Retention:  trail.RetentionTrail,
			RefTypes:   []string{"lane"},
			RefValues:  []string{trail.Bounded(l.id)},
			AttrKeys:   []string{"state", "reason"},
			AttrValues: []string{h.State.String(), trail.Bounded(h.Reason)},
		}
		c := trail.Context{Origin: inst.cfg.Trail.OriginOf(ServiceAppId, 0)}
		if err := inst.cfg.Trail.Event(inst.base, time.Now().UTC(), c, row); err != nil {
			inst.log.Warn().Err(err).Str("lane", l.id).Msg("llm: write lane-health audit event")
		}
		inst.cfg.Trail.FlushSoon()
	}
	inst.publish(SubjectEventLane, wireLaneEvent{V: wireVersion, Lane: l.id, Health: wireOfHealth(h)})
}

// modelListOf is the question probeHealth asks a lane's endpoint.
func modelListOf(cfg LaneConfig) func(ctx context.Context) (err error) {
	return func(ctx context.Context) (err error) {
		entry, err := fetchModelEntry(ctx, http.DefaultClient, cfg.Endpoint, cfg.ApiKey, cfg.Model)
		if err != nil {
			return err
		}
		if entry == nil {
			return eb.Build().Str("model", cfg.Model).Errorf("llm: the endpoint does not list the model")
		}
		return nil
	}
}

// wireHealth is LaneHealth in describe and in the lane event.
type wireHealth struct {
	State        string `json:"state"`
	Reason       string `json:"reason,omitempty"`
	SinceNs      int64  `json:"since_ns,omitempty"`
	Counted      int    `json:"counted,omitempty"`
	Failed       int    `json:"failed,omitempty"`
	Timeouts     int    `json:"timeouts,omitempty"`
	LastFailure  string `json:"last_failure,omitempty"`
	LastAnswerNs int64  `json:"last_answer_ns,omitempty"`
}

// wireLaneEvent is runtime.llm.event.lane.
type wireLaneEvent struct {
	V      uint8       `json:"v"`
	Lane   string      `json:"lane"`
	Health *wireHealth `json:"health"`
}

func wireOfHealth(h LaneHealth) *wireHealth {
	return &wireHealth{State: h.State.String(), Reason: h.Reason, SinceNs: unixNs(h.Since), Counted: h.Counted, Failed: h.Failed,
		Timeouts: h.Timeouts, LastFailure: h.LastFailure, LastAnswerNs: unixNs(h.LastAnswer)}
}

// healthOfWire is wireOfHealth's inverse; a service that reports no health
// leaves it unknown.
func healthOfWire(w *wireHealth) (h LaneHealth) {
	if w == nil {
		return
	}
	return LaneHealth{State: ParseHealth(w.State), Reason: w.Reason, Since: timeOfNs(w.SinceNs), Counted: w.Counted, Failed: w.Failed,
		Timeouts: w.Timeouts, LastFailure: w.LastFailure, LastAnswer: timeOfNs(w.LastAnswerNs)}
}

// LaneEvent is one runtime.llm.event.lane: a lane whose state a call or a
// probe changed. A state that changes because its calls aged is not
// published; describe has it.
type LaneEvent struct {
	Lane   string
	Health LaneHealth
}

// DecodeLaneEvent reads a runtime.llm.event.lane payload.
func DecodeLaneEvent(payload []byte) (e LaneEvent, err error) {
	w, err := decode[wireLaneEvent](payload)
	if err != nil {
		return
	}
	return LaneEvent{Lane: w.Lane, Health: healthOfWire(w.Health)}, nil
}

// SubscribeLanes calls f with every lane event, on the bus's goroutine. The
// app declares [LaneEventCaps].
func SubscribeLanes(bus app.BusI, f func(e LaneEvent)) (unsubscribe func(), err error) {
	return bus.Subscribe(SubjectEventLane, func(msg *app.Msg) {
		if e, derr := DecodeLaneEvent(msg.Payload); derr == nil {
			f(e)
		}
	})
}

// LanesI is the read side of keelson('llm_lanes'); the service implements
// it beside CallsI.
type LanesI interface {
	Describe() Description
}

type lanesProvider struct{ lanes LanesI }

func (lanesProvider) Name() string                         { return TableLanes }
func (lanesProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (lanesProvider) Schema() *arrow.Schema                { return lanesTable(nil).Schema() }

func (p lanesProvider) Snapshot(ctx context.Context, proj introspect.Projection) (rec arrow.RecordBatch, err error) {
	var rows []LaneDescription
	if p.lanes != nil {
		desc := p.lanes.Describe()
		rows = append(rows, desc.Lanes...)
		if tr := desc.Transcription; tr.Configured {
			rows = append(rows, LaneDescription{
				Id:           VerbTranscribe,
				Configured:   tr.Configured,
				Model:        tr.Model,
				EndpointHost: tr.EndpointHost,
				Local:        tr.Local,
				Trusted:      tr.Trusted,
				Timeout:      tr.Timeout,
				Health:       tr.Health,
			})
		}
	}
	rec = lanesTable(rows).Build(proj, len(rows))
	return
}

func lanesTable(rows []LaneDescription) *introspect.Table {
	return introspect.NewTable().
		String("lane", func(i int) string { return rows[i].Id }).
		Bool("configured", func(i int) bool { return rows[i].Configured }).
		String("model", func(i int) string { return rows[i].Model }).
		String("endpoint_host", func(i int) string { return rows[i].EndpointHost }).
		Bool("local", func(i int) bool { return rows[i].Local }).
		Bool("trusted", func(i int) bool { return rows[i].Trusted }).
		Int32("context_tokens", func(i int) int32 { return rows[i].ContextTokens }).
		Int64("timeout_ms", func(i int) int64 { return rows[i].Timeout.Milliseconds() }).
		String("health", func(i int) string { return rows[i].Health.State.String() }).
		String("health_reason", func(i int) string { return rows[i].Health.Reason }).
		String("health_since", func(i int) string { return formatTime(rows[i].Health.Since) }).
		Int32("counted_calls", func(i int) int32 { return int32(rows[i].Health.Counted) }).
		Int32("failed_calls", func(i int) int32 { return int32(rows[i].Health.Failed) }).
		Int32("timed_out_calls", func(i int) int32 { return int32(rows[i].Health.Timeouts) }).
		String("last_failure", func(i int) string { return rows[i].Health.LastFailure }).
		String("last_answer_at", func(i int) string { return formatTime(rows[i].Health.LastAnswer) })
}
