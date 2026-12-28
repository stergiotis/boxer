package waveform

import (
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/hmi/audiotrack"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/math/numerical/timeticks"
	"github.com/stergiotis/boxer/public/science/audio/peaks"
	"github.com/stergiotis/boxer/public/science/audio/sink"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/axisruler"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// Visuals are the colours and dimensions of the player. Colours are
// literal (not retained) so a per-column colour array can carry them.
type Visuals struct {
	Background     color.Color
	Wave           color.Color // unplayed samples: a neutral ink
	Progress       color.Color // played samples, up to the playhead: the accent
	Playhead       color.Color
	Hover          color.Color // the hairline under the pointer
	HoverText      color.Color
	ChannelDivider color.Color
	// Unbuilt marks the span of the track whose peaks are not built yet
	// (ADR-0208 SD4): a hairline where the waveform will appear.
	Unbuilt color.Color
	// Region, Marker and Curve are the default tints of the layers (SD8); a
	// layer item with a colour of its own overrides them. CurveStrip is the
	// strip background, LabelText the names of regions, markers and curves.
	Region        color.Color
	Marker        color.Color
	Curve         color.Color
	CurveStrip    color.Color
	LabelText     color.Color
	Ruler         axisruler.Style
	RulerHeight   float32 // the strip under the waveform holding the ruler
	ChannelGap    float32 // between channel bands when channels are split
	HoverFontSize float32
}

// DefaultVisuals reads the design-system palette (ADR-0031).
func DefaultVisuals() (vis Visuals) {
	vis = Visuals{
		Background:     color.Hex(styletokens.NeutralBgPanel.AsHex()),
		Wave:           midway(styletokens.NeutralTextDisabled, styletokens.NeutralTextSecondary),
		Progress:       color.Hex(styletokens.AccentDefault.AsHex()),
		Playhead:       color.Hex(styletokens.WarningDefault.AsHex()),
		Hover:          color.Hex(styletokens.NeutralTextSecondary.AsHex()),
		HoverText:      color.Hex(styletokens.NeutralTextPrimary.AsHex()),
		ChannelDivider: color.Hex(styletokens.NeutralBorderFaint.AsHex()),
		Unbuilt:        color.Hex(styletokens.NeutralBorderFaint.AsHex()),
		Region:         color.Hex(styletokens.SuccessDefault.AsHex()),
		Marker:         color.Hex(styletokens.InfoDefault.AsHex()),
		Curve:          color.Hex(styletokens.WarningStrong.AsHex()),
		CurveStrip:     color.Hex(styletokens.NeutralBgSurface.AsHex()),
		LabelText:      color.Hex(styletokens.NeutralTextPrimary.AsHex()),
		Ruler:          axisruler.DefaultStyle(),
		RulerHeight:    20,
		ChannelGap:     2,
		HoverFontSize:  11,
	}
	return vis
}

// midway is the colour halfway between two tokens. The unplayed waveform is
// one: the disabled ink is too weak for a figure, the secondary one as strong
// as the accent that marks what has been played.
func midway(a, b styletokens.RGBA8) (col color.Color) {
	mid := func(x, y uint8) uint8 { return uint8((uint16(x) + uint16(y)) / 2) }
	return color.RGB(mid(a.R, b.R), mid(a.G, b.G), mid(a.B, b.B)) // designlint:ignore=L2 (the mean of two tokens, no colour of its own)
}

// Options configure a [Player]. The zero value is a usable player: split
// channels, continuous columns, auto-scroll on, keyboard on.
type Options struct {
	// OverlayChannels draws every channel over the same band instead of one
	// band per channel.
	OverlayChannels bool
	// BarWidth and BarGap switch the continuous column rendering to bars of
	// BarWidth pixels separated by BarGap pixels. Zero BarWidth is
	// continuous.
	BarWidth float32
	BarGap   float32
	// Normalize scales the waveform so the track's loudest sample reaches
	// full height. It applies only once the peaks pyramid is complete
	// (ADR-0208 SD4).
	Normalize bool
	// NoAutoScroll stops the view from following the playhead when it
	// leaves the visible span while playing.
	NoAutoScroll bool
	// AutoCenter keeps the playhead centred while playing (implies
	// following); a user drag suspends it for the drag's duration.
	AutoCenter bool
	// NoKeyboard leaves out the key-capturing Frame.
	NoKeyboard bool
	// SeekStep is the arrow-key seek distance; zero is five seconds. Shift
	// multiplies it by six.
	SeekStep time.Duration
	// Visuals overrides [DefaultVisuals] when non-nil.
	Visuals *Visuals
}

// Player draws one track and owns the view over it. Construct with [New],
// draw with [Player.Render] every frame from the frame goroutine.
type Player struct {
	ids      *c.WidgetIdStack
	scopeKey string
	tr       *audiotrack.Track
	opts     Options
	vis      Visuals

	view     View
	viewInit bool
	width    float32
	height   float32

	keyFrameID uint64

	dragging      bool
	dragOriginX   float32
	dragFromFrame float64

	hoverFrame   int64
	hoverOk      bool
	clickedFrame int64
	clickedOk    bool

	// Scratch, reused across frames (CODINGSTANDARDS § Memory).
	minXs, minYs, maxXs, maxYs []float32
	cols                       color.Colors
	qMin, qMax                 []int16
	fMin, fMax                 []float32
	xs, ys                     []float32
	tickBuf                    []time.Duration
	ticks                      []axisruler.Tick

	// windowWait is set during a frame that asked the track for a raw window
	// it did not have yet (ADR-0208 SD3): the pyramid is drawn instead and
	// the frame loop is kept hot until the window arrives.
	windowWait bool

	// Layers (SD8): host-owned; the facts about a whole layer are recomputed
	// when its slice header changes or an edit ends (refreshLayerFacts).
	layers       *Layers
	regionsPtr   *Region
	regionsLen   int
	maxRegionLen int64 // bounds the visible-region search
	namedRegions bool
	markersPtr   *Marker
	markersLen   int
	namedMarkers bool
	hoverRegion  int
	hoverMarker  int
	events       Events
	edit         regionEdit
	readout      ReadoutE
	curveXs      []float32
	curveYs      []float32
	regionSpans  []span // scratch: what is visible this frame
	markerSpans  []span
	tags         []tag

	transport     transport
	transportInit bool

	// Minimap drag state (SD10).
	miniDragging bool
	miniOriginX  float32
	miniDragFrom float64
}

// regionEdit is an in-progress drag on an editable region.
type regionEdit struct {
	active   bool
	index    int
	edge     int8 // -1 left edge, 0 body, +1 right edge
	originX  float32
	origFrom int64
	origTo   int64
	from     int64
	to       int64
}

const (
	canvasKey = "waveform-canvas"
	areaKey   = "waveform-area"
	keysKey   = "waveform-keys"

	rulerGap        float32 = 2
	playheadCaretW  float32 = 10
	playheadCaretH  float32 = 6
	rulerTargetPx   float32 = 90
	markerAtFpp             = 0.25 // a sample four pixels wide gets a marker
	defaultSeekStep         = 5 * time.Second
	shiftSeekMul            = 6
	keyZoomFactor           = 2.0
	// labelPadPx is the padding a name keeps from its anchor and its
	// neighbour.
	labelPadPx float32 = 3
)

// keyMask is what the player eats while focused (ADR-0177). Plus/minus are
// not in the key vocabulary; PageUp/PageDown zoom instead.
var keyMask = keycodes.MaskOf(keycodes.Space, keycodes.ArrowLeft, keycodes.ArrowRight,
	keycodes.Home, keycodes.End, keycodes.PageUp, keycodes.PageDown)

// New makes a player over tr. ids scopes every id the player derives; the
// player does not take ownership of the audiotrack.
func New(ids *c.WidgetIdStack, scopeKey string, tr *audiotrack.Track, opts Options) (inst *Player) {
	if scopeKey == "" {
		scopeKey = "waveform"
	}
	if opts.SeekStep <= 0 {
		opts.SeekStep = defaultSeekStep
	}
	vis := DefaultVisuals()
	if opts.Visuals != nil {
		vis = *opts.Visuals
	}
	return &Player{ids: ids, scopeKey: scopeKey, tr: tr, opts: opts, vis: vis}
}

// Track returns the track the player draws.
func (inst *Player) Track() (tr *audiotrack.Track) { return inst.tr }

// View returns the current view.
func (inst *Player) View() (v View) { return inst.view }

// Size returns the canvas size of the last Render, in logical pixels.
func (inst *Player) Size() (w, h float32) { return inst.width, inst.height }

// SetLayers hands the player the host's annotations (SD8). The host keeps
// ownership and may mutate the slices between frames; nil clears.
func (inst *Player) SetLayers(l *Layers) { inst.layers = l }

// Layers returns the annotations set by [Player.SetLayers].
func (inst *Player) Layers() (l *Layers) { return inst.layers }

// SetReadout selects how frames are printed on the ruler and by
// [Player.FormatOffset] (SD9).
func (inst *Player) SetReadout(mode ReadoutE) { inst.readout = mode }

// Readout returns the readout mode.
func (inst *Player) Readout() (mode ReadoutE) { return inst.readout }

// isAbsolute reports whether frames print as wall-clock time this frame.
func (inst *Player) isAbsolute() (yes bool) {
	if !inst.tr.TimeBase().IsAbsolute() {
		return false
	}
	return inst.readout != ReadoutRelative
}

// SetView replaces the view; it is clamped at the next Render.
func (inst *Player) SetView(v View) {
	inst.view = v
	inst.viewInit = true
}

// FitAll shows the whole track at the next Render.
func (inst *Player) FitAll() { inst.viewInit = false }

// ZoomBy scales the zoom by factor (> 1 zooms in) about the playhead when it
// is visible, else about the centre of the canvas.
func (inst *Player) ZoomBy(factor float64) {
	if !inst.viewInit || inst.width < 1 {
		return
	}
	anchor := inst.width / 2
	if x := inst.view.FrameToX(float64(inst.Position())); x >= 0 && x <= inst.width {
		anchor = x
	}
	inst.view = inst.view.zoomAt(anchor, factor, inst.tr.Frames(), inst.width)
}

// Hover returns the frame under the pointer as of the last frame.
func (inst *Player) Hover() (frame int64, ok bool) { return inst.hoverFrame, inst.hoverOk }

// Clicked returns the frame a primary click landed on during the last frame.
func (inst *Player) Clicked() (frame int64, ok bool) { return inst.clickedFrame, inst.clickedOk }

// Position is the sink's audible frame.
func (inst *Player) Position() (frame int64) { return inst.tr.Sink().Position() }

// IsPlaying reports whether the sink is playing.
func (inst *Player) IsPlaying() (yes bool) { return inst.tr.Sink().State() == sink.StatePlaying }

// TogglePlay plays a paused or stopped sink and pauses a playing one.
func (inst *Player) TogglePlay() {
	s := inst.tr.Sink()
	if s.State() == sink.StatePlaying {
		s.Pause()
	} else {
		s.Play()
	}
}

// SeekTo moves the sink to frame, clamped to the audiotrack.
func (inst *Player) SeekTo(frame int64) {
	frame = max(0, min(frame, inst.tr.Frames()))
	err := inst.tr.Sink().SeekFrame(frame)
	if err != nil {
		// Only a closed sink refuses a seek; the player keeps drawing.
		log.Debug().Err(err).Int64("frame", frame).Msg("waveform: seek refused")
	}
}

// FormatOffset renders a frame as the ruler would: an offset from the start
// of the track, or a wall-clock time when the track has an epoch.
func (inst *Player) FormatOffset(frame int64) (s string) {
	return inst.formatFrame(frame, inst.readoutStep())
}

// Render draws the player into a canvas of w×h logical pixels at the current
// position of the enclosing Ui.
func (inst *Player) Render(w, h float32) (ev Events) {
	defer func() { ev = inst.events }()
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		if inst.opts.NoKeyboard {
			inst.keyFrameID = 0
			inst.frame(w, h)
			continue
		}
		kf := c.Frame(inst.ids.PrepareStr(keysKey)).CaptureKeys(uint64(keyMask))
		inst.keyFrameID = kf.Id()
		for range kf.KeepIter() {
			inst.frame(w, h)
		}
	}
	return
}

