package passes

import (
	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// CanonicalizeCaseConditionals converts CASE expressions to ClickHouse
// function calls. Rewrites outermost CASE nodes per invocation — declares
// NeedsFixedPoint for nested CASE convergence.
//
// CASE transformations:
//
//	Searched CASE (no operand, multiple branches):
//	  CASE WHEN c1 THEN r1 WHEN c2 THEN r2 ELSE d END
//	  → multiIf(c1, r1, c2, r2, d)
//
//	Searched CASE (no operand, single branch):
//	  CASE WHEN c THEN r ELSE d END → if(c, r, d)
//	  CASE WHEN c THEN r END        → if(c, r, NULL)
//
//	Simple CASE (with operand):
//	  CASE x WHEN v1 THEN r1 WHEN v2 THEN r2 ELSE d END
//	  → caseWithExpression(x, v1, r1, v2, r2, d)
//
//	  CASE x WHEN v1 THEN r1 END
//	  → caseWithExpression(x, v1, r1, NULL)
//
// multiIf normalization (token-level):
//
//	multiIf(c, r, d) with exactly 3 arguments → if(c, r, d)
//
// All three function names (if, multiIf, caseWithExpression) are real
// ClickHouse functions, so the output is valid ClickHouse SQL verifiable via
// EXPLAIN SYNTAX.
var CanonicalizeCaseConditionals = nanopass.LiftBodyPass(
	"CanonicalizeCaseConditionals",
	func(sql string) (string, error) {
		return rewriteNodes(sql, "CanonicalizeCaseConditionals", caseConditionalRule)
	},
	nanopass.PassProperties{
		NeedsFixedPoint: true,
		Reads:           nanopass.RegionBody,
		Writes:          nanopass.RegionBody,
	},
)

// caseConditionalRule rewrites a CASE expression to its function form
// (if / multiIf / caseWithExpression). rewriteNodes walks top-down and skips
// the matched subtree; nested CASE expressions inside kept spans are handled
// on subsequent fixpoint iterations (ADR-0098). multiIf(c, r, d) with exactly
// three arguments is narrowed to if() by the separate CanonicalizeMultiIf pass.
func caseConditionalRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	c, ok := node.(*grammar1.ColumnExprCaseContext)
	if !ok {
		return "", false
	}
	return buildCaseReplacement(pr, c), true
}

// CanonicalizeMultiIf normalizes multiIf(c, r, d) with exactly 3 arguments to
// if(c, r, d). Separate pass because it needs to count function arguments,
// which requires the CST to reflect the current state (after
// CanonicalizeCaseConditionals has been applied). Run this after
// CanonicalizeCaseConditionals in a Sequence.
var CanonicalizeMultiIf = nanopass.LiftBodyPass(
	"CanonicalizeMultiIf",
	canonicalizeMultiIfImpl,
	nanopass.PassProperties{
		Idempotent: true,
		Reads:      nanopass.RegionBody,
		Writes:     nanopass.RegionBody,
	},
)

func canonicalizeMultiIfImpl(sql string) (result string, err error) {
	pr, err := nanopass.Parse(sql)
	if err != nil {
		err = eh.Errorf("CanonicalizeMultiIf: %w", err)
		return
	}
	rw := nanopass.NewRewriter(pr)

	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		c, ok := ctx.(*grammar1.ColumnExprFunctionContext)
		if !ok {
			return true
		}
		rewriteMultiIfToIf(rw, c)
		return true
	})

	result = nanopass.GetText(rw)
	return
}

// rewriteMultiIfToIf checks if a non-parametric, non-DISTINCT, non-FILTER
// function call is multiIf with exactly 3 arguments and rewrites it to if
// (preserving canonical double-quoting when the original name was quoted).
func rewriteMultiIfToIf(rw *antlr.TokenStreamRewriter, ctx *grammar1.ColumnExprFunctionContext) {
	if ctx.FilterClause() != nil || ctx.DISTINCT() != nil || ctx.ColumnExprList() != nil {
		return
	}
	nameIdent, ok := ctx.Identifier().(*grammar1.IdentifierContext)
	if !ok || nameIdent == nil {
		return
	}
	rawName := nameIdent.GetText()
	if nanopass.NormalizeCallName(rawName) != "multiif" {
		return
	}

	argList, ok := ctx.ColumnArgList().(*grammar1.ColumnArgListContext)
	if !ok || argList == nil || len(argList.AllColumnArgExpr()) != 3 {
		return
	}

	repl := "if"
	if len(rawName) >= 2 && (rawName[0] == '"' || rawName[0] == '`') {
		repl = `"if"`
	}
	nanopass.ReplaceToken(rw, nameIdent.GetStart().GetTokenIndex(), repl)
}

// buildCaseReplacement renders the function-call form of a single (leaf) CASE
// expression. Returned as text for the rewrite driver to splice; operand and
// branch expressions are carried verbatim from their original spans.
func buildCaseReplacement(pr *nanopass.ParseResult, ctx *grammar1.ColumnExprCaseContext) (replacement string) {
	type stateE int
	const (
		stateStart stateE = iota
		stateOperand
		stateWhen
		stateThen
		stateElse
	)
	state := stateStart

	var operandText string
	hasOperand := false
	hasElse := false

	type whenThen struct {
		when string
		then string
	}
	pairs := make([]whenThen, 0, 4)
	var currentWhen string
	var elseText string

	for i := 0; i < ctx.GetChildCount(); i++ {
		child := ctx.GetChild(i)

		if term, ok := child.(*antlr.TerminalNodeImpl); ok {
			tt := term.GetSymbol().GetTokenType()
			switch tt {
			case grammar1.ClickHouseLexerCASE:
				state = stateOperand
			case grammar1.ClickHouseLexerWHEN:
				state = stateWhen
			case grammar1.ClickHouseLexerTHEN:
				state = stateThen
			case grammar1.ClickHouseLexerELSE:
				state = stateElse
			case grammar1.ClickHouseLexerEND:
				// done
			}
			continue
		}

		if ce, ok := child.(grammar1.IColumnExprContext); ok {
			exprText := nanopass.NodeText(pr, ce.(antlr.ParserRuleContext))
			switch state {
			case stateOperand:
				hasOperand = true
				operandText = exprText
			case stateWhen:
				currentWhen = exprText
			case stateThen:
				pairs = append(pairs, whenThen{when: currentWhen, then: exprText})
			case stateElse:
				hasElse = true
				elseText = exprText
			}
		}
	}

	// Compute default value
	defaultVal := "NULL"
	if hasElse {
		defaultVal = elseText
	}

	if hasOperand {
		// Simple CASE → caseWithExpression(operand, v1, r1, v2, r2, ..., default)
		args := make([]string, 0, 2+2*len(pairs))
		args = append(args, operandText)
		for _, pair := range pairs {
			args = append(args, pair.when, pair.then)
		}
		args = append(args, defaultVal)
		return callForm("caseWithExpression", args...)
	}
	if len(pairs) == 1 {
		// Searched CASE with single branch → if(condition, result, default)
		return callForm("if", pairs[0].when, pairs[0].then, defaultVal)
	}
	// Searched CASE with multiple branches → multiIf(c1, r1, c2, r2, ..., default)
	args := make([]string, 0, 1+2*len(pairs))
	for _, pair := range pairs {
		args = append(args, pair.when, pair.then)
	}
	args = append(args, defaultVal)
	return callForm("multiIf", args...)
}
