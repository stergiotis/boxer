// Package launchcfg is the notebook creator's launch configuration
// (ADR-0424): the leeway-declared DTO a launch request may carry
// (ADR-0135) — a draft another app hands over, and what a closed window
// keeps as its workingset (ADR-0148). The codec is generated into
// launchcfg.out.go by the golden test; the memberships are the
// notebookDraft cohort in vdd.
package launchcfg

import "time"

// AppId is the notebook creator's durable id — the target of a launch
// request. Kept in this leaf so a caller does not import the app and its
// registering init().
const AppId = "github.com/stergiotis/boxer/apps/notebookcreator"

// Kind is the config kind the manifest declares and a request must name.
const Kind = "notebookDraft"

// NotebookDraft is a draft the window opens on: Text is its markdown, which
// becomes the draft's current revision, and Name what the window calls it.
//
// History is the revisions before the current one, as the window wrote
// them when it was closed; a caller that hands a text over leaves it empty.
// It is the window's own encoding, read back by the same build or refused
// as a whole: a History that does not decode fails the mount.
type NotebookDraft struct {
	_ struct{} `kind:"notebookDraft"`

	FactId     uint64    `lw:",id"`
	NaturalKey []byte    `lw:",naturalKey"`
	At         time.Time `lw:",ts"`

	Text    string `lw:"notebookDraftText,textArray"`
	Name    string `lw:"notebookDraftName,textArray"`
	History string `lw:"notebookDraftHistory,textArray"`
}
