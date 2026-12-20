package passes_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInjectNamedParamsAsCTE(t *testing.T) {
	rejectKept := func(p grammarenv.Param) bool { return p.Name != "kept" }
	tests := []struct {
		name     string
		pass     nanopass.Pass
		input    string
		expected string
	}{
		{
			name:     "basic",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET my_set = ['a', 'b'];\nSELECT a FROM t WHERE has({my_set: Array(String)}, a)",
			expected: "WITH ['a', 'b'] AS my_set SELECT a FROM t WHERE has(my_set, a)",
		},
		{
			name:     "cast",
			pass:     passes.InjectNamedParamsAsCastCTE(nil),
			input:    "SET my_set = [];\nSELECT a FROM t WHERE hasAny(tags, {my_set: Array(String)})",
			expected: "WITH CAST([], 'Array(String)') AS my_set SELECT a FROM t WHERE hasAny(tags, my_set)",
		},
		{
			name:     "cast type with quotes",
			pass:     passes.InjectNamedParamsAsCastCTE(nil),
			input:    "SET e = 'a';\nSELECT {e: Enum8('a' = 1)}",
			expected: `WITH CAST('a', 'Enum8(\'a\' = 1)') AS e SELECT e`,
		},
		{
			name:     "value under the param_ prefix",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET param_ids = [1, 2];\nSELECT a FROM t WHERE id IN {ids: Array(UInt64)}",
			expected: "WITH [1, 2] AS ids SELECT a FROM t WHERE id IN ids",
		},
		{
			name:     "prepended to an existing WITH",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET s = [1];\nWITH 2 AS two SELECT has({s: Array(UInt8)}, two)",
			expected: "WITH [1] AS s, 2 AS two SELECT has(s, two)",
		},
		{
			name:     "slot is the first WITH definition",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET s = [1];\nWITH {s: Array(UInt8)} AS arr SELECT arr",
			expected: "WITH [1] AS s, s AS arr SELECT arr",
		},
		{
			name:     "definitions in name order",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET b_set = [2];\nSET a_set = [1];\nSELECT has({b_set: Array(UInt8)}, 1), has({ a_set : Array(UInt8) }, 1)",
			expected: "WITH [1] AS a_set, [2] AS b_set SELECT has(b_set, 1), has(a_set, 1)",
		},
		{
			name: "slot without value, value without slot, refused parameter",
			pass: passes.InjectNamedParamsAsCTE(rejectKept),
			input: "SET param_unused = 5;\nSET kept = 'x';\nSET s = [1];\n" +
				"SELECT {s: Array(UInt8)}, {kept: String}, {free: String}",
			expected: "SET kept = 'x';\nSET param_unused = 5;\n" +
				"WITH [1] AS s SELECT s, {kept: String}, {free: String}",
		},
		{
			name:     "keyword name is quoted",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET date = '2024-01-01';\nSELECT {date: Date}",
			expected: `WITH '2024-01-01' AS "date" SELECT "date"`,
		},
		{
			name: "CTE body, lambda, subquery and both UNION ALL branches",
			pass: passes.InjectNamedParamsAsCTE(nil),
			input: "SET s = [1];\n" +
				"WITH c AS (SELECT x FROM t WHERE has({s: Array(UInt8)}, x)) " +
				"SELECT arrayExists(y -> has({s: Array(UInt8)}, y), arr) FROM c WHERE x IN (SELECT {s: Array(UInt8)}) " +
				"UNION ALL SELECT {s: Array(UInt8)}",
			expected: "WITH [1] AS s, c AS (SELECT x FROM t WHERE has(s, x)) " +
				"SELECT arrayExists(y -> has(s, y), arr) FROM c WHERE x IN (SELECT s) " +
				"UNION ALL SELECT s",
		},
		{
			name:     "UNION ALL without WITH",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET s = [1];\nSELECT {s: Array(UInt8)} UNION ALL SELECT {s: Array(UInt8)}",
			expected: "WITH [1] AS s SELECT s UNION ALL SELECT s",
		},
		{
			name:     "parenthesised UNION ALL arms",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET s = [1];\n(SELECT {s: Array(UInt8)}) UNION ALL (SELECT 2)",
			expected: "(WITH [1] AS s SELECT s) UNION ALL (SELECT 2)",
		},
		{
			name:     "parenthesised UNION ALL both arms use slot",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET s = [1];\n(SELECT {s: Array(UInt8)}) UNION ALL (SELECT {s: Array(UInt8)})",
			expected: "(WITH [1] AS s SELECT s) UNION ALL (WITH [1] AS s SELECT s)",
		},
		{
			name:     "lambda parameter capture mints fresh alias",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET param_x = 5;\nSELECT arrayMap(x -> 1 + {x: UInt8}, [1, 2])",
			expected: "WITH 5 AS _param_x SELECT arrayMap(x -> 1 + _param_x, [1, 2])",
		},
		{
			name:     "existing CTE or alias collision mints fresh alias",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET x = 5;\nWITH x AS (SELECT 1) SELECT {x: UInt8} FROM x",
			expected: "WITH 5 AS _param_x, x AS (SELECT 1) SELECT _param_x FROM x",
		},
		{
			name:     "bare reference reads the definition of a listed name",
			pass:     passes.InjectNamedParamsAsCastCTE(nil, "anchor_now"),
			input:    "SET anchor_now = '1773144000.000';\nSELECT * FROM t WHERE f({anchor_now: DateTime64(3, 'UTC')}, anchor_now - INTERVAL 7 DAY)",
			expected: "WITH CAST('1773144000.000', 'DateTime64(3, \\'UTC\\')') AS anchor_now SELECT * FROM t WHERE f(anchor_now, anchor_now - INTERVAL 7 DAY)",
		},
		{
			name:     "qualified column of a table with the parameter's name",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET n = (7, 8);\nSELECT n.x, n.* FROM n WHERE {n: Tuple(x UInt8, y UInt8)}.1 = 7",
			expected: "WITH (7, 8) AS _param_n SELECT n.x, n.* FROM n WHERE _param_n.1 = 7",
		},
		{
			name:     "minted alias avoids a column of that name",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET x = 5;\nSELECT arrayMap(x -> x + {x: UInt8}, [_param_x]) FROM t",
			expected: "WITH 5 AS _param_x_1 SELECT arrayMap(x -> x + _param_x_1, [_param_x]) FROM t",
		},
		{
			name:     "column qualified by its table keeps the parameter's name",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET n = 5;\nSELECT t.n FROM t WHERE t.n = {n: UInt8}",
			expected: "WITH 5 AS n SELECT t.n FROM t WHERE t.n = n",
		},
		{
			name:     "skipped LIMIT slot keeps SET line",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET param_n = 5;\nSELECT * FROM t WHERE id > {n: UInt64} LIMIT {n: UInt64}",
			expected: "SET param_n = 5;\nWITH 5 AS n SELECT * FROM t WHERE id > n LIMIT {n: UInt64}",
		},
		{
			name:     "Identifier and table slots skipped and keep SET",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET tbl = 'orders';\nSELECT {tbl: Identifier} FROM {tbl: Identifier}",
			expected: "SET tbl = 'orders';\nSELECT {tbl: Identifier} FROM {tbl: Identifier}",
		},
		{
			name:     "boundary padding avoids token fusion",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET x = 1;\nSELECT /*c*/{x:UInt8}FROM t WHERE a IN{x:UInt8}",
			expected: "WITH 1 AS x SELECT /*c*/x FROM t WHERE a IN x",
		},
		{
			name:     "cast mode ignores whitespace-only type differences",
			pass:     passes.InjectNamedParamsAsCastCTE(nil),
			input:    "SET d = '2026-01-01';\nSELECT {d: DateTime64(3, 'UTC')}, {d: DateTime64(3,'UTC')}",
			expected: "WITH CAST('2026-01-01', 'DateTime64(3, \\'UTC\\')') AS d SELECT d, d",
		},
		{
			name:     "slot text in a string or comment is not a slot",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SET s = [1];\nSELECT '{s: Array(UInt8)}', {s: Array(UInt8)} /* {s: Array(UInt8)} */",
			expected: "WITH [1] AS s SELECT '{s: Array(UInt8)}', s /* {s: Array(UInt8)} */",
		},
		{
			name:     "no parameters",
			pass:     passes.InjectNamedParamsAsCTE(nil),
			input:    "SELECT  a /* c */ FROM t WHERE b = {free: String}",
			expected: "SELECT  a /* c */ FROM t WHERE b = {free: String}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.pass.Run(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, got)
			_, err = nanopass.Parse(got)
			require.NoError(t, err, "produced invalid SQL: %s", got)

			again, err := tt.pass.Run(got)
			require.NoError(t, err)
			assert.Equal(t, got, again, "not idempotent over Run")
		})
	}
}

