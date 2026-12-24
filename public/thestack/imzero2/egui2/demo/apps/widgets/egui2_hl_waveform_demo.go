package widgets

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/hmi/audiotrack"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/audioout"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/science/audio/pcm"
	"github.com/stergiotis/boxer/public/science/audio/sink"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/jobprogress"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/waveform"
)

// =============================================================================
// waveform player demo — the audio waveform player of ADR-0208 over a
// synthetic stereo audiotrack. The left channel is a 440 Hz tone under a gate, the
// shape a voice recording has at a glance; the right is a chirp. The sink
// opens as the device-less Null clock, so pressing play moves the playhead
// without a sound device; 'output device' swaps the PulseAudio sink in (M3).
// 'Open 12 hours of test signal' opens a 12 h synthetic track whose peaks build in the
// background while it draws (M4); 'Open' loads a file from disk through the
// sniffing decoder — WAV natively, everything else through ffmpeg. The lines
// in the Readings fold are what the headless scene asserts on.
// =============================================================================

const (
	waveformDemoSeconds = 24
	waveformDemoHeight  = 260
	waveformDemoWidth   = 1000
	waveformMinimapH    = 40
)

// waveformDemoEpoch gives the synthetic tracks a wall-clock start, so the
// readout toggle (ADR-0208 SD9) has something to show.
var waveformDemoEpoch = time.Date(2026, 8, 28, 9, 0, 0, 0, time.UTC)

// waveformDemoFile names a recording the demo opens at mount instead of the
// synthetic track — the scripted route for a headless scene, since the demo's
// path field is a painter-adjacent TextEdit the accessibility driver cannot
// reach. Empty opens the synthetic audiotrack.
var waveformDemoFile = env.NewPath(env.Spec{
	Name:        "BOXER_WAVEFORM_DEMO_FILE",
	Description: "recording the waveform gallery demo opens at mount, for scripted scenes; empty opens the synthetic track",
	Category:    env.CategoryDev,
})

// waveformDemoAutoplay, when set, has the demo ask for the host's output and
// play its track at mount: the scripted route to sound in a host no driver
// reaches into, a browser tab among them.
var waveformDemoAutoplay = env.NewBool(env.Spec{
	Name:        "BOXER_WAVEFORM_DEMO_AUTOPLAY",
	Description: "the waveform gallery demo asks for the host's audio output and plays at mount, for scripted runs",
	Category:    env.CategoryDev,
})

type waveformDemoState struct {
	// ctx is BusInit's: the ctx the output device is opened under.
	ctx    context.Context
	tr     *audiotrack.Track
	player *waveform.Player
	ids    *c.WidgetIdStack
	err    error

	lastClick int64
	hasClick  bool
	// Bound to widgets, so they live on the heap for the frame after the
	// edit (stable-pointer rule).
	device      bool
	deviceErr   string
	path        string
	openErr     string
	source      string // what the track is: the short synthetic, the 12 h one, or a file
	editRegions bool

	// tasks is the host's task API (nil in the tour and headless lanes): a
	// background peaks build is reported through it as a keelson task
	// (ADR-0038), so the task monitor shows it and can cancel it.
	tasks task.TaskApiI
	// bus is the gallery's bus client, on which the output device is asked
	// for; nil outside the app runtime, where the device stays off.
	bus         runtimeapp.BusI
	buildTaskId string

	// Annotations (SD8): host-owned, regenerated per audiotrack.
	layers         waveform.Layers
	lanes          *waveform.Lanes
	lastEdit       string
	lastLayerClick string
}

