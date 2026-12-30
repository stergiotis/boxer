package inprocbus

import (
	"sync"
	"time"

	"github.com/rs/zerolog"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/audit"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/ph"
)

// DefaultRequestTimeout is the wait Request applies before returning
// ErrTimeout. Mirrors the NATS Go client default order of magnitude.
const DefaultRequestTimeout = 5 * time.Second

// Inst is the process-wide subject router. Apps don't talk to Inst directly;
// they receive permissioned clients via NewClient. Inst owns the
// subscription table, the client registry, and routes published messages
// by pattern match.
//
// The client registry holds the LIVE clients of each app id in creation
// order (ADR-0188 §SD1): a window mints one client, and closing that client
// removes it, so a privileged lookup by app id (the cap broker, the fs
// Powerbox) always lands on the newest client that is still open rather
// than on one whose window has been reaped.
type Inst struct {
	mu             sync.RWMutex
	subs           []*subscription
	replyInboxes   map[string]*replyInboxEntry
	clients        map[app.AppIdT][]*Client
	nextId         uint64
	requestTimeout time.Duration
	log            zerolog.Logger

	auditMu   sync.RWMutex
	auditSink audit.AuditSinkI
}

type responderKey struct {
	appId       app.AppIdT
	instanceKey uint64
}

type replyInboxEntry struct {
	subId      uint64
	responders map[responderKey]struct{}
	oneShot    bool
	used       bool
}

type subscription struct {
	id      uint64
	pattern string
	appId   app.AppIdT
	// instanceKey is the host-minted window/embed key of the client that
	// subscribed (0 when the client was minted without one). It is what
	// lets the live `subscriptions` table (ADR-0188 §SD4) attribute a
	// subscription to one window when several windows share an app id.
	instanceKey uint64
	handler     app.MsgHandlerFunc
}

// NewInst returns a fresh router. log receives internal diagnostics; pass
// zerolog.Nop() in tests to silence.
func NewInst(log zerolog.Logger) (inst *Inst) {
	inst = &Inst{
		replyInboxes:   make(map[string]*replyInboxEntry),
		clients:        make(map[app.AppIdT][]*Client),
		requestTimeout: DefaultRequestTimeout,
		log:            log,
	}
	return
}

// SetRequestTimeout overrides DefaultRequestTimeout for Request waits. Useful
// for tests that need quick failure paths.
func (inst *Inst) SetRequestTimeout(d time.Duration) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.requestTimeout = d
}

// NewClient returns a Client rooted at this Inst with the given app identity
// and subject permission set. Structurally malformed patterns or invalid
// directions are dropped with a warning rather than stored. Close removes a
// client from the registry and releases all subscriptions it created.
func (inst *Inst) NewClient(appId app.AppIdT, caps []app.SubjectFilter) (c *Client) {
	// Copy and sanitize: AddCap and RemoveCap mutate in place, and the
	// caller's slice is usually a shared manifest.
	valid := make([]app.SubjectFilter, 0, len(caps))
	for _, f := range caps {
		if err := ValidatePattern(f.Pattern); err != nil || !f.Direction.IsValid() {
			inst.log.Warn().Str("app", string(appId)).Str("pattern", f.Pattern).
				Uint8("direction", uint8(f.Direction)).Msg("inprocbus: dropping invalid capability filter")
			continue
		}
		valid = append(valid, f)
	}
	c = &Client{
		inst:  inst,
		appId: appId,
		caps:  valid,
		subs:  make(map[uint64]trackedSub),
	}
	inst.mu.Lock()
	inst.clients[appId] = append(inst.clients[appId], c)
	inst.mu.Unlock()
	return
}

// NewServiceClient returns a Client for an internal runtime service that
// subscribes to subPatterns (CapDirectionSub only) plus any optional extraCaps
// it publishes on. The service answers requests via Client.Reply without
// needing an ambient _INBOX.> publish capability.
func (inst *Inst) NewServiceClient(appId app.AppIdT, extraCaps []app.SubjectFilter, subPatterns ...string) (c *Client) {
	caps := make([]app.SubjectFilter, 0, len(extraCaps)+len(subPatterns))
	caps = append(caps, extraCaps...)
	for _, p := range subPatterns {
		caps = append(caps, app.SubjectFilter{
			Pattern:   p,
			Direction: app.CapDirectionSub,
			Reason:    string(appId) + ": serve " + p,
		})
	}
	return inst.NewClient(appId, caps)
}

// dropClient removes c from the live-client registry; a no-op when c was
// already dropped. Called by Client.Close under no lock of its own.
func (inst *Inst) dropClient(c *Client) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	live := inst.clients[c.appId]
	for i, x := range live {
		if x == c {
			live = append(live[:i], live[i+1:]...)
			break
		}
	}
	if len(live) == 0 {
		delete(inst.clients, c.appId)
	} else {
		inst.clients[c.appId] = live
	}
}

