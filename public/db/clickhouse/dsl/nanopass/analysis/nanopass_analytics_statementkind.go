package analysis

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// KindE classifies a statement by what it does to server state.
//
// The zero value is KindUnknown, so a KindE that was never assigned can
// never be mistaken for a read.
type KindE uint8

const (
	// KindUnknown means the statement's kind could not be established. It
	// is NOT a synonym for "harmless": see [ClassifyStatementKind] for the
	// obligation it puts on callers.
	KindUnknown KindE = iota
	// KindReadOnly means the statement was proven to be a read.
	KindReadOnly
	// KindMutating means the statement was recognised as changing server
	// state — data, schema, session, or a running query.
	KindMutating
)

var AllKinds = []KindE{KindUnknown, KindReadOnly, KindMutating}

func (inst KindE) String() (name string) {
	switch inst {
	case KindReadOnly:
		name = "read-only"
	case KindMutating:
		name = "mutating"
	default:
		name = "unknown"
	}
	return
}

// readOnlyLeadingTokens are statement-leading keywords whose statements read
// server state without changing it, but which Grammar1 cannot parse (it
// covers the SELECT surface only). EXPLAIN is here because it reports on the
// statement it wraps rather than executing it.
var readOnlyLeadingTokens = map[int]struct{}{
	grammar1.ClickHouseLexerEXPLAIN:  {},
	grammar1.ClickHouseLexerSHOW:     {},
	grammar1.ClickHouseLexerDESCRIBE: {},
	grammar1.ClickHouseLexerDESC:     {},
	grammar1.ClickHouseLexerEXISTS:   {},
}

// mutatingLeadingTokens are statement-leading keywords that change data,
// schema, session state, or a running query. The list is not exhaustive —
// keywords the lexer does not tokenise (GRANT, BACKUP, UNDROP, …) arrive as
// identifiers and classify as KindUnknown, which callers must already treat
// as mutating, so a gap here is safe rather than silent.
var mutatingLeadingTokens = map[int]struct{}{
	grammar1.ClickHouseLexerINSERT:   {},
	grammar1.ClickHouseLexerCREATE:   {},
	grammar1.ClickHouseLexerDROP:     {},
	grammar1.ClickHouseLexerALTER:    {},
	grammar1.ClickHouseLexerRENAME:   {},
	grammar1.ClickHouseLexerATTACH:   {},
	grammar1.ClickHouseLexerDETACH:   {},
	grammar1.ClickHouseLexerTRUNCATE: {},
	grammar1.ClickHouseLexerOPTIMIZE: {},
	grammar1.ClickHouseLexerKILL:     {},
	grammar1.ClickHouseLexerSET:      {},
	grammar1.ClickHouseLexerUSE:      {},
	grammar1.ClickHouseLexerSYSTEM:   {},
	grammar1.ClickHouseLexerDELETE:   {},
	grammar1.ClickHouseLexerUPDATE:   {},
	grammar1.ClickHouseLexerMOVE:     {},
}

// ClassifyStatementKind reports whether sql reads server state, changes it,
// or could not be established either way.
//
// Consumers MUST treat KindUnknown exactly as they treat KindMutating.
// The classification is default-deny: it answers KindReadOnly only where a
// read is provable, so every path that cannot prove one — unparseable input,
// an unrecognised statement, an oversized payload — lands on KindUnknown and
// must not be granted read-only treatment. Boxer states the kind; what to do
// about it (refuse, reroute, fan out to every replica) is the caller's
// policy.
//
// The proof has two tiers, because Grammar1 parses the SELECT surface plus
// exactly one write shape:
//
//   - A successful Grammar1 parse proves a read — unless it is mutating under
//     [ClassifyQuerySecurity]: the INSERT wrapper, a leading non-`param_*` SET
//     prelude (which changes session state), or a state-changing scalar
//     function (such as `generateSerialID`). A `SET param_*` prelude binds a
//     query parameter rather than mutating session state, so it stays
//     read-only.
//   - Everything else is classified by its leading keyword, taken from the
//     lexer so comments and whitespace ahead of it are skipped correctly.
//     Only the two tables above are recognised; anything else is unknown.
//     The keyword speaks for one statement, so a read keyword with anything
//     after a semicolon, or joined to another by `PARALLEL WITH`, is
//     unknown too: `SHOW TABLES; DROP TABLE t` is not a read. A trailing semicolon, or a comment after one, is fine.
//
// Either tier holds only where the server reads the text as boxer's lexer
// does. A statement with a block comment that opens another inside it
// ([NestedBlockComment]) is not: ClickHouse nests block comments and the
// lexer does not, so the comment ends in different places and the server
// may run text the proof never read — `/* /* */ SHOW */ DROP TABLE t` leads
// with SHOW to the lexer and with DROP to the server. Such a statement is
// KindUnknown, however it parses.
//
// Total: no input errors, and no input is rejected.
func ClassifyStatementKind(sql string) (kind KindE) {
	pr, err := nanopass.Parse(sql)
	kind = statementKind(sql, pr, err)
	return
}

