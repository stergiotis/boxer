package passes_test

import (
	"errors"
	"testing"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRemoveRedundantParensPrecedenceAndFusionRegressions(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		expected string
	}{
		// Concat (||) vs +/-: Grammar1 places || and +/- at the same precedence
		// while ClickHouse binds +/- tighter than ||, so parens across the
		// boundary must stay on both sides.
		{"concat_rhs_add", "SELECT a || (b + c) FROM t", "SELECT a || (b + c) FROM t"},
		{"concat_lhs_add", "SELECT (a + b) || c FROM t", "SELECT (a + b) || c FROM t"},
		{"add_lhs_concat", "SELECT (a || b) + c FROM t", "SELECT (a || b) + c FROM t"},
		{"add_rhs_concat", "SELECT a + (b || c) FROM t", "SELECT a + (b || c) FROM t"},
		{"concat_str_add", "SELECT 'a' || ('b' + 1) FROM t", "SELECT 'a' || ('b' + 1) FROM t"},

		// Digit + '.' fusion must not produce float literal `1.1`.
		{"tuple_access_digit_dot", "SELECT (1).1 FROM t", "SELECT 1 .1 FROM t"},

		// Alias, comparison, negate, and adjacent-token fusion cases.
		{"alias_lhs_add", "SELECT (a AS b) + 1 FROM t", "SELECT (a AS b) + 1 FROM t"},
		{"alias_rhs_add", "SELECT 1 + (a AS b) FROM t", "SELECT 1 + (a AS b) FROM t"},
		{"alias_negate", "SELECT -(a AS b) FROM t", "SELECT -(a AS b) FROM t"},
		{"add_under_alias", "SELECT (a + b) AS c FROM t", "SELECT a + b AS c FROM t"},
		{"cmp_non_assoc_lhs", "SELECT (a = b) = c FROM t", "SELECT (a = b) = c FROM t"},
		{"cmp_non_assoc_rhs", "SELECT a = (b = c) FROM t", "SELECT a = (b = c) FROM t"},
		{"double_paren_add", "SELECT ((a + b)) + c FROM t", "SELECT a + b + c FROM t"},
		{"double_paren_negate_lhs", "SELECT ((-a)) + b FROM t", "SELECT -a + b FROM t"},
		{"tight_select_from", "SELECT(a)FROM t", "SELECT a FROM t"},
		{"div_comment_no_fuse", "SELECT 1/(/* c */ 2) FROM t", "SELECT 1/ /* c */ 2 FROM t"},
		{"adjacent_quoted_idents", `SELECT ("a")"b" FROM t`, `SELECT "a" "b" FROM t`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := passes.RemoveRedundantParens.Run(tc.input)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, got)
			_, err = nanopass.Parse(got)
			require.NoError(t, err, "output must re-parse: %s", got)
		})
	}
}

func TestExpandColumnsExceptUsingAndQualifiersRegressions(t *testing.T) {
	schema := passes.NewStaticSchemaProvider(map[string][]string{
		"a":     {"id", "x", "from"},
		"b":     {"id", "y"},
		"c":     {"id", "z"},
		"db1.a": {"id", "x"},
		"db2.a": {"id", "y"},
		"kw":    {"from", "x"},
		"kw2":   {"from", "y"},
	})

	cases := []struct {
		name      string
		defaultDB string
		input     string
		expected  string
	}{
		{
			name:     "except_applies_only_to_preceding_matcher",
			input:    "SELECT a.*, b.* EXCEPT id FROM a JOIN b ON a.id = b.id",
			expected: "SELECT a.id, a.x, a.from, b.y FROM a JOIN b ON a.id = b.id",
		},
		{
			name:     "except_applies_only_to_preceding_columns_not_earlier_star",
			input:    "SELECT *, COLUMNS('^(id|x)$') EXCEPT id FROM a",
			expected: "SELECT a.id, a.x, a.from, a.x FROM a",
		},
		{
			// ClickHouse excludes id and selects x beside the rest.
			name:     "except_without_parentheses_is_one_name",
			input:    "SELECT * EXCEPT id, x FROM a",
			expected: "SELECT * EXCEPT id, x FROM a",
		},
		{
			name:     "except_after_non_matcher_declines",
			input:    "SELECT *, a.x EXCEPT id FROM a",
			expected: "SELECT *, a.x EXCEPT id FROM a",
		},
		{
			name:     "full_join_using_emits_bare_column",
			input:    "SELECT * FROM a FULL JOIN b USING (id)",
			expected: `SELECT "id", a.x, a.from, b.y FROM a FULL JOIN b USING (id)`,
		},
		{
			name:     "right_join_using_reserved_keyword_quoted_bare",
			input:    `SELECT * FROM kw RIGHT JOIN kw2 USING ("from")`,
			expected: `SELECT "from", kw.x, kw2.y FROM kw RIGHT JOIN kw2 USING ("from")`,
		},
		{
			name:     "using_dedup_scoped_to_using_join_keeps_later_on_join_col",
			input:    "SELECT * FROM a JOIN b USING (id) JOIN c ON a.id = c.id",
			expected: `SELECT "id", a.x, a.from, b.y, c.id, c.z FROM a JOIN b USING (id) JOIN c ON a.id = c.id`,
		},
		{
			name:      "same_table_name_across_dbs_qualifies_unqualified_with_default_db",
			defaultDB: "db1",
			input:     "SELECT * FROM a JOIN db2.a ON 1",
			expected:  "SELECT db1.a.id, db1.a.x, db2.a.id, db2.a.y FROM a JOIN db2.a ON 1",
		},
		{
			name:     "db_qualified_star_preserved",
			input:    "SELECT db2.a.* FROM db2.a",
			expected: "SELECT db2.a.id, db2.a.y FROM db2.a",
		},
		{
			name:     "count_star_window_untouched",
			input:    "SELECT count(*) OVER () FROM a",
			expected: "SELECT count(*) OVER () FROM a",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := passes.ExpandColumns(schema, tc.defaultDB).Run(tc.input)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, got)
			_, err = nanopass.Parse(got)
			require.NoError(t, err, "output must re-parse: %s", got)
		})
	}
}

