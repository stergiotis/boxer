package sqlcomplete_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlcomplete"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// keywordFill is what completes each keyword into something grammar1 takes,
// for a statement that ends where the keyword was offered.
var keywordFill = map[string]string{
	"SELECT": "SELECT 1", "WITH": "WITH 1 AS x SELECT x",
	"DISTINCT": "DISTINCT a", "CASE": "CASE WHEN 1 THEN 2 END", "NOT": "NOT a", "NULL": "NULL",
	"AS": "AS z", "AND": "AND y", "OR": "OR y", "IN": "IN (1)", "NOT IN": "NOT IN (1)",
	"LIKE": "LIKE 'a'", "NOT LIKE": "NOT LIKE 'a'", "ILIKE": "ILIKE 'a'",
	"BETWEEN": "BETWEEN 1 AND 2", "IS NULL": "IS NULL", "IS NOT NULL": "IS NOT NULL",
	"FROM": "FROM t", "ARRAY JOIN": "ARRAY JOIN arr", "LEFT ARRAY JOIN": "LEFT ARRAY JOIN arr",
	"PREWHERE": "PREWHERE p", "WHERE": "WHERE w", "GROUP BY": "GROUP BY g", "HAVING": "HAVING h",
	"ORDER BY": "ORDER BY o", "LIMIT": "LIMIT 1", "SETTINGS": "SETTINGS max_threads = 1",
	"UNION ALL": "UNION ALL SELECT 1", "UNION DISTINCT": "UNION DISTINCT SELECT 1",
	"EXCEPT": "EXCEPT SELECT 1", "INTERSECT": "INTERSECT SELECT 1", "FORMAT": "FORMAT JSON",
	"JOIN": "JOIN u ON 1", "INNER JOIN": "INNER JOIN u ON 1", "LEFT JOIN": "LEFT JOIN u ON 1",
	"RIGHT JOIN": "RIGHT JOIN u ON 1", "FULL JOIN": "FULL JOIN u ON 1", "CROSS JOIN": "CROSS JOIN u",
	"OUTER JOIN": "OUTER JOIN u ON 1", "SEMI JOIN": "SEMI JOIN u ON 1", "ANTI JOIN": "ANTI JOIN u ON 1",
	"ANY JOIN": "ANY JOIN u ON 1", "ASOF JOIN": "ASOF JOIN u ON 1",
	"FINAL": "FINAL", "SAMPLE": "SAMPLE 0.1", "ON": "ON 1", "USING": "USING (a)",
	"WITH ROLLUP": "WITH ROLLUP", "WITH CUBE": "WITH CUBE", "WITH TOTALS": "WITH TOTALS",
	"ROLLUP": "ROLLUP", "CUBE": "CUBE", "TOTALS": "TOTALS",
	"ASC": "ASC", "DESC": "DESC", "NULLS FIRST": "NULLS FIRST", "NULLS LAST": "NULLS LAST",
	"FIRST": "FIRST", "LAST": "LAST", "WITH FILL": "WITH FILL", "FILL": "FILL",
	"BY": "BY b", "OFFSET": "OFFSET 1", "WITH TIES": "WITH TIES", "TIES": "TIES",
	"WHEN": "WHEN 1 THEN 2", "THEN": "THEN 1", "ELSE": "ELSE 1", "END": "END",
	"ALL": "ALL SELECT 1", "NOT NULL": "NOT NULL",
	"PARTITION BY": "PARTITION BY p", "TO": "TO 9", "STEP": "STEP 1",
	"SECOND": "SECOND", "MINUTE": "MINUTE", "HOUR": "HOUR", "DAY": "DAY", "WEEK": "WEEK",
	"MONTH": "MONTH", "QUARTER": "QUARTER", "YEAR": "YEAR",
}

func keywordsOf(res sqlcomplete.Result) (out []string) {
	for i := range res.Items {
		if res.Items[i].Kind == sqlcomplete.ItemKeyword {
			out = append(out, res.Items[i].Text)
		}
	}
	return
}