// RenderFillWidth draws the player h pixels tall across the width of the
// enclosing pane, read back through a size probe (one frame behind); the
// fallback width is used until the probe reports.
func (inst *Player) RenderFillWidth(h float32, fallbackW float32) (ev Events) {
	w, _, ok := inst.paneSize()
	if !ok || w < 1 {
		w = fallbackW
	}
	return inst.Render(w, h)
}

// RenderFill draws the player across the whole enclosing pane, with the
// fallback size until the probe reports.
func (inst *Player) RenderFill(fallbackW, fallbackH float32) (ev Events) {
	w, h, ok := inst.paneSize()
	if !ok || w < 1 || h < 1 {
		w, h = fallbackW, fallbackH
	}
	return inst.Render(w, h)
}

// paneSize arms the pane probe under the player's own scope (ADR-0267 W7)
// and returns what it reported last frame; the scope is opened for the
// derivation alone and emits nothing.
func (inst *Player) paneSize() (w, h float32, ok bool) {
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		w, h, ok = c.CapturePaneSize(inst.ids.ProbeSeq("pane"))
	}
	return
}

func (inst *Player) frame(w, h float32) {
	sm := c.CurrentApplicationState.StateManager
	frames := inst.tr.Frames()
	if w < 1 {
		w = 1
	}
	if !inst.viewInit {
		inst.view = fitAll(frames, w)
		inst.viewInit = true
	} else {
		inst.view = inst.view.clamp(frames, w)
	}
	inst.width, inst.height = w, h
	waveH := max(h-inst.vis.RulerHeight-rulerGap, 1)

	canvasH := widgethandle.Make(inst.ids.PrepareStr(canvasKey).Derive())
	areaH := widgethandle.Make(inst.ids.PrepareStr(areaKey).Derive())
	cur, live := sm.GetCanvasCursor(canvasH)
	flags := sm.GetResponse(areaH)
	areaCur, areaOk := sm.GetCanvasCursor(areaH)
	wheel := sm.GetCanvasWheel(canvasH)
	ptr := sm.GetPointer()

	inst.hoverOk, inst.clickedOk = false, false
	inst.events = Events{RegionClicked: -1, MarkerClicked: -1}
	inst.hoverRegion, inst.hoverMarker = -1, -1
	inst.refreshLayerFacts()
	// The channel bands lie between the name rows and the curve strips.
	top := inst.tagRowsHeight()
	bandsH := inst.bandsHeight(waveH - top)
	bottom := top + bandsH
	if live {
		inst.handleInput(cur, areaCur, areaOk, flags, wheel, ptr, frames, w, waveH, bottom)
	}
	if !inst.opts.NoKeyboard {
		inst.handleKeys(sm, frames, w)
	}

	s := inst.tr.Sink()
	pos := s.Position()
	playing := s.State() == sink.StatePlaying
	inst.followPlayhead(pos, playing, frames, w)
	inst.windowWait = false

	c.PaintClipPush(0, 0, w, h).Send()
	inst.layoutSpans(w)
	inst.paintRegionFills(top, bottom)
	inst.paintWave(w, top, bandsH, pos)
	inst.paintAnnotations(w, top, bottom)
	inst.paintCurves(w, bottom)
	inst.paintRuler(w, waveH)
	inst.paintPlayhead(pos, w, waveH)
	inst.paintHover(w, top, waveH)
	c.PaintClipPop().Send()

	// The drag-owning region last, so it wins the hit test over a canvas
	// that senses click and hover only (ADR-0204 §SD6).
	c.PaintSenseRegion(inst.ids.PrepareStr(areaKey), 0, 0, w, h).Send()
	inst.emitHits(top)
	c.PaintCanvas(inst.ids.PrepareStr(canvasKey), w, h).
		Background(inst.vis.Background).
		Sense(true, false, true).
		CaptureZoom().
		CaptureScroll().
		Send()

	// Keep the loop hot while anything is still arriving: the sink's clock,
	// a drag, a raw window in flight, or a pyramid still building.
	if playing || inst.dragging || inst.edit.active || inst.windowWait || inst.tr.WindowPending() || !inst.tr.Peaks().IsComplete() {
		c.RequestRepaintAfter(1.0 / 60)
	}
}

