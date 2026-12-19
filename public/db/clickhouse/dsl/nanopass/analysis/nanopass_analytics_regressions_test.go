package analysis

import (
	"testing"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnalysisRegressions(t *testing.T) {
	t.Run("nil parse result does not panic", func(t *testing.T) {
		assert.Nil(t, ExtractTables(nil))
		assert.Nil(t, ExtractColumns(nil))
		assert.Nil(t, ExtractFunctions(nil))
		_, err := ExtractPassthroughTables(nil, "")
		require.Error(t, err)
	})

	t.Run("ExtractTables excludes qualified star prefix", func(t *testing.T) {
		pr, err := nanopass.Parse(`SELECT m.* FROM messages AS m`)
		require.NoError(t, err)
		assert.Equal(t, []TableRef{{Table: "messages"}}, ExtractTables(pr))
	})

	t.Run("ExtractFunctions includes scalar calls in table-function args", func(t *testing.T) {
		pr, err := nanopass.Parse(`SELECT * FROM values('a DateTime', now())`)
		require.NoError(t, err)
		assert.Equal(t, []FunctionRef{{Name: "now"}}, ExtractFunctions(pr))

		pr2, err := nanopass.Parse(`SELECT * FROM numbers(toUInt64(10))`)
		require.NoError(t, err)
		assert.Equal(t, []FunctionRef{{Name: "toUInt64"}}, ExtractFunctions(pr2))
	})

	t.Run("ExtractPassthroughTables rejects INSERT, WITH FILL, CTE columnAliases, and booleans", func(t *testing.T) {
		for _, sql := range []string{
			`INSERT INTO dst SELECT * FROM t1 UNION DISTINCT SELECT * FROM t2`,
			`SELECT a, b FROM t ORDER BY a WITH FILL STEP 1 INTERPOLATE (b AS b + 1)`,
			`WITH c(x) AS (SELECT a FROM t) SELECT * FROM c`,
			`SELECT true FROM t`,
		} {
			pr, err := nanopass.Parse(sql)
			require.NoError(t, err, sql)
			refs, err := ExtractPassthroughTables(pr, "")
			require.NoError(t, err, sql)
			assert.Empty(t, refs, sql)
		}
	})

	t.Run("ClassifyQueryStratum handles WITH FILL, CTE columnAliases, subqueries, and double star", func(t *testing.T) {
		for _, tc := range []struct {
			sql  string
			want QueryStratumE
		}{
			{`SELECT a, b FROM t ORDER BY a WITH FILL STEP 1`, QueryStratumDerive},
			{`WITH c(x) AS (SELECT a FROM t) SELECT * FROM c`, QueryStratumDerive},
			{`SELECT true FROM t`, QueryStratumDerive},
			{`SELECT *, * FROM t`, QueryStratumRestrict},
			{`SELECT * FROM t LIMIT (SELECT count() FROM u JOIN v ON u.k = v.k)`, QueryStratumDerive},
		} {
			pr, err := nanopass.Parse(tc.sql)
			require.NoError(t, err, tc.sql)
			got, err := ClassifyQueryStratum(pr, "")
			require.NoError(t, err, tc.sql)
			assert.Equal(t, tc.want, got, tc.sql)
		}
	})

	t.Run("StatementShape preserves tuple accesses and folds negative lists", func(t *testing.T) {
		assert.NotEqual(t, StatementShape(`SELECT x.1 FROM t`), StatementShape(`SELECT x.1.2 FROM t`))
		assert.Equal(t, StatementShape(`SELECT a FROM t WHERE x IN (-1, -2)`), StatementShape(`SELECT a FROM t WHERE x IN (-10, -20, -30)`))
	})

	t.Run("Classify introspection handles semicolons, optimize option, into column, and truncated DESCRIBE", func(t *testing.T) {
		c1 := Classify(`EXPLAIN SELECT 1;`, "")
		assert.True(t, c1.Introspects)
		assert.Equal(t, QuerySecurityRead, c1.Security)

		c2 := Classify(`EXPLAIN PLAN optimize = 1 SELECT * FROM t`, "")
		assert.True(t, c2.Introspects)
		assert.Equal(t, QuerySecurityRead, c2.Security)

		c3 := Classify(`EXPLAIN SELECT into FROM t`, "")
		assert.True(t, c3.Introspects)
		assert.Equal(t, QuerySecurityRead, c3.Security)

		c4 := Classify(`DESCRIBE TABLE`, "")
		assert.False(t, c4.Introspects)
		assert.Equal(t, QuerySecurityMutating, c4.Security)
	})

	t.Run("SplitStatements drops trailing comments and handles ClickHouse comments and heredocs", func(t *testing.T) {
		assert.Equal(t, []string{"SELECT 1"}, SplitStatements("SELECT 1; -- done"))
		assert.Empty(t, SplitStatements("-- only a comment"))
		assert.Equal(t, []string{"SELECT /* /* */ ; */ 1"}, SplitStatements("SELECT /* /* */ ; */ 1"))
		assert.Equal(t, []string{"SELECT 1 # a;b", "SELECT 2"}, SplitStatements("SELECT 1 # a;b\n; SELECT 2"))
		assert.Equal(t, []string{"SELECT 1 #x", "SELECT 2"}, SplitStatements("SELECT 1 #x; SELECT 2"))
		assert.Equal(t, []string{"SELECT $$a;b$$"}, SplitStatements("SELECT $$a;b$$"))
		assert.Equal(t, []string{"SELECT a$b$c FROM t", "SELECT 2"}, SplitStatements("SELECT a$b$c FROM t; SELECT 2"))
		assert.Equal(t, []string{"SELECT 1 AS x$y$", "DROP TABLE t", "SELECT 1 AS z$y$"}, SplitStatements("SELECT 1 AS x$y$; DROP TABLE t; SELECT 1 AS z$y$"))
		assert.Equal(t, []string{"SELECT $x$", "DROP TABLE t"}, SplitStatements("SELECT $x$; DROP TABLE t"))
	})
}
