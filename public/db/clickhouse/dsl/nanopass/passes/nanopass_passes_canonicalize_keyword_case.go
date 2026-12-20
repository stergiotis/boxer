package passes

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// CanonicalizeKeywordCase uppercases all SQL keywords while preserving
// identifier and literal case. ClickHouse identifiers are case-sensitive, so
// context-dependent keywords used as identifiers (e.g. `system.tables`) keep
// their original case — the pass collects every IdentifierContext leaf's
// token indices and skips them when uppercasing.
var CanonicalizeKeywordCase = nanopass.LiftBodyPass(
	"CanonicalizeKeywordCase",
	canonicalizeKeywordCaseImpl,
	nanopass.PassProperties{
		Idempotent: true,
		Reads:      nanopass.RegionBody,
		Writes:     nanopass.RegionBody,
	},
)

func canonicalizeKeywordCaseImpl(sql string) (result string, err error) {
	pr, err := nanopass.Parse(sql)
	if err != nil {
		err = eh.Errorf("CanonicalizeKeywordCase: %w", err)
		return
	}
	rw := nanopass.NewRewriter(pr)

	identifierTokens := collectIdentifierTokenIndices(pr.Tree)

	for i := 0; i < pr.TokenStream.Size(); i++ {
		tok := pr.TokenStream.Get(i)
		if !isKeywordToken(tok) {
			continue
		}
		if identifierTokens[tok.GetTokenIndex()] {
			continue
		}
		nanopass.ReplaceToken(rw, tok.GetTokenIndex(), strings.ToUpper(tok.GetText()))
	}

	result = nanopass.GetText(rw)
	return
}

// collectIdentifierTokenIndices returns the set of token indices that sit under
// an IdentifierContext, AliasContext, or IdentifierOrNullContext (e.g. FORMAT
// Null), i.e. tokens the parser bound as names rather than as structural
// keywords. Bare `ALL` in `GROUP BY ALL` / `ORDER BY ALL` is excluded so it is
// normalized as a keyword consistently with CanonicalizeIdentifiers.
func collectIdentifierTokenIndices(tree antlr.Tree) map[int]bool {
	indices := make(map[int]bool, 16)
	bareAll := make(map[int]bool)
	nanopass.WalkCST(tree, func(ctx antlr.ParserRuleContext) bool {
		switch c := ctx.(type) {
		case *grammar1.GroupByClauseContext:
			if c.LPAREN() == nil {
				if list, ok := c.ColumnExprList().(*grammar1.ColumnExprListContext); ok && len(list.AllColumnsExpr()) == 1 {
					if idx, ok := bareAllKeywordTokenIndex(list.ColumnsExpr(0)); ok {
						bareAll[idx] = true
					}
				}
			}
			return true
		case *grammar1.OrderByClauseContext:
			if list, ok := c.OrderExprList().(*grammar1.OrderExprListContext); ok && len(list.AllOrderExpr()) == 1 {
				if e := list.OrderExpr(0).ColumnExpr(); e != nil {
					if idx, ok := bareAllKeywordTokenIndex(e); ok {
						bareAll[idx] = true
					}
				}
			}
			return true
		case *grammar1.IdentifierContext, *grammar1.AliasContext, *grammar1.IdentifierOrNullContext:
			if tok := ctx.GetStart(); tok != nil && !bareAll[tok.GetTokenIndex()] {
				indices[tok.GetTokenIndex()] = true
			}
			return false
		}
		return true
	})
	return indices
}

func bareAllKeywordTokenIndex(node antlr.Tree) (int, bool) {
	if col, ok := node.(*grammar1.ColumnsExprColumnContext); ok {
		node = col.ColumnExpr()
	}
	idExpr, ok := node.(*grammar1.ColumnExprIdentifierContext)
	if !ok {
		return -1, false
	}
	ci, ok := idExpr.ColumnIdentifier().(*grammar1.ColumnIdentifierContext)
	if !ok || ci.ColumnQualifier() != nil {
		return -1, false
	}
	ni, ok := ci.NestedIdentifier().(*grammar1.NestedIdentifierContext)
	if !ok || len(ni.AllIdentifier()) != 1 {
		return -1, false
	}
	tok := ni.Identifier(0).GetStart()
	if tok == nil || tok.GetTokenType() != grammar1.ClickHouseLexerALL {
		return -1, false
	}
	return tok.GetTokenIndex(), true
}

// isKeywordToken reports whether tok is a default-channel SQL keyword token.
func isKeywordToken(tok antlr.Token) bool {
	if tok == nil || tok.GetChannel() != antlr.TokenDefaultChannel {
		return false
	}
	switch tok.GetTokenType() {
	case antlr.TokenEOF,
		grammar1.ClickHouseLexerIDENTIFIER,
		grammar1.ClickHouseLexerJSON_TRUE,
		grammar1.ClickHouseLexerJSON_FALSE,
		grammar1.ClickHouseLexerSTRING_LITERAL,
		grammar1.ClickHouseLexerDECIMAL_LITERAL,
		grammar1.ClickHouseLexerHEXADECIMAL_LITERAL,
		grammar1.ClickHouseLexerOCTAL_LITERAL,
		grammar1.ClickHouseLexerFLOATING_LITERAL:
		return false
	}
	text := tok.GetText()
	if text == "" {
		return false
	}
	b := text[0]
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
