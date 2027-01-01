package remoteview

import (
	"slices"
	"time"

	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

// laneWait is how long a host may take to follow a request for another lane.
const laneWait = 3 * time.Second

const (
	tipVideo        = "The host sends a video. Little data whatever happens on the screen, slightly blurred, and it needs ffmpeg here."
	tipDrawing      = "The host sends what it draws. Exact, and it needs no ffmpeg, but moving or scrolling takes about ten times the data of a video: for a fast connection. For everyone who watches the host."
	tipCodec        = "The host sends a video in this codec, to everyone who watches it."
	tipCodec444     = "The host sends a video in this codec, to everyone who watches it. It keeps the full colour of thin lines and small text."
	tipLaneNeeds    = "Switch Control on first: this changes what the host sends to everyone."
	whyNotTried     = "This machine is still finding out whether it decodes this codec."
	whyNotDecoded   = "The ffmpeg on this machine does not decode this codec."
	noteLaneIgnored = "The host did not change how it sends its screen"
)

// laneWanted is a way for the host to send its screen: drawing commands, or
// video in a codec, where CodecUnknown leaves the codec to the host.
type laneWanted struct {
	meshes bool
	codec  videodecode.CodecE
}

// servedBy says that the host sends its screen this way.
func (inst laneWanted) servedBy(st carrierwatch.Status) (yes bool) {
	if inst.meshes || st.Mesh {
		return inst.meshes == st.Mesh
	}
	return inst.codec == videodecode.CodecUnknown || inst.codec == st.Codec
}

// laneAsked is a request for another lane that the host has not followed yet.
type laneAsked struct {
	laneWanted
	at time.Time // zero for none
}

// renderLane draws the choice of how the host sends its screen. It shows what
// the host does, which follows a click once the host has.
func (inst *App) renderLane() {
	why := ""
	if !inst.operating() {
		why = tipLaneNeeds
	}
	inst.renderLaneItem("Sent as video", tipVideo, why, laneWanted{})
	inst.renderLaneItem("Sent as drawing commands", tipDrawing, why, laneWanted{meshes: true})
	codecs := offeredCodecs(inst.status)
	if len(codecs) == 0 {
		return
	}
	c.Separator().Send()
	c.Label("Video codec").Selectable(false).Send()
	for _, codec := range codecs {
		tip := tipCodec
		if codec == videodecode.CodecAV1Hi444 {
			tip = tipCodec444
		}
		inst.renderLaneItem(codec.String(), tip, why, laneWanted{codec: codec}, whyNoCodec(inst.status, codec))
	}
}

// renderLaneItem draws one choice, greyed for the first reason that is not "".
func (inst *App) renderLaneItem(label, tip, why string, lane laneWanted, whys ...string) {
	// None is marked before the host's lane is known.
	value := lane.servedBy(inst.status) && inst.machine.Current() == phaseWatching
	if selector.RadioValue(inst.ids.PrepareStr("lane-"+label), &value, true).Text(label).Tooltip(tip).
		Why(append([]string{why}, whys...)...).SendResp() {
		inst.askLane(lane, time.Now())
	}
}

// offeredCodecs are the video codecs to choose from: those the host says it
// can send, and the one it sends. A host that does not say what it can send
// offers no choice.
func offeredCodecs(st carrierwatch.Status) (codecs []videodecode.CodecE) {
	if len(st.HostCodecs) == 0 {
		return nil
	}
	for _, codec := range videodecode.Codecs() {
		if slices.Contains(st.HostCodecs, codec) || (!st.Mesh && codec == st.Codec) {
			codecs = append(codecs, codec)
		}
	}
	return codecs
}

// whyNoCodec is why this machine cannot be sent codec, or "".
func whyNoCodec(st carrierwatch.Status, codec videodecode.CodecE) (why string) {
	decodes, known := st.Decodes[codec]
	switch {
	case !known:
		return whyNotTried
	case !decodes:
		return whyNotDecoded
	}
	return ""
}

func (inst *App) askLane(lane laneWanted, now time.Time) {
	if inst.session == nil || lane.servedBy(inst.status) {
		return
	}
	w := inst.session.watcher
	sent := false
	if lane.codec == videodecode.CodecUnknown {
		sent = w.SetLane(lane.meshes)
	} else {
		sent = w.SetCodec(lane.codec)
	}
	if sent {
		inst.asked = laneAsked{laneWanted: lane, at: now}
	}
}

// observeLane says so when the host does not follow a request, as one without
// an encoder and one from before the request do.
func (inst *App) observeLane(now time.Time) {
	switch {
	case inst.asked.at.IsZero():
		return
	case inst.session == nil || !inst.status.InControl || inst.asked.servedBy(inst.status):
	case now.Sub(inst.asked.at) < laneWait:
		c.RequestRepaint()
		return
	default:
		inst.note.set(noteLaneIgnored)
	}
	inst.asked = laneAsked{}
}
