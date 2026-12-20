package passes_test

import (
	"fmt"
	"testing"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/testdata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtractCorpusMetadataIntegrity(t *testing.T) {
	entries, err := testdata.LoadCorpus()
	require.NoError(t, err)

	config := passes.NewExtractLiteralsConfig(1)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(0)
	pass := passes.ExtractLiterals(config)

	for _, entry := range entries {
		t.Run(entry.Name, func(t *testing.T) {
			extracted, err := pass.Run(entry.SQL)
			if err != nil {
				t.Skipf("extraction failed: %v", err)
			}

			_, params, query := extractSetsAndQuery(t, extracted, "")
			assert.NotEmpty(t, query, "empty query after extraction for %s", entry.Name)
			_, parseErr := nanopass.Parse(query)
			assert.NoError(t, parseErr, "extracted query body failed to parse for %s: %s", entry.Name, query)

			for i, p := range params {
				assert.NotEmpty(t, p.FullName, "param %d has empty name in %s", i, entry.Name)
				assert.NotEmpty(t, p.FunctionName, "param %d has empty function name in %s", i, entry.Name)
				assert.NotEmpty(t, p.LiteralSQL, "param %d has empty literal in %s", i, entry.Name)
				assert.True(t, p.Metadata.IsSequential, "param %d not sequential in %s", i, entry.Name)

				val, valErr := p.Value()
				assert.NoError(t, valErr, "param %d Value() failed in %s: %v", i, entry.Name, valErr)
				assert.NotNil(t, val, "param %d Value() returned nil in %s", i, entry.Name)

				ctx, meta, parseErr := passes.ParseParamName(p.FullName, "")
				assert.NoError(t, parseErr, "param %d name parse failed in %s", i, entry.Name)
				assert.Equal(t, p.FunctionName, ctx, "param %d context mismatch in %s", i, entry.Name)
				assert.Equal(t, p.Metadata, meta, "param %d metadata mismatch in %s", i, entry.Name)

				// Also verify SET variable name (`param_<slot>`) round-trips through ParseParamName.
				ctx2, meta2, parseErr2 := passes.ParseParamName(grammarenv.ParamPrefix+p.FullName, "")
				assert.NoError(t, parseErr2)
				assert.Equal(t, p.FunctionName, ctx2)
				assert.Equal(t, p.Metadata, meta2)
			}
		})
	}
}

func TestExtractCorpusOutputParsesWithINList(t *testing.T) {
	entries, err := testdata.LoadCorpus()
	require.NoError(t, err)

	config := passes.NewExtractLiteralsConfig(1)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(2)
	pass := passes.ExtractLiterals(config)

	for _, entry := range entries {
		t.Run(entry.Name, func(t *testing.T) {
			extracted, err := pass.Run(entry.SQL)
			if err != nil {
				t.Skipf("extraction failed: %v", err)
			}
			_, query, err := grammarenv.Extract(extracted)
			require.NoError(t, err)
			_, parseErr := nanopass.Parse(query)
			assert.NoError(t, parseErr, "extracted query body failed to parse for %s: %s", entry.Name, query)
		})
	}
}

func TestExtractAndInjectParamsAsCTERoundTrip(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(1)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(0)
	config.SetMapTypeToCanonical(marshalling.MapClickHouseToCanonicalType)
	extractPass := passes.ExtractLiterals(config)
	ctePass := passes.InjectParamsAsCTE("", nil, marshalling.MapCanonicalToClickHouseType)

	queries := []string{
		"SELECT a FROM t WHERE x = 'hello'",
		"SELECT a FROM t WHERE x = 42",
		"SELECT a FROM t WHERE x = 3.14",
		"SELECT a FROM t WHERE x > 100 AND y < 200",
		"SELECT a FROM t WHERE x = 1::UInt64",
		"SELECT a FROM t WHERE x = 1::UInt64 AND y = 2::Int32",
		"SELECT a FROM t WHERE x = true AND y = false",
		"WITH cte AS (SELECT a FROM t WHERE x = 'value') SELECT * FROM cte",
		"SELECT a FROM t WHERE x > 0 UNION ALL SELECT b FROM t2 WHERE y = 'test'",
	}

	for i, sql := range queries {
		t.Run(fmt.Sprintf("cte_roundtrip_%d", i), func(t *testing.T) {
			extracted, err := extractPass.Run(sql)
			require.NoError(t, err)

			injected, err := ctePass.Run(extracted)
			require.NoError(t, err)
			assert.NotContains(t, injected, "SET ")
			assert.NotContains(t, injected, "{x_")

			_, parseErr := nanopass.Parse(injected)
			require.NoError(t, parseErr, "invalid SQL: %s", injected)
		})
	}
}

// --- Exhaustive ParamMetadata round-trip ---

func TestParamMetadataExhaustiveRoundTrip(t *testing.T) {
	argIndices := []uint32{0, 1, 2, 255, 65535}
	hashes := []uint64{0, 1, 0xdeadbeef, 0xffffffffffffffff}
	collisions := []uint32{0, 2, 3, 255, 1000}
	casts := []string{"", "u8", "u64", "f64", "s", "b", "u64h", "i8-s-f64"}
	seqIndices := []uint32{0, 1, 42, 9999}
	bools := []bool{true, false}

	totalCombinations := len(argIndices) * len(hashes) * len(collisions) * len(casts) * len(seqIndices) * len(bools)

	tested := 0
	for _, ai := range argIndices {
		for _, h := range hashes {
			for _, c := range collisions {
				for _, ct := range casts {
					for _, si := range seqIndices {
						for _, isSeq := range bools {
							meta := passes.ParamMetadata{
								ArgIndex:             ai,
								ContentHash:          h,
								HashCollisionCounter: c,
								CastTypeCanonical:    ct,
								SequentialIndex:      si,
								IsSequential:         isSeq,
							}

							encoded, err := passes.EncodeParamMetadata(&meta)
							require.NoError(t, err, "encode failed for %+v", meta)

							decoded, err := passes.DecodeParamMetadata(encoded)
							require.NoError(t, err, "decode failed for encoded=%s meta=%+v", encoded, meta)

							assert.Equal(t, meta, decoded,
								"round-trip mismatch: encoded=%s", encoded)

							tested++
						}
					}
				}
			}
		}
	}

	assert.Equal(t, totalCombinations, tested)
}

func TestParamNameExhaustiveRoundTrip(t *testing.T) {
	contexts := []string{"eq", "gt", "like", "in", "between", "substring", "select", "expr", "op"}
	prefixes := []string{"x", "qp", "p"}
	metas := []passes.ParamMetadata{
		{ArgIndex: 0},
		{ArgIndex: 1, ContentHash: 0xdeadbeef},
		{ArgIndex: 0, IsSequential: true, SequentialIndex: 0},
		{ArgIndex: 2, IsSequential: true, SequentialIndex: 42},
		{ArgIndex: 1, ContentHash: 0xff, CastTypeCanonical: "u64"},
		{ArgIndex: 0, IsSequential: true, SequentialIndex: 0, CastTypeCanonical: "u64h"},
		{ArgIndex: 1, ContentHash: 0xaabb, HashCollisionCounter: 2},
		{ArgIndex: 0, ContentHash: 0, CastTypeCanonical: "i8-s"},
		{ArgIndex: 1, ContentHash: 0xffffffffffffffff, HashCollisionCounter: 1000, CastTypeCanonical: "f64"},
	}

	for _, ctx := range contexts {
		for _, prefix := range prefixes {
			for _, meta := range metas {
				name, err := passes.BuildParamName(prefix, ctx, &meta)
				require.NoError(t, err, "build failed for prefix=%s ctx=%s meta=%+v", prefix, ctx, meta)

				parsedCtx, parsedMeta, err := passes.ParseParamName(name, prefix)
				require.NoError(t, err, "parse failed for name=%s prefix=%s", name, prefix)
				assert.Equal(t, ctx, parsedCtx, "context mismatch: name=%s", name)
				assert.Equal(t, meta, parsedMeta, "metadata mismatch: name=%s", name)
			}
		}
	}
}

func TestExtractStabilityAcrossRuns(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(1)
	config.SetMinINListSize(0)
	pass := passes.ExtractLiterals(config)

	queries := []string{
		"SELECT a FROM t WHERE x = 'hello'",
		"SELECT a FROM t WHERE x = 42 AND y = 'world'",
		"SELECT a FROM t WHERE x LIKE '%test%'",
	}

	for i, sql := range queries {
		t.Run(fmt.Sprintf("stability_%d", i), func(t *testing.T) {
			results := make([]string, 5)
			for j := range 5 {
				got, err := pass.Run(sql)
				require.NoError(t, err)
				results[j] = got
			}
			for j := 1; j < 5; j++ {
				assert.Equal(t, results[0], results[j])
			}
		})
	}
}

func TestExtractDeduplicationConsistency(t *testing.T) {
	config := passes.NewExtractLiteralsConfig(1)
	config.SetUseSequentialNames(true)
	config.SetMinINListSize(0)
	pass := passes.ExtractLiterals(config)

	sql := "SELECT a FROM t WHERE x = 'repeated' AND y = 'repeated' AND z = 'repeated'"
	extracted, err := pass.Run(sql)
	require.NoError(t, err)

	sets, _, _ := extractSetsAndQuery(t, extracted, "")
	assert.Len(t, sets, 1, "expected exactly 1 SET for 3 identical literals in same context")
}
