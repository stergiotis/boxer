package sqlcomplete

import (
	"slices"
	"strings"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/highlight"
)

// keywords.go offers SQL keywords by where the caret stands in the query
// (ADR-0432 §SD5).
//
// The server's own keyword list (`system.completions`) names no clause, so it
// cannot say which keyword fits where (ADR-0190, update of 2026-10-24). What
// can is the order grammar1 takes a query's clauses in, which is fixed: a
// keyword is offered when the clause it opens comes after the clause the caret
// is in and before the next one already written. The tables below spell that
// order and the words inside each clause; keywords_test.go splices every
// keyword the engine offers back into the statement it was offered for and
// parses it with grammar1, so a table entry the grammar does not take fails
// there.
//
// The walk is lexical, like the site's: it answers on a buffer that does not
// parse. It reads the tokens at the caret's own bracket level — the statement,
// or the subquery or argument list the caret is inside — and where the token
// before the caret is one it does not know, it offers no keyword at all.
//
// The lex tier calls several hundred words keywords, most of which are
// ordinary column and table names in a query: `id`, `date`, `type`, `key`,
// `events`. The walk takes a word for a keyword only when it is one of the
// words it has a rule for ([kwKnown]) and does not follow a dot; every other
// word is a name, which is what it is far more often.
//
// WINDOW and QUALIFY are not offered: grammar1 and the server take them at
// different places among the clauses, so no position is right for both.

// kwPosE is what the token before the caret makes of the caret's position.
//
//codelint:enum-prefix=kw
type kwPosE uint8

const (
	// kwNowhere is a position the walk does not classify. No keyword is
	// offered and the engine answers as it would without this file.
	kwNowhere kwPosE = iota
	// kwStart is the start of a query: nothing but the words that open one.
	kwStart
	// kwOperand is where an expression or a table is expected. The position's
	// own candidates stand, with the few words that may open an operand added.
	kwOperand
	// kwAfterOperand is where an expression or a table has just ended: an
	// operator, the rest of the clause, or the next clause. Names do not
	// belong here, so the keywords are the whole answer.
	kwAfterOperand
	// kwPartner is after a word that is only the first half of something
	// (`GROUP`, `IS`, `LEFT`): the words that finish it.
	kwPartner
	// kwName is where the person writes a name of their own (after `AS`).
	kwName
	// kwValue is where the person writes a value of their own: a setting's
	// value, a sampling ratio.
	kwValue
)

// kwSite is the walk's answer.
type kwSite struct {
	pos   kwPosE
	words []string
	// clause is the clause the caret is in at its own bracket level, spelled
	// as [highlight.CaretSite.Clause] spells it; empty where the level is not
	// a query's.
	clause string
	// cased reports that a keyword stands before the caret, and lower that
	// the nearest one is written in lower case.
	cased bool
	lower bool
	// own reports that a name of the person's own may stand here as well as a
	// keyword: an alias written without AS.
	own bool
}

// clauseE orders the clauses of one SELECT as grammar1's selectStmt takes them.
//
//codelint:enum-prefix=clause
type clauseE uint8

const (
	clauseNone clauseE = iota
	clauseWith
	clauseSelect
	clauseFrom
	clauseArrayJoin
	clausePrewhere
	clauseWhere
	clauseGroupBy
	clauseHaving
	clauseOrderBy
	clauseLimitBy
	clauseLimit
	clauseSettings
	clauseSetOp
	clauseFormat
)

var (
	kwOperators   = []string{"AND", "OR", "IN", "NOT IN", "LIKE", "NOT LIKE", "ILIKE", "BETWEEN", "IS NULL", "IS NOT NULL"}
	kwOperandOpen = []string{"CASE", "NOT", "NULL"}
	kwJoinOpen    = []string{"JOIN", "INNER JOIN", "LEFT JOIN", "RIGHT JOIN", "FULL JOIN", "CROSS JOIN"}
	kwSetOps      = []string{"UNION ALL", "UNION DISTINCT", "EXCEPT", "INTERSECT"}
	kwUnits       = []string{"SECOND", "MINUTE", "HOUR", "DAY", "WEEK", "MONTH", "QUARTER", "YEAR"}
)

func wordSet(words ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}