// Every keyword the engine offers is one grammar1 takes at that position: it
// is spliced into the statement it was offered for, completed with a filler,
// and parsed (ADR-0432 §SD5). A table entry the grammar does not accept fails
// here rather than in front of a person.
func TestOfferedKeywordsParse(t *testing.T) {
	_, err := nanopass.Parse("SELECT FROM WHERE")
	require.Error(t, err, "the parse must refuse what is not a query, or this test proves nothing")

	e := testEngine(t)
	cases := []struct {
		buf string
		// has and hasNot pin the list where the position has a point to make.
		has    []string
		hasNot []string
		// only says the keywords are the whole answer at this position.
		only bool
		// fill overrides the filler for a keyword; tail closes what the
		// statement leaves open.
		fill map[string]string
		tail string
	}{
		{buf: `|`, has: []string{"SELECT", "WITH"}, only: true},
		{buf: `SEL|`, has: []string{"SELECT"}, only: true},
		{buf: `SELECT |`, has: []string{"DISTINCT", "CASE"}},
		{buf: `SELECT DISTINCT |`, has: []string{"CASE"}, hasNot: []string{"DISTINCT"}},
		{buf: `SELECT a |`, has: []string{"AS", "FROM", "AND", "WHERE", "UNION ALL", "FORMAT"}, hasNot: []string{"PREWHERE", "ON"}, only: true},
		{buf: `SELECT a FR|`, has: []string{"FROM"}, only: true},
		{buf: `SELECT a, |`, has: []string{"CASE"}, hasNot: []string{"DISTINCT"}},
		{buf: `SELECT a AS b |`, has: []string{"FROM"}, hasNot: []string{"AS", "AND"}, only: true},
		{buf: `SELECT a b |`, has: []string{"FROM"}, hasNot: []string{"AS", "AND"}, only: true},
		{buf: `SELECT * |`, has: []string{"FROM"}, hasNot: []string{"AS", "AND"}, only: true},
		{buf: `SELECT t.* |`, has: []string{"FROM"}, hasNot: []string{"AS", "AND"}, only: true},
		{buf: `SELECT a * |`, has: []string{"CASE"}},
		{buf: `SELECT count(*) |`, has: []string{"AS", "FROM"}, only: true},
		{buf: `SELECT left(s, 2) |`, has: []string{"AS", "FROM"}, hasNot: []string{"JOIN"}, only: true},
		{buf: `SELECT a | FROM t`, has: []string{"AS", "AND"}, hasNot: []string{"FROM", "WHERE", "FORMAT", "UNION ALL"}, only: true},
		{buf: `SELECT a FROM t |`, has: []string{"AS", "FINAL", "JOIN", "LEFT JOIN", "WHERE", "PREWHERE", "GROUP BY", "ORDER BY", "LIMIT"}, hasNot: []string{"AND", "ON", "FROM"}, only: true},
		{buf: `SELECT a FROM t AS x |`, has: []string{"FINAL", "JOIN", "WHERE"}, hasNot: []string{"AS"}, only: true},
		{buf: `SELECT a FROM t FINAL |`, has: []string{"WHERE", "SAMPLE"}, hasNot: []string{"AS", "FINAL"}, only: true},
		{buf: `SELECT a FROM db.t |`, has: []string{"WHERE", "AS"}, only: true},
		{buf: `SELECT a FROM t | ORDER BY a`, has: []string{"WHERE", "GROUP BY", "HAVING"}, hasNot: []string{"ORDER BY", "LIMIT", "FORMAT", "UNION ALL"}, only: true},
		{buf: `SELECT a FROM t | WHERE a = 1`, has: []string{"JOIN", "PREWHERE"}, hasNot: []string{"WHERE", "GROUP BY"}, only: true},
		{buf: `SELECT a FROM t LEFT |`, has: []string{"JOIN", "OUTER JOIN", "ARRAY JOIN"}, only: true,
			fill: map[string]string{"ARRAY JOIN": "ARRAY JOIN arr"}},
		{buf: `SELECT a FROM t JOIN u |`, has: []string{"ON", "USING", "AS"}, hasNot: []string{"WHERE", "JOIN"}, only: true,
			fill: map[string]string{"AS": "AS z ON 1", "FINAL": "FINAL ON 1", "SAMPLE": "SAMPLE 0.1 ON 1"}},
		{buf: `SELECT a FROM t JOIN u ON t.a = u.a |`, has: []string{"AND", "WHERE", "LEFT JOIN"}, hasNot: []string{"ON", "AS", "FINAL"}, only: true},
		{buf: `SELECT a FROM t JOIN u USING (a) |`, has: []string{"WHERE", "JOIN"}, hasNot: []string{"AND", "ON"}, only: true},
		{buf: `SELECT a FROM (SELECT b FROM t |)`, has: []string{"WHERE", "UNION ALL"}, hasNot: []string{"FORMAT"}, only: true},
		{buf: `SELECT a FROM (|)`, has: []string{"SELECT"}, only: true},
		{buf: `SELECT a FROM t WHERE a IN (|)`, has: []string{"SELECT", "NULL"}},
		{buf: `SELECT (|)`, has: []string{"SELECT", "CASE"}},
		{buf: `SELECT a FROM t WHERE |`, has: []string{"NOT", "CASE"}, hasNot: []string{"DISTINCT"}},
		{buf: `SELECT a FROM t WHERE a |`, has: []string{"AND", "IN", "IS NULL", "GROUP BY", "ORDER BY"}, hasNot: []string{"WHERE", "PREWHERE", "AS", "JOIN"}, only: true},
		{buf: `SELECT a FROM t WHERE a IS |`, has: []string{"NULL", "NOT NULL"}, only: true},
		{buf: `SELECT a FROM t WHERE a IS NOT |`, has: []string{"NULL"}, only: true},
		{buf: `SELECT a FROM t WHERE a NOT |`, has: []string{"IN", "LIKE", "BETWEEN"}, only: true},
		{buf: `SELECT a FROM t WHERE a = 1 AND |`, has: []string{"NOT"}},
		{buf: `SELECT a FROM t WHERE f(a |)`, has: []string{"AND"}, hasNot: []string{"GROUP BY", "AS"}, only: true},
		{buf: `SELECT a FROM t WHERE (a |)`, has: []string{"AND"}, hasNot: []string{"GROUP BY"}, only: true},
		{buf: `SELECT a FROM t GROUP |`, has: []string{"BY"}, only: true},
		{buf: `SELECT a FROM t GROUP BY a |`, has: []string{"WITH ROLLUP", "WITH TOTALS", "HAVING", "ORDER BY"}, hasNot: []string{"WHERE", "GROUP BY"}, only: true},
		{buf: `SELECT a FROM t GROUP BY a WITH |`, has: []string{"ROLLUP", "CUBE", "TOTALS"}, only: true},
		{buf: `SELECT a FROM t GROUP BY a WITH ROLLUP |`, has: []string{"WITH TOTALS", "HAVING"}, hasNot: []string{"WITH ROLLUP", "AND"}, only: true},
		{buf: `SELECT a FROM t GROUP BY a HAVING a > 1 |`, has: []string{"AND", "ORDER BY"}, hasNot: []string{"HAVING"}, only: true},
		{buf: `SELECT a FROM t ORDER |`, has: []string{"BY"}, only: true},
		{buf: `SELECT a FROM t ORDER BY a |`, has: []string{"ASC", "DESC", "NULLS FIRST", "LIMIT"}, hasNot: []string{"ORDER BY", "GROUP BY"}, only: true},
		{buf: `SELECT a FROM t ORDER BY a DESC |`, has: []string{"NULLS LAST", "LIMIT"}, hasNot: []string{"ASC", "DESC", "AND"}, only: true},
		{buf: `SELECT a FROM t ORDER BY a NULLS |`, has: []string{"FIRST", "LAST"}, only: true},
		{buf: `SELECT a FROM t ORDER BY a, |`, has: []string{"CASE"}},
		{buf: `SELECT a FROM t LIMIT 10 |`, has: []string{"OFFSET", "BY", "WITH TIES", "SETTINGS", "FORMAT"}, hasNot: []string{"LIMIT", "ORDER BY"}, only: true},
		{buf: `SELECT a FROM t LIMIT 1 BY a |`, has: []string{"LIMIT", "AND"}, hasNot: []string{"BY", "ORDER BY"}, only: true},
		{buf: `SELECT a FROM t LIMIT 1 BY a LIMIT 5 |`, has: []string{"OFFSET", "SETTINGS"}, hasNot: []string{"BY", "LIMIT"}, only: true},
		{buf: `SELECT a FROM t SETTINGS max_threads = 1 |`, has: []string{"FORMAT", "UNION ALL"}, hasNot: []string{"LIMIT"}, only: true},
		{buf: `SELECT a FROM t UNION |`, has: []string{"ALL", "DISTINCT", "SELECT"}, only: true,
			fill: map[string]string{"DISTINCT": "DISTINCT SELECT 1"}},
		{buf: `SELECT a FROM t UNION ALL |`, has: []string{"SELECT"}, only: true},
		{buf: `SELECT a FROM t UNION ALL SELECT b |`, has: []string{"FROM", "AS"}, only: true},
		{buf: `SELECT CASE |`, has: []string{"CASE", "NOT"}, tail: " WHEN 1 THEN 2 END",
			fill: map[string]string{"CASE": "CASE WHEN 1 THEN 2 END", "NOT": "NOT a", "NULL": "NULL"}},
		{buf: `SELECT CASE x |`, has: []string{"WHEN"}, only: true, tail: " END"},
		{buf: `SELECT CASE WHEN a |`, has: []string{"THEN", "AND"}, hasNot: []string{"FROM", "END"}, only: true, tail: " END",
			fill: map[string]string{"AND": "AND y THEN 1", "OR": "OR y THEN 1", "IN": "IN (1) THEN 1", "NOT IN": "NOT IN (1) THEN 1",
				"LIKE": "LIKE 'a' THEN 1", "NOT LIKE": "NOT LIKE 'a' THEN 1", "ILIKE": "ILIKE 'a' THEN 1",
				"BETWEEN": "BETWEEN 1 AND 2 THEN 1", "IS NULL": "IS NULL THEN 1", "IS NOT NULL": "IS NOT NULL THEN 1"}},
		{buf: `SELECT CASE WHEN a THEN 1 |`, has: []string{"WHEN", "ELSE", "END"}, hasNot: []string{"FROM", "THEN"}, only: true,
			fill: map[string]string{"END": "", "ELSE": "ELSE 1", "WHEN": "WHEN 1 THEN 2"}, tail: " END"},
		{buf: `SELECT CASE WHEN a THEN 1 ELSE 2 |`, has: []string{"END"}, hasNot: []string{"WHEN", "ELSE"}, only: true,
			fill: map[string]string{"END": ""}, tail: " END"},
		{buf: `SELECT CASE WHEN a THEN 1 END |`, has: []string{"AS", "FROM"}, hasNot: []string{"WHEN", "END"}, only: true},
		{buf: `WITH 1 AS x |`, has: []string{"SELECT"}, only: true},
		{buf: `WITH x AS (SELECT 1) |`, has: []string{"SELECT"}, only: true, fill: map[string]string{"SELECT": "SELECT * FROM x"}},
		{buf: `WITH 1 |`, has: []string{"AS"}, hasNot: []string{"SELECT"}, only: true,
			fill: map[string]string{"AS": "AS z SELECT z", "AND": "AND y AS z SELECT z", "OR": "OR y AS z SELECT z",
				"IN": "IN (1) AS z SELECT z", "NOT IN": "NOT IN (1) AS z SELECT z", "LIKE": "LIKE 'a' AS z SELECT z",
				"NOT LIKE": "NOT LIKE 'a' AS z SELECT z", "ILIKE": "ILIKE 'a' AS z SELECT z",
				"BETWEEN": "BETWEEN 1 AND 2 AS z SELECT z", "IS NULL": "IS NULL AS z SELECT z", "IS NOT NULL": "IS NOT NULL AS z SELECT z"}},
		{buf: `select a from t |`, has: []string{"WHERE"}, only: true},

		// Words the lex tier calls keywords and a query uses as names.
		{buf: `SELECT a FROM t1 JOIN u ON t1.id = u.id wh|`, has: []string{"WHERE"}, only: true},
		{buf: `SELECT date fr|`, has: []string{"FROM"}, only: true},
		{buf: `SELECT id, type, key |`, has: []string{"FROM", "AS"}, only: true},
		{buf: `SELECT a FROM events |`, has: []string{"WHERE", "AS"}, hasNot: []string{"ON"}, only: true},
		{buf: `SELECT first, last FROM t ORDER BY first |`, has: []string{"ASC", "DESC", "LIMIT"}, only: true},
		{buf: `SELECT format FROM t |`, has: []string{"WHERE", "FORMAT"}, only: true},
		{buf: `WITH totals |`, has: []string{"AS"}, hasNot: []string{"SELECT"}, only: true,
			fill: map[string]string{"AS": "AS (SELECT 1) SELECT 1", "AND": "AND y AS z SELECT z", "OR": "OR y AS z SELECT z",
				"IN": "IN (1) AS z SELECT z", "NOT IN": "NOT IN (1) AS z SELECT z", "LIKE": "LIKE 'a' AS z SELECT z",
				"NOT LIKE": "NOT LIKE 'a' AS z SELECT z", "ILIKE": "ILIKE 'a' AS z SELECT z",
				"BETWEEN": "BETWEEN 1 AND 2 AS z SELECT z", "IS NULL": "IS NULL AS z SELECT z", "IS NOT NULL": "IS NOT NULL AS z SELECT z"}},
		{buf: `SELECT sample, offset FROM t WHERE offset |`, has: []string{"AND", "GROUP BY"}, hasNot: []string{"SAMPLE"}, only: true},

		// What a construct has taken already is not offered again, and what
		// it still needs comes before anything else.
		{buf: `SELECT a FROM t WHERE a BETWEEN 1 |`, has: []string{"AND"}, hasNot: []string{"OR", "GROUP BY", "IN"}, only: true,
			fill: map[string]string{"AND": "AND 2"}},
		{buf: `SELECT a FROM t WHERE a BETWEEN 1 AND 2 |`, has: []string{"AND", "GROUP BY"}, only: true},
		{buf: `SELECT a FROM t CROSS JOIN u |`, has: []string{"WHERE", "GROUP BY", "JOIN"}, hasNot: []string{"ON", "USING"}, only: true},
		{buf: `SELECT a FROM t LIMIT 10 OFFSET 5 |`, has: []string{"SETTINGS", "FORMAT"}, hasNot: []string{"OFFSET", "BY", "WITH TIES"}, only: true},
		{buf: `SELECT a FROM t LIMIT 5, 10 |`, has: []string{"SETTINGS"}, hasNot: []string{"OFFSET", "BY"}, only: true},
		{buf: `SELECT a FROM t SAMPLE 0.1 |`, has: []string{"WHERE", "OFFSET"}, hasNot: []string{"AS", "FINAL", "SAMPLE"}, only: true,
			fill: map[string]string{"OFFSET": "OFFSET 0.5"}},
		{buf: `SELECT a FROM t SAMPLE 0.1 OFFSET 0.5 |`, has: []string{"WHERE"}, hasNot: []string{"OFFSET", "SAMPLE"}, only: true},
		{buf: `SELECT a FROM t ORDER BY a WITH FILL |`, has: []string{"FROM", "TO", "STEP", "LIMIT"}, hasNot: []string{"ASC", "WITH FILL"}, only: true,
			fill: map[string]string{"FROM": "FROM 1"}},
		{buf: `SELECT a FROM t ORDER BY a WITH FILL FROM 1 |`, has: []string{"TO", "STEP", "LIMIT"}, hasNot: []string{"ASC", "DESC", "NULLS FIRST", "WITH FILL", "FROM"}, only: true},
		{buf: `SELECT a FROM t ORDER BY a WITH FILL FROM 1 TO 9 |`, has: []string{"STEP", "LIMIT"}, hasNot: []string{"TO", "ASC"}, only: true},
		{buf: `SELECT a FROM t ORDER BY a WITH FILL STEP 1 |`, has: []string{"LIMIT"}, hasNot: []string{"STEP", "TO", "ASC"}, only: true},
		{buf: `SELECT sum(a) OVER (|) FROM t`, has: []string{"PARTITION BY", "ORDER BY"}, hasNot: []string{"SELECT", "CASE"}, only: true},
		{buf: `SELECT sum(a) OVER (PARTITION |) FROM t`, has: []string{"BY"}, only: true},
		{buf: `SELECT sum(a) OVER (PARTITION BY |) FROM t`, has: []string{"CASE"}, hasNot: []string{"SELECT"}, fill: map[string]string{"CASE": "CASE WHEN 1 THEN 2 END", "NOT": "NOT a", "NULL": "NULL"}},
		{buf: `SELECT sum(a) OVER (PARTITION BY a |) FROM t`, has: []string{"ORDER BY", "AND"}, hasNot: []string{"PARTITION BY", "GROUP BY"}, only: true},
		{buf: `SELECT sum(a) OVER (PARTITION BY a ORDER BY b |) FROM t`, has: []string{"ASC", "DESC"}, hasNot: []string{"ORDER BY"}, only: true},
		{buf: `SELECT INTERVAL 1 |`, has: []string{"DAY", "HOUR"}, hasNot: []string{"AS", "FROM"}, only: true},
		{buf: `SELECT INTERVAL 1 DAY |`, has: []string{"AS", "FROM"}, hasNot: []string{"DAY"}, only: true},
		{buf: `SELECT CASE WHEN a THEN CASE WHEN b THEN 1 END |`, has: []string{"WHEN", "ELSE", "END"}, hasNot: []string{"FROM"}, only: true,
			fill: map[string]string{"END": "", "ELSE": "ELSE 1", "WHEN": "WHEN 1 THEN 2"}, tail: " END"},

		// Text after the caret bounds what fits in front of it.
		{buf: `SELECT a |, b FROM t`, has: []string{"AS"}, hasNot: []string{"AND", "FROM", "WHERE"}, only: true},
		{buf: `SELECT a FROM t WHERE a = 1 |b = 2`, has: []string{"AND", "OR"}, hasNot: []string{"IS NULL", "BETWEEN"}, only: true,
			fill: map[string]string{"AND": "AND", "OR": "OR", "IN": "IN (1) AND", "NOT IN": "NOT IN (1) AND", "LIKE": "LIKE 'a' AND",
				"NOT LIKE": "NOT LIKE 'a' AND", "ILIKE": "ILIKE 'a' AND", "GROUP BY": "GROUP BY g HAVING", "HAVING": "HAVING",
				"ORDER BY": "ORDER BY", "LIMIT": "LIMIT 1 BY", "SETTINGS": "SETTINGS"}},
	}
	for _, c := range cases {
		t.Run(c.buf, func(t *testing.T) {
			rq := req(t, c.buf)
			res := e.Complete(rq)
			got := keywordsOf(res)
			require.NotEmptyf(t, got, "no keyword offered (silent: %q)", res.Silent)
			assert.Equal(t, c.only, res.Keywords, "keywords-only")
			for _, w := range c.has {
				assert.Containsf(t, got, w, "offered %v", got)
			}
			for _, w := range c.hasNot {
				assert.NotContainsf(t, got, w, "offered %v", got)
			}
			for i := range res.Items {
				it := res.Items[i]
				if it.Kind != sqlcomplete.ItemKeyword || !slices.Contains(res.Matches, i) {
					continue
				}
				fill, hit := c.fill[it.Text]
				if !hit {
					fill, hit = keywordFill[it.Text]
				}
				require.Truef(t, hit, "no filler for keyword %q", it.Text)
				sql := rq.Statement[:res.Partial.Start] + fill + " " + rq.Statement[res.Partial.Stop:] + c.tail
				_, perr := nanopass.Parse(sql)
				assert.NoErrorf(t, perr, "keyword %q offered where grammar1 does not take it: %s", it.Text, sql)
			}
		})
	}
}

