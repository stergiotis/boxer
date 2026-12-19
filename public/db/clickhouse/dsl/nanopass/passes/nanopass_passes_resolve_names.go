package passes

import (
	"fmt"
	"slices"
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// ResolveKind classifies what a ColumnResolverI made of one identifier.
type ResolveKind uint8

const (
	// ResolveNotAHandle: the identifier is not a resolvable handle (e.g. an
	// ordinary column, an alias, or a table whose schema is unknown). Leave it
	// untouched and say nothing.
	ResolveNotAHandle ResolveKind = iota
	// ResolveOK: Physical carries one or more physical column names to
	// substitute (several for a whole-section `:*` expansion).
	ResolveOK
	// ResolveUnknownSection: a handle whose section part names no known section.
	ResolveUnknownSection
	// ResolveUnknownColumn: the section is known but the column is not one of
	// its columns; Candidates lists the section's columns.
	ResolveUnknownColumn
)

// ResolveResult is a ColumnResolverI's verdict for one identifier.
type ResolveResult struct {
	Kind       ResolveKind
	Physical   []string // ResolveOK: the physical name(s) to splice in
	Section    string   // display form, for diagnostics
	Column     string   // display form, for diagnostics
	Candidates []string // ResolveUnknownColumn: the section's column names
}

// ColumnResolverI maps a user-written column handle within a table to its
// physical name(s), or reports why it could not. It is domain-agnostic — the
// leeway implementation (and the policy for what even counts as a handle) lives
// in leeway/lwsql. The pass calls Resolve for every bare/qualified identifier;
// a ResolveNotAHandle verdict means "leave it alone", so ordinary SQL passes
// through untouched.
type ColumnResolverI interface {
	Resolve(dbName string, tableName string, handle string) ResolveResult
}

// HandleSyntaxI optionally reports whether an identifier is SPELLED as a
// handle, independent of any table. It is what lets the pass warn about a
// handle whose source has no catalog schema — a CTE, a subquery, a table
// function — without warning about every ordinary column beside it: the
// resolver is never consulted in that case, so nothing else in the pass can
// tell a handle from plain SQL.
//
// Asserted off the ColumnResolverI rather than added to it, so an
// implementation that does not offer the distinction keeps working and simply
// gets no such diagnostic (the same optional-capability shape the pass
// registry uses for its bindings).
type HandleSyntaxI interface {
	IsHandleSyntax(name string) bool
}

// ColumnDiagnostic is a warning about one handle that a ResolveColumnNames pass
// could not resolve. It is emitted only when a sink is supplied (the execution
// path passes none), so a host can surface it — e.g. play's Diagnostics pane —
// before the query round-trips to the server.
type ColumnDiagnostic struct {
	Handle     string   // the handle as written, e.g. "geoPoint:lat"
	Message    string   // human-readable explanation
	Candidates []string // suggested column names (may be empty)
}

// ResolveColumnNames returns a Pass that rewrites column handles to their
// physical names via the resolver, wherever a column reference appears —
// projection, WHERE, GROUP BY, ORDER BY, HAVING, ARRAY JOIN, nested
// expressions. A `:*` handle expands to a comma-separated list of the section's
// columns, so it works in ARRAY JOIN (co-array unnest) and the projection
// alike; ClickHouse validates positions where a list is illegal.
//
// If sink is non-nil, unresolved handles (unknown section / unknown column)
// are reported through it instead of silently passing through; supply nil on
// the execution path and a collector where you want to warn the user first.
func ResolveColumnNames(resolver ColumnResolverI, defaultDatabase string, sink func(ColumnDiagnostic)) nanopass.Pass {
	return nanopass.LiftBodyPass(
		"ResolveColumnNames",
		func(sql string) (result string, err error) {
			pr, err := nanopass.Parse(sql)
			if err != nil {
				err = eh.Errorf("ResolveColumnNames: %w", err)
				return
			}
			rw := nanopass.NewRewriter(pr)

			scopes, err := nanopass.BuildScopes(pr, defaultDatabase)
			if err != nil {
				err = eh.Errorf("ResolveColumnNames: %w", err)
				return
			}
			flat := nanopass.FlattenScopes(scopes)
			for _, scope := range flat {
				resolveNamesInScope(rw, scope, resolver, sink)
			}
			resolveNamesInQueryCTEs(rw, pr, flat, resolver, sink)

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

// resolveNamesInScope walks one SELECT's whole subtree (not just its
// projection — ARRAY JOIN and the rest carry column refs too) and resolves
// every column identifier it owns. Nested scopes are pruned; FlattenScopes
// visits each one against its own table set.
func resolveNamesInScope(rw nanopass.RewriterI, scope *nanopass.SelectScope, resolver ColumnResolverI, sink func(ColumnDiagnostic)) {
	resolveNamesUnder(rw, scope.Node, scope, resolver, sink)
}

// resolveNamesUnder resolves every column identifier under root against scope,
// pruning nested scopes (which are visited separately, against their own table
// sets). root itself is never treated as a boundary.
func resolveNamesUnder(rw nanopass.RewriterI, root antlr.ParserRuleContext, scope *nanopass.SelectScope, resolver ColumnResolverI, sink func(ColumnDiagnostic)) {
	nanopass.WalkCST(root, func(ctx antlr.ParserRuleContext) bool {
		if ctx != root && isScopeBoundary(ctx) {
			return false
		}
		identExpr, ok := ctx.(*grammar1.ColumnExprIdentifierContext)
		if !ok {
			return true
		}
		resolveColumnIdentifier(rw, scope, resolver, sink, identExpr)
		return false
	})
}

// resolveNamesInQueryCTEs resolves handles in query-level WITH *expressions*.
//
// `WITH <expr> AS name SELECT …` parses as the query rule's `ctes`, which is a
// sibling of selectUnionStmt rather than a child of selectStmt — so a walk
// anchored at a scope's Node never reaches it, and a handle bound to an alias
// shipped unexpanded and failed UNKNOWN_IDENTIFIER. (A selectStmt-level
// `withClause` *is* inside that subtree and was already covered.)
//
// Each ctes node is resolved against the first SELECT it precedes: a
// query-level WITH expression is visible to every UNION member and has to be
// valid in all of them, so the first member's tables are the binding context.
// CTE bodies (`WITH c AS (SELECT …)`) are pruned — they are scope boundaries
// with their own entry in FlattenScopes.
func resolveNamesInQueryCTEs(rw nanopass.RewriterI, pr *nanopass.ParseResult, flat []*nanopass.SelectScope, resolver ColumnResolverI, sink func(ColumnDiagnostic)) {
	if pr.Tree == nil {
		return
	}
	byNode := make(map[*grammar1.SelectStmtContext]*nanopass.SelectScope, len(flat))
	for _, s := range flat {
		byNode[s.Node] = s
	}
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		ctes, ok := ctx.(*grammar1.CtesContext)
		if !ok {
			return true
		}
		if scope := scopeOfFirstSelect(ctx.GetParent(), byNode); scope != nil {
			resolveNamesUnder(rw, ctes, scope, resolver, sink)
		}
		// Keep walking so nested CtesContext inside CTE bodies or subqueries
		// are visited as well (resolveNamesUnder stopped at isScopeBoundary).
		return true
	})
}

// scopeOfFirstSelect finds the scope of the first selectStmt under the node a
// ctes clause hangs off: the selectUnionStmt it heads, or — for a non-first
// union arm — that arm's selectUnionStmtItem. ADR-0196 §SD5 put the clause on
// those two nodes; before it, the caller passed the enclosing `query`.
//
// Returns nil when the shape has no built scope — one BuildScopes declined to
// model, which is left alone rather than guessed at.
func scopeOfFirstSelect(withParent antlr.Tree, byNode map[*grammar1.SelectStmtContext]*nanopass.SelectScope) (scope *nanopass.SelectScope) {
	if withParent == nil {
		return
	}
	switch withParent.(type) {
	case *grammar1.SelectUnionStmtContext, *grammar1.SelectUnionStmtItemContext:
	default:
		return
	}
	nanopass.WalkCST(withParent, func(ctx antlr.ParserRuleContext) bool {
		if scope != nil {
			return false
		}
		if _, isCtes := ctx.(*grammar1.CtesContext); isCtes {
			// A CTE body is not the SELECT the clause binds to, even though
			// pre-order reaches it first.
			return false
		}
		stmt, ok := ctx.(*grammar1.SelectStmtContext)
		if !ok {
			return true
		}
		scope = byNode[stmt]
		return false
	})
	return
}

func resolveColumnIdentifier(rw nanopass.RewriterI, scope *nanopass.SelectScope, resolver ColumnResolverI, sink func(ColumnDiagnostic), identExpr *grammar1.ColumnExprIdentifierContext) {
	colId := identExpr.ColumnIdentifier()
	if colId == nil {
		return
	}
	colIdCtx, ok := colId.(*grammar1.ColumnIdentifierContext)
	if !ok {
		return
	}
	nested := colIdCtx.NestedIdentifier()
	if nested == nil {
		return
	}
	nestedCtx, ok := nested.(*grammar1.NestedIdentifierContext)
	if !ok || len(nestedCtx.AllIdentifier()) != 1 {
		return
	}
	handle := nanopass.DecodeIdentifier(nestedCtx.GetText())
	if handle == "" {
		return
	}

	var aliasPrefix string
	var res ResolveResult
	if cq, isCQ := colIdCtx.ColumnQualifier().(*grammar1.ColumnQualifierContext); isCQ && cq != nil {
		var dbName string
		if dbId := cq.DatabaseIdentifier(); dbId != nil {
			dbName = nanopass.DatabaseIdentifierName(dbId)
		}
		tableOrAlias := nanopass.ColumnQualifierName(cq)
		src, found := resolveQualifiedTableSource(dbName, tableOrAlias, scope)
		if !found || src.IsFunction {
			if found {
				reportNoCatalogSource(sink, resolver, handle, sourceLabels([]nanopass.TableSource{src}))
			}
			return
		}
		aliasPrefix = cq.GetText() + "."
		if src.IsCTE || src.IsSubquery {
			var why string
			res, why = resolveThroughDerived(scope, &src, resolver, handle, 0)
			if res.Kind == ResolveNotAHandle {
				reportNoCatalogSource(sink, resolver, handle, derivedLabels([]nanopass.TableSource{src}, map[int]string{0: why}))
				return
			}
		} else {
			res = resolver.Resolve(src.ResolvedDatabase(scope), src.Table, handle)
		}
	} else {
		var whys map[int]string
		res, _, whys = resolveBareAcrossScope(scope, resolver, handle, 0)
		// Report when no catalog table resolved the handle and either every
		// source is non-catalog or a derived source in a mixed join blocked
		// passthrough (reportNoCatalogSource gates on HandleSyntaxI so ordinary
		// columns on real tables are never flagged).
		if res.Kind == ResolveNotAHandle && len(scope.Tables) > 0 && (!scopeHasCatalogTable(scope) || len(whys) > 0) {
			reportNoCatalogSource(sink, resolver, handle, derivedLabels(scope.Tables, whys))
			return
		}
	}

	switch res.Kind {
	case ResolveOK:
		if len(res.Physical) == 0 {
			return
		}
		if len(res.Physical) > 1 {
			if _, isAliased := identExpr.GetParent().(*grammar1.ColumnExprAliasContext); isAliased {
				if sink != nil {
					sink(ColumnDiagnostic{
						Handle:  handle,
						Message: fmt.Sprintf("cannot alias multi-column expansion %q (%d physical columns)", handle, len(res.Physical)),
					})
				}
				return
			}
		}
		parts := make([]string, len(res.Physical))
		for i, p := range res.Physical {
			parts[i] = aliasPrefix + nanopass.QuoteIdentifier(p)
		}
		// Replace the whole identifier (not just its nested part), so a
		// qualified `:*` gets the alias on every expanded column.
		nanopass.ReplaceNode(rw, identExpr, strings.Join(parts, ", "))
	case ResolveUnknownSection:
		if sink != nil {
			sink(ColumnDiagnostic{Handle: handle, Message: fmt.Sprintf("unknown leeway section %q", res.Section)})
		}
	case ResolveUnknownColumn:
		if sink != nil {
			sink(ColumnDiagnostic{
				Handle:     handle,
				Message:    fmt.Sprintf("leeway section %q has no column %q", res.Section, res.Column),
				Candidates: res.Candidates,
			})
		}
	}
}

// maxDerivedDepth bounds following nested CTEs and subqueries. The parser's
// own nesting guards cap real queries well below it.
const maxDerivedDepth = 64

// resolveBareAcrossScope resolves an unqualified handle against every source
// in scope. Exactly one source resolving it wins; several is ambiguous (left
// untouched). With none, the most specific failure is returned for a
// diagnostic — an unknown-column (the section exists somewhere) outranks an
// unknown-section.
//
// A CTE or FROM subquery is followed to the table it reads
// (resolveThroughDerived), which is what lets a handle name a column of
// `WITH e AS (SELECT * FROM t WHERE …) … FROM e`. carrier is the winning
// source's name as a qualified star in an enclosing body would spell it.
// whys holds, by index into scope.Tables, why a derived source that might
// have carried the handle did not pass it through.
func resolveBareAcrossScope(scope *nanopass.SelectScope, resolver ColumnResolverI, handle string, depth int) (res ResolveResult, carrier string, whys map[int]string) {
	oks := 0
	var win ResolveResult
	best := ResolveResult{Kind: ResolveNotAHandle}
	for i := range scope.Tables {
		ts := &scope.Tables[i]
		if ts.IsFunction {
			continue
		}
		var r ResolveResult
		if ts.IsCTE || ts.IsSubquery {
			var why string
			r, why = resolveThroughDerived(scope, ts, resolver, handle, depth+1)
			if why != "" {
				if whys == nil {
					whys = make(map[int]string, 1)
				}
				whys[i] = why
			}
		} else {
			r = resolver.Resolve(ts.ResolvedDatabase(scope), ts.Table, handle)
		}
		switch r.Kind {
		case ResolveOK:
			oks++
			win = r
			carrier = ts.Alias
			if carrier == "" {
				carrier = ts.Table
			}
		case ResolveUnknownColumn:
			best = r
		case ResolveUnknownSection:
			if best.Kind == ResolveNotAHandle {
				best = r
			}
		}
	}
	if oks == 1 {
		res = win
		return
	}
	carrier = ""
	if oks > 1 {
		res = ResolveResult{Kind: ResolveNotAHandle} // ambiguous — leave it
		return
	}
	res = best
	return
}

// resolveThroughDerived resolves a handle through a CTE or FROM subquery:
// every UNION branch of its body must resolve it to the same physical columns
// and hand them through under their own names (nanopass.StarPassthrough).
// Branches disagreeing would put one table's column under another's name,
// since a UNION's columns are positional.
//
// An unknown-section or unknown-column verdict from the body is returned as
// is, so a misspelt handle read through a CTE is diagnosed like one read from
// the table. why says what stopped a body that did resolve the handle.
func resolveThroughDerived(scope *nanopass.SelectScope, ts *nanopass.TableSource, resolver ColumnResolverI, handle string, depth int) (res ResolveResult, why string) {
	res = ResolveResult{Kind: ResolveNotAHandle}
	if depth >= maxDerivedDepth {
		why = "nested too deeply to follow"
		return
	}
	bodies, why := scope.DerivedBodies(ts)
	if why != "" || len(bodies) == 0 {
		return
	}
	var physical []string
	for i, body := range bodies {
		r, carrier, _ := resolveBareAcrossScope(body, resolver, handle, depth)
		if r.Kind != ResolveOK {
			if i == 0 {
				res = r
			} else {
				why = "not every UNION branch resolves the handle"
			}
			return
		}
		why = nanopass.StarPassthrough(body, carrier)
		if why != "" {
			return
		}
		if i > 0 && !slices.Equal(r.Physical, physical) {
			why = "its UNION branches resolve the handle to different columns"
			return
		}
		physical = r.Physical
		res = r
	}
	return
}

// scopeHasCatalogTable reports whether any of scope's sources is a stored
// table — something a schema lookup can answer for. False with a non-empty
// Tables means every source is a CTE, a subquery or a table function.
func scopeHasCatalogTable(scope *nanopass.SelectScope) bool {
	for i := range scope.Tables {
		ts := &scope.Tables[i]
		if !ts.IsCTE && !ts.IsSubquery && !ts.IsFunction {
			return true
		}
	}
	return false
}

// sourceLabels names non-catalog sources for a diagnostic — `c (CTE)`,
// `(subquery)`, `v (subquery)`, `numbers (table function)`. Stored tables are
// skipped: they are not why the handle failed.
func sourceLabels(sources []nanopass.TableSource) (labels []string) {
	for i := range sources {
		ts := &sources[i]
		var kind string
		switch {
		case ts.IsCTE:
			kind = "CTE"
		case ts.IsSubquery:
			kind = "subquery"
		case ts.IsFunction:
			kind = "table function"
		default:
			continue
		}
		name := ts.Alias
		if name == "" {
			name = ts.Table
		}
		if name == "" {
			labels = append(labels, "("+kind+")")
			continue
		}
		labels = append(labels, name+" ("+kind+")")
	}
	return
}

// derivedLabels is sourceLabels with the reason a derived source did not
// pass the handle through appended to its label, keyed by index into sources.
func derivedLabels(sources []nanopass.TableSource, whys map[int]string) (labels []string) {
	for i := range sources {
		l := sourceLabels(sources[i : i+1])
		if len(l) == 0 {
			continue
		}
		if why := whys[i]; why != "" {
			l[0] += ": " + why
		}
		labels = append(labels, l[0])
	}
	return
}

// reportNoCatalogSource warns that a handle's source carries no catalog schema,
// so the handle cannot be resolved at all.
//
// It fires only for an identifier the resolver spells as a handle — without
// that gate every ordinary column of a subquery-sourced SELECT would be
// flagged — and only where a sink wants diagnostics, so the execution path
// (nil sink) does no extra work.
func reportNoCatalogSource(sink func(ColumnDiagnostic), resolver ColumnResolverI, handle string, labels []string) {
	if sink == nil || len(labels) == 0 {
		return
	}
	syn, ok := resolver.(HandleSyntaxI)
	if !ok || !syn.IsHandleSyntax(handle) {
		return
	}
	sink(ColumnDiagnostic{
		Handle: handle,
		Message: fmt.Sprintf(
			"a column handle resolves against a stored table's schema, and this SELECT reads %s — a CTE or subquery passes the table's columns through only when it projects * without EXCEPT, ARRAY JOIN or GROUP BY; project it, spell the physical name here, or move the handle into the subselect that reads the table",
			strings.Join(labels, ", ")),
	})
}