var (
	// kwKnown are the words the walk has a rule for. A word the lex tier
	// calls a keyword and this set does not hold is a name.
	kwKnown = wordSet("SELECT", "DISTINCT", "ALL", "FROM", "JOIN", "ON", "USING", "PREWHERE", "WHERE",
		"HAVING", "BY", "AND", "OR", "IN", "LIKE", "ILIKE", "BETWEEN", "WHEN", "THEN", "ELSE", "CASE",
		"END", "NOT", "IS", "NULL", "TRUE", "FALSE", "GROUP", "ORDER", "PARTITION", "UNION", "INTERSECT",
		"EXCEPT", "INNER", "CROSS", "OUTER", "ARRAY", "LEFT", "RIGHT", "FULL", "SEMI", "ANTI", "ANY",
		"ASOF", "NULLS", "WITH", "AS", "ASC", "ASCENDING", "DESC", "DESCENDING", "FIRST", "LAST",
		"FINAL", "TOTALS", "ROLLUP", "CUBE", "TIES", "FILL", "LIMIT", "OFFSET", "SETTINGS", "FORMAT",
		"SAMPLE", "GLOBAL", "OVER", "EXISTS", "INTERVAL", "MATERIALIZED")
	// kwAfter are known words that are keywords only behind another: a column
	// may be called `first` or `totals`.
	kwAfter = map[string]string{
		"FIRST": "NULLS", "LAST": "NULLS",
		"TIES": "WITH", "TOTALS": "WITH", "ROLLUP": "WITH", "CUBE": "WITH", "FILL": "WITH",
	}
	// kwCaseWords are the words whose spelling says which case the statement
	// writes its keywords in. The rest of kwKnown double as names too often
	// to go by.
	kwCaseWords = wordSet("SELECT", "DISTINCT", "FROM", "JOIN", "ON", "USING", "PREWHERE", "WHERE",
		"HAVING", "BY", "AND", "OR", "IN", "LIKE", "BETWEEN", "WHEN", "THEN", "ELSE", "CASE", "END",
		"NOT", "IS", "NULL", "GROUP", "ORDER", "UNION", "INTERSECT", "EXCEPT", "INNER", "CROSS",
		"OUTER", "WITH", "AS", "ASC", "DESC", "LIMIT", "OFFSET", "SETTINGS")
	// kwOperatorWords are the keywords that continue an expression.
	kwOperatorWords = wordSet("AND", "OR", "NOT", "IN", "LIKE", "ILIKE", "BETWEEN", "IS")
	// kwPostfix are the offered words that take nothing on their right, or
	// not an operand; kwItemTail the words that may stand between an item and
	// the comma after it.
	kwPostfix = wordSet("IS NULL", "IS NOT NULL", "BETWEEN", "ASC", "DESC", "NULLS FIRST", "NULLS LAST",
		"FINAL", "WITH ROLLUP", "WITH CUBE", "WITH TOTALS", "WITH TIES", "WITH FILL",
		"UNION ALL", "UNION DISTINCT", "EXCEPT", "INTERSECT", "FORMAT")
	kwItemTail = wordSet("AS", "ASC", "DESC", "NULLS FIRST", "NULLS LAST", "FINAL")
)

// newKwTok is the walk's view of a span. prev is the significant token before
// it, upper-cased.
func newKwTok(s highlight.Span, prev string) (t kwTok) {
	t = kwTok{up: strings.ToUpper(s.Text), cat: s.Category, word: isWordSpan(s)}
	if !t.keyword() {
		return
	}
	_, known := kwKnown[t.up]
	if need, conditional := kwAfter[t.up]; conditional && prev != need {
		known = false
	}
	if !known || prev == "." {
		t.cat = highlight.CatIdentifier
	}
	return
}

// kwTok is one significant token at the caret's bracket level.
type kwTok struct {
	up   string
	cat  highlight.CategoryE
	word bool
}

func (inst kwTok) keyword() bool {
	return inst.word && (inst.cat == highlight.CatKeyword || inst.cat == highlight.CatOperator)
}

// ender reports whether the token ends an operand: a name, a literal, a
// closing bracket, or one of the words that stand for a value.
func (inst kwTok) ender() bool {
	switch inst.cat {
	case highlight.CatStringLit, highlight.CatNumberLit, highlight.CatParamSlot:
		return true
	}
	switch inst.up {
	case ")", "]", "}":
		return true
	}
	if !inst.word {
		return false
	}
	if inst.keyword() {
		switch inst.up {
		case "NULL", "TRUE", "FALSE", "END":
			return true
		}
		return false
	}
	return true
}

// kwLevel is the caret's bracket level: the tokens before the token being
// completed and after it, and what kind of bracket encloses them.
type kwLevel struct {
	before []kwTok
	after  []kwTok
	top    bool
	// callee is the enclosing bracket's function name, empty for a grouping
	// parenthesis, a subquery or an array.
	callee string
	open   byte
	// opener is the token before the level's opening bracket.
	opener kwTok
	// cased reports that a keyword stands before the caret, and lower that
	// the last one is in lower case.
	cased bool
	lower bool
}

func isWordSpan(s highlight.Span) bool {
	if s.Text == "" {
		return false
	}
	b := s.Text[0]
	return isLower(b) || isUpper(b) || b == '_' || b == '`' || b == '"' || b >= 0x80
}

