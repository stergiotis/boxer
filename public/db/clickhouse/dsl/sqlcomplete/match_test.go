package sqlcomplete_test

import (
	"slices"
	"testing"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlcomplete"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlvocab"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMatchText(t *testing.T) {
	cases := []struct {
		text, typed string
		want        sqlcomplete.TierE
		pos         []int
	}{
		{"toDateTime", "", sqlcomplete.TierPrefix, nil},
		{"toDateTime", "toDateTime", sqlcomplete.TierExact, []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}},
		{"toDateTime", "todatetime", sqlcomplete.TierExactFold, []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}},
		{"toDateTime", "toD", sqlcomplete.TierPrefix, []int{0, 1, 2}},
		{"toDateTime", "tod", sqlcomplete.TierPrefixFold, []int{0, 1, 2}},
		{"toDateTime", "tdt", sqlcomplete.TierWordStart, []int{0, 2, 6}},
		{"toDateTime", "datetime", sqlcomplete.TierWordStart, []int{2, 3, 4, 5, 6, 7, 8, 9}},
		// The walk is greedy: `dat` runs on through Date, and `i` is then only
		// a later letter.
		{"toDateTime", "dati", sqlcomplete.TierSubsequence, []int{2, 3, 4, 7}},
		{"LW_COMPONENT", "lwc", sqlcomplete.TierWordStart, []int{0, 1, 3}},
		{"LW_COMPONENT", "comp", sqlcomplete.TierWordStart, []int{3, 4, 5, 6}},
		{"system.parts", "parts", sqlcomplete.TierWordStart, []int{7, 8, 9, 10, 11}},
		{"chan:low-card-ref", "lcr", sqlcomplete.TierWordStart, []int{5, 9, 14}},
		{"toIPv4OrDefault", "tid", sqlcomplete.TierWordStart, []int{0, 2, 8}},
		{"TotalBytes", "tbs", sqlcomplete.TierSubsequence, []int{0, 5, 9}},
		{"TotalBytes", "tlb", sqlcomplete.TierSubsequence, []int{0, 4, 5}},
		// The first typed letter must start a word: a letter from the middle
		// of one is not what a person reaches a name by.
		{"toDateTime", "ate", sqlcomplete.TierNone, nil},
		{"toDateTime", "xyz", sqlcomplete.TierNone, nil},
		{"toDateTime", "toDateTimes", sqlcomplete.TierNone, nil},
		{"SysMem", "sysmem", sqlcomplete.TierExactFold, []int{0, 1, 2, 3, 4, 5}},
		{"HTTPPath", "hp", sqlcomplete.TierWordStart, []int{0, 4}},
		// Beyond ASCII a match is whole runes: the bytes of two different
		// ones are never paired, and what is emphasised can be cut out of
		// the name.
		{"è_é", "é", sqlcomplete.TierWordStart, []int{3, 4}},
		{"è_é", "è", sqlcomplete.TierPrefix, []int{0, 1}},
		{"абв", "б", sqlcomplete.TierNone, nil},
		{"абв", "ав", sqlcomplete.TierSubsequence, []int{0, 1, 4, 5}},
		{"größe_max", "gm", sqlcomplete.TierWordStart, []int{0, 8}},
		{"größe_max", "grö", sqlcomplete.TierPrefix, []int{0, 1, 2, 3}},
		{"日本_語", "語", sqlcomplete.TierWordStart, []int{7, 8, 9}},
	}
	for _, c := range cases {
		t.Run(c.text+"/"+c.typed, func(t *testing.T) {
			assert.Equal(t, c.want.String(), sqlcomplete.MatchText(c.text, c.typed).String())
			assert.Equal(t, c.pos, sqlcomplete.MatchPositions(nil, c.text, c.typed))
		})
	}
}

func rankEngine(t *testing.T, its []sqlcomplete.Item) *sqlcomplete.Engine {
	t.Helper()
	return &sqlcomplete.Engine{
		Vocab: sqlvocab.NewRegistry(),
		Providers: sqlcomplete.Providers{
			Expressions: func(string) ([]sqlcomplete.Item, bool) { return its, true },
		},
	}
}

func matched(res sqlcomplete.Result) (out []string) {
	for _, i := range res.Matches {
		out = append(out, res.Items[i].Text)
	}
	return
}

