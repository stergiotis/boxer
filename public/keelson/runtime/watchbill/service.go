package watchbill

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/watchbillreply"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/watchbillrequest"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// busCapsLookupI is the narrow live-cap lookup satisfied by *inprocbus.Client.
type busCapsLookupI interface {
	ClientCapsOf(appId app.AppIdT, instanceKey uint64) (caps []app.SubjectFilter, ok bool)
}

// ErrUnattested refuses an enqueue whose on-behalf-of context the
// dispatcher did not confirm — or that no dispatcher could confirm
// (ADR-0344 §SD2). The job is not written: a delegation on a row is a
// claim about who caused the work, and the worker records only what was
// attested, as the ad-hoc data and egress services do.
var ErrUnattested = errors.New("watchbill: on-behalf-of context not attested by the dispatcher")

// SetDelegation installs the dispatcher that attests an agent-caused
// enqueue (ADR-0344 §SD2). Until it is set, a request carrying an
// on-behalf-of context is refused: nothing could confirm what it claims.
func (inst *Worker) SetDelegation(d app.CallContextI) { inst.delegation.Store(&delegationRef{d: d}) }

type delegationRef struct{ d app.CallContextI }

// attest confirms the request's on-behalf-of context, when it carries one,
// with the dispatcher, against the envelope's sender; nil for a request
// without one.
func (inst *Worker) attest(msg *app.Msg, req watchbillrequest.WatchbillRequest) (obo *app.OnBehalfOf, err error) {
	if req.OboTask == "" {
		return nil, nil
	}
	ref := inst.delegation.Load()
	if ref == nil || ref.d == nil {
		return nil, eb.Build().Str("task", req.OboTask).Str("call", req.OboCall).Errorf("no dispatcher to attest the call: %w", ErrUnattested)
	}
	cc, ok, why := ref.d.CallContext(req.OboTask, req.OboEpoch, req.OboCall, msg.Sender, msg.SenderInstance)
	if !ok {
		return nil, eb.Build().Str("task", req.OboTask).Str("call", req.OboCall).Errorf("%w: %s", ErrUnattested, why) //boxer:lint disable=CS013 reason="the refusal crosses the bus as the reply's Reason; the dispatcher's reason is what the caller can act on"
	}
	obo = &app.OnBehalfOf{Task: cc.Task, Epoch: cc.Epoch, Call: cc.Call}
	return
}

// senderCaps returns the sender's live bus caps (or, on non-inprocbus
// transports without live cap lookup, its registered manifest caps). A closed
// inprocbus client returns ok=false rather than falling back to static caps.
func (inst *Worker) senderCaps(msg *app.Msg) (caps []app.SubjectFilter, ok bool) {
	if msg == nil || msg.Sender == "" {
		return nil, false
	}
	if lookup, hasLookup := inst.cfg.Bus.(busCapsLookupI); hasLookup {
		return lookup.ClientCapsOf(msg.Sender, msg.SenderInstance)
	}
	if m, found := app.DefaultRegistry.LookupManifest(msg.Sender); found {
		return m.Caps, true
	}
	return nil, false
}

// senderMayAccessKind reports whether msg's sender holds a live bus capability
// (or, on non-inprocbus transports, a registered manifest capability) covering
// SubjectKindPrefix + kind for publishing.
func (inst *Worker) senderMayAccessKind(msg *app.Msg, kind string) (ok bool) {
	if kind == "" {
		return false
	}
	caps, hasCaps := inst.senderCaps(msg)
	if !hasCaps {
		return false
	}
	return inprocbus.SubjectAllowed(caps, SubjectKindPrefix+kind, app.CapDirectionPub)
}

// The client protocol is served by the worker (ADR-0234 §SD1): the process
// that holds the store answers `runtime.watchbill.job.<op>` on the bus, so an app
// with a bus client and [ClientCapsFor] reaches its declared job-kind namespaces
// without a store handle. The five verbs are River's client verbs. Every answer
// is a watchbillreply.WatchbillReply: a refusal is Ok false with a Reason.
//
// Attribution is the envelope's: an enqueue records Msg.Sender as the
// job's owner app, and a cancel or retry names the sender in its event
// note. The acting run on every row is the worker's own, since it is the
// worker that writes.

// requestTimeout bounds one request's store work; a client waits the
// bus's default, and a store that stalls must not hold the handler.
const requestTimeout = 10 * time.Second