func (inst *Player) handleInput(cur, areaCur c.CanvasCursorValue, areaOk bool, flags c.ResponseFlagsE,
	wheel c.CanvasWheelValue, ptr c.PointerValue, frames int64, w, waveH, bandsBottom float32) {
	posX, posY, posOk := cur.PosX, cur.PosY, !isNaN32(cur.PosX) && !isNaN32(cur.PosY)
	if ptr.Valid && !isNaN32(ptr.X) && !isNaN32(ptr.Y) && !isNaN32(cur.OriginX) && !isNaN32(cur.OriginY) {
		posX, posY, posOk = ptr.X-cur.OriginX, ptr.Y-cur.OriginY, true
	}
	var regions []Region
	if inst.layers != nil {
		regions = inst.layers.Regions
	}

	if flags.HasDragStarted() && posOk {
		origin := posX
		if areaOk && !isNaN32(areaCur.PosX) {
			// The sense region's drag-started row carries the press origin.
			origin = areaCur.PosX
		}
		// An editable region under the press takes the drag (SD8): its edge
		// resizes, its body moves. Anything else pans.
		if idx, edge, ok := hitRegion(regions, inst.maxRegionLen, inst.view, w, origin); ok && posY >= 0 && posY <= bandsBottom && regions[idx].Editable {
			r := regions[idx]
			inst.edit = regionEdit{active: true, index: idx, edge: edge, originX: origin,
				origFrom: r.FromFrame, origTo: r.ToFrame, from: r.FromFrame, to: r.ToFrame}
		} else {
			inst.dragging = true
			inst.dragOriginX = origin
			inst.dragFromFrame = inst.view.FromFrame
		}
		inst.focusKeys()
	}
	if inst.edit.active && (flags.HasDragged() || flags.HasDragStopped()) && posOk {
		inst.applyRegionDrag(posX, frames)
		inst.events.RegionEdit = &RegionEdit{Index: inst.edit.index, FromFrame: inst.edit.from, ToFrame: inst.edit.to, Done: flags.HasDragStopped()}
	}
	if inst.dragging && (flags.HasDragged() || flags.HasDragStopped()) && posOk {
		v := inst.view
		v.FromFrame = inst.dragFromFrame - float64(posX-inst.dragOriginX)*v.FramesPerPx
		inst.view = v.clamp(frames, w)
	}
	if flags.HasDragStopped() {
		inst.dragging = false
		if inst.edit.active {
			inst.edit.active = false
			inst.regionsLen = -1 // the host's edit may have changed the longest region
		}
	}

	if posOk && flags.HasContainsPointer() && posX >= 0 && posX <= w && posY >= 0 && posY <= waveH {
		inst.hoverFrame = clampFrame(inst.view.FrameAtX(posX), frames)
		inst.hoverOk = true
		if posY <= bandsBottom {
			if idx, _, ok := hitRegion(regions, inst.maxRegionLen, inst.view, w, posX); ok {
				inst.hoverRegion = idx
			}
			if inst.layers != nil {
				inst.hoverMarker = hitMarker(inst.layers.Markers, inst.view, posX)
			}
		}
	}
	if posOk && flags.HasPrimaryClicked() && posY >= 0 && posY <= waveH {
		f := clampFrame(inst.view.FrameAtX(posX), frames)
		inst.SeekTo(f)
		inst.clickedFrame, inst.clickedOk = f, true
		if posY <= bandsBottom {
			if idx, _, ok := hitRegion(regions, inst.maxRegionLen, inst.view, w, posX); ok {
				inst.events.RegionClicked = idx
			}
			if inst.layers != nil {
				inst.events.MarkerClicked = hitMarker(inst.layers.Markers, inst.view, posX)
			}
		}
		// A click's release surrenders the focus its press asked for.
		inst.focusKeys()
	}

	if !inst.dragging {
		if wheel.Zoom > 0 && wheel.Zoom != 1 {
			anchor := w / 2
			if !isNaN32(wheel.HoverX) {
				anchor = wheel.HoverX
			}
			inst.view = inst.view.zoomAt(anchor, float64(wheel.Zoom), frames, w)
		}
		if d := wheel.ScrollX + wheel.ScrollY; d != 0 && !isNaN32(d) {
			inst.view = inst.view.panPx(d, frames, w)
		}
	}
}