func TestInjectNamedParamsAsCTEEnv(t *testing.T) {
	e, body, err := grammarenv.Extract("SET param_unused = 5;\nSET s = [1];\nSET free_value = 'v';\nSELECT {s: Array(UInt8)}, {free: String}")
	require.NoError(t, err)
	pass := passes.InjectNamedParamsAsCTE(nil)

	got, err := pass.Apply(e, body)
	require.NoError(t, err)
	assert.Equal(t, "WITH [1] AS s SELECT s, {free: String}", got)
	_, hasS := e.Params["s"]
	assert.False(t, hasS, "injected parameter stays in env")
	assert.Equal(t, "5", e.Params["param_unused"].Raw)
	assert.Equal(t, "String", e.Params["free"].Type)

	again, err := pass.Apply(e, got)
	require.NoError(t, err)
	assert.Equal(t, got, again)
}

func TestInjectNamedParamsAsCTEInvalidBody(t *testing.T) {
	_, err := passes.InjectNamedParamsAsCTE(nil).Run("SET s = [1];\nSELECT {s: Array(UInt8)} FROM")
	require.Error(t, err)
}

// bigStringArray returns an array literal of n strings, larger than
// nanopass.MaxInputBytes for n of 150 000.
func bigStringArray(n int) string {
	var b strings.Builder
	b.Grow(n * 12)
	b.WriteByte('[')
	for i := range n {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("'v")
		b.WriteString(strconv.Itoa(i))
		b.WriteByte('\'')
	}
	b.WriteByte(']')
	return b.String()
}