// kwNotCallee are the keywords a parenthesis may follow without being called:
// what opens after them is a subquery, a list or a grouping. Any other keyword
// with a parenthesis after it is a function of that name — `left(s, 2)`,
// `format('{}', x)`, `if(c, a, b)` — which the lex tier leaves a keyword.
var kwNotCallee = map[string]struct{}{
	"SELECT": {}, "DISTINCT": {}, "FROM": {}, "JOIN": {}, "ON": {}, "USING": {},
	"PREWHERE": {}, "WHERE": {}, "HAVING": {}, "BY": {}, "LIMIT": {}, "OFFSET": {},
	"AND": {}, "OR": {}, "NOT": {}, "IN": {}, "LIKE": {}, "ILIKE": {}, "BETWEEN": {},
	"IS": {}, "AS": {}, "OVER": {}, "FILTER": {}, "EXISTS": {}, "VALUES": {},
	"UNION": {}, "EXCEPT": {}, "INTERSECT": {}, "ALL": {}, "ANY": {}, "GLOBAL": {},
	"CASE": {}, "WHEN": {}, "THEN": {}, "ELSE": {}, "WITH": {}, "MATERIALIZED": {},
	"INTO": {}, "ARRAY": {}, "SETTINGS": {}, "FILL": {}, "STEP": {}, "TO": {},
}

// levelAt collects the tokens of the caret's bracket level.
//
// One forward pass with a stack: an opening bracket starts a level, its
// closer drops it, and a `;` starts the statement over. What is on top when
// the pass reaches the token being completed is the caret's level; the pass
// then goes on to the level's own end for the tokens after it.
func levelAt(req Request) (lv kwLevel) {
	type level struct {
		toks []kwTok
		open byte
	}
	spans := highlight.HighlightLex(req.Statement)
	from, to := req.Site.Partial.Start, req.Site.Partial.Stop
	if req.Site.PartialFull == "" {
		from, to = req.Caret, req.Caret
	}
	stack := make([]level, 1, 8)
	i := 0
	prev := ""
	// The case before the last token set it, for a token that turns out to
	// be a function's name.
	casedWas, lowerWas, lastCased := false, false, false
	for ; i < len(spans); i++ {
		s := spans[i]
		if s.Start >= from {
			break
		}
		if s.Category == highlight.CatWhitespace || s.Category == highlight.CatComment || s.Stop <= s.Start {
			continue
		}
		top := len(stack) - 1
		switch s.Text {
		case "(", "[", "{":
			if n := len(stack[top].toks); s.Text == "(" && n > 0 {
				if last := &stack[top].toks[n-1]; last.keyword() {
					if _, plain := kwNotCallee[last.up]; !plain {
						last.cat = highlight.CatFunctionName
						if lastCased {
							lv.cased, lv.lower = casedWas, lowerWas
						}
					}
				}
			}
			stack = append(stack, level{open: s.Text[0]})
			prev, lastCased = s.Text, false
			continue
		case ")", "]", "}":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
				top--
			}
			// The closed group stands in its parent as one operand.
		case ";":
			stack = stack[:1]
			stack[0].toks = stack[0].toks[:0]
			prev, lastCased = s.Text, false
			continue
		}
		tok := newKwTok(s, prev)
		prev, lastCased = tok.up, false
		if _, says := kwCaseWords[tok.up]; says && tok.keyword() {
			casedWas, lowerWas, lastCased = lv.cased, lv.lower, true
			lv.cased, lv.lower = true, s.Text != tok.up
		}
		stack[top].toks = append(stack[top].toks, tok)
	}
	lv.before = stack[len(stack)-1].toks
	lv.top = len(stack) == 1
	lv.open = stack[len(stack)-1].open
	if n := len(stack); n > 1 {
		if parent := stack[n-2].toks; len(parent) > 0 {
			lv.opener = parent[len(parent)-1]
		}
	}
	if lv.open == '(' {
		if f, ok := req.Site.InnerFrame(); ok {
			lv.callee = f.Callee
		}
	}
	depth := 0
	// The token being completed stands between the two halves.
	prev = ""
	for ; i < len(spans); i++ {
		s := spans[i]
		if s.Start < to || s.Category == highlight.CatWhitespace || s.Category == highlight.CatComment || s.Stop <= s.Start {
			continue
		}
		switch s.Text {
		case "(", "[", "{":
			depth++
			continue
		case ")", "]", "}":
			depth--
			if depth < 0 {
				return
			}
			continue
		case ";":
			return
		}
		if depth == 0 {
			tok := newKwTok(s, prev)
			lv.after = append(lv.after, tok)
		}
		prev = strings.ToUpper(s.Text)
	}
	return
}

// kwState is what the tokens before the caret leave the query in.
type kwState struct {
	clause clauseE
	// join is set between a JOIN and its ON or USING; fromSub is what the
	// caret is in within FROM: 't' a table, 'o' an ON condition, 'u' a USING
	// list.
	join    bool
	fromSub byte
	// limitBy is set once the level has had its `LIMIT n BY`, after which a
	// LIMIT is the plain one.
	limitBy bool
	// cases holds, for every CASE without its END, the last of CASE, WHEN,
	// THEN, ELSE met inside it; the innermost is last.
	cases []string
	// between counts BETWEEN without the AND that belongs to it.
	between int
}