func (inst *Player) handleKeys(sm *c.StateManager, frames int64, w float32) {
	if inst.keyFrameID == 0 {
		return
	}
	for _, k := range sm.GetCapturedKeys(widgethandle.Make(inst.keyFrameID)) {
		switch k.Code {
		case keycodes.Space:
			inst.TogglePlay()
		case keycodes.ArrowLeft, keycodes.ArrowRight:
			step := inst.tr.TimeBase().DurationToFrame(inst.opts.SeekStep)
			if k.Shift() {
				step *= shiftSeekMul
			}
			if k.Code == keycodes.ArrowLeft {
				step = -step
			}
			inst.SeekTo(inst.Position() + step)
		case keycodes.Home:
			inst.SeekTo(0)
		case keycodes.End:
			inst.SeekTo(frames)
		case keycodes.PageUp:
			inst.ZoomBy(keyZoomFactor)
		case keycodes.PageDown:
			inst.ZoomBy(1 / keyZoomFactor)
		}
	}
	_ = w
}

// followPlayhead applies auto-scroll and auto-centre while playing.
func (inst *Player) followPlayhead(pos int64, playing bool, frames int64, w float32) {
	if !playing || inst.dragging || inst.opts.NoAutoScroll && !inst.opts.AutoCenter {
		return
	}
	v := inst.view
	span := float64(w) * v.FramesPerPx
	switch {
	case inst.opts.AutoCenter:
		v.FromFrame = float64(pos) - span/2
	case !v.Contains(float64(pos), w):
		// Page: the playhead re-enters near the left edge.
		v.FromFrame = float64(pos) - span*0.05
	default:
		return
	}
	inst.view = v.clamp(frames, w)
}

