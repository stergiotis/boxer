package passes

import (
	"math"
	"strconv"
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ConstructorFormE controls the canonical direction.
type ConstructorFormE int8

const (
	// ConstructorFormLiteral canonicalizes to syntax form.
	//
	//   tuple(1,2) → (1,2)
	//   array(1,2) → [1,2]
	//   tupleElement(t,1) → t.1
	//   arrayElement(arr,1) → arr[1]
	ConstructorFormLiteral ConstructorFormE = 1

	// ConstructorFormFunction canonicalizes to function form.
	//
	//   (1,2) → tuple(1,2)
	//   [1,2] → array(1,2)
	//   t.1 → tupleElement(t,1)
	//   arr[1] → arrayElement(arr,1)
	ConstructorFormFunction ConstructorFormE = 2
)

// CanonicalizeConstructors returns a Pass that normalizes tuple and array
// construction and access syntax to the chosen canonical form, in both column
// expressions and SETTINGS values. Nested constructors require fixpoint
// convergence — declares NeedsFixedPoint. The direction selects a rule set; one
// walk applies it (vs. the prior four).
func CanonicalizeConstructors(form ConstructorFormE) nanopass.Pass {
	var rules []nodeRule
	switch form {
	case ConstructorFormLiteral:
		rules = []nodeRule{columnFuncToLiteralRule, settingFuncToLiteralRule, settingFuncEmptyToLiteralRule}
	case ConstructorFormFunction:
		rules = []nodeRule{
			tupleToFunctionRule, arrayToFunctionRule,
			tupleAccessToFunctionRule, tupleAccessNamedToFunctionRule, arrayAccessToFunctionRule,
			settingArrayToFunctionRule, settingTupleToFunctionRule, settingEmptyArrayToFunctionRule,
		}
	}
	return nanopass.LiftBodyPass(
		"CanonicalizeConstructors",
		func(sql string) (string, error) {
			if rules == nil {
				return "", eb.Build().Int("form", int(form)).Errorf("unknown constructor form")
			}
			return rewriteNodes(sql, "CanonicalizeConstructors", rules...)
		},
		nanopass.PassProperties{
			NeedsFixedPoint: true,
			Reads:           nanopass.RegionBody,
			Writes:          nanopass.RegionBody,
		},
	)
}

// --- ToLiteral direction: function → syntax ---

// columnFuncToLiteralRule lowers tuple/array constructor and element-access
// function calls to their literal spellings.
func columnFuncToLiteralRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	fn, ok := node.(*grammar1.ColumnExprFunctionContext)
	if !ok || fn.FilterClause() != nil || fn.DISTINCT() != nil || fn.ColumnExprList() != nil {
		return "", false
	}
	switch nanopass.NormalizeCallName(fn.Identifier().GetText()) {
	case "tuple":
		// tuple() has no literal spelling ("()" does not parse) and tuple(x)
		// would collapse to scalar parens "(x)" — both stay in function form.
		if args := extractFunctionArgs(pr, fn); len(args) < 2 {
			return "", false
		}
		return "(" + nanopass.NodeText(pr, fn.ColumnArgList().(antlr.ParserRuleContext)) + ")", true
	case "array":
		argList := fn.ColumnArgList()
		if argList == nil {
			return "[]", true
		}
		return "[" + nanopass.NodeText(pr, argList.(antlr.ParserRuleContext)) + "]", true
	case "tupleelement":
		// Only a positional 1-based positive decimal index has a literal
		// spelling: `t.'name'` does not parse, `t.01` is octal, and `t.name`
		// on an identifier reads as a qualified column.
		args := extractFunctionArgs(pr, fn)
		if len(args) != 2 || !isPositiveTupleIndex(args[1]) {
			return "", false
		}
		base, ok := postfixOperandText(pr, fn)
		if !ok {
			return "", false
		}
		return base + "." + args[1], true
	case "arrayelement":
		args := extractFunctionArgs(pr, fn)
		if len(args) != 2 {
			return "", false
		}
		base, ok := postfixOperandText(pr, fn)
		if !ok {
			return "", false
		}
		return base + "[" + args[1] + "]", true
	}
	return "", false
}

