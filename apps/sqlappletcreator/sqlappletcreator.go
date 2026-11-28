// Package sqlappletcreator is the standalone SQL-applet authoring window
// (ADR-0132 Update "O4" / ADR-0135 §SD7). It was the "Save applet" menu
// inlined in the SQL Playground's toolbar; factored into its own app, the
// playground opens it over `runtime.windowhost.open` with the current buffer, and it
// composes the ADR-0132 §SD1 document. Two outputs (O4 "A+B"): Save publishes
// it on `runtime.applet.store.save` — the store service (apps/sqlapplet) validates,
// persists, and mints a live manifest; Export writes it to a user-chosen file
// through the fs Powerbox save dialog (a durable, user-owned artifact). This
// app never imports the playground or the host, only the neutral contracts
// (appletcreatecfg, appletstore, fsbroker).
package sqlappletcreator

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/sqlappletcreator/appletcreatecfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appletstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sqleditor"
)

// The board's sources and codes (ADR-0413). A save or an export that did
// not do what was asked is an event of its gesture; a successful outcome
// stays the status line's note.
const (
	sourceSave   = "save"
	sourceExport = "export"

	codeDraftInvalid = "draft_invalid"
	codeNoBus        = "no_bus"
	codeSaveFailed   = "save_failed"
	codeSaveRefused  = "save_refused"
	codeExportFailed = "export_failed"
)

// App is the authoring window. A fresh instance per Open (factory dispatch);
// the launch config seeds the SQL buffer and endpoint at Mount, the user
// fills slug/title/summary/icon, and Save or Export emits. The draft fields are stable
// heap storage the TextEdit bindings write back across frames (the imzero2
// stable-pointer rule).
type App struct {
	// ioCtx is app.ContextOf(mountCtx): the ctx its persist and bus calls
	// run under when no call of its own carries one.
	ioCtx context.Context
	ids   *c.WidgetIdStack
	bus   app.BusI
	log   zerolog.Logger
	// tasks runs Save and Export as keelson tasks owned by this window.
	tasks task.TaskApiI

	// editor is the shared SQL editing surface (ADR-0147), built at Mount on
	// the app's ids; it holds the caret channel and the colour tiers across
	// frames.
	editor *sqleditor.Editor

	sql      string // seeded from the launch config; editable
	slug     string
	title    string
	summary  string
	icon     string
	endpoint string // launch-config endpoint id ("" / "default" / "introspection")

	// mu guards the async outcome, delivered off the frame goroutine (both the
	// store round-trip and the Powerbox dialog block, so both run off-thread —
	// the helphost Copy precedent). The two busy flags are independent; status
	// is the shared last-outcome line and statusAt when statusLocked set it.
	mu         sync.Mutex
	saveBusy   bool
	exportBusy bool
	status     string
	statusAt   time.Time
	// problems is the window's board; board() gives it. chip is the
	// status line's part.
	problems  *problems.Board
	boardOnce sync.Once
	chip      problemview.State
	// saveOutcome is the last save's settled outcome, what an asynchronous
	// save call settles with once saveBusy clears (sqlappletcreator_ops.go).
	saveOutcome SaveOutcome

	// frameCtx is the current frame's context, for routing the Save button
	// through the catalog (ADR-0269 §SD8); nil outside a host's frame.
	frameCtx app.FrameContextI
	// fieldHandles are the four draft fields' and the editor's widgets, as
	// last drawn: the draft counts as being edited while the person is in
	// one of them (ADR-0269 §SD4).
	fieldHandles [5]widgethandle.WidgetHandle
}

var _ app.AppI = (*App)(nil)

func (inst *App) Manifest() app.Manifest { return manifest }

func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ioCtx = app.ContextOf(ctx)
	inst.ids = ctx.Ids()
	inst.editor = sqleditor.New(inst.ids, "sql")
	inst.bus = ctx.Bus()
	inst.log = ctx.Log()
	inst.tasks = task.ForApp(ctx)
	inst.problems = problems.Attach(ctx)
	if raw := ctx.LaunchConfig(); len(raw) > 0 {
		cfg, dErr := buscodec.Decode[appletcreatecfg.AppletCreate](raw)
		if dErr != nil {
			// The host validated the claimed kind at the boundary, so a decode
			// failure here is a real defect (codec drift, corrupt bytes) — a
			// failed mount, never a silently empty buffer (ADR-0135 §SD4).
			err = eh.Errorf("sqlappletcreator: decode launch config: %w", dErr)
			return
		}
		inst.applyLaunch(cfg)
		return
	}
	if seed := DraftSeed.Get(); seed != "" {
		err = inst.applySeed(seed)
	}
	return
}

