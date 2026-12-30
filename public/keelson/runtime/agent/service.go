package agent

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/capture"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// Policy holds host-configured adjustments to the dispatcher's default
// confirmation and unattended-approval rules. The zero value enforces the
// strict defaults: taint disables standing consent and unattended
// auto-approval, and test grants refuse consequential commands.
type Policy struct {
	// StandingConsentWhenTainted lists consent classes (for example,
	// app.ConsentClassGit) whose standing grant destinations continue to
	// waive per-call confirmation for consequential operations after the
	// conversation reads untrusted content, provided the call itself does
	// not pass an unread untrusted result reference. The destination must
	// still have been granted explicitly and stay within the task's ceiling.
	StandingConsentWhenTainted []string
	// UnattendedWhenTainted allows unattended mode (when compiled and
	// enabled) to continue deciding requests and widenings within the
	// ceiling after the conversation has read untrusted content.
	UnattendedWhenTainted bool
	// TestGrantsAllowConsented lets headless test grants run consequential
	// operations that are covered by a granted standing-consent
	// destination rather than refusing every consequential call under
	// TestGrants.
	TestGrantsAllowConsented bool
}

// Config is the service's configuration.
type Config struct {
	// Registry is the app registry whose catalogs are served; nil is
	// app.DefaultRegistry.
	Registry *app.Registry
	// Host is the window host whose instances calls reach; nil leaves every
	// service past describe refusing.
	Host HostI
	// Journal verifies the intent entry a call a model asked for names
	// (ADR-0358 §SD7). Nil refuses every such call; a test of what lies
	// behind the check names AcceptAnyIntent.
	Journal IntentCheckerI
	// TestGrants lets request issue a grant without the person's approval
	// (ADR-0269 §SD6 "Test grants"). The host sets it only on the headless
	// host and only when TestGrantsEnv asks for it.
	TestGrants bool
	// Unattended lets the host decide in the person's place (ADR-0298):
	// grant requests and widenings are approved and suggest-mode proposals
	// accepted, within the ceiling; a spent budget, a passed deadline and a
	// consequential command still wait for the person. It takes effect only
	// in a binary built with the boxer_unattended tag (Unattended).
	Unattended bool
	// Policy holds optional host-level overrides to the default taint and
	// test-grant confirmation rules. The zero value enforces strict defaults.
	Policy Policy
	// ModelLocal reports whether the coordinators' model endpoint is local
	// (ADR-0254 §SD3); confined content reaches only a local one. nil
	// treats it as remote.
	ModelLocal func() (local bool)
	// Coordinators are the app ids or subject aliases the person registered
	// as coordinators (CoordinatorsEnv): the only apps whose requests reach
	// the person.
	Coordinators []string
	// Trail is the host's audit trail (ADR-0277): with it the action record
	// and the grant events are also kept on boxer.facts (§SD9). Nil, or a
	// recorder without a backend, keeps only the in-process record.
	Trail *trail.Recorder
	// Deadline is how long a task runs, and how much more time an approved
	// widening of a late task gives; zero is DefaultDeadline (DeadlineEnv).
	Deadline time.Duration
	// RequestTimeout is how long a request waits for the person before it
	// expires; zero is DefaultRequestTimeout (RequestTimeoutEnv).
	RequestTimeout time.Duration
	// Pace is the least time between two visible changes of a paced task
	// (ADR-0280 §SD6); zero is DefaultPace (PaceEnv).
	Pace time.Duration
	// CallsMin and CallsMax bound a new task's call budget, the range of
	// the dialog's slider; zero is DefaultCallsMin and DefaultCallsMax
	// (CallsMinEnv, CallsMaxEnv).
	CallsMin int
	CallsMax int
	// Attention is the host's queue of the person's decisions (ADR-0324,
	// proposed): with it, requests, widenings, confirmations and moderators'
	// questions are admitted through its flood limit and decided in its cards,
	// not in modals. nil keeps the modals.
	Attention *attention.Service
	// ActionsLog, when set, receives every action record as one JSON line,
	// for scoring a run after the host exits (ActionsFileEnv); the headless
	// host sets it.
	ActionsLog io.Writer
	// NotifyRate and NotifyQueue bound notifications (ADR-0411 §SD4): a
	// minute's per sender instance, and the unread a task holds; zero
	// reads BOXER_AGENT_NOTIFY_RATE and BOXER_AGENT_NOTIFY_QUEUE.
	NotifyRate  int
	NotifyQueue int
	// Services are the running services a task may hear (ADR-0411 §SD2);
	// SetServices replaces it once a service host runs.
	Services ServicesI
}