// caseLast is the last of CASE, WHEN, THEN, ELSE in the innermost open CASE,
// empty outside one.
func (inst kwState) caseLast() string {
	if n := len(inst.cases); n > 0 {
		return inst.cases[n-1]
	}
	return ""
}

// kwTailWords are the keywords that end an item without being an operand:
// what a later clause may follow directly.
var kwTailWords = wordSet("ASC", "ASCENDING", "DESC", "DESCENDING", "FIRST", "LAST", "FINAL",
	"TOTALS", "ROLLUP", "CUBE", "TIES", "FILL", "ALL")

// ends reports whether a clause may start after the token.
func (inst kwTok) ends() bool {
	if inst.ender() || inst.up == "*" {
		return true
	}
	_, tail := kwTailWords[inst.up]
	return tail && inst.keyword()
}

func isSetOp(toks []kwTok, i int, cur clauseE) bool {
	switch toks[i].up {
	case "UNION", "INTERSECT":
		return toks[i].keyword()
	case "EXCEPT":
		if !toks[i].keyword() {
			return false
		}
		// `SELECT * EXCEPT (a)` is the projection's own EXCEPT.
		if cur != clauseSelect {
			return true
		}
		if i+1 < len(toks) {
			switch toks[i+1].up {
			case "SELECT", "ALL", "DISTINCT", "WITH":
				return true
			}
		}
	}
	return false
}

// run folds the level's tokens into the state at the caret.
func (inst *kwState) run(toks []kwTok, top bool) {
	for i := range toks {
		t := toks[i]
		if !t.keyword() {
			continue
		}
		var before kwTok
		if i > 0 {
			before = toks[i-1]
		}
		prev := before.up
		if isSetOp(toks, i, inst.clause) {
			*inst = kwState{}
			continue
		}
		switch t.up {
		case "CASE":
			inst.cases = append(inst.cases, "CASE")
		case "END":
			if n := len(inst.cases); n > 0 {
				inst.cases = inst.cases[:n-1]
			}
		case "WHEN", "THEN", "ELSE":
			if n := len(inst.cases); n > 0 {
				inst.cases[n-1] = t.up
			}
		case "BETWEEN":
			inst.between++
		case "AND":
			if inst.between > 0 {
				inst.between--
			}
		case "WITH":
			if inst.clause == clauseNone {
				inst.clause = clauseWith
			}
		case "SELECT":
			if inst.clause <= clauseWith {
				inst.clause = clauseSelect
			}
		case "FROM":
			if inst.clause == clauseSelect {
				inst.clause, inst.fromSub, inst.join = clauseFrom, 't', false
			}
		case "JOIN":
			switch {
			case prev == "ARRAY" && inst.clause >= clauseSelect && inst.clause <= clauseArrayJoin:
				inst.clause = clauseArrayJoin
			case inst.clause == clauseFrom:
				// A cross join takes no condition.
				inst.fromSub, inst.join = 't', prev != "CROSS"
			}
		case "ON":
			if inst.clause == clauseFrom && inst.join {
				inst.fromSub, inst.join = 'o', false
			}
		case "USING":
			if inst.clause == clauseFrom && inst.join {
				inst.fromSub, inst.join = 'u', false
			}
		case "PREWHERE":
			inst.advance(clausePrewhere)
		case "WHERE":
			inst.advance(clauseWhere)
		case "GROUP":
			inst.advance(clauseGroupBy)
		case "HAVING":
			inst.advance(clauseHaving)
		case "ORDER":
			inst.advance(clauseOrderBy)
		case "LIMIT":
			if inst.clause >= clauseSelect && inst.clause <= clauseLimitBy {
				inst.clause = clauseLimit
			}
		case "BY":
			if inst.clause == clauseLimit && !inst.limitBy {
				inst.clause, inst.limitBy = clauseLimitBy, true
			}
		case "SETTINGS":
			inst.advance(clauseSettings)
		case "FORMAT":
			// A column may be called format; the clause starts only where an
			// item has ended.
			if top && inst.clause >= clauseSelect && before.ends() {
				inst.clause = clauseFormat
			}
		}
	}
}

// advance moves to a later clause of the same SELECT. A clause word met out of
// order is something else — the FROM of `WITH FILL FROM`, say — and is left.
func (inst *kwState) advance(c clauseE) {
	if inst.clause >= clauseSelect && inst.clause < c {
		inst.clause = c
	}
}

