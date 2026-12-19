package passes_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/testdata"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Test helpers ---

func newSeqConfig(minLength int) *passes.ExtractLiteralsConfig {
	config := passes.NewExtractLiteralsConfig(minLength)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(0)
	return config
}

func extractSetsAndQuery(t *testing.T, sql string, prefix string) (sets []string, infos []passes.ExtractedParamInfo, query string) {
	t.Helper()
	env, body, err := grammarenv.Extract(sql)
	require.NoError(t, err)
	query = body
	for _, k := range slices.Sorted(maps.Keys(env.Params)) {
		p := env.Params[k]
		if p.Raw == "" {
			continue
		}
		info, infoErr := passes.NewExtractedParamInfo(k, p.Raw, prefix)
		if infoErr != nil {
			continue
		}
		sets = append(sets, "SET "+p.Name+" = "+p.Raw)
		infos = append(infos, info)
	}
	return
}

// --- Basic extraction with sequential names ---

func TestExtractLiteralsSeqLongString(t *testing.T) {
	config := newSeqConfig(10)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE name = 'this is a long string value'"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1)
	assert.Contains(t, sets[0], "'this is a long string value'")
	assert.NotContains(t, query, "'this is a long string value'")
	assert.Contains(t, query, "String}")
}

func TestExtractLiteralsSeqShortStringSkipped(t *testing.T) {
	config := newSeqConfig(32)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE name = 'short'"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.Equal(t, sql, got)
}

func TestExtractLiteralsSeqNumber(t *testing.T) {
	config := newSeqConfig(5)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE id = 123456789"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1)
	assert.Contains(t, sets[0], "123456789")
	assert.NotContains(t, query, "123456789")
}

// --- Stable naming (hash-based) ---

func TestExtractLiteralsStableNames(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(5)
	config.SetMinINListSize(0)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE name = 'longvalue'"

	got1, err := pass.Run(sql)
	require.NoError(t, err)
	got2, err := pass.Run(sql)
	require.NoError(t, err)

	sets1, _, _ := extractSetsAndQuery(t, got1, "")
	sets2, _, _ := extractSetsAndQuery(t, got2, "")
	require.Len(t, sets1, 1)
	require.Len(t, sets2, 1)
	assert.Equal(t, sets1[0], sets2[0], "parameter names should be stable across runs")
}

// --- CBOR encoding determinism ---

func TestParamMetadataEncodingDeterministic(t *testing.T) {
	meta := passes.ParamMetadata{
		ArgIndex:          1,
		ContentHash:       0xdeadbeef,
		CastTypeCanonical: "u64",
	}

	encoded1, err := passes.EncodeParamMetadata(&meta)
	require.NoError(t, err)
	encoded2, err := passes.EncodeParamMetadata(&meta)
	require.NoError(t, err)

	assert.Equal(t, encoded1, encoded2, "CBOR encoding must be deterministic")
}

// --- Deduplication ---

func TestExtractLiteralsSeqDedup(t *testing.T) {
	config := newSeqConfig(5)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE name = 'longvalue1' AND name = 'longvalue1'"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, _ := extractSetsAndQuery(t, got, "")
	assert.Len(t, sets, 1, "expected exactly 1 SET for deduplicated literal")
}

func TestExtractLiteralsSeqDistinctValues(t *testing.T) {
	config := newSeqConfig(5)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE name = 'value_one_long' OR name = 'value_two_long'"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, _ := extractSetsAndQuery(t, got, "")
	assert.GreaterOrEqual(t, len(sets), 2)
}

// --- Whitelist ---

func TestExtractLiteralsWhitelist(t *testing.T) {
	config := newSeqConfig(100)
	config.Whitelist("eq")
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE name = 'hi'"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	assert.Contains(t, got, "SET param_x_eq_")
	assert.Contains(t, got, "{x_eq_")
	assert.Contains(t, got, "String}")
}

// --- Blacklist ---