// The order is match quality first, then how near the candidate's source is
// to the statement, then the provider's own order (ADR-0432 §SD2).
func TestRanking(t *testing.T) {
	its := []sqlcomplete.Item{
		{Text: "toDate", Kind: sqlcomplete.ItemFunction, Near: sqlcomplete.NearEndpoint},
		{Text: "toDateTime", Kind: sqlcomplete.ItemFunction, Near: sqlcomplete.NearEndpoint},
		{Text: "today", Kind: sqlcomplete.ItemFunction, Near: sqlcomplete.NearEndpoint},
		{Text: "total", Kind: sqlcomplete.ItemColumn, Near: sqlcomplete.NearStatement},
		{Text: "ts", Kind: sqlcomplete.ItemColumn, Near: sqlcomplete.NearStatement},
		{Text: "LW_TOTAL", Kind: sqlcomplete.ItemFunction},
		{Text: "timeDiff", Kind: sqlcomplete.ItemFunction, Near: sqlcomplete.NearEndpoint},
	}
	e := rankEngine(t, its)

	t.Run("nothing typed lists the nearest first", func(t *testing.T) {
		res := e.Complete(req(t, `SELECT a, | FROM t`))
		assert.Equal(t, []string{"total", "ts", "LW_TOTAL", "CASE", "NOT", "NULL", "toDate", "toDateTime", "today", "timeDiff"}, matched(res))
		assert.Equal(t, sqlcomplete.MatchNone, res.Match)
		assert.False(t, res.Eager, "a free expression position does not open unasked")
	})
	t.Run("a prefix beats a looser match, and the statement's column leads its tier", func(t *testing.T) {
		res := e.Complete(req(t, `SELECT a, to| FROM t`))
		assert.Equal(t, []string{"total", "toDate", "toDateTime", "today", "LW_TOTAL"}, matched(res))
		assert.Equal(t, sqlcomplete.MatchPartial, res.Match)
	})
	t.Run("case that matches beats case that does not", func(t *testing.T) {
		res := e.Complete(req(t, `SELECT a, toD| FROM t`))
		assert.Equal(t, []string{"toDate", "toDateTime", "today"}, matched(res))
	})
	t.Run("word starts reach a name from its capitals", func(t *testing.T) {
		res := e.Complete(req(t, `SELECT a, tdt| FROM t`))
		assert.Equal(t, []string{"toDateTime", "toDate"}, matched(res), "toDate only has the letters in order")
	})
	t.Run("an exact match leads whatever its source", func(t *testing.T) {
		res := e.Complete(req(t, `SELECT a, toDate| FROM t`))
		assert.Equal(t, []string{"toDate", "toDateTime"}, matched(res))
		assert.Equal(t, sqlcomplete.MatchExact, res.Match)
	})
	t.Run("the tint's exact match stays case-sensitive", func(t *testing.T) {
		res := e.Complete(req(t, `SELECT a, todate| FROM t`))
		assert.Equal(t, []string{"toDate", "toDateTime"}, matched(res))
		assert.Equal(t, -1, res.Exact)
		assert.Equal(t, sqlcomplete.MatchPartial, res.Match)
	})
	t.Run("a keyword joins the candidates where an operand may open with one", func(t *testing.T) {
		res := e.Complete(req(t, `SELECT a, n| FROM t`))
		assert.Equal(t, []string{"NOT", "NULL"}, matched(res))
	})
	t.Run("nothing matches", func(t *testing.T) {
		res := e.Complete(req(t, `SELECT a, zzz| FROM t`))
		assert.Empty(t, res.Matches)
		assert.NotEmpty(t, res.Items, "the domain is still there for the pane")
		assert.Equal(t, sqlcomplete.MatchNone, res.Match)
	})
}

// An argument of a function nothing declares is an expression, because the
// grammar takes one there (ADR-0432 §SD6).
func TestUndeclaredCallTakesExpressions(t *testing.T) {
	e := rankEngine(t, []sqlcomplete.Item{{Text: "bytes", Kind: sqlcomplete.ItemColumn}})
	res := e.Complete(req(t, `SELECT sum(by|) FROM t`))
	require.Empty(t, res.Silent)
	assert.Equal(t, sqlvocab.DomainExpr, res.Domain.Kind)
	assert.Equal(t, "sum", res.Callee)
	assert.Equal(t, []string{"bytes"}, matched(res))
	assert.Nil(t, res.Signature, "no signature is invented for it")
}