// LiveClients returns a snapshot of every client that has been minted and
// not closed, in creation order per app id. It is the read surface of the
// `client_caps` introspection table (ADR-0188 §SD4).
func (inst *Inst) LiveClients() (cs []*Client) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	for _, live := range inst.clients {
		cs = append(cs, live...)
	}
	return
}

// SubscriptionInfo is one row of the live subscription table (ADR-0188
// §SD4): who holds which pattern, attributed to a window when the client
// carried an instance key.
type SubscriptionInfo struct {
	Id          uint64
	AppId       app.AppIdT
	InstanceKey uint64
	Pattern     string
}

// Subscriptions returns a snapshot of the subscription table. Reply inboxes
// allocated by in-flight Requests are included — they are subscriptions
// like any other and disappear when the request completes.
func (inst *Inst) Subscriptions() (rows []SubscriptionInfo) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	rows = make([]SubscriptionInfo, 0, len(inst.subs))
	for _, s := range inst.subs {
		rows = append(rows, SubscriptionInfo{
			Id:          s.id,
			AppId:       s.appId,
			InstanceKey: s.instanceKey,
			Pattern:     s.pattern,
		})
	}
	return
}

// HasSubscriber reports whether a message published on subject would reach
// at least one subscription. A publisher uses it to skip producing a value
// no one would receive.
func (inst *Inst) HasSubscriber(subject string) (ok bool) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	for _, s := range inst.subs {
		if Match(s.pattern, subject) {
			ok = true
			return
		}
	}
	return
}

var _ app.BusProvider = (*Inst)(nil)

// NewBusClient satisfies app.BusProvider, minting a per-app client as
// app.BusI. The error is always nil (NewClient cannot fail); the signature
// matches the interface so NATS providers can surface dial errors.
func (inst *Inst) NewBusClient(appId app.AppIdT, caps []app.SubjectFilter) (bus app.BusI, err error) {
	bus = inst.NewClient(appId, caps)
	return
}

// ClientByAppId returns the newest live Client created via NewClient for
// the given AppId. Used by the cap broker to mutate a target app's caps
// after a grant. Grants stay addressed to an app id — the wire carries no
// instance key — so with several windows open the newest one receives the
// grant (recorded as pre-existing in ADR-0188).
func (inst *Inst) ClientByAppId(appId app.AppIdT) (c *Client, ok bool) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	live := inst.clients[appId]
	if len(live) == 0 {
		return
	}
	c = live[len(live)-1]
	ok = true
	return
}

// ClientByInstance returns the live Client of appId whose instance key is
// key: the one window a message came from (app.Msg.SenderInstance). A key
// of 0 names no window, so the lookup falls back to ClientByAppId. A
// non-zero key that matches no live client answers ok=false rather than
// another window of the same app, so a grant meant for a closed window
// lands nowhere.
func (inst *Inst) ClientByInstance(appId app.AppIdT, key uint64) (c *Client, ok bool) {
	if key == 0 {
		return inst.ClientByAppId(appId)
	}
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	for _, x := range inst.clients[appId] {
		if x.InstanceKey() == key {
			c, ok = x, true
			return
		}
	}
	return
}

// publish dispatches a message to all matching subscriptions, on the
// caller's goroutine and in subscription order. n is the number of handlers
// invoked; sender and senderInstance are recorded on the Msg so handlers can
// identify the originating app — and, since ADR-0191 §SD2, the originating
// window — without inspecting payload.
func (inst *Inst) publish(sender app.AppIdT, senderInstance uint64, subject, reply string, payload []byte) (n int, err error) {
	err = ValidateSubject(subject)
	if err != nil {
		return
	}
	matched := inst.matching(subject)
	inst.dispatch(matched, newMsg(sender, senderInstance, subject, reply, payload))
	n = len(matched)
	return
}

// matching is a snapshot of the subscriptions subject reaches.
func (inst *Inst) matching(subject string) (matched []*subscription) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	for _, s := range inst.subs {
		if Match(s.pattern, subject) {
			matched = append(matched, s)
		}
	}
	return
}

func newMsg(sender app.AppIdT, senderInstance uint64, subject, reply string, payload []byte) (msg *app.Msg) {
	return &app.Msg{
		Subject:        subject,
		Reply:          reply,
		Sender:         sender,
		SenderInstance: senderInstance,
		Payload:        payload,
	}
}

// dispatch runs each handler in turn. A panicking handler is logged at Error
// level with the panic site's stack, and the handlers after it still run:
// one subscriber's bug does not end the publisher or the process (ADR-0386).
func (inst *Inst) dispatch(matched []*subscription, msg *app.Msg) {
	for _, s := range matched {
		inst.callHandler(s, msg)
	}
}

func (inst *Inst) callHandler(s *subscription, msg *app.Msg) {
	defer func() {
		if r := recover(); r != nil {
			inst.log.Error().Err(ph.ConvertPanicToError(r)).
				Str("subject", msg.Subject).Str("pattern", s.pattern).Str("app", string(s.appId)).
				Msg("inprocbus: a handler panicked")
		}
	}()
	s.handler(msg)
}

