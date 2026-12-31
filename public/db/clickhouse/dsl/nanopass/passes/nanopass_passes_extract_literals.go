package passes

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/zeebo/xxh3"
)

// MapClickHouseTypeToCanonicalI is a function that maps a ClickHouse type name
// (e.g. "UInt64", "Array(String)") to a canonical type.
// Return nil if the type cannot be represented.
type MapClickHouseTypeToCanonicalI func(chType string) (ct canonicaltypes.PrimitiveAstNodeI, err error)

// ExtractLiteralsConfig configures the literal extraction pass.
type ExtractLiteralsConfig struct {
	minLength          int
	funcPolicy         map[string]bool
	prefix             string
	minINListSize      int
	useSequentialNames bool
	mapTypeToCanonical MapClickHouseTypeToCanonicalI
}

// ParamPrefixExtracted is the default slot-name prefix emitted by ExtractLiterals.
// Extracted parameters are bound in grammarenv.Params as `param_<slotName>` and
// referenced in the body as `{<slotName>: Type}`, matching ClickHouse's native
// `SET param_<name> = <val>` / `{<name>: Type}` query parameter contract.
const ParamPrefixExtracted = "x"

// NewExtractLiteralsConfig creates a config with sensible defaults.
func NewExtractLiteralsConfig(minLength int) (inst *ExtractLiteralsConfig) {
	inst = &ExtractLiteralsConfig{
		minLength:     minLength,
		funcPolicy:    make(map[string]bool),
		prefix:        ParamPrefixExtracted,
		minINListSize: 3,
	}
	return
}

func (inst *ExtractLiteralsConfig) SetMinLength(minLength int)     { inst.minLength = minLength }
func (inst *ExtractLiteralsConfig) MinLength() int                 { return inst.minLength }
func (inst *ExtractLiteralsConfig) SetPrefix(prefix string)        { inst.prefix = prefix }
func (inst *ExtractLiteralsConfig) Prefix() string                 { return inst.prefix }
func (inst *ExtractLiteralsConfig) SetMinINListSize(size int)      { inst.minINListSize = size }
func (inst *ExtractLiteralsConfig) MinINListSize() int             { return inst.minINListSize }
func (inst *ExtractLiteralsConfig) SetUseSequentialNames(use bool) { inst.useSequentialNames = use }
func (inst *ExtractLiteralsConfig) UseSequentialNames() bool       { return inst.useSequentialNames }
func (inst *ExtractLiteralsConfig) SetMapTypeToCanonical(fn MapClickHouseTypeToCanonicalI) {
	inst.mapTypeToCanonical = fn
}

func (inst *ExtractLiteralsConfig) Whitelist(name string) {
	inst.funcPolicy[normalizeFunctionName(name)] = false
}
func (inst *ExtractLiteralsConfig) Blacklist(name string) {
	inst.funcPolicy[normalizeFunctionName(name)] = true
}
func (inst *ExtractLiteralsConfig) RemovePolicy(name string) {
	delete(inst.funcPolicy, normalizeFunctionName(name))
}
func (inst *ExtractLiteralsConfig) IsBlacklisted(name string) bool {
	blocked, found := inst.funcPolicy[normalizeFunctionName(name)]
	return found && blocked
}
func (inst *ExtractLiteralsConfig) IsWhitelisted(name string) bool {
	blocked, found := inst.funcPolicy[normalizeFunctionName(name)]
	return found && !blocked
}

func normalizeFunctionName(name string) string {
	return nanopass.NormalizeCallName(strings.TrimSpace(name))
}

// --- Internal types ---

type extractedParam struct {
	name     string // slot name (without ClickHouse's `param_` SET prefix)
	value    string
	typeName string
	castType canonicaltypes.PrimitiveAstNodeI
	meta     ParamMetadata
}

type literalCandidate struct {
	node        *grammar1.ColumnExprLiteralContext
	castNode    *grammar1.ColumnExprCastContext
	contextName string
	argIndex    int
	literalText string
	typeName    string
	castType    canonicaltypes.PrimitiveAstNodeI
	blacklisted bool
	whitelisted bool
}

type compositeKindE int

const (
	compositeKindINTuple compositeKindE = iota
	compositeKindArray
	compositeKindTuple
)

func (k compositeKindE) contextName() string {
	switch k {
	case compositeKindINTuple:
		return "in"
	case compositeKindArray:
		return "array"
	case compositeKindTuple:
		return "tuple"
	default:
		return "composite"
	}
}

type compositeCandidate struct {
	kind            compositeKindE
	containerNode   antlr.ParserRuleContext
	castNode        *grammar1.ColumnExprCastContext
	castTypeText    string
	literalTexts    []string
	perElementTypes []string
	elementType     string
	castType        canonicaltypes.PrimitiveAstNodeI
	whitelisted     bool
}

type extractionPlan struct {
	scalars     []literalCandidate
	paramByNode map[*grammar1.ColumnExprLiteralContext]*extractedParam
	composites  []compositeCandidate
	compParams  []extractedParam
	allParams   []extractedParam
}

// --- ExtractLiterals Pass ---

