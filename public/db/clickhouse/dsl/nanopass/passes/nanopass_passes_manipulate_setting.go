package passes

import (
	"strings"

	"slices"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// --- ReadSettings: CST → Go ---

// ReadSettings parses a SQL query and returns the statement's effective
// top-level SETTINGS clause as a map of Go values: the first top-level SELECT's
// SETTINGS when present, otherwise the trailing top-level UNION branch's
// SETTINGS. SETTINGS clauses inside subqueries or CTE bodies are out of scope.
// Value types: int64, float64, bool, string (unquoted), nil (NULL), []any (array), *Tuple (tuple).
// Returns an empty map if the query has no top-level SETTINGS clause.
func ReadSettings(sql string) (settings map[string]any, err error) {
	pr, err := nanopass.Parse(sql)
	if err != nil {
		err = eh.Errorf("ReadSettings: %w", err)
		return
	}

	settings = make(map[string]any)

	settingsClause := findSettingsClause(pr)
	if settingsClause == nil {
		return
	}

	// Find SettingExprListContext
	for i := 0; i < settingsClause.GetChildCount(); i++ {
		exprList, ok := settingsClause.GetChild(i).(*grammar1.SettingExprListContext)
		if !ok {
			continue
		}

		// Iterate SettingExprContext children
		for j := 0; j < exprList.GetChildCount(); j++ {
			expr, ok := exprList.GetChild(j).(*grammar1.SettingExprContext)
			if !ok {
				continue
			}

			name, val, extractErr := extractSettingExpr(expr)
			if extractErr != nil {
				err = eb.Build().Str("setting", name).Errorf("unable to read setting: %w", extractErr)
				return
			}
			settings[name] = val
		}
	}
	return
}

// findSettingsClause returns the effective statement-level SETTINGS clause:
// the first outermost SELECT's SETTINGS clause when present, or the trailing
// top-level UNION branch's SETTINGS clause when the first branch has none.
// Clauses inside subqueries or CTE bodies are never returned.
func findSettingsClause(pr *nanopass.ParseResult) *grammar1.SettingsClauseContext {
	stmt := findSettingsTargetSelectStmt(pr)
	if stmt == nil {
		return nil
	}
	return directSettingsClause(stmt)
}

func directSettingsClause(stmt *grammar1.SelectStmtContext) *grammar1.SettingsClauseContext {
	if stmt == nil {
		return nil
	}
	for i := 0; i < stmt.GetChildCount(); i++ {
		if sc, ok := stmt.GetChild(i).(*grammar1.SettingsClauseContext); ok {
			return sc
		}
	}
	return nil
}

func extractSettingExpr(expr *grammar1.SettingExprContext) (name string, val any, err error) {
	// child[0] = IdentifierContext, child[1] = "=", child[2] = settingValue
	for i := 0; i < expr.GetChildCount(); i++ {
		if ident, ok := expr.GetChild(i).(*grammar1.IdentifierContext); ok {
			name = nanopass.DecodeIdentifier(ident.GetText())
			break
		}
	}

	// Find the setting value (last child that is a settingValue node)
	for i := 0; i < expr.GetChildCount(); i++ {
		child := expr.GetChild(i)
		if prc, ok := child.(antlr.ParserRuleContext); ok {
			if isSettingValueNode(prc) {
				val, err = deserializeSettingValue(prc)
				return
			}
		}
	}

	err = eb.Build().Str("setting", name).Errorf("no value found for setting")
	return
}

func deserializeSettingValue(ctx antlr.ParserRuleContext) (val any, err error) {
	lit, litErr := deserializeSettingValueTyped(ctx)
	if litErr != nil {
		err = litErr
		return
	}
	return lit.ToAny()
}

func deserializeSettingValueTyped(ctx antlr.ParserRuleContext) (val marshalling.TypedLiteral, err error) {
	switch c := ctx.(type) {
	case *grammar1.SettingLiteralContext:
		return deserializeLiteral(c)

	case *grammar1.SettingArrayContext:
		return deserializeSettingArray(c)

	case *grammar1.SettingTupleContext:
		return deserializeSettingTuple(c)

	case *grammar1.SettingEmptyArrayContext:
		val = marshalling.NewHeterogeneousArray()
		return

	case *grammar1.SettingFunctionContext:
		return deserializeSettingFunction(c)

	case *grammar1.SettingFunctionEmptyContext:
		funcName := settingFuncName(c)
		switch funcName {
		case "array":
			val = marshalling.NewHeterogeneousArray()
		case "tuple":
			val = marshalling.NewTupleTyped()
		default:
			err = eb.Build().Str("function", funcName).Errorf("unknown setting function")
		}
		return

	default:
		err = eb.Build().Type("valueType", ctx).Errorf("unknown setting value type")
		return
	}
}

func deserializeLiteral(ctx *grammar1.SettingLiteralContext) (val marshalling.TypedLiteral, err error) {
	for i := 0; i < ctx.GetChildCount(); i++ {
		if lit, ok := ctx.GetChild(i).(*grammar1.LiteralContext); ok {
			return marshalling.UnmarshalScalarLiteral(lit.GetText())
		}
	}
	err = eh.Errorf("empty SettingLiteral")
	return
}

func DeserializeLiteralContext(lit *grammar1.LiteralContext) (val marshalling.TypedLiteral, err error) {
	return marshalling.UnmarshalScalarLiteral(lit.GetText())
}

func deserializeSettingArray(ctx *grammar1.SettingArrayContext) (val marshalling.TypedLiteral, err error) {
	elems := make([]marshalling.TypedLiteral, 0)
	for i := 0; i < ctx.GetChildCount(); i++ {
		child := ctx.GetChild(i)
		if prc, ok := child.(antlr.ParserRuleContext); ok {
			if isSettingValueNode(prc) {
				var elem marshalling.TypedLiteral
				elem, err = deserializeSettingValueTyped(prc)
				if err != nil {
					return
				}
				elems = append(elems, elem)
			}
		}
	}
	het := marshalling.NewHeterogeneousArray(elems...)
	if hom, ok := het.TryHomogeneous(); ok {
		val = hom
	} else {
		val = het
	}
	return
}

func deserializeSettingTuple(ctx *grammar1.SettingTupleContext) (val marshalling.TypedLiteral, err error) {
	elems := make([]marshalling.TypedLiteral, 0)
	for i := 0; i < ctx.GetChildCount(); i++ {
		child := ctx.GetChild(i)
		if prc, ok := child.(antlr.ParserRuleContext); ok {
			if isSettingValueNode(prc) {
				var elem marshalling.TypedLiteral
				elem, err = deserializeSettingValueTyped(prc)
				if err != nil {
					return
				}
				elems = append(elems, elem)
			}
		}
	}
	val = marshalling.NewTupleTyped(elems...)
	return
}

func deserializeSettingFunction(ctx *grammar1.SettingFunctionContext) (val marshalling.TypedLiteral, err error) {
	funcName := settingFuncName(ctx)

	elems := make([]marshalling.TypedLiteral, 0)
	for i := 0; i < ctx.GetChildCount(); i++ {
		child := ctx.GetChild(i)
		if prc, ok := child.(antlr.ParserRuleContext); ok {
			if isSettingValueNode(prc) {
				var elem marshalling.TypedLiteral
				elem, err = deserializeSettingValueTyped(prc)
				if err != nil {
					return
				}
				elems = append(elems, elem)
			}
		}
	}

	switch funcName {
	case "array":
		het := marshalling.NewHeterogeneousArray(elems...)
		if hom, ok := het.TryHomogeneous(); ok {
			val = hom
		} else {
			val = het
		}
	case "tuple":
		val = marshalling.NewTupleTyped(elems...)
	default:
		err = eb.Build().Str("function", funcName).Errorf("unknown setting function")
	}
	return
}

// --- WriteSettings: Go → SQL ---

// WriteSettings returns a Pass that replaces the SETTINGS clause with the
// given values. If body has no SETTINGS clause, one is added. If settings
// is empty, the SETTINGS clause is removed. After the body rewrite,
// env.StatementSettings is refreshed to reflect the new state.
func WriteSettings(settings map[string]any) nanopass.Pass {
	return nanopass.Pass{
		Name: "WriteSettings",
		Apply: func(e *grammarenv.Environment, body string) (string, error) {
			out, err := writeSettingsBody(settings, body)
			if err != nil {
				return "", err
			}
			syncStatementSettings(e, settings)
			return out, nil
		},
		Properties: nanopass.PassProperties{
			Idempotent: true,
			Reads:      nanopass.RegionBody | nanopass.RegionStatementSettings,
			Writes:     nanopass.RegionBody | nanopass.RegionStatementSettings,
		},
	}
}

func syncStatementSettings(e *grammarenv.Environment, settings map[string]any) {
	if e == nil {
		return
	}
	for k := range e.StatementSettings {
		delete(e.StatementSettings, k)
	}
	for name, val := range settings {
		raw, mErr := marshalling.MarshalGoValueToSQL(val)
		if mErr != nil {
			continue
		}
		e.StatementSettings[name] = grammarenv.Setting{Name: name, Raw: raw, Value: val}
	}
}

func writeSettingsBody(settings map[string]any, sql string) (result string, err error) {
	pr, err := nanopass.Parse(sql)
	if err != nil {
		err = eh.Errorf("WriteSettings: %w", err)
		return
	}
	rw := nanopass.NewRewriter(pr)

	targetStmt := findSettingsTargetSelectStmt(pr)
	settingsClause := directSettingsClause(targetStmt)

	if len(settings) == 0 {
		if settingsClause != nil {
			start := settingsClause.GetStart().GetTokenIndex()
			stop := settingsClause.GetStop().GetTokenIndex()
			if start > 0 {
				prevTok := pr.TokenStream.Get(start - 1)
				if prevTok.GetTokenType() == grammar1.ClickHouseLexerWHITESPACE {
					start = prevTok.GetTokenIndex()
				}
			}
			rw.DeleteDefault(start, stop)
		}
		result = nanopass.GetText(rw)
		return
	}

	settingsSQL, serErr := serializeSettingsMap(settings)
	if serErr != nil {
		err = eh.Errorf("WriteSettings: %w", serErr)
		return
	}

	if settingsClause != nil {
		nanopass.ReplaceNode(rw, settingsClause, "SETTINGS "+settingsSQL)
	} else {
		if targetStmt == nil {
			err = eh.Errorf("WriteSettings: no SELECT statement found")
			return
		}
		anchor := findLastSelectStmtClause(targetStmt)
		if anchor == nil {
			err = eh.Errorf("WriteSettings: no clause found to anchor SETTINGS")
			return
		}
		if inParenthesisedUnionArm(targetStmt) {
			err = eh.Errorf("WriteSettings: the last SELECT of the set operation is parenthesised, and a SETTINGS clause there covers that SELECT alone; write it without the parentheses")
			return
		}
		nanopass.InsertAfter(rw, anchor, " SETTINGS "+settingsSQL)
	}

	result = nanopass.GetText(rw)
	return
}

// ModifySettings returns a Pass that reads existing settings, applies a
// modifier function, and writes the result back. Atomic read-modify-write
// using the body's SETTINGS clause as the source of truth.
func ModifySettings(modifier func(settings map[string]any) error) nanopass.Pass {
	return nanopass.Pass{
		Name: "ModifySettings",
		Apply: func(e *grammarenv.Environment, body string) (string, error) {
			settings, err := ReadSettings(body)
			if err != nil {
				return "", err
			}
			err = modifier(settings)
			if err != nil {
				return "", eh.Errorf("ModifySettings: %w", err)
			}
			out, err := writeSettingsBody(settings, body)
			if err != nil {
				return "", err
			}
			syncStatementSettings(e, settings)
			return out, nil
		},
		Properties: nanopass.PassProperties{
			Reads:  nanopass.RegionBody | nanopass.RegionStatementSettings,
			Writes: nanopass.RegionBody | nanopass.RegionStatementSettings,
		},
	}
}

// --- Serialization: Go → SQL string ---

func serializeSettingsMap(settings map[string]any) (sql string, err error) {
	// Sort keys for deterministic output
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		var valSQL string
		valSQL, err = marshalling.MarshalGoValueToSQL(settings[k])
		if err != nil {
			err = eb.Build().Str("setting", k).Errorf("invalid setting: %w", err)
			return
		}
		parts = append(parts, spellIdentifier(k)+" = "+valSQL)
	}
	sql = strings.Join(parts, ", ")
	return
}

