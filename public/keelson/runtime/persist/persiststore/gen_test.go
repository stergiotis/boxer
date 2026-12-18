package persiststore

//go:generate sh -c "go test -tags=\"$(cat ../../../../../tags)\" -run TestGeneratePersistStore . -update"

import (
	"flag"
	"testing"

	"github.com/stergiotis/boxer/public/keelson/runtime/factsschema/storegen"
	"github.com/stergiotis/boxer/public/keelson/runtime/vocab"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/go/marshallgen"
	"github.com/stergiotis/boxer/public/storage/recordstore/gen"
	"github.com/stretchr/testify/require"
)

var updateGenerated = flag.Bool("update", false, "rewrite checked-in generated store files in place")

// TestGeneratePersistStore verifies that the checked-in persist-state store
// matches the recordstore generator (ADR-0100 SD6, ADR-0105 D3a). Pass -update
// to (re)generate in place:
//
//	go test -tags "$(cat tags)" -run TestGeneratePersistStore ./public/keelson/runtime/persist/persiststore/ -update
//
// The membership ids are the runtime vocabulary's, snapshotted through
// storegen.MembershipIds exactly as a facts-bound store does (ADR-0105,
// Update 2026-08-15) — not recordstore/gen's default declaration-order
// numbering, under which a field reorder in State would silently renumber
// every row on disk. persiststore_test.go pins the baked ids to the
// registry.
//
// Several kinds share the typed sections (schema.go), which the generator's
// cross-kind gate allows under registry ids because the ids themselves are
// disjoint; it still refuses two kinds naming one membership, which is why
// app, run and window live on Owner rather than on each kind.
func TestGeneratePersistStore(t *testing.T) {
	manip, err := GetPersistSchemaInManipulator()
	require.NoError(t, err)
	td, err := manip.BuildTableDesc()
	require.NoError(t, err)
	ids, err := storegen.MembershipIds(vocab.NkRegistry)
	require.NoError(t, err)
	outDir := t.TempDir()
	if *updateGenerated {
		outDir = "."
	}
	require.NoError(t, gen.Input{
		PackageName: "persiststore",
		StoreName:   "Persist",
		TableName:   TableName,
		Database:    DatabaseName,
		Table:       td,
		RowConfig:   TableRowConfig,
		// Owner first: every live row carries it, so it leads each entity's
		// archetype. The kinds follow in the order ADR-0105's 2026-08-15
		// entry names them.
		ComponentPaths: []string{"./owner_dto.go", "./state_dto.go", "./workingset_dto.go", "./columnwidth_dto.go"},
		OutDir:         outDir,
		ImportPath:     "github.com/stergiotis/boxer/public/keelson/runtime/persist/persiststore",
		Wrapper:        marshallgen.FixedIdsWrapper{Ids: ids},
	}.Generate())
	if !*updateGenerated {
		require.NoError(t, gen.VerifyDir(outDir, "."))
	}
}