// ExtractLiterals returns a Pass that walks the body, replaces qualifying
// literals with `{<slotName>: Type}` slots, and stores the extracted values
// under `param_<slotName>` in grammarenv.Params.
func ExtractLiterals(config *ExtractLiteralsConfig) nanopass.Pass {
	return nanopass.Pass{
		Name:  "ExtractLiterals",
		Apply: extractLiteralsApply(config),
		Properties: nanopass.PassProperties{
			Idempotent: true,
			Reads:      nanopass.RegionBody | nanopass.RegionParams,
			Writes:     nanopass.RegionBody | nanopass.RegionParams,
		},
	}
}

func extractLiteralsApply(config *ExtractLiteralsConfig) nanopass.ApplyFunc {
	return func(e *grammarenv.Environment, sql string) (result string, err error) {
		pr, err := nanopass.Parse(sql)
		if err != nil {
			err = eh.Errorf("ExtractLiterals: %w", err)
			return
		}

		plan, err := planExtractions(pr, e, config)
		if err != nil {
			err = eh.Errorf("ExtractLiterals: %w", err)
			return
		}
		if len(plan.scalars) == 0 && len(plan.composites) == 0 {
			result = sql
			return
		}

		rw := nanopass.NewRewriter(pr)
		for _, cand := range plan.scalars {
			p := plan.paramByNode[cand.node]
			slotText := fmt.Sprintf("{%s: %s}", p.name, p.typeName)
			if cand.castNode != nil {
				nanopass.ReplaceNode(rw, cand.castNode, slotText)
			} else {
				nanopass.ReplaceNode(rw, cand.node, slotText)
			}
		}
		for i, cc := range plan.composites {
			p := &plan.compParams[i]
			slotText := fmt.Sprintf("{%s: %s}", p.name, p.typeName)
			if cc.castNode != nil {
				nanopass.ReplaceNode(rw, cc.castNode, slotText)
			} else {
				nanopass.ReplaceNode(rw, cc.containerNode, slotText)
			}
		}

		result = nanopass.GetText(rw)

		if e != nil {
			for _, p := range plan.allParams {
				setKey := grammarenv.ParamPrefix + p.name
				existing := e.Params[setKey]
				existing.Name = setKey
				existing.Raw = p.value
				if existing.Type == "" {
					existing.Type = p.typeName
				}
				e.Params[setKey] = existing
			}
		}
		return
	}
}

func planExtractions(pr *nanopass.ParseResult, e *grammarenv.Environment, config *ExtractLiteralsConfig) (plan extractionPlan, err error) {
	composites := collectCompositeCandidates(pr, config)
	excludeNodes := make(map[*grammar1.ColumnExprLiteralContext]bool)
	for _, cc := range composites {
		for _, litNode := range collectLiteralNodesInComposite(cc.containerNode) {
			excludeNodes[litNode] = true
		}
	}

	candidates := collectLiteralCandidates(pr, config, excludeNodes)
	filtered := filterCandidates(candidates, config)
	if len(filtered) == 0 && len(composites) == 0 {
		return
	}

	names := newParamNameSpace(e)
	var allParams []extractedParam
	var paramByNode map[*grammar1.ColumnExprLiteralContext]*extractedParam
	if len(filtered) > 0 {
		var scalarParams []extractedParam
		scalarParams, paramByNode, err = assignParamNames(filtered, config, names)
		if err != nil {
			return
		}
		allParams = append(allParams, scalarParams...)
	}

	var compParams []extractedParam
	if len(composites) > 0 {
		compParams, err = assignCompositeParamNames(composites, config, names)
		if err != nil {
			return
		}
		allParams = append(allParams, compParams...)
	}

	plan = extractionPlan{
		scalars:     filtered,
		paramByNode: paramByNode,
		composites:  composites,
		compParams:  compParams,
		allParams:   allParams,
	}
	return
}

// --- Phase 1a: Composite (IN-tuple, array, tuple) collection ---

// shouldSkipExtractionSubtree returns true for CST regions whose literal
// arguments cannot be replaced with ClickHouse query parameter slots:
// type parameters (`DateTime64(3, 'UTC')`) and non-subquery table-function
// arguments (`values('a UInt8', (1, 2))`).
func shouldSkipExtractionSubtree(ctx antlr.ParserRuleContext) bool {
	switch c := ctx.(type) {
	case *grammar1.ColumnTypeExprParamContext:
		return true
	case *grammar1.TableArgExprContext:
		return c.SelectUnionStmt() == nil
	}
	return false
}

