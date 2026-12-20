package analysis

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// What the server reads as a table here was checked against
// clickhouse-local 26.11, with a table t beside each declaration.
func TestInOperandTables(t *testing.T) {
	bare := []TableRef{{Table: "t"}}
	for sql, want := range map[string][]TableRef{
		"SELECT 7 IN t":                                              bare,
		"SELECT 7 NOT IN t":                                          bare,
		"SELECT 7 GLOBAL NOT IN t":                                   bare,
		"SELECT 7 IN ((t))":                                          bare,
		"SELECT 7 IN t AS z":                                         bare,
		"SELECT in(7, t)":                                            bare,
		"SELECT nullIn(7, t), globalNotIn(7, t)":                     {{Table: "t"}, {Table: "t"}},
		"SELECT 7 IN db.t":                                           {{Database: "db", Table: "t"}},
		"SELECT * FROM numbers(in(7, t))":                            bare,
		"SELECT arrayMap(z -> z IN t, [7])":                          bare,
		"SELECT 7 IN `/etc/hostname`":                                {{Table: "/etc/hostname"}},
		"SELECT 7 IN t FROM (SELECT [1] AS t)":                       bare, // a column, for all the text says
		"SELECT 7 IN (SELECT (1, 2) AS t), 7 IN t":                   bare, // the alias is the subquery's own
		"SELECT 7 IN (WITH t AS (SELECT 1) SELECT * FROM t), 7 IN t": bare,
		"WITH (1, 2) AS t SELECT 7 IN t":                             nil,
		"WITH t AS (SELECT 1) SELECT 7 IN t":                         nil,
		"WITH t AS (SELECT 1) SELECT 1 IN (SELECT 7 IN t)":           nil,
		"SELECT (1, 2) AS t, 7 IN t":                                 nil,
		"SELECT arrayMap(t -> 7 IN t, [[7]])":                        nil,
		"SELECT 7 IN (1, 2), 7 IN [1], 7 IN (SELECT 1)":              nil,
		"SELECT x = t":                                               nil,
	} {
		pr, err := nanopass.Parse(sql)
		require.NoError(t, err, sql)
		assert.Equal(t, want, InOperandTables(pr), sql)
	}
}

func TestTableFunctionsReadingNamed(t *testing.T) {
	pr, err := nanopass.Parse("SELECT * FROM numbers(3), loop(t), view(SELECT * FROM merge('x')), unheardOf(1), values('a Int8', plus(1, 2))")
	require.NoError(t, err)
	assert.Equal(t, []string{"loop", "merge", "unheardOf"}, TableFunctionsReadingNamed(pr))
}
