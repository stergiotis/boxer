package agentconsole

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/opsdemo"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// keepRows bounds the call log.
const keepRows = 50

// statusWait is how long one status poll waits for a final phase.
const statusWait = 2 * time.Second

// stopWait bounds the grant's stop at close.
const stopWait = time.Second

// row is one call in the log.
type row struct {
	key    string
	op     string
	phase  string
	reason string
	result string
}

// App is one console window. Calls run on goroutines in the window's
// lifetime scope, which the host drains at close (ADR-0322); what they learn
// lands under mu and is drawn by the next Frame.
type App struct {
	ids *c.WidgetIdStack
	log zerolog.Logger
	bus app.BusI
	cli *agent.Client
	// scope is the window's lifetime; ownScope says the host gave none and
	// the console made its own, which Unmount then retires.
	scope    *lifetime.Scope
	ownScope bool

	// Bound to widgets; render goroutine only.
	openApp      string
	destinations string
	windowKey    string
	op           string
	args         string
	n            int
	// problems is the window's problem board (ADR-0413): a request the
	// host refused or could not answer, and a gesture that lacked what it
	// needs. Safe from the request goroutines; problemsChip is the state
	// of its chip, render goroutine only. The note is the last outcome and
	// noteAt when it was set, both written by noteLocked.
	problems     *problems.Board
	problemsChip problemview.State

	mu        sync.Mutex
	grant     agent.Grant
	note      string
	noteAt    time.Time
	rows      []*row
	inflight  int
	openedKey uint64
}

var _ app.AppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{ids: c.NewWidgetIdStack(), op: "get_state", args: "{}", openApp: "opsdemo",
		destinations: DestinationsSeed.Get()}
	return
}

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }

func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.log = ctx.Log()
	inst.problems = problems.Attach(ctx)
	inst.bus = ctx.Bus()
	inst.cli = agent.NewClient(inst.bus)
	if inst.scope = ctx.Lifetime(); inst.scope == nil {
		// A host without a lifetime scope (a bare test context).
		inst.scope, inst.ownScope = lifetime.New(nil), true
	}
	// A grant ends with its coordinator (ADR-0269 §SD6): the stop runs once
	// the calls have left, off the render goroutine, before the host closes
	// the bus.
	inst.scope.OnDrained(inst.stopGrant)
	return
}

// Unmount has nothing to wait for: the host retired the scope before it and
// drains it after (ADR-0322), and a scope of the console's own retires here.
func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	if inst.ownScope {
		inst.scope.Retire()
	}
	return
}

// stopGrant ends the grant the console still holds, under the drain's tail.
func (inst *App) stopGrant(tail context.Context) {
	inst.mu.Lock()
	handle := inst.grant.Handle
	inst.grant = agent.Grant{}
	inst.mu.Unlock()
	if handle == "" {
		return
	}
	stopCtx, cancel := context.WithTimeout(tail, stopWait)
	defer cancel()
	if err := inst.cli.Stop(stopCtx, handle); err != nil {
		inst.log.Debug().Err(err).Msg("agentconsole: the grant was not stopped at close")
	}
}

// spawn runs fn off the render goroutine, as work of the window's scope: the
// host refuses runtime.agent requests made on the render goroutine, and
// waits for the scope's work at close. Once the scope retired nothing
// starts.
func (inst *App) spawn(fn func(ctx context.Context)) {
	inst.mu.Lock()
	inst.inflight++
	inst.mu.Unlock()
	started := inst.scope.Go(func(ctx context.Context) {
		defer func() {
			inst.mu.Lock()
			inst.inflight--
			inst.mu.Unlock()
		}()
		fn(ctx)
	})
	if !started {
		inst.mu.Lock()
		inst.inflight--
		inst.mu.Unlock()
	}
}

func (inst *App) setNote(s string) {
	inst.mu.Lock()
	inst.noteLocked(s)
	inst.mu.Unlock()
}

// noteLocked sets the outcome note and when it was set; inst.mu is held.
func (inst *App) noteLocked(s string) {
	inst.note = s
	inst.noteAt = time.Now()
}

// The board's sources: the request each record is about.
const (
	sourceOpen     = "open"
	sourceGrant    = "grant"
	sourceStop     = "stop"
	sourceDescribe = "describe"
	sourceTurn     = "turn"
	sourceGesture  = "gesture"
)