// Where the walk does not know the token before the caret it offers no
// keyword, and where a name of the person's own is expected it offers nothing.
func TestKeywordsStayOutWhereTheyDoNotBelong(t *testing.T) {
	e := testEngine(t)
	for _, buf := range []string{
		`SELECT a FROM |`,
		`SELECT a FROM t JOIN |`,
		`SELECT a FROM t LIMIT |`,
		`SELECT a FROM t SETTINGS |`,
		`SELECT a FROM t FORMAT |`,
		`SELECT a AS |`,
		`SELECT [a |]`,
		`SELECT {p:|}`,
		`SELECT 'a |'`,
		`SELECT t.|`,
		`SELECT LW_COMPONENT('SysMem' |)`,
		`SELECT LW_COMPONENT(|`,
		`SELECT CAST(x AS |`,
		`SELECT a FROM t WHERE a INTERVAL |`,
		`INSERT INTO t |`,
		`SELECT LW_COMPONENT('SysMem', |`,
		`SELECT a FROM t SETTINGS max_threads = |`,
		`SELECT a FROM t SAMPLE |`,
		`SELECT a FROM t LIMIT 10 OFFSET |`,
	} {
		t.Run(buf, func(t *testing.T) {
			res := e.Complete(req(t, buf))
			assert.Emptyf(t, keywordsOf(res), "silent: %q", res.Silent)
			assert.False(t, res.Keywords)
		})
	}
}

