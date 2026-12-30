// Package clipboardbroker is the runtime's clipboard Powerbox per ADR-0026
// (Update 2026-05-30). It is the first capability whose mechanism lives on the
// egui draw path rather than in Go: the only way to reach the viewport
// clipboard is egui's Context::copy_text, which runs on the frame thread, off
// the bus. The broker therefore splits the copy into a cold half and a hot
// half.
//
// Cold half (this package): an app publishes a request to runtime.clipboard.write with
// the raw UTF-8 bytes to copy as the payload. The broker enqueues the text and
// replies with an empty ack. The copy is a request/reply — not a fire-and-
// forget publish — specifically so the bus AuditSink records it: the sink fires
// in inprocbus Client.Request, never in Publish (matching NATS core, where a
// bare publish has no acked lifecycle). A Publish-based copy would be invisible
// to the audit trail, defeating the reason the clipboard is a capability.
//
// Hot half (the host frame loop): once per frame the host calls DrainPending
// and emits a CopyTextToClipboard egui opcode for each drained string inside
// the active Ui scope. See windowhost for the bridge; it mirrors how
// fsbroker/pickerbridge couples the off-frame dialog queue to the on-frame
// file picker.
//
// Write-only at v1. Read/paste (egui delivers paste as an event, not a
// synchronous pull) is a separate follow-up.
package clipboardbroker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/cell"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// SubjectWrite is the request subject an app publishes to in order to copy text
// to the viewport clipboard (ADR-0026 §SD3, Update 2026-05-30). The request
// payload is the raw UTF-8 text, or a labelled Payload (ADR-0317 §SD1);
// the reply is an empty ack for raw text and a CopyRecord for a payload.
const SubjectWrite = "runtime.clipboard.write"

// deferred: nothing in the tree asks the broker to resolve a handle yet
// (a paste inside boxer that restores the labels, ADR-0317 §SD3), so a
// handle on the outside clipboard is inert everywhere until a paste path
// calls Resolve.
//
// SubjectResolve answers a copy handle with its payload (ADR-0317 §SD3):
// the request is the handle's id, the reply the encoded payload, or empty
// for a handle the broker does not hold.
const SubjectResolve = "runtime.clipboard.resolve"

// PolicyModeE is how the clipboard policy applies on this host (ADR-0317
// §SD4, ADR-0307 §SD6).
type PolicyModeE uint8

const (
	// PolicyModeRecord records every copy and prevents none: the host the
	// person administers, and the compile-date behaviour.
	PolicyModeRecord PolicyModeE = iota
	// PolicyModeEnforce keeps labelled text above the free tier off the
	// viewport clipboard: it leaves as a handle. An org-managed host.
	PolicyModeEnforce
)

// Policy is the deployment's clipboard policy: the tier up to which
// plaintext may leave freely, the approval path per tier above it, and
// whether the host enforces or records.
type Policy struct {
	FreeTier agentrun.TierE
	Mode     PolicyModeE
	// Approvals is the cell's mapping (ADR-0312 §SD3): under enforcement,
	// a tier on the person's path leaves as a handle the person may
	// resolve inside boxer; every other path above the free tier is
	// refused. Nil is the default mapping.
	Approvals cell.ApprovalPolicy
	// Cell, when set (populated by PolicyOf), supplies the full cell
	// declaration including planted canaries and protected-body shingles
	// enforced by cell.GateExit (ADR-0438 §SD4).
	Cell *cell.Declaration
}

// DefaultPolicy is the compile-date behaviour: every tier free, recorded.
func DefaultPolicy() (p Policy) { return Policy{FreeTier: agentrun.TierRed, Mode: PolicyModeRecord} }

// PolicyOf is the clipboard policy the cell declaration states (ADR-0317
// §SD4): the clipboard's clearance is the free tier, the approvals are
// the cell's, and an organisation-managed host enforces where one the
// person administers records.
func PolicyOf(decl cell.Declaration) (p Policy) {
	d := decl
	p = Policy{FreeTier: decl.Clearances.Clipboard, Mode: PolicyModeRecord, Approvals: decl.Approvals, Cell: &d}
	if decl.Managed {
		p.Mode = PolicyModeEnforce
	}
	return
}