func (inst *Player) focusKeys() {
	if inst.keyFrameID != 0 {
		c.RequestFocus(inst.keyFrameID)
	}
}

// ---- painting ------------------------------------------------------------

// fullScale is the peaks' full scale as a divisor.
const fullScale = float32(peaks.QuantFullScale)

// gain is what [Options.Normalize] multiplies the samples by.
func (inst *Player) gain() (gain float32) {
	p := inst.tr.Peaks()
	if inst.opts.Normalize && p.IsComplete() {
		if peak := p.GlobalPeak(); peak > 0 {
			return fullScale / float32(peak)
		}
	}
	return 1
}

func (inst *Player) paintWave(w, y0, waveH float32, pos int64) {
	format := inst.tr.Format()
	channels := int(format.Channels)
	if channels == 0 {
		return
	}
	bands := channels
	if inst.opts.OverlayChannels {
		bands = 1
	}
	gap := inst.vis.ChannelGap
	bandH := (waveH - gap*float32(bands-1)) / float32(bands)
	if bandH < 1 {
		bandH, gap = waveH/float32(bands), 0
	}
	for b := 1; b < bands; b++ {
		y := y0 + float32(b)*(bandH+gap) - gap/2
		c.PaintLine(0, y, w, y, inst.vis.ChannelDivider, styletokens.StrokeHair).Send()
	}

	gain := inst.gain()
	p := inst.tr.Peaks()

	colW := float32(1)
	barW := float32(1)
	if inst.opts.BarWidth > 0 {
		barW = inst.opts.BarWidth
		colW = inst.opts.BarWidth + max(inst.opts.BarGap, 0)
	}
	cols := int(w / colW)
	if cols < 1 {
		cols = 1
	}
	inst.growScratch(cols)

	view := inst.view
	fpp := view.FramesPerPx
	fppCol := fpp * float64(colW)
	frames := inst.tr.Frames()
	fromI := int64(math.Floor(view.FromFrame))
	toI := int64(math.Ceil(view.ToFrame(w)))
	fromI = clampFrame(fromI, frames)
	toI = clampFrame(toI, frames)
	if toI <= fromI {
		return
	}

	for ch := range channels {
		band := ch
		if inst.opts.OverlayChannels {
			band = 0
		}
		top := y0 + float32(band)*(bandH+gap)
		yc := top + bandH/2
		hh := bandH / 2

		switch {
		case fppCol >= float64(p.BaseBin()):
			inst.emitPyramid(fromI, toI, ch, cols, colW, barW, yc, hh, gain, top, top+bandH, pos, w)
		case fpp >= 1:
			raw, ok := inst.window(fromI, toI)
			if !ok {
				inst.emitPyramid(fromI, toI, ch, cols, colW, barW, yc, hh, gain, top, top+bandH, pos, w)
				continue
			}
			n := reduceColumns(raw, channels, ch, fppCol, inst.fMin[:cols], inst.fMax[:cols])
			inst.emitColumns(n, colW, barW, yc, hh, gain, top, top+bandH, pos)
		default:
			raw, ok := inst.window(fromI, min(toI+1, frames))
			if !ok {
				inst.emitPyramid(fromI, toI, ch, cols, colW, barW, yc, hh, gain, top, top+bandH, pos, w)
				continue
			}
			inst.emitSamples(raw, fromI, ch, channels, yc, hh, gain, pos)
		}
	}
}