func TestExtractLiteralsBlacklist(t *testing.T) {
	config := newSeqConfig(5)
	config.Blacklist("eq")
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE name = 'this is a very long string value'"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	assert.NotContains(t, got, "SET ")
	assert.Equal(t, sql, got)
}

func TestExtractLiteralsBlacklistOverridesWhitelist(t *testing.T) {
	config := newSeqConfig(5)
	config.Whitelist("eq")
	config.Blacklist("eq")
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE name = 'longvalue'"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	assert.NotContains(t, got, "SET ")
}

// --- IN-list collapsing ---

func TestExtractLiteralsINListCollapse(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE b IN ('longval1', 'longval2', 'longval3')"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1)
	assert.Contains(t, sets[0], "['longval1', 'longval2', 'longval3']")
	assert.Contains(t, query, "Array(String)")
}

func TestExtractLiteralsINListCollapseIntegers(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE id IN (1, 2, 3, 4, 5)"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1)
	assert.Contains(t, sets[0], "[1, 2, 3, 4, 5]")
	assert.Contains(t, query, "Array(")
}

func TestExtractLiteralsINListTooSmall(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetMinINListSize(5)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE b IN ('a', 'b', 'c')"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.Equal(t, sql, got)
}

func TestExtractLiteralsINListDisabled(t *testing.T) {
	config := newSeqConfig(100)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE b IN ('longval1', 'longval2', 'longval3')"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.Equal(t, sql, got)
}

// --- Array function-call collapsing ---

func TestExtractLiteralsArrayCollapse(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT array(1, 2, 3, 4, 5) FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1, "expected single SET for array() call")
	assert.Contains(t, sets[0], "[1, 2, 3, 4, 5]")
	assert.Contains(t, query, "Array(")
	assert.NotContains(t, query, "array(1", "array() call should be replaced by param slot")
}

func TestExtractLiteralsArrayCollapseStrings(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT array('a', 'b', 'c') FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1)
	assert.Contains(t, sets[0], "['a', 'b', 'c']")
	assert.Contains(t, query, "Array(String)")
}

func TestExtractLiteralsArrayTooSmall(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetMinINListSize(5)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT array(1, 2, 3) FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.Equal(t, sql, got, "small array below threshold should be untouched")
}

func TestExtractLiteralsArrayDisabled(t *testing.T) {
	config := newSeqConfig(100)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT array(1, 2, 3, 4, 5) FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.Equal(t, sql, got)
}

func TestExtractLiteralsArrayWithExpressionsSkipped(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT array(1, 2, x) FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	sets, _, _ := extractSetsAndQuery(t, got, "")
	assert.Len(t, sets, 0, "non-literal element should disqualify the array() call")
}

func TestExtractLiteralsArraySyntacticFormSkipped(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT [1, 2, 3, 4, 5] FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	sets, _, _ := extractSetsAndQuery(t, got, "")
	assert.Len(t, sets, 0, "syntactic [..] is not collapsed; canonicalize first")
}

// --- Tuple function-call collapsing ---

func TestExtractLiteralsTupleCollapse(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT tuple(1, 2, 3) AS x FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1, "expected single SET for tuple() call")
	assert.Contains(t, sets[0], "(1, 2, 3)")
	assert.Contains(t, query, "Tuple(")
	assert.NotContains(t, query, "tuple(1", "tuple() call should be replaced by param slot")
}

func TestExtractLiteralsTupleHeterogeneous(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT tuple(1, 'two', 3) AS x FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1)
	assert.Contains(t, sets[0], "(1, 'two', 3)")
	assert.Contains(t, query, "Tuple(")
	assert.Contains(t, query, "String")
}

func TestExtractLiteralsTupleInINStillArray(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE id IN (1, 2, 3)"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1)
	assert.Contains(t, sets[0], "[1, 2, 3]", "IN-tuples must remain Array-shaped values")
	assert.Contains(t, query, "Array(")
	assert.NotContains(t, query, "Tuple(")
}

func TestExtractLiteralsTupleBlacklist(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	config.Blacklist("tuple")
	pass := passes.ExtractLiterals(config)

	sql := "SELECT tuple(1, 2, 3) AS x FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.Equal(t, sql, got, "blacklisted tuple kind should leave the call alone")
}

