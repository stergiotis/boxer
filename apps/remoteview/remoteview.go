package remoteview

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/inspector"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/hostwake"
	"github.com/stergiotis/boxer/public/thestack/imzero2/imzero2env"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

const (
	defaultAddress = "127.0.0.1:8089"
	screenKey      = "screen"
	screenName     = "Remote screen"
	addressWidth   = 260

	sourceAddress = "address"
	sourceSession = "session"

	// tintStale lets the window show through a picture that is not live, which
	// dims it in the dark theme and the light one alike.
	tintStale = c.TintNoneRgba&^0xff | 0x70

	tipActualSize = "Show the screen at the size the host lays it out in, and scroll. Off, a screen larger than the window is made smaller to fit; it is never made larger."
)

// session is one watcher and the scope it runs in, a child of the window's;
// retiring the scope ends it.
type session struct {
	watcher *carrierwatch.Watcher
	scope   *lifetime.Scope
}

// App is one window: an address, the session on it and the last picture.
// Everything here belongs to the render goroutine; the watcher has its own.
type App struct {
	ids      *c.WidgetIdStack
	log      zerolog.Logger
	problems *problems.Board
	chip     problemview.State
	scope    *lifetime.Scope
	ownScope bool

	address string
	actual  bool
	session *session
	// resume says that a pause ended the session, so the end of the pause
	// opens it again.
	resume bool

	// control is the switch as drawn; the session has the say.
	control bool
	// clipboard holds a clipboardE, read by the session's goroutines too.
	clipboard atomic.Uint32
	storage   app.StorageI
	ioCtx     context.Context
	bus       app.BusI
	note      note
	// perAreaX and perAreaY are the host's points per point of the picture as
	// it was drawn last.
	perAreaX, perAreaY float32

	status carrierwatch.Status
	// picture outlives its session, so a window that lost its host still
	// shows what it saw last. version counts the pictures this window drew.
	picture *videodecode.Picture
	version uint64
	// perPoint is the host's pixels per point, kept like the picture.
	perPoint float32
	images   *c.ImageVersionTracker[string]

	paneW, paneH float32

	machine   *fsmview.Machine[phaseE]
	phaseChip *fsmview.View[phaseE]
}

var _ app.AppI = (*App)(nil)
var _ app.PausableAppI = (*App)(nil)

func newApp() (inst *App) {
	return &App{
		ids: c.NewWidgetIdStack(), address: defaultAddress,
		images: c.NewImageVersionTracker[string](), machine: newPhaseMachine(),
	}
}

func (inst *App) Manifest() (m app.Manifest) { return manifest }

func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.log = ctx.Log()
	inst.problems = problems.Attach(ctx)
	inst.bus, inst.ioCtx = ctx.Bus(), app.ContextOf(ctx)
	if inst.storage = ctx.Storage(); inst.storage != nil {
		raw, found, gErr := inst.storage.Get(inst.ioCtx, clipboardKey)
		switch {
		case gErr != nil:
			inst.clipboard.Store(uint32(clipboardOff))
			inst.log.Warn().Err(gErr).Msg("remoteview: the clipboard setting was not read and is off")
		case found:
			inst.clipboard.Store(uint32(decodeClipboard(raw)))
		}
	}
	if inst.scope = ctx.Lifetime(); inst.scope == nil {
		// A host without a lifetime scope (a bare test context).
		inst.scope, inst.ownScope = lifetime.New(nil), true
	}
	inst.phaseChip = fsmview.New(inst.ids, "phase", inst.machine, fsmview.Options[phaseE]{
		Title: "Connection", Tethered: true, AutoAnchor: true, BadgeTone: phaseTone,
	})
	if seed := AddressSeed.Get(); seed != "" {
		inst.address = seed
		inst.connect()
	}
	return nil
}

func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	inst.disconnect()
	if inst.ownScope {
		inst.scope.Retire()
		<-inst.scope.Done()
	}
	return nil
}