// collectCompositeCandidates walks the CST for literal-only composites worth
// collapsing into a single composite parameter. It recognises two shapes:
//
//   - The IN-tuple syntactic form (`x IN (1, 2, 3)`), preserved for callers
//     that have not run CanonicalizeConstructors.
//   - The function-call form `array(...)` and `tuple(...)`, which is the
//     canonical shape produced by `CanonicalizeConstructors(ConstructorFormFunction)`.
//
// The list of an IN becomes one Array parameter, so a left side that is a
// tuple column (`t IN (1, 2)` with t a Tuple) is refused by the server; its
// type is not in the text. Blacklist "in" for such a query.
//
// Standalone `[...]` and `(...)` literals are intentionally NOT handled here:
// CanonicalizeConstructors rewrites them into the function form first.
func collectCompositeCandidates(pr *nanopass.ParseResult, config *ExtractLiteralsConfig) (candidates []compositeCandidate) {
	if config.minINListSize <= 0 {
		return
	}

	inTuples := collectINTupleSet(pr)

	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		if shouldSkipExtractionSubtree(ctx) {
			return false
		}
		switch container := ctx.(type) {
		case *grammar1.ColumnExprTupleContext:
			if !inTuples[container] {
				return true
			}
			if cand, ok := buildCompositeCandidate(pr, container, compositeKindINTuple, config); ok {
				candidates = append(candidates, cand)
				return false
			}
		case *grammar1.ColumnExprFunctionContext:
			kind, isComposite := classifyCompositeFunction(container)
			if !isComposite {
				return true
			}
			if kind == compositeKindTuple && isINList(container) {
				kind = compositeKindINTuple
			}
			if cand, ok := buildCompositeCandidate(pr, container, kind, config); ok {
				candidates = append(candidates, cand)
				return false
			}
		}
		return true
	})
	return
}

// isINList reports whether fn is the right operand of an IN, where
// CanonicalizeConstructors writes the list `(1, 2, 3)` as tuple(1, 2, 3).
func isINList(fn *grammar1.ColumnExprFunctionContext) bool {
	cmp, ok := fn.GetParent().(*grammar1.ColumnExprPrecedence3Context)
	return ok && isINExpression(cmp) && cmp.ColumnExpr(1) == grammar1.IColumnExprContext(fn)
}

// classifyCompositeFunction returns the composite kind for `array(...)` and
// `tuple(...)` function calls.
func classifyCompositeFunction(funcCtx *grammar1.ColumnExprFunctionContext) (kind compositeKindE, ok bool) {
	ident := funcCtx.Identifier()
	if ident == nil || funcCtx.FilterClause() != nil || funcCtx.DISTINCT() != nil || funcCtx.ColumnExprList() != nil {
		return
	}
	switch normalizeFunctionName(ident.GetText()) {
	case "array":
		return compositeKindArray, true
	case "tuple":
		return compositeKindTuple, true
	}
	return
}

func buildCompositeCandidate(pr *nanopass.ParseResult, container antlr.ParserRuleContext, kind compositeKindE, config *ExtractLiteralsConfig) (cand compositeCandidate, ok bool) {
	contextName := kind.contextName()
	if config.IsBlacklisted(contextName) {
		return
	}

	var exprs []*grammar1.ColumnExprLiteralContext
	var okList bool
	switch c := container.(type) {
	case *grammar1.ColumnExprFunctionContext:
		argList, isArgList := c.ColumnArgList().(*grammar1.ColumnArgListContext)
		if !isArgList || argList == nil {
			return
		}
		exprs, okList = extractArgListLiteralNodes(argList)
	default:
		exprList := findExprListChild(container)
		if exprList == nil {
			return
		}
		exprs, okList = extractExprListLiteralNodes(exprList)
	}
	if !okList || len(exprs) < config.minINListSize {
		return
	}

	literalTexts, elementType, perElementTypes, valid := inspectLiteralNodes(pr, exprs)
	if !valid {
		return
	}
	if elementType == "" && kind != compositeKindTuple {
		// No common element type (see unifyElementTypes); a tuple is typed
		// per element and needs none.
		return
	}

	var castNode *grammar1.ColumnExprCastContext
	var castNodeText string
	var castType canonicaltypes.PrimitiveAstNodeI
	if config.mapTypeToCanonical != nil {
		// Only match a cast directly wrapping this container (e.g.
		// array(1, 2, 3)::Array(UInt64)). Never climb above an enclosing IN
		// expression (`CAST(x IN (1, 2, 3) AS UInt8)` casts the boolean result,
		// not the candidate list).
		if castCtx, isCast := container.GetParent().(*grammar1.ColumnExprCastContext); isCast {
			castTypeText := extractCastTypeText(pr, castCtx)
			if castTypeText != "" {
				ct, mapErr := config.mapTypeToCanonical(castTypeText)
				if mapErr == nil && ct != nil {
					castNode = castCtx
					castType = ct
					castNodeText = castTypeText
				}
			}
		}
	}

	cand = compositeCandidate{
		kind:            kind,
		containerNode:   container,
		castNode:        castNode,
		castTypeText:    castNodeText,
		literalTexts:    literalTexts,
		perElementTypes: perElementTypes,
		elementType:     elementType,
		castType:        castType,
		whitelisted:     config.IsWhitelisted(contextName),
	}
	ok = true
	return
}

func extractArgListLiteralNodes(argList *grammar1.ColumnArgListContext) (nodes []*grammar1.ColumnExprLiteralContext, ok bool) {
	nodes = make([]*grammar1.ColumnExprLiteralContext, 0, argList.GetChildCount())
	for i := 0; i < argList.GetChildCount(); i++ {
		argExpr, isArg := argList.GetChild(i).(*grammar1.ColumnArgExprContext)
		if !isArg {
			continue
		}
		if argExpr.GetChildCount() == 0 {
			return nil, false
		}
		litExpr, isLit := argExpr.GetChild(0).(*grammar1.ColumnExprLiteralContext)
		if !isLit {
			return nil, false
		}
		nodes = append(nodes, litExpr)
	}
	return nodes, len(nodes) > 0
}

