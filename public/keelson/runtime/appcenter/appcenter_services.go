package appcenter

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/help/search"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// The services of the Running tab (ADR-0414 §SD7): the host's
// headless apps under the windows, read from keelson('services'), and four
// commands — start, stop, pause, resume — that the tab's buttons call as
// gestures and an agent calls under its grant. Each acts outside this
// window, so its effect is consequential: an agent's call is a proposal the
// person accepts. The authority comes from the host the process boots, not
// from a bus subject: no manifest can ask to start or stop services.

// ServicesHostI is the service host as the tab acts on it; the service host
// of the runtime satisfies it, and this package does not link that one.
type ServicesHostI interface {
	// by, on each of the four, is who asked: the call's writer, "person"
	// or "task:<id>". The host records it with the change.
	//
	// StartService claims the service for a start that was asked; it does
	// not wait for the Mount.
	StartService(id app.AppIdT, by string) (err error)
	// StopService ends the service's run through its closing edge and
	// drops every claim on it; it returns when the run has unloaded, with
	// what the closing edge failed with.
	StopService(ctx context.Context, id app.AppIdT, reason string, by string) (err error)
	// Pause and Resume tell the service's app to stop its work and to take
	// it up again, on the calling goroutine; from names where it was asked.
	Pause(ctx context.Context, id app.AppIdT, from string, by string) (err error)
	Resume(ctx context.Context, id app.AppIdT, from string, by string) (err error)
	// ServiceState is the state as keelson('services') names it, whether
	// the service can be paused, and its latest run's error.
	ServiceState(id app.AppIdT) (state string, pausable bool, lastError string, ok bool)
}

const (
	// serviceStopReason lands in the stopped lifecycle row of a service
	// stopped here, and servicePauseFrom in a pause's and a resume's.
	serviceStopReason = "requested"
	servicePauseFrom  = "app-center"

	// The states of keelson('services').
	svcStarting = "starting"
	svcRunning  = "running"
	svcPaused   = "paused"
	svcStopping = "stopping"
	svcFailed   = "failed"

	tableServices  = "services"
	runServicesSql = "SELECT id, state, denied, pausable, claims, runs, started_by, started_at, stopped_at, stop_reason, last_error, linger_until, paused_since FROM keelson('services') ORDER BY id"
	runningSvcTag  = "running-services"
	// startPoll is how often a start's outcome is looked for, and
	// startWatch for how long; past it the tab's own tick shows it.
	startPoll       = 50 * time.Millisecond
	startWatch      = 30 * time.Second
	windowClaimHead = "window:"
	// claimBoot and claimAsked are the service host's own claims.
	claimBoot  = "boot"
	claimAsked = "asked"

	opStartService  = "start_service"
	opStopService   = "stop_service"
	opPauseService  = "pause_service"
	opResumeService = "resume_service"

	noServiceHostReason = "this host starts and stops no services from here: it wired no service host to the app center"
	noServiceReason     = "no headless app with that id is registered in this process; keelson('services') lists them"
	notPausableReason   = "this service does not stop its work when asked, so pausing it would change nothing; stop it instead"
	serviceBusyReason   = "another change of this service is still under way; read keelson('services') and ask again"
)

var (
	servicesMu sync.RWMutex
	services   ServicesHostI
)

// SetServices hands the Running tab the host it starts and stops services
// through. Host boot calls it; without it the tab lists the services and
// offers no action, and the four commands are refused.
func SetServices(h ServicesHostI) {
	servicesMu.Lock()
	services = h
	servicesMu.Unlock()
}

func servicesOf() (h ServicesHostI) {
	servicesMu.RLock()
	defer servicesMu.RUnlock()
	return services
}

