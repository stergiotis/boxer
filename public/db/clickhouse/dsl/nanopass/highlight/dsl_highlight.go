package highlight

import (
	"fmt"
	"html"
	"strings"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// CategoryE classifies a token for highlighting.
type CategoryE int

const (
	CatPlain        CategoryE = iota // unclassified / default
	CatKeyword                       // SQL keywords (SELECT, FROM, WHERE, ...)
	CatOperator                      // logical/comparison operators (AND, OR, NOT, IN, LIKE, BETWEEN)
	CatIdentifier                    // bare identifier (fallback when no semantic info)
	CatTableName                     // table name in FROM/JOIN
	CatTableAlias                    // alias definition in FROM/JOIN (the "o" in "orders AS o")
	CatColumnName                    // column reference
	CatColumnAlias                   // alias definition in SELECT (the "total" in "sum(a) AS total")
	CatCTEName                       // CTE name in WITH definition or FROM reference
	CatFunctionName                  // function/aggregate name
	CatDatabaseName                  // database qualifier (the "db" in "db.table")
	CatTypeName                      // type name in CAST, param slots
	CatStringLit                     // 'string literal'
	CatNumberLit                     // 42, 3.14, 0xFF
	CatPunctuation                   // ( ) [ ] , . ; :
	CatComment                       // -- or /* */
	CatWhitespace                    // spaces, tabs, newlines
	CatParamSlot                     // {name: Type} parameter slot
)

// Span represents a highlighted region of the input SQL. Start/Stop are
// byte offsets (half-open, suitable for slicing the input string); the
// lexer reports rune offsets, which are converted during lexing.
type Span struct {
	Start    int    // byte offset (inclusive)
	Stop     int    // byte offset (exclusive)
	Text     string // the text of the span
	Category CategoryE
}

// Highlight performs semantic highlighting on a ClickHouse SQL string.
// It first lexes the input for baseline token classification, then parses
// and walks the CST to refine identifiers into semantic categories
// (table names, column names, function names, aliases, etc.).
//
// If parsing fails, lexical-only highlighting is returned.
func Highlight(sql string) (spans []Span) {
	// Phase 1: Lex — produces baseline classification
	spans = lexHighlight(sql)

	// Phase 2: Parse + semantic refinement
	pr, err := nanopass.Parse(sql)
	if err != nil {
		// Lexical-only fallback — apply the same function-name lookahead
		// HighlightLex uses, so both lex-tier paths color identically.
		refineFunctionCalls(spans)
		return
	}

	// Build a token index → span index map for fast lookup
	tokenToSpan := buildTokenToSpanMap(pr, spans)

	// Walk CST and refine categories
	semanticRefine(pr, spans, tokenToSpan)

	return
}

// --- Phase 1: Lexical highlighting ---

func lexHighlight(sql string) (spans []Span) {
	lexer := grammar1.NewClickHouseLexer(antlr.NewInputStream(sql))
	lexer.RemoveErrorListeners()

	// Tokens arrive in source order; advance a rune→byte cursor alongside.
	// Advancing by rune count with utf8.DecodeRuneInString matches Go's
	// []rune(sql) conversion (1 byte per invalid UTF-8 byte) so Start/Stop
	// stay valid byte slices of sql even on malformed UTF-8 input.
	byteOff := 0
	runeOff := 0

	spans = make([]Span, 0, 64)
	for {
		tok := lexer.NextToken()
		if tok.GetTokenType() == antlr.TokenEOF {
			break
		}

		// Characters the lexer cannot recognise produce no token at all: it
		// reports an error (nobody is listening — highlighting never fails)
		// and skips them, so the cursor has to catch up to the next token's
		// start. Claim the skipped bytes as a span of their own, or they
		// would be absent from the output and break the coverage contract —
		// a CodeViewJob draws only the bytes some section covers, so an
		// unclaimed byte silently loses its glyph.
		skipped := byteOff
		for runeOff < tok.GetStart() && byteOff < len(sql) {
			_, sz := utf8.DecodeRuneInString(sql[byteOff:])
			byteOff += sz
			runeOff++
		}
		if byteOff > skipped {
			spans = append(spans, unrecognisedSpan(sql, skipped, byteOff))
		}
		start := byteOff
		tokRunes := tok.GetStop() - tok.GetStart() + 1
		for r := 0; r < tokRunes && byteOff < len(sql); r++ {
			_, sz := utf8.DecodeRuneInString(sql[byteOff:])
			byteOff += sz
			runeOff++
		}
		stop := byteOff

		cat := classifyTokenType(tok.GetTokenType(), tok.GetChannel())

		spans = append(spans, Span{
			Start:    start,
			Stop:     stop,
			Text:     sql[start:stop],
			Category: cat,
		})
	}

	// Unrecognised characters at the very end have no following token to
	// trigger the catch-up above.
	if byteOff < len(sql) {
		spans = append(spans, unrecognisedSpan(sql, byteOff, len(sql)))
	}

	return
}

// unrecognisedSpan covers bytes the lexer refused, categorised as CatPlain.
// CatPlain is the documented fallback and is what classifyTokenType already
// returns for recognised-but-unclassified tokens, so no consumer needs to
// learn a new category — notably [github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview]
// indexes its palette by category into a fixed-size array, where an unknown
// value would panic at render rather than fail a build. If a consumer ever
// wants to mark these visually, that is a new category plus a palette entry,
// not a change here.
func unrecognisedSpan(sql string, start, stop int) Span {
	return Span{
		Start:    start,
		Stop:     stop,
		Text:     sql[start:stop],
		Category: CatPlain,
	}
}

func classifyTokenType(tokenType int, channel int) CategoryE {
	if channel == antlr.LexerHidden {
		switch tokenType {
		case grammar1.ClickHouseLexerWHITESPACE:
			return CatWhitespace
		case grammar1.ClickHouseLexerSINGLE_LINE_COMMENT, grammar1.ClickHouseLexerMULTI_LINE_COMMENT:
			return CatComment
		default:
			return CatWhitespace
		}
	}

	switch tokenType {
	case grammar1.ClickHouseLexerIDENTIFIER:
		return CatIdentifier

	case grammar1.ClickHouseLexerSTRING_LITERAL:
		return CatStringLit

	case grammar1.ClickHouseLexerDECIMAL_LITERAL,
		grammar1.ClickHouseLexerHEXADECIMAL_LITERAL,
		grammar1.ClickHouseLexerOCTAL_LITERAL,
		grammar1.ClickHouseLexerFLOATING_LITERAL:
		return CatNumberLit

	case grammar1.ClickHouseLexerLPAREN,
		grammar1.ClickHouseLexerRPAREN,
		grammar1.ClickHouseLexerLBRACKET,
		grammar1.ClickHouseLexerRBRACKET,
		grammar1.ClickHouseLexerLBRACE,
		grammar1.ClickHouseLexerRBRACE,
		grammar1.ClickHouseLexerCOMMA,
		grammar1.ClickHouseLexerDOT,
		grammar1.ClickHouseLexerSEMICOLON,
		grammar1.ClickHouseLexerCOLON,
		grammar1.ClickHouseLexerDOUBLE_COLON,
		grammar1.ClickHouseLexerQUERY:
		return CatPunctuation

	case grammar1.ClickHouseLexerPLUS,
		grammar1.ClickHouseLexerDASH,
		grammar1.ClickHouseLexerASTERISK,
		grammar1.ClickHouseLexerSLASH,
		grammar1.ClickHouseLexerPERCENT,
		grammar1.ClickHouseLexerEQ_DOUBLE,
		grammar1.ClickHouseLexerEQ_SINGLE,
		grammar1.ClickHouseLexerNOT_EQ,
		grammar1.ClickHouseLexerLE,
		grammar1.ClickHouseLexerGE,
		grammar1.ClickHouseLexerLT,
		grammar1.ClickHouseLexerGT,
		grammar1.ClickHouseLexerCONCAT,
		grammar1.ClickHouseLexerARROW:
		return CatPunctuation

	case grammar1.ClickHouseLexerAND, grammar1.ClickHouseLexerOR, grammar1.ClickHouseLexerNOT,
		grammar1.ClickHouseLexerIN, grammar1.ClickHouseLexerLIKE, grammar1.ClickHouseLexerILIKE,
		grammar1.ClickHouseLexerBETWEEN, grammar1.ClickHouseLexerIS, grammar1.ClickHouseLexerGLOBAL:
		return CatOperator

	case grammar1.ClickHouseLexerINF, grammar1.ClickHouseLexerNAN_SQL:
		return CatNumberLit

	case grammar1.ClickHouseLexerNULL_SQL:
		return CatKeyword

	case grammar1.ClickHouseLexerJSON_FALSE, grammar1.ClickHouseLexerJSON_TRUE:
		return CatNumberLit

	default:
		// All remaining keyword tokens precede IDENTIFIER in the lexer table.
		if tokenType >= 1 && tokenType < grammar1.ClickHouseLexerIDENTIFIER {
			return CatKeyword
		}
		return CatPlain
	}
}

// --- Phase 2: Semantic refinement ---

// buildTokenToSpanMap pairs parser tokens with lexer spans. Both sequences
// come from the same lexer over the same input, so a single parallel sweep
// suffices (the spans carry byte offsets, the tokens rune offsets, so
// offsets cannot be compared directly).
//
// The two line up 1:1 whenever this runs, but not by construction:
// [lexHighlight] also emits a span per run of unrecognised bytes. Those
// appear only when the lexer errored, which makes
// [github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass.Parse] fail,
// so [Highlight] has already taken its lexical-only fallback and never
// reaches here. The text check keeps that reasoning from being load-bearing:
// an unpaired span is skipped rather than shifting every subsequent token
// onto the wrong span.
func buildTokenToSpanMap(pr *nanopass.ParseResult, spans []Span) (tokenToSpan map[int]int) {
	tokenToSpan = make(map[int]int, len(spans))
	spanIdx := 0
	for j := 0; j < pr.TokenStream.Size(); j++ {
		tok := pr.TokenStream.Get(j)
		if tok.GetTokenType() == antlr.TokenEOF {
			break
		}
		tokText := tok.GetText()
		for spanIdx < len(spans) && spans[spanIdx].Text != tokText {
			spanIdx++
		}
		if spanIdx >= len(spans) {
			break
		}
		tokenToSpan[tok.GetTokenIndex()] = spanIdx
		spanIdx++
	}
	return
}

func semanticRefine(pr *nanopass.ParseResult, spans []Span, tokenToSpan map[int]int) {
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		switch c := ctx.(type) {

		// --- Function names ---
		case *grammar1.ColumnExprFunctionContext:
			if ident := c.Identifier(); ident != nil {
				refineIdentifier(ident, spans, tokenToSpan, CatFunctionName)
			}

		case *grammar1.TableFunctionExprContext:
			if ident := c.Identifier(); ident != nil {
				refineIdentifier(ident, spans, tokenToSpan, CatFunctionName)
			}

		case *grammar1.SettingFunctionContext:
			if ident := c.Identifier(); ident != nil {
				refineIdentifier(ident, spans, tokenToSpan, CatFunctionName)
			}

		case *grammar1.SettingFunctionEmptyContext:
			if ident := c.Identifier(); ident != nil {
				refineIdentifier(ident, spans, tokenToSpan, CatFunctionName)
			}

		// --- Window function names ---
		case *grammar1.ColumnExprWinFunctionContext:
			if ident := c.Identifier(); ident != nil {
				refineIdentifier(ident, spans, tokenToSpan, CatFunctionName)
			}

		case *grammar1.ColumnExprWinFunctionTargetContext:
			if ident := c.Identifier(0); ident != nil {
				refineIdentifier(ident, spans, tokenToSpan, CatFunctionName)
			}

		// --- Table identifiers in FROM/JOIN, INSERT INTO, and t.* ---
		case *grammar1.TableIdentifierContext:
			if isTableContext(c) {
				refineTableIdentifier(c, spans, tokenToSpan)
			}

		// --- Table aliases ---
		case *grammar1.TableExprAliasContext:
			for i := 0; i < c.GetChildCount(); i++ {
				child := c.GetChild(i)
				if ident, ok := child.(*grammar1.IdentifierContext); ok {
					refineIdentifier(ident, spans, tokenToSpan, CatTableAlias)
				}
				if alias, ok := child.(*grammar1.AliasContext); ok {
					refineLeafTokens(alias, spans, tokenToSpan, CatTableAlias)
				}
			}

		// --- Column aliases ---
		case *grammar1.ColumnExprAliasContext:
			for i := 0; i < c.GetChildCount(); i++ {
				child := c.GetChild(i)
				if ident, ok := child.(*grammar1.IdentifierContext); ok {
					refineIdentifier(ident, spans, tokenToSpan, CatColumnAlias)
				}
				if alias, ok := child.(*grammar1.AliasContext); ok {
					refineLeafTokens(alias, spans, tokenToSpan, CatColumnAlias)
				}
			}

		// --- CTE names ---
		case *grammar1.NamedQueryContext:
			if c.Identifier() != nil {
				refineIdentifier(c.Identifier(), spans, tokenToSpan, CatCTEName)
			}

		// --- Column identifiers (qualified and unqualified) ---
		case *grammar1.ColumnIdentifierContext:
			qualified := false
			if cq := c.ColumnQualifier(); cq != nil {
				qualified = true
				if cqCtx, ok := cq.(*grammar1.ColumnQualifierContext); ok {
					if cqCtx.DatabaseIdentifier() != nil {
						if dbIdent, ok := cqCtx.DatabaseIdentifier().(*grammar1.DatabaseIdentifierContext); ok && dbIdent.Identifier() != nil {
							refineIdentifier(dbIdent.Identifier(), spans, tokenToSpan, CatDatabaseName)
						}
					}
					if cqCtx.Identifier() != nil {
						refineIdentifier(cqCtx.Identifier(), spans, tokenToSpan, CatTableName)
					}
				}
			}
			if ni := c.NestedIdentifier(); ni != nil {
				refineNestedIdentifier(ni.(*grammar1.NestedIdentifierContext), qualified, spans, tokenToSpan)
			}

		// --- INSERT column list ---
		case *grammar1.ColumnsClauseContext:
			for _, ni := range c.AllNestedIdentifier() {
				if niCtx, ok := ni.(*grammar1.NestedIdentifierContext); ok {
					refineNestedIdentifier(niCtx, true, spans, tokenToSpan)
				}
			}

		// --- Parameter slots {name: Type} (expression, table, db, qualifier) ---
		case *grammar1.ParamSlotContext:
			refineAllTokens(c, spans, tokenToSpan, CatParamSlot)

		// --- Type names (CAST, ::, etc.; skipped inside ParamSlot because CatParamSlot is not overwritten) ---
		case *grammar1.ColumnTypeExprSimpleContext:
			if c.Identifier() != nil {
				refineIdentifier(c.Identifier(), spans, tokenToSpan, CatTypeName)
			}

		case *grammar1.ColumnTypeExprComplexContext:
			if c.Identifier() != nil {
				refineIdentifier(c.Identifier(), spans, tokenToSpan, CatTypeName)
			}

		case *grammar1.ColumnTypeExprParamContext:
			if c.Identifier() != nil {
				refineIdentifier(c.Identifier(), spans, tokenToSpan, CatTypeName)
			}

		case *grammar1.ColumnTypeExprEnumContext:
			if c.Identifier() != nil {
				refineIdentifier(c.Identifier(), spans, tokenToSpan, CatTypeName)
			}

		case *grammar1.ColumnTypeExprNestedContext:
			idents := c.AllIdentifier()
			if len(idents) > 0 {
				refineIdentifier(idents[0], spans, tokenToSpan, CatTypeName)
				for _, field := range idents[1:] {
					refineIdentifier(field, spans, tokenToSpan, CatColumnName)
				}
			}
		}

		return true
	})

	// Second pass: refine CTE references using lexical scope resolution.
	refineCTEReferences(pr, spans, tokenToSpan)
}

