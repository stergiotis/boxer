package demo

import (
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
)

// mintOnce guards the applet corpus mint for the whole package. Minting
// registers each document into the process-global app registry, so a second
// call fails every document with "duplicate Id" — which is a test-ordering
// artefact, not a finding. Tests in this package that need the applet corpus
// present call mintCorpusOnce.
var (
	mintOnce sync.Once
	mintErrs []error
	mintN    int
)

// mintCorpusOnce mints the ADR-0132 applet corpus into the registry the first
// time any test asks, and asserts it minted cleanly every time. The error
// assertion is per-caller rather than inside the Once so a test that depends
// on a clean corpus still fails when the corpus is broken, whichever test
// happened to run first.
func mintCorpusOnce(t *testing.T) (n int) {
	t.Helper()
	mintOnce.Do(func() {
		report := appbook.MintDefault(zerolog.Nop())
		mintN, mintErrs = report.Minted[app.KindApplet], report.Errs
	})
	require.Empty(t, mintErrs, "the applet corpus must mint cleanly")
	n = mintN
	return
}

// What --list prints holds a document of every family this host links: the
// books are minted before the list is read (ADR-0415 §SD3).
func TestTheListHoldsEveryLinkedFamily(t *testing.T) {
	mintCorpusOnce(t)
	seen := map[app.KindE]int{}
	for _, m := range app.AllManifests() {
		seen[m.Kind]++
	}
	for _, kind := range []app.KindE{app.KindApplet, app.KindChatlet, app.KindNotebooklet, app.KindWorkstatelet} {
		require.Positive(t, seen[kind], "no %s is listed", kind)
		require.NotEmpty(t, appbook.Default.Entries(kind), "the catalog says where each %s came from", kind)
	}
}
