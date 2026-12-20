package passes

import (
	"iter"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
)

type SchemaProviderI interface {
	GetColumns(dbName, tableName string) (columns iter.Seq[string], nColumns int, found bool)
}

// StaticSchemaProvider maps tables to their ordered column lists.
// Tables can be registered with ("db.table") or without ("table") database
// qualification. Lookup checks the database-qualified map first when db is
// non-empty, then falls back to the unqualified map.
type StaticSchemaProvider struct {
	qualified   map[string][]string // "db.table" → columns
	unqualified map[string][]string // "table" → columns (fallback)
}

// NewStaticSchemaProvider creates a SchemaProvider from a table→columns map.
// Keys can be "table" or "db.table". Table and database names are normalized to lowercase.
func NewStaticSchemaProvider(tables map[string][]string) (inst *StaticSchemaProvider) {
	inst = &StaticSchemaProvider{
		qualified:   make(map[string][]string, len(tables)),
		unqualified: make(map[string][]string, len(tables)),
	}
	for k, v := range tables {
		cols := make([]string, len(v))
		copy(cols, v)
		lower := strings.ToLower(k)
		if strings.Contains(lower, ".") {
			inst.qualified[lower] = cols
		} else {
			inst.unqualified[lower] = cols
		}
	}
	return
}

// GetColumns looks up columns for a table.
// Tries "db.table" first (if db is non-empty), then falls back to "table".
func (inst *StaticSchemaProvider) GetColumns(db string, tableName string) (columns iter.Seq[string], nColumns int, found bool) {
	tableLower := strings.ToLower(tableName)

	var cs []string
	if db != "" {
		key := strings.ToLower(db) + "." + tableLower
		cs, found = inst.qualified[key]
	}

	if !found {
		cs, found = inst.unqualified[tableLower]
	}

	if found {
		columns = slices.Values(cs)
		nColumns = len(cs)
	}
	return
}

// CachingSchemaProvider memoises a delegate's column lists for maxAge.
type CachingSchemaProvider struct {
	delegate SchemaProviderI
	mu       sync.Mutex
	cache    map[string]struct {
		timestamp time.Time
		columns   []string
	}
	maxSize int
	maxAge  time.Duration
}

// Reset drops every cached column list.
func (inst *CachingSchemaProvider) Reset() {
	inst.mu.Lock()
	inst.cache = make(map[string]struct {
		timestamp time.Time
		columns   []string
	})
	inst.mu.Unlock()
}

func cacheKey(dbName string, tableName string) string {
	return dbName + "\x00" + tableName
}

func NewCachingSchemaProvider(maxAge time.Duration, delegate SchemaProviderI, maxSize int) (inst *CachingSchemaProvider) {
	return &CachingSchemaProvider{
		delegate: delegate,
		cache: make(map[string]struct {
			timestamp time.Time
			columns   []string
		}),
		maxSize: maxSize,
		maxAge:  maxAge,
	}
}

func (inst *CachingSchemaProvider) GetColumns(dbName, tableName string) (columns iter.Seq[string], nColumns int, found bool) {
	key := cacheKey(dbName, tableName)
	inst.mu.Lock()
	c, hit := inst.cache[key]
	inst.mu.Unlock()
	if hit && time.Since(c.timestamp) < inst.maxAge {
		columns = slices.Values(c.columns)
		nColumns = len(c.columns)
		found = true
		return
	}
	t := time.Now()
	cs, nColumns2, found2 := inst.delegate.GetColumns(dbName, tableName)
	if found2 {
		cs2 := make([]string, 0, nColumns2)
		for v := range cs {
			cs2 = append(cs2, v)
		}
		inst.mu.Lock()
		if _, present := inst.cache[key]; !present && inst.maxSize > 0 && len(inst.cache) >= inst.maxSize {
			inst.evictOldestLocked()
		}
		inst.cache[key] = struct {
			timestamp time.Time
			columns   []string
		}{timestamp: t, columns: cs2}
		inst.mu.Unlock()
		columns = slices.Values(cs2)
		nColumns = len(cs2)
		found = true
	}
	return
}

