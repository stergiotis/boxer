package persist

import (
	"context"
	"strings"

	"github.com/rs/zerolog"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// ServiceAppId is the synthetic AppId the persist service registers under.
const ServiceAppId app.AppIdT = "runtime.persist"

// Service is the subject handler for runtime.persist.>. On each request it
// parses the subject for (alias, key, op), dispatches to the backend, and
// publishes a PersistReply on the request's inbox.
type Service struct {
	inst      *inprocbus.Inst
	backend   StorageBackendI
	reg       *app.Registry
	busClient *inprocbus.Client
	unsub     func()
	log       zerolog.Logger
}

// NewService constructs and subscribes a Service. The caller MUST invoke
// Close to release the subscription. A nil backend errors at construction.
func NewService(inst *inprocbus.Inst, log zerolog.Logger, backend StorageBackendI) (s *Service, err error) {
	if inst == nil {
		err = eh.Errorf("persist: nil inst")
		return
	}
	if backend == nil {
		err = eh.Errorf("persist: nil backend")
		return
	}
	s = &Service{
		inst:    inst,
		backend: backend,
		reg:     app.DefaultRegistry,
		log:     log.With().Str("app", string(ServiceAppId)).Logger(),
	}
	s.busClient = inst.NewServiceClient(ServiceAppId, nil, SubjectPrefix+">")
	s.unsub, err = s.busClient.Subscribe(SubjectPrefix+">", s.handleRequest)
	if err != nil {
		_ = s.busClient.Close()
		err = eh.Errorf("persist: subscribe "+SubjectPrefix+">: %w", err)
		return
	}
	return
}

// SetRegistry configures the app registry consulted for alias ownership and
// PersistedKeys checks. Pass nil to revert to app.DefaultRegistry.
func (inst *Service) SetRegistry(reg *app.Registry) {
	if reg == nil {
		reg = app.DefaultRegistry
	}
	inst.reg = reg
}

// Close releases the subscription and bus client. Safe to call once; further calls no-op.
func (inst *Service) Close() {
	if inst.unsub != nil {
		inst.unsub()
		inst.unsub = nil
	}
	if inst.busClient != nil {
		_ = inst.busClient.Close()
	}
}

func (inst *Service) handleRequest(msg *app.Msg) {
	if msg.Reply == "" {
		inst.log.Warn().Str("subject", msg.Subject).Msg("persist: request without reply, dropping")
		return
	}
	alias, key, op, ok := parsePersistSubject(msg.Subject)
	if !ok {
		inst.replyError(msg, "malformed subject")
		return
	}
	reg := inst.reg
	if reg == nil {
		reg = app.DefaultRegistry
	}
	// Enforce alias ownership: only the app whose alias matches the subject
	// namespace (or the service itself) may read, write, or delete keys there.
	senderAlias := reg.AliasOf(msg.Sender)
	if senderAlias != alias && msg.Sender != ServiceAppId {
		inst.log.Warn().
			Str("sender", string(msg.Sender)).
			Str("senderAlias", senderAlias).
			Str("subjectAlias", alias).
			Msg("persist: sender / subject alias mismatch; refusing")
		inst.replyError(msg, "persist: sender alias "+senderAlias+" cannot access "+alias)
		return
	}
	if m, registered := reg.LookupManifest(msg.Sender); registered && !KeyAllowed(m.PersistedKeys, key) {
		inst.log.Warn().
			Str("sender", string(msg.Sender)).
			Str("key", key).
			Msg("persist: undeclared persisted key; refusing")
		inst.replyError(msg, "persist: key "+key+" is not in PersistedKeys")
		return
	}
	ref := StorageRef{Alias: alias}
	if senderAlias == alias {
		ref.AppId = msg.Sender
		ref.InstanceKey = msg.SenderInstance
	}
	switch op {
	case OpGet:
		inst.handleGet(msg.Context(), msg, ref, key)
	case OpSet:
		inst.handleSet(msg.Context(), msg, ref, key, msg.Payload)
	case OpDelete:
		inst.handleDelete(msg.Context(), msg, ref, key)
	default:
		inst.replyError(msg, "unknown op: "+op)
	}
}

func (inst *Service) handleGet(ctx context.Context, msg *app.Msg, ref StorageRef, key string) {
	value, found, err := inst.backend.Get(ctx, ref, key)
	if err != nil {
		inst.replyError(msg, err.Error())
		return
	}
	inst.reply(msg, PersistReply{Found: found, Value: value})
}

func (inst *Service) handleSet(ctx context.Context, msg *app.Msg, ref StorageRef, key string, value []byte) {
	err := inst.backend.Set(ctx, ref, key, value)
	if err != nil {
		inst.replyError(msg, err.Error())
		return
	}
	inst.reply(msg, PersistReply{})
}

func (inst *Service) handleDelete(ctx context.Context, msg *app.Msg, ref StorageRef, key string) {
	err := inst.backend.Delete(ctx, ref, key)
	if err != nil {
		inst.replyError(msg, err.Error())
		return
	}
	inst.reply(msg, PersistReply{})
}

func (inst *Service) reply(msg *app.Msg, r PersistReply) {
	payload, err := MarshalReply(r)
	if err != nil {
		inst.log.Err(err).Msg("persist: marshal reply")
		return
	}
	err = inst.busClient.Reply(msg, payload)
	if err != nil {
		inst.log.Err(err).Str("reply", msg.Reply).Msg("persist: publish reply")
	}
}

func (inst *Service) replyError(msg *app.Msg, reason string) {
	inst.reply(msg, PersistReply{Error: reason})
}

// parsePersistSubject splits "runtime.persist.{alias}.{key}.{op}" into its
// parts. Returns ok=false when the subject does not conform.
func parsePersistSubject(subject string) (alias, key, op string, ok bool) {
	const want = "runtime.persist."
	if !strings.HasPrefix(subject, want) {
		return
	}
	rest := subject[len(want):]
	tokens := strings.Split(rest, ".")
	if len(tokens) != 3 {
		return
	}
	alias = tokens[0]
	key = tokens[1]
	op = tokens[2]
	if alias == "" || key == "" || op == "" {
		return
	}
	ok = true
	return
}
