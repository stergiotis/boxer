package passes

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ColumnNameViolation describes a projection column whose resulting name failed validation.
type ColumnNameViolation struct {
	Name       string // the resulting column name (alias or inferred from expression)
	RawName    string // as it appears in SQL (may include quotes)
	Expression string // the full expression text
	IsAlias    bool   // true if the name comes from an explicit alias
	Line       int
	Column     int
	Err        error
}

func (inst *ColumnNameViolation) String() string {
	if inst.IsAlias {
		return fmt.Sprintf("line %d:%d — alias %q on expression %q does not match the required pattern",
			inst.Line, inst.Column, inst.Name, inst.Expression)
	}
	return fmt.Sprintf("line %d:%d — column expression %q produces name %q which does not match the required pattern",
		inst.Line, inst.Column, inst.Expression, inst.Name)
}

// ColumnNameValidationError is returned when column name validation fails.
type ColumnNameValidationError struct {
	Pattern    string
	Violations []ColumnNameViolation
}

func (inst *ColumnNameValidationError) Error() string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("found %d column name(s) not matching required pattern /%s/:\n",
		len(inst.Violations), inst.Pattern))
	for i, v := range inst.Violations {
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(fmt.Sprintf("  %s", v.String()))
	}
	return sb.String()
}

// GetColumnNameViolations returns the violations from a ColumnNameValidationError,
// or nil if the error is not a ColumnNameValidationError.
func GetColumnNameViolations(err error) []ColumnNameViolation {
	var cve *ColumnNameValidationError
	if ok := errors.As(err, &cve); ok {
		return cve.Violations
	}
	return nil
}

// ValidateColumnNames returns a Pass that checks all resulting column names
// in the SELECT list match the given regex pattern.
//
// For aliased columns (`a AS x`), the alias name is validated (decoded if
// quoted). For unaliased columns (`a`, `sum(a)`, `a + b`), the inferred column
// name is validated:
//   - Bare or qualified identifiers: the decoded column name (`t."a"` → `a`)
//   - All other expressions (including subqueries): the verbatim expression text
//
// Star expressions (`*`, `table.*`) and COLUMNS('...') are skipped — their
// resulting names depend on schema and cannot be validated statically.
//
// The pattern is matched against unquoted names (quotes and backticks are
// decoded on identifier expressions and aliases). All UNION branches, CTE
// bodies, and subqueries are checked.
//
// This is a validation-only pass — body is returned unchanged if all names match.
func ValidateColumnNames(pattern string) nanopass.Pass {
	return nanopass.LiftBodyPass(
		"ValidateColumnNames",
		func(sql string) (result string, err error) {
			re, compileErr := regexp.Compile(pattern)
			if compileErr != nil {
				err = eb.Build().Str("pattern", pattern).Errorf("invalid column name regex: %w", compileErr)
				return
			}

			pr, err := nanopass.Parse(sql)
			if err != nil {
				err = eh.Errorf("parse: %w", err)
				return
			}

			violations := collectColumnNameViolations(pr, validatorFromRegexp(re))
			if len(violations) > 0 {
				err = &ColumnNameValidationError{
					Pattern:    pattern,
					Violations: violations,
				}
				return
			}

			result = sql
			return
		},
		nanopass.PassProperties{
			Idempotent: true,
			Reads:      nanopass.RegionBody,
		},
	)
}

type columnNameValidator func(colName string, isAlias bool) (err error)

func validatorFromRegexp(pattern *regexp.Regexp) columnNameValidator {
	return func(colName string, isAlias bool) (err error) {
		if !pattern.MatchString(colName) {
			err = eb.Build().Str("column", colName).Bool("alias", isAlias).Errorf("invalid column name")
		}
		return
	}
}

func collectColumnNameViolations(pr *nanopass.ParseResult, validator columnNameValidator) (violations []ColumnNameViolation) {
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		projClause, ok := ctx.(*grammar1.ProjectionClauseContext)
		if !ok {
			return true
		}

		for i := 0; i < projClause.GetChildCount(); i++ {
			exprList, ok := projClause.GetChild(i).(*grammar1.ColumnExprListContext)
			if !ok {
				continue
			}

			for j := 0; j < exprList.GetChildCount(); j++ {
				switch c := exprList.GetChild(j).(type) {
				case *grammar1.ColumnsExprColumnContext:
					if v := validateColumnsExprColumn(pr, c, validator); v != nil {
						violations = append(violations, *v)
					}
				case *grammar1.ColumnsExprSubqueryContext:
					exprText := nanopass.NodeText(pr, c)
					if e := validator(exprText, false); e != nil {
						tok := c.GetStart()
						violations = append(violations, ColumnNameViolation{
							Name:       exprText,
							RawName:    exprText,
							Expression: exprText,
							IsAlias:    false,
							Line:       tok.GetLine(),
							Column:     tok.GetColumn(),
							Err:        e,
						})
					}
				case *grammar1.ColumnsExprAsteriskContext:
					// Skip * and table.* — cannot validate without schema.
				}
			}
		}

		return true // continue to find projection clauses in subqueries
	})
	return
}