// Where an operand has ended and nothing the walk knows may follow it, the
// answer is a silence with its reason — not the position's vocabulary a second
// time, and not the clauses that come after the one the caret is in the
// middle of.
func TestNothingFollowsHere(t *testing.T) {
	e := testEngine(t)
	for _, buf := range []string{
		`SELECT a FROM t FORMAT JSON |`,
		`SELECT * FORMAT JSON |`,
		`SELECT a FROM t SETTINGS max_threads |`,
		`SELECT a FROM t SETTINGS max_threads = 1, max_block_size |`,
		`SELECT a FROM t WHERE a = 1 | AND b = 2`,
		`SELECT a FROM t WHERE a | = 1`,
		`SELECT sum(a) OVER (PARTITION BY a ORDER BY b DESC |) FROM t`,
	} {
		t.Run(buf, func(t *testing.T) {
			res := e.Complete(req(t, buf))
			assert.Emptyf(t, res.Items, "offered %v", keywordsOf(res))
			assert.NotEmpty(t, res.Silent)
			assert.False(t, res.Eager)
		})
	}
}

// A word typed where a name of the person's own may stand is not evidence
// that a candidate was meant (ADR-0432 §SD4).
func TestOwnName(t *testing.T) {
	e := testEngine(t)
	cases := []struct {
		buf  string
		want bool
	}{
		{`SELECT a FROM parts p|`, true},
		{`SELECT a FROM orders o|`, true},
		{`SELECT total t|`, true},
		{`SELECT a FROM t AS x wh|`, false},
		{`SELECT a FROM t WHERE a gr|`, false},
		{`SELECT a FROM t GROUP |`, false},
		{`SELECT a FROM t ORDER BY a de|`, false},
		{`SELECT a FROM t JOIN u ON t.a = u.a wh|`, false},
		{`SELECT a |, b FROM t`, true},
		{`SELECT a |b FROM t`, false},
	}
	for _, c := range cases {
		t.Run(c.buf, func(t *testing.T) {
			assert.Equal(t, c.want, e.Complete(req(t, c.buf)).OwnName)
		})
	}
}