func apply(t *testing.T, buf string, pick string, e *sqlcomplete.Engine) string {
	t.Helper()
	rq := req(t, buf)
	res := e.Complete(rq)
	for i := range res.Items {
		if res.Items[i].Text != pick {
			continue
		}
		ed, ok := res.Accept(i)
		require.True(t, ok)
		out := ed.Apply(rq.Statement)
		require.LessOrEqual(t, ed.Caret, len(out))
		return out[:ed.Caret] + caret + out[ed.Caret:]
	}
	require.Failf(t, "not offered", "%q among %v (silent %q)", pick, texts(res), res.Silent)
	return ""
}

// Accepting writes the candidate's own spelling over the whole token, and
// what must follow it (ADR-0432 §SD3).
func TestAccept(t *testing.T) {
	its := []sqlcomplete.Item{
		{Text: "toDateTime", Kind: sqlcomplete.ItemFunction},
		{Text: "total", Kind: sqlcomplete.ItemColumn},
	}
	ex := rankEngine(t, its)
	kinds := testEngine(t)
	cases := []struct {
		name string
		e    *sqlcomplete.Engine
		buf  string
		pick string
		want string
	}{
		{"the typed letters are replaced, not extended", ex, `SELECT tdt|`, "toDateTime", `SELECT toDateTime(|`},
		{"the whole token goes, not only what is before the caret", ex, `SELECT to|tl FROM t`, "total", `SELECT total| FROM t`},
		{"another case is corrected", ex, `SELECT TOTAL|`, "total", `SELECT total|`},
		{"a function opens its call", ex, `SELECT |`, "toDateTime", `SELECT toDateTime(|`},
		{"a parenthesis already there is kept and entered", ex, `SELECT toD|(x)`, "toDateTime", `SELECT toDateTime(|x)`},
		{"a parenthesis after a blank is kept too", ex, `SELECT toD| (x)`, "toDateTime", `SELECT toDateTime| (x)`},
		{"an open literal is closed", kinds, `SELECT LW_COMPONENT('Sys|`, "SysMem", `SELECT LW_COMPONENT('SysMem'|`},
		{"an open literal is closed before what follows", kinds, `SELECT LW_COMPONENT('sm|) FROM t`, "SysMem", `SELECT LW_COMPONENT('SysMem'|) FROM t`},
		{"a closed literal keeps its quote and the caret steps over it", kinds, `SELECT LW_COMPONENT('Sys|CPU')`, "SysMem", `SELECT LW_COMPONENT('SysMem'|)`},
		{"an argument that takes a literal gets one", kinds, `SELECT LW_COMPONENT(|`, "SysMem", `SELECT LW_COMPONENT('SysMem'|`},
		{"a bare word at a literal argument is quoted whole", kinds, `SELECT LW_COMPONENT(sysm|`, "SysMem", `SELECT LW_COMPONENT('SysMem'|`},
		{"a keyword brings its blank", ex, `SELECT total fr|`, "FROM", `SELECT total FROM |`},
		{"a blank already there is stepped over", ex, `SELECT total fr| t`, "FROM", `SELECT total FROM |t`},
		{"a keyword before a line end adds nothing", ex, "SELECT total fr|\nt", "FROM", "SELECT total FROM|\nt"},
		{"a keyword before a comma adds nothing", ex, `SELECT a FROM t ORDER BY a de|, b`, "DESC", `SELECT a FROM t ORDER BY a DESC|, b`},
		{"a keyword before a semicolon adds nothing", ex, `SELECT a FROM t ORDER BY a de|;`, "DESC", `SELECT a FROM t ORDER BY a DESC|;`},
		{"a keyword's second word already there is not written twice", ex, `SELECT a FROM t ord| BY a`, "ORDER BY", `SELECT a FROM t ORDER |BY a`},
		{"in whatever case it is there", ex, `select a from t gr| by a`, "GROUP BY", `select a from t group |by a`},
		{"a word that ends at the caret is not run into", ex, `SELECT a FROM t WHERE a IS|`, "NULL", `SELECT a FROM t WHERE a IS NULL |`},
		{"nor a NOT", ex, `SELECT a FROM t WHERE a NOT|`, "IN", `SELECT a FROM t WHERE a NOT IN |`},
		{"nor a number", ex, `SELECT a FROM t LIMIT 10|`, "OFFSET", `SELECT a FROM t LIMIT 10 OFFSET |`},
		{"nor an operator before an operand", ex, `SELECT a FROM t WHERE a = 1 AND|`, "total", `SELECT a FROM t WHERE a = 1 AND total|`},
		{"a keyword stands apart from a bracket", ex, `SELECT a FROM t WHERE (a)|`, "AND", `SELECT a FROM t WHERE (a) AND |`},
		{"a literal in front of one already there replaces it", kinds, `SELECT LW_COMPONENT(|'SysCPU')`, "SysMem", `SELECT LW_COMPONENT('SysMem'|)`},
		{"an open literal's own tail goes with it", kinds, `SELECT LW_COMPONENT('Sys|Mem`, "SysMem", `SELECT LW_COMPONENT('SysMem'|`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, apply(t, c.buf, c.pick, c.e))
		})
	}
}

