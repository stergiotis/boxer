// Package launchcfg is the chat's launch configuration (ADR-0430): the
// leeway-declared DTO a launch request may carry (ADR-0135) — a question
// another app hands over, with a text for the artefact and the lane the
// window keeps to. The codec is generated into launchcfg.out.go by the
// golden test; the memberships are the chatLaunch cohort in vdd.
package launchcfg

import "time"

// AppId is the chat's durable id — the target of a launch request. Kept in
// this leaf so a caller does not import the app and its registering init().
const AppId = "github.com/stergiotis/boxer/apps/chat"

// Kind is the config kind the manifest declares and a request must name.
const Kind = "chatLaunch"

// ChatLaunch is a handed-over question. Draft is put in the composer and
// never sent by the window itself: the person reads it and presses Send.
// Text, when set, is added to the artefact as a text the person added,
// shown as TextName. Lane, near or far, binds the conversations
// started in the window: every model call of theirs, also after one is
// resumed in another window, and the person cannot move it. Empty leaves
// the lane to the person and the rule.
type ChatLaunch struct {
	_ struct{} `kind:"chatLaunch"`

	FactId     uint64    `lw:",id"`
	NaturalKey []byte    `lw:",naturalKey"`
	At         time.Time `lw:",ts"`

	Draft    string `lw:"chatLaunchDraft,textArray"`
	Text     string `lw:"chatLaunchText,textArray"`
	TextName string `lw:"chatLaunchTextName,textArray"`
	Lane     string `lw:"chatLaunchLane,stringArray"`
}