// Service answers `runtime.agent.*` (ADR-0269 §SD3).
type Service struct {
	// ctx is NewService's: the service's lifetime.
	ctx context.Context
	cfg Config
	// captures is the capture service, the PEP every capture passes
	// through (ADR-0281).
	captures  *capture.Service
	busClient *inprocbus.Client
	unsub     func()
	closeOnce sync.Once
	log       zerolog.Logger

	mu sync.Mutex
	// tasks are keyed by grant handle.
	tasks    map[string]*task
	nextCall uint64
	// requests are the decisions the person owes, keyed by request key,
	// in arrival order.
	requests     map[string]*request
	requestOrder []string
	// convLabels holds the monotonically joined dual-lattice DIFC label per
	// conversation, keyed by coordinator, window, and conversation.
	convLabels  map[string]agentrun.Label
	unsubClosed func()
	// leftBy names, per window a task launched and then ended, the task
	// that left it to the person.
	leftBy map[uint64]string
	// forms is, per window that shows what is suggested to it, what it shows
	// (windowforms.go).
	forms map[uint64]*windowForm
	// links keeps the links tasks mint (ADR-0409 §SD7).
	links LinkMinterI

	// helpCache holds the help books served, by app.
	helpMu    sync.Mutex
	helpCache map[app.AppIdT]help.BookI

	recMu   sync.Mutex
	records []ActionRecord
	recHead int

	// events carries what hear queues to the publisher.
	events chan wireEvent
	// services is the service host's list of running services, set once it
	// runs; notifyRates the senders' counts (ADR-0411).
	services    atomic.Pointer[servicesRef]
	notifyRates notifyRate
	eventsDone  chan struct{}

	// moderation is the moderators' levers and questions (ADR-0300 §SD8,
	// §SD9).
	moderation moderation
	// actionEvents publishes each action record (ADR-0302 §SD2).
	actionEvents actionQueue
}

// NewService subscribes the service. The caller MUST invoke Close. ctx is
// the service's lifetime: the work it does on no caller's behalf — an
// approved proposal or a held request routed later — runs under it.
func NewService(ctx context.Context, bus *inprocbus.Inst, log zerolog.Logger, cfg Config) (s *Service, err error) {
	if bus == nil {
		err = eh.Errorf("agent: nil bus")
		return
	}
	if cfg.Registry == nil {
		cfg.Registry = app.DefaultRegistry
	}
	cfg.Policy.StandingConsentWhenTainted = slices.Clone(cfg.Policy.StandingConsentWhenTainted)
	s = &Service{ctx: ctx, cfg: cfg, log: log.With().Str("app", string(ServiceAppId)).Logger(), tasks: make(map[string]*task),
		requests: make(map[string]*request), convLabels: make(map[string]agentrun.Label), leftBy: make(map[uint64]string),
		helpCache: make(map[app.AppIdT]help.BookI)}
	if cfg.Host != nil {
		s.captures = capture.NewService(capture.GrantPolicy{}, capture.NewRegistry(), cfg.Host)
	}
	s.events, s.eventsDone = make(chan wireEvent, eventQueueLen), make(chan struct{})
	s.busClient = bus.NewClient(ServiceAppId, ServiceCaps())
	go s.publishEvents()
	s.unsub, err = s.busClient.Subscribe(SubjectAll, s.handleRequest)
	if err != nil {
		if cerr := s.busClient.Close(); cerr != nil {
			s.log.Warn().Err(cerr).Msg("agent: closing the bus client after a failed subscribe")
		}
		err = eh.Errorf("agent: subscribe: %w", err)
		return nil, err
	}
	s.unsubClosed, err = s.busClient.Subscribe(app.SubjectInstanceClosed, s.instanceClosed)
	if err != nil {
		s.unsub()
		_ = s.busClient.Close()
		err = eh.Errorf("agent: subscribe to closing instances: %w", err)
		return nil, err
	}
	if err = s.subscribeModerate(); err != nil {
		s.unsub()
		s.unsubClosed()
		_ = s.busClient.Close()
		return nil, err
	}
	s.startActionEvents()
	return
}

// Listener is what the window host calls with every change a window's
// engine logs (windowhost.SetOpsListener).
func (inst *Service) Listener() (fn func(key uint64, e opengine.LogEntry)) { return inst.hear }

// Close unsubscribes and closes the bus client.
func (inst *Service) Close() {
	inst.closeOnce.Do(func() {
		if inst.unsub != nil {
			inst.unsub()
		}
		if inst.unsubClosed != nil {
			inst.unsubClosed()
		}
		if inst.moderation.unsub != nil {
			inst.moderation.unsub()
		}
		inst.stopActionEvents()
		close(inst.events)
		<-inst.eventsDone
		if err := inst.busClient.Close(); err != nil {
			inst.log.Warn().Err(err).Msg("agent: closing the bus client")
		}
		if err := inst.cfg.Trail.Flush(context.WithoutCancel(inst.ctx)); err != nil {
			inst.log.Warn().Err(err).Msg("agent: flush the action record at close")
		}
	})
}