func validateColumnsExprColumn(pr *nanopass.ParseResult, colExpr *grammar1.ColumnsExprColumnContext, validator columnNameValidator) (violation *ColumnNameViolation) {
	if colExpr.GetChildCount() == 0 {
		return
	}

	innerCtx, ok := colExpr.GetChild(0).(antlr.ParserRuleContext)
	if !ok {
		return
	}

	switch c := innerCtx.(type) {
	case *grammar1.ColumnExprAliasContext:
		rawAlias, unquotedAlias, aliasLine, aliasCol := extractAliasInfo(c)
		if rawAlias == "" {
			return
		}
		exprText := extractAliasedExpression(pr, c)
		if e := validator(unquotedAlias, true); e != nil {
			violation = &ColumnNameViolation{
				Name:       unquotedAlias,
				RawName:    rawAlias,
				Expression: exprText,
				IsAlias:    true,
				Line:       aliasLine,
				Column:     aliasCol,
				Err:        e,
			}
		}

	case *grammar1.ColumnExprDynamicContext:
		// COLUMNS('...') — skip, cannot validate without schema.

	default:
		rawName, name := inferColumnName(pr, innerCtx)
		if rawName == "" {
			return
		}
		exprText := nanopass.NodeText(pr, innerCtx)
		tok := innerCtx.GetStart()
		if e := validator(name, false); e != nil {
			violation = &ColumnNameViolation{
				Name:       name,
				RawName:    rawName,
				Expression: exprText,
				IsAlias:    false,
				Line:       tok.GetLine(),
				Column:     tok.GetColumn(),
				Err:        e,
			}
		}
	}

	return
}

// inferColumnName determines the raw and validated column name for an unaliased
// expression. Only identifier expressions are unquoted; arbitrary expressions
// (such as `'a' || 'b'` or `"a" + "b"`) keep their verbatim text.
func inferColumnName(pr *nanopass.ParseResult, ctx antlr.ParserRuleContext) (rawName string, decodedName string) {
	switch c := ctx.(type) {
	case *grammar1.ColumnExprIdentifierContext:
		if colId, ok := c.ColumnIdentifier().(*grammar1.ColumnIdentifierContext); ok && colId.NestedIdentifier() != nil {
			rawName = colId.NestedIdentifier().GetText()
			if ni, ok := colId.NestedIdentifier().(*grammar1.NestedIdentifierContext); ok {
				ids := ni.AllIdentifier()
				if len(ids) == 1 {
					decodedName = nanopass.DecodeIdentifier(ids[0].GetText())
					return
				}
				if len(ids) > 1 {
					parts := make([]string, len(ids))
					for i, id := range ids {
						parts[i] = nanopass.DecodeIdentifier(id.GetText())
					}
					decodedName = strings.Join(parts, ".")
					return
				}
			}
			decodedName = rawName
		}
		return
	default:
		rawName = nanopass.NodeText(pr, ctx)
		decodedName = rawName
		return
	}
}

func extractAliasInfo(ctx *grammar1.ColumnExprAliasContext) (raw string, unquoted string, line int, col int) {
	for i := 0; i < ctx.GetChildCount(); i++ {
		child := ctx.GetChild(i)

		if ident, ok := child.(*grammar1.IdentifierContext); ok {
			tok := ident.GetStart()
			raw = ident.GetText()
			unquoted = nanopass.DecodeIdentifier(raw)
			line = tok.GetLine()
			col = tok.GetColumn()
			return
		}

		if alias, ok := child.(*grammar1.AliasContext); ok {
			tok := alias.GetStart()
			raw = alias.GetText()
			unquoted = nanopass.DecodeIdentifier(raw)
			line = tok.GetLine()
			col = tok.GetColumn()
			return
		}
	}
	return
}

func extractAliasedExpression(pr *nanopass.ParseResult, ctx *grammar1.ColumnExprAliasContext) string {
	for i := 0; i < ctx.GetChildCount(); i++ {
		if prc, ok := ctx.GetChild(i).(antlr.ParserRuleContext); ok {
			if prc.GetRuleIndex() == grammar1.ClickHouseParserGrammar1RULE_columnExpr {
				return nanopass.NodeText(pr, prc)
			}
		}
	}
	return ""
}