// nextClause is the first clause after the caret that is later than cur, or
// clauseNone when the rest of the level opens none.
func nextClause(after []kwTok, cur clauseE, top bool) clauseE {
	for i := range after {
		t := after[i]
		if !t.keyword() {
			continue
		}
		c := clauseNone
		switch t.up {
		case "FROM":
			c = clauseFrom
		case "ARRAY":
			c = clauseArrayJoin
		case "PREWHERE":
			c = clausePrewhere
		case "WHERE":
			c = clauseWhere
		case "GROUP":
			c = clauseGroupBy
		case "HAVING":
			c = clauseHaving
		case "ORDER":
			c = clauseOrderBy
		case "LIMIT":
			// Which LIMIT it is cannot be told from here, so it bounds as the
			// earlier of the two that is still ahead.
			c = clauseLimitBy
			if cur >= clauseLimitBy {
				c = clauseLimit
			}
		case "SETTINGS":
			c = clauseSettings
		case "UNION", "INTERSECT", "EXCEPT":
			c = clauseSetOp
		case "FORMAT":
			if top {
				c = clauseFormat
			}
		}
		if c > cur {
			return c
		}
	}
	return clauseNone
}

// laterClauses are the words opening the clauses between cur and next.
func laterClauses(cur clauseE, next clauseE, top bool) (words []string) {
	open := func(c clauseE) bool {
		return c > cur && (next == clauseNone || c < next)
	}
	if cur == clauseSelect && open(clauseFrom) {
		words = append(words, "FROM")
	}
	if open(clauseArrayJoin) || cur == clauseArrayJoin {
		words = append(words, "ARRAY JOIN", "LEFT ARRAY JOIN")
	}
	// PREWHERE reads a table's own columns, so it is offered once there is a
	// FROM to read them from.
	if cur >= clauseFrom && open(clausePrewhere) {
		words = append(words, "PREWHERE")
	}
	if open(clauseWhere) {
		words = append(words, "WHERE")
	}
	if open(clauseGroupBy) {
		words = append(words, "GROUP BY")
	}
	if open(clauseHaving) {
		words = append(words, "HAVING")
	}
	if open(clauseOrderBy) {
		words = append(words, "ORDER BY")
	}
	if open(clauseLimit) {
		words = append(words, "LIMIT")
	}
	if open(clauseSettings) {
		words = append(words, "SETTINGS")
	}
	if next == clauseNone && cur < clauseFormat {
		words = append(words, kwSetOps...)
		if top {
			words = append(words, "FORMAT")
		}
	}
	return
}

// siteClause spells the walk's clause as the site does.
func (inst kwState) siteClause() string {
	switch inst.clause {
	case clauseWith:
		return "WITH"
	case clauseSelect, clauseArrayJoin:
		return "SELECT"
	case clauseFrom:
		switch inst.fromSub {
		case 'o':
			return "ON"
		case 'u':
			return "USING"
		}
		return "FROM"
	case clausePrewhere:
		return "PREWHERE"
	case clauseWhere:
		return "WHERE"
	case clauseGroupBy:
		return "GROUP"
	case clauseHaving:
		return "HAVING"
	case clauseOrderBy:
		return "ORDER"
	case clauseLimitBy:
		return "BY"
	case clauseLimit:
		return "LIMIT"
	case clauseSettings:
		return "SETTINGS"
	case clauseFormat:
		return "FORMAT"
	}
	return ""
}

// operandWords are the keywords that may open an operand here: none where the
// operand is a table, a number or a setting.
func operandWords(st kwState, query bool) []string {
	if !query || len(st.cases) > 0 {
		return kwOperandOpen
	}
	switch st.clause {
	case clauseFrom:
		if st.fromSub == 'o' {
			return kwOperandOpen
		}
	case clauseWith, clauseSelect, clauseArrayJoin, clausePrewhere, clauseWhere,
		clauseGroupBy, clauseHaving, clauseOrderBy, clauseLimitBy:
		return kwOperandOpen
	}
	return nil
}

// keywordSite classifies the caret's position and lists its keywords.
func keywordSite(req Request) (ks kwSite) {
	if req.Site.Literal != nil || req.Site.Member != nil {
		return
	}
	lv := levelAt(req)
	ks.cased, ks.lower = lv.cased, lv.lower
	switch {
	case lv.top:
	case lv.open != '(':
		// An array or a parameter slot.
		return
	case strings.EqualFold(lv.callee, "CAST"):
		// `CAST(x AS T)`: what follows AS there is a type, not an alias.
		return
	}
	query := lv.top
	if len(lv.before) > 0 && lv.before[0].keyword() {
		switch lv.before[0].up {
		case "SELECT", "WITH":
			query = true
		}
	}
	var st kwState
	if query {
		st.run(lv.before, lv.top)
		ks.clause = st.siteClause()
	} else {
		// An argument list or a grouping parenthesis has no clauses, but a
		// CASE may still be open in it.
		st.run(lv.before, false)
		st.clause = clauseNone
	}
	ks.pos, ks.words = classify(lv, st, query, &ks.own)
	if ks.pos == kwAfterOperand && len(lv.after) > 0 {
		ks.words, ks.own = fitBefore(ks.words, ks.own, lv.after[0])
	}
	return
}