// serviceCols is keelson('services'): one row per headless app.
type serviceCols struct {
	Id          []string   `ch:"id"`
	State       []string   `ch:"state"`
	Denied      []bool     `ch:"denied"`
	Pausable    []bool     `ch:"pausable"`
	Claims      [][]string `ch:"claims"`
	Runs        []uint64   `ch:"runs"`
	StartedBy   []string   `ch:"started_by"`
	StartedAt   []string   `ch:"started_at"`
	StoppedAt   []string   `ch:"stopped_at"`
	StopReason  []string   `ch:"stop_reason"`
	LastError   []string   `ch:"last_error"`
	LingerUntil []string   `ch:"linger_until"`
	PausedSince []string   `ch:"paused_since"`
}

// serviceRow is one headless app as the tab shows it.
type serviceRow struct {
	id          string
	state       string
	denied      bool
	pausable    bool
	claims      []string
	runs        uint64
	startedBy   string
	startedAt   string
	stoppedAt   string
	stopReason  string
	lastError   string
	lingerUntil string
	pausedSince string
}

// live says a run of the service exists.
func (inst *serviceRow) live() bool {
	return inst.state == svcStarting || inst.state == svcRunning || inst.state == svcPaused || inst.state == svcStopping
}

func assembleServices(s *serviceCols) (rows []serviceRow) {
	rows = make([]serviceRow, 0, len(s.Id))
	for i, id := range s.Id {
		rows = append(rows, serviceRow{id: id, state: s.State[i], denied: s.Denied[i], pausable: s.Pausable[i],
			claims: s.Claims[i], runs: s.Runs[i], startedBy: s.StartedBy[i], startedAt: s.StartedAt[i], stoppedAt: s.StoppedAt[i],
			stopReason: s.StopReason[i], lastError: s.LastError[i], lingerUntil: s.LingerUntil[i], pausedSince: s.PausedSince[i]})
	}
	return
}

// serviceStateText is the state as the row reads: a denied service that
// never ran says so, since no start reaches it.
func serviceStateText(r *serviceRow) string {
	switch {
	case r.denied && !r.live():
		return "denied"
	case r.state == "not_selected":
		return "not started"
	}
	return r.state
}

// claimsText names why the service runs; a running service nothing claims
// says when its idle stop is due.
func claimsText(r *serviceRow, v *runningView, cx *cellCtx) string {
	if len(r.claims) > 0 {
		words := make([]string, 0, len(r.claims))
		for _, cl := range r.claims {
			words = append(words, claimWords(cl, v))
		}
		return strings.Join(words, ", ")
	}
	if !r.live() {
		return ""
	}
	if in := untilOf(r.lingerUntil, cx.now); in != "" {
		return "nothing; stops in " + in
	}
	return "nothing; stopping"
}

// claimWords is one claim as the person reads it.
func claimWords(claim string, v *runningView) string {
	switch claim {
	case claimBoot:
		return "started with the host"
	case claimAsked:
		return "start asked for"
	}
	if t, ok := windowClaim(claim, v); ok {
		return t + " needs it"
	}
	return claim
}

// starterWords is who caused a service's run, as the person reads it.
func starterWords(by string, v *runningView) string {
	switch by {
	case "":
		return ""
	case claimBoot:
		return "the host, at boot"
	case opwire.WriterPerson:
		return "a person, from here"
	}
	if task, ok := strings.CutPrefix(by, "task:"); ok {
		return "an agent's task, " + task
	}
	if t, ok := windowClaim(by, v); ok {
		return "the window " + t
	}
	return by
}

// untilOf is how long until an RFC 3339 instant, in words; "" when it is
// past or does not parse.
func untilOf(at string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil || !t.After(now) {
		return ""
	}
	return humanfmt.Span(t.Sub(now))
}