// postfixOperandText returns the first argument of fn spelled so that a
// postfix `.N` or `[i]` binds to all of it: an operator-shaped expression is
// parenthesised (`arrayElement(a + b, 1)` → `(a + b)[1]`, not `a + b[1]`).
// A lambda argument has no postfix spelling and reports false.
func postfixOperandText(pr *nanopass.ParseResult, fn *grammar1.ColumnExprFunctionContext) (string, bool) {
	argList, ok := fn.ColumnArgList().(*grammar1.ColumnArgListContext)
	if !ok {
		return "", false
	}
	for i := 0; i < argList.GetChildCount(); i++ {
		argExpr, ok := argList.GetChild(i).(*grammar1.ColumnArgExprContext)
		if !ok {
			continue
		}
		expr := argExpr.ColumnExpr()
		if expr == nil {
			return "", false
		}
		text := nanopass.NodeText(pr, expr.(antlr.ParserRuleContext))
		switch expr.(type) {
		case *grammar1.ColumnExprIdentifierContext, *grammar1.ColumnExprFunctionContext,
			*grammar1.ColumnExprParensContext, *grammar1.ColumnExprTupleContext,
			*grammar1.ColumnExprArrayContext, *grammar1.ColumnExprArrayAccessContext,
			*grammar1.ColumnExprTupleAccessContext, *grammar1.ColumnExprTupleAccessNamedContext,
			*grammar1.ColumnExprSubqueryContext, *grammar1.ColumnExprParamSlotContext:
			return text, true
		}
		return "(" + text + ")", true
	}
	return "", false
}

func isPositiveTupleIndex(s string) bool {
	if len(s) == 0 || s[0] < '1' || s[0] > '9' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func settingFuncToLiteralRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	c, ok := node.(*grammar1.SettingFunctionContext)
	if !ok {
		return "", false
	}
	vals := settingValues(pr, c)
	values := strings.Join(vals, ", ")
	switch settingFuncName(c) {
	case "array":
		return "[" + values + "]", true
	case "tuple":
		// SettingTuple requires at least two elements; a single-element
		// tuple(x) has no literal spelling in SETTINGS.
		if len(vals) < 2 {
			return "", false
		}
		return "(" + values + ")", true
	}
	return "", false
}

func settingFuncEmptyToLiteralRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	c, ok := node.(*grammar1.SettingFunctionEmptyContext)
	if !ok {
		return "", false
	}
	if settingFuncName(c) == "array" {
		return "[]", true
	}
	// tuple() with 0 args is not valid as a literal — leave as-is.
	return "", false
}

// --- ToFunction direction: syntax → function ---

// tupleToFunctionRule lowers a tuple syntactic form to its function call.
// Flat, homogeneous IN-list arguments (`x IN (1, 2, 3)`) are rewritten as
// `array(...)` so downstream passes (e.g. ExtractLiterals) emit Array-typed
// parameters. Tuple-LHS comparisons (`(a, b) IN ((1, 2), (3, 4))`) and
// heterogeneous literal lists (`x IN (1, 'a')`) stay `tuple(...)`.
func tupleToFunctionRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	c, ok := node.(*grammar1.ColumnExprTupleContext)
	if !ok {
		return "", false
	}
	inner := columnExprListText(pr, c)
	if isINTupleArg(c) {
		return "array(" + inner + ")", true
	}
	return "tuple(" + inner + ")", true
}

func arrayToFunctionRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	c, ok := node.(*grammar1.ColumnExprArrayContext)
	if !ok {
		return "", false
	}
	return "array(" + columnExprListText(pr, c) + ")", true
}

func tupleAccessToFunctionRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	// ColumnExprTupleAccess: columnExpr . DECIMAL_LITERAL
	c, ok := node.(*grammar1.ColumnExprTupleAccessContext)
	if !ok || c.GetChildCount() < 3 {
		return "", false
	}
	exprCtx, ok := c.GetChild(0).(antlr.ParserRuleContext)
	if !ok {
		return "", false
	}
	idxTn, ok := c.GetChild(c.GetChildCount() - 1).(antlr.TerminalNode)
	if !ok {
		return "", false
	}
	return "tupleElement(" + nanopass.NodeText(pr, exprCtx) + ", " + idxTn.GetText() + ")", true
}

// tupleAccessNamedToFunctionRule canonicalises `expr.name` on a named tuple
// into `tupleElement(expr, 'name')` (ADR-0190 §SD11).
//
// The sibling of tupleAccessToFunctionRule, and it has to be a separate
// alternative in the grammar rather than a widening of that one: `a.b` and
// `a.b.c` are qualified COLUMN references, which columnIdentifier takes
// greedily, so the alternative only fires after a primary that is not an
// identifier — a call's result, a parenthesised expression.
//
// The name is quoted with the marshalling escape rather than by hand, so an
// element named with a quote or a backslash survives the rewrite.
func tupleAccessNamedToFunctionRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	// ColumnExprTupleAccessNamed: columnExpr . identifier
	c, ok := node.(*grammar1.ColumnExprTupleAccessNamedContext)
	if !ok || c.GetChildCount() < 3 {
		return "", false
	}
	exprCtx, ok := c.GetChild(0).(antlr.ParserRuleContext)
	if !ok {
		return "", false
	}
	nameCtx, ok := c.GetChild(c.GetChildCount() - 1).(antlr.ParserRuleContext)
	if !ok {
		return "", false
	}
	name := nanopass.DecodeIdentifier(nanopass.NodeText(pr, nameCtx))
	if name == "" {
		return "", false
	}
	return "tupleElement(" + nanopass.NodeText(pr, exprCtx) + ", " + marshalling.EscapeString(name) + ")", true
}

func arrayAccessToFunctionRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	// ColumnExprArrayAccess: columnExpr [ columnExpr ]
	c, ok := node.(*grammar1.ColumnExprArrayAccessContext)
	if !ok || c.GetChildCount() < 4 {
		return "", false
	}
	arrCtx, ok := c.GetChild(0).(antlr.ParserRuleContext)
	if !ok {
		return "", false
	}
	idxCtx, ok := c.GetChild(2).(antlr.ParserRuleContext)
	if !ok {
		return "", false
	}
	return "arrayElement(" + nanopass.NodeText(pr, arrCtx) + ", " + nanopass.NodeText(pr, idxCtx) + ")", true
}

func settingArrayToFunctionRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	c, ok := node.(*grammar1.SettingArrayContext)
	if !ok {
		return "", false
	}
	return "array(" + strings.Join(settingValues(pr, c), ", ") + ")", true
}

func settingTupleToFunctionRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	c, ok := node.(*grammar1.SettingTupleContext)
	if !ok {
		return "", false
	}
	return "tuple(" + strings.Join(settingValues(pr, c), ", ") + ")", true
}