// emitPyramid draws the columns of [fromI, toI) from the peaks pyramid and
// marks the columns whose peaks are not built yet with a hairline.
func (inst *Player) emitPyramid(fromI, toI int64, ch, cols int, colW, barW, yc, hh, gain, top, bottom float32, pos int64, w float32) {
	p := inst.tr.Peaks()
	n := p.Columns(fromI, toI, ch, inst.qMin[:cols], inst.qMax[:cols])
	for i := range n {
		inst.fMin[i] = float32(inst.qMin[i]) / fullScale
		inst.fMax[i] = float32(inst.qMax[i]) / fullScale
	}
	inst.emitColumns(n, colW, barW, yc, hh, gain, top, bottom, pos)
	if n < cols && !p.IsComplete() {
		x0 := float32(n) * colW
		c.PaintRectFilled(x0, yc-0.5, w, yc+0.5, 0, inst.vis.Unbuilt).Send()
	}
}

// window asks the track for raw frames [from, to); a miss is drawn from the
// pyramid this frame and asked again next frame (ADR-0208 SD3).
func (inst *Player) window(from, to int64) (raw []float32, ok bool) {
	raw, ok = inst.tr.Window(from, to)
	if !ok {
		inst.windowWait = true
	}
	return raw, ok
}

// minColumnHeight is the least height of a column, in points.
const minColumnHeight = 1.51

// atLeastHairline is a column's top and bottom, moved apart where it is silent
// or nearly so, for it to show at all. The client draws a rectangle this narrow
// as a line, pulls each end in by a quarter of a pixel and rounds it to the
// centre of a pixel; ends less than one and a half apart can meet, and then
// nothing is drawn. Half a point above the middle and one below, the line takes
// two pixels where the middle lies on a pixel's edge or its centre.
func atLeastHairline(yTop, yBot float32) (top, bottom float32) {
	if yBot-yTop >= minColumnHeight {
		return yTop, yBot
	}
	top = (yTop+yBot)/2 - 0.5
	return top, top + minColumnHeight
}

// emitColumns turns n min/max columns in fMin/fMax into one rect batch.
func (inst *Player) emitColumns(n int, colW, barW, yc, hh, gain, top, bottom float32, pos int64) {
	if n <= 0 {
		return
	}
	waveHex := inst.vis.Wave.Literal()
	progHex := inst.vis.Progress.Literal()
	view := inst.view
	for i := range n {
		x0 := float32(i) * colW
		x1 := x0 + barW
		yTop := yc - inst.fMax[i]*hh*gain
		yBot := yc - inst.fMin[i]*hh*gain
		yTop, yBot = atLeastHairline(yTop, yBot)
		yTop = max(yTop, top)
		yBot = min(yBot, bottom)
		inst.minXs[i], inst.minYs[i], inst.maxXs[i], inst.maxYs[i] = x0, yTop, x1, yBot
		if view.XToFrame(x1) <= float64(pos) {
			inst.cols.SetHex(i, progHex)
		} else {
			inst.cols.SetHex(i, waveHex)
		}
	}
	c.PaintRectsFilled(inst.minXs[:n], inst.minYs[:n], inst.maxXs[:n], inst.maxYs[:n], inst.cols[:n]).Send()
}

// emitSamples draws the raw window as a polyline (and markers when a sample
// is wide enough), split at the playhead so the played part keeps the
// progress colour.
func (inst *Player) emitSamples(raw []float32, rawFrom int64, ch, channels int, yc, hh, gain float32, pos int64) {
	n := len(raw) / channels
	if n <= 0 {
		return
	}
	if cap(inst.xs) < n {
		inst.xs = make([]float32, n)
		inst.ys = make([]float32, n)
	}
	xs, ys := inst.xs[:n], inst.ys[:n]
	view := inst.view
	split := n
	for i := range n {
		f := rawFrom + int64(i)
		xs[i] = view.FrameToX(float64(f))
		ys[i] = yc - raw[i*channels+ch]*hh*gain
		if f < pos {
			split = i + 1
		}
	}
	stroke := styletokens.StrokeRegular
	if split > 1 {
		c.PaintPolyline(xs[:split], ys[:split], inst.vis.Progress, stroke).Send()
	}
	if split < n {
		start := max(split-1, 0)
		c.PaintPolyline(xs[start:], ys[start:], inst.vis.Wave, stroke).Send()
	}
	if view.FramesPerPx <= markerAtFpp {
		if split > 0 {
			c.PaintMarkers(xs[:split], ys[:split], 0, 2.5, inst.vis.Progress, stroke).Send()
		}
		if split < n {
			c.PaintMarkers(xs[split:], ys[split:], 0, 2.5, inst.vis.Wave, stroke).Send()
		}
	}
}