func extractExprListLiteralNodes(exprList *grammar1.ColumnExprListContext) (nodes []*grammar1.ColumnExprLiteralContext, ok bool) {
	nodes = make([]*grammar1.ColumnExprLiteralContext, 0, exprList.GetChildCount())
	for i := 0; i < exprList.GetChildCount(); i++ {
		colsExpr, isCol := exprList.GetChild(i).(*grammar1.ColumnsExprColumnContext)
		if !isCol {
			continue
		}
		if colsExpr.GetChildCount() == 0 {
			return nil, false
		}
		litExpr, isLit := colsExpr.GetChild(0).(*grammar1.ColumnExprLiteralContext)
		if !isLit {
			return nil, false
		}
		nodes = append(nodes, litExpr)
	}
	return nodes, len(nodes) > 0
}

func inspectLiteralNodes(pr *nanopass.ParseResult, nodes []*grammar1.ColumnExprLiteralContext) (texts []string, elementType string, perElementTypes []string, ok bool) {
	texts = make([]string, 0, len(nodes))
	perElementTypes = make([]string, 0, len(nodes))
	hasHighUInt64 := false
	for _, litExpr := range nodes {
		litCtx := findLiteralChild(litExpr)
		if litCtx == nil || litCtx.NULL_SQL() != nil {
			return nil, "", nil, false
		}
		thisType, highU64 := inferClickHouseType(litCtx)
		if thisType == "" {
			return nil, "", nil, false
		}
		if highU64 {
			hasHighUInt64 = true
		}
		elementType = unifyElementType(elementType, thisType, len(perElementTypes) == 0)
		perElementTypes = append(perElementTypes, thisType)
		texts = append(texts, nanopass.NodeText(pr, litExpr))
	}
	if elementType == "Int64" && hasHighUInt64 {
		// Mixing a negative Int64 with a UInt64 > MaxInt64 overflows Int64;
		// widen to Int128 instead.
		elementType = "Int128"
	}
	return texts, elementType, perElementTypes, len(texts) > 0
}

// unifyElementType folds one more element's inferred type into the list's
// element type. Integers of differing signedness widen to Int64 (or Int128 for
// 128-bit / >MaxInt64 values) and any integer beside a float widens to Float64.
// Incompatible combinations (e.g. number beside string or bool) yield "".
func unifyElementType(acc string, t string, first bool) string {
	switch {
	case first:
		return t
	case acc == "" || acc == t:
		return acc
	}
	isInt := func(x string) bool {
		return x == "UInt64" || x == "Int64" || x == "UInt128" || x == "Int128"
	}
	isNum := func(x string) bool { return isInt(x) || x == "Float64" }
	if !isNum(acc) || !isNum(t) {
		return ""
	}
	if acc == "Float64" || t == "Float64" {
		return "Float64"
	}
	if (acc == "UInt128" && (t == "Int64" || t == "Int128")) ||
		(t == "UInt128" && (acc == "Int64" || acc == "Int128")) {
		return "Int256"
	}
	if acc == "UInt128" || t == "UInt128" {
		return "UInt128"
	}
	if acc == "Int128" || t == "Int128" {
		return "Int128"
	}
	return "Int64"
}

func collectINTupleSet(pr *nanopass.ParseResult) (set map[*grammar1.ColumnExprTupleContext]bool) {
	set = make(map[*grammar1.ColumnExprTupleContext]bool)
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		prec3, ok := ctx.(*grammar1.ColumnExprPrecedence3Context)
		if !ok || !isINExpression(prec3) {
			return true
		}
		if t := findTupleInPrecedence3(prec3); t != nil {
			set[t] = true
		}
		return true
	})
	return
}

func isINExpression(prec3 *grammar1.ColumnExprPrecedence3Context) bool {
	for i := 0; i < prec3.GetChildCount(); i++ {
		if term, ok := prec3.GetChild(i).(*antlr.TerminalNodeImpl); ok {
			if term.GetSymbol().GetTokenType() == grammar1.ClickHouseLexerIN {
				return true
			}
		}
	}
	return false
}

// findTupleInPrecedence3 returns the tuple serving as the IN candidate list
// — the RIGHT operand, i.e. the tuple after the IN token. A constant row
// tuple on the LEFT ((1,2) IN (…)) is a value, not a list.
func findTupleInPrecedence3(prec3 *grammar1.ColumnExprPrecedence3Context) *grammar1.ColumnExprTupleContext {
	seenIN := false
	for i := 0; i < prec3.GetChildCount(); i++ {
		child := prec3.GetChild(i)
		if term, ok := child.(*antlr.TerminalNodeImpl); ok {
			if term.GetSymbol().GetTokenType() == grammar1.ClickHouseLexerIN {
				seenIN = true
			}
			continue
		}
		if !seenIN {
			continue
		}
		if tuple, ok := child.(*grammar1.ColumnExprTupleContext); ok {
			return tuple
		}
	}
	return nil
}