// statementKind is [ClassifyStatementKind] over a parse the caller already
// made, so a caller asking several questions of one statement parses once.
func statementKind(sql string, pr *nanopass.ParseResult, err error) (kind KindE) {
	if err == nil {
		if _, nested := NestedBlockComment(pr); nested {
			kind = KindUnknown
			return
		}
		sec, _, secErr := ClassifyQuerySecurity(pr)
		if secErr != nil {
			kind = KindUnknown
			return
		}
		if sec == QuerySecurityMutating {
			kind = KindMutating
			return
		}
		kind = KindReadOnly
		return
	}
	// The parse failed, so the read proof is unavailable. Fall back to the
	// leading keyword, under the same input bound Parse enforces — an input
	// past the guard is not worth lexing to answer "unknown".
	guardErr := nanopass.CheckInputGuards(sql)
	if guardErr != nil {
		kind = KindUnknown
		return
	}
	if _, nested := nestedBlockCommentIn(sql); nested {
		kind = KindUnknown
		return
	}
	kind = classifyFallback(sql)
	return
}

// classifyFallback classifies a statement that Grammar1 could not parse by
// scanning its default-channel tokens in one pass.
//
// Fail-closed throughout: the proof holds only when ClickHouse's lexer and
// boxer's lexer agree on the token stream. Any text the lexer cannot tokenise
// (such as a MySQL `#` comment, which could otherwise comment out a leading
// keyword or hide a quote/clause, or a typographic quote), a lone carriage
// return, a `$` heredoc delimiter, a second statement after a semicolon, or
// an `INTO OUTFILE` write clause invalidates a read-only classification.
func classifyFallback(sql string) (kind KindE) {
	if strings.Contains(strings.ReplaceAll(sql, "\r\n", "\n"), "\r") {
		return KindUnknown
	}
	lexer := grammar1.NewClickHouseLexer(antlr.NewInputStream(sql))
	// Classification is total and silent: undecodable input is an answer of
	// KindUnknown, not a diagnostic on stderr.
	lexer.RemoveErrorListeners()
	failed := &lexFailure{DefaultErrorListener: antlr.NewDefaultErrorListener()}
	lexer.AddErrorListener(failed)

	firstType := 0
	prevType := 0
	var prev antlr.Token
	ended := false
	hasIntoOutfile := false
	for {
		tok := lexer.NextToken()
		if tok == nil || tok.GetTokenType() == antlr.TokenEOF {
			break
		}
		if tok.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		tt := tok.GetTokenType()
		if firstType == 0 {
			if failed.seen {
				// Unlexable text appeared before the leading keyword (e.g.
				// `# SHOW\nDROP TABLE t`), so the server may read a different
				// statement entirely.
				return KindUnknown
			}
			firstType = tt
		}
		switch tt {
		case grammar1.ClickHouseLexerDOLLAR:
			return KindUnknown
		case grammar1.ClickHouseLexerSEMICOLON:
			ended = true
		default:
			if ended {
				return KindUnknown
			}
		}
		if prevType == grammar1.ClickHouseLexerINTO && tt == grammar1.ClickHouseLexerOUTFILE {
			hasIntoOutfile = true
		}
		if prev != nil && joinsStatements(prev, tok) {
			return KindUnknown
		}
		prev = tok
		prevType = tt
	}
	if firstType == 0 {
		return KindUnknown
	}
	if hasIntoOutfile {
		if failed.seen {
			return KindUnknown
		}
		return KindMutating
	}
	if _, isRead := readOnlyLeadingTokens[firstType]; isRead {
		if failed.seen {
			return KindUnknown
		}
		return KindReadOnly
	}
	if _, isMutating := mutatingLeadingTokens[firstType]; isMutating {
		if failed.seen {
			return KindUnknown
		}
		return KindMutating
	}
	return KindUnknown
}

// joinsStatements reports whether prev and next are the `PARALLEL WITH` that
// joins two statements. The server runs both, whatever the first one is: with
// `SHOW TABLES PARALLEL WITH DROP TABLE t` it answers with an error, and the
// table is gone.
func joinsStatements(prev antlr.Token, next antlr.Token) bool {
	return next.GetTokenType() == grammar1.ClickHouseLexerWITH && strings.EqualFold(prev.GetText(), "PARALLEL")
}

// lexFailure records that the lexer met text it could not tokenise.
type lexFailure struct {
	*antlr.DefaultErrorListener
	seen bool
}

func (inst *lexFailure) SyntaxError(_ antlr.Recognizer, _ any, _, _ int, _ string, _ antlr.RecognitionException) {
	inst.seen = true
}