// TestInjectNamedParamsAsCTELargeValue runs a value larger than Parse's input
// bound through Pass.Run. Parse refuses any text that long before lexing it,
// and every parse in this run is a nanopass.Parse whose error fails the run,
// so success shows that no step parsed text holding the value.
func TestInjectNamedParamsAsCTELargeValue(t *testing.T) {
	value := bigStringArray(150_000)
	require.Greater(t, len(value), nanopass.MaxInputBytes)
	body := "SELECT a FROM t WHERE hasAny(tags, {my_set: Array(String)})"

	got, err := passes.InjectNamedParamsAsCTE(nil).Run("SET my_set = " + value + ";\n" + body)
	require.NoError(t, err)
	want := "WITH " + value + " AS my_set SELECT a FROM t WHERE hasAny(tags, my_set)"
	assert.True(t, got == want, "unexpected output (%d bytes), starts %q", len(got), got[:min(len(got), 80)])

	_, err = nanopass.Parse(got)
	require.Error(t, err, "the output is beyond Parse's bound, so no pass may parse it")
}

// TestInjectNamedParamsAsCTEAfterExprMacros composes the expression macro
// expander with the injection, the expander first: it parses and validates
// the body while it holds the slot, and the value only enters with the last
// pass.
func TestInjectNamedParamsAsCTEAfterExprMacros(t *testing.T) {
	expander := passes.NewExprMacroExpander()
	require.NoError(t, expander.Register("MY_UDF_EXACT", 2, 2, func(args []string) (string, error) {
		return "hasAny(" + args[0] + ", " + args[1] + ")", nil
	}))
	pipeline := nanopass.Sequence("expand", expander.Pass(), passes.InjectNamedParamsAsCTE(nil))

	t.Run("small", func(t *testing.T) {
		got, err := pipeline.Run("SET my_set = ['a', 'b'];\nSELECT a FROM t WHERE MY_UDF_EXACT(col, {my_set: Array(String)})")
		require.NoError(t, err)
		assert.Equal(t, "WITH ['a', 'b'] AS my_set SELECT a FROM t WHERE "+
			marked("MY_UDF_EXACT", "hasAny(col, my_set)"), got)
		_, err = nanopass.Parse(got)
		require.NoError(t, err)
	})
	t.Run("value beyond the parser's bound", func(t *testing.T) {
		value := bigStringArray(150_000)
		got, err := pipeline.Run("SET my_set = " + value + ";\nSELECT a FROM t WHERE MY_UDF_EXACT(col, {my_set: Array(String)})")
		require.NoError(t, err)
		want := "WITH " + value + " AS my_set SELECT a FROM t WHERE " + marked("MY_UDF_EXACT", "hasAny(col, my_set)")
		assert.True(t, got == want, "unexpected output (%d bytes), starts %q", len(got), got[:min(len(got), 80)])
	})
}