func TestCanonicalizeConstructorsINHomogeneityRegressions(t *testing.T) {
	p := passes.CanonicalizeConstructors(passes.ConstructorFormFunction)
	cases := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "non_literal_plus_string_stays_tuple",
			input:    "SELECT * FROM t WHERE d IN (toDate('2020-01-01'), '2020-01-02')",
			expected: "SELECT * FROM t WHERE d IN tuple(toDate('2020-01-01'), '2020-01-02')",
		},
		{
			name:     "uint64_max_plus_negative_stays_tuple",
			input:    "SELECT * FROM t WHERE x IN (18446744073709551615, -1)",
			expected: "SELECT * FROM t WHERE x IN tuple(18446744073709551615, -1)",
		},
		{
			name:     "signed_and_small_unsigned",
			input:    "SELECT * FROM t WHERE x IN (1, -2, 3)",
			expected: "SELECT * FROM t WHERE x IN tuple(1, -2, 3)",
		},
		{
			name:     "tuple_lhs_stays_tuple",
			input:    "SELECT * FROM t WHERE (a, b) IN ((1, 2), (3, 4))",
			expected: "SELECT * FROM t WHERE tuple(a, b) IN tuple(tuple(1, 2), tuple(3, 4))",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := nanopass.FixedPoint(p, 10).Run(tc.input)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, got)
		})
	}
}