// serve subscribes the job requests when there is a bus.
func (inst *Worker) serve() (err error) {
	if inst.cfg.Bus == nil {
		return
	}
	inst.unsubReq, err = inst.cfg.Bus.Subscribe(SubjectJobAll, inst.handleRequest)
	if err != nil {
		err = eh.Errorf("subscribe job requests: %w", err)
	}
	return
}

func (inst *Worker) handleRequest(msg *app.Msg) {
	if msg.Reply == "" {
		inst.log.Warn().Str("subject", msg.Subject).Msg("watchbill: request without reply, dropping")
		return
	}
	op := strings.TrimPrefix(msg.Subject, SubjectJobPrefix)
	req, err := buscodec.Decode[watchbillrequest.WatchbillRequest](msg.Payload)
	if err != nil {
		inst.refuse(msg, "watchbill: malformed request: "+err.Error())
		return
	}
	if req.Op != "" && req.Op != op {
		inst.refuse(msg, "watchbill: op in subject ("+op+") and payload ("+req.Op+") disagree")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	var reply watchbillreply.WatchbillReply
	switch op {
	case watchbillrequest.OpEnqueue:
		reply, err = inst.opEnqueue(ctx, msg, req)
	case watchbillrequest.OpCancel:
		reply, err = inst.opVerb(ctx, msg, req, RequestCancel)
	case watchbillrequest.OpRetry:
		reply, err = inst.opVerb(ctx, msg, req, Retry)
	case watchbillrequest.OpGet:
		reply, err = inst.opGet(ctx, msg, req)
	case watchbillrequest.OpList:
		reply, err = inst.opList(ctx, msg, req)
	default:
		inst.refuse(msg, "watchbill: unknown op: "+op)
		return
	}
	if err != nil {
		inst.log.Warn().Err(err).Str("op", op).Str("sender", string(msg.Sender)).Msg("watchbill: request failed")
		inst.refuse(msg, err.Error())
		return
	}
	inst.reply(msg, reply)
}

// opEnqueue writes the row, rings its own doorbell and announces the row,
// so a bus client's enqueue is [Submit] with the announcement the worker
// owes for every row it flushes.
func (inst *Worker) opEnqueue(ctx context.Context, msg *app.Msg, req watchbillrequest.WatchbillRequest) (reply watchbillreply.WatchbillReply, err error) {
	sender := msg.Sender
	if req.Kind == "" {
		return reply, errors.New("watchbill: enqueue needs a job kind")
	}
	if !inst.senderMayAccessKind(msg, req.Kind) {
		return reply, errors.New("watchbill: sender is not authorised for job kind " + req.Kind)
	}
	obo, err := inst.attest(msg, req)
	if err != nil {
		return
	}
	r := Request{
		Kind: req.Kind, Subject: req.Subject, Queue: req.Queue, Priority: req.Priority,
		MaxAttempts: req.MaxAttempts, Backoff: req.Backoff,
		BackoffBase: time.Duration(req.BackoffBaseMs) * time.Millisecond,
		Timeout:     time.Duration(req.TimeoutMs) * time.Millisecond,
		OwnerAppId:  sender, RequesterRun: inst.cfg.RunId,
		ArgsKind: req.ArgsKind, Args: req.Args, ID: req.Id, OnBehalfOf: obo,
	}
	if req.RunAfterMs > 0 {
		r.RunAfter = time.UnixMilli(req.RunAfterMs).UTC()
	}
	// The lane is the host's to route into, never a queue a request names:
	// a job parked where no poll looks would never run (ADR-0344 §SD3).
	// Only an attested delegation under the lane switch lands there.
	if r.Queue == watchbillstore.QueueLane {
		return reply, eh.Errorf("watchbill: the reserved lane is not a queue a request may name")
	}
	if obo != nil && inst.cfg.IsolateAgentJobs {
		r.Queue = watchbillstore.QueueLane
	}
	if r.Backoff != "" && r.Backoff != watchbillstore.BackoffNone && r.Backoff != watchbillstore.BackoffLinear && r.Backoff != watchbillstore.BackoffExponential {
		return reply, eh.Errorf("watchbill: unknown backoff class %q", r.Backoff) //boxer:lint disable=CS013 reason="an op handler's message becomes the reply's Reason string and is the only thing that crosses the bus; a CBOR field stays on the worker"
	}
	id, err := Enqueue(ctx, inst.cfg.Store, r)
	if err != nil {
		return
	}
	inst.Wake()
	inst.announce(id)
	job, found, err := inst.cfg.Store.Get(ctx, id)
	if err != nil {
		return
	}
	if !found {
		return reply, eh.Errorf("watchbill: enqueued row not read back")
	}
	reply = replyOf(inst.now(), true, "", []watchbillstore.Job{job})
	return
}

// opVerb is cancel or retry: check kind authorisation on the target job before
// mutating it, then apply the verb with the sender in the note, wake the
// worker, and announce the row.
func (inst *Worker) opVerb(ctx context.Context, msg *app.Msg, req watchbillrequest.WatchbillRequest, verb func(context.Context, StoreI, string, string, string, time.Time) (bool, error)) (reply watchbillreply.WatchbillReply, err error) {
	if req.Id == "" {
		return reply, eh.Errorf("watchbill: the verb needs a job id")
	}
	existing, found, err := inst.cfg.Store.Get(ctx, req.Id)
	if err != nil {
		return
	}
	if !found {
		return replyOf(inst.now(), false, "watchbill: no such job", nil), nil
	}
	if !inst.senderMayAccessKind(msg, existing.Kind) {
		return replyOf(inst.now(), false, "watchbill: sender is not authorised for this job", nil), nil
	}
	note := "asked by " + string(msg.Sender)
	if req.Note != "" {
		note += ": " + req.Note
	}
	ok, err := verb(ctx, inst.cfg.Store, req.Id, inst.cfg.RunId, note, inst.now().UTC())
	if err != nil {
		return
	}
	job, found, err := inst.cfg.Store.Get(ctx, req.Id)
	if err != nil {
		return
	}
	if !found {
		return replyOf(inst.now(), false, "watchbill: no such job", nil), nil
	}
	if ok {
		inst.Wake()
		inst.announce(req.Id)
		return replyOf(inst.now(), true, "", []watchbillstore.Job{job}), nil
	}
	return replyOf(inst.now(), false, "watchbill: the job is "+job.State+", which the verb does not apply to", []watchbillstore.Job{job}), nil
}

func (inst *Worker) opGet(ctx context.Context, msg *app.Msg, req watchbillrequest.WatchbillRequest) (reply watchbillreply.WatchbillReply, err error) {
	if req.Id == "" {
		return reply, eh.Errorf("watchbill: get needs a job id")
	}
	job, found, err := inst.cfg.Store.Get(ctx, req.Id)
	if err != nil {
		return
	}
	if !found {
		return replyOf(inst.now(), false, "watchbill: no such job", nil), nil
	}
	if !inst.senderMayAccessKind(msg, job.Kind) {
		return replyOf(inst.now(), false, "watchbill: sender is not authorised for this job", nil), nil
	}
	return replyOf(inst.now(), true, "", []watchbillstore.Job{job}), nil
}

func (inst *Worker) opList(ctx context.Context, msg *app.Msg, req watchbillrequest.WatchbillRequest) (reply watchbillreply.WatchbillReply, err error) {
	caps, hasCaps := inst.senderCaps(msg)
	for _, k := range req.Kinds {
		if !hasCaps || k == "" || !inprocbus.SubjectAllowed(caps, SubjectKindPrefix+k, app.CapDirectionPub) {
			return replyOf(inst.now(), false, "watchbill: sender is not authorised for job kind "+k, nil), nil
		}
	}
	if !hasCaps {
		return replyOf(inst.now(), true, "", nil), nil
	}
	storeLimit := int(req.Limit)
	if storeLimit > 0 && len(req.Kinds) == 0 {
		storeLimit = 0
	}
	jobs, err := inst.cfg.Store.List(ctx, watchbillstore.ListFilter{States: req.States, Kinds: req.Kinds}, storeLimit)
	if err != nil {
		return
	}
	filtered := make([]watchbillstore.Job, 0, len(jobs))
	for _, j := range jobs {
		if j.Kind != "" && inprocbus.SubjectAllowed(caps, SubjectKindPrefix+j.Kind, app.CapDirectionPub) {
			filtered = append(filtered, j)
			if req.Limit > 0 && len(filtered) >= int(req.Limit) {
				break
			}
		}
	}
	return replyOf(inst.now(), true, "", filtered), nil
}

// announce publishes the changed subject for id; the row is already
// flushed, which is the order the subject promises.
func (inst *Worker) announce(id string) {
	if perr := inst.cfg.Bus.Publish(SubjectChanged, []byte(id)); perr != nil {
		inst.log.Debug().Err(perr).Str("id", id).Msg("watchbill: changed not announced")
	}
}

func (inst *Worker) refuse(msg *app.Msg, reason string) {
	inst.reply(msg, replyOf(inst.now(), false, reason, nil))
}

func (inst *Worker) reply(msg *app.Msg, r watchbillreply.WatchbillReply) {
	b, err := buscodec.Encode(r)
	if err != nil {
		inst.log.Warn().Err(err).Str("reply", msg.Reply).Msg("watchbill: encode reply")
		return
	}
	if replier, ok := inst.cfg.Bus.(app.BusReplyI); ok {
		if err = replier.Reply(msg, b); err != nil {
			inst.log.Warn().Err(err).Str("reply", msg.Reply).Msg("watchbill: reply")
		}
		return
	}
	if err = inst.cfg.Bus.Publish(msg.Reply, b); err != nil {
		inst.log.Warn().Err(err).Str("reply", msg.Reply).Msg("watchbill: publish reply")
	}
}

// replyOf lays jobs out as the reply's parallel columns.
func replyOf(at time.Time, ok bool, reason string, jobs []watchbillstore.Job) (r watchbillreply.WatchbillReply) {
	r = watchbillreply.WatchbillReply{At: at.UTC(), Ok: ok, Reason: reason}
	n := len(jobs)
	r.Id, r.Kind, r.Subject, r.Queue = make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	r.Priority, r.Attempt, r.MaxAttempts = make([]uint64, n), make([]uint64, n), make([]uint64, n)
	r.Backoff, r.BackoffBaseMs, r.TimeoutMs = make([]string, n), make([]uint64, n), make([]uint64, n)
	r.State, r.WorkerRun, r.LastError = make([]string, n), make([]string, n), make([]string, n)
	r.RunAfterMs, r.FinishedAtMs = make([]int64, n), make([]int64, n)
	r.OwnerAppId, r.RequesterRun, r.ArgsKind = make([]string, n), make([]string, n), make([]string, n)
	for i, j := range jobs {
		r.Id[i], r.Kind[i], r.Subject[i], r.Queue[i] = j.ID, j.Kind, j.Subject, j.Queue
		r.Priority[i], r.Attempt[i], r.MaxAttempts[i] = uint64(j.Priority), uint64(j.Attempt), uint64(j.MaxAttempts)
		r.Backoff[i], r.BackoffBaseMs[i], r.TimeoutMs[i] = j.Backoff, j.BackoffBaseMs, j.TimeoutMs
		r.State[i], r.WorkerRun[i], r.LastError[i] = j.State, j.WorkerRun, j.LastError
		r.RunAfterMs[i], r.FinishedAtMs[i] = unixMs(j.RunAfter), unixMs(j.FinishedAt)
		r.OwnerAppId[i], r.RequesterRun[i], r.ArgsKind[i] = j.OwnerAppId, j.RequesterRun, j.ArgsKind
	}
	return
}

func unixMs(t time.Time) (ms int64) {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// JobsOf is the inverse of the reply's layout: one [watchbillstore.Job]
// per entry, with the fields the wire carries (Args bytes do not travel;
// ArgsKind does).
func JobsOf(r watchbillreply.WatchbillReply) (jobs []watchbillstore.Job) {
	n := r.Len()
	jobs = make([]watchbillstore.Job, 0, n)
	at := func(s []string, i int) string {
		if i < len(s) {
			return s[i]
		}
		return ""
	}
	u := func(s []uint64, i int) uint64 {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	ms := func(s []int64, i int) time.Time {
		if i < len(s) && s[i] != 0 {
			return time.UnixMilli(s[i]).UTC()
		}
		return time.Time{}
	}
	for i := 0; i < n; i++ {
		jobs = append(jobs, watchbillstore.Job{
			ID: r.Id[i], Kind: at(r.Kind, i), Subject: at(r.Subject, i), Queue: at(r.Queue, i),
			Priority: uint32(u(r.Priority, i)), Attempt: uint32(u(r.Attempt, i)), MaxAttempts: uint32(u(r.MaxAttempts, i)),
			Backoff: at(r.Backoff, i), BackoffBaseMs: u(r.BackoffBaseMs, i), TimeoutMs: u(r.TimeoutMs, i),
			State: at(r.State, i), WorkerRun: at(r.WorkerRun, i), LastError: at(r.LastError, i),
			RunAfter: ms(r.RunAfterMs, i), FinishedAt: ms(r.FinishedAtMs, i),
			OwnerAppId: at(r.OwnerAppId, i), RequesterRun: at(r.RequesterRun, i), ArgsKind: at(r.ArgsKind, i),
		})
	}
	return
}
