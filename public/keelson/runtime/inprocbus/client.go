package inprocbus

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/audit"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/instanceclosed"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// InboxPrefix is the subject prefix the bus uses for ephemeral reply inboxes
// allocated by Request. Subscribers under this prefix bypass cap checks
// because the prefix is internal — clients never publish there directly.
const InboxPrefix = "_INBOX."

type trackedSub struct {
	pattern string
	isInbox bool
}

// Client is the per-app BusI implementation backed by an Inst. Every
// Publish, Subscribe, and Request is permission-checked against the app's
// declared SubjectFilter caps. The caller obtains a *Client from
// Inst.NewClient or Inst.NewServiceClient.
//
// A client is the accumulator of one app INSTANCE's bus effects (ADR-0188
// §SD1): it remembers every subscription it created and every cap it was
// granted, and Close releases them all at once. Lock order is strictly
// capsMu -> subMu -> Inst.mu.
type Client struct {
	inst        *Inst
	appId       app.AppIdT
	instanceKey atomic.Uint64
	capsMu      sync.RWMutex
	caps        []app.SubjectFilter
	inboxN      atomic.Uint64

	subMu  sync.Mutex
	subs   map[uint64]trackedSub
	closed atomic.Bool
}

var _ app.BusI = (*Client)(nil)
var _ app.BusCloserI = (*Client)(nil)
var _ app.BusInstanceI = (*Client)(nil)
var _ app.BusInboxI = (*Client)(nil)
var _ app.BusReplyI = (*Client)(nil)

// SetInstanceKey stamps the host-minted window/embed key on the client;
// every subscription created afterwards carries it (ADR-0188 §SD1). Zero
// means "no instance" (CLI, one-shot bootstrap, tests).
func (inst *Client) SetInstanceKey(key uint64) {
	inst.instanceKey.Store(key)
}

// InstanceKey returns the key set by SetInstanceKey, or 0.
func (inst *Client) InstanceKey() (key uint64) {
	key = inst.instanceKey.Load()
	return
}

// Close releases everything this client acquired: every subscription it
// created is dropped from the router, and the client leaves the router's
// live registry, which is what makes runtime grants (AddCap) die with it.
// Idempotent; every operation afterwards returns ErrClosed.
func (inst *Client) Close() (err error) {
	if !inst.closed.CompareAndSwap(false, true) {
		return
	}
	inst.subMu.Lock()
	ids := make([]uint64, 0, len(inst.subs))
	for id := range inst.subs {
		ids = append(ids, id)
	}
	inst.subs = nil
	inst.subMu.Unlock()
	for _, id := range ids {
		inst.inst.unsubscribe(id)
	}
	inst.inst.dropClient(inst)
	inst.announceClosed()
	return
}

// announceClosed publishes app.SubjectInstanceClosed for a client that
// carried an instance key (ADR-0240 §SD5).
func (inst *Client) announceClosed() {
	key := inst.instanceKey.Load()
	if key == 0 {
		return
	}
	payload, err := buscodec.Encode(instanceclosed.InstanceClosed{At: time.Now().UTC(), AppId: string(inst.appId), InstanceKey: key})
	if err != nil {
		inst.inst.log.Warn().Err(err).Str("app", string(inst.appId)).Msg("inprocbus: encode instance-closed")
		return
	}
	if _, pubErr := inst.inst.publish(inst.appId, key, app.SubjectInstanceClosed, "", payload); pubErr != nil {
		inst.inst.log.Warn().Err(pubErr).Str("app", string(inst.appId)).Msg("inprocbus: announce instance-closed")
	}
}

// IsClosed reports whether Close has run.
func (inst *Client) IsClosed() (closed bool) {
	closed = inst.closed.Load()
	return
}

func (inst *Client) trackSub(id uint64, pattern string, isInbox bool) (accepted bool) {
	inst.subMu.Lock()
	defer inst.subMu.Unlock()
	if inst.subs == nil {
		return
	}
	inst.subs[id] = trackedSub{pattern: pattern, isInbox: isInbox}
	accepted = true
	return
}

func (inst *Client) untrackSub(id uint64) {
	inst.subMu.Lock()
	defer inst.subMu.Unlock()
	if inst.subs != nil {
		delete(inst.subs, id)
	}
}

