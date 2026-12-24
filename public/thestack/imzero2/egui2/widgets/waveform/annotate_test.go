package waveform

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/hmi/audiotrack"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/science/audio/pcm"
	"github.com/stergiotis/boxer/public/science/audio/sink"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// openTestTrack is ten seconds of a tone at 1 kHz, on the device-less clock.
func openTestTrack(t *testing.T, epoch time.Time) (tr *audiotrack.Track) {
	t.Helper()
	format := pcm.Format{SampleRate: 1000, Channels: 1}
	src, err := pcm.NewSynthSource(format, 10_000, pcm.Sine(format, 50, 0.5))
	require.NoError(t, err)
	tr, err = audiotrack.Open(context.Background(), src, audiotrack.Options{
		Epoch: epoch, NoCache: true,
		NewSink: func(s pcm.SourceI) sink.SinkI { return sink.NewNull(s, nil) },
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = tr.Close() })
	return tr
}

func TestPlaceTagsKeepsNamesApartAndOverTheirOwn(t *testing.T) {
	f := textmetrics.Proportional(11)
	width := func(s string) float32 { return textmetrics.Width(s, f) }
	at := func(label string, xs ...float32) (out []span) {
		for _, x := range xs {
			out = append(out, span{x0: x, x1: x + 10, count: 1, label: label})
		}
		return
	}
	texts := func(tags []tag) (out []string) {
		for _, g := range tags {
			out = append(out, g.text)
		}
		return
	}
	// Neighbours of one name share it: no name is printed over another.
	tags := placeTags(at("speech", 0, 20, 40, 60, 80, 100, 120), 140, f, nil)
	require.NotEmpty(t, tags)
	require.Less(t, len(tags), 7)
	for i := 1; i < len(tags); i++ {
		require.Greater(t, tags[i].x, tags[i-1].x+width(tags[i-1].text))
	}
	// A name stops before the next span with another one.
	long := "a rather long name for a region"
	tags = placeTags(append(at(long, 0), at("music", 80)...), 400, f, nil)
	require.Len(t, tags, 2)
	require.NotEqual(t, long, tags[0].text, "cut to its room")
	require.LessOrEqual(t, tags[0].x+width(tags[0].text), float32(80))
	require.Equal(t, "music", tags[1].text)
	// Without room for anything readable it is left out.
	require.Equal(t, []string{"music"}, texts(placeTags(append(at(long, 0), at("music", 20)...), 400, f, nil)))
	// One that starts left of the canvas is named at the edge.
	tags = placeTags(at("speech", -50), 400, f, nil)
	require.Len(t, tags, 1)
	require.Equal(t, labelPadPx, tags[0].x)
	require.Empty(t, placeTags(nil, 400, f, nil))
}

func TestNarrowRegionsAreDrawnAsOne(t *testing.T) {
	p := New(c.NewWidgetIdStack(), "", openTestTrack(t, time.Time{}), Options{})
	var l Layers
	for f := int64(0); f < 10_000; f += 10 {
		l.Regions = append(l.Regions, Region{FromFrame: f, ToFrame: f + 5, Label: "speech"})
	}
	l.Regions[600].Color = color.Hex(0xff0000ff)
	p.SetLayers(&l)
	p.refreshLayerFacts()
	p.view = fitAll(10_000, 100) // ten regions a pixel
	p.layoutSpans(100)
	require.Len(t, p.regionSpans, 3, "one run on each side of the odd one, and it")
	total := 0
	for _, s := range p.regionSpans {
		total += s.count
	}
	require.Equal(t, 1000, total)
	p.view = View{FromFrame: 0, FramesPerPx: 1}
	p.layoutSpans(100)
	require.Len(t, p.regionSpans, 10, "wide enough to tell apart")
	require.Equal(t, 1, p.regionSpans[0].count)
}

func TestNameRowsAreThereOnlyForNames(t *testing.T) {
	p := New(c.NewWidgetIdStack(), "", openTestTrack(t, time.Time{}), Options{})
	rows := func(l *Layers) float32 {
		p.SetLayers(l)
		p.refreshLayerFacts()
		return p.tagRowsHeight() / p.tagRowHeight()
	}
	require.InDelta(t, 0, rows(nil), 0)
	require.InDelta(t, 0, rows(&Layers{Regions: []Region{{ToFrame: 5}}, Markers: []Marker{{Frame: 1}}}), 0)
	require.InDelta(t, 1, rows(&Layers{Regions: []Region{{ToFrame: 5}, {FromFrame: 6, ToFrame: 9, Label: "a"}}}), 0)
	require.InDelta(t, 2, rows(&Layers{Regions: []Region{{ToFrame: 5, Label: "a"}}, Markers: []Marker{{Frame: 1, Label: "m"}}}), 0)
	require.InDelta(t, 0, rows(nil), 0)
}