func init() {
	registry.Register(registry.Demo{
		Name:     "waveform",
		Category: "Charts & plots",
		Title:    icons.PhWaveform + " waveform player",
		Stage:    [2]float32{1100, 460},
		Kind:     registry.DemoKindUX,
		Description: "Audio waveform player (ADR-0208): the track's min/max peaks " +
			"drawn one rect batch per channel, a playhead, click-to-seek, drag-to-pan, " +
			"wheel to scroll and Ctrl+wheel or pinch to zoom about the pointer, a " +
			"duration ruler and a hover readout. Space plays and pauses, the arrows " +
			"seek (Shift for a longer step), Home/End jump, PageUp/PageDown zoom. " +
			"Zoom in far enough and the columns give way to the samples themselves, " +
			"fetched off the frame thread. The track here is synthetic — a gated tone on " +
			"the left, a chirp on the right. It opens on the device-less clock, so play " +
			"moves the playhead without audio hardware; 'Play through the output device' " +
			"swaps in the output the host gives (ADR-0372). " +
			"'Open 12 hours of test signal' opens a 12 h synthetic track whose peaks build in the " +
			"background while you scroll it; 'Open' loads a recording from disk (WAV " +
			"natively, other formats through ffmpeg), its peaks cached for the next open.",
		BusInit: func(ctx context.Context, ids *c.WidgetIdStack, bus runtimeapp.BusI) (state any) {
			var tasks task.TaskApiI
			if bus != nil {
				tasks = task.NewBusApi(task.ApiConfig{Bus: bus})
			}
			st := newWaveformDemoState(ids, tasks)
			st.ctx, st.bus = ctx, bus
			if waveformDemoAutoplay.Get() && st.tr != nil {
				st.device = true
				st.setDevice()
				st.tr.Sink().Play()
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			demoWaveform(ids, state.(*waveformDemoState))
		},
		SourceFunc: demoWaveform,
	})
}

// waveformDemoSignal is the demo's stereo test signal over a track of the
// given length: bursts of tone every 0.9 s under a slow amplitude ramp on the
// left, a chirp across the whole length on the right.
func waveformDemoSignal(format pcm.Format, frames int64) (fn pcm.SampleFunc) {
	rate := int64(format.SampleRate)
	left := pcm.Gate(pcm.Sine(format, 440, 0.8), rate*35/100, rate*55/100)
	ramp := func(frame int64, ch int) float32 {
		s := left(frame, ch)
		phase := float32(frame%(rate*8)) / float32(rate*8)
		return s * (0.35 + 0.65*phase)
	}
	right := pcm.Chirp(format, frames, 100, 4000, 0.5)
	return pcm.PerChannel(ramp, right)
}

// waveformDemoAnnotations shapes the layers a voice-activity detector would
// produce over the demo signal: one editable region per tone burst, a
// probability curve sampled every 100 ms (high inside a burst, low and noisy
// outside), a marker at every ramp restart, and the same bursts as interval
// events for the lanes in lane units.
func waveformDemoAnnotations(tb audiotrack.TimeBase, frames int64) (l waveform.Layers, intervals []*layout.IntervalEvent) {
	rate := int64(tb.Format.SampleRate)
	on, off := rate*35/100, rate*55/100
	period := on + off
	n := int(frames / period)
	l.Regions = make([]waveform.Region, 0, n)
	intervals = make([]*layout.IntervalEvent, 0, n)
	for p := int64(0); p+on <= frames; p += period {
		l.Regions = append(l.Regions, waveform.Region{FromFrame: p, ToFrame: p + on, Label: "speech"})
		kind := int32(1)
		if (p/period)%3 == 2 {
			kind = 2
		}
		intervals = append(intervals, &layout.IntervalEvent{
			FromMS: waveform.FrameToLaneUnit(tb, p), ToMS: waveform.FrameToLaneUnit(tb, p+on), KindID: kind, Intensity: 1,
		})
	}
	step := rate / 10
	pts := int(frames/step) + 1
	cv := waveform.Curve{Label: "speech probability", Frames: make([]int64, 0, pts), Values: make([]float32, 0, pts)}
	for f := int64(0); f < frames; f += step {
		in := f%period < on
		v := float32(0.06) + 0.05*float32((f/step)%7)/7
		if in {
			v = 0.9 - 0.08*float32((f/step)%5)/5
		}
		cv.Frames = append(cv.Frames, f)
		cv.Values = append(cv.Values, v)
	}
	l.Curves = []waveform.Curve{cv}
	for f := int64(0); f < frames; f += rate * 8 {
		l.Markers = append(l.Markers, waveform.Marker{Frame: f, Label: "ramp"})
	}
	return l, intervals
}

func newWaveformDemoState(ids *c.WidgetIdStack, tasks task.TaskApiI) (st *waveformDemoState) {
	st = &waveformDemoState{ids: ids, tasks: tasks}
	format := pcm.Format{SampleRate: 48000, Channels: 2}
	frames := format.DurationToFrames(waveformDemoSeconds * time.Second)
	src, err := pcm.NewSynthSource(format, frames, waveformDemoSignal(format, frames))
	if err != nil {
		st.err = err
		return st
	}
	tr, err := audiotrack.Open(context.Background(), src, audiotrack.Options{
		Epoch:   waveformDemoEpoch,
		NewSink: func(s pcm.SourceI) sink.SinkI { return sink.NewNull(s, nil) },
	})
	if err != nil {
		st.err = err
		log.Error().Err(err).Msg("waveform demo: unable to open the synthetic track")
		return st
	}
	st.setTrack(tr, fmt.Sprintf("synthetic %d s", waveformDemoSeconds), true)
	if path := waveformDemoFile.Get(); path != "" {
		st.path = path
		st.openFile()
	}
	return st
}

// setDevice puts the track on the output the host gives when st.device is
// set, and back on the device-less clock when it is not. Where the host gives
// none the old sink stays and the switch goes back, with the reason.
func (st *waveformDemoState) setDevice() {
	st.deviceErr = ""
	var err error
	if st.device {
		err = st.tr.ReplaceSink(func(src pcm.SourceI) (sink.SinkI, error) {
			out, status := audioout.Open(st.ctx, st.bus, src)
			if !status.Audible() {
				_ = out.Close()
				return nil, eh.New(status.Reason)
			}
			return out, nil
		})
	} else {
		err = st.tr.ReplaceSink(func(src pcm.SourceI) (sink.SinkI, error) { return sink.NewNull(src, nil), nil })
	}
	if err != nil {
		st.device = false
		st.deviceErr = err.Error()
		c.CurrentApplicationState.StateManager.OverrideDatabindingBPtr(&st.device)
	}
}

// setTrack swaps the track and rebuilds the player over it; the old track is
// closed. The player keeps its scope key, so egui state under it survives.
func (st *waveformDemoState) setTrack(tr *audiotrack.Track, source string, synthetic bool) {
	if st.tr != nil {
		if err := st.tr.Close(); err != nil {
			log.Warn().Err(err).Msg("waveform demo: closing the previous track")
		}
	}
	st.tr = tr
	st.source = source
	st.player = waveform.New(st.ids, "waveform-demo", tr, waveform.Options{})
	st.player.SetReadout(waveform.ReadoutRelative)
	st.editRegions = false
	c.CurrentApplicationState.StateManager.OverrideDatabindingBPtr(&st.editRegions)
	// A file carries no detector output; the synthetic tracks carry the
	// layers a detector would have produced over their signal.
	st.layers = waveform.Layers{}
	var intervals []*layout.IntervalEvent
	if synthetic {
		st.layers, intervals = waveformDemoAnnotations(tr.TimeBase(), tr.Frames())
	}
	st.player.SetLayers(&st.layers)
	st.lanes = waveform.NewLanes(st.ids, "waveform-demo-lanes", tr.TimeBase(), intervals, timeline.Options{})
	st.lastEdit, st.lastLayerClick = "", ""
	// A build still running is a background job the host should see.
	st.buildTaskId = ""
	if st.tasks != nil {
		h, err := waveform.SpawnBuildTask(context.Background(), st.tasks, tr, "audio peaks: "+source)
		if err != nil {
			log.Warn().Err(err).Msgf("waveform demo: unable to report the peaks build as a task: %v", err)
		} else if h != nil {
			st.buildTaskId = string(h.Id())
		}
	}
	st.hasClick = false
	st.device, st.deviceErr = false, ""
	sm := c.CurrentApplicationState.StateManager
	sm.OverrideDatabindingBPtr(&st.device)
}

// openTwelveHours opens a 12 h synthetic stereo track building in the
// background (ADR-0208 SD4); Reopen hands the builder and the window cache
// their own procedural sources, as a file would get its own decoders.
func (st *waveformDemoState) openTwelveHours() {
	format := pcm.Format{SampleRate: 48000, Channels: 2}
	frames := format.DurationToFrames(12 * time.Hour)
	fn := waveformDemoSignal(format, frames)
	reopen := func(_ context.Context) (pcm.SourceI, error) { return pcm.NewSynthSource(format, frames, fn) }
	src, err := reopen(context.Background())
	if err != nil {
		st.openErr = err.Error()
		return
	}
	tr, err := audiotrack.Open(context.Background(), src, audiotrack.Options{
		Background: true,
		Reopen:     reopen,
		Epoch:      waveformDemoEpoch,
		NewSink:    func(s pcm.SourceI) sink.SinkI { return sink.NewNull(s, nil) },
	})
	if err != nil {
		st.openErr = err.Error()
		return
	}
	st.openErr = ""
	st.setTrack(tr, "synthetic 12 h", true)
}

func (st *waveformDemoState) openFile() {
	if st.path == "" {
		st.openErr = "no path"
		return
	}
	tr, kind, err := audiotrack.OpenFile(context.Background(), st.path, audiotrack.Options{
		NewSink: func(s pcm.SourceI) sink.SinkI { return sink.NewNull(s, nil) },
	})
	if err != nil {
		st.openErr = err.Error()
		return
	}
	st.openErr = ""
	st.setTrack(tr, kind.String()+" file", false)
}

func demoWaveform(ids *c.WidgetIdStack, st *waveformDemoState) {
	if st.err != nil || st.player == nil {
		c.Label(fmt.Sprintf("waveform demo unavailable: %v", st.err)).Send()
		return
	}
	p := st.player
	p.RenderTransport(waveform.TransportOptions{Volume: true, Rate: true, WallClock: true})
	c.Label(waveform.GestureHint).Wrap().Send()

	// The lanes are locked under the player (SD8), the minimap under both
	// (SD10).
	ev := p.RenderFillWidth(waveformDemoHeight, waveformDemoWidth)
	if ev.RegionEdit != nil {
		e := ev.RegionEdit
		if e.Index >= 0 && e.Index < len(st.layers.Regions) {
			// The host applies the edit (SD8): the layers are its own.
			st.layers.Regions[e.Index].FromFrame = e.FromFrame
			st.layers.Regions[e.Index].ToFrame = e.ToFrame
			st.lastEdit = fmt.Sprintf("region %d → %s – %s", e.Index, p.FormatOffset(e.FromFrame), p.FormatOffset(e.ToFrame))
		}
	}
	if ev.RegionClicked >= 0 {
		st.lastLayerClick = fmt.Sprintf("region %d", ev.RegionClicked)
	} else if ev.MarkerClicked >= 0 {
		st.lastLayerClick = fmt.Sprintf("marker %d", ev.MarkerClicked)
	}
	if f, ok := p.Clicked(); ok {
		st.lastClick, st.hasClick = f, true
	}
	if st.lanes != nil {
		st.lanes.Render(p)
	}
	c.AddSpace(styletokens.GapItems(styletokens.ActiveDensity()))
	w0, _ := p.Size()
	p.RenderMinimap(max(w0, 1), waveformMinimapH)

	c.AddSpace(styletokens.GapItems(styletokens.ActiveDensity()))
	bp := st.tr.BuildProgress()
	if !bp.Complete {
		frac := float32(0)
		if bp.TotalFrames > 0 {
			frac = float32(float64(bp.BuiltFrames) / float64(bp.TotalFrames))
		}
		note := "reading the track to draw it"
		if bp.Err != nil {
			note = "build stopped: " + bp.Err.Error()
		}
		if jobprogress.Render(jobprogress.Input{Title: "Waveform", Fraction: frac, EtaMs: bp.EtaMs, Note: note, Ids: ids, ScopeKey: "wf-cancel-build", Cancel: true}).CancelClicked {
			st.tr.CancelBuild()
		}
	}

	st.renderTrackControls(ids)
	for range c.CollapsingHeader(ids.PrepareStr("wf-readings"), c.WidgetText().Text("Readings").Keep()).KeepIter() {
		st.renderReadings(ids, bp)
	}
}

// renderTrackControls is what the demo adds to the player: whether a drag
// edits, where the sound goes, and which track is open.
func (st *waveformDemoState) renderTrackControls(ids *c.WidgetIdStack) {
	sectionhead.New("Track").Send()
	for range c.HorizontalWrapped().KeepIter() {
		c.Label("Recording").Selectable(false).Send()
		c.TextEdit(ids.PrepareStr("wf-path"), st.path, false).AccessibleName("Path to a recording").
			HintText("path to a file (wav, flac, mp3, opus, …)").DesiredWidth(360).SendRespVal(&st.path)
		if c.Button(ids.PrepareStr("wf-open"), c.Atoms().Text(icons.PhFolderOpen+" Open").Keep()).SendResp().HasPrimaryClicked() {
			st.openFile()
		}
		if c.Button(ids.PrepareStr("wf-12h"), c.Atoms().Text(icons.PhClock+" Open 12 hours of test signal").Keep()).Kind(c.ButtonKindGhost).SendResp().HasPrimaryClicked() {
			st.openTwelveHours()
		}
	}
	if st.openErr != "" {
		c.Label("The recording cannot be opened: " + st.openErr).Wrap().Send()
	}
	for range c.HorizontalWrapped().KeepIter() {
		if c.Checkbox(ids.PrepareStr("wf-device"), st.device, "Play through the output device").SendRespVal(&st.device).HasChanged() {
			st.setDevice()
		}
		// With editing off a drag pans; on, a drag on a region moves or
		// resizes it (SD8) — a mode, so the two gestures never compete.
		if c.Checkbox(ids.PrepareStr("wf-edit"), st.editRegions, "Drag regions to edit them").SendRespVal(&st.editRegions).HasChanged() {
			for i := range st.layers.Regions {
				st.layers.Regions[i].Editable = st.editRegions
			}
		}
	}
	if st.deviceErr != "" {
		c.Label("No output device: " + st.deviceErr).Wrap().Send()
	} else if st.device {
		// An output whose samples are played elsewhere may have nobody
		// listening yet; the playhead moves all the same.
		if yes, reason := audioout.Audible(st.tr.Sink()); !yes {
			c.Label("Silent: " + reason).Wrap().Send()
		}
	}
}

// renderReadings is what the player reports, in numbers: for whoever builds
// on the widget, and for the scenes that check it.
func (st *waveformDemoState) renderReadings(ids *c.WidgetIdStack, bp audiotrack.BuildProgress) {
	p := st.player
	// A fixed zoom, so a drag of N pixels is a known offset: at 48 kHz, 480
	// frames per pixel is 10 ms per pixel.
	if c.Button(ids.PrepareStr("wf-zoom-10ms"), c.Atoms().Text("Zoom to 10 ms per pixel").Keep()).Kind(c.ButtonKindGhost).SendResp().HasPrimaryClicked() {
		v := p.View()
		v.FramesPerPx = 480
		p.SetView(v)
	}
	state := "paused"
	if p.IsPlaying() {
		state = "playing"
	} else if st.tr.Sink().Ended() {
		state = "ended"
	}
	v := p.View()
	w, _ := p.Size()
	rate := float64(st.tr.Format().SampleRate)
	c.Label(fmt.Sprintf("position: %s · %s", p.FormatOffset(p.Position()), state)).Selectable(false).Send()
	c.Label(fmt.Sprintf("view: %s – %s · %.3f ms/px",
		p.FormatOffset(int64(v.FromFrame)), p.FormatOffset(int64(v.ToFrame(w))),
		v.FramesPerPx/rate*1000)).Selectable(false).Send()
	hover := "hover: —"
	if f, ok := p.Hover(); ok {
		hover = "hover: " + p.FormatOffset(f)
	}
	c.Label(hover).Selectable(false).Send()
	click := "clicked: —"
	if st.hasClick {
		click = "clicked: " + p.FormatOffset(st.lastClick)
	}
	c.Label(click).Selectable(false).Send()
	layersLine := fmt.Sprintf("layers: %d regions · %d markers · %d curves", len(st.layers.Regions), len(st.layers.Markers), len(st.layers.Curves))
	if st.lastEdit != "" {
		layersLine += " · edit: " + st.lastEdit
	}
	if st.lastLayerClick != "" {
		layersLine += " · clicked " + st.lastLayerClick
	}
	if sel := st.lanes.Timeline().Selection(); sel.Kind != 0 {
		layersLine += fmt.Sprintf(" · lane selection: %v", sel.Kind)
	}
	c.Label(layersLine).Selectable(false).Send()
	entries, bytes, hits, misses, fetches := st.tr.WindowCacheStats()
	trackLine := fmt.Sprintf("track: %s · %s · peaks %s · windows %d (%d KiB) hits %d misses %d fetches %d",
		st.source, st.tr.Duration().Round(time.Second), peaksState(bp), entries, bytes/1024, hits, misses, fetches)
	if st.buildTaskId != "" {
		trackLine += " · task " + st.buildTaskId
	}
	c.Label(trackLine).Selectable(false).Send()
}

func peaksState(bp audiotrack.BuildProgress) (s string) {
	switch {
	case bp.FromCache:
		return "from cache"
	case bp.Complete:
		return "built"
	case bp.Err != nil:
		return "failed"
	default:
		return "building"
	}
}