func refineTableIdentifier(tid *grammar1.TableIdentifierContext, spans []Span, tokenToSpan map[int]int) {
	if tid.Identifier() != nil {
		refineIdentifier(tid.Identifier(), spans, tokenToSpan, CatTableName)
	}
	if tid.DatabaseIdentifier() != nil {
		if dbIdent, ok := tid.DatabaseIdentifier().(*grammar1.DatabaseIdentifierContext); ok && dbIdent.Identifier() != nil {
			refineIdentifier(dbIdent.Identifier(), spans, tokenToSpan, CatDatabaseName)
		}
	}
}

func refineIdentifier(ident antlr.RuleNode, spans []Span, tokenToSpan map[int]int, cat CategoryE) {
	identCtx, ok := ident.(antlr.ParserRuleContext)
	if !ok {
		return
	}
	refineLeafTokens(identCtx, spans, tokenToSpan, cat)
}

func refineLeafTokens(ctx antlr.ParserRuleContext, spans []Span, tokenToSpan map[int]int, cat CategoryE) {
	start := ctx.GetStart()
	stop := ctx.GetStop()
	if start == nil || stop == nil {
		return
	}
	for idx := start.GetTokenIndex(); idx <= stop.GetTokenIndex(); idx++ {
		if spanIdx, ok := tokenToSpan[idx]; ok {
			prev := spans[spanIdx].Category
			if prev == CatIdentifier ||
				prev == CatKeyword ||
				prev == CatOperator ||
				prev == CatNumberLit ||
				prev == CatPlain ||
				prev == CatTableName {
				spans[spanIdx].Category = cat
			}
		}
	}
}