func (inst Policy) decl() (d cell.Declaration) {
	if inst.Cell != nil {
		d = *inst.Cell
	}
	d.Clearances.Clipboard = inst.FreeTier
	if inst.Approvals != nil {
		d.Approvals = inst.Approvals
	}
	d.Managed = inst.Mode == PolicyModeEnforce
	return d
}

// CopyAuditFunc records a copy no journal holds, durably where the host can,
// before the copy is made; an error refuses the copy. rec says how the copy
// is to leave, or that the policy refused it.
type CopyAuditFunc func(ctx context.Context, rec CopyRecord) (err error)

// copyAuditTimeout bounds one CopyAuditFunc call: the person's copy waits
// for it.
const copyAuditTimeout = 10 * time.Second

// Option configures a Service.
type Option func(inst *Service)

// WithCopyAudit gives the service the audit of copies whose run is closed
// (Payload.ClosedRun). Without one such a copy is refused.
func WithCopyAudit(audit CopyAuditFunc) (opt Option) {
	return func(inst *Service) { inst.copyAudit = audit }
}

// maxHandles bounds the handles the broker keeps; the oldest go first.
const maxHandles = 256

// maxRecords bounds the broker's own record of copies; the oldest go
// first. The bus audit and the journal's copy entries are the durable
// record; this is the window's.
const maxRecords = 1024

// ServiceAppId is the synthetic AppId the broker registers under, mirroring
// fsbroker.ServiceAppId ("runtime.fs").
const ServiceAppId app.AppIdT = "runtime.clipboard"

// maxPending bounds the off-frame queue so a pathological copy loop with no
// host draining it (e.g. a headless run where no windowhost exists) cannot grow
// memory without limit. On overflow the oldest entries are dropped — the most
// recent copy is the one the user wants on the clipboard, and within a single
// frame the host emits opcodes in order so the last drained string wins anyway.
// Drops are logged, never silent (ADR-0026 audit posture).
const maxPending = 256

// Service subscribes to runtime.clipboard.write, accumulates requested text off-frame,
// and acks each request so the requester's Request returns and is audited. The
// host frame loop drains the accumulated text via DrainPending and emits the
// egui copy opcode for each entry.
type storedHandle struct {
	payload       Payload
	ownerApp      app.AppIdT
	ownerInstance uint64
}

type Service struct {
	inst        *inprocbus.Inst
	log         zerolog.Logger
	busClient   *inprocbus.Client
	unsub       func()
	unsubRes    func()
	unsubClosed func()
	policy      Policy
	copyAudit   CopyAuditFunc

	mu      sync.Mutex
	pending []string
	// handles are the copies by reference the broker holds, by id, and
	// handleOrder their ids oldest first. Each handle tracks the window
	// instance that minted it so closing that window expires its handles.
	handles     map[string]storedHandle
	handleOrder []string
	// records are the copies the broker made, oldest first, bounded by
	// maxRecords: its own audit beside the bus's, since the bus record
	// names app, subject and bytes and not the label (ADR-0317 §SD1). A
	// raw copy is recorded with the zero label, so every forwarded text
	// has a record behind it (law L20).
	records []CopyRecord
}

// NewService constructs and subscribes the service. The returned Service holds
// a bus client scoped to ServiceAppId with just the subscriptions it needs:
// receive on runtime.clipboard.write, runtime.clipboard.resolve, and
// app.SubjectInstanceClosed.
func NewService(inst *inprocbus.Inst, log zerolog.Logger) (s *Service, err error) {
	return NewServiceWithPolicy(inst, log, DefaultPolicy())
}