func (inst *Service) handleRequest(msg *app.Msg) {
	if msg.Reply == "" {
		return
	}
	// A request from the render goroutine would wait on the frame it blocks
	// (ADR-0269 §SD3). The in-process bus names the requester's goroutine on
	// the message, since a request's handlers run on one of their own
	// (ADR-0386); a publish's run on the publisher's.
	if inst.cfg.Host != nil {
		requester := msg.RequesterGoroutine
		if requester == 0 {
			requester = opwire.GoroutineId()
		}
		if rg := inst.cfg.Host.OpsRenderGoroutine(); rg != 0 && rg == requester {
			inst.reply(msg.Reply, wireAck{V: wireVersion, Reason: "requested from the render goroutine; call from a goroutine of your own"})
			return
		}
	}
	if msg.Subject == SubjectNotify {
		// A notification may come from a service in a process with no
		// window host.
		inst.reply(msg.Reply, inst.notify(msg))
		return
	}
	if msg.Subject != SubjectDescribe && msg.Subject != SubjectRequest && msg.Subject != SubjectDisclose && inst.cfg.Host == nil {
		inst.reply(msg.Reply, wireAck{V: wireVersion, Reason: "no window host"})
		return
	}
	switch msg.Subject {
	case SubjectDescribe:
		rep, req := inst.describe(msg)
		inst.reply(msg.Reply, rep)
		inst.recordAsked(msg, nil, ActionDescribe, req.Key, req.Conversation, req.wireCause, req.App, []string{req.App, req.Search, req.Operation}, rep.Ok, rep.Reason)
	case SubjectHelp:
		rep, req := inst.help(msg)
		inst.reply(msg.Reply, rep)
		inst.recordAsked(msg, nil, ActionHelp, req.Key, req.Conversation, req.wireCause, req.App, []string{req.App, req.Doc, req.Section, req.Search}, rep.Ok, rep.Reason)
	case SubjectRequest:
		inst.reply(msg.Reply, inst.requestGrant(msg))
	case SubjectDerive:
		inst.reply(msg.Reply, inst.derive(msg))
	case SubjectCall:
		inst.reply(msg.Reply, inst.call(msg))
	case SubjectStatus:
		inst.reply(msg.Reply, inst.status(msg))
	case SubjectCancel:
		inst.reply(msg.Reply, inst.cancel(msg))
	case SubjectRead:
		inst.reply(msg.Reply, inst.read(msg))
	case SubjectCapture:
		inst.reply(msg.Reply, inst.capture(msg))
	case SubjectList:
		inst.reply(msg.Reply, inst.list(msg))
	case SubjectDetach:
		inst.reply(msg.Reply, inst.detach(msg))
	case SubjectStop:
		inst.reply(msg.Reply, inst.stop(msg))
	case SubjectTurn:
		inst.reply(msg.Reply, inst.turn(msg))
	case SubjectLaunch:
		inst.reply(msg.Reply, inst.launch(msg))
	case SubjectLink:
		inst.reply(msg.Reply, inst.makeLink(msg))
	case SubjectAuthority:
		inst.reply(msg.Reply, inst.authority(msg))
	case SubjectDisclose:
		inst.reply(msg.Reply, inst.disclose(msg))
	case SubjectArrange, SubjectRaise, SubjectPlace, SubjectLayout, SubjectClose:
		inst.reply(msg.Reply, inst.windowAct(msg))
	case SubjectMark, SubjectUnmark:
		inst.reply(msg.Reply, inst.mark(msg))
	default:
		inst.reply(msg.Reply, wireAck{V: wireVersion, Reason: "no such service"})
	}
}

func (inst *Service) reply(subject string, v any) {
	if err := buscodec.Reply(inst.busClient.Publish, subject, v); err != nil {
		inst.log.Warn().Err(err).Str("subject", subject).Msg("agent: reply failed")
	}
}

// matchesApp reports whether name names m by id or by subject alias.
func matchesApp(m app.Manifest, name string) (ok bool) {
	return name == string(m.Id) || name == m.SubjectAlias()
}

func containsFold(haystack string, needle string) (ok bool) {
	return strings.Contains(strings.ToLower(haystack), needle)
}