func refineAllTokens(ctx antlr.ParserRuleContext, spans []Span, tokenToSpan map[int]int, cat CategoryE) {
	start := ctx.GetStart()
	stop := ctx.GetStop()
	if start == nil || stop == nil {
		return
	}
	for idx := start.GetTokenIndex(); idx <= stop.GetTokenIndex(); idx++ {
		if spanIdx, ok := tokenToSpan[idx]; ok {
			prev := spans[spanIdx].Category
			if prev == CatWhitespace || prev == CatComment {
				continue
			}
			spans[spanIdx].Category = cat
		}
	}
}

func refineNestedIdentifier(ni *grammar1.NestedIdentifierContext, qualified bool, spans []Span, tokenToSpan map[int]int) {
	children := make([]antlr.ParserRuleContext, 0, 2)
	for i := 0; i < ni.GetChildCount(); i++ {
		if ident, ok := ni.GetChild(i).(*grammar1.IdentifierContext); ok {
			children = append(children, ident)
		}
	}

	if qualified || len(children) == 1 {
		for _, child := range children {
			refineLeafTokens(child, spans, tokenToSpan, CatColumnName)
		}
	} else if len(children) == 2 {
		// Unqualified two-part nestedIdentifier (e.g. a.b when no ColumnQualifier was present)
		refineLeafTokens(children[0], spans, tokenToSpan, CatTableName)
		refineLeafTokens(children[1], spans, tokenToSpan, CatColumnName)
	}
}