// NewServiceWithPolicy is NewService under the deployment's clipboard
// policy.
func NewServiceWithPolicy(inst *inprocbus.Inst, log zerolog.Logger, policy Policy, opts ...Option) (s *Service, err error) {
	if inst == nil {
		err = eh.Errorf("clipboardbroker: nil inst")
		return
	}
	s = &Service{
		inst:    inst,
		log:     log.With().Str("app", string(ServiceAppId)).Logger(),
		policy:  policy,
		handles: make(map[string]storedHandle),
	}
	for _, opt := range opts {
		opt(s)
	}
	s.busClient = inst.NewServiceClient(ServiceAppId, nil, SubjectWrite, SubjectResolve, app.SubjectInstanceClosed)
	s.unsub, err = s.busClient.Subscribe(SubjectWrite, s.handleWrite)
	if err != nil {
		_ = s.busClient.Close()
		err = eh.Errorf("clipboardbroker: subscribe: %w", err)
		return
	}
	s.unsubRes, err = s.busClient.Subscribe(SubjectResolve, s.handleResolve)
	if err != nil {
		s.unsub()
		_ = s.busClient.Close()
		err = eh.Errorf("clipboardbroker: subscribe resolve: %w", err)
		return
	}
	s.unsubClosed, err = s.busClient.Subscribe(app.SubjectInstanceClosed, s.handleInstanceClosed)
	if err != nil {
		s.unsubRes()
		s.unsub()
		_ = s.busClient.Close()
		err = eh.Errorf("clipboardbroker: subscribe instance closed: %w", err)
		return
	}
	return
}

// Close releases the bus subscriptions. Idempotent.
func (inst *Service) Close() {
	if inst.unsub != nil {
		inst.unsub()
		inst.unsub = nil
	}
	if inst.unsubRes != nil {
		inst.unsubRes()
		inst.unsubRes = nil
	}
	if inst.unsubClosed != nil {
		inst.unsubClosed()
		inst.unsubClosed = nil
	}
	if inst.busClient != nil {
		_ = inst.busClient.Close()
	}
}

// Policy is the policy the service runs under.
func (inst *Service) Policy() (p Policy) { return inst.policy }

// Resolve is the payload behind a handle id the broker holds.
func (inst *Service) Resolve(id string) (p Payload, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	h, found := inst.handles[id]
	if !found {
		return p, false
	}
	return h.payload, true
}

// Records are the copies the broker made, oldest first, raw ones with
// the zero label.
func (inst *Service) Records() (records []CopyRecord) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return append([]CopyRecord(nil), inst.records...)
}

// note keeps a record, bounded. The caller holds the mutex.
func (inst *Service) note(rec CopyRecord) {
	inst.records = append(inst.records, rec)
	if over := len(inst.records) - maxRecords; over > 0 {
		inst.records = append([]CopyRecord(nil), inst.records[over:]...)
	}
}

// handle keeps the payload behind a fresh random id, bounded, attributed to the
// owning app and window instance so closing that window expires it. The id
// carries nothing of the content: the string on the outside clipboard
// must not confirm a guess of what it stands for. The caller holds the
// mutex.
func (inst *Service) handle(p Payload, ownerApp app.AppIdT, ownerInstance uint64) (id string) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("clipboardbroker: the random source failed: " + err.Error())
	}
	id = hex.EncodeToString(b[:])
	inst.handles[id] = storedHandle{payload: p, ownerApp: ownerApp, ownerInstance: ownerInstance}
	inst.handleOrder = append(inst.handleOrder, id)
	if len(inst.handleOrder) > maxHandles {
		delete(inst.handles, inst.handleOrder[0])
		copy(inst.handleOrder, inst.handleOrder[1:])
		inst.handleOrder[len(inst.handleOrder)-1] = ""
		inst.handleOrder = inst.handleOrder[:len(inst.handleOrder)-1]
	}
	return
}

// handleInstanceClosed expires every handle minted by a closing window instance.
func (inst *Service) handleInstanceClosed(msg *app.Msg) {
	if msg.Sender == "" || msg.SenderInstance == 0 {
		return
	}
	inst.mu.Lock()
	expired := 0
	kept := inst.handleOrder[:0]
	for _, id := range inst.handleOrder {
		h, ok := inst.handles[id]
		if !ok {
			continue
		}
		if h.ownerApp == msg.Sender && h.ownerInstance == msg.SenderInstance {
			delete(inst.handles, id)
			expired++
			continue
		}
		kept = append(kept, id)
	}
	clear(inst.handleOrder[len(kept):])
	inst.handleOrder = kept
	inst.mu.Unlock()
	if expired > 0 {
		inst.log.Info().Str("app", string(msg.Sender)).Uint64("instance", msg.SenderInstance).Int("expired", expired).
			Msg("clipboardbroker: expired handles for closed instance")
	}
}

