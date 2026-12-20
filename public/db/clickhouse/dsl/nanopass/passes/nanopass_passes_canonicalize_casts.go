package passes

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// CanonicalizeCasts rewrites all cast syntaxes to the canonical function form
// CAST(expr, 'Type'). Nested casts converge under fixpoint iteration: the outer
// cast is rewritten first (its expr span carried verbatim), then the re-parse
// canonicalises the inner one.
//
//	expr::Type            → CAST(expr, 'Type')
//	1.50::Type            → CAST('1.50', 'Type'), as the server reads it
//	CAST(expr AS Type)    → CAST(expr, 'Type')
//	CAST(expr, 'Type')    → CAST(expr, 'Type') (unchanged: function form, no columnTypeExpr child)
var CanonicalizeCasts = nanopass.LiftBodyPass(
	"CanonicalizeCasts",
	func(sql string) (string, error) { return rewriteNodes(sql, "CanonicalizeCasts", castRule) },
	nanopass.PassProperties{
		NeedsFixedPoint: true,
		Reads:           nanopass.RegionBody,
		Writes:          nanopass.RegionBody,
	},
)

// castRule rewrites one ColumnExprCast — covering both `expr::Type` and
// `CAST(expr AS Type)` — to CAST(expr, 'Type'). The already-canonical
// `CAST(expr, 'Type')` parses as a plain function call (not a ColumnExprCast),
// so it never reaches this rule; the typeText guard is a belt-and-suspenders for
// the same. Overlap with casts nested inside expr is avoided structurally:
// rewriteNodes skips the replaced node's subtree and the fixpoint re-parse picks
// the inner cast up on the next iteration.
func castRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	c, ok := node.(*grammar1.ColumnExprCastContext)
	if !ok {
		return "", false
	}
	// Both forms carry exactly one columnTypeExpr child and one expression
	// child; the rest are terminals (CAST, parens, AS, ::).
	var exprNode antlr.ParserRuleContext
	var typeText string
	for i := 0; i < c.GetChildCount(); i++ {
		child, isCtx := c.GetChild(i).(antlr.ParserRuleContext)
		if !isCtx {
			continue
		}
		if isColumnTypeExprNode(child) {
			if typeText == "" {
				typeText = typeTextOf(pr, child)
			}
			continue
		}
		if exprNode == nil {
			exprNode = child
		}
	}
	if exprNode == nil || typeText == "" {
		return "", false
	}
	// Enum types carry single-quoted member names (Enum8('a' = 1)), possibly
	// with their own escapes — escape the whole text, backslashes included, for
	// the single-quoted type string.
	operand := spanOf(pr, exprNode)
	if c.DOUBLE_COLON() != nil {
		if text, isText := castLiteralText(exprNode); isText {
			operand = marshalling.EscapeString(text)
		}
	}
	return callForm("CAST", operand, marshalling.EscapeString(typeText)), true
}

// castLiteralText returns the text ClickHouse casts for a number written
// directly before `::`, where casting the number instead gives another
// result: `1.50::String` is 1.50 and CAST(1.50, 'String') is 1.5. That is a
// number with a fraction or an exponent; a plain integer casts alike both
// ways and keeps its number form.
func castLiteralText(expr antlr.ParserRuleContext) (text string, isText bool) {
	lit, ok := expr.(*grammar1.ColumnExprLiteralContext)
	if !ok || lit.Literal() == nil {
		return "", false
	}
	num := lit.Literal().NumberLiteral()
	if num == nil || num.FloatingLiteral() == nil {
		return "", false
	}
	return strings.TrimPrefix(num.GetText(), "+"), true
}

// typeTextOf renders a columnTypeExpr as compact type text: its default-channel
// tokens concatenated, with one space kept between two tokens that would
// otherwise fuse into one word. GetText would drop that separator and turn a
// named tuple element `Tuple(a UInt8)` into the unknown type family `aUInt8`;
// the source span would carry comments and layout into the type string.
func typeTextOf(pr *nanopass.ParseResult, node antlr.ParserRuleContext) string {
	start, stop := node.GetStart(), node.GetStop()
	if start == nil || stop == nil {
		return node.GetText()
	}
	var b strings.Builder
	for i := start.GetTokenIndex(); i <= stop.GetTokenIndex(); i++ {
		tok := pr.TokenStream.Get(i)
		if tok.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		text := tok.GetText()
		if text == "" {
			continue
		}
		if b.Len() > 0 {
			prev := b.String()
			if isTypeWordByte(prev[len(prev)-1]) && isTypeWordByte(text[0]) {
				b.WriteByte(' ')
			}
		}
		b.WriteString(text)
	}
	return b.String()
}

func isTypeWordByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
