package chat

// A question another app hands over (ADR-0430): the launch config puts a
// draft in the composer, adds a text to the artefact and may pin the lane.
// Nothing is sent: the person reads the draft and presses Send.

import (
	"github.com/stergiotis/boxer/apps/chat/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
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
		inst.boundLane, inst.lanePin = l.Lane, ""
	}
	return
}

// fixedLane is the lane the window cannot leave: the chatlet's pin, else
// the one the app that opened it set; empty for none.
func (inst *App) fixedLane() string {
	if inst.preset != nil && inst.preset.Lane != "" {
		return inst.preset.Lane
	}
	return inst.boundLane
}