// fitBefore narrows what may follow an operand to what also fits in front of
// the token already written after the caret.
//
// Before a word that opens something of its own — a clause, a join — nothing
// is narrowed: [nextClause] has bounded the clauses already. Ahead of an
// operand everything that takes one on its right still fits, the next clause
// included: `SELECT a |t` is where FROM is missing. Ahead of a comma only
// what ends an item fits, and ahead of an operator nothing does.
func fitBefore(words []string, own bool, next kwTok) (out []string, ownOut bool) {
	_, operator := kwOperatorWords[next.up]
	switch {
	case next.keyword() && !operator:
		// The word after the caret is not offered in front of itself.
		for _, w := range words {
			if first, _, _ := strings.Cut(w, " "); first != next.up {
				out = append(out, w)
			}
		}
		return out, own
	case next.keyword():
	case next.up == ",":
		for _, w := range words {
			if _, fits := kwItemTail[w]; fits {
				out = append(out, w)
			}
		}
		return out, own
	case next.ender() || next.word:
		for _, w := range words {
			if _, postfix := kwPostfix[w]; !postfix {
				out = append(out, w)
			}
		}
	}
	return out, false
}

// kwIs reports whether the token is the given word: as a keyword where the
// walk knows the word as one, as any word otherwise (`TO`, `STEP`). "," asks
// for a comma.
func kwIs(t kwTok, w string) bool {
	if t.up != w {
		return false
	}
	if w == "," {
		return true
	}
	if _, known := kwKnown[w]; known {
		return t.keyword()
	}
	return t.word
}

// kwSince is the tail of toks behind the last token that is one of the given
// words; all of toks when none is.
func kwSince(toks []kwTok, words ...string) []kwTok {
	for i := len(toks) - 1; i >= 0; i-- {
		for _, w := range words {
			if kwIs(toks[i], w) {
				return toks[i+1:]
			}
		}
	}
	return toks
}

// kwHas reports whether word stands among toks.
func kwHas(toks []kwTok, word string) bool {
	return slices.ContainsFunc(toks, func(t kwTok) bool { return kwIs(t, word) })
}

// classifyWindow answers inside the parentheses of an OVER: a window's
// definition, which is not a query and has two clauses of its own.
func classifyWindow(lv kwLevel) (pos kwPosE, words []string) {
	b := lv.before
	if len(b) == 0 {
		return kwStart, []string{"PARTITION BY", "ORDER BY"}
	}
	p := b[len(b)-1]
	switch {
	case p.keyword() && (p.up == "PARTITION" || p.up == "ORDER"):
		return kwPartner, []string{"BY"}
	case p.keyword() && p.up == "BY", p.up == ",":
		return kwOperand, kwOperandOpen
	case p.keyword() && (p.up == "ASC" || p.up == "DESC"):
		return kwAfterOperand, nil
	case p.ender():
		switch {
		case kwHas(b, "ORDER"):
			return kwAfterOperand, append([]string{"ASC", "DESC"}, kwOperators...)
		case kwHas(b, "PARTITION"):
			return kwAfterOperand, append([]string{"ORDER BY"}, kwOperators...)
		}
		// A name alone is the window this one is based on.
		return kwAfterOperand, []string{"PARTITION BY", "ORDER BY"}
	case !p.word:
		return kwOperand, kwOperandOpen
	}
	return
}