func findExprListChild(container antlr.Tree) *grammar1.ColumnExprListContext {
	for i := 0; i < container.GetChildCount(); i++ {
		if el, ok := container.GetChild(i).(*grammar1.ColumnExprListContext); ok {
			return el
		}
	}
	return nil
}

func collectLiteralNodesInComposite(container antlr.Tree) (nodes []*grammar1.ColumnExprLiteralContext) {
	nanopass.WalkCST(container, func(ctx antlr.ParserRuleContext) bool {
		if litExpr, ok := ctx.(*grammar1.ColumnExprLiteralContext); ok {
			nodes = append(nodes, litExpr)
		}
		return true
	})
	return
}

// --- Phase 1b: Individual literal collection ---

func collectLiteralCandidates(pr *nanopass.ParseResult, config *ExtractLiteralsConfig, excludeNodes map[*grammar1.ColumnExprLiteralContext]bool) (candidates []literalCandidate) {
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		if shouldSkipExtractionSubtree(ctx) {
			return false
		}
		litExpr, ok := ctx.(*grammar1.ColumnExprLiteralContext)
		if !ok {
			return true
		}
		if excludeNodes[litExpr] || isPositionalReference(litExpr) {
			return true
		}
		litCtx := findLiteralChild(litExpr)
		if litCtx == nil || litCtx.NULL_SQL() != nil {
			return true
		}

		literalText := nanopass.NodeText(pr, litExpr)
		if litCtx.STRING_LITERAL() != nil && containsUnsafeParamStringBytes(literalText) {
			return true
		}
		typeName, _ := inferClickHouseType(litCtx)
		if typeName == "" {
			return true
		}

		var castNode *grammar1.ColumnExprCastContext
		var castType canonicaltypes.PrimitiveAstNodeI
		if castCtx, isCast := litExpr.GetParent().(*grammar1.ColumnExprCastContext); isCast && config.mapTypeToCanonical != nil {
			castTypeText := extractCastTypeText(pr, castCtx)
			if castTypeText != "" {
				ct, mapErr := config.mapTypeToCanonical(castTypeText)
				if mapErr == nil && ct != nil {
					castNode = castCtx
					castType = ct
					typeName = castTypeText
				}
			}
		}

		var contextName string
		var argIndex int
		if castNode != nil {
			contextName, argIndex = resolveContext(castNode)
		} else {
			contextName, argIndex = resolveContext(litExpr)
		}

		normalizedCtx := normalizeFunctionName(contextName)
		candidates = append(candidates, literalCandidate{
			node: litExpr, castNode: castNode, contextName: contextName, argIndex: argIndex,
			literalText: literalText, typeName: typeName, castType: castType,
			blacklisted: config.IsBlacklisted(normalizedCtx), whitelisted: config.IsWhitelisted(normalizedCtx),
		})
		return true
	})
	return
}

// containsUnsafeParamStringBytes reports whether a ClickHouse string literal
// contains backslashes or ASCII control bytes (< 0x20). ClickHouse unescapes
// `SET param_x = '...'` values twice (SQL literal then escaped text format),
// so backslashes corrupt values and raw control bytes trigger BAD_QUERY_PARAMETER.
func containsUnsafeParamStringBytes(lit string) bool {
	for i := 0; i < len(lit); i++ {
		if lit[i] == '\\' || lit[i] < 0x20 {
			return true
		}
	}
	return false
}

// isPositionalReference reports a literal that is the whole expression of an
// ORDER BY item or a GROUP BY / LIMIT BY list item. ClickHouse reads an
// integer there as a positional reference to a projection column; a
// parameter slot substitutes as _CAST(1, 'UInt64'), which is a constant, so
// extracting it turned ORDER BY 1 into ordering by a constant and GROUP BY 1
// into NOT_AN_AGGREGATE.
func isPositionalReference(litExpr *grammar1.ColumnExprLiteralContext) bool {
	parent := litExpr.GetParent()
	for {
		paren, ok := parent.(*grammar1.ColumnExprParensContext)
		if !ok {
			break
		}
		parent = paren.GetParent()
	}
	switch p := parent.(type) {
	case *grammar1.OrderExprContext:
		return true
	case *grammar1.ColumnsExprColumnContext:
		list, ok := p.GetParent().(*grammar1.ColumnExprListContext)
		if !ok {
			return false
		}
		switch list.GetParent().(type) {
		case *grammar1.GroupByClauseContext, *grammar1.LimitByClauseContext:
			return true
		}
	}
	return false
}

// --- Cast type extraction ---

func extractCastTypeText(pr *nanopass.ParseResult, castCtx *grammar1.ColumnExprCastContext) string {
	for i := 0; i < castCtx.GetChildCount(); i++ {
		if prc, ok := castCtx.GetChild(i).(antlr.ParserRuleContext); ok && isColumnTypeExprNode(prc) {
			return typeTextOf(pr, prc)
		}
	}
	return ""
}

// --- Helpers ---

func findLiteralChild(litExpr *grammar1.ColumnExprLiteralContext) *grammar1.LiteralContext {
	for i := 0; i < litExpr.GetChildCount(); i++ {
		if lit, ok := litExpr.GetChild(i).(*grammar1.LiteralContext); ok {
			return lit
		}
	}
	return nil
}