// A vocabulary under a clause is a bare word there, not a literal.
func TestClauseVocabularyIsNotQuoted(t *testing.T) {
	e := testEngine(t)
	e.Providers.Catalog.Formats = func() ([]sqlcomplete.Item, bool) { return items("JSON", "JSONEachRow"), true }
	assert.Equal(t, `SELECT 1 FORMAT JSONEachRow|`, apply(t, `SELECT 1 FORMAT jer|`, "JSONEachRow", e))
}

func TestWritten(t *testing.T) {
	e := rankEngine(t, []sqlcomplete.Item{{Text: "total", Kind: sqlcomplete.ItemColumn}, {Text: "now", Kind: sqlcomplete.ItemFunction}})
	rq := req(t, `SELECT total|`)
	res := e.Complete(rq)
	assert.True(t, res.Written(0, rq.Statement))
	rq = req(t, `SELECT tot|`)
	res = e.Complete(rq)
	assert.False(t, res.Written(0, rq.Statement))
	rq = req(t, `SELECT now|`)
	res = e.Complete(rq)
	assert.True(t, res.Written(1, rq.Statement), "the opening parenthesis is not part of the spelling")

	// A keyword is written in whatever case it stands; a name is not.
	rq = req(t, `SELECT total from|`)
	res = e.Complete(rq)
	i := slices.IndexFunc(res.Items, func(it sqlcomplete.Item) bool { return it.Text == "FROM" })
	require.GreaterOrEqual(t, i, 0)
	assert.Equal(t, "FROM", res.Items[i].Insert)
	assert.True(t, res.Written(i, rq.Statement))
	rq = req(t, `SELECT TOTAL|`)
	res = e.Complete(rq)
	assert.False(t, res.Written(0, rq.Statement))
}

func TestSignature(t *testing.T) {
	e := testEngine(t)
	cases := []struct {
		buf    string
		name   string
		active int
	}{
		{`SELECT gloss(|`, "gloss", 0},
		{`SELECT gloss(x, '|`, "gloss", 1},
		{`SELECT gloss(x, 'gloss/bytes', 'unit', 1, |`, "gloss", 3},
		{`SELECT gloss(x, 'gloss/bytes', 'unit', 1, 2, 3|`, "gloss", 3},
		{`SELECT LW_COMPONENT('SysMem', |`, "LW_COMPONENT", -1},
		{`SELECT gloss(lower(|), 'gloss/bytes')`, "", 0},
		{`SELECT gloss((x + |), 'gloss/bytes')`, "gloss", 0},
		{`SELECT gloss(x) |`, "", 0},
	}
	for _, c := range cases {
		t.Run(c.buf, func(t *testing.T) {
			res := e.Complete(req(t, c.buf))
			if c.name == "" {
				assert.Nil(t, res.Signature)
				return
			}
			require.NotNil(t, res.Signature)
			assert.Equal(t, c.name, res.Signature.Name)
			assert.Equal(t, c.active, res.Signature.Active)
			assert.NotEmpty(t, res.Signature.Params)
		})
	}
}

// What is worth showing before anything is typed (ADR-0432 §SD4).
func TestEager(t *testing.T) {
	e := testEngine(t)
	e.Providers.Expressions = func(string) ([]sqlcomplete.Item, bool) { return items("a"), true }
	e.Providers.Catalog.Tables = func(string) ([]sqlcomplete.Item, bool) { return items("t"), true }
	for buf, want := range map[string]bool{
		`SELECT LW_COMPONENT('|`:  true,
		`SELECT LW_COMPONENT(|`:   true,
		`SELECT a FROM |`:         true,
		`SELECT a FROM t GROUP |`: true,
		`SELECT |`:                false,
		`SELECT a |`:              false,
		`SELECT a FROM t WHERE |`: false,
		`SELECT lower(|`:          false,
		`|`:                       false,
	} {
		t.Run(buf, func(t *testing.T) {
			res := e.Complete(req(t, buf))
			require.NotEmptyf(t, res.Items, "silent: %q", res.Silent)
			assert.Equal(t, want, res.Eager)
		})
	}
}