func (inst *Player) growScratch(cols int) {
	if cap(inst.minXs) >= cols {
		return
	}
	inst.minXs = make([]float32, cols)
	inst.minYs = make([]float32, cols)
	inst.maxXs = make([]float32, cols)
	inst.maxYs = make([]float32, cols)
	inst.cols = color.NewColors(cols)
	inst.qMin = make([]int16, cols)
	inst.qMax = make([]int16, cols)
	inst.fMin = make([]float32, cols)
	inst.fMax = make([]float32, cols)
}

func (inst *Player) paintRuler(w, waveH float32) {
	tb := inst.tr.TimeBase()
	view := inst.view
	fromD := tb.FrameToDuration(int64(math.Floor(view.FromFrame)))
	toD := tb.FrameToDuration(int64(math.Ceil(view.ToFrame(w))))
	span := toD - fromD
	if span <= 0 {
		return
	}
	step := timeticks.PickOffsetStep(span, w, rulerTargetPx)
	inst.tickBuf = timeticks.OffsetTicks(fromD, toD, step, inst.tickBuf)
	inst.ticks = inst.ticks[:0]
	for _, t := range inst.tickBuf {
		x := float32(float64(t-fromD) / float64(span) * float64(w))
		var label string
		if inst.isAbsolute() {
			label = timeticks.FormatClock(tb.Epoch.Add(t), step)
		} else {
			label = timeticks.FormatOffset(t, step)
		}
		inst.ticks = append(inst.ticks, axisruler.Tick{Pos: x, Label: label})
	}
	axisruler.Paint(axisruler.SideBottom, waveH+rulerGap, 0, w, inst.ticks, inst.vis.Ruler)
}

func (inst *Player) paintPlayhead(pos int64, w, waveH float32) {
	x := inst.view.FrameToX(float64(pos))
	if x < 0 || x > w {
		return
	}
	col := inst.vis.Playhead
	c.PaintLine(x, 0, x, waveH, col, styletokens.StrokeStrong).Send()
	half := playheadCaretW / 2
	x0, x1 := max(x-half, 0), min(x+half, w)
	c.PaintPolygonFilled([]float32{x0, x1, x}, []float32{0, 0, playheadCaretH}, col).Send()
}

func (inst *Player) paintHover(w, top, waveH float32) {
	if !inst.hoverOk {
		return
	}
	x := inst.view.FrameToX(float64(inst.hoverFrame))
	c.PaintLine(x, 0, x, waveH, inst.vis.Hover, styletokens.StrokeHair).Send()
	ax, tx := uint8(0), x+6
	if x > w*0.8 {
		ax, tx = 2, x-6 // ends at the hairline when near the right edge
	}
	inst.paintChip(tx, top+2, ax, inst.hoverText(), inst.vis.HoverText)
}

// readoutStep is the precision a readout of one frame needs at the current
// zoom: milliseconds until a pixel is narrower than one, then microseconds.
func (inst *Player) readoutStep() (step time.Duration) {
	tb := inst.tr.TimeBase()
	if !inst.viewInit || tb.Format.SampleRate == 0 {
		return time.Millisecond
	}
	pxDur := float64(inst.view.FramesPerPx) / float64(tb.Format.SampleRate) * float64(time.Second)
	if pxDur >= float64(time.Millisecond) {
		return time.Millisecond
	}
	return time.Microsecond
}

func (inst *Player) formatFrame(frame int64, step time.Duration) (s string) {
	tb := inst.tr.TimeBase()
	d := tb.FrameToDuration(frame)
	if inst.isAbsolute() {
		return timeticks.FormatClock(tb.Epoch.Add(d), step)
	}
	return timeticks.FormatOffset(d, step)
}

func clampFrame(f, frames int64) (out int64) {
	return max(0, min(f, frames))
}

func isNaN32(v float32) (yes bool) { return math.IsNaN(float64(v)) }

// ---- layers (SD8) ---------------------------------------------------------

// bandsHeight is the height left for the channel bands once the curve strips
// have taken theirs.
func (inst *Player) bandsHeight(waveH float32) (h float32) {
	if inst.layers == nil {
		return waveH
	}
	return max(waveH-curvesHeight(inst.layers.Curves), 1)
}

