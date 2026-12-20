package passes

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// Precedence mirrors the columnExpr alternative order in Grammar1: an
// EARLIER alternative binds TIGHTER. BETWEEN and the ternary operator are
// the last operator alternatives — they bind looser than OR (verified by
// parse trees: `a BETWEEN b AND c OR d` ≡ `a BETWEEN b AND (c OR d)`,
// `a ? b : c OR d` ≡ `a ? b : (c OR d)`).
const (
	precAlias      int32 = -1
	precTernary    int32 = 0
	precBetween    int32 = 1
	precOr         int32 = 2
	precAnd        int32 = 3
	precNot        int32 = 4
	precIsNull     int32 = 5
	precComparison int32 = 6
	precConcat     int32 = 7
	precAddSub     int32 = 8
	precMulDiv     int32 = 9
	precNegate     int32 = 10
	precAtom       int32 = 99
)

func exprPrecedence(ctx antlr.ParserRuleContext) int32 {
	switch c := ctx.(type) {
	case *grammar1.ColumnExprAliasContext:
		return precAlias
	case *grammar1.ColumnExprTernaryOpContext:
		return precTernary
	case *grammar1.ColumnExprBetweenContext:
		return precBetween
	case *grammar1.ColumnExprOrContext:
		return precOr
	case *grammar1.ColumnExprAndContext:
		return precAnd
	case *grammar1.ColumnExprNotContext:
		return precNot
	case *grammar1.ColumnExprIsNullContext:
		return precIsNull
	case *grammar1.ColumnExprPrecedence3Context:
		return precComparison
	case *grammar1.ColumnExprPrecedence2Context:
		if c.CONCAT() != nil {
			return precConcat
		}
		return precAddSub
	case *grammar1.ColumnExprPrecedence1Context:
		return precMulDiv
	case *grammar1.ColumnExprNegateContext:
		return precNegate
	}
	return precAtom
}

func findColumnExprParent(node antlr.ParserRuleContext) antlr.ParserRuleContext {
	current := node.GetParent()
	for current != nil {
		ctx, ok := current.(antlr.ParserRuleContext)
		if !ok {
			break
		}
		switch ctx.GetRuleIndex() {
		case grammar1.ClickHouseParserGrammar1RULE_columnExpr:
			if _, isParens := ctx.(*grammar1.ColumnExprParensContext); !isParens {
				return ctx
			}
		default:
			return nil
		}
		current = ctx.GetParent()
	}
	return nil
}

// outermostParenChild climbs through enclosing ColumnExprParensContext nodes to
// return the direct child of parent that contains parenNode.
func outermostParenChild(parenNode antlr.ParserRuleContext, parent antlr.ParserRuleContext) antlr.ParserRuleContext {
	cur := parenNode
	for cur != nil {
		p := cur.GetParent()
		if p == parent {
			return cur
		}
		prc, ok := p.(antlr.ParserRuleContext)
		if !ok {
			break
		}
		if _, isParens := prc.(*grammar1.ColumnExprParensContext); !isParens {
			break
		}
		cur = prc
	}
	return parenNode
}

func isLeftOperand(parenNode antlr.ParserRuleContext, parent antlr.ParserRuleContext) bool {
	target := outermostParenChild(parenNode, parent)
	for i := 0; i < parent.GetChildCount(); i++ {
		child := parent.GetChild(i)
		if child == nil {
			continue
		}
		rctx, ok := child.(antlr.ParserRuleContext)
		if !ok {
			continue
		}
		if rctx.GetRuleIndex() == grammar1.ClickHouseParserGrammar1RULE_columnExpr {
			return rctx == target
		}
	}
	return false
}