// inferClickHouseType infers a ClickHouse scalar parameter type for lit.
// Returns ("", false) when lit cannot be safely typed (e.g. an integer
// beyond 64 bits). highUInt64 is true when the value is a UInt64 exceeding
// math.MaxInt64.
func inferClickHouseType(lit *grammar1.LiteralContext) (typeName string, highUInt64 bool) {
	if lit.STRING_LITERAL() != nil {
		return "String", false
	}
	if lit.NULL_SQL() != nil {
		return "", false
	}
	if lit.JSON_TRUE() != nil || lit.JSON_FALSE() != nil {
		return "Bool", false
	}
	if lit.NumberLiteral() != nil {
		text := lit.NumberLiteral().GetText()
		scalar, parseErr := marshalling.UnmarshalScalarLiteral(text)
		if parseErr != nil {
			// An integer beyond 64 bits: SET reads it as a float, which no
			// integer slot takes, so it stays in the statement.
			return "", false
		}
		if scalar.IsNull() {
			return "", false
		}
		if scalar.ScalarType != nil {
			switch scalar.ScalarType.String() {
			case "u64":
				if u, err := strconv.ParseUint(strings.TrimPrefix(text, "+"), 0, 64); err == nil && u > math.MaxInt64 {
					return "UInt64", true
				}
				return "UInt64", false
			case "i64":
				return "Int64", false
			case "f64":
				return "Float64", false
			case "b":
				return "Bool", false
			}
		}
		return "", false
	}
	return "String", false
}

// --- Context resolution ---

func resolveContext(node antlr.ParserRuleContext) (contextName string, argIndex int) {
	parent := node.GetParent()
	if parent == nil {
		return "expr", 0
	}
	return resolveContextFromNodeWithChild(parent, node)
}

func resolveContextFromNodeWithChild(parent antlr.Tree, child antlr.ParserRuleContext) (contextName string, argIndex int) {
	switch p := parent.(type) {
	case *grammar1.ColumnArgExprContext:
		return resolveFuncArgContext(p)
	case *grammar1.ColumnExprPrecedence1Context:
		return resolveOperatorContextWithChild(p, child)
	case *grammar1.ColumnExprPrecedence2Context:
		return resolveOperatorContextWithChild(p, child)
	case *grammar1.ColumnExprPrecedence3Context:
		return resolveOperatorContextWithChild(p, child)
	case *grammar1.ColumnsExprColumnContext:
		return resolveColumnsExprContextGeneric(p)
	case *grammar1.ColumnExprBetweenContext:
		return resolveBetweenContextWithChild(p, child)
	default:
		return "expr", 0
	}
}

func resolveFuncArgContext(argExpr *grammar1.ColumnArgExprContext) (contextName string, argIndex int) {
	argList := argExpr.GetParent()
	if argList == nil {
		return "func", 0
	}
	argIndex = 0
	for i := 0; i < argList.GetChildCount(); i++ {
		child := argList.GetChild(i)
		if child == argExpr {
			break
		}
		if _, isArg := child.(*grammar1.ColumnArgExprContext); isArg {
			argIndex++
		}
	}
	funcParent := argList.(antlr.RuleNode).GetParent()
	if funcParent == nil {
		return "func", argIndex
	}
	switch fp := funcParent.(type) {
	case *grammar1.ColumnExprFunctionContext:
		if fp.Identifier() != nil {
			contextName = normalizeFunctionName(fp.Identifier().GetText())
		} else {
			contextName = "func"
		}
	case *grammar1.ColumnExprWinFunctionContext:
		if fp.Identifier() != nil {
			contextName = normalizeFunctionName(fp.Identifier().GetText())
		} else {
			contextName = "winfunc"
		}
	default:
		contextName = "func"
	}
	return
}

func resolveOperatorContextWithChild(parent antlr.ParserRuleContext, targetChild antlr.ParserRuleContext) (contextName string, argIndex int) {
	opName := "op"
	litIdx := -1
	exprIdx := 0
	for i := 0; i < parent.GetChildCount(); i++ {
		child := parent.GetChild(i)
		if child == targetChild {
			litIdx = exprIdx
		}
		if term, ok := child.(*antlr.TerminalNodeImpl); ok {
			tok := term.GetSymbol()
			switch tok.GetTokenType() {
			case grammar1.ClickHouseLexerEQ_SINGLE, grammar1.ClickHouseLexerEQ_DOUBLE:
				opName = "eq"
			case grammar1.ClickHouseLexerNOT_EQ:
				opName = "neq"
			case grammar1.ClickHouseLexerLT:
				opName = "lt"
			case grammar1.ClickHouseLexerGT:
				opName = "gt"
			case grammar1.ClickHouseLexerLE:
				opName = "le"
			case grammar1.ClickHouseLexerGE:
				opName = "ge"
			case grammar1.ClickHouseLexerPLUS:
				opName = "plus"
			case grammar1.ClickHouseLexerDASH:
				opName = "minus"
			case grammar1.ClickHouseLexerASTERISK:
				opName = "mul"
			case grammar1.ClickHouseLexerSLASH:
				opName = "div"
			case grammar1.ClickHouseLexerPERCENT:
				opName = "mod"
			case grammar1.ClickHouseLexerCONCAT:
				opName = "concat"
			case grammar1.ClickHouseLexerLIKE:
				opName = "like"
			case grammar1.ClickHouseLexerILIKE:
				opName = "ilike"
			case grammar1.ClickHouseLexerIN:
				opName = "in"
			}
		}
		if _, isExpr := child.(antlr.ParserRuleContext); isExpr {
			exprIdx++
		}
	}
	if litIdx < 0 {
		litIdx = 0
	}
	return opName, litIdx
}