// applyLaunch seeds the buffer and its endpoint from a launch config.
func (inst *App) applyLaunch(cfg appletcreatecfg.AppletCreate) {
	inst.sql = cfg.Sql
	inst.endpoint = cfg.Endpoint
}

// draftSeed is DraftSeed's value: the launch config's two fields and the
// four the window otherwise takes from the person.
type draftSeed struct {
	Sql      string
	Endpoint string
	Slug     string
	Title    string
	Summary  string
	Icon     string
}

// applySeed fills the draft from DraftSeed. A value that is not the JSON it
// names fails the mount, as a launch config that does not decode does: a
// scene that seeded a draft and got an empty form would assert against the
// wrong window.
func (inst *App) applySeed(seed string) (err error) {
	var d draftSeed
	if err = json.Unmarshal([]byte(seed), &d, json.RejectUnknownMembers(true)); err != nil {
		err = eh.Errorf("sqlappletcreator: decode the draft seed: %w", err)
		return
	}
	inst.applyLaunch(appletcreatecfg.AppletCreate{Sql: d.Sql, Endpoint: d.Endpoint})
	inst.slug, inst.title, inst.summary, inst.icon = d.Slug, d.Title, d.Summary, d.Icon
	return
}

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.frameCtx = ctx
	inst.renderForm()
	return
}

func (inst *App) Unmount(ctx app.MountContextI) (err error) { return }

// renderForm draws the whole window: the buffer (editable — a plainly-opened
// window can paste its own), the slug/title/icon drafts, the endpoint note,
// the Save / Export actions, and the last outcome line.
func (inst *App) renderForm() {
	for range c.PanelCentralInside().KeepIter() {
		for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
			inst.renderFormBody()
		}
	}
}

