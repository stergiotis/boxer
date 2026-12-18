package chat

// A question another app hands over (ADR-0430): the launch config puts a
// draft in the composer, adds a text to the artefact and may pin the lane.
// Nothing is sent: the person reads the draft and presses Send.

import (
	"encoding/hex"
	"encoding/json/v2"

	"github.com/stergiotis/boxer/apps/chat/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"lukechampine.com/blake3"
)

// handOver takes the launch config the window was opened with, if any. A
// config that does not decode, names a lane that is not near or far, or
// carries a text the artefact refuses fails the mount: the host checked the
// kind at the boundary, so such bytes are a defect, and a plain window in
// their place would hide it (ADR-0135 §SD4).
func (inst *App) handOver(raw []byte) (err error) {
	if len(raw) == 0 {
		return
	}
	l, err := buscodec.Decode[launchcfg.ChatLaunch](raw)
	if err != nil {
		return eh.Errorf("chat: decode launch config: %w", err)
	}
	return inst.adoptLaunch(l)
}

// adoptLaunch applies a decoded launch config to a window not yet mounted.
func (inst *App) adoptLaunch(l launchcfg.ChatLaunch) (err error) {
	if l.Lane != "" && l.Lane != llm.RouteNear && l.Lane != llm.RouteFar {
		return eb.Build().Str("lane", l.Lane).Errorf("chat: the launch config's lane is near, far or empty")
	}
	draft := l.Draft
	if l.Text != "" {
		fileName := l.TextName
		if fileName == "" {
			fileName = "handed-over.md"
		}
		var name string
		name, _, err = inst.conv.art.addText([]byte(l.Text), fileName)
		if err != nil {
			return eh.Errorf("chat: add the launch config's text to the artefact: %w", err)
		}
		inst.artefact = true
		draft += "\n\nThe artefact's text " + name + " (" + fileName + ") holds what this is about."
	}
	inst.draft = draft
	if l.Lane != "" {
		inst.launchLane, inst.conv.boundLane, inst.lanePin = l.Lane, l.Lane, ""
	}
	return
}

// fixedLane is the lane the conversation cannot leave: the chatlet's pin,
// else the one the app that started it set; empty for none.
func (inst *App) fixedLane() string {
	if inst.preset != nil && inst.preset.Lane != "" {
		return inst.preset.Lane
	}
	return inst.conv.boundLane
}

// boundLaneOf is the lane a run's row says its conversation is bound to,
// empty for none or a row that does not read.
func boundLaneOf(r agentrun.Run) string {
	var s struct {
		BoundLane string `json:"bound_lane"`
	}
	_ = json.Unmarshal([]byte(r.Settings), &s)
	return s.BoundLane
}

// boundLaneFingerprint folds a conversation's bound lane into its run's
// fingerprint, only for one that has one. A row whose binding was lost or
// changed no longer matches, and neither does a bound run to a build that
// knows no binding: both strand instead of continuing on another lane.
func boundLaneFingerprint(run string, lane string) string {
	h := blake3.New(32, nil)
	for _, s := range []string{"run", run, "bound-lane", lane} {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// boundLaneHeld says a run's record agrees with the binding its row states:
// the lane is one there is, and every call a launch's pin routed went to
// it. A run that recorded such calls before bindings were kept states none,
// so it does not hold.
func boundLaneHeld(bound string, entries []agentrun.Entry) bool {
	if !ValidLanePin(bound) {
		return false
	}
	for _, e := range entries {
		if e.Kind == agentrun.KindRequest && e.Request != nil && e.Request.RouteBy == laneByLaunch && e.Request.Route != bound {
			return false
		}
	}
	return true
}

// resumesHere says why a run cannot be resumed in a window an app pinned to
// launchLane, empty when it can: such a window keeps every call on its lane
// and no conversation changes its binding, so it takes only conversations
// bound to the same lane. A window no app pinned takes any.
func resumesHere(launchLane string, r agentrun.Run) (why string) {
	if launchLane == "" || boundLaneOf(r) == launchLane {
		return ""
	}
	return "the app that opened this window keeps it to " + launchLane + ", and this conversation is not bound to that lane; resume it in another chat window"
}