func refineCTEReferences(pr *nanopass.ParseResult, spans []Span, tokenToSpan map[int]int) {
	scopes, err := nanopass.BuildScopes(pr, "")
	if err != nil {
		return
	}
	for _, scope := range nanopass.FlattenScopes(scopes) {
		for _, ts := range scope.Tables {
			if !ts.IsCTE || ts.Node == nil {
				continue
			}
			if tid, ok := ts.Node.(*grammar1.TableIdentifierContext); ok && tid.Identifier() != nil {
				refineIdentifier(tid.Identifier(), spans, tokenToSpan, CatCTEName)
			}
		}
		if scope.Node == nil {
			continue
		}
		// Resolve 3-part `t.nested.subcol` where ANTLR parsed `t` as
		// DatabaseIdentifier and `nested` as TableIdentifier. When `t` matches
		// a table/alias in scope (and `(t, nested)` is not an explicit `db.table`
		// in scope), reclassify `t` as table/CTE and `nested` as column.
		nanopass.WalkCST(scope.Node, func(ctx antlr.ParserRuleContext) bool {
			if ctx != scope.Node {
				switch ctx.(type) {
				case *grammar1.SelectStmtContext, *grammar1.SelectUnionStmtContext:
					return false
				}
			}
			ci, ok := ctx.(*grammar1.ColumnIdentifierContext)
			if !ok || ci.ColumnQualifier() == nil {
				return true
			}
			cq, ok := ci.ColumnQualifier().(*grammar1.ColumnQualifierContext)
			if !ok || cq.DatabaseIdentifier() == nil || cq.Identifier() == nil {
				return true
			}
			dbIdent, ok := cq.DatabaseIdentifier().(*grammar1.DatabaseIdentifierContext)
			if !ok || dbIdent.Identifier() == nil {
				return true
			}
			first := nanopass.DecodeIdentifier(dbIdent.Identifier().GetText())
			second := nanopass.DecodeIdentifier(cq.Identifier().GetText())
			ts := resolveTableInScopeChain(scope, first, second)
			if ts == nil {
				return true
			}
			firstCat := CatTableName
			if ts.IsCTE {
				firstCat = CatCTEName
			}
			reclassifyTokens(dbIdent.Identifier(), spans, tokenToSpan, firstCat)
			reclassifyTokens(cq.Identifier(), spans, tokenToSpan, CatColumnName)
			return true
		})
	}
}