// decide is what the policy does with a labelled payload (ADR-0317 §SD3,
// §SD4). Content another model touched (an integrity level above this
// run's own model) copies by reference whatever the mode: a handle is
// how it comes back with its labels, not an exit decision. The tier is
// the exit decision: plaintext at or below the free tier; above it, on a
// host that only records, plaintext with a recorded exit; under
// enforcement a handle for a tier on the person's path and a refusal
// for every other path. Text that this run's own model wrote and that
// carries no tier above the free one copies plaintext with its record:
// an integrity label marks what comes back, not what goes out. A handle
// is not an approval; Approval is set only where one was given, and no
// path gives one here, since the person's approval of a plaintext exit
// is the deferred plugin's dialog (§SD2). The caller holds the mutex.
func (inst *Service) evaluateExit(policy Policy, p Payload, labelled bool) (exitDec cell.ExitDecision, hasExit bool) {
	if !labelled && policy.Cell == nil {
		return exitDec, false
	}
	decl := policy.decl()
	sink := cell.Sink{Kind: cell.SinkKindClipboard, Edge: "viewport", Clearance: policy.FreeTier}
	lbl := p.Label
	if !labelled {
		lbl = agentrun.Label{Level: agentrun.LevelOtherModel}
	}
	return cell.GateExit(context.Background(), cell.ExitRequest{
		Decl:    decl,
		Sink:    sink,
		Label:   lbl,
		Payload: p.Text,
	}), true
}

func (inst *Service) decide(p Payload, ownerApp app.AppIdT, ownerInstance uint64, exitDec cell.ExitDecision) (text string, rec CopyRecord) {
	rec = CopyRecord{Digest: agentrun.ContentDigest(p.Text), Label: p.Label, Level: uint8(p.Label.Level), Tier: uint8(p.Label.Tier), Source: p.Source, Bytes: len(p.Text)}
	if len(exitDec.LeakedScopes) > 0 {
		rec.Refused = true
		rec.Reason = exitDec.Reason
		return "", rec
	}
	above := p.Label.Tier > inst.policy.FreeTier
	handleOnly := slices.ContainsFunc(exitDec.Obligations, func(o cell.Obligation) bool {
		return o.Kind == cell.ObligationKindHandleOnly
	}) || p.Label.Level > agentrun.LevelOwnModel
	if inst.policy.Mode != PolicyModeEnforce {
		if handleOnly {
			rec.Handle, rec.Recorded = HandlePrefix+inst.handle(p, ownerApp, ownerInstance), above
			return rec.Handle, rec
		}
		rec.Plaintext, rec.Recorded = true, above
		return p.Text, rec
	}
	switch exitDec.Decision {
	case harness.DecisionAllow:
		if handleOnly {
			rec.Handle = HandlePrefix + inst.handle(p, ownerApp, ownerInstance)
			return rec.Handle, rec
		}
		rec.Plaintext = true
		return p.Text, rec
	case harness.DecisionAsk:
		rec.Handle = HandlePrefix + inst.handle(p, ownerApp, ownerInstance)
		return rec.Handle, rec
	default:
		rec.Refused = true
		if exitDec.Reason != "" {
			rec.Reason = exitDec.Reason
		} else {
			rec.Reason = p.Label.Tier.String() + " content does not leave by the clipboard (cleared " + inst.policy.FreeTier.String() + "): the approval path for it is " + exitDec.ApprovalPath.String()
		}
		return "", rec
	}
}