// SetPaused ends the session for the time of a pause. The stream cannot be
// paused itself: skipping a part of it means starting over anyway.
func (inst *App) SetPaused(paused bool) {
	if paused {
		inst.resume = inst.live()
		inst.disconnect()
		return
	}
	if inst.resume {
		inst.resume = false
		inst.connect()
	}
}

// live says whether a session runs or is being retried.
func (inst *App) live() (yes bool) {
	return inst.session != nil && inst.session.watcher.Status().State != carrierwatch.StateStopped
}

// ownScreen refuses the carrier this process itself is served on: the window
// would show itself, and every picture it draws would cause the next.
func ownScreen(address string, listen string) (err error) {
	u, err := carrierwatch.ParseAddress(address)
	if err != nil || listen == "" {
		return err
	}
	_, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return nil // not an address a carrier can be on
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return nil
	}
	// The carrier is on the port it is given and on the next one.
	if p := u.Port(); p == strconv.Itoa(port) || p == strconv.Itoa(port+1) {
		return eb.Build().Str("listen", listen).Errorf("this is the address this window itself is served on")
	}
	return nil
}

func (inst *App) connect() {
	inst.disconnect()
	err := ownScreen(inst.address, imzero2env.HeadlessListen.Get())
	var w *carrierwatch.Watcher
	queue := make(copies, 1)
	if err == nil {
		w, err = carrierwatch.New(carrierwatch.Config{
			Address: inst.address, Label: "remote viewer", OnChange: hostwake.Wake, Logger: inst.log,
			OnClipboard: func(text string) { inst.fromHost(queue, text) },
		})
	}
	inst.problems.Check(sourceAddress, err, problems.Problem{Code: "address_refused", Anchor: sourceAddress,
		Message: "This address cannot be watched. Give the host and port of another headless host on this machine."})
	if err != nil {
		return
	}
	inst.problems.Clear(sourceSession)
	inst.picture = nil
	next := &session{watcher: w, scope: lifetime.New(inst.scope)}
	started := next.scope.Go(func(work context.Context) {
		if rErr := w.Run(work); rErr != nil {
			inst.log.Info().Err(rErr).Str("url", w.URL()).Msg("remoteview: the watch ended")
		}
	})
	if started { // else the window is leaving
		next.scope.Go(func(work context.Context) { inst.writeCopies(work, queue) })
		inst.session = next
	}
}

// disconnect ends the session without waiting for it; its scope is the
// window's to drain. The picture stays.
func (inst *App) disconnect() {
	if inst.session == nil {
		return
	}
	inst.session.scope.Retire()
	inst.session = nil
	inst.problems.Clear(sourceSession)
}

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.forwardInput()
	inst.observe()
	inst.renderControls()
	inst.renderStatus()
	inst.renderScreen()
	return nil
}

// observe takes what the watcher has this frame, so that the rest of the
// frame draws one consistent state.
func (inst *App) observe() {
	taken := inst.status.TakenAt
	inst.status = carrierwatch.Status{}
	if inst.session != nil {
		inst.status = inst.session.watcher.Status()
		if inst.status.PixelsPerPoint > 0 {
			inst.perPoint = inst.status.PixelsPerPoint
		}
		if pic, _, ok := inst.session.watcher.Picture(); ok && pic != inst.picture {
			inst.picture = pic
			inst.version++
		}
	}
	if t := inst.status.TakenAt; !t.IsZero() && !t.Equal(taken) {
		inst.note.set("Another viewer took control")
	}
	cur, obs := inst.machine.Current(), observePhase(inst.session != nil, inst.status)
	if cur == obs {
		return
	}
	if !inst.machine.Mirror(obs) {
		ev := inst.log.Warn()
		if inst.machine.CanReach(cur, obs) {
			ev = inst.log.Debug() // a phase began and ended between two frames
		}
		ev.Stringer("from", cur).Stringer("to", obs).Msg("remoteview: the phase moved along an undeclared edge")
	}
	switch obs {
	case phaseLost:
		inst.problems.Set(sourceSession, problems.Problem{Code: "connection_lost", Severity: problems.SeverityWarning, Cause: inst.status.Err,
			Message: "There is no connection to the host. It is tried again until you disconnect."})
	case phaseFailed:
		inst.problems.Set(sourceSession, problems.Problem{Code: "cannot_decode", Cause: inst.status.Err,
			Message: "The ffmpeg on this machine cannot decode the host's video. Point IMZERO2_FFMPEG_BIN at one that can, then restart this application."})
	case phaseWatching, phaseNoVideo:
		inst.problems.Clear(sourceSession)
	}
}