func classify(lv kwLevel, st kwState, query bool, own *bool) (pos kwPosE, words []string) {
	if !lv.top && lv.opener.keyword() && lv.opener.up == "OVER" {
		return classifyWindow(lv)
	}
	if len(lv.before) == 0 {
		switch {
		case lv.top:
			return kwStart, []string{"SELECT", "WITH"}
		case lv.opener.keyword() && (lv.opener.up == "FROM" || lv.opener.up == "JOIN" ||
			lv.opener.up == "AS" || lv.opener.up == "EXISTS"):
			// What opens here is a query.
			return kwStart, []string{"SELECT", "WITH"}
		case lv.callee == "" || lv.opener.keyword():
			// A parenthesis that names no call may hold a query as well as an
			// expression.
			return kwOperand, append([]string{"SELECT"}, kwOperandOpen...)
		}
		return kwOperand, kwOperandOpen
	}
	p := lv.before[len(lv.before)-1]
	var pp kwTok
	if len(lv.before) > 1 {
		pp = lv.before[len(lv.before)-2]
	}
	if p.keyword() {
		// Words that are keywords in one clause and names in the others.
		source := query && st.clause == clauseFrom && st.fromSub == 't'
		switch p.up {
		case "SAMPLE", "FINAL":
			if !source {
				p.cat = highlight.CatIdentifier
			}
		case "OFFSET":
			if !source && !(query && st.clause == clauseLimit) {
				p.cat = highlight.CatIdentifier
			}
		case "TOTALS", "ROLLUP", "CUBE":
			if !query || st.clause != clauseGroupBy {
				p.cat = highlight.CatIdentifier
			}
		case "FILL":
			if !query || st.clause != clauseOrderBy {
				p.cat = highlight.CatIdentifier
			}
		case "TIES":
			if !query || st.clause != clauseLimit {
				p.cat = highlight.CatIdentifier
			}
		}
	}
	operand := operandWords(st, query)

	switch {
	case p.up == ",":
		return kwOperand, operand
	case p.up == "*":
		// A star where an operand is expected is the column star, and ends
		// one; anywhere else it multiplies.
		if len(lv.before) == 1 || !pp.ender() {
			return afterOperand(lv, st, query, p, pp, own)
		}
		return kwOperand, operand
	case p.ender():
		return afterOperand(lv, st, query, p, pp, own)
	case p.up == "=" && query && st.clause == clauseSettings:
		return kwValue, nil
	case !p.word:
		return kwOperand, operand
	case !p.keyword():
		return
	}

	joinSide := func(t kwTok) bool {
		switch t.up {
		case "LEFT", "RIGHT", "FULL", "INNER", "OUTER":
			return t.keyword()
		}
		return false
	}
	switch p.up {
	case "SELECT":
		return kwOperand, append([]string{"DISTINCT"}, kwOperandOpen...)
	case "DISTINCT", "ALL":
		if pp.keyword() {
			switch pp.up {
			case "SELECT":
				if p.up == "DISTINCT" {
					return kwOperand, kwOperandOpen
				}
			case "UNION", "INTERSECT", "EXCEPT":
				return kwPartner, []string{"SELECT"}
			}
		}
		if p.up == "ALL" && st.clause == clauseFrom {
			return kwPartner, []string{"JOIN", "INNER JOIN", "LEFT JOIN", "RIGHT JOIN", "FULL JOIN"}
		}
		return
	case "FROM", "JOIN", "ON", "USING", "PREWHERE", "WHERE", "HAVING", "BY",
		"AND", "OR", "IN", "LIKE", "ILIKE", "BETWEEN", "WHEN", "THEN", "ELSE", "CASE":
		return kwOperand, operand
	case "SAMPLE", "OFFSET":
		return kwValue, nil
	case "NOT":
		switch {
		case pp.keyword() && pp.up == "IS":
			return kwPartner, []string{"NULL"}
		case pp.ender():
			return kwPartner, []string{"IN", "LIKE", "ILIKE", "BETWEEN"}
		}
		return kwOperand, operand
	case "IS":
		return kwPartner, []string{"NULL", "NOT NULL"}
	case "GROUP", "ORDER", "PARTITION":
		return kwPartner, []string{"BY"}
	case "UNION", "INTERSECT", "EXCEPT":
		if st.clause == clauseNone {
			return kwPartner, []string{"ALL", "DISTINCT", "SELECT"}
		}
		return
	case "INNER", "CROSS", "OUTER", "ARRAY":
		return kwPartner, []string{"JOIN"}
	case "LEFT":
		return kwPartner, []string{"JOIN", "OUTER JOIN", "SEMI JOIN", "ANTI JOIN", "ANY JOIN", "ASOF JOIN", "ARRAY JOIN"}
	case "RIGHT":
		return kwPartner, []string{"JOIN", "OUTER JOIN", "SEMI JOIN", "ANTI JOIN", "ANY JOIN", "ASOF JOIN"}
	case "FULL":
		return kwPartner, []string{"JOIN", "OUTER JOIN"}
	case "SEMI", "ANTI":
		if joinSide(pp) {
			return kwPartner, []string{"JOIN"}
		}
		return kwPartner, []string{"LEFT JOIN", "RIGHT JOIN"}
	case "ANY", "ASOF":
		if st.clause != clauseFrom {
			return
		}
		if joinSide(pp) {
			return kwPartner, []string{"JOIN"}
		}
		return kwPartner, []string{"JOIN", "INNER JOIN", "LEFT JOIN", "RIGHT JOIN"}
	case "NULLS":
		return kwPartner, []string{"FIRST", "LAST"}
	case "WITH":
		switch st.clause {
		case clauseGroupBy:
			return kwPartner, []string{"ROLLUP", "CUBE", "TOTALS"}
		case clauseOrderBy:
			return kwPartner, []string{"FILL"}
		case clauseLimit:
			return kwPartner, []string{"TIES"}
		}
		return
	case "AS":
		return kwName, nil
	case "ASC", "ASCENDING", "DESC", "DESCENDING", "FIRST", "LAST", "FINAL",
		"TOTALS", "ROLLUP", "CUBE", "TIES", "FILL":
		return afterOperand(lv, st, query, p, pp, own)
	}
	return
}

