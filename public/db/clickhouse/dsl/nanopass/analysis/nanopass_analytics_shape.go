package analysis

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// shapeLiteral stands for one literal in a statement shape, and shapeRun for
// a comma-separated run of them.
const (
	shapeLiteral = "?"
	shapeRun     = "?,…"
)

// StatementShape is sql with what varies between two sends of the same
// statement taken out (ADR-0367 §SD4): every string and number literal reads
// `?`, a comma-separated run of literals reads `?,…` whatever its length,
// and comments and the layout of whitespace are gone. Two statements a
// program composes from one template with different inlined values have one
// shape.
//
// It works on tokens, not on a parse, so it answers for the statements the
// grammar does not read as well: a DDL statement has a shape. Identifiers
// are kept as written; a statement that interpolates a table name has one
// shape per table.
//
// Total: input past the parser's guards, or holding no token, has the empty
// shape.
func StatementShape(sql string) (shape string) {
	if nanopass.CheckInputGuards(sql) != nil {
		return
	}
	b := strings.Builder{}
	b.Grow(len(sql))
	// run counts the literals of the current run; pendingComma says a comma
	// followed the last of them and has not been written.
	run := 0
	pendingComma := false
	flush := func() {
		if run == 0 {
			return
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		if run == 1 {
			b.WriteString(shapeLiteral)
		} else {
			b.WriteString(shapeRun)
		}
		if pendingComma {
			b.WriteString(" ,")
		}
		run = 0
		pendingComma = false
	}
	toks := lexAllTokens(sql)
	// Filter to default-channel non-EOF tokens once so signed-number lookahead
	// is clean and avoids allocating a CommonTokenStream.
	def := make([]antlr.Token, 0, len(toks))
	for _, tok := range toks {
		if tok.GetChannel() == antlr.TokenDefaultChannel && tok.GetTokenType() != antlr.TokenEOF {
			def = append(def, tok)
		}
	}
	for i := 0; i < len(def); i++ {
		tok := def[i]
		tt := tok.GetTokenType()
		// A leading +/- directly before a number literal in a value position
		// (start of stream, or after '(', '[', ',', or an operator/keyword)
		// forms one signed numeric literal for shape folding (e.g. IN (-1, -2)).
		if (tt == grammar1.ClickHouseLexerDASH || tt == grammar1.ClickHouseLexerPLUS) &&
			i+1 < len(def) && isNumberToken(def[i+1]) &&
			(i == 0 || signStartsLiteral(def[i-1].GetTokenType())) {
			if run > 0 && !pendingComma {
				flush()
			}
			run++
			pendingComma = false
			i++ // consume the number token
			continue
		}
		switch tt {
		case grammar1.ClickHouseLexerSTRING_LITERAL,
			grammar1.ClickHouseLexerDECIMAL_LITERAL,
			grammar1.ClickHouseLexerFLOATING_LITERAL,
			grammar1.ClickHouseLexerHEXADECIMAL_LITERAL,
			grammar1.ClickHouseLexerOCTAL_LITERAL:
			if run > 0 && !pendingComma {
				// Two literals with no comma between them are not a list.
				flush()
			}
			run++
			pendingComma = false
			continue
		case grammar1.ClickHouseLexerCOMMA:
			if run > 0 && !pendingComma {
				pendingComma = true
				continue
			}
		}
		flush()
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(tok.GetText())
	}
	flush()
	shape = b.String()
	return
}

func isNumberToken(tok antlr.Token) bool {
	switch tok.GetTokenType() {
	case grammar1.ClickHouseLexerDECIMAL_LITERAL,
		grammar1.ClickHouseLexerFLOATING_LITERAL,
		grammar1.ClickHouseLexerHEXADECIMAL_LITERAL,
		grammar1.ClickHouseLexerOCTAL_LITERAL:
		return true
	}
	return false
}

func signStartsLiteral(prevType int) bool {
	switch prevType {
	case grammar1.ClickHouseLexerLPAREN,
		grammar1.ClickHouseLexerLBRACKET,
		grammar1.ClickHouseLexerCOMMA,
		grammar1.ClickHouseLexerEQ_SINGLE,
		grammar1.ClickHouseLexerEQ_DOUBLE,
		grammar1.ClickHouseLexerNOT_EQ,
		grammar1.ClickHouseLexerLT,
		grammar1.ClickHouseLexerLE,
		grammar1.ClickHouseLexerGT,
		grammar1.ClickHouseLexerGE,
		grammar1.ClickHouseLexerPLUS,
		grammar1.ClickHouseLexerDASH,
		grammar1.ClickHouseLexerASTERISK,
		grammar1.ClickHouseLexerSLASH,
		grammar1.ClickHouseLexerPERCENT,
		grammar1.ClickHouseLexerARROW,
		grammar1.ClickHouseLexerCOLON,
		grammar1.ClickHouseLexerQUERY,
		grammar1.ClickHouseLexerSELECT,
		grammar1.ClickHouseLexerWHERE,
		grammar1.ClickHouseLexerAND,
		grammar1.ClickHouseLexerOR,
		grammar1.ClickHouseLexerBETWEEN,
		grammar1.ClickHouseLexerTHEN,
		grammar1.ClickHouseLexerELSE,
		grammar1.ClickHouseLexerWHEN,
		grammar1.ClickHouseLexerLIMIT,
		grammar1.ClickHouseLexerOFFSET:
		return true
	}
	return false
}
