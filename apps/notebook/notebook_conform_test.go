package notebook

import (
	"testing"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
)

// The kit's checks over the window (keelson-app §10). HelpNamesEveryOperation
// asks for more than the kit: one row of the overview's table per operation.
func TestConforms(t *testing.T) {
	apptest.ManifestOK(t, manifest)
	apptest.HelpCorpus(t, manifest.Id)
	apptest.HelpNamesCatalog(t, manifest.Id)
	apptest.CatalogNotWithdrawn(t, app.DefaultRegistry, manifest.Id)
	apptest.FrameHeadless(t, app.DefaultRegistry, manifest.Id, apptest.FrameOpts{Strict: true})
}
