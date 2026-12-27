// Package launchcfg is the notebook window's launch configuration
// (ADR-0371 §SD10): the leeway-declared DTO a launch request may carry
// (ADR-0135) — a notebook another app hands over. The codec is generated
// into launchcfg.out.go by the golden test; the memberships are the
// notebookLaunch cohort in vdd.
package launchcfg

import "time"

// AppId is the notebook app's durable id — the target of a launch request.
// Kept in this leaf so a caller does not import the app and its registering
// init().
const AppId = "github.com/stergiotis/boxer/apps/notebook"

// Kind is the config kind the manifest declares and a request must name.
const Kind = "notebookLaunch"

// NotebookLaunch is a handed-over notebook: Text is its markdown and Name
// what the window calls it. The document may be named where it lies, so the
// window reads the stored results the notebook names from the files beside
// it.
//
// It is named one of two ways:
//
//   - Mount, SnapNanos and Path, when Mount is set, name it in a lading
//     snapshot;
//   - Book and Path, when Book is set and Mount is not, name it in a
//     registered book of notebooks (ADR-0415 §SD5).
//
// Text may be empty when the document is named: the window shows the text
// that lies there. A Text that differs from it is an edit of it, shown over
// the stored results and not stored itself. A
// Text that names no place has no stored result.
type NotebookLaunch struct {
	_ struct{} `kind:"notebookLaunch"`

	FactId     uint64    `lw:",id"`
	NaturalKey []byte    `lw:",naturalKey"`
	At         time.Time `lw:",ts"`

	Text string `lw:"notebookLaunchText,textArray"`
	Name string `lw:"notebookLaunchName,textArray"`

	Mount     uint64 `lw:"notebookLaunchMount,u64Array"`
	SnapNanos int64  `lw:"notebookLaunchSnapshot,i64Array"`
	Path      string `lw:"notebookLaunchPath,stringArray"`

	Book string `lw:"notebookLaunchBook,stringArray"`

	// History is the changes before Text, as the window kept them when it was
	// closed; empty from another app.
	History string `lw:"notebookLaunchHistory,textArray"`

	// Draft names the draft the text is of in the notebook app's own store
	// (ADR-0441), 0 for none. Text is empty where it is too long to come
	// along, and is then the draft's.
	Draft uint64 `lw:"notebookLaunchDraft,u64Array"`
}