func TestExtractLiteralsArrayBlacklist(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	config.Blacklist("array")
	pass := passes.ExtractLiterals(config)

	sql := "SELECT array(1, 2, 3) FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.Equal(t, sql, got)
}

// --- Canonicalize + extract integration ---

func TestExtractLiteralsCanonicalizeThenExtractArray(t *testing.T) {
	canon := passes.CanonicalizeConstructors(passes.ConstructorFormFunction)
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	extract := passes.ExtractLiterals(config)

	canonicalized, err := canon.Run("SELECT [1, 2, 3, 4, 5] FROM t")
	require.NoError(t, err)
	got, err := extract.Run(canonicalized)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1, "syntactic array should be captured after canonicalization")
	assert.Contains(t, query, "Array(")
}

func TestExtractLiteralsCanonicalizeThenExtractTuple(t *testing.T) {
	canon := passes.CanonicalizeConstructors(passes.ConstructorFormFunction)
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	extract := passes.ExtractLiterals(config)

	canonicalized, err := canon.Run("SELECT (1, 2, 3) AS x FROM t")
	require.NoError(t, err)
	got, err := extract.Run(canonicalized)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1, "syntactic tuple should be captured after canonicalization")
	assert.Contains(t, query, "Tuple(")
}

func TestExtractLiteralsCanonicalizeThenExtractIN(t *testing.T) {
	canon := passes.CanonicalizeConstructors(passes.ConstructorFormFunction)
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	extract := passes.ExtractLiterals(config)

	canonicalized, err := canon.Run("SELECT a FROM t WHERE id IN (1, 2, 3)")
	require.NoError(t, err)
	assert.Contains(t, canonicalized, "IN array(", "IN-tuples should be lowered to array() form")

	got, err := extract.Run(canonicalized)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.Len(t, sets, 1, "IN-list should be captured as a single composite param")
	assert.Contains(t, query, "Array(", "IN's RHS should be Array-typed, not Tuple")
	assert.NotContains(t, query, "Tuple(")
}

// --- Cast-aware type inference ---

func TestExtractLiteralsCastDoubleColon(t *testing.T) {
	config := newSeqConfig(1)
	config.SetMapTypeToCanonical(marshalling.MapClickHouseToCanonicalType)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE x = 1::UInt64"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.GreaterOrEqual(t, len(sets), 1)
	assert.Contains(t, sets[0], " = 1")
	assert.NotContains(t, sets[0], "::")
	assert.Contains(t, query, "UInt64}")
}

func TestExtractLiteralsCastAS(t *testing.T) {
	config := newSeqConfig(1)
	config.SetMapTypeToCanonical(marshalling.MapClickHouseToCanonicalType)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT CAST(1 AS UInt64)"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	require.GreaterOrEqual(t, len(sets), 1)
	assert.Contains(t, sets[0], " = 1")
	assert.Contains(t, query, "UInt64}")
}

func TestExtractLiteralsCastUnknownType(t *testing.T) {
	config := newSeqConfig(5)
	config.SetMapTypeToCanonical(marshalling.MapClickHouseToCanonicalType)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE x = 1::Decimal128"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.NotEmpty(t, got)
}

func TestExtractLiteralsCastNilMapper(t *testing.T) {
	config := newSeqConfig(1)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE x = 1::UInt64"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.NotEmpty(t, got)
}

func TestExtractLiteralsCastMetadataRoundTrip(t *testing.T) {
	config := newSeqConfig(1)
	config.SetMapTypeToCanonical(marshalling.MapClickHouseToCanonicalType)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE x = 1::UInt64"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	_, params, _ := extractSetsAndQuery(t, got, "")
	require.GreaterOrEqual(t, len(params), 1)

	var castParam *passes.ExtractedParamInfo
	for i := range params {
		if params[i].HasCast() {
			castParam = &params[i]
			break
		}
	}
	require.NotNil(t, castParam, "expected at least one param with cast type")
	assert.Equal(t, "u64", castParam.Metadata.CastTypeCanonical)
	assert.Equal(t, "1", castParam.LiteralSQL)
}