// findSettingsTargetSelectStmt locates the top-level SelectStmt that owns the
// query's SETTINGS clause. CTE bodies and subqueries are skipped. For a UNION
// without SETTINGS on its first branch, the trailing top-level branch is
// selected so `SELECT 1 UNION ALL SELECT 2 SETTINGS k = 1` is read and written
// at its trailing clause.
func findSettingsTargetSelectStmt(pr *nanopass.ParseResult) *grammar1.SelectStmtContext {
	if pr.Tree == nil {
		return nil
	}
	var union *grammar1.SelectUnionStmtContext
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		if union != nil {
			return false
		}
		switch c := ctx.(type) {
		case *grammar1.CtesContext:
			return false
		case *grammar1.SelectUnionStmtContext:
			union = c
			return false
		}
		return true
	})
	if union == nil {
		return nil
	}
	first := unwrapSelectStmt(union.SelectStmtWithParens())
	if directSettingsClause(first) != nil {
		return first
	}
	items := union.AllSelectUnionStmtItem()
	if len(items) > 0 {
		if last := unwrapSelectStmt(items[len(items)-1].SelectStmtWithParens()); last != nil {
			return last
		}
	}
	return first
}

// inParenthesisedUnionArm reports that stmt sits in parentheses beside other
// arms of a set operation, so that a clause of stmt does not reach them.
func inParenthesisedUnionArm(stmt antlr.Tree) bool {
	inParens := false
	for node := stmt.GetParent(); node != nil; node = node.GetParent() {
		switch c := node.(type) {
		case *grammar1.SelectStmtWithParensContext:
			inParens = inParens || c.LPAREN() != nil
		case *grammar1.SelectUnionStmtContext:
			if inParens && len(c.AllSelectUnionStmtItem()) > 0 {
				return true
			}
		}
	}
	return false
}

func unwrapSelectStmt(swp grammar1.ISelectStmtWithParensContext) *grammar1.SelectStmtContext {
	for swp != nil {
		if s, ok := swp.SelectStmt().(*grammar1.SelectStmtContext); ok && s != nil {
			return s
		}
		inner, ok := swp.SelectUnionStmt().(*grammar1.SelectUnionStmtContext)
		if !ok || inner == nil {
			return nil
		}
		items := inner.AllSelectUnionStmtItem()
		if len(items) > 0 {
			if last := unwrapSelectStmt(items[len(items)-1].SelectStmtWithParens()); last != nil {
				return last
			}
		}
		swp = inner.SelectStmtWithParens()
	}
	return nil
}

// findLastSelectStmtClause returns the last non-SETTINGS clause present in stmt.
func findLastSelectStmtClause(stmt *grammar1.SelectStmtContext) antlr.ParserRuleContext {
	for i := stmt.GetChildCount() - 1; i >= 0; i-- {
		if prc, ok := stmt.GetChild(i).(antlr.ParserRuleContext); ok {
			if _, isSettings := prc.(*grammar1.SettingsClauseContext); !isSettings {
				return prc
			}
		}
	}
	return nil
}