// afterOperand lists what may follow an operand that has just ended. own is
// set where a bare name — an alias without AS — may follow as well.
func afterOperand(lv kwLevel, st kwState, query bool, p kwTok, pp kwTok, own *bool) (pos kwPosE, words []string) {
	pos = kwAfterOperand
	if st.between > 0 {
		// The bound of a BETWEEN: its AND, and nothing else until that.
		return pos, []string{"AND"}
	}
	interval := func(t kwTok) bool { return kwIs(t, "INTERVAL") }
	if interval(pp) && p.cat != highlight.CatStringLit {
		return kwPartner, kwUnits
	}
	if len(st.cases) > 0 {
		switch st.caseLast() {
		case "CASE":
			words = []string{"WHEN"}
		case "WHEN":
			words = append([]string{"THEN"}, kwOperators...)
		case "THEN":
			words = append([]string{"WHEN", "ELSE", "END"}, kwOperators...)
		case "ELSE":
			words = append([]string{"END"}, kwOperators...)
		}
		return
	}
	if !query {
		words = kwOperators
		return
	}
	next := nextClause(lv.after, st.clause, lv.top)
	later := laterClauses(st.clause, next, lv.top)
	// A name straight after an operand, or after AS, is that operand's alias;
	// the unit of an interval is not.
	unit := len(lv.before) > 2 && interval(lv.before[len(lv.before)-3])
	aliased := (pp.keyword() && pp.up == "AS") ||
		(p.word && !p.keyword() && pp.ender() && pp.up != "*" && !unit)
	// A word that belongs to the clause's own tail, like an alias, has its
	// operand's operators behind it; a column star takes none.
	tail := aliased || (p.keyword() && !p.ender()) || p.up == "*"
	// last is the token before the caret where it is a keyword: a column may
	// be called `first` or `totals`.
	last := ""
	if p.keyword() {
		last = p.up
	}
	add := func(ws ...string) { words = append(words, ws...) }
	ops := func() {
		if !tail {
			add(kwOperators...)
		}
	}
	alias := func() {
		if !tail {
			add("AS")
			*own = true
		}
	}
	switch st.clause {
	case clauseWith:
		// Every item of a WITH is named, so the query starts only after a name.
		if tail {
			add("SELECT")
		} else {
			add("AS")
			ops()
		}
	case clauseSelect:
		alias()
		ops()
		add(later...)
	case clauseFrom:
		switch st.fromSub {
		case 'o':
			ops()
		case 't':
			// One source: its alias, then FINAL, then SAMPLE, in that order.
			ref := kwSince(lv.before, "FROM", "JOIN", ",")
			switch {
			case kwHas(ref, "SAMPLE"):
				if !kwHas(ref, "OFFSET") {
					add("OFFSET")
				}
			case kwHas(ref, "FINAL"):
				add("SAMPLE")
			default:
				alias()
				add("FINAL", "SAMPLE")
			}
			if st.join {
				add("ON", "USING")
			}
		}
		if !st.join {
			add(kwJoinOpen...)
			add(later...)
		}
	case clauseArrayJoin:
		alias()
		ops()
		add(later...)
	case clausePrewhere, clauseWhere, clauseHaving, clauseLimitBy:
		ops()
		add(later...)
	case clauseGroupBy:
		ops()
		switch last {
		case "TOTALS":
		case "ROLLUP", "CUBE":
			add("WITH TOTALS")
		default:
			add("WITH ROLLUP", "WITH CUBE", "WITH TOTALS")
		}
		add(later...)
	case clauseOrderBy:
		item := kwSince(lv.before, "BY", ",")
		if kwHas(item, "FILL") {
			// The item is being filled: its bounds and step, in their order.
			fill := kwSince(item, "FILL")
			if kwIs(p, "TO") || kwIs(p, "STEP") {
				return kwOperand, kwOperandOpen
			}
			switch {
			case kwHas(fill, "STEP"):
			case kwHas(fill, "TO"):
				add("STEP")
			case kwHas(fill, "FROM"):
				add("TO", "STEP")
			default:
				add("FROM", "TO", "STEP")
			}
			add(later...)
			return
		}
		ops()
		switch last {
		case "FIRST", "LAST":
			add("WITH FILL")
		case "ASC", "ASCENDING", "DESC", "DESCENDING":
			add("NULLS FIRST", "NULLS LAST", "WITH FILL")
		default:
			add("ASC", "DESC", "NULLS FIRST", "NULLS LAST", "WITH FILL")
		}
		add(later...)
	case clauseLimit:
		lim := kwSince(lv.before, "LIMIT")
		switch {
		case last == "TIES":
		case kwHas(lim, "OFFSET"), kwHas(lim, ","):
			// The offset is written, one way or the other.
		default:
			if !st.limitBy {
				add("BY")
			}
			add("OFFSET", "WITH TIES")
		}
		add(later...)
	case clauseSettings:
		// Behind a setting's name comes its `=`, which is no keyword; behind
		// its value the query may go on.
		if pp.up == "=" {
			add(later...)
		}
	case clauseFormat:
		// The format is named; nothing follows it here.
	default:
		pos = kwNowhere
	}
	return
}

// keywordItems renders keywords as candidates.
func keywordItems(words []string) (items []Item) {
	items = make([]Item, len(words))
	for i, w := range words {
		items[i] = Item{Text: w, Kind: ItemKeyword, Source: "grammar"}
	}
	return
}