// A keyword is written in the case the statement uses; a capital in what is
// being typed asks for capitals, and the typed letters decide where the
// statement has no keyword yet.
func TestKeywordCase(t *testing.T) {
	e := testEngine(t)
	cases := []struct{ buf, kw, want string }{
		{`SELECT a |`, "FROM", "FROM "},
		{`select a |`, "FROM", "from "},
		{`select a FR|`, "FROM", "FROM "},
		{`SELECT a fr|`, "FROM", "FROM "},
		{`select a Fr|`, "FROM", "FROM "},
		{`sel|`, "SELECT", "select "},
		{`SEL|`, "SELECT", "SELECT "},
		{`|`, "SELECT", "SELECT "},
		{`SELECT a FROM t gr|`, "GROUP BY", "GROUP BY "},
		{`select a from t gr|`, "GROUP BY", "group by "},
		{`select a from t order by a de| limit 1`, "DESC", "desc"},
		// Names and functions the lex tier calls keywords say nothing about
		// the case the statement writes its keywords in.
		{`SELECT id, date FROM events |`, "WHERE", "WHERE "},
		{`SELECT if(a, 1, 2), any(b), left(s, 2) |`, "FROM", "FROM "},
		{`SELECT t.select, t.from |`, "FROM", "FROM "},
		{`select Id, Date from Events |`, "WHERE", "where "},
	}
	for _, c := range cases {
		t.Run(c.buf, func(t *testing.T) {
			res := e.Complete(req(t, c.buf))
			i := slices.IndexFunc(res.Items, func(it sqlcomplete.Item) bool { return it.Text == c.kw })
			require.GreaterOrEqualf(t, i, 0, "%s not offered: %v", c.kw, keywordsOf(res))
			ed, ok := res.Accept(i)
			require.True(t, ok)
			assert.Equal(t, c.want, ed.Text)
			assert.True(t, strings.HasPrefix(strings.ToUpper(ed.Text), c.kw))
		})
	}
}
