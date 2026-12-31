package analysis

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// introspected looks at a statement the grammar did not read and whose
// leading keyword says it reports on something rather than returning its
// rows. It recognises two shapes:
//
//   - a wrapper around a statement — `EXPLAIN [kind] [options] <statement>`
//     and `DESCRIBE [TABLE] (<statement>) [tail]` — for which inner is the
//     statement wrapped, with a DESCRIBE's trailing clauses appended so its
//     SETTINGS are classified with it (when body and tail do not parse together,
//     e.g. because both carry SETTINGS, it falls back to
//     `SELECT * FROM (body) tail`; callers still require inner to parse, so
//     unparseable tails fail closed);
//   - a question about a named object — `EXISTS …`, `DESCRIBE <name>`, or
//     `DESCRIBE TABLE <name>` — for which catalogue is true.
//
// ok is false for anything else, among them a DESCRIBE of a table function
// (it may reach beyond the endpoint, and nothing here reads its arguments),
// an EXPLAIN whose options name a mutating keyword, and a text holding a
// statement separator.
//
// A statement that joins another with PARALLEL WITH is none of these.
func introspected(sql string) (inner string, catalogue bool, ok bool) {
	if nanopass.CheckInputGuards(sql) != nil {
		return
	}
	var toks []antlr.Token
	ended := false
	for _, tok := range lexAllTokens(sql) {
		if tok.GetChannel() != antlr.TokenDefaultChannel || tok.GetTokenType() == antlr.TokenEOF {
			continue
		}
		tt := tok.GetTokenType()
		if tt == grammar1.ClickHouseLexerSEMICOLON {
			ended = true
			continue
		}
		if ended {
			// A second statement after a semicolon is never a single introspection.
			return
		}
		if len(toks) > 0 && toks[len(toks)-1].GetTokenType() == grammar1.ClickHouseLexerINTO && tt == grammar1.ClickHouseLexerOUTFILE {
			return
		}
		if len(toks) > 0 && joinsStatements(toks[len(toks)-1], tok) {
			return
		}
		toks = append(toks, tok)
	}
	if len(toks) < 2 {
		return
	}
	endRune := toks[len(toks)-1].GetStop() + 1
	firstParen := -1
	for i, tok := range toks {
		if tok.GetTokenType() == grammar1.ClickHouseLexerLPAREN {
			firstParen = i
			break
		}
	}
	switch toks[0].GetTokenType() {
	case grammar1.ClickHouseLexerEXISTS:
		return "", firstParen < 0, firstParen < 0
	case grammar1.ClickHouseLexerDESCRIBE, grammar1.ClickHouseLexerDESC:
		at := 1
		if toks[at].GetTokenType() == grammar1.ClickHouseLexerTABLE {
			at++
		}
		if at >= len(toks) {
			// Truncated `DESCRIBE TABLE` with no object name.
			return
		}
		if firstParen < 0 {
			return "", true, true
		}
		if firstParen != at {
			return
		}
		depth := 0
		for i := at; i < len(toks); i++ {
			switch toks[i].GetTokenType() {
			case grammar1.ClickHouseLexerLPAREN:
				depth++
			case grammar1.ClickHouseLexerRPAREN:
				depth--
			}
			if depth == 0 {
				body := strings.TrimSpace(sliceRuneRange(sql, toks[at].GetStop()+1, toks[i].GetStart()))
				tail := strings.TrimSpace(sliceRuneRange(sql, toks[i].GetStop()+1, endRune))
				if tail == "" {
					return body, false, true
				}
				// If body already ends with a SETTINGS clause or parenthesised union arm
				// and tail also carries SETTINGS, preserve the tail cleanly or wrap so
				// Grammar1 parses both inner and outer settings when possible.
				//
				// Joined by line breaks: the body may end in a line comment,
				// which would otherwise take the tail with it, unread.
				candidate := body + "\n" + tail
				if _, err := nanopass.Parse(candidate); err == nil {
					return candidate, false, true
				}
				wrapped := "SELECT * FROM (" + body + "\n) " + tail
				if _, err := nanopass.Parse(wrapped); err == nil {
					return wrapped, false, true
				}
				return candidate, false, true
			}
		}
		return
	case grammar1.ClickHouseLexerEXPLAIN:
		for i := 1; i < len(toks); i++ {
			tok := toks[i]
			switch tok.GetTokenType() {
			case grammar1.ClickHouseLexerSELECT, grammar1.ClickHouseLexerWITH, grammar1.ClickHouseLexerLPAREN:
				return strings.TrimSpace(sliceRuneRange(sql, tok.GetStart(), endRune)), false, true
			}
			if _, mutating := mutatingLeadingTokens[tok.GetTokenType()]; mutating {
				// EXPLAIN options use `key = value`, e.g. `EXPLAIN PLAN optimize = 1 SELECT ...`.
				if i+1 < len(toks) && toks[i+1].GetTokenType() == grammar1.ClickHouseLexerEQ_SINGLE {
					continue
				}
				return
			}
		}
	}
	return
}
