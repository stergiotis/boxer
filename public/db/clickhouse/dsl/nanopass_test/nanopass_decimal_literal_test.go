package nanopass_test

// A plain decimal such as 12.5 lexes as one FLOATING_LITERAL token, as in
// ClickHouse's own lexer. Read as the three tokens 12 . 5 it is also tuple
// element access (columnExpr DOT DECIMAL_LITERAL), an ambiguity that never
// resolves: prediction then read to the end of the enclosing list for every
// literal, and a values(...) list of decimals parsed in quadratic time.

import (
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
)

func lexDefaultChannel(sql string) (out []string) {
	lexer := grammar1.NewClickHouseLexer(antlr.NewInputStream(sql))
	for _, tok := range lexer.GetAllTokens() {
		if tok.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		out = append(out, lexer.SymbolicNames[tok.GetTokenType()]+":"+tok.GetText())
	}
	return
}

func TestDecimalLexesAsOneToken(t *testing.T) {
	cases := []struct {
		sql  string
		want []string
	}{
		{"12.5", []string{"FLOATING_LITERAL:12.5"}},
		{"0.05", []string{"FLOATING_LITERAL:0.05"}},
		{"1.5e3", []string{"FLOATING_LITERAL:1.5e3"}},
		// A dot before the number keeps it an integer, so chained tuple
		// access reads as in ClickHouse.
		{"x.1.2", []string{"IDENTIFIER:x", "DOT:.", "DECIMAL_LITERAL:1", "DOT:.", "DECIMAL_LITERAL:2"}},
		{"x. 1.2", []string{"IDENTIFIER:x", "DOT:.", "DECIMAL_LITERAL:1", "DOT:.", "DECIMAL_LITERAL:2"}},
		{"(1,2).1", []string{"LPAREN:(", "DECIMAL_LITERAL:1", "COMMA:,", "DECIMAL_LITERAL:2", "RPAREN:)", "DOT:.", "DECIMAL_LITERAL:1"}},
		// Forms this rule leaves to the parser.
		{"12.", []string{"DECIMAL_LITERAL:12", "DOT:."}},
		{"12. 5", []string{"DECIMAL_LITERAL:12", "DOT:.", "DECIMAL_LITERAL:5"}},
		{".5", []string{"DOT:.", "DECIMAL_LITERAL:5"}},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, lexDefaultChannel(c.sql), c.sql)
	}
}

func TestDecimalAndTupleAccessTrees(t *testing.T) {
	sexpr, clean := parseAtMode("SELECT x.1.2, 12.5, t. 1.5", antlr.PredictionModeLL)
	require.True(t, clean)
	assert.Contains(t, sexpr, "(columnExpr (columnExpr (columnExpr (columnIdentifier (nestedIdentifier (identifier x)))) . 1) . 2)")
	assert.Contains(t, sexpr, "(floatingLiteral 12.5)")
	assert.Contains(t, sexpr, "(columnExpr (columnExpr (columnExpr (columnIdentifier (nestedIdentifier (identifier t)))) . 1) . 5)")
}

// lookaheadCounter counts the parser's lookahead calls, which grow with the
// square of the list length when prediction scans to the end of it.
type lookaheadCounter struct {
	*antlr.CommonTokenStream
	n int
}

func (inst *lookaheadCounter) LA(i int) int {
	inst.n++
	return inst.CommonTokenStream.LA(i)
}

func (inst *lookaheadCounter) LT(k int) antlr.Token {
	inst.n++
	return inst.CommonTokenStream.LT(k)
}

func lookaheadForDecimalList(t *testing.T, rows int) int {
	var b strings.Builder
	b.WriteString("SELECT * FROM values('a Float64'")
	for range rows {
		b.WriteString(", 12.5")
	}
	b.WriteString(")")
	lexer := grammar1.NewClickHouseLexer(antlr.NewInputStream(b.String()))
	stream := &lookaheadCounter{CommonTokenStream: antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)}
	parser := grammar1.NewClickHouseParserGrammar1(stream)
	parser.RemoveErrorListeners()
	listener := &dirtyListener{}
	parser.AddErrorListener(listener)
	parser.GetInterpreter().SetPredictionMode(antlr.PredictionModeSLL)
	parser.QueryStmt()
	require.False(t, listener.dirty)
	return stream.n
}

func TestDecimalListLookaheadIsLinear(t *testing.T) {
	small := lookaheadForDecimalList(t, 200)
	large := lookaheadForDecimalList(t, 800)
	// Linear: about 4x. Quadratic, as before the lexer change: about 16x.
	assert.Less(t, large, 6*small, "lookahead calls: %d for 200 rows, %d for 800", small, large)
}
