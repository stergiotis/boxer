package remoteview

import (
	"context"
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/inspector"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/hostwake"
	"github.com/stergiotis/boxer/public/thestack/imzero2/imzero2env"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

const (
	screenKey  = "screen"
	screenName = "Remote screen"

	sourceHost    = "host"
	sourceSession = "session"

	// tintStale lets the window show through a picture that is not live, which
	// dims it in the dark theme and the light one alike.
	tintStale  = c.TintNoneRgba&^0xff | staleAlpha
	staleAlpha = 0x70
)

// session is one watcher and the scope it runs in, a child of the window's;
// retiring the scope ends it.
type session struct {
	watcher *carrierwatch.Watcher
	scope   *lifetime.Scope
	held    *hostCopy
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

	// hosts are the endpoints a person can choose, this machine first.
	hosts   []streamegress.EndpointRecord
	target  target
	size    sizeE
	asked   laneAsked
	fit     fitter
	session *session
	// resume says that a pause ended the session, so the end of the pause
	// opens it again.
	resume bool

	// clipboard holds a clipboardE, read by the session's goroutines too.
	clipboard atomic.Uint32
	storage   app.StorageI
	ioCtx     context.Context
	bus       app.BusI
	note      note
	// perAreaX and perAreaY are the host's points per point of the picture as
	// it was drawn last.
	perAreaX, perAreaY float32
	// keyboard says that keys go to the host.
	keyboard bool

	status carrierwatch.Status
	// picture outlives its session, so a window that lost its host still
	// shows what it saw last. version counts the pictures this window drew.
	picture *videodecode.Picture
	version uint64
	// screen is what to draw instead of the picture's pixels for a host that
	// sends drawing commands.
	screen *carrierwatch.MeshScreen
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
		ids: c.NewWidgetIdStack(), hosts: streamegress.EndpointsOf(Protocol),
		target: target{endpoint: streamegress.EndpointLocal, port: defaultPort},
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
	inst.recallHost()
	if inst.scope = ctx.Lifetime(); inst.scope == nil {
		// A host without a lifetime scope (a bare test context).
		inst.scope, inst.ownScope = lifetime.New(nil), true
	}
	inst.phaseChip = fsmview.New(inst.ids, "phase", inst.machine, fsmview.Options[phaseE]{
		Title: "Connection", Tethered: true, AutoAnchor: true, BadgeTone: phaseTone,
	})
	if seed := AddressSeed.Get(); seed != "" {
		t, sErr := parseSeed(seed, inst.hosts)
		inst.refuse(sErr)
		if sErr == nil {
			inst.target = t
			inst.connect()
		}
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

func (inst *App) connect() {
	inst.disconnect()
	open, err := inst.opener(inst.target, imzero2env.HeadlessListen.Get())
	var w *carrierwatch.Watcher
	queue, held := make(copies, 1), &hostCopy{}
	if err == nil {
		w, err = carrierwatch.New(carrierwatch.Config{
			Open: open, Final: streamegress.Final, DialTimeout: streamegress.ConnectBudget,
			Label: "remote viewer", OnChange: hostwake.Wake, Logger: inst.log,
			OnClipboard: func(text string) { inst.fromHost(held, queue, text) },
		})
	}
	inst.refuse(err)
	if err != nil {
		return
	}
	name := inst.target.endpoint
	inst.problems.Clear(sourceSession)
	inst.picture, inst.screen = nil, nil
	next := &session{watcher: w, scope: lifetime.New(inst.scope), held: held}
	started := next.scope.Go(func(work context.Context) {
		if rErr := w.Run(work); rErr != nil {
			inst.log.Info().Err(rErr).Str("endpoint", name).Msg("remoteview: the watch ended")
		}
	})
	if started { // else the window is leaving
		next.scope.Go(func(work context.Context) { inst.writeCopies(work, queue) })
		inst.session = next
		inst.rememberHost()
	}
}

// refuse shows why the chosen host cannot be watched; nil clears it.
func (inst *App) refuse(err error) {
	inst.problems.Check(sourceHost, err, problems.Problem{Code: "host_refused", Anchor: sourceHost,
		Message: "This host cannot be watched. Choose another one, or give the port of a headless host on this machine."})
}

// disconnect ends the session without waiting for it; its scope is the
// window's to drain. The picture stays.
func (inst *App) disconnect() {
	inst.note.set("") // it was about this session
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
	inst.renderControlLost()
	inst.renderScreen()
	inst.fitHost(time.Now())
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
		if screen, ok := inst.session.watcher.Mesh(); ok {
			w, h, frames, at := screen.Size()
			inst.screen, inst.picture = screen, &videodecode.Picture{W: w, H: h, Seq: frames, At: at}
		} else if pic, _, ok := inst.session.watcher.Picture(); ok && pic != inst.picture {
			inst.screen, inst.picture = nil, pic
			inst.version++
		}
	}
	if t := inst.status.TakenAt; !t.IsZero() && !t.Equal(taken) {
		inst.note.set("Another viewer took control")
	}
	inst.observeLane(time.Now())
	cur, obs := inst.machine.Current(), observePhase(inst.session != nil, inst.status)
	if inst.status.Err != nil && (obs == phaseLost || obs == phaseUnreachable) {
		// Restated while it lasts: the next attempt may fail for another reason.
		p := problems.Problem{Code: "connection_lost", Severity: problems.SeverityWarning, Cause: inst.status.Err,
			Message: reason(inst.status.Err) + ". It is tried again until you disconnect."}
		if obs == phaseUnreachable {
			p.Code, p.Message = "not_reachable", reason(inst.status.Err)+". It is tried again until you cancel."
		}
		inst.problems.Set(sourceSession, p)
	}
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
	case phaseFailed:
		inst.problems.Set(sourceSession, problems.Problem{Code: "cannot_decode", Cause: inst.status.Err,
			Message: "The ffmpeg on this machine cannot decode the host's video. Point IMZERO2_FFMPEG_BIN at one that can, then restart this application."})
	case phaseRefused:
		inst.problems.Set(sourceSession, problems.Problem{Code: "connection_refused", Cause: inst.status.Err,
			Message: reason(inst.status.Err) + ". It is not tried again by itself."})
	case phaseWatching:
		inst.problems.Clear(sourceSession)
	}
}

func (inst *App) renderControls() {
	live := inst.live()
	for range c.Horizontal().KeepIter() {
		entered := inst.renderHost(live)
		label, kind := "Connect", c.ButtonKindPrimary
		if live {
			label, kind = inst.endText(), c.ButtonKindSecondary
		}
		clicked := c.Button(inst.ids.PrepareStr("connect"), c.Atoms().Text(label).Keep()).
			Kind(kind).SendResp().HasPrimaryClicked()
		switch {
		case live && clicked:
			inst.disconnect()
		case !live && (clicked || entered):
			inst.connect()
		}
		inst.renderControl("control")
	}
}

// endText names the command that ends the session.
func (inst *App) endText() (s string) {
	if ph := inst.machine.Current(); ph == phaseConnecting || ph == phaseUnreachable {
		return "Cancel"
	}
	return "Disconnect"
}

func (inst *App) renderStatus() {
	for range c.HorizontalWrapped().KeepIter() {
		inst.phaseChip.Opts.Provenance = inspector.Provenance{Subject: "app.remoteview.session.phase", SourceApp: AppId}
		inst.phaseChip.Opts.Summary = func() {
			if s := inst.summary(); s != "" {
				secondary(s)
			}
			if s := inst.keyboardText(); s != "" {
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
		s = fmt.Sprintf("%d×%d · %s", inst.status.WidthPx, inst.status.HeightPx, inst.lane())
		if !inst.target.local() {
			s = inst.target.endpoint + " · " + s
		}
		if inst.status.Viewers > 1 {
			s += fmt.Sprintf(" · %d viewers", inst.status.Viewers)
		}
		switch {
		case inst.status.InControl:
			s += " · in control"
		case inst.status.Control:
			s += " · asking for control"
		}
	case phaseLost, phaseUnreachable, phaseIdle, phaseConnecting, phaseWaiting, phaseFailed, phaseRefused:
		if inst.picture != nil {
			s = "last picture from " + inst.picture.At.Format(time.TimeOnly)
		}
	}
	return s
}

// lane names what the host's screen travels as.
func (inst *App) lane() (s string) {
	if inst.status.Mesh {
		return "drawing commands"
	}
	return inst.status.Codec.String()
}

// keyboardText says where keys go while in control, which the frame around the
// picture shows too, or that the chosen size waits for control.
func (inst *App) keyboardText() (s string) {
	switch {
	case inst.size == sizeResize && inst.machine.Current() == phaseWatching && !inst.status.Control:
		return "Resized once Control is on"
	case !inst.operating():
		return ""
	case inst.keyboard:
		return "Your keys go to the host"
	}
	return "Click the picture to type there"
}

// emptyText is what the pane says when there is no picture to show: what to
// do. Why there is none is in the status row.
func (inst *App) emptyText() (headline string, body string) {
	switch inst.machine.Current() {
	case phaseConnecting:
		return "Connecting…", "Waiting for the host to answer. Over SSH this can take a few seconds."
	case phaseWaiting, phaseWatching:
		return "Waiting for the first picture…", "The host is connected."
	case phaseUnreachable:
		if inst.target.local() {
			return "No host answers at port " + inst.target.port, "Check that the host is running, and that this is the port it was started with. The window shows its screen as soon as it answers."
		}
		return inst.target.endpoint + " does not answer", "Check that the host is running there, and that this machine can reach it. The window shows its screen as soon as it answers."
	case phaseLost:
		return "The connection ended", "The window shows the host's screen again as soon as it answers."
	case phaseRefused:
		return "There is no connection", "The row above says what has to change. Press Connect after that."
	case phaseFailed:
		return "The host's video cannot be shown", "This machine needs an ffmpeg that decodes it."
	}
	body = "Choose the machine it runs on"
	if len(inst.hosts) < 2 {
		body = "Enter the port it was started with"
	}
	return "See and operate an application that runs without a display",
		body + ", and press Connect. Once you see its screen, switch Control on to operate it. F1 says how to add other machines."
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

func roundsTo(points uint32, scale float32, px int) (yes bool) {
	return int(math.Round(float64(points)*float64(scale))) == px
}

func (inst *App) renderScreen() {
	if w, h, ok := c.CapturePaneSize(inst.ids.ProbeSeq("pane")); ok {
		inst.paneW, inst.paneH = max(0, w-2*inst.edge()), max(0, h-2*inst.edge())
	}
	ph := inst.machine.Current()
	if !inst.operating() {
		inst.keyboard = false // a pause takes the area away without a word
	}
	// The area fills the pane whatever is in it, or the window would take the
	// height of its content. A window does not get narrower than its content
	// either, and the picture is sized from the pane of the frame before, so
	// without the area it would hold the window at its width.
	for range c.ScrollArea().Hscroll(true).Vscroll(true).AutoShrink(false, false).KeepIter() {
		if inst.picture == nil {
			headline, body := inst.emptyText()
			c.AddSpace(max(styletokens.PaddingLoose(styletokens.ActiveDensity()), inst.paneH/4))
			for range c.VerticalCentered().KeepIter() {
				c.LabelAtoms(c.Atoms().BeginRichText(headline).Strong().End().Keep()).Send()
				c.Label(body).Wrap().Send()
			}
			continue
		}
		inst.renderPicture(ph)
	}
}

func (inst *App) renderPicture(ph phaseE) {
	pic := inst.picture
	dw, dh := screenSize(pic.W, pic.H, inst.perPoint, inst.paneW, inst.paneH, inst.size == sizeActual)
	filter, tint := c.FilterLinearE, c.TintNoneRgba
	if ph != phaseWatching && ph != phaseWaiting {
		// What the screen was, not what it is. A stream that starts anew, as
		// after a change of size, is too short a wait to flash for.
		tint = tintStale
	}
	// What is drawn is whole points.
	w, h := uint32(dw), uint32(dh)
	if s := inst.localScale(); inst.size == sizeActual || (roundsTo(w, s, pic.W) && roundsTo(h, s, pic.H)) {
		filter = c.FilterNearestE // pixel for pixel
	}
	perPoint := inst.perPoint
	if perPoint <= 0 {
		perPoint = 1
	}
	inst.perAreaX, inst.perAreaY = float32(pic.W)/perPoint/float32(w), float32(pic.H)/perPoint/float32(h)
	// One id with and without the input area around it, whose block would
	// otherwise change it and with it the texture.
	id := c.MakeAbsoluteIdHighEntropy(inst.ids.PrepareStr(screenKey).Derive())
	draw := func() {
		if inst.screen != nil {
			mesh := c.MakeAbsoluteIdHighEntropy(inst.ids.PrepareStr("mesh").Derive())
			opacity := float32(1)
			if tint == tintStale {
				opacity = staleAlpha / 255.0
			}
			base, revision, data := inst.screen.Take(c.CurrentApplicationState.StateManager.TextureStarved(mesh.Derive()))
			c.MeshScreen(mesh, float32(w), float32(h), base, revision, opacity, data).Send()
			return
		}
		pixels := inst.images.PixelsToSendFor(screenKey, id.Derive(), inst.version, pic.Pixels)
		c.Image(id, uint32(pic.W), uint32(pic.H), inst.version,
			uint8(c.FitFixedE), w, h, uint8(filter), tint, pixels).Send()
	}
	// Both ids are of the window's scope, not of the frame's.
	area := c.MakeAbsoluteIdHighEntropy(inst.ids.PrepareStr(areaKey).Derive())
	frame := c.MakeAbsoluteIdHighEntropy(inst.ids.PrepareStr("frame").Derive())
	operating := inst.operating()
	border := color.Transparent
	switch {
	case operating && inst.keyboard:
		border = color.Hex(styletokens.AccentDefault.AsHex())
	case operating:
		border = color.Hex(styletokens.NeutralBorderFaint.AsHex())
	}
	box := c.Frame(frame).Stroke(inst.edge(), border)
	if ph == phaseWatching && !operating {
		if c.CurrentApplicationState.StateManager.GetResponseByIdRaw(frame.Derive()).HasPrimaryClicked() {
			inst.note.set(noteWatching)
		}
		box = box.SenseClick()
	}
	// Placed by hand and not by a centred layout, which would give the frame
	// and the input area the pane's width and the picture a part of a pixel.
	for range c.HorizontalTop().KeepIter() {
		if room := inst.paneW - float32(w); room > 0 {
			c.AddSpace(wholePixels(room/2, inst.localScale(), math.Floor))
		}
		for range box.KeepIter() {
			if operating {
				for range c.InputArea(area, screenName, inst.status.Cursor).KeepIter() {
					draw()
				}
				continue
			}
			for range c.AccessibleRegion(screenName).KeepIter() {
				draw()
			}
		}
	}
}

// edge is the width of the frame around the picture. It is there also when the
// frame does not show, so that the picture stays where it is.
func (inst *App) edge() (points float32) {
	return wholePixels(styletokens.StrokeStrong, inst.localScale(), math.Ceil)
}

// wholePixels rounds a length in points to pixels of this screen.
func wholePixels(points, scale float32, round func(float64) float64) (rounded float32) {
	if scale <= 0 {
		return points
	}
	return float32(round(float64(points*scale)) / float64(scale))
}