func (inst *App) renderControls() {
	live := inst.live()
	for range c.Horizontal().KeepIter() {
		c.Label("Host").Selectable(false).Send()
		c.TextEdit(inst.ids.PrepareStr("address"), inst.address, false).
			AccessibleName("Host address").
			HintText(defaultAddress).
			DesiredWidth(addressWidth).
			Interactive(!live).
			CaptureKeys(uint64(keycodes.MaskOf(keycodes.Enter))).
			SendRespVal(&inst.address)
		handle := widgethandle.Make(inst.ids.PrepareStr("address").Derive())
		entered := len(c.CurrentApplicationState.StateManager.GetCapturedKeys(handle)) > 0
		label, kind := "Connect", c.ButtonKindPrimary
		if live {
			label, kind = "Disconnect", c.ButtonKindSecondary
		}
		clicked := c.Button(inst.ids.PrepareStr("connect"), c.Atoms().Text(label).Keep()).
			Kind(kind).SendResp().HasPrimaryClicked()
		switch {
		case live && clicked:
			inst.disconnect()
		case !live && (clicked || entered):
			inst.connect()
		}
		for range c.HoverText(tipActualSize).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("actual"), inst.actual, "Actual size").SendRespVal(&inst.actual)
		}
		inst.renderControl()
	}
}

func (inst *App) renderStatus() {
	for range c.HorizontalWrapped().KeepIter() {
		inst.phaseChip.Opts.Provenance = inspector.Provenance{Subject: "app.remoteview.session.phase", SourceApp: AppId}
		inst.phaseChip.Opts.Summary = func() {
			if s := inst.summary(); s != "" {
				secondary(s)
			}
		}
		inst.phaseChip.Render()
		text, at := inst.note.get()
		r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems",
			Problems: inst.problems.Snapshot(), State: &inst.chip, Note: text, NoteAt: at})
		if r.Dismiss != 0 {
			inst.problems.Dismiss(r.Dismiss)
		}
	}
}

func secondary(s string) {
	col := color.Hex(styletokens.NeutralTextSecondary.AsHex())
	c.LabelAtoms(c.Atoms().BeginRichTextColored(col, color.Transparent, s).Small().End().Keep()).Send()
}

// summary is the chip's line: what is on screen, or when it was.
func (inst *App) summary() (s string) {
	switch inst.machine.Current() {
	case phaseWatching:
		s = fmt.Sprintf("%d×%d · %s", inst.status.WidthPx, inst.status.HeightPx, inst.status.Codec)
		if inst.status.Viewers > 1 {
			s += fmt.Sprintf(" · %d viewers", inst.status.Viewers)
		}
		switch {
		case inst.status.InControl:
			s += " · in control"
		case inst.status.Control:
			s += " · asking for control"
		}
	case phaseLost, phaseIdle, phaseConnecting, phaseWaiting, phaseFailed, phaseNoVideo:
		if inst.picture != nil {
			s = "last picture from " + inst.picture.At.Format(time.TimeOnly)
		}
	}
	return s
}

