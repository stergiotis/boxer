package opsdemo

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// App is one window: the note, the level, and the handles of the widgets
// bound to them, kept so the catalog can tell when the person is editing.
type App struct {
	// ioCtx is app.ContextOf(mountCtx): the ctx its persist and bus calls
	// run under when no call of its own carries one.
	ioCtx  context.Context
	ids    *c.WidgetIdStack
	bus    app.BusI
	note   string
	level  float64
	noteH  widgethandle.WidgetHandle
	levelH widgethandle.WidgetHandle
	// cleared counts the Clear button's gestures, shown so a scene can see
	// the person's path ran.
	cleared int
	// copied counts copies to the clipboard.
	copied int
	// scope is the window's lifetime, where the copy's round trip runs;
	// ownScope says the host gave none and the window made its own.
	scope    *lifetime.Scope
	ownScope bool
	// copyLine is what the broker did with the last copy that went
	// through and copyLineAt when it was set, written off the frame under
	// mu and shown in the window.
	mu         sync.Mutex
	copyLine   string
	copyLineAt time.Time

	// problems is the instance's problem board (ADR-0413): a copy refused
	// or not delivered is an event of "copy", kept until dismissed.
	problems     *problems.Board
	problemsChip problemview.State
}

var _ app.AppI = (*App)(nil)
var _ app.OperationsAppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{ids: c.NewWidgetIdStack(), note: "A note both of you can edit.", level: 50}
	return
}

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }

func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ioCtx = app.ContextOf(ctx)
	inst.ids = ctx.Ids()
	inst.bus = ctx.Bus()
	inst.problems = problems.Attach(ctx)
	if inst.scope = ctx.Lifetime(); inst.scope == nil {
		// A host without a lifetime scope (a bare test context).
		inst.scope, inst.ownScope = lifetime.New(nil), true
	}
	return
}

// copySource names the widget the note is copied from, on the broker's
// record and in the journal's copy entry (ADR-0317 §SD1).
const copySource = string(AppId) + ":note"

// copyNote hands the note to the clipboard broker as a labelled payload,
// off the render goroutine, and shows what the broker did with it once it
// answers: the note is the person's own text, so its label is the zero
// label, plain text.
func (inst *App) copyNote() {
	inst.copied++
	bus, text := inst.bus, inst.note
	if bus == nil {
		inst.copyFailed(problems.Problem{Code: "no_bus", Message: "The note was not copied: this host gives the app no bus."})
		return
	}
	inst.scope.Go(func(context.Context) {
		rec, err := clipboardbroker.Write(inst.ioCtx, bus, clipboardbroker.Payload{Text: text, Source: copySource})
		switch {
		case err != nil && rec.Refused:
			inst.copyFailed(problems.Problem{Code: "copy_refused", Severity: problems.SeverityWarning,
				Message: "The clipboard broker refused the copy: " + rec.Reason + ".",
				Values:  []problems.Value{{Key: "reason", Value: rec.Reason}}})
		case err != nil:
			inst.copyFailed(problems.Problem{Code: "copy_failed", Cause: err,
				Message: "The note was not copied: the request did not reach the clipboard broker. Try again."})
		case rec.Handle != "":
			inst.setCopyLine("copied by reference (" + rec.Handle + "): paste it inside boxer")
		default:
			inst.setCopyLine("copied as " + rec.Verdict() + " · " + strconv.Itoa(rec.Bytes) + " bytes")
		}
	})
}

// copyFailed reports a copy that did not go through as an event, and drops
// the last copy's line, which no longer says what the clipboard holds.
func (inst *App) copyFailed(p problems.Problem) {
	inst.setCopyLine("")
	inst.problems.Report("copy", p)
}

func (inst *App) setCopyLine(line string) {
	inst.mu.Lock()
	inst.copyLine, inst.copyLineAt = line, time.Now()
	inst.mu.Unlock()
}

// Unmount retires a scope of the window's own; the host drains its own.
func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	if inst.ownScope {
		inst.scope.Retire()
	}
	return
}

// Operations serves the catalog for this window.
func (inst *App) Operations() (h app.OperationsHandlerI) { return ops.Bind(inst) }

const hintNote = "note"

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	c.Label("An agent holding a grant for this window changes the note and the level through the app's operations. " +
		"Typing in the note while a change is queued makes the change a conflict: the person wins a tie.").Wrap().Send()
	inst.noteH = widgethandle.Make(inst.ids.PrepareStr("note").Derive())
	c.TextEdit(inst.ids.PrepareStr("note"), inst.note, true).
		DesiredRows(4).
		HintText(hintNote).
		AccessibleName("Note").
		SendRespVal(&inst.note)
	inst.levelH = widgethandle.Make(inst.ids.PrepareStr("level").Derive())
	c.SliderF64(inst.ids.PrepareStr("level"), inst.level, 0, 100).Text("level").SendRespVal(&inst.level)
	for range c.HorizontalTop().KeepIter() {
		if c.Button(inst.ids.PrepareStr("clear"), c.Atoms().Text("Clear").Keep()).SendResp().HasPrimaryClicked() {
			// One path (ADR-0269 §SD8): the button and an agent call the
			// same handler. Where no host serves the catalog, clear here.
			if _, gErr := appops.Gesture[appops.None, appops.None](ctx, opClearNote, appops.None{}); gErr != nil {
				inst.note = ""
			}
			inst.cleared++
		}
		c.Label("cleared " + strconv.Itoa(inst.cleared) + "×").Send()
		if c.Button(inst.ids.PrepareStr("copy"), c.Atoms().Text("Copy").Keep()).Kind(c.ButtonKindPrimary).SendResp().HasPrimaryClicked() {
			if _, gErr := appops.Gesture[appops.None, appops.None](ctx, opCopyNote, appops.None{}); gErr != nil {
				inst.copyNote()
			}
		}
		c.Label("copied " + strconv.Itoa(inst.copied) + "×").Send()
	}
	inst.mu.Lock()
	copyLine, copyLineAt := inst.copyLine, inst.copyLineAt
	inst.mu.Unlock()
	r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: inst.problems.Snapshot(), State: &inst.problemsChip,
		Note: copyLine, NoteAt: copyLineAt})
	if r.Dismiss != 0 {
		inst.problems.Dismiss(r.Dismiss)
	}
	c.Label("note: " + strconv.Itoa(len([]rune(inst.note))) + " characters · level " + strconv.FormatFloat(inst.level, 'f', 1, 64)).Send()
	return
}