// renderFormBody is the form without its panel and scroll area, so a host
// that owns both (the tour, sqlappletcreator_tour.go) draws the same
// widgets.
func (inst *App) renderFormBody() {
	ids := inst.ids
	for rt := range c.RichTextLabel("Author the buffer below as a SQL applet: give it a slug, title, and optional icon. Save publishes it into the running system (it joins the Apps menu after the store validates and classifies it, ADR-0132 O4); Export writes the document to a file you choose.") {
		rt.Small().Weak()
	}
	c.Separator().Send()

	c.Label("SQL").Send()
	// The shared editing surface (ADR-0147 §SD3): gutter, marks lane,
	// lexical-then-semantic colour and the statement tint arrive with
	// it. The Decoration is zero — this app has no analysis of its own
	// to contribute, which is the point of the seam being optional.
	res := inst.editor.Bind(sqleditor.Frame{
		Value: &inst.sql,
		Rows:  8,
		Hint:  "-- the query this applet runs",
	})
	inst.editor.Render(sqleditor.Decoration{})
	inst.fieldHandles[4] = inst.editor.TextHandle()
	// Run-under-cursor is inherited rather than implemented: the app
	// has only ever shipped whole buffers, so say which statement a
	// run would take when the buffer holds more than one.
	if res.Total > 1 {
		for rt := range c.RichTextLabel(fmt.Sprintf(
			"%d statements — the applet stores the whole buffer; the caret is in statement %d.",
			res.Total, res.Number)) {
			rt.Small().Weak()
		}
	}

	for range c.Horizontal().KeepIter() {
		c.Label("slug").Send() // designlint:ignore=L1 (field caption; lowercase matches its control's own options)
		inst.fieldHandles[0] = widgethandle.Make(ids.PrepareStr("slug").Derive())
		c.TextEdit(ids.PrepareStr("slug"), inst.slug, false).
			HintText("lowercase-dashes").
			SendRespVal(&inst.slug)
	}
	for range c.Horizontal().KeepIter() {
		c.Label("title").Send() // designlint:ignore=L1 (field caption; lowercase matches its control's own options)
		inst.fieldHandles[1] = widgethandle.Make(ids.PrepareStr("title").Derive())
		c.TextEdit(ids.PrepareStr("title"), inst.title, false).
			SendRespVal(&inst.title)
	}
	for range c.Horizontal().KeepIter() {
		c.Label("summary").Send() // designlint:ignore=L1 (field caption; lowercase matches its control's own options)
		inst.fieldHandles[2] = widgethandle.Make(ids.PrepareStr("summary").Derive())
		c.TextEdit(ids.PrepareStr("summary"), inst.summary, false).
			HintText("one line: what it does, for whom").
			SendRespVal(&inst.summary)
	}
	for range c.Horizontal().KeepIter() {
		c.Label("icon").Send() // designlint:ignore=L1 (field caption; lowercase matches its control's own options)
		inst.fieldHandles[3] = widgethandle.Make(ids.PrepareStr("icon").Derive())
		c.TextEdit(ids.PrepareStr("icon"), inst.icon, false).
			SendRespVal(&inst.icon)
	}

	if inst.endpoint == appletcreatecfg.EndpointIntrospection {
		for rt := range c.RichTextLabel("Endpoint: introspection — the applet reopens against the in-process keelson /query endpoint, where its bare keelson('…') resolves.") {
			rt.Small().Weak()
		}
	}

	c.Separator().Send()

	inst.mu.Lock()
	saveBusy := inst.saveBusy
	exportBusy := inst.exportBusy
	status, statusAt := inst.status, inst.statusAt
	inst.mu.Unlock()
	// Each action is replaced by a busy label while in flight (the
	// play toolbar pattern — the label holds the slot, no layout jump).
	for range c.Horizontal().KeepIter() {
		if saveBusy {
			c.Label("Saving…").Send()
		} else if c.Button(ids.PrepareStr("save"), c.Atoms().Text("Save applet").Keep()).
			Kind(c.ButtonKindPrimary).SendResp().HasPrimaryClicked() {
			// The one action the form exists for (L2).
			inst.saveGesture()
		}
		if exportBusy {
			c.Label("Exporting…").Send()
		} else if c.Button(ids.PrepareStr("export"), c.Atoms().Text("Export .md…").Keep()).
			SendResp().HasPrimaryClicked() {
			inst.export()
		}
	}
	// The board's chip and the outcome of the last gesture: the note alone
	// over an empty board, after the chip while it is the newer.
	if snap := inst.board().Snapshot(); !snap.Empty() || status != "" {
		for range c.Horizontal().KeepIter() {
			if r := problemview.RenderChip(problemview.Input{Ids: ids, ScopeKey: "problems", Problems: snap, State: &inst.chip,
				Note: status, NoteAt: statusAt}); r.Dismiss != 0 {
				inst.board().Dismiss(r.Dismiss)
			}
		}
	}
}

// board is the window's board: the instance's from Mount, or one of its
// own for a window that was not mounted (a test, the tour). Safe from any
// goroutine.
func (inst *App) board() (b *problems.Board) {
	inst.boardOnce.Do(func() {
		if inst.problems == nil {
			inst.problems = problems.NewBoard(appletcreatecfg.AppId, 0, zerolog.Nop())
		}
	})
	return inst.problems
}

// fail reports a gesture that did not do what was asked, and lets the
// note of the one before go. Safe from any goroutine.
func (inst *App) fail(source string, p problems.Problem) {
	inst.setStatus("")
	inst.board().Report(source, p)
}

// statusLine is what the window's status line says: the worst problem's
// sentence while the board holds one, else the last outcome.
func (inst *App) statusLine(status string) (line string) {
	if line = inst.board().Snapshot().WorstMessage(problems.SeverityInfo); line == "" {
		line = status
	}
	return
}

// composeDoc renders the current drafts into the ADR-0132 §SD1 document and
// returns it with the trimmed slug (used as the store key / export filename
// stem). Validation beyond the trivially-local (title required, empty buffer,
// fence guard) is deliberately the store service's — the one gate the
// committed corpus test also uses. The endpoint is part of the buffer's
// reproduction context (§SD1): a buffer authored against the in-process
// introspection endpoint — where bare keelson('…') is the dialect — must
// reopen there, so only that case stamps the frontmatter.
func (inst *App) composeDoc() (doc []byte, slug string, err error) {
	slug = strings.TrimSpace(inst.slug)
	title := strings.TrimSpace(inst.title)
	summary := strings.TrimSpace(inst.summary)
	icon := strings.TrimSpace(inst.icon)
	endpoint := ""
	if inst.endpoint == appletcreatecfg.EndpointIntrospection {
		endpoint = "introspection"
	}
	doc, err = appletstore.ComposeAppletDoc(title, summary, icon, endpoint, inst.sql)
	return
}