// SubscriptionCount is the number of subscriptions this client currently
// holds (reply inboxes of in-flight Requests excluded).
func (inst *Client) SubscriptionCount() (n int) {
	inst.subMu.Lock()
	defer inst.subMu.Unlock()
	n = len(inst.subs)
	return
}

func (inst *Client) auditDenied(subject string, payloadLen int) {
	sink := inst.inst.currentAuditSink()
	if sink == nil {
		return
	}
	sink.Record(audit.AuditRecord{
		AppId:        inst.appId,
		InstanceKey:  inst.instanceKey.Load(),
		Subject:      subject,
		Result:       audit.AuditResultDenied,
		RequestSizeB: uint32(payloadLen),
		Ts:           time.Now(),
	})
}

func (inst *Client) Publish(subject string, payload []byte) (err error) {
	if inst.closed.Load() {
		err = eb.Build().Str("subject", subject).Str("appId", string(inst.appId)).
			Errorf("bus publish: %w", ErrClosed)
		return
	}
	if err = ValidateSubject(subject); err != nil {
		err = eh.Errorf("bus publish: %w", err)
		return
	}
	if !inst.canPublish(subject) {
		inst.auditDenied(subject, len(payload))
		err = eb.Build().Str("subject", subject).Str("appId", string(inst.appId)).
			Errorf("bus publish denied: %w", ErrPermissionViolation)
		return
	}
	_, err = inst.inst.publish(inst.appId, inst.instanceKey.Load(), subject, "", payload)
	if err != nil {
		err = eh.Errorf("bus publish: %w", err)
	}
	return
}

// Reply answers a request message on its capability-bound, one-shot reply
// inbox without requiring an ambient _INBOX.> publish capability. Refuses
// non-inbox, malformed, unknown, unauthorized, or already-answered inboxes
// with ErrPermissionViolation.
func (inst *Client) Reply(msg *app.Msg, payload []byte) (err error) {
	if inst.closed.Load() {
		err = eb.Build().Str("appId", string(inst.appId)).Errorf("bus reply: %w", ErrClosed)
		return
	}
	if msg == nil || msg.Reply == "" {
		err = eb.Build().Str("appId", string(inst.appId)).Errorf("bus reply: empty reply subject")
		return
	}
	if !strings.HasPrefix(msg.Reply, InboxPrefix) || ValidateSubject(msg.Reply) != nil {
		inst.auditDenied(msg.Reply, len(payload))
		err = eb.Build().Str("subject", msg.Reply).Str("appId", string(inst.appId)).
			Errorf("bus reply denied: invalid inbox target: %w", ErrPermissionViolation)
		return
	}
	_, err = inst.inst.publishReply(inst.appId, inst.instanceKey.Load(), msg.Reply, payload)
	if err != nil {
		if errors.Is(err, ErrPermissionViolation) {
			inst.auditDenied(msg.Reply, len(payload))
			err = eb.Build().Str("subject", msg.Reply).Str("appId", string(inst.appId)).
				Errorf("bus reply denied: %w", err)
			return
		}
		err = eh.Errorf("bus reply: %w", err)
	}
	return
}

// AppId returns the identity associated with this client.
func (inst *Client) AppId() (id app.AppIdT) {
	id = inst.appId
	return
}

// AddCap extends the client's permission set with an additional validated
// SubjectFilter. Structurally malformed patterns or invalid directions are
// rejected with a warning.
func (inst *Client) AddCap(filter app.SubjectFilter) {
	if err := ValidatePattern(filter.Pattern); err != nil || !filter.Direction.IsValid() {
		inst.inst.log.Warn().Str("app", string(inst.appId)).Str("pattern", filter.Pattern).
			Uint8("direction", uint8(filter.Direction)).Msg("inprocbus: ignoring invalid AddCap filter")
		return
	}
	inst.capsMu.Lock()
	defer inst.capsMu.Unlock()
	inst.caps = append(inst.caps, filter)
}

// RemoveCap drops every SubjectFilter whose Pattern equals pattern (all
// directions) and tears down every active non-inbox subscription no longer
// covered by remaining caps.
func (inst *Client) RemoveCap(pattern string) (removed int) {
	return inst.RemoveCapDir(pattern, app.CapDirectionBoth)
}