func isINRightOperand(parenNode antlr.ParserRuleContext, parent antlr.ParserRuleContext) bool {
	cmp, ok := parent.(*grammar1.ColumnExprPrecedence3Context)
	if !ok {
		return false
	}

	{ // Check if this comparison involves IN
		hasIN := false
		for i := 0; i < cmp.GetChildCount(); i++ {
			child := cmp.GetChild(i)
			tn, ok := child.(antlr.TerminalNode)
			if !ok {
				continue
			}
			if tn.GetSymbol().GetTokenType() == grammar1.ClickHouseParserGrammar1IN {
				hasIN = true
				break
			}
		}
		if !hasIN {
			return false
		}
	}

	{ // The right operand is the last ColumnExpr child
		exprs := cmp.AllColumnExpr()
		if len(exprs) < 2 {
			return false
		}
		target := outermostParenChild(parenNode, parent)
		rightExpr := exprs[len(exprs)-1]
		return rightExpr == target
	}
}

func canRemoveParens(pr *nanopass.ParseResult, inner antlr.ParserRuleContext, parent antlr.ParserRuleContext, parenNode antlr.ParserRuleContext) bool {
	if isINRightOperand(parenNode, parent) {
		return false
	}

	// `::` casts the text of a number written directly before it:
	// `(-1)::UInt8` is 255 and `-1::UInt8` an error, `(1.50)::String` is 1.5
	// and `1.50::String` is 1.50.
	if cast, isCast := parent.(*grammar1.ColumnExprCastContext); isCast && cast.DOUBLE_COLON() != nil {
		if _, isText := castLiteralText(inner); isText || startsWithSign(inner) {
			return false
		}
	}

	// Guard against creating "--" comment syntax or ambiguous operator sequences.
	// If the parent is unary minus and the inner starts with minus, keep parens: -(-x), -(-1)
	if _, isParentNegate := parent.(*grammar1.ColumnExprNegateContext); isParentNegate {
		if innerStartsWithMinus(inner) {
			return false
		}
	}

	// Same hazard with binary minus when the source has no whitespace:
	// a-(-5) → a--5 starts a line comment. Keep the parens whenever the
	// token immediately before '(' is a dash and the inner starts with one.
	if innerStartsWithMinus(inner) && dashPrecedesParen(pr, parenNode) {
		return false
	}

	// BETWEEN owns an AND inside its own syntax; removing parens around its
	// operands can hand that AND to the wrong owner (`a BETWEEN (b AND c)
	// AND d` reparses with a different middle operand). Only atoms are safe.
	if _, isParentBetween := parent.(*grammar1.ColumnExprBetweenContext); isParentBetween {
		return exprPrecedence(inner) == precAtom
	}

	// If the inner is unary minus and it's NOT the left operand of a binary operator,
	// keep parens to avoid ambiguous sequences like "a + -b" or "a * -b"
	if _, isInnerNegate := inner.(*grammar1.ColumnExprNegateContext); isInnerNegate {
		if !isLeftOperand(parenNode, parent) {
			return false
		}
	}

	innerPrec := exprPrecedence(inner)
	parentPrec := exprPrecedence(parent)

	// Grammar1 puts `||` and `+`/`-` in the same left-associative Precedence2
	// production, whereas ClickHouse binds `+`/`-` tighter than `||`. Never
	// remove parens across a `||` / (`+`|`-`) boundary so Grammar1 and
	// ClickHouse agree on the parsed tree.
	if (innerPrec == precConcat && parentPrec == precAddSub) ||
		(innerPrec == precAddSub && parentPrec == precConcat) {
		return false
	}

	if innerPrec > parentPrec {
		return true
	}

	if innerPrec == parentPrec {
		// Ternary is right-associative; comparisons (`=`, `<`, `IN`, `LIKE`, …)
		// are non-associative in ClickHouse (`a = b = c` is a syntax error).
		switch parent.(type) {
		case *grammar1.ColumnExprTernaryOpContext,
			*grammar1.ColumnExprPrecedence3Context,
			*grammar1.ColumnExprAliasContext:
			return false
		}
		return isLeftOperand(parenNode, parent)
	}

	return false
}

// startsWithDot reports an expression such as `.5 < a`. ClickHouse does not
// read `.5` straight after a word: `WHERE (.5 < a)` is valid and
// `WHERE .5 < a` is not.
func startsWithDot(ctx antlr.ParserRuleContext) bool {
	start := ctx.GetStart()
	return start != nil && strings.HasPrefix(start.GetText(), ".")
}

