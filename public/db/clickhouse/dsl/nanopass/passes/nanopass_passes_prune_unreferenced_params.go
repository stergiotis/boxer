package passes

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// PruneUnreferencedParams returns a Pass that drops grammarenv.Params entries
// whose extracted-param name no longer appears anywhere in the body — either as
// a `{name: Type}` slot or as a bare identifier (CTE-injected reference).
//
// Inline SET statements and WITH definition target aliases do not count as
// references. Only grammarenv.Params entries whose name parses against prefix
// (with or without ClickHouse's `param_` SET prefix) are candidates — session
// settings and user-named parameters are preserved verbatim.
//
// If prefix is empty, ParamPrefixExtracted is used.
func PruneUnreferencedParams(prefix string) nanopass.Pass {
	if prefix == "" {
		prefix = ParamPrefixExtracted
	}
	return nanopass.Pass{
		Name: "PruneUnreferencedParams",
		Apply: func(e *grammarenv.Environment, body string) (string, error) {
			referenced, err := collectReferencedParamNames(body, prefix)
			if err != nil {
				return "", eh.Errorf("PruneUnreferencedParams: %w", err)
			}
			if e == nil {
				return body, nil
			}
			for key := range e.Params {
				if _, _, parseErr := ParseParamName(key, prefix); parseErr != nil {
					continue
				}
				slotName := key
				if !strings.HasPrefix(prefix, grammarenv.ParamPrefix) && strings.HasPrefix(key, grammarenv.ParamPrefix) {
					slotName = strings.TrimPrefix(key, grammarenv.ParamPrefix)
				}
				if referenced[slotName] || referenced[key] {
					continue
				}
				delete(e.Params, key)
			}
			return body, nil
		},
		Properties: nanopass.PassProperties{
			Idempotent: true,
			Reads:      nanopass.RegionBody | nanopass.RegionParams,
			Writes:     nanopass.RegionParams,
		},
	}
}

// collectReferencedParamNames parses the body and returns the set of
// extracted-param names referenced in query expressions — both `{name: Type}`
// slots and bare identifier references. Inline SET statements and WITH
// definition target aliases are excluded.
func collectReferencedParamNames(body string, prefix string) (names map[string]bool, err error) {
	names = make(map[string]bool, 8)
	if strings.TrimSpace(body) == "" {
		return
	}
	pr, parseErr := nanopass.Parse(body)
	if parseErr != nil {
		err = eh.Errorf("collectReferencedParamNames: %w", parseErr)
		return
	}
	defTargetTokens := make(map[int]bool, 4)
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		switch c := ctx.(type) {
		case *grammar1.SetStmtContext:
			return false
		case *grammar1.NamedQueryContext:
			if id := c.Identifier(); id != nil && id.GetStart() != nil {
				defTargetTokens[id.GetStart().GetTokenIndex()] = true
			}
		case *grammar1.WithItemColumnsExprContext:
			if col, ok := c.ColumnsExpr().(*grammar1.ColumnsExprColumnContext); ok {
				if al, ok := col.ColumnExpr().(*grammar1.ColumnExprAliasContext); ok {
					if id := al.Identifier(); id != nil && id.GetStart() != nil {
						defTargetTokens[id.GetStart().GetTokenIndex()] = true
					}
					if alias := al.Alias(); alias != nil && alias.GetStart() != nil {
						defTargetTokens[alias.GetStart().GetTokenIndex()] = true
					}
				}
			}
		case *grammar1.ParamSlotContext:
			if id := c.Identifier(); id != nil {
				names[nanopass.DecodeIdentifier(id.GetText())] = true
			}
			return false
		case *grammar1.IdentifierContext:
			if tok := c.GetStart(); tok != nil && defTargetTokens[tok.GetTokenIndex()] {
				return false
			}
			// Decode first — CTE-injected references may have been
			// double-quoted by CanonicalizeIdentifiers.
			text := nanopass.DecodeIdentifier(c.GetText())
			if _, _, parseErr := ParseParamName(text, prefix); parseErr != nil {
				return false
			}
			names[text] = true
			return false
		}
		return true
	})
	return
}
