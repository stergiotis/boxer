package sysmfacts_test

import (
	"flag"
	"testing"

	"github.com/stergiotis/boxer/public/keelson/runtime/factsschema/storegen"
	"github.com/stergiotis/boxer/public/keelson/runtime/sysmvocab"
	"github.com/stergiotis/boxer/public/storage/recordstore/gen"
	"github.com/stretchr/testify/require"
)

//go:generate sh -c "go test -tags=\"$(cat ../../../../tags)\" -run TestGenerateSysmetricsStore . -update"

var updateGenerated = flag.Bool("update", false, "rewrite checked-in generated store files in place")

// TestGenerateSysmetricsStore verifies the checked-in facts-bound metrics
// store against the generator. Pass -update after changing a DTO or the
// vocabulary:
//
//	go test -tags "$(cat tags)" -run TestGenerateSysmetricsStore ./public/keelson/runtime/sysmfacts/ -update
//
// The ids come from the vocabulary rather than from declaration order, which
// is what lets the three kinds co-reside on the shared `symbol` section; see
// the id-injectivity checks in sysmfacts_test.go. The store is externally
// provisioned by construction — storegen gives it no way to run DDL, because
// chstore owns boxer.facts (ADR-0184 §SD2).
func TestGenerateSysmetricsStore(t *testing.T) {
	ids, err := storegen.MembershipIds(sysmvocab.NkRegistry)
	require.NoError(t, err)
	// The origin's memberships are the runtime vocabulary's (ADR-0330 §SD3).
	require.NoError(t, storegen.AddOriginIds(ids))
	outDir := t.TempDir()
	if *updateGenerated {
		outDir = "."
	}
	require.NoError(t, storegen.Input{
		PackageName:    "sysmfacts",
		StoreName:      "Sysmetrics",
		ComponentPaths: componentPaths,
		OutDir:         outDir,
		ImportPath:     "github.com/stergiotis/boxer/public/keelson/runtime/sysmfacts",
		Ids:            ids,
	}.Generate())
	if !*updateGenerated {
		require.NoError(t, gen.VerifyDir(outDir, "."))
	}
}