func settingEmptyArrayToFunctionRule(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (string, bool) {
	if _, ok := node.(*grammar1.SettingEmptyArrayContext); !ok {
		return "", false
	}
	return "array()", true
}

// --- Helpers ---

// isINTupleArg reports whether ctx is a flat, homogeneous RHS list of an `IN`
// (or `NOT IN` / `GLOBAL IN`) expression that is safe to lower to `array(...)`.
// Tuple-LHS comparisons (`(a, b) IN ((1, 2), (3, 4))`), tuple elements, and
// heterogeneous literal lists (`x IN (1, 'a')`) return false so they stay as
// `tuple(...)`.
func isINTupleArg(ctx *grammar1.ColumnExprTupleContext) bool {
	parent, ok := ctx.GetParent().(*grammar1.ColumnExprPrecedence3Context)
	if !ok {
		return false
	}
	inIdx := -1
	var lhs grammar1.IColumnExprContext
	for i := 0; i < parent.GetChildCount(); i++ {
		if inIdx < 0 {
			if ce, isExpr := parent.GetChild(i).(grammar1.IColumnExprContext); isExpr && lhs == nil {
				lhs = ce
			}
		}
		term, isTerm := parent.GetChild(i).(*antlr.TerminalNodeImpl)
		if !isTerm {
			continue
		}
		if term.GetSymbol().GetTokenType() == grammar1.ClickHouseLexerIN {
			inIdx = term.GetSymbol().GetTokenIndex()
			break
		}
	}
	if inIdx < 0 {
		return false
	}
	start := ctx.GetStart()
	if start == nil || start.GetTokenIndex() <= inIdx {
		return false
	}
	if isTupleLikeExpr(lhs) {
		return false
	}
	return isHomogeneousINList(ctx)
}

func unwrapParenExpr(expr grammar1.IColumnExprContext) grammar1.IColumnExprContext {
	for expr != nil {
		p, ok := expr.(*grammar1.ColumnExprParensContext)
		if !ok {
			break
		}
		expr = p.ColumnExpr()
	}
	return expr
}

func isTupleLikeExpr(expr grammar1.IColumnExprContext) bool {
	expr = unwrapParenExpr(expr)
	switch e := expr.(type) {
	case *grammar1.ColumnExprTupleContext:
		return true
	case *grammar1.ColumnExprFunctionContext:
		return e.Identifier() != nil && nanopass.NormalizeCallName(e.Identifier().GetText()) == "tuple"
	}
	return false
}

type inElemCategory uint8

const (
	inCatNull inElemCategory = iota
	inCatNum
	inCatStr
	inCatBool
	inCatArray
	inCatOther
)

// isHomogeneousINList reports whether the elements of a ColumnExprTupleContext
// are safe to lower to ClickHouse's array(...): requires every element to be a
// literal (or NULL / array) of one compatible category, rejecting tuple
// elements (row sets), arbitrary non-literal expressions (whose types may not
// share a common supertype with literals, e.g. toDate(...) + '...'), mixed
// categories (number + string), and negative numbers mixed with UInt64 > MaxInt64.
func isHomogeneousINList(ctx *grammar1.ColumnExprTupleContext) bool {
	var list *grammar1.ColumnExprListContext
	for i := 0; i < ctx.GetChildCount(); i++ {
		if l, ok := ctx.GetChild(i).(*grammar1.ColumnExprListContext); ok {
			list = l
			break
		}
	}
	if list == nil {
		return true
	}
	seenCat := inCatNull
	hasNegSigned := false
	hasUintOverMaxInt64 := false
	for _, col := range list.AllColumnsExpr() {
		cc, ok := col.(*grammar1.ColumnsExprColumnContext)
		if !ok {
			return false
		}
		expr := unwrapParenExpr(cc.ColumnExpr())
		if isTupleLikeExpr(expr) {
			return false
		}
		cat, neg, uintOverflow := classifyINElementCategory(expr)
		if cat == inCatOther {
			return false
		}
		if neg {
			hasNegSigned = true
		}
		if uintOverflow {
			hasUintOverMaxInt64 = true
		}
		if cat == inCatNull {
			continue
		}
		if seenCat == inCatNull {
			seenCat = cat
		} else if seenCat != cat {
			return false
		}
	}
	if hasNegSigned && hasUintOverMaxInt64 {
		return false
	}
	return true
}

func classifyINElementCategory(expr grammar1.IColumnExprContext) (cat inElemCategory, isNeg bool, uintOverMaxInt64 bool) {
	if neg, ok := expr.(*grammar1.ColumnExprNegateContext); ok {
		isNeg = true
		expr = unwrapParenExpr(neg.ColumnExpr())
	}
	switch e := expr.(type) {
	case *grammar1.ColumnExprArrayContext:
		if isNeg {
			return inCatOther, false, false
		}
		return inCatArray, false, false
	case *grammar1.ColumnExprFunctionContext:
		if !isNeg && e.Identifier() != nil && nanopass.NormalizeCallName(e.Identifier().GetText()) == "array" {
			return inCatArray, false, false
		}
	case *grammar1.ColumnExprLiteralContext:
		lit, ok := e.Literal().(*grammar1.LiteralContext)
		if !ok || lit.GetStart() == nil {
			return inCatOther, false, false
		}
		switch lit.GetStart().GetTokenType() {
		case grammar1.ClickHouseLexerNULL_SQL:
			if isNeg {
				return inCatOther, false, false
			}
			return inCatNull, false, false
		case grammar1.ClickHouseLexerSTRING_LITERAL:
			if isNeg {
				return inCatOther, false, false
			}
			return inCatStr, false, false
		case grammar1.ClickHouseLexerJSON_TRUE, grammar1.ClickHouseLexerJSON_FALSE:
			if isNeg {
				return inCatOther, false, false
			}
			return inCatBool, false, false
		case grammar1.ClickHouseLexerDECIMAL_LITERAL,
			grammar1.ClickHouseLexerHEXADECIMAL_LITERAL,
			grammar1.ClickHouseLexerOCTAL_LITERAL,
			grammar1.ClickHouseLexerFLOATING_LITERAL,
			grammar1.ClickHouseLexerDASH,
			grammar1.ClickHouseLexerPLUS,
			grammar1.ClickHouseLexerINF,
			grammar1.ClickHouseLexerNAN_SQL:
			raw := lit.GetText()
			if strings.HasPrefix(raw, "-") {
				isNeg = !isNeg
				raw = strings.TrimSpace(raw[1:])
			} else if strings.HasPrefix(raw, "+") {
				raw = strings.TrimSpace(raw[1:])
			}
			if !isNeg {
				if u, err := strconv.ParseUint(raw, 0, 64); err == nil && u > math.MaxInt64 {
					uintOverMaxInt64 = true
				}
			}
			return inCatNum, isNeg, uintOverMaxInt64
		}
	}
	return inCatOther, false, false
}

// columnExprListText returns the source text of node's columnExprList child, or
// "" if it has none (an empty [] / () constructor).
func columnExprListText(pr *nanopass.ParseResult, node antlr.ParserRuleContext) string {
	for i := 0; i < node.GetChildCount(); i++ {
		if list, ok := node.GetChild(i).(*grammar1.ColumnExprListContext); ok {
			return nanopass.NodeText(pr, list)
		}
	}
	return ""
}

// extractFunctionArgs extracts the text of each argument from a ColumnExprFunctionContext.
func extractFunctionArgs(pr *nanopass.ParseResult, funcExpr *grammar1.ColumnExprFunctionContext) (args []string) {
	argList := funcExpr.ColumnArgList()
	if argList == nil {
		return
	}
	argListCtx := argList.(*grammar1.ColumnArgListContext)

	for i := 0; i < argListCtx.GetChildCount(); i++ {
		child := argListCtx.GetChild(i)
		argExpr, ok := child.(*grammar1.ColumnArgExprContext)
		if !ok {
			continue // skip commas
		}
		args = append(args, nanopass.NodeText(pr, argExpr))
	}
	return
}

// settingValues returns the source text of each settingValue child of node, in
// order (skipping the function name, parens/brackets, and commas).
func settingValues(pr *nanopass.ParseResult, node antlr.ParserRuleContext) (values []string) {
	for i := 0; i < node.GetChildCount(); i++ {
		if sv, ok := node.GetChild(i).(antlr.ParserRuleContext); ok && isSettingValueNode(sv) {
			values = append(values, nanopass.NodeText(pr, sv))
		}
	}
	return
}

// isSettingValueNode returns true if the node is a settingValue alternative.
func isSettingValueNode(ctx antlr.ParserRuleContext) bool {
	switch ctx.(type) {
	case *grammar1.SettingLiteralContext,
		*grammar1.SettingArrayContext,
		*grammar1.SettingTupleContext,
		*grammar1.SettingEmptyArrayContext,
		*grammar1.SettingFunctionContext,
		*grammar1.SettingFunctionEmptyContext:
		return true
	}
	return false
}