func TestInjectNamedParamsAsCTEErrorsAndLookupParam(t *testing.T) {
	t.Run("WITH RECURSIVE takes the definitions", func(t *testing.T) {
		got, err := passes.InjectNamedParamsAsCTE(nil).Run("SET n = 5;\nWITH RECURSIVE r AS (SELECT {n: UInt8} UNION ALL SELECT 1 FROM r) SELECT * FROM r")
		require.NoError(t, err)
		assert.Equal(t, "WITH RECURSIVE 5 AS n, r AS (SELECT n UNION ALL SELECT 1 FROM r) SELECT * FROM r", got)
	})

	t.Run("cast mode conflicting slot types rejected", func(t *testing.T) {
		_, err := passes.InjectNamedParamsAsCastCTE(nil).Run("SET x = 1;\nSELECT {x: UInt8}, {x: Int64}")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "conflicting parameter slot types")
	})

	t.Run("LookupParam prefers bare key then param_ prefix", func(t *testing.T) {
		e := grammarenv.NewEnvironment()
		e.Params["param_foo"] = grammarenv.Param{Name: "param_foo", Raw: "'prefixed'"}
		p, k, ok := e.LookupParam("foo")
		require.True(t, ok)
		assert.Equal(t, "param_foo", k)
		assert.Equal(t, "'prefixed'", p.Raw)

		e.Params["foo"] = grammarenv.Param{Name: "foo", Raw: "'bare'"}
		p, k, ok = e.LookupParam("foo")
		require.True(t, ok)
		assert.Equal(t, "foo", k)
		assert.Equal(t, "'bare'", p.Raw)

		// Empty Raw is not considered bound.
		e.Params["empty"] = grammarenv.Param{Name: "empty", Type: "String"}
		_, _, ok = e.LookupParam("empty")
		assert.False(t, ok)
	})
}

// TestInjectNamedParamsRefusesColumnOfTheSameName: the definition would be
// read in the column's place, so `path = {path: String}` would hold for every
// row.
func TestInjectNamedParamsRefusesColumnOfTheSameName(t *testing.T) {
	for _, sql := range []string{
		"SET path = 'a';\nSELECT size FROM files WHERE path = {path: String}",
		"SET param_path = 'a';\nSELECT size FROM files WHERE \"path\" = {path: String}",
		"SET path = 'a';\nSELECT {path: String} FROM (SELECT size FROM files ORDER BY path)",
		"SET path = ['a'];\nSELECT has({path: Array(String)}, 'a'), 'b' IN path",
	} {
		for _, pass := range []nanopass.Pass{passes.InjectNamedParamsAsCTE(nil), passes.InjectNamedParamsAsCastCTE(nil, "other")} {
			_, err := pass.Run(sql)
			assert.ErrorContains(t, err, "a column is written by the parameter's name", sql)
		}
	}

	t.Run("a parameter that is not injected is not refused", func(t *testing.T) {
		const sql = "SET path = 'a';\nSELECT size FROM files WHERE path = {path: String}"
		got, err := passes.InjectNamedParamsAsCTE(func(grammarenv.Param) bool { return false }).Run(sql)
		require.NoError(t, err)
		assert.Equal(t, sql, got)
	})
}
