package passes_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// extractedFixture runs ExtractLiterals over `sql` and returns the resulting
// (sets, body) so individual tests can simulate downstream passes by
// rewriting the body and prepending the SETs.
func extractedFixture(t *testing.T, sql string) (sets []string, body string) {
	t.Helper()
	cfg := passes.NewExtractLiteralsConfig(0)
	cfg.SetMinINListSize(0)
	out, err := passes.ExtractLiterals(cfg).Run(sql)
	require.NoError(t, err)
	env, body, err := grammarenv.Extract(out)
	require.NoError(t, err)
	for _, k := range slices.Sorted(maps.Keys(env.Params)) {
		p := env.Params[k]
		if p.Raw == "" {
			continue
		}
		sets = append(sets, "SET "+p.Name+" = "+p.Raw)
	}
	return
}

func joinSets(sets []string, body string) string {
	var sb strings.Builder
	for _, s := range sets {
		sb.WriteString(s)
		sb.WriteString(";\n")
	}
	sb.WriteString(body)
	return sb.String()
}

// --- No-ops ---

func TestPruneUnreferencedParams_NoSets(t *testing.T) {
	got, err := passes.PruneUnreferencedParams("").Run("SELECT 1 FROM t")
	require.NoError(t, err)
	assert.Equal(t, "SELECT 1 FROM t", got)
}

func TestPruneUnreferencedParams_AllReferenced(t *testing.T) {
	sets, body := extractedFixture(t, "SELECT a FROM t WHERE id = 42 AND name = 'longvalue'")
	require.Len(t, sets, 2)
	input := joinSets(sets, body)

	got, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)
	assert.Equal(t, input, got)
}

// --- Pruning ---

func TestPruneUnreferencedParams_DropsAllWhenBodyHasNoSlots(t *testing.T) {
	sets, _ := extractedFixture(t, "SELECT 12345, 67890 FROM t")
	require.Len(t, sets, 2)
	input := joinSets(sets, "SELECT 99 FROM t")

	got, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)
	assert.Equal(t, "SELECT 99 FROM t", got)
	assert.NotContains(t, got, "SET ")
}

func TestPruneUnreferencedParams_DropsOnlyUnreferenced(t *testing.T) {
	sets, body := extractedFixture(t, "SELECT a FROM t WHERE id = 42 AND name = 'longvalue'")
	require.Len(t, sets, 2)

	var keptSet, droppedSet string
	for _, set := range sets {
		if strings.Contains(set, "= 42") {
			droppedSet = setName(set)
		} else {
			keptSet = setName(set)
		}
	}
	require.NotEmpty(t, keptSet)
	require.NotEmpty(t, droppedSet)
	keptSlot := strings.TrimPrefix(keptSet, grammarenv.ParamPrefix)
	droppedSlot := strings.TrimPrefix(droppedSet, grammarenv.ParamPrefix)

	prunedBody := replaceSlot(body, droppedSlot, "42")
	require.NotContains(t, prunedBody, "{"+droppedSlot+":")
	require.Contains(t, prunedBody, "{"+keptSlot+":")

	input := joinSets(sets, prunedBody)
	got, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)

	assert.NotContains(t, got, droppedSet)
	assert.Contains(t, got, keptSet)
	assert.Contains(t, got, prunedBody)
}

// --- Preservation of unrelated SETs ---

func TestPruneUnreferencedParams_PreservesRegularSets(t *testing.T) {
	sets, _ := extractedFixture(t, "SELECT a FROM t WHERE name = 'longvalue'")
	require.Len(t, sets, 1)

	input := sets[0] + ";\nSET max_threads = 4;\nSELECT a FROM t"
	got, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)

	assert.NotContains(t, got, sets[0])
	assert.Contains(t, got, "SET max_threads = 4")
	assert.Contains(t, got, "SELECT a FROM t")
}

// --- CST-aware scan ---

func TestPruneUnreferencedParams_BareNameInCommentIsNotReference(t *testing.T) {
	sets, _ := extractedFixture(t, "SELECT 12345 FROM t")
	require.Len(t, sets, 1)
	name := setName(sets[0])
	slot := strings.TrimPrefix(name, grammarenv.ParamPrefix)

	body := "SELECT 99 /* mentions " + slot + " in a comment */ FROM t"
	input := joinSets(sets, body)

	got, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)
	assert.NotContains(t, got, "SET "+name+" = ")
	assert.Contains(t, got, body)
}