// refuse records a gesture that lacked what it needs: an event, since what
// it lacked is a field the person fills, not a state of the window.
func (inst *App) refuse(code string, message string) {
	inst.problems.Report(sourceGesture, problems.Problem{Code: code, Message: message})
}

func (inst *App) instance() (key uint64, ok bool) {
	key, err := strconv.ParseUint(strings.TrimSpace(inst.windowKey), 10, 64)
	ok = err == nil && key != 0
	return
}

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.mu.Lock()
	if inst.openedKey != 0 {
		// Before the key's widget draws, so the field shows it this frame.
		inst.windowKey = strconv.FormatUint(inst.openedKey, 10)
		inst.openedKey = 0
	}
	grant, note, noteAt, inflight := inst.grant, inst.note, inst.noteAt, inst.inflight
	rows := slices.Clone(inst.rows)
	inst.mu.Unlock()

	for range c.HorizontalTop().KeepIter() {
		if c.Button(inst.ids.PrepareStr("open-demo"), c.Atoms().Text("Open operations demo").Keep()).SendResp().HasPrimaryClicked() {
			inst.openDemo(string(opsdemo.AppId))
		}
		c.TextEdit(inst.ids.PrepareStr("open-app"), inst.openApp, false).DesiredWidth(90).HintText("app").AccessibleName("App").SendRespVal(&inst.openApp)
		if c.Button(inst.ids.PrepareStr("open-app-button"), c.Atoms().Text("Open").Keep()).SendResp().HasPrimaryClicked() {
			inst.openDemo(strings.TrimSpace(inst.openApp))
		}
		c.Label("Window").Send()
		c.TextEdit(inst.ids.PrepareStr("window-key"), inst.windowKey, false).DesiredWidth(80).HintText("window key").AccessibleName("Window key").SendRespVal(&inst.windowKey)
		if c.Button(inst.ids.PrepareStr("grant"), c.Atoms().Text("Request grant").Keep()).SendResp().HasPrimaryClicked() {
			inst.requestGrant()
		}
		if c.Button(inst.ids.PrepareStr("stop"), c.Atoms().Text("Stop").Keep()).SendResp().HasPrimaryClicked() {
			inst.stop()
		}
	}
	for range c.HorizontalTop().KeepIter() {
		c.Label("Destinations").Send()
		c.TextEdit(inst.ids.PrepareStr("destinations"), inst.destinations, false).DesiredWidth(320).
			HintText("e.g. keelson:apps, clickhouse:localhost:8123").AccessibleName("Destinations").SendRespVal(&inst.destinations)
	}
	grantLine := "no grant"
	if grant.Handle != "" {
		grantLine = "grant " + grant.Task
	}
	c.Label(grantLine).Send()
	for range c.HorizontalTop().KeepIter() {
		c.Label("Operation").Send()
		c.TextEdit(inst.ids.PrepareStr("op"), inst.op, false).DesiredWidth(140).HintText("operation").AccessibleName("Operation").SendRespVal(&inst.op)
		if c.Button(inst.ids.PrepareStr("describe"), c.Atoms().Text("Describe").Keep()).SendResp().HasPrimaryClicked() {
			inst.describe()
		}
		if c.Button(inst.ids.PrepareStr("capture"), c.Atoms().Text("Capture").Keep()).SendResp().HasPrimaryClicked() {
			inst.capture(agent.CaptureFormatSvg)
		}
		if c.Button(inst.ids.PrepareStr("capture-png"), c.Atoms().Text("Capture PNG").Keep()).SendResp().HasPrimaryClicked() {
			inst.capture(agent.CaptureFormatPng)
		}
		if c.Button(inst.ids.PrepareStr("turn"), c.Atoms().Text("Turn").Keep()).SendResp().HasPrimaryClicked() {
			inst.turn()
		}
	}
	c.TextEdit(inst.ids.PrepareStr("args"), inst.args, true).DesiredRows(3).HintText("arguments").AccessibleName("Arguments").SendRespVal(&inst.args)
	if c.Button(inst.ids.PrepareStr("call"), c.Atoms().Text("Call").Keep()).Kind(c.ButtonKindPrimary).SendResp().HasPrimaryClicked() {
		inst.call()
	}
	r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: inst.problems.Snapshot(), State: &inst.problemsChip,
		Note: note, NoteAt: noteAt})
	if r.Dismiss != 0 {
		inst.problems.Dismiss(r.Dismiss)
	}
	if inflight > 0 {
		c.Label("waiting on " + strconv.Itoa(inflight) + " request(s)").Send()
	}
	for _, r := range slices.Backward(rows) {
		line := r.key + " · " + r.op + " · " + r.phase
		if r.reason != "" {
			line += " · " + r.reason
		}
		c.Label(line).Wrap().Send()
		if r.result != "" {
			c.Label("    " + r.result).Wrap().Send()
		}
	}
	return
}