func startsWithSign(ctx antlr.ParserRuleContext) bool {
	start := ctx.GetStart()
	return start != nil && (start.GetText() == "-" || start.GetText() == "+")
}

// innerStartsWithMinus returns true if the first token of the expression is a minus sign.
// This covers both ColumnExprNegate (-expr) and negative literals (-1).
func innerStartsWithMinus(ctx antlr.ParserRuleContext) bool {
	startTok := ctx.GetStart()
	return startTok != nil && startTok.GetText() == "-"
}

// dashPrecedesParen reports whether the token immediately before the
// paren expression's '(' — with no intervening hidden tokens — is a dash.
// A directly adjacent run of '(' is skipped: the same walk may delete those
// enclosing parens, so `2-((-5))` must still see the dash before the inner
// paren. Skipping a '(' that survives only keeps a redundant pair.
func dashPrecedesParen(pr *nanopass.ParseResult, parenNode antlr.ParserRuleContext) bool {
	lparen := parenNode.GetStart()
	if lparen == nil {
		return false
	}
	for idx := lparen.GetTokenIndex() - 1; idx >= 0; idx-- {
		switch pr.TokenStream.Get(idx).GetTokenType() {
		case grammar1.ClickHouseLexerLPAREN:
			continue
		case grammar1.ClickHouseLexerDASH:
			return true
		}
		return false
	}
	return false
}

// RemoveRedundantParens removes parentheses that are unnecessary given
// operator precedence.
var RemoveRedundantParens = nanopass.LiftBodyPass(
	"RemoveRedundantParens",
	removeRedundantParensImpl,
	nanopass.PassProperties{
		Idempotent: true,
		Reads:      nanopass.RegionBody,
		Writes:     nanopass.RegionBody,
	},
)

func removeRedundantParensImpl(sql string) (result string, err error) {
	pr, err := nanopass.Parse(sql)
	if err != nil {
		err = eh.Errorf("RemoveRedundantParens: %w", err)
		return
	}
	rw := nanopass.NewRewriter(pr)

	toDelete := make(map[int]bool, 8)
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		paren, ok := ctx.(*grammar1.ColumnExprParensContext)
		if !ok {
			return true
		}

		innerExpr := paren.ColumnExpr()
		if innerExpr == nil {
			return true
		}
		inner, ok := innerExpr.(antlr.ParserRuleContext)
		if !ok {
			return true
		}

		// A paren directly wrapping another paren is always redundant: if the
		// inner expression still needs parens against parent, the inner paren
		// pair will stay; if it does not, both pairs are deleted in one pass.
		_, wrapsParen := inner.(*grammar1.ColumnExprParensContext)
		parent := findColumnExprParent(paren)
		if wrapsParen || !startsWithDot(inner) && (parent == nil || canRemoveParens(pr, inner, parent, paren)) {
			if lp := paren.LPAREN(); lp != nil {
				toDelete[lp.GetSymbol().GetTokenIndex()] = true
			}
			if rp := paren.RPAREN(); rp != nil {
				toDelete[rp.GetSymbol().GetTokenIndex()] = true
			}
		}

		return true
	})

	if len(toDelete) == 0 {
		result = sql
		return
	}

	// Process contiguous runs of deleted tokens together so deleting nested
	// parens like `SELECT ((a))FROM t` or `1/(/* c */ 2)` inserts one space
	// iff the surviving left and right neighbours would otherwise fuse.
	n := pr.TokenStream.Size()
	for i := 0; i < n; {
		if !toDelete[i] {
			i++
			continue
		}
		runStart := i
		for i < n && toDelete[i] {
			i++
		}
		runEnd := i - 1
		needSpace := textsWouldFuse(adjacentTokenText(pr, runStart-1), adjacentTokenText(pr, runEnd+1))
		for j := runStart; j <= runEnd; j++ {
			if needSpace && j == runStart {
				nanopass.ReplaceToken(rw, j, " ")
			} else {
				nanopass.DeleteToken(rw, j)
			}
		}
	}

	result = nanopass.GetText(rw)
	return
}
