package nanopasstest

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// Grammar2Gap reports whether canonical, output of the canonicalisation
// pipeline that [nanopass.ParseCanonical] refused, is refused only for shapes
// grammar2 intentionally has no production for:
//
//   - a query-parameter slot whose type expression uses a keyword outside
//     grammar2's typeName list (Grammar1 over-accepts arbitrary keywords as
//     type names). Any expression inside a parameterised type is checked for
//     canonicality first so real canonicalisation bugs are not forgiven.
//   - an ORDER BY ... WITH FILL clause (intentionally excluded from grammar2
//     and the AST).
//
// It replaces each such shape with a stand-in grammar2 takes and parses the
// result again; ok is true when that parses, and gap names the shapes replaced.
func Grammar2Gap(canonical string) (gap string, ok bool) {
	pr, err := nanopass.Parse(canonical)
	if err != nil {
		return
	}
	rw := nanopass.NewRewriter(pr)
	var shapes []string
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		switch c := ctx.(type) {
		case *grammar1.ParamSlotContext:
			if _, err := nanopass.ParseCanonical("SELECT " + nanopass.NodeText(pr, c)); err != nil {
				if !paramSlotExprsCanonical(pr, c) {
					return false
				}
				shapes = append(shapes, "parameter slot "+nanopass.NodeText(pr, c))
				nanopass.ReplaceNode(rw, c, "{x:String}")
				return false
			}
		case *grammar1.OrderByClauseContext:
			if c.FILL() != nil {
				oel := c.OrderExprList()
				if oel == nil {
					return false
				}
				oelCtx, isCtx := oel.(antlr.ParserRuleContext)
				if !isCtx {
					return false
				}
				if !orderByFillExprsCanonical(pr, c) {
					return false
				}
				shapes = append(shapes, "ORDER BY WITH FILL")
				nanopass.ReplaceNode(rw, c, "ORDER BY "+nanopass.NodeText(pr, oelCtx))
				return false
			}
		}
		return true
	})
	if len(shapes) == 0 {
		return
	}
	if _, err = nanopass.ParseCanonical(nanopass.GetText(rw)); err != nil {
		return
	}
	gap = "grammar2 has no production for: " + strings.Join(shapes, "; ")
	ok = true
	return
}

// orderByFillExprsCanonical checks that every FROM/TO/STEP/STALENESS and
// INTERPOLATE expression attached to WITH FILL parses in Grammar2 so
// Grammar2Gap never masks uncanonicalised expressions inside WITH FILL.
func orderByFillExprsCanonical(pr *nanopass.ParseResult, ob *grammar1.OrderByClauseContext) bool {
	for _, expr := range ob.AllColumnExpr() {
		if exprCtx, ok := expr.(antlr.ParserRuleContext); ok {
			if _, err := nanopass.ParseCanonical("SELECT " + nanopass.NodeText(pr, exprCtx)); err != nil {
				return false
			}
		}
	}
	if interp := ob.InterpolateExprs(); interp != nil {
		for _, expr := range interp.AllColumnExpr() {
			if exprCtx, ok := expr.(antlr.ParserRuleContext); ok {
				if _, err := nanopass.ParseCanonical("SELECT " + nanopass.NodeText(pr, exprCtx)); err != nil {
					return false
				}
			}
		}
	}
	return true
}

// paramSlotExprsCanonical verifies that every columnExpr nested inside a
// ParamSlot's type parameter list parses in Grammar2, preventing Grammar2Gap
// from masking an uncanonicalised expression inside `{x: Type(a ? b : c)}`.
func paramSlotExprsCanonical(pr *nanopass.ParseResult, slot *grammar1.ParamSlotContext) bool {
	valid := true
	nanopass.WalkCST(slot, func(ctx antlr.ParserRuleContext) bool {
		if !valid {
			return false
		}
		if tp, ok := ctx.(*grammar1.ColumnTypeExprParamContext); ok {
			if cel := tp.ColumnExprList(); cel != nil {
				if _, err := nanopass.ParseCanonical("SELECT " + nanopass.NodeText(pr, cel.(antlr.ParserRuleContext))); err != nil {
					valid = false
					return false
				}
			}
		}
		return true
	})
	return valid
}