// emptyText is what the pane says when there is no picture to show.
func (inst *App) emptyText() (headline string, body string) {
	switch inst.machine.Current() {
	case phaseConnecting:
		return "Connecting…", "Waiting for the host to answer."
	case phaseWaiting, phaseWatching:
		return "Waiting for the first picture…", "The host is connected."
	case phaseNoVideo:
		return "This host sends no video", "It sends drawing commands instead, which this window cannot show. Choose a video codec in the host's video output window, or open its page in a browser."
	case phaseLost:
		return "No connection", "Nothing usable answers at this address. It is tried again until you disconnect."
	case phaseFailed:
		return "The host's video cannot be decoded", "The problem in the row above says what is missing."
	}
	return "Watch a headless host", "Enter the address of a host on this machine and press Connect. The window shows its screen, and sends it input once you switch Control on."
}

// screenSize is how large to draw a picture of w×h pixels, in points, in a
// pane of paneW×paneH. perPoint is the host's pixels per point. It is never
// drawn larger than the host lays it out: that would only blur it.
func screenSize(w, h int, perPoint float32, paneW, paneH float32, actual bool) (dw, dh float32) {
	if perPoint <= 0 {
		perPoint = 1
	}
	dw, dh = float32(w)/perPoint, float32(h)/perPoint
	if actual || paneW <= 0 || paneH <= 0 {
		return dw, dh
	}
	scale := min(1, paneW/dw, paneH/dh)
	return max(1, dw*scale), max(1, dh*scale)
}

func (inst *App) renderScreen() {
	if w, h, ok := c.CapturePaneSize(inst.ids.ProbeSeq("pane")); ok {
		inst.paneW, inst.paneH = w, h
	}
	ph := inst.machine.Current()
	if inst.picture == nil || ph == phaseNoVideo {
		headline, body := inst.emptyText()
		c.AddSpace(styletokens.PaddingLoose(styletokens.ActiveDensity()))
		for range c.VerticalCentered().KeepIter() {
			c.LabelAtoms(c.Atoms().BeginRichText(headline).Strong().End().Keep()).Send()
			c.Label(body).Wrap().Send()
		}
		return
	}
	if inst.actual {
		for range c.ScrollArea().Hscroll(true).Vscroll(true).AutoShrink(false, false).KeepIter() {
			inst.renderPicture(ph)
		}
		return
	}
	inst.renderPicture(ph)
}

func (inst *App) renderPicture(ph phaseE) {
	pic := inst.picture
	dw, dh := screenSize(pic.W, pic.H, inst.perPoint, inst.paneW, inst.paneH, inst.actual)
	filter, tint := c.FilterLinearE, c.TintNoneRgba
	if inst.actual {
		filter = c.FilterNearestE
	}
	if ph != phaseWatching {
		tint = tintStale // what the screen was, not what it is
	}
	// What is drawn is whole points.
	w, h := uint32(dw), uint32(dh)
	perPoint := inst.perPoint
	if perPoint <= 0 {
		perPoint = 1
	}
	inst.perAreaX, inst.perAreaY = float32(pic.W)/perPoint/float32(w), float32(pic.H)/perPoint/float32(h)
	// One id with and without the input area around it, whose block would
	// otherwise change it and with it the texture.
	id := c.MakeAbsoluteIdHighEntropy(inst.ids.PrepareStr(screenKey).Derive())
	draw := func() {
		pixels := inst.images.PixelsToSendFor(screenKey, id.Derive(), inst.version, pic.Pixels)
		c.Image(id, uint32(pic.W), uint32(pic.H), inst.version,
			uint8(c.FitFixedE), w, h, uint8(filter), tint, pixels).Send()
	}
	if inst.operating() {
		for range c.InputArea(inst.ids.PrepareStr(areaKey), screenName, inst.status.Cursor).KeepIter() {
			draw()
		}
		return
	}
	for range c.AccessibleRegion(screenName).KeepIter() {
		draw()
	}
}
