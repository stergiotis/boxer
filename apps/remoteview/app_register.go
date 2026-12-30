// Package remoteview is a window on the screen of another imzero2 host that
// runs headless: it connects to the host's carrier, decodes the video the host
// sends and shows the newest picture.
//
// It watches until the person switches Control on, and then also sends the host
// the input over its screen. The connection, the decoding, the rules of the
// stream and who has control are
// [github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch]'s; what is
// here is the window: an address, a state, a picture and the input over it.
//
// Only a host on this machine is accepted, because the carrier has no
// encryption and no login. The app opens the connection itself rather than
// through a capability of the runtime.
//
// deferred: composed input (IME), until the carrier has a message for it.
// deferred: other machines, until a runtime service opens the connection under
// a capability and with TLS.
// deferred: an operations catalog and a launch configuration, until something
// besides a person opens the window on a host.
package remoteview

import (
	"embed"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
)

//go:embed help/*.md
var helpFS embed.FS

// AppId is the app's durable id.
const AppId = "github.com/stergiotis/boxer/apps/remoteview"

var manifest = app.Manifest{
	Id:       AppId,
	Version:  "0.1.0",
	Display:  "Remote viewer",
	Summary:  "Watch and operate a headless host on this machine",
	Icon:     icons.PhMonitorPlay,
	Topics:   []app.TopicT{app.TopicRuntime, app.TopicUi},
	Keywords: []string{"remote", "headless", "screen", "video", "carrier", "watch", "control"},
	Surface:  app.SurfaceWindowed,
	Maturity: app.MaturityIncubating,
	// Which way copied text may travel.
	PersistedKeys: []string{clipboardKey},
	Caps: []app.SubjectFilter{
		clipboardbroker.WriteCap("Put the text copied on the remote host on the clipboard here, while the person has control and the window's Clipboard setting allows it (ADR-0446 §SD6)"),
	},
	Help: help.MustSub(helpFS, "help"),
	SurfaceHints: app.SurfaceHints{
		PreferredWidth:  1320,
		PreferredHeight: 900,
	},
}

// addressSeedName is the seed variable's name, quoted where it is refused.
const addressSeedName = "BOXER_REMOTEVIEW_ADDRESS"

// AddressSeed connects a new window at once.
var AddressSeed = env.NewString(env.Spec{
	Name:        addressSeedName,
	Description: "the carrier address (host:port on this machine) a new remote viewer window connects to at once; for scenes and demos",
	Category:    env.CategoryE("boxer-remoteview"),
})

func init() {
	app.RegisterFactory(manifest, func() (a app.AppI, ctorErr error) {
		a = newApp()
		return
	})
}
