package appcenter

import (
	"testing"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
)

// TestConforms runs the conformance kit (apptest, ADR-0396 §8): the manifest
// registers as it is, the help book is sound and names every operation and
// resource, an instance serves the declared catalog, and the window mounts,
// draws two frames headless with no id used twice, and unmounts.
func TestConforms(t *testing.T) {
	apptest.ManifestOK(t, manifest)
	apptest.HelpCorpus(t, manifest.Id)
	apptest.HelpNamesCatalog(t, manifest.Id)
	apptest.CatalogNotWithdrawn(t, app.DefaultRegistry, manifest.Id)
	apptest.FrameHeadless(t, app.DefaultRegistry, manifest.Id, apptest.FrameOpts{Strict: true})
}