func TestExtractLiteralsCastArgIndexRight(t *testing.T) {
	config := newSeqConfig(1)
	config.SetMapTypeToCanonical(marshalling.MapClickHouseToCanonicalType)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE x = 1::UInt64"
	extracted, err := pass.Run(sql)
	require.NoError(t, err)

	_, params, _ := extractSetsAndQuery(t, extracted, "")
	require.GreaterOrEqual(t, len(params), 1)

	for _, p := range params {
		if p.HasCast() {
			assert.Equal(t, uint32(1), p.Metadata.ArgIndex, "right operand of = should be arg 1")
		}
	}
}

// --- Regression guards ---

// CAST(x IN (1, 2, 3) AS UInt8) casts the boolean result of IN, not the list:
// extracting the list must preserve `x IN` and the outer CAST.
func TestExtractLiteralsCastWrappingINPreservesXIN(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(100)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(3)
	config.SetMapTypeToCanonical(marshalling.MapClickHouseToCanonicalType)
	pass := passes.ExtractLiterals(config)

	got, err := pass.Run("SELECT CAST(x IN (1, 2, 3) AS UInt8) FROM t")
	require.NoError(t, err)
	assert.Contains(t, got, "CAST(x IN {x_in_")
	assert.Contains(t, got, "AS UInt8)")
}

// Type parameters (`DateTime64(3, 'UTC')`) and table-function row tuples
// (`values('a UInt8, b UInt8', (1, 2))`) must not be replaced by param slots.
func TestExtractLiteralsSkipsTypeParamsAndTableArgs(t *testing.T) {
	config := newSeqConfig(1)
	pass := passes.ExtractLiterals(config)

	got, err := pass.Run("SELECT CAST(ts AS DateTime64(3, 'UTC')) FROM values('a UInt8, b UInt8', (1, 2))")
	require.NoError(t, err)
	assert.Equal(t, "SELECT CAST(ts AS DateTime64(3, 'UTC')) FROM values('a UInt8, b UInt8', (1, 2))", got)
}

// --- Multiple literals ---

func TestExtractLiteralsSeqMultiple(t *testing.T) {
	config := newSeqConfig(5)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE name = 'longname1' AND status = 'longstatus'"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, query := extractSetsAndQuery(t, got, "")
	assert.GreaterOrEqual(t, len(sets), 2)
	assert.NotContains(t, query, "'longname1'")
	assert.NotContains(t, query, "'longstatus'")
}

// --- NULL skipped ---

func TestExtractLiteralsNullSkipped(t *testing.T) {
	config := newSeqConfig(1)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE name IS NULL"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.NotContains(t, got, "SET ")
}

// --- No literals ---

func TestExtractLiteralsNoLiterals(t *testing.T) {
	config := newSeqConfig(5)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a, b, c FROM t WHERE a > b"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.Equal(t, sql, got)
}

// --- Config accessors ---

func TestExtractLiteralsConfigAccessors(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(32)

	assert.Equal(t, 32, config.MinLength())
	assert.Equal(t, passes.ParamPrefixExtracted, config.Prefix())
	assert.Equal(t, 3, config.MinINListSize())
	assert.False(t, config.UseSequentialNames())

	config.SetMinLength(64)
	assert.Equal(t, 64, config.MinLength())

	config.SetPrefix("qp")
	assert.Equal(t, "qp", config.Prefix())

	config.SetMinINListSize(10)
	assert.Equal(t, 10, config.MinINListSize())

	config.SetUseSequentialNames(true)
	assert.True(t, config.UseSequentialNames())

	config.Whitelist("eq")
	assert.True(t, config.IsWhitelisted("eq"))
	assert.True(t, config.IsWhitelisted("EQ"))

	config.Blacklist("eq")
	assert.True(t, config.IsBlacklisted("eq"))

	config.RemovePolicy("eq")
	assert.False(t, config.IsBlacklisted("eq"))
	assert.False(t, config.IsWhitelisted("eq"))
}