func (inst *CachingSchemaProvider) evictOldestLocked() {
	var oldestKey string
	var oldest time.Time
	first := true
	for k, v := range inst.cache {
		if first || v.timestamp.Before(oldest) {
			oldestKey, oldest, first = k, v.timestamp, false
		}
	}
	if !first {
		delete(inst.cache, oldestKey)
	}
}

var _ SchemaProviderI = (*CachingSchemaProvider)(nil)
var _ SchemaProviderI = (*StaticSchemaProvider)(nil)

// ExpandColumns returns a Pass that expands top-level `*`, `table.*`,
// `db.table.*`, and `COLUMNS('regex')` projection items into explicit column
// lists using the provided schema. Optional defaultDatabase is used for
// resolving unqualified table names in schema lookups.
//
// Expansion rules:
//   - `*` — expands to all columns from all tables in the FROM clause, in table order (deduplicating JOIN USING columns)
//   - `table.*` / `db.table.*` — expands to all columns from the specified table
//   - `COLUMNS('regex')` — expands to all columns (from all tables) matching the regex
//   - `EXCEPT ...` — subtracts static/dynamic exclusions during expansion and removes the EXCEPT clause when every expandable projection item succeeds
//
// Function arguments such as `count(*) OVER ()` or `sum(COLUMNS('a'))` are
// never expanded. CTE, subquery, and table-function sources have no schema and
// cause `*` and `COLUMNS()` to stay unexpanded.
func ExpandColumns(schema SchemaProviderI, defaultDatabase string) nanopass.Pass {
	return nanopass.LiftBodyPass(
		"ExpandColumns",
		func(sql string) (result string, err error) {
			pr, err := nanopass.Parse(sql)
			if err != nil {
				err = eh.Errorf("ExpandColumns: %w", err)
				return
			}
			rw := nanopass.NewRewriter(pr)

			scopes, err := nanopass.BuildScopes(pr, defaultDatabase)
			if err != nil {
				err = eh.Errorf("ExpandColumns: %w", err)
				return
			}
			for _, scope := range nanopass.FlattenScopes(scopes) {
				err = expandColumnsInScope(pr, rw, scope, schema)
				if err != nil {
					return
				}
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

type columnExclusionFilter struct {
	names map[string]bool
	regex *regexp.Regexp
}

func (f *columnExclusionFilter) excludes(col string) bool {
	if f == nil {
		return false
	}
	if f.names != nil && f.names[col] {
		return true
	}
	if f.regex != nil && f.regex.MatchString(col) {
		return true
	}
	return false
}

func parseProjectionExcept(exceptCtx grammar1.IProjectionExceptClauseContext) (*columnExclusionFilter, bool) {
	pec, ok := exceptCtx.(*grammar1.ProjectionExceptClauseContext)
	if !ok || pec == nil {
		return nil, true
	}
	switch sel := pec.StaticOrDynamicColumnSelection().(type) {
	case *grammar1.StaticColumnListContext:
		if len(sel.AllIdentifier()) > 1 {
			// The grammar reads `* EXCEPT a, b` as a list of two; ClickHouse
			// excludes a alone and selects b as a further column.
			return nil, false
		}
		names := make(map[string]bool, len(sel.AllIdentifier()))
		for _, id := range sel.AllIdentifier() {
			names[nanopass.DecodeIdentifier(id.GetText())] = true
		}
		return &columnExclusionFilter{names: names}, true
	case *grammar1.DynamicColumnListContext:
		dyn, ok := sel.DynamicColumnSelection().(*grammar1.DynamicColumnSelectionContext)
		if !ok || dyn == nil {
			return nil, false
		}
		pat := extractStringLiteralFromDynamic(dyn)
		if pat == "" {
			return nil, false
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, false
		}
		return &columnExclusionFilter{regex: re}, true
	default:
		return nil, false
	}
}

func expandColumnsInScope(pr *nanopass.ParseResult, rw nanopass.RewriterI, scope *nanopass.SelectScope, schema SchemaProviderI) (err error) {
	stmt := scope.Node
	projClause, ok := stmt.ProjectionClause().(*grammar1.ProjectionClauseContext)
	if !ok || projClause == nil {
		return
	}
	cel, ok := projClause.ColumnExprList().(*grammar1.ColumnExprListContext)
	if !ok || cel == nil {
		return
	}

	var excl *columnExclusionFilter
	exceptCtx := projClause.ProjectionExceptClause()
	if exceptCtx != nil {
		var validExcept bool
		excl, validExcept = parseProjectionExcept(exceptCtx)
		if !validExcept {
			return
		}
	}

	usingInfo := collectUsingJoinInfo(stmt, scope)

	type pendingEdit struct {
		node antlr.ParserRuleContext
		text string
	}
	items := cel.AllColumnsExpr()
	var edits []pendingEdit
	lastIdx := len(items) - 1
	lastExpanded := false

	// Iterate ONLY direct projection items — never walk into function arguments
	// such as `count(*) OVER ()` or `sum(COLUMNS('a'))`.
	// ProjectionExceptClause in ClickHouse applies ONLY to the immediately
	// preceding matcher (`*`, `t.*`, or `COLUMNS(...)`), never to earlier items.
	for idx, item := range items {
		var itemExcl *columnExclusionFilter
		if idx == lastIdx {
			itemExcl = excl
		}
		switch c := item.(type) {
		case *grammar1.ColumnsExprAsteriskContext:
			expanded := expandAsterisk(c, scope, schema, itemExcl, usingInfo)
			if expanded != "" {
				edits = append(edits, pendingEdit{node: c, text: expanded})
				if idx == lastIdx {
					lastExpanded = true
				}
			}
		case *grammar1.ColumnsExprColumnContext:
			if c.GetChildCount() == 0 {
				continue
			}
			dyn, isDyn := c.GetChild(0).(*grammar1.ColumnExprDynamicContext)
			if !isDyn {
				continue
			}
			expanded := expandDynamic(dyn, scope, schema, itemExcl, usingInfo)
			if expanded != "" {
				edits = append(edits, pendingEdit{node: c, text: expanded})
				if idx == lastIdx {
					lastExpanded = true
				}
			}
		}
	}

	if len(edits) == 0 {
		return
	}
	// If EXCEPT is present and the immediately preceding (last) projection item
	// is not a matcher or could not be expanded, decline the rewrite so EXCEPT
	// is neither dropped prematurely nor applied to the wrong item.
	if exceptCtx != nil && !lastExpanded {
		return
	}
	for _, ed := range edits {
		nanopass.ReplaceNode(rw, ed.node, ed.text)
	}
	if exceptCtx != nil {
		pec := exceptCtx.(antlr.ParserRuleContext)
		start := pec.GetStart().GetTokenIndex()
		stop := pec.GetStop().GetTokenIndex()
		if start > 0 && pr.TokenStream.Get(start-1).GetTokenType() == grammar1.ClickHouseLexerWHITESPACE {
			start--
		}
		rw.DeleteDefault(start, stop)
	}
	return
}

// usingJoinInfo records, per table index in scope.Tables, which columns are
// merged by a `JOIN ... USING (...)` clause:
//   - drop[tableIdx][col]: table is on the right side of a USING join naming
//     col, so col is suppressed when expanding `*` / `COLUMNS(...)`.
//   - bare[tableIdx][col]: table is on the left side of a USING join naming
//     col, so col must be emitted bare (merged USING key, preserving FULL and
//     RIGHT JOIN semantics instead of qualifying with the left table).
type usingJoinInfo struct {
	drop []map[string]bool
	bare []map[string]bool
}

func (u usingJoinInfo) isDropped(tableIdx int, col string) bool {
	return tableIdx < len(u.drop) && u.drop[tableIdx][col]
}

func (u usingJoinInfo) isBare(tableIdx int, col string) bool {
	return tableIdx < len(u.bare) && u.bare[tableIdx][col]
}

// collectUsingJoinInfo maps each `JOIN ... USING (...)` in stmt's FROM clause
// (stopping at subquery boundaries) onto the left and right tables of that
// join so deduplication stays scoped to the joined pair.
func collectUsingJoinInfo(stmt *grammar1.SelectStmtContext, scope *nanopass.SelectScope) usingJoinInfo {
	from := stmt.FromClause()
	if from == nil || len(scope.Tables) == 0 {
		return usingJoinInfo{}
	}
	nodeToIdx := make(map[antlr.ParserRuleContext]int, len(scope.Tables))
	for i, ts := range scope.Tables {
		if ts.Node != nil {
			nodeToIdx[ts.Node] = i
		}
	}
	info := usingJoinInfo{
		drop: make([]map[string]bool, len(scope.Tables)),
		bare: make([]map[string]bool, len(scope.Tables)),
	}
	markSubtree := func(root antlr.ParserRuleContext, dst []map[string]bool, cols []string) {
		if root == nil {
			return
		}
		nanopass.WalkCST(root, func(ctx antlr.ParserRuleContext) bool {
			if idx, ok := nodeToIdx[ctx]; ok {
				if dst[idx] == nil {
					dst[idx] = make(map[string]bool, len(cols))
				}
				for _, col := range cols {
					dst[idx][col] = true
				}
			}
			if isScopeBoundary(ctx) {
				return false
			}
			return true
		})
	}
	nanopass.WalkCST(from.(antlr.ParserRuleContext), func(ctx antlr.ParserRuleContext) bool {
		if isScopeBoundary(ctx) {
			return false
		}
		je, ok := ctx.(*grammar1.JoinExprOpContext)
		if !ok {
			return true
		}
		jc, ok := je.JoinConstraintClause().(*grammar1.JoinConstraintClauseContext)
		if !ok || jc == nil || jc.USING() == nil {
			return true
		}
		list, ok := jc.ColumnExprList().(*grammar1.ColumnExprListContext)
		if !ok || list == nil {
			return true
		}
		var cols []string
		for _, item := range list.AllColumnsExpr() {
			cc, ok := item.(*grammar1.ColumnsExprColumnContext)
			if !ok {
				continue
			}
			if idExpr, ok := cc.ColumnExpr().(*grammar1.ColumnExprIdentifierContext); ok {
				if ci, ok := idExpr.ColumnIdentifier().(*grammar1.ColumnIdentifierContext); ok && ci.NestedIdentifier() != nil {
					cols = append(cols, nanopass.DecodeIdentifier(ci.NestedIdentifier().GetText()))
				}
			}
		}
		if len(cols) == 0 {
			return true
		}
		if left, ok := je.JoinExpr(0).(antlr.ParserRuleContext); ok {
			markSubtree(left, info.bare, cols)
		}
		if right, ok := je.JoinExpr(1).(antlr.ParserRuleContext); ok {
			markSubtree(right, info.drop, cols)
		}
		return true
	})
	return info
}

// expandAsterisk expands `*`, `table.*`, or `db.table.*` into a comma-separated column list.
func expandAsterisk(ctx *grammar1.ColumnsExprAsteriskContext, scope *nanopass.SelectScope, schema SchemaProviderI, excl *columnExclusionFilter, usingInfo usingJoinInfo) (expanded string) {
	var tableIdCtx *grammar1.TableIdentifierContext
	for i := 0; i < ctx.GetChildCount(); i++ {
		if tid, ok := ctx.GetChild(i).(*grammar1.TableIdentifierContext); ok {
			tableIdCtx = tid
			break
		}
	}

	if tableIdCtx != nil {
		var dbName, tableRaw string
		if dbId := tableIdCtx.DatabaseIdentifier(); dbId != nil {
			dbName = nanopass.DatabaseIdentifierName(dbId)
		}
		switch {
		case tableIdCtx.Identifier() != nil:
			tableRaw = tableIdCtx.Identifier().GetText()
		case tableIdCtx.ParamSlot() != nil:
			tableRaw = tableIdCtx.ParamSlot().GetText()
		}
		expanded = expandForTable(dbName, tableRaw, scope, schema, excl)
	} else {
		expanded = expandForAllTables(scope, schema, excl, usingInfo)
	}
	return
}

// extractStringLiteralFromDynamic extracts and unescapes the regex pattern from
// a DynamicColumnSelectionContext (`COLUMNS('pattern')`).
func extractStringLiteralFromDynamic(ctx *grammar1.DynamicColumnSelectionContext) (pattern string) {
	for i := 0; i < ctx.GetChildCount(); i++ {
		tn, ok := ctx.GetChild(i).(antlr.TerminalNode)
		if !ok {
			continue
		}
		if tn.GetSymbol().GetTokenType() == grammar1.ClickHouseLexerSTRING_LITERAL {
			text := tn.GetText()
			if len(text) >= 2 && text[0] == '\'' && text[len(text)-1] == '\'' {
				if unescaped, err := nanopass.UnescapeQuoted(text[1:len(text)-1], '\''); err == nil {
					return unescaped
				}
			}
		}
	}
	return ""
}

// bareColumnRe matches column names safe to emit bare after `qualifier.`:
// ClickHouse's lexer tokenises common column names such as `id`, `name`,
// `type`, and `value` as soft keywords, which both ClickHouse and Grammar1
// accept bare after a table qualifier. Using spellIdentifier here would quote
// `orders."id"`; callers needing Grammar2-strict quoting run
// CanonicalizeIdentifiers afterwards.
var bareColumnRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func spellColumn(name string) string {
	if bareColumnRe.MatchString(name) {
		return name
	}
	return nanopass.QuoteIdentifier(name)
}

func resolveQualifiedTableSource(dbName string, tableName string, scope *nanopass.SelectScope) (nanopass.TableSource, bool) {
	if dbName == "" {
		return scope.ResolveAlias(tableName)
	}
	for _, ts := range scope.Tables {
		if ts.IsCTE || ts.IsSubquery || ts.IsFunction {
			continue
		}
		if ts.Table == tableName && (ts.Database == dbName || ts.ResolvedDatabase(scope) == dbName) {
			return ts, true
		}
	}
	return nanopass.TableSource{}, false
}

func expandForTable(dbName string, tableRaw string, scope *nanopass.SelectScope, schema SchemaProviderI, excl *columnExclusionFilter) (expanded string) {
	decodedTable := nanopass.DecodeIdentifier(tableRaw)
	source, found := resolveQualifiedTableSource(dbName, decodedTable, scope)
	if !found || source.IsCTE || source.IsSubquery || source.IsFunction {
		return ""
	}

	db := source.ResolvedDatabase(scope)
	columns, nColumns, found := schema.GetColumns(db, source.Table)
	if !found {
		return ""
	}

	qualifier := spellIdentifier(decodedTable)
	if dbName != "" {
		qualifier = spellIdentifier(dbName) + "." + qualifier
	} else if (tableRaw != "" && (tableRaw[0] == '"' || tableRaw[0] == '`')) || strings.HasPrefix(tableRaw, "{") {
		qualifier = tableRaw
	}

	parts := make([]string, 0, nColumns)
	for col := range columns {
		if excl.excludes(col) {
			continue
		}
		parts = append(parts, qualifier+"."+spellColumn(col))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ", ")
}

func tableQualifiersInScope(scope *nanopass.SelectScope) []string {
	// Detect unaliased tables that share a table name across distinct databases.
	counts := make(map[string]int, len(scope.Tables))
	for _, ts := range scope.Tables {
		if ts.Alias == "" && ts.Table != "" {
			counts[ts.Table]++
		}
	}
	qualifiers := make([]string, len(scope.Tables))
	for i, ts := range scope.Tables {
		if ts.Alias != "" {
			qualifiers[i] = spellIdentifier(ts.Alias)
		} else if counts[ts.Table] > 1 {
			if db := ts.ResolvedDatabase(scope); db != "" {
				qualifiers[i] = spellIdentifier(db) + "." + spellIdentifier(ts.Table)
			} else {
				qualifiers[i] = spellIdentifier(ts.Table)
			}
		} else {
			qualifiers[i] = spellIdentifier(ts.Table)
		}
	}
	return qualifiers
}

func expandForAllTables(scope *nanopass.SelectScope, schema SchemaProviderI, excl *columnExclusionFilter, usingInfo usingJoinInfo) (expanded string) {
	var allParts []string
	var emittedBare map[string]bool
	qualifiers := tableQualifiersInScope(scope)

	for i, ts := range scope.Tables {
		if ts.IsCTE || ts.IsSubquery || ts.IsFunction {
			return ""
		}

		db := ts.ResolvedDatabase(scope)
		columns, _, found := schema.GetColumns(db, ts.Table)
		if !found {
			return ""
		}

		qualifier := qualifiers[i]
		for col := range columns {
			if excl.excludes(col) {
				continue
			}
			if usingInfo.isDropped(i, col) {
				continue
			}
			if usingInfo.isBare(i, col) {
				if emittedBare[col] {
					continue
				}
				if emittedBare == nil {
					emittedBare = make(map[string]bool, 4)
				}
				emittedBare[col] = true
				allParts = append(allParts, spellIdentifier(col))
				continue
			}
			allParts = append(allParts, qualifier+"."+spellColumn(col))
		}
	}

	if len(allParts) == 0 {
		return ""
	}
	return strings.Join(allParts, ", ")
}

func expandDynamic(ctx *grammar1.ColumnExprDynamicContext, scope *nanopass.SelectScope, schema SchemaProviderI, excl *columnExclusionFilter, usingInfo usingJoinInfo) (expanded string) {
	var dynCtx *grammar1.DynamicColumnSelectionContext
	for i := 0; i < ctx.GetChildCount(); i++ {
		if d, ok := ctx.GetChild(i).(*grammar1.DynamicColumnSelectionContext); ok {
			dynCtx = d
			break
		}
	}
	if dynCtx == nil {
		return ""
	}

	regexStr := extractStringLiteralFromDynamic(dynCtx)
	if regexStr == "" {
		return ""
	}

	re, compileErr := regexp.Compile(regexStr)
	if compileErr != nil {
		return ""
	}

	var matched []string
	var emittedBare map[string]bool
	qualifiers := tableQualifiersInScope(scope)

	for i, ts := range scope.Tables {
		if ts.IsCTE || ts.IsSubquery || ts.IsFunction {
			return ""
		}

		db := ts.ResolvedDatabase(scope)
		columns, _, found := schema.GetColumns(db, ts.Table)
		if !found {
			return ""
		}

		qualifier := qualifiers[i]
		for col := range columns {
			if !re.MatchString(col) || excl.excludes(col) {
				continue
			}
			if usingInfo.isDropped(i, col) {
				continue
			}
			if usingInfo.isBare(i, col) {
				if emittedBare[col] {
					continue
				}
				if emittedBare == nil {
					emittedBare = make(map[string]bool, 4)
				}
				emittedBare[col] = true
				matched = append(matched, spellIdentifier(col))
				continue
			}
			matched = append(matched, qualifier+"."+spellColumn(col))
		}
	}

	if len(matched) == 0 {
		return ""
	}
	return strings.Join(matched, ", ")
}