// serviceColumns is what the list shows of a service; the pane of the
// selected one has the rest.
func serviceColumns(v *runningView) []gridColumn[serviceRow] {
	return []gridColumn[serviceRow]{
		{header: "service", width: 160, hover: "An app without a window, which the host runs in the background",
			str: func(r *serviceRow, cx *cellCtx) string { return cx.nameOf(r.id) },
			cell: func(r *serviceRow, cx *cellCtx) recordtable.Cell {
				cl := textCell(cx.nameOf(r.id))
				cl.Hover = r.id
				return cl
			}},
		{header: "state", width: 110, hover: "Not started, starting, running, paused, stopping, stopped or failed; denied when this host is set not to run it",
			str: func(r *serviceRow, _ *cellCtx) string { return serviceStateText(r) },
			cell: func(r *serviceRow, cx *cellCtx) recordtable.Cell {
				cl := textCell(serviceStateText(r))
				switch {
				case r.state == svcFailed:
					cl.Tone, cl.Toned = color.Hex(styletokens.WarningDefault.AsHex()), true
				case r.state == svcPaused && r.pausedSince != "":
					cl.Text += " " + ageOf(r.pausedSince, cx.now)
				case r.state != svcRunning:
					cl.Weak = true
				}
				return cl
			}},
		{header: "why it runs", width: 260, hover: "A service runs while something claims it: the host at boot, a start asked for, or an open window that needs it. One that only windows claimed stops shortly after the last of them closes",
			str: func(r *serviceRow, _ *cellCtx) string { return strings.Join(r.claims, ", ") },
			cell: func(r *serviceRow, cx *cellCtx) recordtable.Cell {
				cl := textCell(claimsText(r, v, cx))
				cl.Hover = cl.Text
				return cl
			}},
		{header: "for", width: 80, hover: "How long the run has been up, or how long ago the last one ended",
			str: func(r *serviceRow, _ *cellCtx) string {
				if r.live() {
					return r.startedAt
				}
				return r.stoppedAt
			},
			cell: func(r *serviceRow, cx *cellCtx) recordtable.Cell {
				at := r.stoppedAt
				if r.live() {
					at = r.startedAt
				}
				if at == "" {
					return weakCell("")
				}
				return recordtable.Cell{Text: ageOf(at, cx.now)}
			}},
	}
}

// serviceMatches says whether the filter finds the service by its name or
// id, its state as shown, who started it, or what claims it.
func serviceMatches(r *serviceRow, v *runningView, name string, b *search.Battery) bool {
	if b.IsZero() {
		return true
	}
	texts := []string{name, r.id, serviceStateText(r), r.startedBy}
	for _, cl := range r.claims {
		texts = append(texts, cl, claimWords(cl, v))
	}
	return hits(b, texts...)
}

// serviceAct is one change of a service in flight, or done and not yet
// read by the call that asked for it.
type serviceAct struct {
	op   string
	id   string
	done bool
	err  error
}

// servicesState is what the tab keeps of services between frames. mu guards
// what the goroutine of a change writes; the rest is the frame's.
type servicesState struct {
	mu sync.Mutex
	// inflight holds the change under way per service; byCall the change a
	// keyed call waits on until it has read how it ended.
	inflight map[string]*serviceAct
	byCall   map[string]*serviceAct
	// failed is how the person's last change failed, for the frame to put on
	// the problem board, and did how it went, for the status row.
	failed *problems.Problem
	did    string

	// stopArmed are the services the Stop confirmation holds, and
	// stopArmedFilter the filter they were shown under.
	stopArmed       []string
	stopArmedFilter string
}

// callBy is who made the call, as the service host records it: the call's
// writer, and the person for a call that names none and acts for no task.
func callBy(call app.OperationCall) string {
	switch {
	case call.Writer != "":
		return call.Writer
	case call.OnBehalfOf == nil:
		return opwire.WriterPerson
	}
	return "task"
}

func callKey(call app.OperationCall) string {
	if call.Key == "" {
		return ""
	}
	return call.Writer + "\x00" + call.Key
}

