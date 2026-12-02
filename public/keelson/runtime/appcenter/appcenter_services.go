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

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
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
	servicesHeight = 180
	// startPoll is how often a start's outcome is looked for, and
	// startWatch for how long; past it the tab's own tick shows it.
	startPoll       = 50 * time.Millisecond
	startWatch      = 30 * time.Second
	windowClaimHead = "window:"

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
func claimsText(r *serviceRow, cx *cellCtx) string {
	if len(r.claims) > 0 {
		return strings.Join(r.claims, ", ")
	}
	if r.lingerUntil != "" && r.live() {
		if in := untilOf(r.lingerUntil, cx); in != "" {
			return "none; stops in " + in
		}
		return "none; stopping as idle"
	}
	return "—"
}

// untilOf is how long until an RFC 3339 instant, to the second; "" when it
// is past or does not parse.
func untilOf(at string, cx *cellCtx) string {
	age := ageOf(at, cx.now)
	if !strings.HasPrefix(age, "-") {
		return ""
	}
	return strings.TrimPrefix(age, "-")
}

var serviceColumns = []gridColumn[serviceRow]{
	{header: "service", width: 180, hover: "the headless app; a click opens its page under Apps",
		str: func(r *serviceRow, _ *cellCtx) string { return shortApp(r.id) },
		cell: func(r *serviceRow, _ *cellCtx) recordtable.Cell {
			cl := textCell(shortApp(r.id))
			cl.Hover = r.id
			return cl
		}},
	{header: "state", width: 110, hover: "not started, starting, running, paused, stopping, stopped or failed; denied when the host's deny predicate names it",
		str: func(r *serviceRow, _ *cellCtx) string { return serviceStateText(r) },
		cell: func(r *serviceRow, cx *cellCtx) recordtable.Cell {
			text := serviceStateText(r)
			switch {
			case r.state == svcFailed:
				cl := textCell(text)
				cl.Tone, cl.Toned = color.Hex(styletokens.WarningDefault.AsHex()), true
				return cl
			case r.state == svcPaused && r.pausedSince != "":
				return textCell(text + " " + ageOf(r.pausedSince, cx.now))
			case r.state == svcRunning:
				return textCell(text)
			}
			cl := textCell(text)
			cl.Weak = true
			return cl
		}},
	{header: "claimed by", width: 220, hover: "why it runs: boot, the host's service predicate; asked, a start from here or from a task; window:<key>, an open window that needs it. A running service nothing claims stops after the linger",
		str:  func(r *serviceRow, _ *cellCtx) string { return strings.Join(r.claims, ", ") },
		cell: func(r *serviceRow, cx *cellCtx) recordtable.Cell { return textCell(claimsText(r, cx)) }},
	{header: "started by", width: 130, hover: "who caused the latest run: boot, the host's service predicate; person, a Start from here; task:<id>, an agent's task whose proposal was accepted; window:<key>, a window that needs it",
		str: func(r *serviceRow, _ *cellCtx) string { return r.startedBy },
		cell: func(r *serviceRow, _ *cellCtx) recordtable.Cell {
			if r.startedBy == "" {
				return weakCell("—")
			}
			cl := textCell(r.startedBy)
			cl.Weak = !r.live()
			return cl
		}},
	{header: "for", width: 80, hover: "how long the latest run has been up, or how long ago it ended",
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
				return weakCell("—")
			}
			return recordtable.Cell{Text: ageOf(at, cx.now)}
		}},
	{header: "runs", width: 56, hover: "runs this process started; each has its own instance key",
		num:  func(r *serviceRow, _ *cellCtx) int64 { return int64(r.runs) },
		cell: func(r *serviceRow, _ *cellCtx) recordtable.Cell { return recordtable.Cell{Text: fmt.Sprint(r.runs)} }},
	{header: "last stop", width: 260, hover: "why the latest run ended, and its error when it had one",
		str: func(r *serviceRow, _ *cellCtx) string { return r.stopReason },
		cell: func(r *serviceRow, _ *cellCtx) recordtable.Cell {
			switch {
			case r.stopReason == "" && r.lastError == "":
				return weakCell("—")
			case r.lastError == "":
				return textCell(r.stopReason)
			}
			cl := textCell(r.stopReason + ": " + r.lastError)
			cl.Hover = r.lastError
			return cl
		}},
}