// RemoveCapDir strips the direction bits in dir from every SubjectFilter whose
// Pattern equals pattern and atomically unsubscribes any active non-inbox
// subscription no longer covered by the remaining caps (membrane revocation).
func (inst *Client) RemoveCapDir(pattern string, dir app.CapDirectionE) (removed int) {
	if !dir.IsValid() {
		return 0
	}
	inst.capsMu.Lock()
	defer inst.capsMu.Unlock()
	kept := inst.caps[:0]
	for _, c := range inst.caps {
		if c.Pattern == pattern && c.Direction&dir != 0 {
			removed++
			rem := c.Direction &^ dir
			if rem != 0 {
				c.Direction = rem
				kept = append(kept, c)
			}
			continue
		}
		kept = append(kept, c)
	}
	for i := len(kept); i < len(inst.caps); i++ {
		inst.caps[i] = app.SubjectFilter{}
	}
	inst.caps = kept
	if removed == 0 {
		return 0
	}
	var revoked []uint64
	inst.subMu.Lock()
	for id, s := range inst.subs {
		if s.isInbox {
			continue
		}
		if !SubjectAllowed(inst.caps, s.pattern, app.CapDirectionSub) {
			delete(inst.subs, id)
			revoked = append(revoked, id)
		}
	}
	inst.subMu.Unlock()
	for _, id := range revoked {
		inst.inst.unsubscribe(id)
	}
	return removed
}

// Caps returns a snapshot of the current subject-filter set. Returned slice
// is a copy; callers may not assume it tracks subsequent AddCap calls.
func (inst *Client) Caps() (caps []app.SubjectFilter) {
	inst.capsMu.RLock()
	defer inst.capsMu.RUnlock()
	caps = make([]app.SubjectFilter, len(inst.caps))
	copy(caps, inst.caps)
	return
}

// ClientCapsOf returns a snapshot of the live bus caps held by the client
// identified by (appId, instanceKey) on the same Inst. Services use it to
// enforce scoped sub-capabilities (such as job-kind prefixes) against the
// sender's verified client grants.
func (inst *Client) ClientCapsOf(appId app.AppIdT, instanceKey uint64) (caps []app.SubjectFilter, ok bool) {
	peer, found := inst.inst.ClientByInstance(appId, instanceKey)
	if !found {
		return nil, false
	}
	return peer.Caps(), true
}

func (inst *Client) Subscribe(subject string, handler app.MsgHandlerFunc) (unsubscribe func(), err error) {
	if inst.closed.Load() {
		err = eb.Build().Str("subject", subject).Str("appId", string(inst.appId)).
			Errorf("bus subscribe: %w", ErrClosed)
		return
	}
	if err = ValidatePattern(subject); err != nil {
		err = eh.Errorf("bus subscribe: %w", err)
		return
	}
	// Hold capsMu.RLock across the cap check, router subscribe, and tracking
	// insert so RemoveCapDir cannot race Subscribe and leave an uncovered
	// subscription alive.
	inst.capsMu.RLock()
	if !SubjectAllowed(inst.caps, subject, app.CapDirectionSub) {
		inst.capsMu.RUnlock()
		inst.auditDenied(subject, 0)
		err = eb.Build().Str("subject", subject).Str("appId", string(inst.appId)).
			Errorf("bus subscribe denied: %w", ErrPermissionViolation)
		return
	}
	var id uint64
	id, err = inst.inst.subscribe(inst.appId, inst.instanceKey.Load(), subject, handler)
	if err != nil {
		inst.capsMu.RUnlock()
		err = eh.Errorf("bus subscribe: %w", err)
		return
	}
	if !inst.trackSub(id, subject, false) {
		inst.capsMu.RUnlock()
		inst.inst.unsubscribe(id)
		err = eb.Build().Str("subject", subject).Str("appId", string(inst.appId)).
			Errorf("bus subscribe: %w", ErrClosed)
		return
	}
	inst.capsMu.RUnlock()
	unsubscribe = func() {
		inst.untrackSub(id)
		inst.inst.unsubscribe(id)
	}
	return
}