func TestPhase6And8TargetedRegressions(t *testing.T) {
	t.Run("cross_join_no_fusion", func(t *testing.T) {
		got, err := passes.CanonicalizeJoin.Run("SELECT * FROM a,b")
		require.NoError(t, err)
		assert.Equal(t, "SELECT * FROM a CROSS JOIN b", got)
	})

	t.Run("multiIf_quoting_and_guards", func(t *testing.T) {
		got, err := passes.CanonicalizeMultiIf.Run("SELECT `multiIf`(a, 1, 2) FROM t")
		require.NoError(t, err)
		assert.Equal(t, `SELECT "if"(a, 1, 2) FROM t`, got)

		for _, untouched := range []string{
			"SELECT multiIf(DISTINCT a, 1, 2) FROM t",
			"SELECT multiIf(1)(a, 1, 2) FROM t",
			"SELECT multiIf(a, 1, b, 2, 3) FROM t",
		} {
			out, err := passes.CanonicalizeMultiIf.Run(untouched)
			require.NoError(t, err)
			assert.Equal(t, untouched, out)
		}
	})

	t.Run("keyword_case_format_null_and_group_by_all", func(t *testing.T) {
		got, err := passes.CanonicalizeKeywordCase.Run("select a, count() from t group by all format Null")
		require.NoError(t, err)
		assert.Equal(t, "SELECT a, count() FROM t GROUP BY ALL FORMAT Null", got)

		got2, err := passes.CanonicalizeKeywordCase.Run("select 1 format null")
		require.NoError(t, err)
		assert.Equal(t, "SELECT 1 FORMAT null", got2)
	})

	t.Run("set_format_insert_error_and_comment_placement", func(t *testing.T) {
		_, err := passes.SetFormat("JSONEachRow").Run("INSERT INTO t VALUES (1)")
		require.Error(t, err)

		_, err = passes.SetFormat("Bad Format!").Run("SELECT 1")
		require.Error(t, err)

		got, err := passes.SetFormat("JSONEachRow").Run("SELECT 1 -- trailing")
		require.NoError(t, err)
		assert.Equal(t, "SELECT 1 FORMAT JSONEachRow -- trailing", got)

		got2, err := passes.SetFormat("JSONEachRow").Run("SELECT 1;")
		require.NoError(t, err)
		assert.Equal(t, "SELECT 1 FORMAT JSONEachRow;", got2)
	})

	t.Run("settings_quoted_key_and_union_trailing", func(t *testing.T) {
		settings, err := passes.ReadSettings(`SELECT 1 SETTINGS "limit" = "array"(1, 2)`)
		require.NoError(t, err)
		assert.Equal(t, []uint64{1, 2}, settings["limit"])

		unionSettings, err := passes.ReadSettings("SELECT 1 UNION ALL SELECT 2 SETTINGS k = 1")
		require.NoError(t, err)
		assert.Equal(t, uint64(1), unionSettings["k"])
	})

	t.Run("qualify_tables_quoting_and_empty_noop", func(t *testing.T) {
		got, err := passes.QualifyTables("default").Run("SELECT a FROM t")
		require.NoError(t, err)
		assert.Equal(t, `SELECT a FROM "default".t`, got)

		got2, err := passes.QualifyTables("").Run("SELECT a FROM t")
		require.NoError(t, err)
		assert.Equal(t, "SELECT a FROM t", got2)

		got3, err := passes.QualifyTables("my db").Run("SELECT a FROM t")
		require.NoError(t, err)
		assert.Equal(t, `SELECT a FROM "my db".t`, got3)
	})

	t.Run("selection_conditions_gates_and_with_collision", func(t *testing.T) {
		schema := passes.NewStaticSchemaProvider(map[string][]string{"u": {"a", "b"}})
		p := passes.ExposeSelectionConditions(passes.ExposeSelectionConditionsConfig{Schema: schema})

		// EXCEPT gate: unchanged.
		qExcept := "SELECT * EXCEPT b FROM u WHERE a = 1 OR b = 2"
		out, err := p.Run(qExcept)
		require.NoError(t, err)
		assert.Equal(t, qExcept, out)

		// WHERE inline alias gate: unchanged.
		qWhereAlias := "SELECT a FROM u WHERE (a = 1 AS flag) OR b = 2"
		out, err = p.Run(qWhereAlias)
		require.NoError(t, err)
		assert.Equal(t, qWhereAlias, out)

		// NOT (a = 1 OR b = 2) stays one condition (De Morgan conjunction).
		out, err = p.Run("SELECT a FROM u WHERE NOT (a = 1 OR b = 2)")
		require.NoError(t, err)
		assert.Equal(t, "SELECT a, (NOT (a = 1 OR b = 2)) AS cond_1 FROM u WHERE cond_1", out)

		// WITH scalar alias collision: accurate error wrapping ErrConditionNameCollision.
		_, err = p.Run("WITH 1 AS cond_1 SELECT a FROM u WHERE a = 1 OR b = 2")
		require.Error(t, err)
		assert.True(t, errors.Is(err, passes.ErrConditionNameCollision))
		assert.Contains(t, err.Error(), "WITH alias")
	})

	t.Run("dynamize_excludes_with_and_projection_aliases", func(t *testing.T) {
		p := passes.WrapColumnsWithDynamic(".*_id$")

		got1, err := p.Run("WITH 1 AS tenant_id SELECT tenant_id, customer_id FROM t")
		require.NoError(t, err)
		assert.Equal(t, "WITH 1 AS tenant_id SELECT tenant_id, COLUMNS('^customer_id$') FROM t", got1)

		got2, err := p.Run("SELECT 1 AS tenant_id, tenant_id, customer_id FROM t")
		require.NoError(t, err)
		assert.Equal(t, "SELECT 1 AS tenant_id, tenant_id, COLUMNS('^customer_id$') FROM t", got2)
	})

	t.Run("column_validation_subquery_concat_and_nested_decode", func(t *testing.T) {
		p := passes.ValidateColumnNames(`^[a-z_]+$`)

		_, err := p.Run("SELECT (SELECT 1) FROM t")
		require.Error(t, err)

		_, err = p.Run("SELECT 'a' || 'b' FROM t")
		require.Error(t, err)

		// Two-part nested identifier `db.t."a b".c` decodes to `a b.c`, not `"a b".c`.
		pNested := passes.ValidateColumnNames(`^a b\.c$`)
		_, err = pNested.Run(`SELECT db.t."a b".c FROM db.t`)
		require.NoError(t, err)
	})
}