func resolveTableInScopeChain(scope *nanopass.SelectScope, first, second string) *nanopass.TableSource {
	for cur := scope; cur != nil; cur = cur.Parent {
		for i := range cur.Tables {
			if cur.Tables[i].Database == first && cur.Tables[i].Table == second {
				return nil // explicit db.table in scope
			}
		}
		if ts, ok := cur.ResolveAlias(first); ok {
			return &ts
		}
	}
	return nil
}

func reclassifyTokens(ident antlr.RuleNode, spans []Span, tokenToSpan map[int]int, cat CategoryE) {
	ctx, ok := ident.(antlr.ParserRuleContext)
	if !ok {
		return
	}
	start := ctx.GetStart()
	stop := ctx.GetStop()
	if start == nil || stop == nil {
		return
	}
	for idx := start.GetTokenIndex(); idx <= stop.GetTokenIndex(); idx++ {
		if spanIdx, ok := tokenToSpan[idx]; ok {
			spans[spanIdx].Category = cat
		}
	}
}

func isTableContext(tid *grammar1.TableIdentifierContext) bool {
	switch tid.GetParent().(type) {
	case *grammar1.TableExprIdentifierContext,
		*grammar1.TableExprAliasContext,
		*grammar1.InsertStmtContext,
		*grammar1.ColumnsExprAsteriskContext,
		*grammar1.ColumnExprAsteriskContext:
		return true
	default:
		return false
	}
}

