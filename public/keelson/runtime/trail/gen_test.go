package trail_test

import (
	"flag"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/factsschema/storegen"
	"github.com/stergiotis/boxer/public/keelson/runtime/vocab"
	"github.com/stergiotis/boxer/public/storage/recordstore/gen"
)

//go:generate sh -c "go test -tags=\"$(cat ../../../../tags)\" -run TestGenerateTrailStore . -update"

var updateGenerated = flag.Bool("update", false, "rewrite checked-in generated store files in place")

// TestGenerateTrailStore verifies the checked-in facts-bound trail store
// against the generator; pass -update after changing a DTO or vocabulary. The
// ids come from the runtime vocabulary, so a scan filters on the same
// memberships the rows carry. The store is externally provisioned by
// construction: chstore owns boxer.facts (ADR-0184 §SD2).
//
// The context components lead: every row carries Origin, so it leads each
// entity's archetype. The store binds the facts canonical wire encoder
// (CanonWire), the preimage of the seals ADR-0327 §SD5 adds.
func TestGenerateTrailStore(t *testing.T) {
	ids, err := storegen.MembershipIds(vocab.NkRegistry)
	require.NoError(t, err)
	outDir := t.TempDir()
	if *updateGenerated {
		outDir = "."
	}
	require.NoError(t, storegen.Input{
		PackageName: "trail",
		StoreName:   "Trail",
		ComponentPaths: []string{
			// The origin is the audit package's (ADR-0330 §SD3), bound
			// through the alias in auditevent.go like the audit event.
			"../../../storage/recordstore/evidence/audit/origin_dto.go",
			"./conversation_dto.go", "./delegation_dto.go", "./cause_dto.go",
			"./llmcall_dto.go", "./llmmessage_dto.go", "./llmmessagebody_dto.go",
			"./agentaction_dto.go", "./agentgrant_dto.go", "./httpfetch_dto.go", "./agentcapture_dto.go",
			"./agentdisclosure_dto.go", "./adhocdataset_dto.go", "./ladingpublish_dto.go",
			// Coverage on the trail (ADR-0343).
			"./coveragebuild_dto.go", "./coveragefunc_dto.go", "./coveragesample_dto.go", "./coverageagentapply_dto.go",
			// An inference server's logs on the trail (ADR-0421).
			"./enginerun_dto.go", "./enginerequest_dto.go", "./engineexperts_dto.go",
			// What the person did with a window (ADR-0444, proposed).
			"./windowuse_dto.go",
			// The audit event is the audit package's (ADR-0327 §SD8); the
			// store binds it through the alias in auditevent.go.
			"../../../storage/recordstore/evidence/audit/auditevent_dto.go",
		},
		OutDir:     outDir,
		ImportPath: "github.com/stergiotis/boxer/public/keelson/runtime/trail",
		Ids:        ids,
		CanonWire:  true,
		// The recorder seals its flushes (ADR-0327 §SD5).
		Evidence: &gen.Evidence{Seals: true},
	}.Generate())
	if !*updateGenerated {
		require.NoError(t, gen.VerifyDir(outDir, "."))
	}
}
