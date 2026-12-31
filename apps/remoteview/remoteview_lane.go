package remoteview

import (
	"time"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// laneWait is how long a host may take to follow a request for another lane.
const laneWait = 3 * time.Second

const (
	tipVideo        = "The host sends a video. Little data whatever happens on the screen, slightly blurred, and it needs ffmpeg here."
	tipDrawing      = "The host sends what it draws. Exact, and it needs no ffmpeg, but moving or scrolling takes about ten times the data of a video: for a fast connection. For everyone who watches the host."
	tipLaneNeeds    = "Switch Control on first: this changes what the host sends to everyone."
	noteLaneIgnored = "The host did not change how it sends its screen"
)

// laneAsked is a request for another lane that the host has not followed yet.
type laneAsked struct {
	meshes bool
	at     time.Time // zero for none
}

// renderLane draws the choice of how the host sends its screen. It shows what
// the host does, which follows a click once the host has.
func (inst *App) renderLane() {
	for _, meshes := range []bool{false, true} {
		label, tip := "Sent as video", tipVideo
		if meshes {
			label, tip = "Sent as drawing commands", tipDrawing
		}
		ready := inst.operating()
		if !ready {
			tip = tipLaneNeeds
		}
		current, known := inst.status.Mesh, inst.machine.Current() == phaseWatching
		for range c.EnabledUi(ready).KeepIter() {
			// Neither is marked before the host's lane is known.
			value := meshes == current && known
			if selector.RadioValue(inst.ids.PrepareStr("lane-"+label), &value, true).Text(label).Tooltip(tip).SendResp() && ready {
				inst.askLane(meshes, time.Now())
			}
		}
	}
}

func (inst *App) askLane(meshes bool, now time.Time) {
	if meshes != inst.status.Mesh && inst.session != nil && inst.session.watcher.SetLane(meshes) {
		inst.asked = laneAsked{meshes: meshes, at: now}
	}
}

// observeLane says so when the host does not follow a request, as one without
// an encoder and one from before the request do.
func (inst *App) observeLane(now time.Time) {
	switch {
	case inst.asked.at.IsZero():
		return
	case inst.session == nil || !inst.status.InControl || inst.status.Mesh == inst.asked.meshes:
	case now.Sub(inst.asked.at) < laneWait:
		c.RequestRepaint()
		return
	default:
		inst.note.set(noteLaneIgnored)
	}
	inst.asked = laneAsked{}
}