// serviceMatches says whether the folded filter f is a substring of the
// service's id, its state as shown, who started it, or one of its claims.
func serviceMatches(r *serviceRow, f string) bool {
	if f == "" || containsFold(r.id, f) || containsFold(serviceStateText(r), f) || containsFold(r.startedBy, f) {
		return true
	}
	for _, cl := range r.claims {
		if containsFold(cl, f) {
			return true
		}
	}
	return false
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
	// note is how the person's last change failed; empty when it did not.
	note string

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
		inst.watchStart(h, appId)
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
	if person {
		sv.note = ""
	}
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
		sv.mu.Lock()
		act.done, act.err = true, wErr
		delete(sv.inflight, id)
		if wErr != nil && person {
			sv.note = serviceVerb(op) + " " + shortApp(id) + " failed: " + wErr.Error()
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
func (inst *App) watchStart(h ServicesHostI, id app.AppIdT) {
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
				if state, _, _, _ := h.ServiceState(id); state != svcStarting {
					inst.markDirty()
					return
				}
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
		"the running tab's Start, over the services its filter shows",
		"the call stays running until the service's Mount has returned and fails with the mount error; a service that already runs is applied at once",
		"refused for a service the host's deny predicate or launch limit excludes")
	add(opStopService,
		"stop a service of this host now, through its Unmount, and drop every claim on it, an open window's included; the next claim or start_service starts it again",
		"the running tab's Stop, over the services its filter shows, after asking",
		"the call stays running while the service unmounts and drains; a service that does not run is applied at once",
		"windows that need the service keep running without it")
	add(opPauseService,
		"ask a running service to stop its work and keep its state; refused for a service that cannot (keelson('services').pausable)",
		"the running tab's Pause, over the services its filter shows",
		"a paused service keeps its claims, and a new claim does not resume it; resume_service does")
	add(opResumeService,
		"ask a paused service to take its work up again",
		"the running tab's Resume, over the services its filter shows")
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
		inst.svc.mu.Lock()
		inst.svc.note = serviceVerb(op) + " " + shortApp(id) + " was refused: " + err.Error()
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

// armedServiceNames names the services a Stop would end, each with the
// windows that claim it by title: those windows lose it.
func armedServiceNames(v *runningView, ids []string) string {
	names := make([]string, 0, armedNamesShown)
	for _, id := range ids {
		if len(names) == armedNamesShown {
			break
		}
		name := shortApp(id)
		for i := range v.services {
			if v.services[i].id != id {
				continue
			}
			if wins := claimingWindows(v, v.services[i].claims); len(wins) > 0 {
				name += " (needed by " + strings.Join(wins, ", ") + ")"
			}
		}
		names = append(names, name)
	}
	s := strings.Join(names, ", ")
	if more := len(ids) - len(names); more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s
}

// claimingWindows are the titles of the open windows among claims.
func claimingWindows(v *runningView, claims []string) (titles []string) {
	for _, cl := range claims {
		rest, ok := strings.CutPrefix(cl, windowClaimHead)
		if !ok {
			continue
		}
		key, err := strconv.ParseUint(rest, 10, 64)
		if err != nil {
			continue
		}
		title := "window " + rest
		for i := range v.rows {
			if v.rows[i].key == key {
				title = v.rows[i].title
				break
			}
		}
		titles = append(titles, title)
	}
	return
}

func countOf(n int, one string, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// renderServices is the panel under the windows: the host's services, and
// the actions on those the filter shows.
func (inst *App) renderServices(v *runningView, cx *cellCtx) {
	g := &inst.running
	strong("Services")
	weak("The host's headless apps. A service runs while something claims it: the host's service predicate at boot, " +
		"a start asked here or by a task, or an open window that needs it. One that only windows claimed stops shortly after the last of them closes.")
	if h := servicesOf(); h != nil {
		for range c.HorizontalTop().KeepIter() {
			inst.renderServiceActions(v)
		}
	}
	inst.svc.mu.Lock()
	note := inst.svc.note
	inst.svc.mu.Unlock()
	if note != "" {
		weak(note)
	}
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: runningSvcTag, TableTag: runningSvcTag,
		Record: g.services, Columns: gridColumns(serviceColumns, v.services, cx),
		Widths: g.widths, Sort: &g.servicesSort, Order: g.servicesShown,
		NoRowNumbers: true, State: &g.servicesGrid,
	})
	inst.gridResult("services", res)
	g.servicesSort.Apply(res)
	if res.Clicked >= 0 && res.Clicked < int64(len(v.services)) {
		inst.selectGesture(v.services[res.Clicked].id)
	}
}

// renderServiceActions is Start, Stop, Pause and Resume over the shown
// services. Stop asks first and names the windows that lose the service;
// the others are undone by their counterpart and do not ask.
func (inst *App) renderServiceActions(v *runningView) {
	sv := &inst.svc
	if sv.stopArmed != nil {
		c.Label("Stop " + armedServiceNames(v, sv.stopArmed) + "?").Send()
		if c.Button(inst.ids.PrepareStr("svc-stop-confirm"), c.Atoms().Text(icons.PhStop+" Stop "+countOf(len(sv.stopArmed), "service", "services")).Keep()).SendResp().HasPrimaryClicked() {
			ids := sv.stopArmed
			inst.disarmStop()
			for _, id := range ids {
				inst.serviceGesture(opStopService, id)
			}
		}
		if c.Button(inst.ids.PrepareStr("svc-stop-keep"), c.Atoms().Text("Keep running").Keep()).SendResp().HasPrimaryClicked() {
			inst.disarmStop()
		}
		return
	}
	start, stop, pause, resume := inst.serviceTargets(v, inst.running.servicesShown)
	button := func(id string, icon string, verb string, ids []string, hover string, act func()) {
		for range c.EnabledUi(len(ids) > 0).KeepIter() {
			for range c.HoverText(hover).KeepIter() {
				if c.Button(inst.ids.PrepareStr(id), c.Atoms().Text(fmt.Sprintf("%s %s %d shown", icon, verb, len(ids))).Keep()).SendResp().HasPrimaryClicked() {
					act()
				}
			}
		}
	}
	button("svc-start", icons.PhPlay, "Start", start, "Starts every service the filter shows that does not run; each then runs until it is stopped", func() {
		for _, id := range start {
			inst.serviceGesture(opStartService, id)
		}
	})
	button("svc-stop", icons.PhStop, "Stop", stop, "Stops every running service the filter shows, after asking; windows that need one go on without it", func() {
		sv.stopArmed, sv.stopArmedFilter = slices.Clone(stop), inst.runFilter
	})
	button("svc-pause", icons.PhPause, "Pause", pause, "Asks every running service the filter shows to stop its work, where it can; it keeps its state", func() {
		for _, id := range pause {
			inst.serviceGesture(opPauseService, id)
		}
	})
	if len(resume) == 0 {
		return
	}
	if c.Button(inst.ids.PrepareStr("svc-resume"), c.Atoms().Text(fmt.Sprintf("%s Resume %d shown", icons.PhPlay, len(resume))).Keep()).SendResp().HasPrimaryClicked() {
		for _, id := range resume {
			inst.serviceGesture(opResumeService, id)
		}
	}
}