// openDemo opens a window of an app by id or subject alias.
func (inst *App) openDemo(name string) {
	bus := inst.bus
	target := app.AppIdT(name)
	for _, m := range app.AllManifests() {
		if string(m.Id) == name || m.SubjectAlias() == name {
			target = m.Id
		}
	}
	inst.spawn(func(ctx context.Context) {
		key, err := windowopen.RequestOpen(ctx, bus, target, "", nil)
		inst.problems.Check(sourceOpen, err, problems.Problem{Code: "open_failed",
			Message: "The host did not open a window of " + name + "; check the app's id."})
		if err != nil {
			return
		}
		inst.mu.Lock()
		inst.openedKey = key
		inst.noteLocked("opened window " + strconv.FormatUint(key, 10))
		inst.mu.Unlock()
	})
}

func (inst *App) requestGrant() {
	key, ok := inst.instance()
	if !ok {
		inst.refuse("no_window_key", "A grant needs a window key: give one first.")
		return
	}
	var dests []string
	for _, d := range strings.Split(inst.destinations, ",") {
		if d = strings.TrimSpace(d); d != "" {
			dests = append(dests, d)
		}
	}
	inst.setNote("asked the person; waiting for approval")
	inst.spawn(func(ctx context.Context) {
		g, err := inst.cli.Request(ctx, agent.GrantRequest{Plan: "drive window " + strconv.FormatUint(key, 10) + " by hand",
			Entries: []agent.GrantEntry{{Instance: key, Mode: agent.ModeAct}}, Destinations: dests})
		inst.problems.Check(sourceGrant, err, problems.Problem{Code: "grant_failed",
			Message: "The grant was not given; the cause says why."})
		if err != nil {
			inst.setNote("")
			return
		}
		inst.mu.Lock()
		inst.grant = g
		inst.noteLocked("act on window " + strconv.FormatUint(key, 10))
		inst.mu.Unlock()
	})
}

func (inst *App) stop() {
	inst.mu.Lock()
	handle := inst.grant.Handle
	inst.grant = agent.Grant{}
	inst.mu.Unlock()
	if handle == "" {
		return
	}
	inst.spawn(func(ctx context.Context) {
		if err := inst.cli.Stop(ctx, handle); err != nil {
			inst.problems.Report(sourceStop, problems.Problem{Code: "stop_failed", Message: "The host did not confirm the grant's end.", Cause: err})
			return
		}
		inst.setNote("stopped")
	})
}

func (inst *App) describe() {
	inst.mu.Lock()
	handle := inst.grant.Handle
	inst.mu.Unlock()
	key, ok := inst.instance()
	if handle == "" || !ok {
		inst.refuse("needs_grant_and_key", "Describe needs a grant and a window key.")
		return
	}
	op := strings.TrimSpace(inst.op)
	inst.spawn(func(ctx context.Context) {
		insts, err := inst.cli.List(ctx, handle)
		inst.problems.Check(sourceDescribe, err, problems.Problem{Code: "list_failed", Message: "The task's windows were not listed, so nothing was described."})
		if err != nil {
			return
		}
		appId := ""
		for _, i := range insts {
			if i.Instance == key {
				appId = i.App
			}
		}
		req := agent.DescribeRequest{App: appId}
		if op != "" {
			req.Operation = op
		}
		apps, err := inst.cli.Describe(ctx, req)
		inst.problems.Check(sourceDescribe, err, problems.Problem{Code: "describe_failed", Message: "The host did not describe the window's app."})
		if err != nil {
			return
		}
		var b strings.Builder
		for _, a := range apps {
			for _, o := range a.Operations {
				b.WriteString(o.Name + " (" + o.Effect + "): " + o.Summary + "\n")
				if o.ArgsSchema != "" {
					b.WriteString("  args " + o.ArgsSchema + "\n")
				}
			}
		}
		inst.setNote(strings.TrimSpace(b.String()))
	})
}