// SubscribeInbox implements [app.BusInboxI]: a fresh inbox from the
// allocator Request uses, subscribed through the same internal path that
// bypasses the cap check, and tracked so Close releases it.
func (inst *Client) SubscribeInbox(handler app.MsgHandlerFunc) (inbox string, unsubscribe func(), err error) {
	if inst.closed.Load() {
		err = eb.Build().Str("appId", string(inst.appId)).Errorf("bus inbox: %w", ErrClosed)
		return
	}
	inbox = inst.allocateInbox()
	var id uint64
	id, err = inst.inst.subscribeInbox(inst.appId, inst.instanceKey.Load(), inbox, handler)
	if err != nil {
		err = eh.Errorf("bus inbox: %w", err)
		return
	}
	if !inst.trackSub(id, inbox, true) {
		inst.inst.unsubscribe(id)
		err = eb.Build().Str("appId", string(inst.appId)).Errorf("bus inbox: %w", ErrClosed)
		return
	}
	unsubscribe = func() {
		inst.untrackSub(id)
		inst.inst.unsubscribe(id)
	}
	return
}

// InboxHeldBy says whether inbox is subscribed, by name, by that app
// instance. A service checks it before publishing to an inbox a request
// named (ADR-0286 §SD2): a client that learned another's reply inbox — any
// subscriber to a request's subject sees it — must not have the service
// write into it.
func (inst *Client) InboxHeldBy(inbox string, appId app.AppIdT, instanceKey uint64) bool {
	return strings.HasPrefix(inbox, InboxPrefix) && inst.inst.heldBy(inbox, appId, instanceKey)
}

// Request waits under ctx: ctx's deadline, when it has one, is the wait;
// a ctx without one waits the Inst's configured default.
//
// What a requester may rely on (ADR-0386):
//
//   - A subject no subscription matches fails at once with ErrNoResponders.
//   - The wait is bounded. The subscribers run on a goroutine of the
//     request's own, in subscription order, so a handler that blocks holds
//     that goroutine and not the requester; when the wait runs out the
//     requester gets ErrTimeout (wrapping context.DeadlineExceeded when the
//     wait was ctx's deadline) and a later reply is dropped. A ctx
//     cancelled first fails the request with ctx's cause.
//   - When every handler returns within the wait, Request returns after
//     they all have, as a publish does: a handler's effects before it
//     returned are visible to the requester. A reply a handler sends later,
//     from a goroutine of its own, is still waited for.
//   - The handlers see the request's ctx, bounded by the wait, as
//     app.Msg.Context; it ends when Request returns.
//
// What a handler must not do inline: block on I/O that does not end with
// its message's Context. It answers from a goroutine of its own instead,
// or the requester sees ErrTimeout while the handler runs on.
func (inst *Client) Request(ctx context.Context, subject string, payload []byte) (reply []byte, err error) {
	var d time.Duration
	deadline, ctxBound := ctx.Deadline()
	if ctxBound {
		if d = time.Until(deadline); d <= 0 {
			return inst.cancelledRequest(ctx, subject)
		}
	}
	return inst.request(ctx, subject, payload, d, ctxBound)
}