// serviceCommand applies one of the four commands on the render goroutine:
// it checks what can be checked at once, and leaves what may take long — a
// stop's closing edge, the app's SetPaused — to a goroutine the call's
// settle reads.
func (inst *App) serviceCommand(call app.OperationCall, op string, id string) (err error) {
	h := servicesOf()
	if h == nil {
		return app.RefuseOperation(noServiceHostReason)
	}
	appId, by := app.AppIdT(id), callBy(call)
	state, pausable, _, ok := h.ServiceState(appId)
	if !ok {
		return app.RefuseOperation(noServiceReason)
	}
	sv := &inst.svc
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if sv.inflight[id] != nil {
		return app.RefuseOperation(serviceBusyReason)
	}
	act := &serviceAct{op: op, id: id}
	var work func(ctx context.Context) error
	switch op {
	case opStartService:
		if sErr := h.StartService(appId, by); sErr != nil {
			return app.RefuseOperation(sErr.Error())
		}
		// Nothing to run here: the settle reads the Mount's outcome, and the
		// tab reads again once there is one.
		inst.watchStart(h, appId, call.OnBehalfOf == nil)
	case opStopService:
		work = func(ctx context.Context) error { return h.StopService(ctx, appId, serviceStopReason, by) }
	case opPauseService:
		switch {
		case state == svcPaused:
			act.done = true
		case state != svcRunning:
			return app.RefuseOperation("only a running service is paused; this one is " + state)
		case !pausable:
			return app.RefuseOperation(notPausableReason)
		default:
			work = func(ctx context.Context) error { return h.Pause(ctx, appId, servicePauseFrom, by) }
		}
	case opResumeService:
		switch {
		case state == svcRunning:
			act.done = true
		case state != svcPaused:
			return app.RefuseOperation("only a paused service is resumed; this one is " + state)
		default:
			work = func(ctx context.Context) error { return h.Resume(ctx, appId, servicePauseFrom, by) }
		}
	}
	if key := callKey(call); key != "" {
		if sv.byCall == nil {
			sv.byCall = map[string]*serviceAct{}
		}
		sv.byCall[key] = act
	}
	// A failure of the person's own change is shown on the tab; an agent's
	// goes back to its task through the call.
	person := call.OnBehalfOf == nil
	if work == nil {
		inst.markDirty()
		return
	}
	if sv.inflight == nil {
		sv.inflight = map[string]*serviceAct{}
	}
	sv.inflight[id] = act
	// The change outlives a window closed meanwhile: a stop half done would
	// leave the service's run without its Unmount.
	ctx := context.WithoutCancel(inst.appCtx)
	go func() {
		wErr := work(ctx)
		name := inst.appName(id)
		sv.mu.Lock()
		act.done, act.err = true, wErr
		delete(sv.inflight, id)
		if person {
			if wErr != nil {
				sv.failed = serviceProblem(op, id, name, "failed", wErr)
			} else {
				sv.did = serviceDone(op) + " " + name
			}
		}
		sv.mu.Unlock()
		if wErr != nil {
			inst.logger.Warn().Err(wErr).Str("service", id).Str("op", op).Msg("appcenter: the service's change failed")
		}
		inst.markDirty()
	}()
	return
}

// watchStart has the tab read again once the run's Mount has returned, so
// the row does not read "starting" until the next tick. It gives up with
// the window, or after startWatch for a Mount that does not return.
func (inst *App) watchStart(h ServicesHostI, id app.AppIdT, person bool) {
	inst.wg.Add(1)
	go func() {
		defer inst.wg.Done()
		tick := time.NewTicker(startPoll)
		defer tick.Stop()
		giveUp := time.NewTimer(startWatch)
		defer giveUp.Stop()
		for {
			select {
			case <-inst.appCtx.Done():
				return
			case <-giveUp.C:
				return
			case <-tick.C:
				state, _, lastError, _ := h.ServiceState(id)
				if state == svcStarting || state == svcStopping {
					continue
				}
				if person {
					sv, name := &inst.svc, inst.appName(string(id))
					sv.mu.Lock()
					switch state {
					case svcRunning, svcPaused:
						sv.did = "Started " + name
					case svcFailed:
						sv.failed = serviceProblem(opStartService, string(id), name, "failed", errors.New(lastError))
					}
					sv.mu.Unlock()
				}
				inst.markDirty()
				return
			}
		}
	}()
}

