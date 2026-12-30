// Package launchcfg is mdedit's launch configuration (ADR-0178, update of
// 2026-10-03): the leeway-declared DTO a launch request may carry
// (ADR-0135) — a document another app hands over, opened as a document of
// its own beside the one mdedit keeps. The codec is generated into
// launchcfg.out.go by the golden test; the memberships are the
// mdeditLaunch cohort in vdd.
package launchcfg

import "time"

// AppId is mdedit's durable id — the target of a launch request. Kept in
// this leaf so a caller does not import the app and its registering init().
const AppId = "github.com/stergiotis/boxer/apps/mdedit"

// Kind is the config kind the manifest declares and a request must name.
const Kind = "mdeditLaunch"

// MdeditLaunch is a handed-over document: Text is its markdown, Name what
// the window calls it and offers as the file name when it is saved. Mount,
// SnapNanos and Path, when Mount is set, name the same document in a lading
// snapshot (ADR-0342 §SD5): the window reads it and the images it
// embeds from there, and keeps Text if the snapshot cannot be read. Text may
// be empty when the snapshot names the document: the window shows the
// snapshot's text when the read lands.
//
// Mode and Location say how the document is shown (ADR-0347 §SD3): Mode is
// one of the mdeditlink mode names (`split`, `source`, `read`, `blocks`;
// empty is Split), Location a fragment in the mdeditlink
// grammar — a heading slug, `^id` for a block id, `L<n>` for a line — or
// empty for the top. A location that resolves to nothing opens at the top
// and says so; it never refuses the open.
// Book, when set alongside Path, names the registered appbook a committed
// notebook belongs to so handing it back to the notebook window keeps its
// book and stored blobs intact.
type MdeditLaunch struct {
	_ struct{} `kind:"mdeditLaunch"`

	FactId     uint64    `lw:",id"`
	NaturalKey []byte    `lw:",naturalKey"`
	At         time.Time `lw:",ts"`

	Text string `lw:"mdeditLaunchText,textArray"`
	Name string `lw:"mdeditLaunchName,textArray"`

	Mount     uint64 `lw:"mdeditLaunchMount,u64Array"`
	SnapNanos int64  `lw:"mdeditLaunchSnapshot,i64Array"`
	Path      string `lw:"mdeditLaunchPath,stringArray"`

	Mode     string `lw:"mdeditLaunchMode,stringArray"`
	Location string `lw:"mdeditLaunchLocation,stringArray"`
	Book     string `lw:"mdeditLaunchBook,stringArray"`
}
