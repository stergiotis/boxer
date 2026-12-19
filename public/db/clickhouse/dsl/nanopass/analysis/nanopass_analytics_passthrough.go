package analysis

import (
	"sort"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// maxPassthroughDepth bounds the resolve-through recursion (subquery / CTE
// nesting) as defence-in-depth. The parser's own input guards already cap
// nesting depth well below this; the bound only matters if a future grammar
// change lets a cycle through.
const maxPassthroughDepth = 64

// ExtractPassthroughTables returns the base tables whose stored rows the query
// returns verbatim — "1:1 as stored". It separates pure information-retrieval
// reads (a table's rows surfacing unchanged, amenable to straightforward
// row/column security policy) from aggregates, derivations, and joins.
//
// A base table is reported iff, in the SELECT that reads it:
//
//   - the FROM has exactly one source — any JOIN / CROSS / comma join yields
//     nothing (a joined row is not a stored row of any single table);
//   - every projection item is a bare column (`c`, `t.c`) or a star (`*`,
//     `t.*`, `* EXCEPT c`) — any alias (`c AS x`, including a pure rename),
//     expression, function, CASE, cast, or scalar subquery taints the whole
//     table out, as does a name bound by a WITH expression (`WITH e AS a
//     SELECT a`), which is that expression rather than a column. A column
//     *subset* is still 1:1; a value or name change is not;
//   - the SELECT carries no GROUP BY, HAVING, DISTINCT, ARRAY JOIN, WINDOW, or
//     QUALIFY. WHERE / PREWHERE / ORDER BY / LIMIT are fine — they restrict or
//     reorder stored rows without transforming them;
//   - a subquery or non-recursive CTE source is followed down to its own base
//     tables, but only when that inner SELECT is itself a passthrough by these
//     same rules (a non-pure inner layer stops resolution and reports nothing).
//
// Multiple branches are combined only under `UNION ALL` (the reported set is
// the union of the branches' passthrough tables). Any `UNION DISTINCT`,
// `EXCEPT`, or `INTERSECT` combining a chain — top level or a resolved-through
// body — makes that whole chain non-1:1, since it dedups or set-combines the
// multiset.
//
// A WITH clause that binds one name more than once is rejected outright by
// ClickHouse's default analyzer ("CTE with name t already exists") — the query
// never runs — so the whole query classifies as empty (fail closed) rather than
// resolve the reference to one arbitrary binding: first-in-source (this code's
// former behaviour) is what neither analyzer does, since the default rejects and
// the legacy analyzer takes the last. The check is global, matching the engine:
// even a duplicate no branch references still poisons the query. Legal
// cross-clause shadowing (an inner WITH redefining an outer name) is unaffected.
//
// err is non-nil only when scope construction fails (a tree not produced by
// [nanopass.Parse]); "no passthrough tables" is an empty slice, not an error.
// A query that does not parse has no passthrough tables by definition: call
// [nanopass.Parse] first and treat a parse error as the empty result.
//
// deferred: the parenthesised column-modifier forms `* EXCEPT (a, b)`,
// `* REPLACE (…)`, and `* APPLY (…)` are not in Grammar1 and fail to parse
// (the bare `* EXCEPT c` form does parse and is handled); such a query
// therefore classifies as empty at the caller's Parse. REPLACE/APPLY transform
// columns and would never be 1:1 regardless.
func ExtractPassthroughTables(pr *nanopass.ParseResult, defaultDatabase string) (refs []TableRef, err error) {
	if err = requireGrammar1Tree(pr, "ExtractPassthroughTables"); err != nil {
		return
	}
	if pr.InsertStmt() != nil {
		return
	}
	scopes, err := nanopass.BuildScopes(pr, defaultDatabase)
	if err != nil {
		err = eh.Errorf("ExtractPassthroughTables: %w", err)
		return
	}
	refs = extractPassthroughFromScopes(pr, scopes)
	return
}

func extractPassthroughFromScopes(pr *nanopass.ParseResult, scopes []*nanopass.SelectScope) (refs []TableRef) {
	out := make(map[TableRef]struct{}, 4)
	if !anyAmbiguousCTE(scopes) {
		collectChain(scopes, topLevelUnionStmt(pr), out, 0)
	}
	refs = sortedTableRefs(out)
	return
}

// anyAmbiguousCTE reports whether any WITH clause in the query binds one name
// more than once (a CTEDef flagged Ambiguous by scope construction). ClickHouse's
// default analyzer rejects such a query outright — it never runs — so the
// classifier fails closed on it, reporting nothing rather than resolving the
// reference to one arbitrary binding. The scan is global (every reachable scope):
// even a duplicate no branch references still poisons the whole query, matching
// the engine, which rejects at WITH-clause construction regardless of use.
func anyAmbiguousCTE(scopes []*nanopass.SelectScope) (ambiguous bool) {
	for _, scope := range nanopass.FlattenScopes(scopes) {
		for i := range scope.CTEDefs {
			if scope.CTEDefs[i].Ambiguous {
				ambiguous = true
				return
			}
		}
	}
	return
}

// collectChain adds the passthrough base tables of one union chain to out. The
// chain contributes nothing unless every set operator combining its members is
// `UNION ALL` (unionNode carries the operators — nil means a single member, no
// operator). members are the per-branch scopes as flattened by BuildScopes.
func collectChain(members []*nanopass.SelectScope, unionNode *grammar1.SelectUnionStmtContext, out map[TableRef]struct{}, depth int) {
	if len(members) == 0 {
		return
	}
	if unionNode != nil && !unionChainIsUnionAll(unionNode) {
		return
	}
	for _, member := range members {
		collectSelect(member, out, depth)
	}
}

// collectSelect adds the base table read 1:1 by one SELECT scope to out,
// resolving through a subquery/CTE source when the whole scope qualifies.
func collectSelect(scope *nanopass.SelectScope, out map[TableRef]struct{}, depth int) {
	if depth > maxPassthroughDepth {
		return
	}
	if selectHasBlockingClause(scope) {
		return
	}
	if len(scope.Tables) != 1 {
		// no source (SELECT 1), or a join/comma/CROSS — not a single-relation scan.
		return
	}
	if !projectionIsAllVerbatim(scope) {
		return
	}
	ts := &scope.Tables[0]
	switch {
	case ts.IsFunction:
		// numbers(10), remote(…) — not a stored relation.
	case ts.IsCTE:
		bodies, why := scope.DerivedBodies(ts)
		if why != "" || len(bodies) == 0 {
			return
		}
		def, _ := scope.ResolveCTE(ts.Table)
		collectChain(bodies, unionStmtOf(def.Node), out, depth+1)
	case ts.IsSubquery:
		collectChain(ts.Scopes, unionStmtOf(ts.Node), out, depth+1)
	default:
		out[TableRef{Database: ts.ResolvedDatabase(scope), Table: ts.Table}] = struct{}{}
	}
}

// selectHasBlockingClause reports whether the SELECT carries a clause that
// makes its output not a plain scan of stored rows: GROUP BY, HAVING, DISTINCT,
// ARRAY JOIN, WINDOW, QUALIFY, or ORDER BY ... WITH FILL. WHERE / PREWHERE /
// plain ORDER BY / LIMIT are absent from this list on purpose — they restrict
// or reorder without transforming or synthesising rows.
func selectHasBlockingClause(scope *nanopass.SelectScope) (blocked bool) {
	stmt := scope.Node
	if stmt.GroupByClause() != nil ||
		stmt.HavingClause() != nil ||
		len(stmt.AllArrayJoinClause()) > 0 ||
		stmt.WindowClause() != nil ||
		stmt.QualifyClause() != nil {
		blocked = true
		return
	}
	if ob, ok := stmt.OrderByClause().(*grammar1.OrderByClauseContext); ok && ob.FILL() != nil {
		blocked = true
		return
	}
	if pc, ok := stmt.ProjectionClause().(*grammar1.ProjectionClauseContext); ok {
		if pc.DISTINCT() != nil {
			blocked = true
		}
	}
	return
}

// projectionIsAllVerbatim reports whether every projection item is a verbatim
// passthrough — a star (`*` / `t.*`) or a bare column identifier. A trailing
// `EXCEPT` clause (which only removes columns from a star) is intentionally
// ignored: `* EXCEPT c` is still a verbatim subset.
func projectionIsAllVerbatim(scope *nanopass.SelectScope) (ok bool) {
	pc, isPC := scope.Node.ProjectionClause().(*grammar1.ProjectionClauseContext)
	if !isPC {
		return
	}
	cel, isCEL := pc.ColumnExprList().(*grammar1.ColumnExprListContext)
	if !isCEL {
		return
	}
	items := cel.AllColumnsExpr()
	if len(items) == 0 {
		return
	}
	withAliases := withExpressionAliases(scope)
	for _, item := range items {
		if !columnsExprIsVerbatim(item, withAliases) {
			return
		}
	}
	ok = true
	return
}

// columnsExprIsVerbatim classifies one projection item. Only a star and a bare
// column identifier pass the stored data through unchanged; an alias (rename or
// derivation), any expression, and a scalar subquery do not. An identifier
// whose leading component names a WITH expression alias (`WITH expr AS a
// SELECT a …`) is that expression, not a stored column, so it is not verbatim.
func columnsExprIsVerbatim(item grammar1.IColumnsExprContext, withAliases map[string]struct{}) (verbatim bool) {
	switch c := item.(type) {
	case *grammar1.ColumnsExprAsteriskContext:
		verbatim = true
	case *grammar1.ColumnsExprColumnContext:
		var ident *grammar1.ColumnExprIdentifierContext
		ident, verbatim = c.ColumnExpr().(*grammar1.ColumnExprIdentifierContext)
		if verbatim && len(withAliases) > 0 {
			if lead, found := leadingIdentifier(ident); found {
				_, isAlias := withAliases[nanopass.DecodeIdentifier(lead.GetText())]
				verbatim = !isAlias
			}
		}
	case *grammar1.ColumnsExprSubqueryContext:
		verbatim = false
	}
	return
}

// withExpressionAliases collects the names bound by WITH expression items
// (`WITH expr AS name`) on every union statement enclosing scope, up to the
// top level. It over-approximates — a non-first arm's WITH is counted for
// every arm, and an enclosing query's alias counts in its subqueries, where
// ClickHouse lets a same-named stored column shadow it (the classifier cannot
// see the schema) — which can only make an identifier non-verbatim, so the
// classifier errs closed.
func withExpressionAliases(scope *nanopass.SelectScope) (names map[string]struct{}) {
	for p := scope.Node.GetParent(); p != nil; p = p.GetParent() {
		union, ok := p.(*grammar1.SelectUnionStmtContext)
		if !ok {
			continue
		}
		names = addCtesExpressionAliases(names, union.Ctes())
		for _, item := range union.AllSelectUnionStmtItem() {
			if it, ok := item.(*grammar1.SelectUnionStmtItemContext); ok {
				names = addCtesExpressionAliases(names, it.Ctes())
			}
		}
	}
	return
}

func addCtesExpressionAliases(names map[string]struct{}, ctes grammar1.ICtesContext) map[string]struct{} {
	c, ok := ctes.(*grammar1.CtesContext)
	if !ok {
		return names
	}
	for _, wi := range c.AllWithItem() {
		ce, ok := wi.(*grammar1.WithItemColumnsExprContext)
		if !ok {
			continue
		}
		col, ok := ce.ColumnsExpr().(*grammar1.ColumnsExprColumnContext)
		if !ok {
			continue
		}
		alias, ok := col.ColumnExpr().(*grammar1.ColumnExprAliasContext)
		if !ok {
			continue
		}
		var name string
		switch {
		case alias.Alias() != nil:
			name = alias.Alias().GetText()
		case alias.Identifier() != nil:
			name = alias.Identifier().GetText()
		default:
			continue
		}
		if names == nil {
			names = make(map[string]struct{}, 4)
		}
		names[nanopass.DecodeIdentifier(name)] = struct{}{}
	}
	return names
}

// leadingIdentifier returns the first identifier of a column reference in
// source order — the database or table qualifier when present, else the
// column name.
func leadingIdentifier(node antlr.Tree) (ident *grammar1.IdentifierContext, found bool) {
	if id, ok := node.(*grammar1.IdentifierContext); ok {
		ident, found = id, true
		return
	}
	for i := 0; i < node.GetChildCount(); i++ {
		if ident, found = leadingIdentifier(node.GetChild(i)); found {
			return
		}
	}
	return
}

// unionChainIsUnionAll reports whether every set operator combining the members
// of the union chain rooted at union is `UNION ALL`. It mirrors
// buildUnionScopes' flattening — descending through parenthesised nested unions
// but stopping at each selectStmt leaf, whose own subqueries are separate
// chains. Any EXCEPT / INTERSECT / UNION DISTINCT / bare UNION fails the check.
func unionChainIsUnionAll(union *grammar1.SelectUnionStmtContext) (allUnionAll bool) {
	allUnionAll = true
	for i := 0; i < union.GetChildCount(); i++ {
		switch c := union.GetChild(i).(type) {
		case *grammar1.SelectStmtWithParensContext:
			if !selectStmtWithParensIsUnionAll(c) {
				allUnionAll = false
				return
			}
		case *grammar1.SelectUnionStmtItemContext:
			if c.UNION() == nil || c.ALL() == nil {
				allUnionAll = false
				return
			}
			for j := 0; j < c.GetChildCount(); j++ {
				if swp, ok := c.GetChild(j).(*grammar1.SelectStmtWithParensContext); ok {
					if !selectStmtWithParensIsUnionAll(swp) {
						allUnionAll = false
						return
					}
				}
			}
		}
	}
	return
}

// selectStmtWithParensIsUnionAll recurses through a parenthesised nested union,
// stopping at a plain selectStmt leaf.
func selectStmtWithParensIsUnionAll(node *grammar1.SelectStmtWithParensContext) (allUnionAll bool) {
	allUnionAll = true
	for i := 0; i < node.GetChildCount(); i++ {
		switch c := node.GetChild(i).(type) {
		case *grammar1.SelectStmtContext:
			return
		case *grammar1.SelectUnionStmtContext:
			allUnionAll = unionChainIsUnionAll(c)
			return
		}
	}
	return
}

// unionStmtOf finds the selectUnionStmt a subquery/CTE wrapper encloses: a
// FROM/expression subquery holds it as a direct child; a CTE's namedQuery holds
// it one level down, under the query rule. Returns nil if none is found.
func unionStmtOf(wrapper antlr.ParserRuleContext) (union *grammar1.SelectUnionStmtContext) {
	if wrapper == nil {
		return
	}
	for i := 0; i < wrapper.GetChildCount(); i++ {
		switch c := wrapper.GetChild(i).(type) {
		case *grammar1.SelectUnionStmtContext:
			union = c
			return
		case *grammar1.QueryContext:
			for j := 0; j < c.GetChildCount(); j++ {
				if u, ok := c.GetChild(j).(*grammar1.SelectUnionStmtContext); ok {
					union = u
					return
				}
			}
		}
	}
	return
}

// topLevelUnionStmt returns the outermost selectUnionStmt (the one combining
// the query's top-level branches). Relies on the queryStmt → query →
// selectUnionStmt shape that BuildScopes has already validated.
func topLevelUnionStmt(pr *nanopass.ParseResult) (union *grammar1.SelectUnionStmtContext) {
	tree := pr.Tree
	if tree == nil || tree.GetChildCount() == 0 {
		return
	}
	if q, ok := tree.GetChild(0).(*grammar1.QueryContext); ok {
		union = unionStmtOf(q)
	}
	return
}

// sortedTableRefs flattens the set into a deterministic slice ordered by
// (Database, Table).
func sortedTableRefs(set map[TableRef]struct{}) (refs []TableRef) {
	refs = make([]TableRef, 0, len(set))
	for ref := range set {
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Database != refs[j].Database {
			return refs[i].Database < refs[j].Database
		}
		return refs[i].Table < refs[j].Table
	})
	return
}
