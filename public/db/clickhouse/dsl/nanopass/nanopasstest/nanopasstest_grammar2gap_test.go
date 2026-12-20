package nanopasstest_test

import (
	"testing"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/nanopasstest"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGrammar2ClosedGaps pins shapes that previously required Grammar2Gap
// and now parse directly in Grammar2 after canonicalisation.
func TestGrammar2ClosedGaps(t *testing.T) {
	closed := []string{
		"SELECT * FROM numbers(1 + 1)",
		"SELECT * FROM numbers(toUInt64(1 + 1))",
		"SELECT * FROM numbers({n:UInt64})",
		"SELECT 0 FROM f((0))",
		"SELECT 1 FROM numbers(1 AS a)",
		"SELECT {id:UInt64}",
		"SET a = 0; SELECT {Id:a}",
		"SELECT a, count() FROM t GROUP BY ALL ORDER BY ALL",
		"SELECT {p: Tuple(id UInt64, from String)}",
	}
	pipeline := passes.CanonicalizeFull(16)
	for _, sql := range closed {
		t.Run(sql, func(t *testing.T) {
			canonical, err := pipeline.Run(sql)
			require.NoError(t, err)
			_, err = nanopass.ParseCanonical(canonical)
			require.NoError(t, err, "canonical=%q", canonical)
		})
	}
}

// TestGrammar2KnownGaps holds one statement per shape Grammar2Gap still
// forgives (Grammar1 over-acceptance or intentionally excluded AST clauses).
func TestGrammar2KnownGaps(t *testing.T) {
	gaps := []string{
		"SELECT {x: Select}",
		"SELECT a FROM t ORDER BY a WITH FILL STEP 1",
	}
	pipeline := passes.CanonicalizeFull(16)
	for _, sql := range gaps {
		t.Run(sql, func(t *testing.T) {
			canonical, err := pipeline.Run(sql)
			require.NoError(t, err)
			_, err = nanopass.ParseCanonical(canonical)
			require.Error(t, err, "grammar2 takes %q now: remove the entry and its shape from Grammar2Gap", canonical)
			gap, ok := nanopasstest.Grammar2Gap(canonical)
			assert.True(t, ok, "%q", canonical)
			assert.NotEmpty(t, gap)
		})
	}
}

// TestGrammar2GapRefusesOtherDefects: a canonical form refused for a reason
// other than a gap, alone or beside one, is not forgiven.
func TestGrammar2GapRefusesOtherDefects(t *testing.T) {
	for _, text := range []string{
		`SELECT "a" ? "b" : "c"`,
		`SELECT "a" ? "b" : "c" FROM "numbers"(1 + 1)`,
		`SELECT * FROM "numbers"("a" ? "b" : "c")`,
		`SELECT {x: Select("a" ? "b" : "c")}`,
		`SELECT "a" FROM "t" ORDER BY "a" WITH FILL STEP "a" ? "b" : "c"`,
		`SELECT "a", "b" FROM "t" ORDER BY "a" WITH FILL STEP 1 INTERPOLATE ("b" AS "a" ? "b" : "c")`,
		`SELECT "numbers"(1 + 1)`,
		`SELECT "a" FROM "t"`, // grammar2 takes it: not a gap either
	} {
		_, ok := nanopasstest.Grammar2Gap(text)
		assert.False(t, ok, "%q", text)
	}
}
