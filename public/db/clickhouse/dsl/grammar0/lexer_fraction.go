package grammar0

import "github.com/antlr4-go/antlr/v4"

// fractionMayFollow is the FLOATING_LITERAL predicate that lets a plain
// decimal such as 12.5 lex as one token. It is false when the nearest
// non-blank character before the token is a dot, so that x.1.2 stays two tuple
// accesses, as in ClickHouse's lexer, which looks at the previous significant
// token. A dot there is always a DOT token, since 12. on its own still lexes
// as DECIMAL_LITERAL DOT. Unlike ClickHouse, a comment between the dot and the
// number is not skipped: x./**/1.2 reads as x . 1.2.
//
// The predicate sits after DEC_DIGIT+ DOT rather than at the rule's left edge:
// there it would keep every token start out of the lexer's DFA cache.
func (l *ClickHouseLexer) fractionMayFollow() bool {
	input := l.GetInputStream()
	for i := l.TokenStartCharIndex - 1; i >= 0; i-- {
		switch input.GetTextFromInterval(antlr.NewInterval(i, i)) {
		case " ", "\t", "\r", "\n":
			continue
		case ".":
			return false
		default:
			return true
		}
	}
	return true
}