func (inst *Inst) subscribe(appId app.AppIdT, instanceKey uint64, pattern string, handler app.MsgHandlerFunc) (id uint64, err error) {
	if handler == nil {
		err = eh.Errorf("subscribe: nil handler")
		return
	}
	err = ValidatePattern(pattern)
	if err != nil {
		return
	}
	inst.mu.Lock()
	inst.nextId++
	id = inst.nextId
	inst.subs = append(inst.subs, &subscription{
		id:          id,
		pattern:     pattern,
		appId:       appId,
		instanceKey: instanceKey,
		handler:     handler,
	})
	inst.mu.Unlock()
	return
}

func (inst *Inst) subscribeInbox(appId app.AppIdT, instanceKey uint64, inbox string, handler app.MsgHandlerFunc) (id uint64, err error) {
	if handler == nil {
		err = eh.Errorf("subscribe: nil handler")
		return
	}
	err = ValidateSubject(inbox)
	if err != nil {
		return
	}
	inst.mu.Lock()
	inst.nextId++
	id = inst.nextId
	inst.subs = append(inst.subs, &subscription{
		id:          id,
		pattern:     inbox,
		appId:       appId,
		instanceKey: instanceKey,
		handler:     handler,
	})
	inst.mu.Unlock()
	return
}

func (inst *Inst) subscribeRequestInbox(appId app.AppIdT, instanceKey uint64, inbox string, matched []*subscription, handler app.MsgHandlerFunc) (id uint64, err error) {
	if handler == nil {
		err = eh.Errorf("subscribe: nil handler")
		return
	}
	err = ValidateSubject(inbox)
	if err != nil {
		return
	}
	responders := make(map[responderKey]struct{}, len(matched))
	for _, s := range matched {
		responders[responderKey{appId: s.appId, instanceKey: s.instanceKey}] = struct{}{}
	}
	inst.mu.Lock()
	inst.nextId++
	id = inst.nextId
	inst.subs = append(inst.subs, &subscription{
		id:          id,
		pattern:     inbox,
		appId:       appId,
		instanceKey: instanceKey,
		handler:     handler,
	})
	inst.replyInboxes[inbox] = &replyInboxEntry{
		subId:      id,
		responders: responders,
		oneShot:    true,
	}
	inst.mu.Unlock()
	return
}

func (inst *Inst) publishReply(sender app.AppIdT, senderInstance uint64, inbox string, payload []byte) (n int, err error) {
	err = ValidateSubject(inbox)
	if err != nil {
		return
	}
	inst.mu.Lock()
	entry, ok := inst.replyInboxes[inbox]
	if !ok {
		inst.mu.Unlock()
		return 0, ErrPermissionViolation
	}
	if _, allowed := entry.responders[responderKey{appId: sender, instanceKey: senderInstance}]; !allowed {
		inst.mu.Unlock()
		return 0, ErrPermissionViolation
	}
	if entry.oneShot && entry.used {
		inst.mu.Unlock()
		return 0, ErrPermissionViolation
	}
	var target *subscription
	for _, s := range inst.subs {
		if s.id == entry.subId {
			target = s
			break
		}
	}
	if target == nil {
		inst.mu.Unlock()
		return 0, ErrPermissionViolation
	}
	if entry.oneShot {
		entry.used = true
	}
	inst.mu.Unlock()
	inst.callHandler(target, newMsg(sender, senderInstance, inbox, "", payload))
	return 1, nil
}

// heldBy says whether the app instance holds a subscription to exactly
// subject.
func (inst *Inst) heldBy(subject string, appId app.AppIdT, instanceKey uint64) bool {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	for _, s := range inst.subs {
		if s.pattern == subject && s.appId == appId && s.instanceKey == instanceKey {
			return true
		}
	}
	return false
}

func (inst *Inst) unsubscribe(id uint64) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for i, s := range inst.subs {
		if s.id == id {
			if cur, ok := inst.replyInboxes[s.pattern]; ok && cur.subId == id {
				delete(inst.replyInboxes, s.pattern)
			}
			inst.subs = append(inst.subs[:i], inst.subs[i+1:]...)
			return
		}
	}
}

func (inst *Inst) currentRequestTimeout() (d time.Duration) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	d = inst.requestTimeout
	return
}

// SetAuditSink installs an audit.AuditSinkI that receives one AuditRecord
// per Client.Request. Pass nil to disable auditing. Concurrent-safe.
func (inst *Inst) SetAuditSink(sink audit.AuditSinkI) {
	inst.auditMu.Lock()
	inst.auditSink = sink
	inst.auditMu.Unlock()
}

func (inst *Inst) currentAuditSink() (sink audit.AuditSinkI) {
	inst.auditMu.RLock()
	defer inst.auditMu.RUnlock()
	sink = inst.auditSink
	return
}
