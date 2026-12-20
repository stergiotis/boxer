package analysis

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// InOperandTables returns the names on the right of an IN — the NOT, GLOBAL
// and function-call forms (`in(x, t)`) included — that the server may read as
// a table.
//
// The grammar reads `x IN t` with a column on the right, so such a name is in
// neither [ExtractTables] nor a scope's tables. The server takes t for an
// alias, a WITH name or a column where one is visible, and for a table
// otherwise. The first two are left out here. Columns cannot be: the text
// does not say which columns a table has. A gate that holds a statement to
// certain tables must therefore refuse each name returned unless it knows it
// for a column.
func InOperandTables(pr *nanopass.ParseResult) (refs []TableRef) {
	if !isGrammar1Tree(pr) {
		return
	}
	visible := visibleNames(pr)
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		var operand antlr.Tree
		switch c := ctx.(type) {
		case *grammar1.ColumnExprPrecedence3Context:
			if c.IN() != nil {
				operand = c.ColumnExpr(1)
			}
		case *grammar1.ColumnExprFunctionContext:
			if args := c.ColumnArgList(); isInFunction(c.Identifier()) && args != nil {
				if all := args.(*grammar1.ColumnArgListContext).AllColumnArgExpr(); len(all) >= 2 {
					operand = all[1]
				}
			}
		case *grammar1.TableFunctionExprContext:
			if args := c.TableArgList(); isInFunction(c.Identifier()) && args != nil {
				if all := args.(*grammar1.TableArgListContext).AllTableArgExpr(); len(all) >= 2 {
					operand = all[1]
				}
			}
		}
		if operand == nil {
			return true
		}
		ref, ok := nameOperand(operand)
		if !ok || (ref.Database == "" && visible.sees(ctx, ref.Table)) {
			return true
		}
		refs = append(refs, ref)
		return true
	})
	return
}

// isInFunction recognises the call forms of IN: in, notIn, globalIn, nullIn,
// their combinations and the IgnoreSet variants.
func isInFunction(id grammar1.IIdentifierContext) bool {
	name, ok := identifierName(id)
	if !ok {
		return false
	}
	name = strings.ToLower(name)
	name = strings.TrimPrefix(name, "global")
	name = strings.TrimPrefix(name, "not")
	name = strings.TrimPrefix(name, "null")
	name = strings.TrimSuffix(name, "ignoreset")
	return name == "in"
}

// nameOperand is the name operand consists of, under any parentheses and
// aliases. ok is false for any other expression.
func nameOperand(operand antlr.Tree) (ref TableRef, ok bool) {
	for {
		switch c := operand.(type) {
		case *grammar1.ColumnArgExprContext:
			operand = c.ColumnExpr()
		case *grammar1.ColumnExprParensContext:
			operand = c.ColumnExpr()
		case *grammar1.ColumnExprAliasContext:
			operand = c.ColumnExpr()
		case *grammar1.ColumnExprIdentifierContext:
			return nameRef(c)
		case *grammar1.TableArgExprContext:
			if c.NestedIdentifier() == nil {
				return
			}
			return nameRef(c)
		default:
			return
		}
	}
}

// nameRef splits the dotted name under ctx: the last part is the table, what
// is before it the database.
func nameRef(ctx antlr.ParserRuleContext) (ref TableRef, ok bool) {
	var parts []string
	nanopass.WalkCST(ctx, func(n antlr.ParserRuleContext) bool {
		if id, is := n.(*grammar1.IdentifierContext); is {
			parts = append(parts, nanopass.DecodeIdentifier(id.GetText()))
			return false
		}
		return true
	})
	if len(parts) == 0 {
		return
	}
	last := len(parts) - 1
	return TableRef{Database: strings.Join(parts[:last], "."), Table: parts[last]}, true
}

// nameScopes holds, per name an expression alias, a WITH item or a lambda
// parameter declares, the nodes inside which it is visible.
type nameScopes map[string][]antlr.Tree

// sees reports whether a declaration of name is visible at ctx.
func (inst nameScopes) sees(ctx antlr.Tree, name string) bool {
	for _, owner := range inst[name] {
		for n := ctx; n != nil; n = n.GetParent() {
			if n == owner {
				return true
			}
		}
	}
	return false
}

func visibleNames(pr *nanopass.ParseResult) (names nameScopes) {
	names = make(nameScopes)
	declare := func(id antlr.Tree, owner antlr.Tree) {
		if rule, is := id.(antlr.ParserRuleContext); is && owner != nil {
			name := nanopass.DecodeIdentifier(rule.GetText())
			names[name] = append(names[name], owner)
		}
	}
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		switch c := ctx.(type) {
		case *grammar1.ColumnExprAliasContext:
			if a := c.Alias(); a != nil {
				declare(a, declaringSelect(ctx))
			} else {
				declare(c.Identifier(), declaringSelect(ctx))
			}
		case *grammar1.NamedQueryContext:
			declare(c.Identifier(), declaringSelect(ctx))
		case *grammar1.ColumnLambdaExprContext:
			for _, p := range c.AllIdentifier() {
				declare(p, c)
			}
		}
		return true
	})
	return
}

// declaringSelect is the SELECT, or for a WITH item the arm or chain of
// them, that a name declared at ctx belongs to.
func declaringSelect(ctx antlr.Tree) (owner antlr.Tree) {
	for n := ctx.GetParent(); n != nil; n = n.GetParent() {
		switch n.(type) {
		case *grammar1.SelectStmtContext, *grammar1.SelectUnionStmtItemContext, *grammar1.SelectUnionStmtContext:
			return n
		}
	}
	return nil
}

// TableFunctionsReadingNamed returns the table functions read as a table in
// pr that may read a table or file by a name in their arguments (`merge`,
// `loop`, `dictionary`, …), as opposed to one that makes its rows from its
// arguments. A function the vocabulary does not know counts.
func TableFunctionsReadingNamed(pr *nanopass.ParseResult) (names []string) {
	if !isGrammar1Tree(pr) {
		return
	}
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		if c, is := ctx.(*grammar1.TableFunctionExprContext); is && readAsTable(c) {
			name, _ := identifierName(c.Identifier())
			if _, rows := rowMakingTableFunctions[strings.ToLower(name)]; !rows {
				names = append(names, name)
			}
		}
		return true
	})
	return
}

// rowMakingTableFunctions read nothing but their arguments. view() is among
// them: its argument is a SELECT, whose tables are found like any other's.
var rowMakingTableFunctions = map[string]struct{}{
	"numbers": {}, "numbers_mt": {}, "zeros": {}, "zeros_mt": {}, "primes": {},
	"generaterandom": {}, "generate_series": {}, "generateseries": {},
	"values": {}, "sqlstandardvalues": {}, "format": {}, "null": {}, "view": {},
}