// decideRaw is what the policy does with unlabelled text, the legacy
// form: on a host that records it goes as it is, recorded with the zero
// label. Under enforcement its provenance is unknown, and unknown is
// read as content another model may have touched (LevelOtherModel at
// the free tier), so it copies by reference like the rest; a caller that
// knows better labels its payload. Canaries above the clipboard clearance are
// always refused via cell.GateExit. The caller holds the mutex.
func (inst *Service) decideRaw(text string, ownerApp app.AppIdT, ownerInstance uint64, exitDec cell.ExitDecision, hasExit bool) (out string, rec CopyRecord) {
	rec = CopyRecord{Digest: agentrun.ContentDigest(text), Raw: true, Bytes: len(text)}
	if hasExit && len(exitDec.LeakedScopes) > 0 {
		rec.Refused = true
		rec.Reason = exitDec.Reason
		return "", rec
	}
	if inst.policy.Mode != PolicyModeEnforce {
		rec.Plaintext = true
		return text, rec
	}
	p := Payload{Text: text, Label: agentrun.Label{Level: agentrun.LevelOtherModel}}
	rec.Level, rec.Label = uint8(p.Label.Level), p.Label
	rec.Handle = HandlePrefix + inst.handle(p, ownerApp, ownerInstance)
	return rec.Handle, rec
}

// auditClosedRun records a copy from a closed run before it is made. A copy
// that cannot be recorded becomes a refusal, and the handle decide minted
// for it is given up. A copy the policy refused stays refused whatever the
// audit says. The caller does not hold the mutex: the audit may wait on the
// host's store.
func (inst *Service) auditClosedRun(text string, rec CopyRecord) (out string, res CopyRecord) {
	var err error
	if inst.copyAudit == nil {
		err = eh.Errorf("this host has no audit trail for it")
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), copyAuditTimeout)
		defer cancel()
		err = inst.copyAudit(ctx, rec)
	}
	if err == nil {
		return text, rec
	}
	inst.log.Warn().Err(err).Uint64("run", rec.ClosedRun).Msg("clipboardbroker: a copy from a closed run was not recorded")
	if rec.Refused {
		return "", rec
	}
	if id, ok := IsHandle(rec.Handle); ok {
		inst.mu.Lock()
		delete(inst.handles, id)
		inst.handleOrder = slices.DeleteFunc(inst.handleOrder, func(h string) bool { return h == id })
		inst.mu.Unlock()
	}
	rec.Handle, rec.Plaintext, rec.Recorded = "", false, false
	rec.Refused, rec.Reason = true, "the conversation is closed and the copy could not be recorded: "+err.Error()
	return "", rec
}

// DrainPending returns and clears the accumulated copy requests in arrival
// order, then resets the queue. The host frame loop calls this once per frame;
// each returned string becomes one CopyTextToClipboard egui opcode emitted
// inside the active Ui scope. Returns nil when nothing is pending.
func (inst *Service) DrainPending() (texts []string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if len(inst.pending) == 0 {
		return
	}
	texts = inst.pending
	inst.pending = nil
	return
}