// --- Category metadata & Renderers ---

type categoryMetaEntry struct {
	name      string
	ansiCode  string
	htmlClass string
}

var categoryMeta = [...]categoryMetaEntry{
	CatPlain:        {name: "plain"},
	CatKeyword:      {name: "keyword", ansiCode: "\033[1;34m", htmlClass: "hl-kw"},
	CatOperator:     {name: "operator", ansiCode: "\033[34m", htmlClass: "hl-op"},
	CatIdentifier:   {name: "identifier"},
	CatTableName:    {name: "table", ansiCode: "\033[1;33m", htmlClass: "hl-tbl"},
	CatTableAlias:   {name: "table_alias", ansiCode: "\033[33m", htmlClass: "hl-ta"},
	CatColumnName:   {name: "column", ansiCode: "\033[36m", htmlClass: "hl-col"},
	CatColumnAlias:  {name: "column_alias", ansiCode: "\033[1;36m", htmlClass: "hl-ca"},
	CatCTEName:      {name: "cte", ansiCode: "\033[1;35m", htmlClass: "hl-cte"},
	CatFunctionName: {name: "function", ansiCode: "\033[32m", htmlClass: "hl-fn"},
	CatDatabaseName: {name: "database", ansiCode: "\033[33m", htmlClass: "hl-db"},
	CatTypeName:     {name: "type", ansiCode: "\033[35m", htmlClass: "hl-ty"},
	CatStringLit:    {name: "string", ansiCode: "\033[31m", htmlClass: "hl-str"},
	CatNumberLit:    {name: "number", ansiCode: "\033[91m", htmlClass: "hl-num"},
	CatPunctuation:  {name: "punctuation", htmlClass: "hl-pn"},
	CatComment:      {name: "comment", ansiCode: "\033[90m", htmlClass: "hl-cmt"},
	CatWhitespace:   {name: "whitespace"},
	CatParamSlot:    {name: "param_slot", ansiCode: "\033[95m", htmlClass: "hl-ps"},
}

