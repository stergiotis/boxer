package demo

import (
	"testing"

	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
)

// TestEveryWindowedAppFramesHeadless is ADR-0396 §8 over the whole tree:
// this package blank-imports every app, so each windowed app mounts, draws
// two frames under the discard harness with no bus or storage behind it,
// and unmounts, and an id used twice or an unbalanced pop fails.
func TestEveryWindowedAppFramesHeadless(t *testing.T) {
	if testing.Short() {
		t.Skip("frames every registered app")
	}
	apptest.FrameAll(t, runtimeapp.DefaultRegistry, apptest.FrameOpts{Strict: true}, nil)
}

// TestEveryQueryDeclaresItsForkClass is ADR-0315 §SD5 over the whole tree:
// a query an agent may call says whether a sub-run's task may read it
// (ADR-0412 §SD4), so none is out of a sub-run's reach by omission. The
// minted applets, chatlets and notebooklets are checked with the rest.
func TestEveryQueryDeclaresItsForkClass(t *testing.T) {
	mintCorpusOnce(t)
	apptest.QueriesDeclareFork(t, runtimeapp.DefaultRegistry, nil)
}