// submit composes the current buffer and publishes it to the applet store
// (O4 "A" — mint into the running system). The store is the moderation gate;
// this app only composes and reports the reply.
func (inst *App) submit() {
	_ = inst.startSave()
}

// startSave is submit with its local refusal returned: a draft that does not
// compose, or no bus to send it on, is refused before anything is in flight
// (and said in the status line too). Otherwise the save is in flight when it
// returns, and saveOutcome holds its reply once saveBusy clears.
func (inst *App) startSave() (err error) {
	doc, slug, err := inst.composeDoc()
	if err != nil {
		inst.fail(sourceSave, problems.Problem{Code: codeDraftInvalid, Message: "The applet was not saved: " + err.Error() + "."})
		err = app.RefuseOperation(err.Error())
		return
	}
	payload, err := appletstore.EncodeSaveRequest(appletstore.SaveRequest{Slug: slug, Doc: doc})
	if err != nil {
		inst.fail(sourceSave, problems.Problem{Code: codeSaveFailed, Cause: err, Message: "The applet could not be put into a save request; nothing was sent."})
		return
	}
	if inst.bus == nil {
		const msg = "no bus wired — cannot reach the applet store"
		inst.fail(sourceSave, problems.Problem{Code: codeNoBus, Message: "Saving needs the app runtime's bus to reach the applet store, which this host does not give the window."})
		err = app.RefuseOperation(msg)
		return
	}
	inst.mu.Lock()
	if inst.saveBusy {
		inst.mu.Unlock()
		err = app.RefuseOperation(reasonSaving)
		return
	}
	inst.saveBusy = true
	inst.saveOutcome = SaveOutcome{Slug: slug}
	inst.statusLocked("saving " + slug + "…")
	inst.mu.Unlock()
	go func() {
		// Clear the busy gate only after the outcome is written (the export()
		// pattern): resetting it before setStatus would briefly re-show the
		// live button while status still read "saving…", inviting a
		// double-fire of the same save.
		defer func() {
			inst.mu.Lock()
			inst.saveBusy = false
			inst.mu.Unlock()
		}()
		_ = task.RunToCompletion(inst.tasks, task.SpawnOpts{Kind: "sqlappletcreator.save", Title: "save " + slug}, func() (failed error) {
			replyBytes, reqErr := inst.bus.Request(inst.ioCtx, appletstore.SubjectSave, payload)
			if reqErr != nil {
				inst.settleSave(SaveOutcome{Slug: slug, Error: reqErr.Error()}, "")
				inst.fail(sourceSave, problems.Problem{Code: codeSaveFailed, Cause: reqErr, Values: []problems.Value{{Key: "slug", Value: slug}},
					Message: "The applet was not saved: the applet store did not answer. Try again once it runs."})
				failed = reqErr
				return
			}
			rep, decErr := appletstore.DecodeSaveReply(replyBytes)
			switch {
			case decErr != nil:
				inst.settleSave(SaveOutcome{Slug: slug, Error: decErr.Error()}, "")
				inst.fail(sourceSave, problems.Problem{Code: codeSaveFailed, Cause: decErr, Values: []problems.Value{{Key: "slug", Value: slug}},
					Message: "The applet store's answer could not be read, so whether the applet was saved is not known."})
				failed = decErr
			case !rep.OK:
				inst.settleSave(SaveOutcome{Slug: slug, Refused: rep.Error}, "")
				// The store's reason is shown as it gave it.
				inst.fail(sourceSave, problems.Problem{Code: codeSaveRefused, Values: []problems.Value{{Key: "slug", Value: slug}},
					Message: "The applet store refused the applet: " + rep.Error})
				failed = eb.Build().Str("reason", rep.Error).Errorf("sqlappletcreator: the store refused the applet")
			default:
				inst.settleSave(SaveOutcome{Saved: true, Slug: slug, Class: rep.Class}, "saved "+slug+" (class "+rep.Class+") — see the Apps menu")
			}
			return
		})
	}()
	return
}

