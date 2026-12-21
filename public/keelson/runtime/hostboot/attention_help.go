package hostboot

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/helphost"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowhost"
)

// attentionHelpDoc is the Help center's own page on the person's queue.
const attentionHelpDoc = "howto/what-waits-on-you"

// openAttentionHelpOrNil opens the Help center on the queue's page; nil where
// this host cannot open the Help center.
func openAttentionHelpOrNil(reg *app.Registry, host *windowhost.Inst) func() {
	if _, ok := reg.LookupManifest(helphost.ManifestId); !ok || !reg.Launchable(helphost.ManifestId) {
		return nil
	}
	return func() {
		helphost.PushRef(help.RefT{AppId: helphost.ManifestId, Doc: attentionHelpDoc})
		_, _, _ = host.OpenOrRaise(helphost.ManifestId)
	}
}
