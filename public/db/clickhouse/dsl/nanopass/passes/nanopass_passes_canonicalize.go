package passes

import "github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"

// CanonicalizeFull returns a Sequence pass running the full canonicalisation
// pipeline. The maxIter parameter overrides the default fixpoint cap on the
// passes that declare NeedsFixedPoint; passes already declared idempotent
// run once.
func CanonicalizeFull(maxIter int) nanopass.Pass {
	p := nanopass.Sequence(
		"CanonicalizeFull",
		CanonicalizeInsertWrapper,
		CanonicalizeWhitespaceSingleLine,
		CanonicalizeEquals,
		nanopass.FixedPoint(CanonicalizeSugar, maxIter),
		nanopass.FixedPoint(CanonicalizeConstructors(ConstructorFormFunction), maxIter),
		nanopass.FixedPoint(CanonicalizeCaseConditionals, maxIter),
		CanonicalizeMultiIf,
		nanopass.FixedPoint(CanonicalizeCasts, maxIter),
		CanonicalizeJoin,
		nanopass.FixedPoint(CanonicalizeTernary, maxIter),
		// keyword and identifier case must be last
		CanonicalizeKeywordCase,
		CanonicalizeIdentifiers,
	)
	// Declare Idempotent on the composite; Reads/Writes include both Body and
	// SessionSettings (CanonicalizeIdentifiers rewrites prelude setting names).
	p.Properties = nanopass.PassProperties{
		Idempotent: true,
		Reads:      nanopass.RegionBody | nanopass.RegionSessionSettings,
		Writes:     nanopass.RegionBody | nanopass.RegionSessionSettings,
	}
	return p
}