// export composes the current buffer and writes it to a user-chosen file
// through the fs Powerbox save dialog (O4 "B" — a durable, user-owned
// artifact, distinct from the mint). The host renders the picker overlay; the
// broker grants a one-shot write handle for the path the user picks. Both bus
// round-trips block, so the flow runs off the frame goroutine.
func (inst *App) export() {
	doc, slug, err := inst.composeDoc()
	if err != nil {
		inst.fail(sourceExport, problems.Problem{Code: codeDraftInvalid, Message: "The applet was not exported: " + err.Error() + "."})
		return
	}
	if inst.bus == nil {
		inst.fail(sourceExport, problems.Problem{Code: codeNoBus, Message: "Exporting needs the app runtime's bus to open the file dialog, which this host does not give the window."})
		return
	}
	name := slug
	if name == "" {
		name = "applet"
	}
	reqBytes, err := fsbroker.MarshalDialogRequest(fsbroker.DialogRequest{SuggestedName: name + ".md"})
	if err != nil {
		inst.fail(sourceExport, problems.Problem{Code: codeExportFailed, Cause: err, Message: "The file dialog could not be asked for; nothing was written."})
		return
	}
	inst.mu.Lock()
	inst.exportBusy = true
	inst.statusLocked("choose a file…")
	inst.mu.Unlock()
	go func() {
		defer func() {
			inst.mu.Lock()
			inst.exportBusy = false
			inst.mu.Unlock()
		}()
		_ = task.RunToCompletion(inst.tasks, task.SpawnOpts{Kind: "sqlappletcreator.export", Title: "export " + name + ".md"}, func() (failed error) {
			rawReply, rerr := app.RequestWithin(inst.ioCtx, inst.bus, fsbroker.DialogTimeout, fsbroker.SubjectDialogWrite, reqBytes)
			if rerr != nil {
				inst.exportFailed(rerr, "The file dialog did not answer; nothing was written.")
				failed = rerr
				return
			}
			dr, jerr := fsbroker.UnmarshalDialogReply(rawReply)
			if jerr != nil {
				inst.exportFailed(jerr, "The file dialog's answer could not be read; nothing was written.")
				failed = jerr
				return
			}
			if !dr.Granted {
				msg := "export cancelled"
				if dr.Reason != "" {
					msg += ": " + dr.Reason
				}
				inst.setStatus(msg)
				return
			}
			// The write-handle op replies a DialogReply acking whether the bytes
			// landed (unlike the read op, which replies the raw body).
			writeReply, werr := app.RequestWithin(inst.ioCtx, inst.bus, fsbroker.HandleOpTimeout, dr.HandleSubjectPrefix+".write", doc)
			if werr != nil {
				inst.exportFailed(werr, "The file was not written: the file service did not answer.")
				failed = werr
				return
			}
			wr, perr := fsbroker.UnmarshalDialogReply(writeReply)
			if perr != nil {
				inst.exportFailed(perr, "The file service's answer could not be read, so whether the file was written is not known.")
				failed = perr
				return
			}
			if !wr.Granted {
				inst.fail(sourceExport, problems.Problem{Code: codeExportFailed, Message: "The file was not written: " + wr.Reason})
				failed = eb.Build().Str("reason", wr.Reason).Errorf("sqlappletcreator: export write refused")
				return
			}
			inst.setStatus("exported " + name + ".md")
			return
		})
	}()
}

// settleSave records a save's outcome and its status line together, so the
// settle that reads the outcome never sees the previous save's.
func (inst *App) settleSave(o SaveOutcome, status string) {
	inst.mu.Lock()
	inst.saveOutcome = o
	inst.statusLocked(status)
	inst.mu.Unlock()
}

// exportFailed reports an export that ended on err.
func (inst *App) exportFailed(err error, msg string) {
	inst.fail(sourceExport, problems.Problem{Code: codeExportFailed, Cause: err, Message: msg})
}

func (inst *App) setStatus(s string) {
	inst.mu.Lock()
	inst.statusLocked(s)
	inst.mu.Unlock()
}

// statusLocked sets the status line's note and when it was set; mu is held.
func (inst *App) statusLocked(s string) {
	inst.status, inst.statusAt = s, time.Now()
}
