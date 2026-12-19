package passes

import (
	"regexp"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// WrapColumnsWithDynamic returns a Pass that wraps individual column references
// matching the given regex pattern with COLUMNS('^column_name$') syntax.
//
// For example, with pattern `.*_id$`:
//
//	SELECT id, tenant_id, customer_id, amount FROM orders
//	→ SELECT id, COLUMNS('^tenant_id$'), COLUMNS('^customer_id$'), amount FROM orders
//
// Only bare column identifiers in the SELECT list are wrapped — qualified columns
// (table.column), expressions, function calls, aliases, and star expressions are
// left untouched.
//
// The pass is scope-aware: it processes all UNION ALL branches, CTE bodies,
// and subqueries.
func WrapColumnsWithDynamic(pattern string) nanopass.Pass {
	return nanopass.LiftBodyPass(
		"WrapColumnsWithDynamic",
		func(sql string) (result string, err error) {
			re, compileErr := regexp.Compile(pattern)
			if compileErr != nil {
				err = eb.Build().Str("pattern", pattern).Errorf("invalid column regex: %w", compileErr)
				return
			}

			pr, err := nanopass.Parse(sql)
			if err != nil {
				err = eh.Errorf("WrapColumnsWithDynamic: %w", err)
				return
			}
			rw := nanopass.NewRewriter(pr)

			scopes, err := nanopass.BuildScopes(pr, "")
			if err != nil {
				err = eh.Errorf("WrapColumnsWithDynamic: %w", err)
				return
			}
			for _, scope := range nanopass.FlattenScopes(scopes) {
				wrapColumnsInScope(rw, scope, re)
			}

			result = nanopass.GetText(rw)
			return
		},
		nanopass.PassProperties{
			Idempotent: true,
			Reads:      nanopass.RegionBody,
			Writes:     nanopass.RegionBody,
		},
	)
}

func wrapColumnsInScope(rw nanopass.RewriterI, scope *nanopass.SelectScope, re *regexp.Regexp) {
	stmt := scope.Node
	projClause, ok := stmt.ProjectionClause().(*grammar1.ProjectionClauseContext)
	if !ok || projClause == nil {
		return
	}
	cel, ok := projClause.ColumnExprList().(*grammar1.ColumnExprListContext)
	if !ok || cel == nil {
		return
	}
	withAliases := collectWithScalarAliases(stmt)
	projAliases := collectProjectionAliases(cel)

	for _, item := range cel.AllColumnsExpr() {
		colsExpr, ok := item.(*grammar1.ColumnsExprColumnContext)
		if !ok {
			continue
		}
		colName, isWrappable := extractBareColumnName(colsExpr)
		if !isWrappable {
			continue
		}
		if _, isWithAlias := withAliases[colName]; isWithAlias {
			continue
		}
		if _, isProjAlias := projAliases[colName]; isProjAlias {
			continue
		}
		if !re.MatchString(colName) {
			continue
		}
		nanopass.ReplaceNode(rw, colsExpr, "COLUMNS("+marshalling.EscapeString("^"+regexp.QuoteMeta(colName)+"$")+")")
	}
}

func collectProjectionAliases(cel *grammar1.ColumnExprListContext) map[string]struct{} {
	var aliases map[string]struct{}
	for _, item := range cel.AllColumnsExpr() {
		colsExpr, ok := item.(*grammar1.ColumnsExprColumnContext)
		if !ok || colsExpr.GetChildCount() == 0 {
			continue
		}
		al, ok := colsExpr.GetChild(0).(*grammar1.ColumnExprAliasContext)
		if !ok {
			continue
		}
		var raw string
		if id := al.Identifier(); id != nil {
			raw = id.GetText()
		} else if alias := al.Alias(); alias != nil {
			raw = alias.GetText()
		}
		if raw != "" {
			if aliases == nil {
				aliases = make(map[string]struct{}, 4)
			}
			aliases[nanopass.DecodeIdentifier(raw)] = struct{}{}
		}
	}
	return aliases
}

// extractBareColumnName checks if a ColumnsExprColumn contains a bare (unqualified,
// single-part, unaliased) column identifier and returns its decoded name.
func extractBareColumnName(colsExpr *grammar1.ColumnsExprColumnContext) (name string, ok bool) {
	if colsExpr.GetChildCount() == 0 {
		return
	}
	identExpr, isIdent := colsExpr.GetChild(0).(*grammar1.ColumnExprIdentifierContext)
	if !isIdent {
		return
	}
	colId, isColId := identExpr.ColumnIdentifier().(*grammar1.ColumnIdentifierContext)
	if !isColId || colId.ColumnQualifier() != nil {
		return
	}
	nested, isNested := colId.NestedIdentifier().(*grammar1.NestedIdentifierContext)
	if !isNested || len(nested.AllIdentifier()) != 1 {
		return
	}
	name = nanopass.DecodeIdentifier(nested.Identifier(0).GetText())
	ok = name != ""
	return
}