func serviceVerb(op string) string {
	switch op {
	case opStartService:
		return "Starting"
	case opStopService:
		return "Stopping"
	case opPauseService:
		return "Pausing"
	}
	return "Resuming"
}

// serviceDone is a change's outcome as the status row reads.
func serviceDone(op string) string {
	switch op {
	case opStopService:
		return "Stopped"
	case opPauseService:
		return "Paused"
	}
	return "Resumed"
}

// serviceProblem is a change of the person's that did not happen.
func serviceProblem(op string, id string, name string, how string, err error) *problems.Problem {
	return &problems.Problem{Code: op + "_" + strings.TrimPrefix(how, "was "), Anchor: "services", Cause: err, Values: []problems.Value{{Key: "service", Value: id}},
		Message: serviceVerb(op) + " " + name + " " + how + "; its row says where it stands."}
}

// takeServiceOutcome moves the last change's outcome to the problem board
// and the status row, on the render goroutine.
func (inst *App) takeServiceOutcome() {
	sv := &inst.svc
	sv.mu.Lock()
	failed, did := sv.failed, sv.did
	sv.failed, sv.did = nil, ""
	sv.mu.Unlock()
	if failed != nil {
		inst.problems.Report("services", *failed)
	}
	if did != "" {
		inst.say(did)
	}
}

// serviceSettled says whether the change a keyed call asked for has ended,
// and how (ADR-0358 §SD1). A start has ended once the run's Mount returned.
func (inst *App) serviceSettled(call app.OperationCall) (settled bool, err error) {
	key := callKey(call)
	sv := &inst.svc
	sv.mu.Lock()
	act := sv.byCall[key]
	sv.mu.Unlock()
	if act == nil {
		return true, nil
	}
	forget := func() {
		sv.mu.Lock()
		delete(sv.byCall, key)
		sv.mu.Unlock()
	}
	if act.op != opStartService {
		sv.mu.Lock()
		settled, err = act.done, act.err
		sv.mu.Unlock()
		if settled {
			forget()
		}
		return
	}
	h := servicesOf()
	if h == nil {
		forget()
		return true, errors.New(noServiceHostReason)
	}
	state, _, lastError, _ := h.ServiceState(app.AppIdT(act.id))
	switch state {
	case svcStarting, svcStopping:
		// A start asked while the last run stops waits for it to unload;
		// the host then starts the next run. A stop asked meanwhile takes
		// the claim back, and the service is then read stopped below.
		return false, nil
	case svcRunning, svcPaused:
	case svcFailed:
		err = errors.New("the service did not start: " + lastError)
	default:
		err = errors.New("the service was stopped before its start had finished; it is " + state)
	}
	forget()
	return true, err
}

// ServiceArgs names the service a command acts on.
type ServiceArgs struct {
	AppId string `desc:"the headless app's id, keelson('services').id"`
}

// registerServiceOps adds the four commands to the catalog.
func registerServiceOps(s *appops.Set[*App, opsSnap]) {
	add := func(name string, summary string, gesture string, follows ...string) {
		appops.Command(s, app.OperationSpec{Name: name, Version: 1, Summary: summary,
			Effect: app.OperationEffectConsequential, Agents: true, Async: true,
			Gesture: gesture, Follows: follows},
			func(inst *App, call app.OperationCall, in ServiceArgs) (out appops.None, err error) {
				err = inst.serviceCommand(call, name, in.AppId)
				return
			})
		appops.Settles(s, name, func(inst *App, call app.OperationCall) (out appops.None, settled bool, err error) {
			settled, err = inst.serviceSettled(call)
			return
		})
	}
	add(opStartService,
		"start a service of this host — a headless app — or keep it running: it takes the claim 'asked', which holds until the service is stopped; keelson('services') lists the services and their state",
		"Start service, on the service selected in the running tab",
		"the call stays running until the service's Mount has returned and fails with the mount error; a service that already runs is applied at once",
		"refused for a service the host's deny predicate or launch limit excludes")
	add(opStopService,
		"stop a service of this host now, through its Unmount, and drop every claim on it, an open window's included; the next claim or start_service starts it again",
		"Stop service, on the service selected in the running tab, after asking",
		"the call stays running while the service unmounts and drains; a service that does not run is applied at once",
		"windows that need the service keep running without it")
	add(opPauseService,
		"ask a running service to stop its work and keep its state; refused for a service that cannot (keelson('services').pausable)",
		"Pause service, on the service selected in the running tab",
		"a paused service keeps its claims, and a new claim does not resume it; resume_service does")
	add(opResumeService,
		"ask a paused service to take its work up again",
		"Resume service, on the service selected in the running tab")
}