func resolveColumnsExprContextGeneric(parent *grammar1.ColumnsExprColumnContext) (contextName string, argIndex int) {
	exprList, ok := parent.GetParent().(*grammar1.ColumnExprListContext)
	if !ok {
		return "select", 0
	}
	argIndex = 0
	for i := 0; i < exprList.GetChildCount(); i++ {
		child := exprList.GetChild(i)
		if child == parent {
			break
		}
		if _, isCol := child.(*grammar1.ColumnsExprColumnContext); isCol {
			argIndex++
		}
	}
	if tuple, isTuple := exprList.GetParent().(*grammar1.ColumnExprTupleContext); isTuple {
		if prec3, isPrec3 := tuple.GetParent().(*grammar1.ColumnExprPrecedence3Context); isPrec3 && isINExpression(prec3) {
			return "in", argIndex
		}
	}
	return "select", argIndex
}

func resolveBetweenContextWithChild(parent *grammar1.ColumnExprBetweenContext, targetChild antlr.ParserRuleContext) (contextName string, argIndex int) {
	contextName = "between"
	argIndex = 0
	exprIdx := 0
	for i := 0; i < parent.GetChildCount(); i++ {
		child := parent.GetChild(i)
		if child == targetChild {
			argIndex = exprIdx
			break
		}
		if _, isExpr := child.(antlr.ParserRuleContext); isExpr {
			exprIdx++
		}
	}
	return
}

// --- Phase 2: Filter ---

func filterCandidates(candidates []literalCandidate, config *ExtractLiteralsConfig) (filtered []literalCandidate) {
	filtered = make([]literalCandidate, 0, len(candidates))
	for _, c := range candidates {
		if c.blacklisted {
			continue
		}
		if c.whitelisted || len(c.literalText) >= config.minLength {
			filtered = append(filtered, c)
		}
	}
	return
}

// --- Phase 3: Assign names ---

func literalHash(literalText string) uint64 {
	h := xxh3.HashString128(literalText)
	return h.Lo
}

// paramNameSpace is the set of slot names one run has handed out (seeded from
// any parameters already present in the environment) plus the sequence counter
// behind sequential names.
type paramNameSpace struct {
	used map[string]bool
	seq  uint32
}

func newParamNameSpace(e *grammarenv.Environment) *paramNameSpace {
	ns := &paramNameSpace{used: make(map[string]bool)}
	if e != nil {
		for k := range e.Params {
			ns.used[k] = true
			if stripped := strings.TrimPrefix(k, grammarenv.ParamPrefix); stripped != k {
				ns.used[stripped] = true
			}
		}
	}
	return ns
}

func (ns *paramNameSpace) allocate(config *ExtractLiteralsConfig, contextName string, argIndex int, valueText string, castCanon string) (name string, meta ParamMetadata, err error) {
	meta = ParamMetadata{ArgIndex: uint32(argIndex), CastTypeCanonical: castCanon}
	if config.useSequentialNames {
		meta.IsSequential = true
		meta.SequentialIndex = ns.seq
		ns.seq++
	} else {
		meta.ContentHash = literalHash(valueText)
	}
	name, err = BuildParamName(config.prefix, contextName, &meta)
	if err != nil {
		return
	}
	if ns.used[name] {
		const maxCollisionRetries = 100000
		for counter := uint32(2); counter < 2+maxCollisionRetries; counter++ {
			meta.HashCollisionCounter = counter
			name, err = BuildParamName(config.prefix, contextName, &meta)
			if err != nil {
				return
			}
			if !ns.used[name] {
				break
			}
		}
		if ns.used[name] {
			err = eb.Build().Str("context", contextName).Errorf("ExtractLiterals: exhausted parameter name collision retries")
			return
		}
	}
	ns.used[name] = true
	return
}

func assignParamNames(candidates []literalCandidate, config *ExtractLiteralsConfig, names *paramNameSpace) (params []extractedParam, paramByNode map[*grammar1.ColumnExprLiteralContext]*extractedParam, err error) {
	paramByNode = make(map[*grammar1.ColumnExprLiteralContext]*extractedParam, len(candidates))
	type dedupKey struct {
		contextName string
		argIndex    int
		literalText string
		castCanon   string
	}
	dedupMap := make(map[dedupKey]int)
	params = make([]extractedParam, 0, len(candidates))
	nodeIdx := make(map[*grammar1.ColumnExprLiteralContext]int, len(candidates))

	for i := range candidates {
		c := &candidates[i]
		castCanon := ""
		if c.castType != nil {
			castCanon = c.castType.String()
		}
		key := dedupKey{contextName: c.contextName, argIndex: c.argIndex, literalText: c.literalText, castCanon: castCanon}
		if existingIdx, found := dedupMap[key]; found {
			nodeIdx[c.node] = existingIdx
			continue
		}
		name, meta, allocErr := names.allocate(config, c.contextName, c.argIndex, c.literalText, castCanon)
		if allocErr != nil {
			err = allocErr
			return
		}
		idx := len(params)
		params = append(params, extractedParam{name: name, value: c.literalText, typeName: c.typeName, castType: c.castType, meta: meta})
		dedupMap[key] = idx
		nodeIdx[c.node] = idx
	}
	for node, idx := range nodeIdx {
		paramByNode[node] = &params[idx]
	}
	return
}