func TestPruneUnreferencedParams_BareNameInStringLiteralIsNotReference(t *testing.T) {
	sets, _ := extractedFixture(t, "SELECT 12345 FROM t")
	require.Len(t, sets, 1)
	name := setName(sets[0])
	slot := strings.TrimPrefix(name, grammarenv.ParamPrefix)

	body := "SELECT 'pseudo-slot {" + slot + ": Int64}' FROM t"
	input := joinSets(sets, body)

	got, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)
	assert.NotContains(t, got, "SET "+name+" = ")
	assert.Contains(t, got, body)
}

// --- Bare-name references (CTE-injected style) ---

func TestPruneUnreferencedParams_BareIdentifierCountsAsReference(t *testing.T) {
	sets, _ := extractedFixture(t, "SELECT a FROM t WHERE id = 42")
	require.Len(t, sets, 1)
	name := setName(sets[0])
	slot := strings.TrimPrefix(name, grammarenv.ParamPrefix)

	body := "WITH 42 AS " + slot + " SELECT a FROM t WHERE id = " + slot
	input := joinSets(sets, body)

	got, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)
	assert.Contains(t, got, "SET "+name+" = ")
	assert.Contains(t, got, body)
}

func TestPruneUnreferencedParams_WithDefTargetAloneIsNotReference(t *testing.T) {
	sets, _ := extractedFixture(t, "SELECT a FROM t WHERE id = 42")
	require.Len(t, sets, 1)
	name := setName(sets[0])
	slot := strings.TrimPrefix(name, grammarenv.ParamPrefix)

	body := "WITH 42 AS " + slot + " SELECT a FROM t"
	input := joinSets(sets, body)

	got, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)
	assert.NotContains(t, got, "SET "+name+" = ")
}

func TestPruneUnreferencedParams_PrunesAfterPartialCTEInjection(t *testing.T) {
	sets, body := extractedFixture(t, "SELECT a FROM t WHERE id = 42 AND name = 'longvalue'")
	require.Len(t, sets, 2)

	var injectedSet, droppedSet string
	for _, set := range sets {
		if strings.Contains(set, "= 42") {
			injectedSet = setName(set)
		} else {
			droppedSet = setName(set)
		}
	}
	require.NotEmpty(t, injectedSet)
	require.NotEmpty(t, droppedSet)
	injectedSlot := strings.TrimPrefix(injectedSet, grammarenv.ParamPrefix)
	droppedSlot := strings.TrimPrefix(droppedSet, grammarenv.ParamPrefix)

	cteBody := replaceSlot(body, injectedSlot, injectedSlot)
	cteBody = "WITH 42 AS " + injectedSlot + " " + replaceSlot(cteBody, droppedSlot, "'inlined'")

	input := joinSets(sets, cteBody)
	got, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)
	assert.Contains(t, got, "SET "+injectedSet+" = ")
	assert.NotContains(t, got, "SET "+droppedSet+" = ")
}

// --- Strict metadata validation ---

func TestPruneUnreferencedParams_RejectsInvalidMetadataIdentifiers(t *testing.T) {
	sets, _ := extractedFixture(t, "SELECT 12345 FROM t")
	require.Len(t, sets, 1)
	realName := setName(sets[0])

	bogus := passes.ParamPrefixExtracted + "_eq_zz"
	body := "SELECT a FROM t WHERE a = " + bogus
	input := joinSets(sets, body)

	got, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)
	assert.NotContains(t, got, "SET "+realName+" = ")
	assert.Contains(t, got, bogus)
}

// --- Idempotency ---

func TestPruneUnreferencedParams_Idempotent(t *testing.T) {
	sets, _ := extractedFixture(t, "SELECT 12345 FROM t")
	require.Len(t, sets, 1)
	input := joinSets(sets, "SELECT 99 FROM t")

	once, err := passes.PruneUnreferencedParams("").Run(input)
	require.NoError(t, err)
	twice, err := passes.PruneUnreferencedParams("").Run(once)
	require.NoError(t, err)
	assert.Equal(t, once, twice)
}

// --- Helpers ---

func setName(setLine string) string {
	line := strings.TrimPrefix(setLine, "SET ")
	before, _, ok := strings.Cut(line, " = ")
	if !ok {
		return ""
	}
	return strings.TrimSpace(before)
}

func replaceSlot(body string, name string, replacement string) string {
	prefix := "{" + name + ":"
	for {
		start := strings.Index(body, prefix)
		if start < 0 {
			return body
		}
		end := strings.IndexByte(body[start:], '}')
		if end < 0 {
			return body
		}
		body = body[:start] + replacement + body[start+end+1:]
	}
}