// describe lists the operations agents may call, without schemas; naming
// one operation returns it with its schemas, which is how a coordinator
// loads a schema when its model asks for one (ADR-0269 §SD3).
func (inst *Service) describe(msg *app.Msg) (rep wireDescribeReply, req wireDescribeRequest) {
	rep.V = wireVersion
	var err error
	req, err = decode[wireDescribeRequest](msg.Payload)
	if err != nil {
		rep.Reason = err.Error()
		return
	}
	if req.Operation != "" && req.App == "" {
		rep.Reason = "naming an operation needs the app"
		return
	}
	search := strings.ToLower(strings.TrimSpace(req.Search))
	for _, r := range inst.cfg.Registry.Registrations() {
		m := r.Manifest
		// An app the launch limit refuses (ADR-0272) has no window to
		// operate and none can be opened, so describing it would mislead.
		if !inst.cfg.Registry.Launchable(m.Id) {
			continue
		}
		if req.App != "" && !matchesApp(m, req.App) {
			continue
		}
		// A workstatelet is not an app a task can open or operate: a launch
		// refuses it (ADR-0369 §SD5).
		if m.Kind == app.KindWorkstatelet {
			continue
		}
		// A demo, applet, chatlet, dashboardlet or notebooklet only when named
		// or searched for: a build links demo harnesses and mints dozens of
		// book entries, and the whole list is the model's first call.
		if (m.Kind == app.KindDemo || m.Kind == app.KindApplet || m.Kind == app.KindChatlet || m.Kind == app.KindDashboardlet || m.Kind == app.KindNotebooklet) && req.App == "" && search == "" {
			continue
		}
		appHit := search == "" || containsFold(string(m.Id), search) || containsFold(m.Display, search) || containsFold(m.Summary, search) || containsFold(m.WhenToUse, search) ||
			slices.ContainsFunc(m.Keywords, func(k string) bool { return containsFold(k, search) })
		entry := wireApp{App: string(m.Id), Display: m.Display, Summary: m.Summary, WhenToUse: m.WhenToUse, Help: m.Help != nil}
		var ops []app.OperationSpec
		if m.Operations != nil {
			ops = m.Operations.Operations
		}
		for _, o := range ops {
			if !o.Agents {
				continue
			}
			if req.Operation != "" && o.Name != req.Operation {
				continue
			}
			if !appHit && !containsFold(o.Name, search) && !containsFold(o.Summary, search) {
				continue
			}
			entry.Operations = append(entry.Operations, wireOperationOf(m, o, req.Operation != ""))
		}
		if req.Operation == "" {
			entry.Notifications = wireNotificationsOf(m)
		}
		if len(entry.Operations) == 0 && len(entry.Notifications) > 0 && appHit {
			// An app that only notifies — a service — is listed for what it
			// may say and the destination that admits it.
			entry.Operations = []wireOperation{}
			rep.Apps = append(rep.Apps, entry)
			continue
		}
		if len(entry.Operations) == 0 {
			// An app with no operation for agents can still be opened: it is
			// listed, with none, when its own fields match and no operation
			// was asked for — so a model learns the id it opens it by.
			if req.Operation != "" || !appHit || m.Surface != app.SurfaceWindowed {
				continue
			}
			entry.Operations = []wireOperation{}
			rep.Apps = append(rep.Apps, entry)
			continue
		}
		for _, res := range m.Operations.Resources {
			if usesResource(entry.Operations, res.Name) {
				entry.Resources = append(entry.Resources, wireResource{Name: res.Name, Summary: res.Summary})
			}
		}
		rep.Apps = append(rep.Apps, entry)
	}
	if req.Operation != "" && len(rep.Apps) == 0 {
		rep.Reason = "no operation agents may call by that name"
		return
	}
	rep.Ok = true
	return
}

func usesResource(ops []wireOperation, name string) (ok bool) {
	for _, o := range ops {
		if slices.Contains(o.Reads, name) || slices.Contains(o.Writes, name) {
			return true
		}
	}
	return
}

func wireOperationOf(m app.Manifest, o app.OperationSpec, withSchemas bool) (w wireOperation) {
	w = wireOperation{
		Name: o.Name, Version: o.Version, Summary: o.Summary, Class: o.Class.String(), Effect: o.Effect.String(),
		Reads: o.Reads, Writes: o.Writes, Refs: o.Refs, Follows: o.Follows, Untrusted: o.Untrusted, Direct: o.Direct, Gesture: o.Gesture,
		Consent: o.Consent.Pattern(),
	}
	if o.Fork != app.OperationForkUnspecified {
		w.Fork = o.Fork.String()
	}
	if withSchemas {
		v := appops.ViewOf(m, o)
		w.ArgsSchema, w.ResultSchema = v.ArgsSchema, v.ResultSchema
		w.LinkExamples = applink.Examples(m, o)
	}
	return
}