func assignCompositeParamNames(candidates []compositeCandidate, config *ExtractLiteralsConfig, names *paramNameSpace) (params []extractedParam, err error) {
	params = make([]extractedParam, 0, len(candidates))
	for _, c := range candidates {
		value := formatCompositeValue(&c)
		typeName := defaultCompositeTypeName(&c)
		if c.castNode != nil && c.castTypeText != "" {
			typeName = c.castTypeText
		}
		castCanon := ""
		if c.castType != nil {
			castCanon = c.castType.String()
		}
		name, meta, allocErr := names.allocate(config, c.kind.contextName(), 0, value, castCanon)
		if allocErr != nil {
			err = allocErr
			return
		}
		params = append(params, extractedParam{name: name, value: value, typeName: typeName, castType: c.castType, meta: meta})
	}
	return
}

// formatCompositeValue serializes the captured literal texts back into SQL form.
// IN-tuples and arrays use brackets so they bind to ClickHouse Array(...) parameters;
// standalone tuples use parentheses so they bind to Tuple(...) parameters.
func formatCompositeValue(c *compositeCandidate) string {
	joined := strings.Join(c.literalTexts, ", ")
	if c.kind == compositeKindTuple {
		return "(" + joined + ")"
	}
	return "[" + joined + "]"
}

// defaultCompositeTypeName returns the ClickHouse parameter type for the candidate
// when no explicit cast wrapper is present.
func defaultCompositeTypeName(c *compositeCandidate) string {
	if c.kind == compositeKindTuple {
		if len(c.perElementTypes) == 0 {
			return fmt.Sprintf("Tuple(%s)", c.elementType)
		}
		return "Tuple(" + strings.Join(c.perElementTypes, ", ") + ")"
	}
	return fmt.Sprintf("Array(%s)", c.elementType)
}

func sanitizeName(name string) string {
	var sb strings.Builder
	sb.Grow(len(name))
	for _, c := range name {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			sb.WriteRune(c)
		} else if c >= 'A' && c <= 'Z' {
			sb.WriteRune(c - 'A' + 'a')
		}
	}
	s := sb.String()
	if s == "" {
		return "v"
	}
	return s
}

// --- Analysis ---

func AnalyzeExtractions(sql string, config *ExtractLiteralsConfig) (extractions []ExtractionInfo, err error) {
	pr, err := nanopass.Parse(sql)
	if err != nil {
		err = eh.Errorf("AnalyzeExtractions: %w", err)
		return
	}
	plan, err := planExtractions(pr, nil, config)
	if err != nil {
		err = eh.Errorf("AnalyzeExtractions: %w", err)
		return
	}
	extractions = make([]ExtractionInfo, 0, len(plan.scalars)+len(plan.composites))
	seen := make(map[string]bool)
	for _, c := range plan.scalars {
		p := plan.paramByNode[c.node]
		if seen[p.name] {
			continue
		}
		seen[p.name] = true
		extractions = append(extractions, ExtractionInfo{
			ParamName: p.name, Value: p.value, TypeName: p.typeName,
			ContextName: c.contextName, ArgIndex: c.argIndex,
			Line: c.node.GetStart().GetLine(), Column: c.node.GetStart().GetColumn(),
			CastType: c.castType,
		})
	}
	for i, cc := range plan.composites {
		p := &plan.compParams[i]
		extractions = append(extractions, ExtractionInfo{
			ParamName: p.name, Value: p.value, TypeName: p.typeName,
			ContextName: cc.kind.contextName(), ArgIndex: 0,
			Line: cc.containerNode.GetStart().GetLine(), Column: cc.containerNode.GetStart().GetColumn(),
			CastType: cc.castType,
		})
	}
	return
}

type ExtractionInfo struct {
	ParamName   string
	Value       string
	TypeName    string
	ContextName string
	ArgIndex    int
	Line        int
	Column      int
	CastType    canonicaltypes.PrimitiveAstNodeI
}

func (inst *ExtractionInfo) String() string {
	castStr := ""
	if inst.CastType != nil {
		castStr = fmt.Sprintf(" cast=%s", inst.CastType.String())
	}
	return fmt.Sprintf("SET %s%s = %s; -- %s arg %d at line %d:%d (type %s%s)",
		grammarenv.ParamPrefix, inst.ParamName, inst.Value, inst.ContextName, inst.ArgIndex, inst.Line, inst.Column, inst.TypeName, castStr)
}

func CountExtractableParams(sql string, config *ExtractLiteralsConfig) (count int, err error) {
	extractions, err := AnalyzeExtractions(sql, config)
	if err != nil {
		return
	}
	count = len(extractions)
	return
}