// serviceGesture routes the person's button through the catalog, so the
// command log sees it as theirs, and applies it directly where no host
// serves the catalog (tests). A refusal is shown on the tab. The direct
// call after a refused gesture changes nothing a handler's refusal left
// undone: the command refuses before it acts.
func (inst *App) serviceGesture(op string, id string) {
	if inst.frameCtx != nil {
		if _, gErr := appops.Gesture[ServiceArgs, appops.None](inst.frameCtx, op, ServiceArgs{AppId: id}); gErr == nil {
			return
		}
	}
	if err := inst.serviceCommand(app.OperationCall{Writer: opwire.WriterPerson}, op, id); err != nil {
		name := inst.appName(id)
		inst.svc.mu.Lock()
		inst.svc.failed = serviceProblem(op, id, name, "was refused", err)
		inst.svc.mu.Unlock()
	}
}

// serviceTargets is what each button would act on of the shown services: a
// service that does not run and no predicate keeps down starts, one with a
// run stops, a running one that can pause pauses, a paused one resumes. A
// service with a change under way is in none.
func (inst *App) serviceTargets(v *runningView, shown []int64) (start, stop, pause, resume []string) {
	inst.svc.mu.Lock()
	defer inst.svc.mu.Unlock()
	for _, i := range shown {
		r := &v.services[i]
		if inst.svc.inflight[r.id] != nil || r.state == svcStopping {
			continue
		}
		switch {
		case !r.live():
			if !r.denied {
				start = append(start, r.id)
			}
			continue
		case r.state == svcRunning && r.pausable:
			pause = append(pause, r.id)
		case r.state == svcPaused:
			resume = append(resume, r.id)
		}
		stop = append(stop, r.id)
	}
	return
}

func (inst *App) disarmStop() {
	inst.svc.stopArmed, inst.svc.stopArmedFilter = nil, ""
}

// pruneStopArmed drops from the Stop confirmation the services that no
// longer run, and the confirmation once the filter moved or nothing it
// named is left.
func (inst *App) pruneStopArmed(v *runningView) {
	sv := &inst.svc
	if sv.stopArmed == nil {
		return
	}
	if sv.stopArmedFilter != inst.runFilter {
		inst.disarmStop()
		return
	}
	sv.stopArmed = slices.DeleteFunc(sv.stopArmed, func(id string) bool {
		for i := range v.services {
			if v.services[i].id == id {
				return !v.services[i].live()
			}
		}
		return true
	})
	if len(sv.stopArmed) == 0 {
		inst.disarmStop()
	}
}

// claimingWindows are the titles of the open windows among claims.
func claimingWindows(v *runningView, claims []string) (titles []string) {
	for _, cl := range claims {
		if t, ok := windowClaim(cl, v); ok {
			titles = append(titles, t)
		}
	}
	return
}

// windowClaim is the title of the window a claim names; ok is false for a
// claim that names none.
func windowClaim(claim string, v *runningView) (title string, ok bool) {
	rest, ok := strings.CutPrefix(claim, windowClaimHead)
	if !ok {
		return "", false
	}
	key, err := strconv.ParseUint(rest, 10, 64)
	if err != nil {
		return "", false
	}
	for i := range v.rows {
		if v.rows[i].key == key {
			return v.rows[i].title, true
		}
	}
	return "window " + rest, true
}

func countOf(n int, one string, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
