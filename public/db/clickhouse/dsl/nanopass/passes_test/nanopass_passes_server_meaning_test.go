package passes_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
)

// meaningCases are statements whose rewrite once read differently to the
// server. Each is checked twice: its text here, and, where a server is
// configured, its rows before and after.
var meaningCases = []struct {
	name, sql, canonical string
}{
	{"not_is_the_operator", "SELECT number FROM numbers(4) WHERE NOT (number) = 1",
		`SELECT "number" FROM "numbers"(4) WHERE NOT ("number") = 1`},
	{"not_in_lower_case_too", "SELECT number FROM numbers(4) WHERE not(number) > 1",
		`SELECT "number" FROM "numbers"(4) WHERE NOT("number") > 1`},
	{"not_before_in", "SELECT number FROM numbers(4) WHERE NOT (number) IN (1, 2)",
		`SELECT "number" FROM "numbers"(4) WHERE NOT ("number") IN "tuple"(1, 2)`},
	{"not_before_between", "SELECT number FROM numbers(4) WHERE NOT (number) BETWEEN 1 AND 2",
		`SELECT "number" FROM "numbers"(4) WHERE NOT ("number") BETWEEN 1 AND 2`},
	{"not_quoted_is_a_call", "SELECT `not`(1) = 5", `SELECT "not"(1) = 5`},
	{"not_after_as_is_a_name", "SELECT 1 AS not", `SELECT 1 AS "not"`},
	{"in_with_a_tuple_column", "SELECT t IN (1, 2) FROM (SELECT (1, 2) AS t)",
		`SELECT "t" IN "tuple"(1, 2) FROM (SELECT "tuple"(1, 2) AS "t")`},
	{"date_add_unit", "SELECT dateAdd(DAY, 1, toDate('2024-01-31'))",
		`SELECT "plus"("toDate"('2024-01-31'), "toIntervalDay"(1))`},
	{"date_sub_short_unit", "SELECT DATE_SUB(mm, 2, toDate('2024-01-31'))",
		`SELECT "minus"("toDate"('2024-01-31'), "toIntervalMonth"(2))`},
	{"date_diff_unit", "SELECT date_diff(WEEK, toDate('2024-01-01'), toDate('2024-03-01'), 'UTC')",
		`SELECT "dateDiff"('week', "toDate"('2024-01-01'), "toDate"('2024-03-01'), 'UTC')`},
	{"date_diff_string_unit", "SELECT dateDiff('day', toDate('2024-01-01'), toDate('2024-03-01'))",
		`SELECT "dateDiff"('day', "toDate"('2024-01-01'), "toDate"('2024-03-01'))`},
	{"cast_of_a_number_text", "SELECT 1e3::String, 1.50::String, -1.50::String, 7::String",
		`SELECT CAST('1e3', 'String'), CAST('1.50', 'String'), CAST('-1.50', 'String'), CAST(7, 'String')`},
	{"cast_of_a_number", "SELECT CAST(1e3 AS String), (1.50)::String, (-1)::UInt8",
		`SELECT CAST(1e3, 'String'), CAST((1.50), 'String'), CAST((-1), 'UInt8')`},
	{"booleans_in_a_values_row", "SELECT b FROM values('a UInt8, b Bool', (1, true), (2, false))",
		`SELECT "b" FROM "values"('a UInt8, b Bool', "tuple"(1, true), "tuple"(2, false))`},
	{"boolean_as_a_table_argument", "SELECT b FROM values('b Bool', true, false)",
		`SELECT "b" FROM "values"('b Bool', true, false)`},
	{"set_in_the_body", "SET param_arr = [1, 2, 3]; SELECT 1", `SET param_arr = [1, 2, 3]; SELECT 1`},
}

func sameCanonicalText(a string) string {
	a = strings.ReplaceAll(a, "CAST", "cast")
	return strings.NewReplacer(`"cast"`, "cast", `"tuple"`, "tuple").Replace(a)
}

func TestCanonicalizeFullKeepsTheMeaning(t *testing.T) {
	for _, tc := range meaningCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := passes.CanonicalizeFull(100).Run(tc.sql)
			require.NoError(t, err)
			assert.Equal(t, sameCanonicalText(tc.canonical), sameCanonicalText(got))
			_, err = nanopass.ParseCanonical(got)
			assert.NoError(t, err)
			again, err := passes.CanonicalizeFull(100).Run(got)
			require.NoError(t, err)
			assert.Equal(t, got, again)
		})
	}
}

func TestCanonicalizeFullRefusesDistinctOn(t *testing.T) {
	_, err := passes.CanonicalizeFull(100).Run("SELECT DISTINCT ON (a) a, b FROM t")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "LIMIT 1 BY")
	_, err = passes.CanonicalizeFull(100).Run("SELECT DISTINCT `on`(a) FROM t")
	assert.NoError(t, err)
}

func TestRemoveRedundantParensKeepsWhatTheServerNeeds(t *testing.T) {
	for _, sql := range []string{
		"SELECT a FROM t WHERE (.5 < a)",
		"SELECT (.5 + a) AS q FROM t",
		"SELECT (-1)::UInt8",
		"SELECT (1.50)::String",
	} {
		got, err := passes.RemoveRedundantParens.Run(sql)
		require.NoError(t, err)
		assert.Equal(t, sql, got)
	}
	got, err := passes.RemoveRedundantParens.Run("SELECT (a)::UInt8, (5)::UInt8 FROM t")
	require.NoError(t, err)
	assert.Equal(t, "SELECT a::UInt8, 5::UInt8 FROM t", got)
}

func TestExtractLiteralsLeavesWhatASetCannotCarry(t *testing.T) {
	for _, sql := range []string{
		"SELECT 18446744073709551616",
		"SELECT a FROM t WHERE a IN (18446744073709551616, 1)",
		"SELECT a, b FROM t ORDER BY (2)",
		"SELECT a, count() FROM t GROUP BY ((1))",
	} {
		config := passes.NewExtractLiteralsConfig(1)
		config.SetMinINListSize(2)
		got, err := passes.ExtractLiterals(config).Run(sql)
		require.NoError(t, err)
		assert.NotContains(t, got, "Int128", sql)
		if strings.Contains(sql, " BY ") {
			assert.Equal(t, sql, got)
		}
	}
}

func TestWriteSettingsRefusesAnArmOfItsOwn(t *testing.T) {
	set := func(m map[string]any) error { m["max_threads"] = int64(1); return nil }
	for _, sql := range []string{"SELECT 1 UNION ALL (SELECT 2)", "(SELECT 1) UNION ALL (SELECT 2)", "SELECT 1 UNION ALL (SELECT 2 UNION ALL SELECT 3)"} {
		_, err := passes.ModifySettings(set).Run(sql)
		assert.Error(t, err, sql)
	}
	for _, sql := range []string{"(SELECT 1)", "SELECT 1 UNION ALL SELECT 2", "(SELECT 1) UNION ALL SELECT 2"} {
		got, err := passes.ModifySettings(set).Run(sql)
		require.NoError(t, err, sql)
		assert.Contains(t, got, "SETTINGS max_threads = 1")
	}
}