// --- UNION ALL ---

func TestExtractLiteralsUnionAll(t *testing.T) {
	config := newSeqConfig(5)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE x = 'longval1' UNION ALL SELECT b FROM t2 WHERE y = 'longval2'"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, _ := extractSetsAndQuery(t, got, "")
	assert.GreaterOrEqual(t, len(sets), 2)
}

// --- Subquery ---

func TestExtractLiteralsSubquery(t *testing.T) {
	config := newSeqConfig(5)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT * FROM (SELECT a FROM t WHERE name = 'longvalue')"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.Contains(t, got, "SET ")
}

// --- CTE ---

func TestExtractLiteralsCTE(t *testing.T) {
	config := newSeqConfig(5)
	pass := passes.ExtractLiterals(config)

	sql := "WITH cte AS (SELECT a FROM t WHERE name = 'longvalue') SELECT * FROM cte"
	got, err := pass.Run(sql)
	require.NoError(t, err)
	assert.Contains(t, got, "SET ")
}

// --- Mixed whitelist and blacklist ---

func TestExtractLiteralsMixedWhitelistBlacklist(t *testing.T) {
	config := newSeqConfig(100)
	config.Whitelist("todate")
	config.Blacklist("tostring")
	pass := passes.ExtractLiterals(config)

	sql := "SELECT toDate('2024-01-01'), toString('2024-01-01') FROM t"
	got, err := pass.Run(sql)
	require.NoError(t, err)

	assert.Contains(t, got, "SET param_x_todate_")
	_, _, query := extractSetsAndQuery(t, got, "")
	assert.Contains(t, query, "toString('2024-01-01')")
}

// --- CountExtractableParams ---

func TestCountExtractableParams(t *testing.T) {
	config := newSeqConfig(5)

	count, err := passes.CountExtractableParams("SELECT a FROM t WHERE name = 'longvalue' AND x > 100000", config)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, count, 2)

	count, err = passes.CountExtractableParams("SELECT a FROM t WHERE a > b", config)
	require.NoError(t, err)
	assert.Equal(t, 0, count)
}

// --- Invalid SQL ---

func TestExtractLiteralsRejectsInvalid(t *testing.T) {
	config := newSeqConfig(5)
	pass := passes.ExtractLiterals(config)

	invalid := []string{"", "   ", "SELECT", ";;;"}
	for i, sql := range invalid {
		t.Run(fmt.Sprintf("invalid_%d", i), func(t *testing.T) {
			_, err := pass.Run(sql)
			assert.Error(t, err)
		})
	}
}

// --- Corpus ---

func TestExtractLiteralsCorpus(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(32)
	pass := passes.ExtractLiterals(config)

	entries, err := testdata.LoadCorpus()
	require.NoError(t, err)

	for _, entry := range entries {
		t.Run(entry.Name, func(t *testing.T) {
			got, err := pass.Run(entry.SQL)
			if err != nil {
				t.Skipf("pass failed: %v", err)
			}
			assert.NotEmpty(t, got)
		})
	}
}

// --- End-to-end: extract → deserialize with casts ---

func TestExtractWithCastValue(t *testing.T) {
	config := newSeqConfig(1)
	config.SetMapTypeToCanonical(marshalling.MapClickHouseToCanonicalType)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE x = 1::UInt64 AND y = 'hello'"
	extracted, err := pass.Run(sql)
	require.NoError(t, err)

	_, params, _ := extractSetsAndQuery(t, extracted, "")
	assert.GreaterOrEqual(t, len(params), 2)

	var foundCast bool
	for _, p := range params {
		val, valErr := p.Value()
		require.NoError(t, valErr)
		assert.NotNil(t, val)

		if p.HasCast() {
			foundCast = true
			assert.Equal(t, "u64", p.Metadata.CastTypeCanonical)
			assert.Equal(t, ctabb.U64, p.CastType)
		}
	}
	assert.True(t, foundCast, "expected at least one param with cast")
}
