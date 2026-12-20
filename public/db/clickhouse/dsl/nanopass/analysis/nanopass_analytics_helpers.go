package analysis

import (
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

func isGrammar1Tree(pr *nanopass.ParseResult) bool {
	if pr == nil || pr.Tree == nil {
		return false
	}
	_, ok := pr.Tree.(*grammar1.QueryStmtContext)
	return ok
}

func requireGrammar1Tree(pr *nanopass.ParseResult, caller string) error {
	if pr == nil || pr.Tree == nil {
		return eb.Build().Str("caller", caller).Errorf("nil parse result")
	}
	if _, ok := pr.Tree.(*grammar1.QueryStmtContext); !ok {
		return eb.Build().Str("caller", caller).Type("tree", pr.Tree).Errorf("parse result is not a grammar1 tree")
	}
	return nil
}

// lexAllTokens tokenises sql with grammar1's lexer with error listeners removed.
func lexAllTokens(sql string) []antlr.Token {
	lexer := grammar1.NewClickHouseLexer(antlr.NewInputStream(sql))
	lexer.RemoveErrorListeners()
	return lexer.GetAllTokens()
}

// runeRange converts the inclusive rune offsets ANTLR reports into a
// half-open byte range of source; an offset outside it yields an empty range.
func runeRange(source string, startRune int, stopRune int) (r nanopass.SourceRange) {
	if startRune < 0 || stopRune < startRune {
		return
	}
	ascii := true
	for i := 0; i < len(source); i++ {
		if source[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		if startRune >= len(source) {
			return
		}
		end := stopRune + 1
		if end > len(source) {
			end = len(source)
		}
		return nanopass.SourceRange{Start: startRune, End: end}
	}
	runeIdx := 0
	foundStart := false
	for byteIdx := range source {
		if runeIdx == startRune {
			r.Start = byteIdx
			foundStart = true
		}
		if runeIdx == stopRune {
			_, size := utf8.DecodeRuneInString(source[byteIdx:])
			r.End = byteIdx + size
			return
		}
		runeIdx++
	}
	if foundStart {
		r.End = len(source)
		return
	}
	return nanopass.SourceRange{}
}

// sliceRuneRange slices source by a half-open rune interval [startRune, endRune).
func sliceRuneRange(source string, startRune int, endRune int) string {
	if endRune <= startRune {
		return ""
	}
	r := runeRange(source, startRune, endRune-1)
	if r.Empty() {
		return ""
	}
	return source[r.Start:r.End]
}