func (inst *Client) request(ctx context.Context, subject string, payload []byte, d time.Duration, ctxBound bool) (reply []byte, err error) {
	if d <= 0 {
		d = inst.inst.currentRequestTimeout()
	}
	start := time.Now()
	defer func() {
		sink := inst.inst.currentAuditSink()
		if sink == nil {
			return
		}
		result := audit.AuditResultOk
		if err != nil {
			switch {
			case errors.Is(err, ErrPermissionViolation):
				result = audit.AuditResultDenied
			case errors.Is(err, ErrTimeout), errors.Is(err, context.DeadlineExceeded):
				result = audit.AuditResultTimeout
			default:
				result = audit.AuditResultError
			}
		}
		sink.Record(audit.AuditRecord{
			AppId:         inst.appId,
			InstanceKey:   inst.instanceKey.Load(),
			Subject:       subject,
			Result:        result,
			LatencyMs:     uint32(time.Since(start).Milliseconds()),
			RequestSizeB:  uint32(len(payload)),
			ResponseSizeB: uint32(len(reply)),
			Ts:            start,
		})
	}()
	if inst.closed.Load() {
		err = eb.Build().Str("subject", subject).Str("appId", string(inst.appId)).
			Errorf("bus request: %w", ErrClosed)
		return
	}
	err = ValidateSubject(subject)
	if err != nil {
		err = eh.Errorf("bus request: publish: %w", err)
		return
	}
	if !inst.canPublish(subject) {
		err = eb.Build().Str("subject", subject).Str("appId", string(inst.appId)).
			Errorf("bus request denied: %w", ErrPermissionViolation)
		return
	}
	matched := inst.inst.matching(subject)
	if len(matched) == 0 {
		err = eb.Build().Str("subject", subject).Errorf("bus request: %w", ErrNoResponders)
		return
	}
	inbox := inst.allocateInbox()
	replyCh := make(chan []byte, 1)
	var inboxId uint64
	inboxId, err = inst.inst.subscribeRequestInbox(inst.appId, inst.instanceKey.Load(), inbox, matched, func(msg *app.Msg) {
		select {
		case replyCh <- msg.Payload:
		default:
		}
	})
	if err != nil {
		err = eh.Errorf("bus request: inbox subscribe: %w", err)
		return
	}
	defer inst.inst.unsubscribe(inboxId)
	timer := time.NewTimer(d)
	defer timer.Stop()
	dispatched := make(chan struct{})
	// The handlers do the request's I/O under the requester's ctx bounded by
	// the wait; it ends when this call returns (app.Msg.Context).
	hctx, hcancel := context.WithTimeout(ctx, d)
	defer hcancel()
	msg := newMsg(inst.appId, inst.instanceKey.Load(), subject, inbox, payload).WithContext(hctx)
	msg.RequesterGoroutine = goroutineId()
	go func() {
		defer close(dispatched)
		inst.inst.dispatch(matched, msg)
	}()
	// First the handlers return, so a requester sees what they did before
	// they returned; then a reply sent later still has until d.
	select {
	case <-dispatched:
	case <-timer.C:
		return inst.lateReply(replyCh, subject, ctxBound)
	case <-ctx.Done():
		return inst.cancelledRequest(ctx, subject)
	}
	select {
	case reply = <-replyCh:
		return
	case <-timer.C:
		return inst.lateReply(replyCh, subject, ctxBound)
	case <-ctx.Done():
		return inst.cancelledRequest(ctx, subject)
	}
}

// lateReply takes a reply that arrived as the wait ran out, or answers
// ErrTimeout — wrapping context.DeadlineExceeded when the wait was the
// requester's ctx deadline.
func (inst *Client) lateReply(replyCh <-chan []byte, subject string, ctxBound bool) (reply []byte, err error) {
	select {
	case reply = <-replyCh:
		return
	default:
	}
	if ctxBound {
		err = eb.Build().Str("subject", subject).Errorf("bus request: %w: %w", ErrTimeout, context.DeadlineExceeded)
		return
	}
	err = eb.Build().Str("subject", subject).Errorf("bus request: %w", ErrTimeout)
	return
}

func (inst *Client) cancelledRequest(ctx context.Context, subject string) (reply []byte, err error) {
	cause := context.Cause(ctx)
	if cause == nil {
		cause = context.DeadlineExceeded
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		err = eb.Build().Str("subject", subject).Errorf("bus request: %w: %w", ErrTimeout, cause)
		return
	}
	err = eb.Build().Str("subject", subject).Errorf("bus request: %w", cause)
	return
}

// goroutineId is the calling goroutine's id, read from the header
// runtime.Stack writes ("goroutine N [...]"); 0 if it cannot be parsed.
func goroutineId() (id uint64) {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	s, ok := strings.CutPrefix(string(buf[:n]), "goroutine ")
	if !ok {
		return
	}
	if i := strings.IndexByte(s, ' '); i > 0 {
		id, _ = strconv.ParseUint(s[:i], 10, 64)
	}
	return
}

func (inst *Client) allocateInbox() (inbox string) {
	n := inst.inboxN.Add(1)
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		panic("inprocbus: crypto/rand failed: " + err.Error())
	}
	inbox = InboxPrefix + hex.EncodeToString(nonce[:]) + "." + strconv.FormatUint(n, 36)
	return
}

func (inst *Client) canPublish(subject string) (ok bool) {
	inst.capsMu.RLock()
	defer inst.capsMu.RUnlock()
	ok = SubjectAllowed(inst.caps, subject, app.CapDirectionPub)
	return
}

func (inst *Client) canSubscribe(subject string) (ok bool) {
	inst.capsMu.RLock()
	defer inst.capsMu.RUnlock()
	ok = SubjectAllowed(inst.caps, subject, app.CapDirectionSub)
	return
}
