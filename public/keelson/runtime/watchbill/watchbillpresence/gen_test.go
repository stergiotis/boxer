package watchbillpresence_test

import (
	"flag"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/factsschema/storegen"
	"github.com/stergiotis/boxer/public/keelson/runtime/vocab"
	"github.com/stergiotis/boxer/public/storage/recordstore/gen"
)

//go:generate sh -c "go test -tags=\"$(cat ../../../../../tags)\" -run TestGeneratePresenceStore . -update"

var updateGenerated = flag.Bool("update", false, "rewrite checked-in generated store files in place")

// TestGeneratePresenceStore verifies the checked-in facts-bound presence store
// against the generator; pass -update after changing the DTO or vocabulary.
// The ids come from the runtime vocabulary the heartbeat writers use, so a
// scan filters on the same memberships the rows carry. The store is externally
// provisioned by construction: chstore owns boxer.facts (ADR-0184 §SD2).
func TestGeneratePresenceStore(t *testing.T) {
	ids, err := storegen.MembershipIds(vocab.NkRegistry)
	require.NoError(t, err)
	outDir := t.TempDir()
	if *updateGenerated {
		outDir = "."
	}
	require.NoError(t, storegen.Input{
		PackageName: "watchbillpresence",
		StoreName:   "Presence",
		// The origin is the audit package's (ADR-0330 §SD3), bound through
		// the alias in origin.go as the trail binds it.
		ComponentPaths: []string{"../../../../storage/recordstore/evidence/audit/origin_dto.go", "./worker_dto.go"},
		OutDir:         outDir,
		ImportPath:     "github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillpresence",
		Ids:            ids,
	}.Generate())
	if !*updateGenerated {
		require.NoError(t, gen.VerifyDir(outDir, "."))
	}
}