func TestHoverTextNamesWhatIsUnderThePointer(t *testing.T) {
	p := New(c.NewWidgetIdStack(), "", openTestTrack(t, time.Time{}), Options{})
	p.SetLayers(&Layers{
		Regions: []Region{{FromFrame: 1000, ToFrame: 2000, Label: "speech"}, {FromFrame: 3000, ToFrame: 4000}},
		Markers: []Marker{{Frame: 1500, Label: "ramp"}},
	})
	p.view, p.viewInit = View{FramesPerPx: 10}, true
	p.hoverFrame, p.hoverRegion, p.hoverMarker = 1500, 0, 0
	require.Equal(t, "0:01.500 · ramp · speech", p.hoverText())
	p.hoverFrame, p.hoverRegion, p.hoverMarker = 3500, 1, -1
	require.Equal(t, "0:03.500", p.hoverText(), "a region without a name adds nothing")
	p.view.FramesPerPx = 1000
	require.Equal(t, "0:03", p.hoverText(), "a pixel is a second")
	p.view.FramesPerPx = 10
	p.edit = regionEdit{active: true, index: 0, from: 1200, to: 2200}
	require.Equal(t, "0:01.200 – 0:02.200", p.hoverText(), "the bounds a release would set")
}

func TestCurveValueAt(t *testing.T) {
	cv := Curve{Frames: []int64{10, 20, 30}, Values: []float32{1, 2, 3}}
	for frame, want := range map[int64]float32{10: 1, 19: 1, 20: 2, 99: 3} {
		v, ok := curveValueAt(cv, frame)
		require.True(t, ok)
		require.InDelta(t, want, v, 0)
	}
	_, ok := curveValueAt(cv, 9)
	require.False(t, ok, "before the first point")
	_, ok = curveValueAt(Curve{Frames: []int64{1, 2}, Values: []float32{1}}, 5)
	require.False(t, ok, "a point without a value")
}

func TestClockTextFollowsTheReadout(t *testing.T) {
	p := New(c.NewWidgetIdStack(), "", openTestTrack(t, time.Date(2026, 8, 28, 9, 0, 0, 0, time.UTC)), Options{})
	p.SeekTo(1234)
	require.Equal(t, "09:00:01 / 09:00:10", p.clockText())
	p.SetReadout(ReadoutRelative)
	require.Equal(t, "0:01 / 0:10", p.clockText())
}

// The row drives the sink and follows it: a press plays, and a volume set
// elsewhere is what the slider is given.
func TestTransportDrivesAndFollowsTheSink(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager
	ids := c.NewWidgetIdStack()
	p := New(ids, "tr", openTestTrack(t, time.Now()), Options{})
	handle := func(key string) (h widgethandle.WidgetHandle) {
		for range c.IdScope(ids.PrepareStr("tr")) {
			for range c.IdScope(ids.PrepareStr(transportKey)) {
				h = widgethandle.Make(ids.PrepareStr(key).Derive())
			}
		}
		return
	}
	opts := TransportOptions{Volume: true, Rate: true, WallClock: true}
	p.RenderTransport(opts)
	require.False(t, p.IsPlaying())
	require.InDelta(t, 100, p.transport.volume, 0)
	require.True(t, p.transport.wall)

	sm.ScriptReset()
	sm.ScriptResponse(handle("play"), c.PrimaryClickedResponseFlags)
	p.RenderTransport(opts)
	require.True(t, p.IsPlaying())
	sm.ScriptReset()

	p.TogglePlay()
	p.SeekTo(5000)
	sm.ScriptResponse(handle("start"), c.PrimaryClickedResponseFlags)
	require.NoError(t, p.Track().Sink().SetVolume(0.25))
	p.RenderTransport(opts)
	require.Zero(t, p.Position())
	require.InDelta(t, 25, p.transport.volume, 0)
	require.False(t, typed.HasErrors(), typed.GetError())
}

// A frame with every layer draws, and a hover over a region is found through
// the name rows' offset.
func TestRenderWithLayers(t *testing.T) {
	t.Cleanup(egui2test.Install())
	p := New(c.NewWidgetIdStack(), "", openTestTrack(t, time.Time{}), Options{})
	p.SetLayers(&Layers{
		Regions: []Region{{FromFrame: 1000, ToFrame: 2000, Label: "speech", Editable: true}},
		Markers: []Marker{{Frame: 1500, Label: "ramp"}},
		Curves:  []Curve{{Label: "p", Frames: []int64{0, 9999}, Values: []float32{0, 1}}},
	})
	p.Render(1000, 260)
	p.hoverOk = true
	p.RenderMinimap(1000, 40)
	require.False(t, typed.HasErrors(), typed.GetError())
	require.Len(t, p.regionSpans, 1)
	require.Len(t, p.markerSpans, 1)
	require.Len(t, p.tags, 1)
}
