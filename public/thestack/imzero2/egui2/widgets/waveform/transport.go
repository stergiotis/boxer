package waveform

import (
	"math"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// GestureHint is the line a host sets by a player: what the pointer and the
// keyboard do on it.
const GestureHint = "Click to seek, drag to pan, scroll to move along, ctrl+scroll to zoom. Space plays and pauses."

// TransportOptions choose what the transport row holds beside play, start,
// the clock and the zoom.
type TransportOptions struct {
	// Volume and Rate add a slider each. They show and set the sink's own
	// values, so a host that changes them elsewhere sees the row follow.
	Volume bool
	Rate   bool
	// WallClock adds the switch between offsets and instants, on a track
	// that has an epoch.
	WallClock bool
}

const (
	transportKey     = "waveform-transport"
	zoomButtonFactor = 4
)

// transport holds what the row's inputs are bound to; seen is the sink's
// value the binding last followed.
type transport struct {
	volume, seenVolume float64 // per cent
	rate, seenRate     float64
	wall, seenWall     bool
}

// RenderTransport draws the player's controls as one row, wrapping where the
// pane is narrow: play and start, the clock, the zoom, then what opts adds.
// Hosts that need a control of their own put it in a row under this one.
func (inst *Player) RenderTransport(opts TransportOptions) {
	gap := styletokens.GapItems(styletokens.ActiveDensity())
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		for range c.IdScope(inst.ids.PrepareStr(transportKey)) {
			for range c.HorizontalWrapped().KeepIter() {
				inst.renderTransportButtons(gap)
				inst.renderTransportInputs(opts, gap)
			}
		}
	}
}

func (inst *Player) renderTransportButtons(gap float32) {
	label := icons.PhPlay + " Play"
	if inst.IsPlaying() {
		label = icons.PhPause + " Pause"
	}
	if c.Button(inst.ids.PrepareStr("play"), c.Atoms().Text(label).Keep()).SendResp().HasPrimaryClicked() {
		inst.TogglePlay()
	}
	if c.Button(inst.ids.PrepareStr("start"), c.Atoms().Text(icons.PhSkipBack+" Start").Keep()).
		Kind(c.ButtonKindGhost).HoverText("Go to the start of the track").SendResp().HasPrimaryClicked() {
		inst.SeekTo(0)
	}
	// Monospaced, so the controls after it stand still while it runs.
	for rt := range c.RichTextLabel(inst.clockText()) {
		rt.Monospace()
	}
	c.AddSpace(gap)
	if c.Button(inst.ids.PrepareStr("fit"), c.Atoms().Text("Fit").Keep()).
		Kind(c.ButtonKindGhost).HoverText("Show the whole track").SendResp().HasPrimaryClicked() {
		inst.FitAll()
	}
	if c.Button(inst.ids.PrepareStr("zoom-in"), c.Atoms().Text(icons.PhMagnifyingGlassPlus).Keep()).
		Kind(c.ButtonKindGhost).AccessibleName("Zoom in").HoverText("Zoom in, four times closer").SendResp().HasPrimaryClicked() {
		inst.ZoomBy(zoomButtonFactor)
	}
	if c.Button(inst.ids.PrepareStr("zoom-out"), c.Atoms().Text(icons.PhMagnifyingGlassMinus).Keep()).
		Kind(c.ButtonKindGhost).AccessibleName("Zoom out").HoverText("Zoom out, four times wider").SendResp().HasPrimaryClicked() {
		inst.ZoomBy(1.0 / zoomButtonFactor)
	}
}

func (inst *Player) renderTransportInputs(opts TransportOptions, gap float32) {
	sm := c.CurrentApplicationState.StateManager
	s := inst.tr.Sink()
	t := &inst.transport
	if opts.Volume {
		if v := math.Round(s.Volume() * 100); v != t.seenVolume || !inst.transportInit {
			t.volume, t.seenVolume = v, v
			sm.OverrideDatabindingF64Ptr(&t.volume)
		}
		c.AddSpace(gap)
		c.Label("Volume").Selectable(false).Send()
		if c.SliderF64(inst.ids.PrepareStr("volume"), t.volume, 0, 100).Integer().Suffix("%").SendRespVal(&t.volume).HasChanged() {
			t.seenVolume = math.Round(t.volume)
			if err := s.SetVolume(t.volume / 100); err != nil {
				log.Warn().Err(err).Float64("percent", t.volume).Msg("waveform: volume refused")
			}
		}
	}
	if opts.Rate {
		if v := s.Rate(); v != t.seenRate || !inst.transportInit {
			t.rate, t.seenRate = v, v
			sm.OverrideDatabindingF64Ptr(&t.rate)
		}
		c.AddSpace(gap)
		c.Label("Speed").Selectable(false).Send()
		if c.SliderF64(inst.ids.PrepareStr("rate"), t.rate, 0.5, 2).FixedDecimals(2).Suffix("×").SendRespVal(&t.rate).HasChanged() {
			// In steps of a twentieth: a slider let go at "1.00" has to mean
			// 1 exactly, since a rate a hair off it keeps the sink resampling.
			t.rate = math.Round(t.rate*20) / 20
			sm.OverrideDatabindingF64Ptr(&t.rate)
			if err := s.SetRate(t.rate); err != nil {
				log.Warn().Err(err).Float64("rate", t.rate).Msg("waveform: rate refused")
			}
			t.seenRate = s.Rate()
		}
	}
	if opts.WallClock && inst.tr.TimeBase().IsAbsolute() {
		if v := inst.isAbsolute(); v != t.seenWall || !inst.transportInit {
			t.wall, t.seenWall = v, v
			sm.OverrideDatabindingBPtr(&t.wall)
		}
		c.AddSpace(gap)
		if c.Checkbox(inst.ids.PrepareStr("wall-clock"), t.wall, "Wall clock").SendRespVal(&t.wall).HasChanged() {
			t.seenWall = t.wall
			inst.readout = ReadoutRelative
			if t.wall {
				inst.readout = ReadoutAbsolute
			}
		}
	}
	inst.transportInit = true
}
