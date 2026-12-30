// Package pickerbridge connects the fs Powerbox service to the egui
// filepicker widget. Hosts call Bridge.Render(ids) once per frame from
// the rendering loop. The bridge pulls pending runtime.fs.dialog requests off
// the service, drives the picker, and completes each dialog via
// Service.Resolve (user picked) or Service.Cancel (user pressed cancel).
//
// ADR-0026 §SD7 M2.6b — the picker IS the cap-broker UI for fs.* grants.
// Wiring: any host that drives a rendering loop calls Render every frame.
// The launcher (widgets package) is the natural integration point; the
// M3 dock host will pull the call into a per-tile overlay.
//
// Single-request semantics: while a dialog is in flight the bridge does
// not start another. Additional pending requests stay queued in the
// service and are processed in subsequent dialogs once the current one
// resolves.
package pickerbridge

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	boxerenv "github.com/stergiotis/boxer/public/config/env"

	"github.com/rs/zerolog"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/filepicker"
)

// Config configures Bridge construction.
type Config struct {
	// FsRoot is the absolute filesystem path the picker is rooted at.
	// Defaults to "/" if zero. The picker can show only paths under this
	// root; the bridge translates io/fs-style picker paths back to
	// absolute paths before calling Service.Resolve.
	FsRoot string
	// StartDir is the io/fs-style initial cwd within FsRoot. Defaults
	// to $HOME (mapped relative to FsRoot) or "." if HOME is unset or
	// outside FsRoot.
	StartDir string
	// TitleOverride replaces the per-op default title ("Open file" /
	// "Save as" / "Pick folder"). Empty leaves the default. Either way the
	// requesting app's name is appended (see attributedTitle).
	TitleOverride string
	// ColumnWidths persists the dialogs' column widths (ADR-0151). Build
	// it with filepicker.NewColumnWidths; the bridge hands it to every
	// dialog it raises, and whoever built it flushes it each frame. nil
	// persists nothing.
	ColumnWidths *colwidth.Resolver
	// Tasks publishes the dialogs' filter searches as background tasks
	// (ADR-0038), built under filepicker.AppId. nil keeps them local to
	// the dialog.
	Tasks task.TaskApiI
}

// Bridge couples the fsbroker.Service queue with a filepicker.Dialog.
type Bridge struct {
	svc  *fsbroker.Service
	log  zerolog.Logger
	cfg  Config
	fsys fs.FS

	picker *filepicker.Dialog
	curReq *fsbroker.PendingRequest
	// lastDir is the directory of the last pick, where the next dialog
	// starts: the person is often after its neighbour. It is the person's
	// place and stays here; no app is told it.
	lastDir string
}

// NewBridge constructs a Bridge with the given config. Idle until Render
// is called every frame.
func NewBridge(svc *fsbroker.Service, log zerolog.Logger, cfg Config) (b *Bridge) {
	if cfg.FsRoot == "" {
		cfg.FsRoot = "/"
	}
	fsys := os.DirFS(cfg.FsRoot)
	if cfg.StartDir == "" {
		cfg.StartDir = defaultStartDir(cfg.FsRoot)
	}
	b = &Bridge{
		svc:  svc,
		log:  log.With().Str("component", "fs.pickerbridge").Logger(),
		cfg:  cfg,
		fsys: fsys,
	}
	return
}

// Render is the per-frame entry point. While a dialog is in flight the
// bridge drives the picker; otherwise it polls the service for new
// pending requests and starts one.
func (inst *Bridge) Render(ids *c.WidgetIdStack) {
	pending := inst.svc.Pending()
	if inst.curReq != nil {
		stillPending := false
		for _, p := range pending {
			if p.Id == inst.curReq.Id {
				stillPending = true
				break
			}
		}
		if !stillPending {
			inst.clearCurrent()
		}
	}
	if inst.curReq == nil {
		if len(pending) == 0 {
			return
		}
		next := pending[0]
		inst.startPicker(ids, &next)
	}
	if inst.picker == nil {
		return
	}
	ev := inst.picker.Render()
	action, picked := ev.Action, ev.Paths
	switch action {
	case filepicker.ActionOpen, filepicker.ActionSave, filepicker.ActionPickFolder:
		if len(picked) == 0 {
			// Defensive: a committed action must carry at least one
			// path. Treat the empty case as a cancel so the queued
			// request doesn't hang.
			_ = inst.svc.Cancel(inst.curReq.Id)
			inst.clearCurrent()
			return
		}
		abs := inst.toAbsolute(picked[0])
		inst.lastDir = pickedDir(action, picked[0])
		_, err := inst.svc.Resolve(inst.curReq.Id, abs)
		if err != nil {
			inst.log.Err(err).Str("reqId", inst.curReq.Id).Msg("pickerbridge: resolve")
		}
		inst.clearCurrent()
	case filepicker.ActionCancel:
		err := inst.svc.Cancel(inst.curReq.Id)
		if err != nil {
			inst.log.Err(err).Str("reqId", inst.curReq.Id).Msg("pickerbridge: cancel")
		}
		inst.clearCurrent()
	}
}

// CurrentRequestId returns the id of the dialog the bridge is currently
// displaying, or "" if idle. Useful for host telemetry and for tests.
func (inst *Bridge) CurrentRequestId() (id string) {
	if inst.curReq != nil {
		id = inst.curReq.Id
	}
	return
}

// startDir is where the next dialog starts: the directory of the last pick
// while it is there, the configured one otherwise.
func (inst *Bridge) startDir() (dir string) {
	if inst.lastDir != "" {
		if info, err := fs.Stat(inst.fsys, inst.lastDir); err == nil && info.IsDir() {
			return inst.lastDir
		}
	}
	return inst.cfg.StartDir
}