// turn starts a turn the way a coordinator does before each model turn:
// it lists what other writers changed and lifts the task's pauses.
func (inst *App) turn() {
	inst.mu.Lock()
	handle := inst.grant.Handle
	inst.mu.Unlock()
	if handle == "" {
		inst.refuse("needs_grant", "A turn needs a grant.")
		return
	}
	inst.spawn(func(ctx context.Context) {
		changes, err := inst.cli.Turn(ctx, handle)
		inst.problems.Check(sourceTurn, err, problems.Problem{Code: "turn_failed", Message: "The turn was not started."})
		if err != nil {
			return
		}
		var b strings.Builder
		b.WriteString("turn: " + strconv.Itoa(len(changes)) + " change(s) by others")
		for _, ch := range changes {
			b.WriteString("\n  " + ch.Writer + " changed " + strings.Join(ch.Resources, ", ") + " in window " +
				strconv.FormatUint(ch.Instance, 10))
			if ch.Op != "" {
				b.WriteString(" (" + ch.Op + ")")
			}
		}
		inst.setNote(b.String())
	})
}

func (inst *App) newRow(op string) (r *row) {
	inst.n++
	r = &row{key: "k" + strconv.Itoa(inst.n), op: op, phase: "sent"}
	inst.mu.Lock()
	inst.rows = append(inst.rows, r)
	if len(inst.rows) > keepRows {
		inst.rows = inst.rows[len(inst.rows)-keepRows:]
	}
	inst.mu.Unlock()
	return
}

func (inst *App) update(r *row, out agent.Outcome) {
	inst.mu.Lock()
	r.phase, r.reason = out.Phase, out.Reason
	inst.mu.Unlock()
}

func (inst *App) call() {
	inst.mu.Lock()
	handle := inst.grant.Handle
	inst.mu.Unlock()
	key, ok := inst.instance()
	if handle == "" || !ok {
		inst.refuse("needs_grant_and_key", "A call needs a grant and a window key.")
		return
	}
	r := inst.newRow(strings.TrimSpace(inst.op))
	args := inst.args
	inst.spawn(func(ctx context.Context) {
		out, err := inst.cli.Call(ctx, agent.CallRequest{Handle: handle, Instance: key, Operation: r.op, Args: args,
			Key: r.key, Reason: "by hand from the agent console"})
		if err != nil {
			inst.update(r, agent.Outcome{Phase: "error", Reason: err.Error()})
			return
		}
		inst.update(r, out)
		inst.follow(ctx, handle, r, out)
	})
}

func (inst *App) capture(format string) {
	inst.mu.Lock()
	handle := inst.grant.Handle
	inst.mu.Unlock()
	key, ok := inst.instance()
	if handle == "" || !ok {
		inst.refuse("needs_grant_and_key", "A capture needs a grant and a window key.")
		return
	}
	r := inst.newRow("capture " + format)
	inst.spawn(func(ctx context.Context) {
		out, err := inst.cli.CaptureAs(ctx, handle, key, agent.Asked{Key: r.key}, format)
		if err != nil {
			inst.update(r, agent.Outcome{Phase: "error", Reason: err.Error()})
			return
		}
		inst.update(r, out)
		inst.follow(ctx, handle, r, out)
	})
}

// follow polls a call until its phase is final, then reads its result.
func (inst *App) follow(ctx context.Context, handle string, r *row, out agent.Outcome) {
	for !out.Final() && ctx.Err() == nil {
		var err error
		out, err = inst.cli.Status(ctx, handle, r.key, statusWait)
		if err != nil {
			inst.update(r, agent.Outcome{Phase: "error", Reason: err.Error()})
			return
		}
		inst.update(r, out)
	}
	ref := out.ResultRef
	if ref == "" && out.Phase == "completed" {
		ref = out.Job
	}
	if ref == "" {
		return
	}
	res, err := inst.cli.Read(ctx, handle, ref)
	inst.mu.Lock()
	defer inst.mu.Unlock()
	switch {
	case err != nil:
		r.result = "read: " + err.Error()
	case res.DataHandle != "":
		r.result = "confined: data handle " + res.DataHandle + " (" + res.Source + ")"
	case res.Text != "" && res.Untrusted:
		// How a coordinator shows its model untrusted content: delimited
		// and attributed, as data (ADR-0269 §SD7).
		r.result = "untrusted, from " + res.Source + ": " + res.Text
	case res.Text != "":
		r.result = res.Text
	default:
		r.result = res.MediaType + " " + res.Path
		if len(res.Data) > 0 {
			r.result = res.MediaType + " · " + strconv.Itoa(len(res.Data)) + " bytes, sealed"
		}
	}
}
