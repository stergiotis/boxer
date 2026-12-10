package capture

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// stageReplayFormat is captureReplay's SVG format.
const stageReplayFormat uint8 = 1

// StageReplay replays a stage through the client, one picture a frame: the
// part of a [StageSourceI] that talks to the client. A host calls Step once
// a frame, at the root of the frame, while no other replay of its own is in
// flight: the client holds one result at a time.
type StageReplay struct {
	stage     Stage
	next      int
	pictures  [][]byte
	requestId uint64
	awaiting  bool
	// Holes counts the textures the pictures could not draw: ones the live
	// window never uploaded.
	Holes uint64
}

// NewStageReplay is a replay of stage, which it owns from here.
func NewStageReplay(stage Stage) *StageReplay {
	return &StageReplay{stage: stage}
}

// Step takes the answer to the replay sent the frame before, if it came,
// and sends the next. requestId mints the id of a replay, unique among the
// host's. done says the stage left the client: res is then the render, as
// [SourceI.SourceStatus] reports it. progressed says a picture came back,
// for a host that bounds the wait for each.
func (inst *StageReplay) Step(sm *c.StateManager, requestId func() uint64) (res SourceResult, done bool, progressed bool) {
	if inst.awaiting {
		r, ok := sm.TakeCaptureResult()
		if !ok || r.RequestId != inst.requestId {
			return SourceResult{Phase: opwire.PhaseRunning}, false, false
		}
		inst.awaiting = false
		switch r.Status {
		case c.CaptureStatusCompleted:
		case c.CaptureStatusUnsupported:
			return SourceResult{Phase: opwire.PhaseRefused, Reason: "this host cannot draw a stage: " + r.Reason}, true, true
		default:
			return SourceResult{Phase: opwire.PhaseFailed, Reason: "picture " + inst.stage.Pictures[inst.next].Name + ": " + r.Reason}, true, true
		}
		inst.Holes += r.RefusedUploads
		inst.pictures = append(inst.pictures, r.Data)
		inst.next++
		progressed = true
	}
	if inst.next >= len(inst.stage.Pictures) {
		return SourceResult{Phase: opwire.PhaseCompleted, Pictures: inst.pictures}, true, progressed
	}
	st := &inst.stage
	pic := &st.Pictures[inst.next]
	inst.requestId = requestId()
	// The context is the stage's size, and the picture ends where its
	// content does (ADR-0417 §SD4).
	c.CaptureReplay(inst.requestId, stageReplayFormat, pic.Stream, st.WidthPt, st.MaxHeightPt, st.BackgroundRgba, st.EmbedFonts, true, pic.IdPrefix)
	sm.WantCaptureResult()
	c.RequestRepaint()
	inst.awaiting = true
	// The stream is the client's now.
	pic.Stream = nil
	return SourceResult{Phase: opwire.PhaseRunning}, false, progressed
}