// pickedDir is the directory a pick was made in, or the one picked, as an
// io/fs path.
func pickedDir(action filepicker.ActionE, picked string) (dir string) {
	picked = strings.TrimPrefix(picked, "/")
	if action == filepicker.ActionPickFolder && picked != "" {
		return picked
	}
	return path.Dir(picked)
}

// startPicker raises the dialog for req under the frame's id stack. One
// dialog is in flight at a time, so the scope is a constant: the window
// keeps its place from one request to the next.
func (inst *Bridge) startPicker(ids *c.WidgetIdStack, req *fsbroker.PendingRequest) {
	mode, title := pickerOptionsFor(req.Op, inst.cfg.TitleOverride)
	title = attributedTitle(title, appName(app.Manifests(), req.AppId))
	inst.picker = filepicker.New(ids, "fs-picker", filepicker.Options{
		Mode:     mode,
		FS:       inst.fsys,
		StartDir: inst.startDir(),
		// Over the whole file system a link leads nowhere else. A narrower
		// root is a boundary, and following links would step out of it.
		FollowLinks: inst.cfg.FsRoot == "/",
		Title:       title,
		// The pick grants the requesting app a handle: a modal, so no
		// window can cover the dialog that asks for it.
		Modal:        true,
		ColumnWidths: inst.cfg.ColumnWidths,
		Tasks:        inst.cfg.Tasks,
		// Pre-fill the "Save as" filename when the requesting app suggested one.
		DefaultFilename: saveFilenameHint(mode, req.SuggestedName),
	})
	inst.picker.Show()
	inst.curReq = req
}

// saveFilenameHint returns the filename the picker should pre-fill for this
// dialog, or "" when there is nothing to pre-fill. Only ModeSave ("Save as")
// pre-fills — WithDefaultFilename is a no-op in the open/folder modes, but the
// gate keeps the intent explicit. The suggestion is reduced to its base
// component so an app-supplied hint can't seed a directory path (or a
// traversal) into the filename box; the resolved write path still comes from
// the user's picker selection, never this hint. Extracted from startPicker so
// the gating is testable without a real egui render context (same reason as
// pickerOptionsFor).
func saveFilenameHint(mode filepicker.ModeE, suggested string) (name string) {
	if mode != filepicker.ModeSave {
		return ""
	}
	suggested = strings.TrimSpace(suggested)
	if suggested == "" {
		return ""
	}
	return filepath.Base(suggested)
}

// pickerOptionsFor maps a runtime.fs.dialog.{op} subject to the filepicker
// mode + title that startPicker constructs the widget with. Extracted
// so the dispatch logic is testable without spinning up a real egui
// render context. titleOverride (when non-empty) wins over the
// op-derived default; the mode is never overridden — write maps to
// ModeSave, watch maps to ModePickFolder, and everything else (read
// and unknown subjects) stays on ModeOpen.
func pickerOptionsFor(op string, titleOverride string) (mode filepicker.ModeE, title string) {
	mode = filepicker.ModeOpen
	title = "Open file"
	switch op {
	case "write":
		mode = filepicker.ModeSave
		title = "Save as"
	case "watch":
		mode = filepicker.ModePickFolder
		title = "Pick folder to watch"
	}
	if titleOverride != "" {
		title = titleOverride
	}
	return
}

// attributedTitle names the requesting app in the picker's title. The picker
// is the grant prompt (ADR-0026 §SD7): a file the user picks goes to whoever
// asked, and a request can come from a window that is not the one in front,
// so the prompt has to say whose it is. The name comes from the registry by the
// app id the bus recorded for the sender, not from a payload claim. Applied
// after pickerOptionsFor, so a host's TitleOverride replaces the wording and
// never the attribution.
func attributedTitle(title string, name string) (out string) {
	if name == "" {
		return title
	}
	return title + " — for " + name
}

// appName is what the launcher calls the app. It is the id for an app that is
// not registered, and for one whose name another app has too: a prompt that
// grants something may not leave open to which of the two.
func appName(manifests []app.Manifest, id app.AppIdT) (name string) {
	for i := range manifests {
		if manifests[i].Id == id {
			name = strings.TrimSpace(manifests[i].Display)
		}
	}
	if name == "" {
		return string(id)
	}
	for i := range manifests {
		if manifests[i].Id != id && strings.EqualFold(strings.TrimSpace(manifests[i].Display), name) {
			return string(id)
		}
	}
	return
}

func (inst *Bridge) clearCurrent() {
	inst.curReq = nil
	inst.picker = nil
}

// toAbsolute converts a picker-emitted io/fs path back to the absolute
// path the fsbroker.Service expects to open, always confined under FsRoot.
func (inst *Bridge) toAbsolute(ioFsPath string) (abs string) {
	cleaned := filepath.Clean("/" + ioFsPath)
	rel := strings.TrimPrefix(cleaned, "/")
	if inst.cfg.FsRoot == "" || inst.cfg.FsRoot == "/" {
		abs = cleaned
		return
	}
	abs = filepath.Join(inst.cfg.FsRoot, rel)
	return
}

func defaultStartDir(fsRoot string) (dir string) {
	home := boxerenv.Home.Get()
	if home == "" {
		dir = "."
		return
	}
	rel, err := filepath.Rel(fsRoot, home)
	if err != nil || strings.HasPrefix(rel, "..") {
		dir = "."
		return
	}
	dir = filepath.ToSlash(rel)
	return
}