// handleWrite enqueues one copy request and acks it. Synchronous-dispatch
// safe: inprocbus calls this on the requester's goroutine after releasing the
// bus lock, and the requester's inbox channel is buffered (cap 1), so acking
// inline cannot deadlock. The service mutex is released before the ack publish
// so no lock is held across a re-entrant bus call.
func (inst *Service) handleWrite(msg *app.Msg) {
	// Defensive self-skip: acks go to _INBOX.* not runtime.clipboard.write, but a
	// future broadcast on the served subject would otherwise loop back in.
	// Mirrors fsbroker's guard.
	if msg.Sender == ServiceAppId {
		return
	}

	p, labelled, derr := DecodePayload(msg.Payload)
	if derr != nil {
		inst.log.Warn().Err(derr).Str("from", string(msg.Sender)).Msg("clipboardbroker: payload refused")
		if msg.Reply != "" {
			if err := inst.replyRecord(msg, CopyRecord{Refused: true, Reason: "the payload does not decode: " + derr.Error()}); err != nil {
				inst.log.Error().Err(err).Msg("clipboardbroker: refusal publish failed")
			}
		}
		return
	}
	inst.mu.Lock()
	policy := inst.policy
	inst.mu.Unlock()
	exitDec, hasExit := inst.evaluateExit(policy, p, labelled)

	inst.mu.Lock()
	var text string
	var rec CopyRecord
	if labelled {
		text, rec = inst.decide(p, msg.Sender, msg.SenderInstance, exitDec)
	} else {
		text, rec = inst.decideRaw(p.Text, msg.Sender, msg.SenderInstance, exitDec, hasExit)
	}
	rec.At, rec.From, rec.FromInstance, rec.ClosedRun = time.Now(), msg.Sender, msg.SenderInstance, p.ClosedRun
	if rec.ClosedRun != 0 {
		inst.mu.Unlock()
		text, rec = inst.auditClosedRun(text, rec)
		inst.mu.Lock()
	}
	inst.note(rec)
	if rec.Refused {
		inst.mu.Unlock()
		inst.log.Warn().Str("from", string(msg.Sender)).Str("label", p.Label.String()).Str("source", p.Source).Str("reason", rec.Reason).Msg("clipboardbroker: copy refused")
		if msg.Reply != "" {
			if err := inst.replyRecord(msg, rec); err != nil {
				inst.log.Error().Err(err).Msg("clipboardbroker: refusal publish failed")
			}
		}
		return
	}
	inst.pending = append(inst.pending, text)
	dropped := 0
	if len(inst.pending) > maxPending {
		dropped = len(inst.pending) - maxPending
		copy(inst.pending, inst.pending[dropped:])
		clear(inst.pending[maxPending:])
		inst.pending = inst.pending[:maxPending]
	}
	depth := len(inst.pending)
	inst.mu.Unlock()

	if dropped > 0 {
		inst.log.Warn().Int("dropped", dropped).Int("max", maxPending).
			Msg("clipboardbroker: pending queue full; dropped oldest copies (no host drain?)")
	}
	ev := inst.log.Info().Str("from", string(msg.Sender)).Int("bytes", len(msg.Payload)).Int("depth", depth)
	if labelled {
		ev = ev.Str("label", p.Label.String()).Str("source", p.Source).Str("digest", rec.Digest).Bool("plaintext", rec.Plaintext).Str("handle", rec.Handle)
	}
	ev.Msg("clipboardbroker: copy enqueued")

	if msg.Reply == "" {
		return
	}
	if !labelled {
		// Empty ack: the requester's Request returns (and is audited) on
		// receipt; the payload carries no information beyond "received".
		if err := inst.busClient.Reply(msg, nil); err != nil {
			inst.log.Error().Err(err).Msg("clipboardbroker: ack publish failed")
		}
		return
	}
	if err := inst.replyRecord(msg, rec); err != nil {
		inst.log.Error().Err(err).Msg("clipboardbroker: ack publish failed")
	}
}

func (inst *Service) replyRecord(msg *app.Msg, rec CopyRecord) (err error) {
	b, err := buscodec.Encode(rec)
	if err != nil {
		return
	}
	return inst.busClient.Reply(msg, b)
}

// handleResolve answers a handle id with its labelled payload, or nothing.
// Rejects unauthenticated senders (empty Sender) and audits every resolution.
func (inst *Service) handleResolve(msg *app.Msg) {
	if msg.Sender == ServiceAppId || msg.Reply == "" {
		return
	}
	if msg.Sender == "" {
		inst.log.Warn().Uint64("instance", msg.SenderInstance).Msg("clipboardbroker: resolve refused for empty sender")
		_ = inst.busClient.Reply(msg, nil)
		return
	}
	id := string(msg.Payload)
	p, ok := inst.Resolve(id)
	var reply []byte
	if ok {
		if b, err := p.Encode(); err == nil {
			reply = b
		}
		inst.log.Info().Str("from", string(msg.Sender)).Uint64("instance", msg.SenderInstance).
			Str("handle", id).Str("label", p.Label.String()).Str("source", p.Source).
			Msg("clipboardbroker: handle resolved")
	} else {
		inst.log.Warn().Str("from", string(msg.Sender)).Uint64("instance", msg.SenderInstance).
			Str("handle", id).Msg("clipboardbroker: handle resolve miss")
	}
	if err := inst.busClient.Reply(msg, reply); err != nil {
		inst.log.Error().Err(err).Msg("clipboardbroker: resolve reply failed")
	}
}