func metaFor(cat CategoryE) (entry categoryMetaEntry, ok bool) {
	if cat >= 0 && int(cat) < len(categoryMeta) {
		return categoryMeta[cat], true
	}
	return categoryMetaEntry{}, false
}

// RenderANSI renders highlighted spans as ANSI terminal output.
func RenderANSI(spans []Span) string {
	var sb strings.Builder
	sb.Grow(256)

	for _, span := range spans {
		meta, _ := metaFor(span.Category)
		if meta.ansiCode != "" {
			sb.WriteString(meta.ansiCode)
			sb.WriteString(span.Text)
			sb.WriteString("\033[0m")
		} else {
			sb.WriteString(span.Text)
		}
	}

	return sb.String()
}

// RenderHTML renders highlighted spans as an HTML fragment with CSS classes.
// The output is a <code> block. Use HighlightCSS() for the corresponding stylesheet.
func RenderHTML(spans []Span) string {
	var sb strings.Builder
	sb.Grow(512)
	sb.WriteString(`<code class="hl-sql">`)

	for _, span := range spans {
		meta, _ := metaFor(span.Category)
		escaped := html.EscapeString(span.Text)
		if meta.htmlClass != "" {
			sb.WriteString(`<span class="`)
			sb.WriteString(meta.htmlClass)
			sb.WriteString(`">`)
			sb.WriteString(escaped)
			sb.WriteString(`</span>`)
		} else {
			sb.WriteString(escaped)
		}
	}

	sb.WriteString(`</code>`)
	return sb.String()
}

// HighlightCSS returns a CSS stylesheet for the HTML highlighter.
// Provides both a light theme and a dark theme via prefers-color-scheme.
func HighlightCSS() string {
	return `.hl-sql {
  font-family: 'JetBrains Mono', 'Fira Code', 'Consolas', monospace;
  font-size: 14px;
  line-height: 1.5;
  white-space: pre-wrap;
  tab-size: 4;
}

/* Light theme */
.hl-kw  { color: #0033b3; font-weight: bold; }
.hl-op  { color: #0033b3; }
.hl-tbl { color: #986801; font-weight: bold; }
.hl-ta  { color: #986801; font-style: italic; }
.hl-col { color: #005f87; }
.hl-ca  { color: #005f87; font-weight: bold; }
.hl-cte { color: #8700af; font-weight: bold; }
.hl-fn  { color: #067d17; }
.hl-db  { color: #986801; }
.hl-ty  { color: #8700af; }
.hl-str { color: #a31515; }
.hl-num { color: #1750eb; }
.hl-cmt { color: #8c8c8c; font-style: italic; }
.hl-ps  { color: #af00d7; }
.hl-pn  { color: #383a42; }

/* Dark theme */
@media (prefers-color-scheme: dark) {
  .hl-kw  { color: #569cd6; font-weight: bold; }
  .hl-op  { color: #569cd6; }
  .hl-tbl { color: #dcdcaa; font-weight: bold; }
  .hl-ta  { color: #dcdcaa; font-style: italic; }
  .hl-col { color: #9cdcfe; }
  .hl-ca  { color: #9cdcfe; font-weight: bold; }
  .hl-cte { color: #c586c0; font-weight: bold; }
  .hl-fn  { color: #4ec9b0; }
  .hl-db  { color: #dcdcaa; }
  .hl-ty  { color: #c586c0; }
  .hl-str { color: #ce9178; }
  .hl-num { color: #b5cea8; }
  .hl-cmt { color: #6a9955; font-style: italic; }
  .hl-ps  { color: #d4a0ff; }
  .hl-pn  { color: #d4d4d4; }
}
`
}

// CategoryName returns a human-readable name for a category.
func CategoryName(cat CategoryE) string {
	if meta, ok := metaFor(cat); ok {
		return meta.name
	}
	return fmt.Sprintf("unknown(%d)", int(cat))
}
