// Package remoteview is a window on the screen of another imzero2 host that
// runs headless: it connects to the host's carrier, decodes the video the host
// sends and shows the newest picture.
//
// It watches and sends no input. The connection, the decoding and the rules of
// the stream are [github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch]'s;
// what is here is the window: an address, a state and a picture.
//
// Only a host on this machine is accepted, because the carrier has no
// encryption and no login. The app opens the connection itself rather than
// through a capability of the runtime.
//
// deferred: input, until a widget reports typed text and key releases to Go.
// deferred: other machines, until a runtime service opens the connection under
// a capability and with TLS.
// deferred: an operations catalog and a launch configuration, until something
// besides a person opens the window on a host.
package remoteview

import (
	"embed"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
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
	Summary:  "Watch the screen of a headless host on this machine",
	Icon:     icons.PhMonitorPlay,
	Topics:   []app.TopicT{app.TopicRuntime, app.TopicUi},
	Keywords: []string{"remote", "headless", "screen", "video", "carrier", "watch"},
	Surface:  app.SurfaceWindowed,
	Maturity: app.MaturityIncubating,
	Help:     help.MustSub(helpFS, "help"),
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