// hitRegion finds the region under canvas x: an edge within regionEdgeGrabPx
// wins over a body, and among overlapping bodies the last drawn (highest
// index) wins, as it is the one on top.
func hitRegion(regions []Region, maxLen int64, v View, w float32, x float32) (idx int, edge int8, ok bool) {
	if len(regions) == 0 {
		return -1, 0, false
	}
	from := int64(math.Floor(v.FromFrame))
	to := int64(math.Ceil(v.ToFrame(w)))
	lo, hi := visibleRegions(regions, maxLen, from, to)
	idx = -1
	for i := hi - 1; i >= lo; i-- {
		r := regions[i]
		x0 := v.FrameToX(float64(r.FromFrame))
		x1 := v.FrameToX(float64(r.ToFrame))
		switch {
		case math.Abs(float64(x-x0)) <= float64(regionEdgeGrabPx):
			return i, -1, true
		case math.Abs(float64(x-x1)) <= float64(regionEdgeGrabPx):
			return i, 1, true
		case x > x0 && x < x1 && idx < 0:
			idx = i
		}
	}
	return idx, 0, idx >= 0
}

// hitMarker finds the marker within markerGrabPx of canvas x, or -1.
func hitMarker(markers []Marker, v View, x float32) (idx int) {
	f := v.XToFrame(x)
	i := sort.Search(len(markers), func(i int) bool { return float64(markers[i].Frame) >= f })
	best, bestD := -1, markerGrabPx+1
	for _, j := range []int{i - 1, i} {
		if j < 0 || j >= len(markers) {
			continue
		}
		if d := float32(math.Abs(float64(v.FrameToX(float64(markers[j].Frame)) - x))); d <= markerGrabPx && d < bestD {
			best, bestD = j, d
		}
	}
	return best
}

// applyRegionDrag moves the in-progress edit by the pointer's offset from
// the press origin, clamped so the region keeps at least one frame and stays
// inside the audiotrack.
func (inst *Player) applyRegionDrag(posX float32, frames int64) {
	d := int64(math.Round(float64(posX-inst.edit.originX) * inst.view.FramesPerPx))
	from, to := inst.edit.origFrom, inst.edit.origTo
	switch inst.edit.edge {
	case -1:
		from = max(0, min(from+d, to-1))
	case 1:
		to = max(from+1, min(to+d, frames))
	default:
		length := to - from
		from = max(0, min(from+d, frames-length))
		to = from + length
	}
	inst.edit.from, inst.edit.to = from, to
}

// regionBounds returns a region's bounds for drawing, with the in-progress
// edit applied to the region being dragged.
func (inst *Player) regionBounds(i int, r Region) (from, to int64) {
	if inst.edit.active && inst.edit.index == i {
		return inst.edit.from, inst.edit.to
	}
	return r.FromFrame, r.ToFrame
}

func (inst *Player) paintCurves(w, y0 float32) {
	if inst.layers == nil || len(inst.layers.Curves) == 0 {
		return
	}
	view := inst.view
	from := int64(math.Floor(view.FromFrame))
	to := int64(math.Ceil(view.ToFrame(w)))
	top := y0 + curveGap
	for _, cv := range inst.layers.Curves {
		if cv.Label != "" {
			name := cv.Label
			if inst.hoverOk {
				if v, ok := curveValueAt(cv, inst.hoverFrame); ok {
					name += " · " + strconv.FormatFloat(float64(v), 'g', 3, 32)
				}
			}
			c.PaintText(labelPadPx, top+curveNameRow/2, 0, 1, name, inst.vis.HoverFontSize, inst.vis.LabelText).Send()
			top += curveNameRow
		}
		h := curveStripHeight(cv)
		bottom := top + h
		c.PaintRectFilled(0, top, w, bottom, 0, inst.vis.CurveStrip).Send()
		lo, hi := visiblePoints(cv.Frames, from, to)
		n := min(hi-lo, len(cv.Values)-lo)
		if n > 1 {
			// More points than the strip can show are strided, not cut at the
			// end: the line still reaches the right edge.
			stride := max(n/(int(w)*maxCurvePointsPerPx+1), 1)
			pts := (n + stride - 1) / stride
			if cap(inst.curveXs) < pts {
				inst.curveXs = make([]float32, pts)
				inst.curveYs = make([]float32, pts)
			}
			xs, ys := inst.curveXs[:0], inst.curveYs[:0]
			vmin, vmax := cv.Min, cv.Max
			if vmin == 0 && vmax == 0 {
				vmax = 1
			}
			span := vmax - vmin
			if span <= 0 {
				span = 1
			}
			for i := lo; i < lo+n; i += stride {
				xs = append(xs, view.FrameToX(float64(cv.Frames[i])))
				t := (cv.Values[i] - vmin) / span
				t = max(0, min(t, 1))
				ys = append(ys, bottom-1-t*(h-2))
			}
			col := cv.Color
			if col.Literal() == 0 {
				col = inst.vis.Curve
			}
			c.PaintPolyline(xs, ys, col, styletokens.StrokeRegular).Send()
		}
		top = bottom + curveGap
	}
}
