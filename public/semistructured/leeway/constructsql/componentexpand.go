package constructsql

// componentexpand.go is the component authoring family of ADR-0189 §SD3:
// LW_COMPONENT and LW_COMPONENT_FILTER as a client-side nanopass expansion
// over the ADR-0066 artefacts a component definition generates.
//
// The family is table-bound, unlike the rest of the LW_ surface, which is
// section-bound: a component names a kind, and the kind names the table its
// artefacts read (ADR-0189 §SD6).

import (
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlvocab"
	"sort"
	"strings"

	"github.com/antlr4-go/antlr/v4"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/clickhouse/componentsql"
)

// ComponentPassName names the expansion pass in the registry and in errors.
const ComponentPassName = "LwComponentExpand"

// The component family's SQL-visible names.
const (
	NameComponent       = "LW_COMPONENT"
	NameComponentFilter = "LW_COMPONENT_FILTER"
)

// componentArities is the family, for the walk's dispatch. Both take exactly
// one argument: the component kind.
var componentArities = map[string]int{
	nanopass.NormalizeCallName(NameComponent):       1,
	nanopass.NormalizeCallName(NameComponentFilter): 1,
}

// ComponentSourceI resolves a component kind to its artefacts.
// [github.com/stergiotis/boxer/public/semistructured/leeway/marshall/clickhouse/componentsql.Registry]
// satisfies it; the pass takes the interface so a host can scope a registry to
// one query without building a second global.
type ComponentSourceI interface {
	Lookup(kind string) (b componentsql.Binding, ok bool)
	Kinds() (kinds []string)
}

// HasComponentMarker reports whether sql could contain a component call. Both
// names share the LW_COMPONENT prefix, so one check covers the family.
func HasComponentMarker(sql string) bool {
	return strings.Contains(strings.ToUpper(sql), NameComponent)
}

// ComponentExpandPass is LwComponentExpand bound to a component source.
//
// Idempotent by construction: expansion leaves no LW_COMPONENT call behind,
// and an unresolvable one is an error rather than a partial rewrite.
//
// defaultDatabase resolves an unqualified table reference in the statement's
// FROM against the kind's bound table, the same way the extraction pass and
// the selection-conditions pass take one.
func ComponentExpandPass(comps ComponentSourceI, defaultDatabase string) nanopass.Pass {
	return nanopass.LiftBodyPass(ComponentPassName, func(sql string) (string, error) {
		return expandComponents(sql, comps, defaultDatabase)
	}, nanopass.PassProperties{
		Idempotent: true,
		Reads:      nanopass.RegionBody,
		Writes:     nanopass.RegionBody,
	})
}

func expandComponents(sql string, comps ComponentSourceI, defaultDatabase string) (result string, err error) {
	result = sql
	if comps == nil || !HasComponentMarker(sql) {
		return
	}
	pr, err := nanopass.Parse(sql)
	if err != nil {
		err = eb.Build().Errorf(ComponentPassName+": %w", err)
		return
	}
	roots, err := nanopass.BuildScopes(pr, defaultDatabase)
	if err != nil {
		err = eb.Build().Errorf(ComponentPassName+": %w", err)
		return
	}
	st := &componentState{
		pr:              pr,
		rw:              nanopass.NewRewriter(pr),
		comps:           comps,
		defaultDatabase: defaultDatabase,
		byNode:          indexScopes(roots),
		needs:           make(map[*nanopass.SelectScope]*scopeNeeds),
	}
	err = st.walk(pr.Tree)
	if err != nil {
		err = eb.Build().Errorf(ComponentPassName+": %w", err)
		return
	}
	st.injectFilters()
	result = nanopass.GetText(st.rw)
	return
}

// scopeNeeds tracks, for one SELECT, which kinds were projected and which
// already carry an author-written filter in that SELECT's WHERE.
type scopeNeeds struct {
	projected map[string]componentsql.Binding
	filtered  map[string]bool
}

type componentState struct {
	pr              *nanopass.ParseResult
	rw              nanopass.RewriterI
	comps           ComponentSourceI
	defaultDatabase string
	byNode          map[*grammar1.SelectStmtContext]*nanopass.SelectScope

	needs map[*nanopass.SelectScope]*scopeNeeds
	// order records scopes as they are first seen, so injection is
	// deterministic rather than map-ordered.
	order []*nanopass.SelectScope
}

func (inst *componentState) walk(node antlr.Tree) (err error) {
	ctx, ok := node.(antlr.ParserRuleContext)
	if !ok {
		return
	}
	if funcExpr, isFn := ctx.(*grammar1.ColumnExprFunctionContext); isFn {
		if ident := funcExpr.Identifier(); ident != nil {
			name := nanopass.NormalizeCallName(ident.GetText())
			if _, isComponent := componentArities[name]; isComponent {
				err = inst.expandCall(name, ident.GetText(), funcExpr)
				// The subtree is consumed either way: the sole argument is a
				// literal, so nothing below can match, and descending into a
				// replaced node would stack a second rewrite on the same tokens.
				return
			}
		}
	}
	for i := 0; i < ctx.GetChildCount(); i++ {
		err = inst.walk(ctx.GetChild(i))
		if err != nil {
			return
		}
	}
	return
}

func (inst *componentState) expandCall(name string, spelled string, funcExpr *grammar1.ColumnExprFunctionContext) (err error) {
	args, err := callArgs(funcExpr)
	if err != nil {
		err = inst.errCall(spelled, funcExpr).Errorf("%w", err)
		return
	}
	if len(args) < 1 || len(args) > 2 {
		err = inst.errCall(spelled, funcExpr).Int("args", len(args)).
			Errorf("a component call takes one argument (the component kind) or two (kind, table alias for JOINs)")
		return
	}
	kind, numeric, err := membershipArg(args[0])
	if err != nil {
		err = inst.errCall(spelled, funcExpr).Errorf("%w", err)
		return
	}
	if numeric || kind == "" {
		err = inst.errCall(spelled, funcExpr).
			Errorf("a component kind is a quoted name, not a number")
		return
	}
	var qualifier string
	if len(args) == 2 {
		qualifier = strings.TrimSpace(args[1].GetText())
		qualifier = strings.Trim(qualifier, "\"'`")
		if qualifier == "" {
			err = inst.errCall(spelled, funcExpr).Str("kind", kind).
				Errorf("table alias qualifier must be non-empty")
			return
		}
	}

	b, found := inst.comps.Lookup(kind)
	if !found {
		// The alternatives go in the message, not only in a structured field:
		// a typo and an unwired store produce the same failure, and the list
		// is what tells them apart at a glance. keelson('lw_components') is
		// the same list as a table, for a reader who wants it before writing
		// the call rather than after (ADR-0189 §SD8).
		err = inst.errCall(spelled, funcExpr).Str("kind", kind).
			Strs("knownKinds", inst.comps.Kinds()).
			Errorf("no registered store publishes this component kind; keelson('lw_components') lists them")
		return
	}

	scope := inst.scopeOf(funcExpr)
	if scope == nil {
		err = inst.errCall(spelled, funcExpr).Str("kind", kind).
			Errorf("a component call must sit inside a SELECT; there is no FROM to bind its columns to")
		return
	}
	err = inst.checkBinding(scope, b, qualifier, spelled, funcExpr)
	if err != nil {
		return
	}

	proj := b.Projection
	filt := b.Filter
	needKey := kind
	if qualifier != "" {
		proj = qualifyPhysicalColumns(proj, qualifier)
		filt = qualifyPhysicalColumns(filt, qualifier)
		needKey = kind + "\x00" + qualifier
	}

	switch name {
	case nanopass.NormalizeCallName(NameComponent):
		nanopass.ReplaceNode(inst.rw, funcExpr, proj)
		bQual := b
		bQual.Filter = filt
		bQual.Projection = proj
		inst.needFor(scope).projected[needKey] = bQual
	case nanopass.NormalizeCallName(NameComponentFilter):
		nanopass.ReplaceNode(inst.rw, funcExpr, parenthesise(filt))
		// Only a filter that actually restricts the row set discharges the
		// injection. The same call in a projection list computes a boolean per
		// row and filters nothing, so treating it as satisfying the kind would
		// hand back first-match semantics — the exact trap SD4 exists to close.
		if inWhereClause(funcExpr) {
			inst.needFor(scope).filtered[needKey] = true
		}
	}
	return
}

// qualifyPhysicalColumns prefixes every top-level double-quoted physical
// column identifier in expr with "<qualifier>." while skipping single-quoted
// string literals verbatim.
func qualifyPhysicalColumns(expr, qualifier string) string {
	var sb strings.Builder
	sb.Grow(len(expr) + 64)
	for i := 0; i < len(expr); i++ {
		switch expr[i] {
		case '\'':
			sb.WriteByte('\'')
			i++
			for i < len(expr) {
				if expr[i] == '\\' && i+1 < len(expr) {
					sb.WriteByte(expr[i])
					sb.WriteByte(expr[i+1])
					i += 2
					continue
				}
				sb.WriteByte(expr[i])
				if expr[i] == '\'' {
					if i+1 < len(expr) && expr[i+1] == '\'' {
						i++
						sb.WriteByte(expr[i])
						i++
						continue
					}
					break
				}
				i++
			}
		case '"':
			sb.WriteString(qualifier)
			sb.WriteByte('.')
			sb.WriteByte('"')
			i++
			for i < len(expr) {
				if expr[i] == '\\' && i+1 < len(expr) {
					sb.WriteByte(expr[i])
					sb.WriteByte(expr[i+1])
					i += 2
					continue
				}
				sb.WriteByte(expr[i])
				if expr[i] == '"' {
					if i+1 < len(expr) && expr[i+1] == '"' {
						i++
						sb.WriteByte(expr[i])
						i++
						continue
					}
					break
				}
				i++
			}
		default:
			sb.WriteByte(expr[i])
		}
	}
	return sb.String()
}

// checkBinding enforces ADR-0189 §SD5/§SD6: unqualified calls require a
// single-table scope; 2-argument qualified calls resolve the named table/alias
// in a multi-table (JOIN) scope and verify it reads the kind's bound table.
func (inst *componentState) checkBinding(scope *nanopass.SelectScope, b componentsql.Binding, qualifier string, spelled string, funcExpr *grammar1.ColumnExprFunctionContext) (err error) {
	db, table := splitQualifiedTable(b.Table)

	var ts nanopass.TableSource
	if qualifier != "" {
		found := false
		for _, cand := range scope.Tables {
			name := cand.Alias
			if name == "" {
				name = cand.Table
			}
			if name == qualifier {
				if found {
					err = inst.errCall(spelled, funcExpr).Str("kind", b.Kind).Str("qualifier", qualifier).
						Errorf("table alias qualifier is ambiguous in this SELECT")
					return
				}
				ts = cand
				found = true
			}
		}
		if !found {
			err = inst.errCall(spelled, funcExpr).Str("kind", b.Kind).Str("qualifier", qualifier).
				Errorf("table alias qualifier does not match any table in this SELECT")
			return
		}
	} else {
		if len(scope.Tables) != 1 {
			// A join without an explicit table alias is refused rather than
			// emitted with bare column names that would bind ambiguously.
			err = inst.errCall(spelled, funcExpr).Str("kind", b.Kind).Str("wants", b.Table).
				Int("tablesInScope", len(scope.Tables)).
				Errorf("a component reads unqualified columns, so its SELECT must name exactly one table (or pass a table alias as the second argument)")
			return
		}
		ts = scope.Tables[0]
	}
	if ts.IsFunction {
		err = inst.errCall(spelled, funcExpr).Str("kind", b.Kind).Str("wants", b.Table).
			Str("found", ts.Table).
			Errorf("a component binds a stored table; this SELECT reads a table function")
		return
	}
	if ts.IsCTE || ts.IsSubquery {
		// A CTE or subquery may stand in for the table when it hands the
		// table's columns through under their own names: the artefacts'
		// bare names then bind in this SELECT exactly as they would against
		// the table, and the Filter injected into this SELECT's WHERE sees
		// the same rows. The Filter is not pushed into the body, which other
		// readers of the same CTE share.
		label := ts.Alias
		if label == "" {
			label = ts.Table
		}
		if label == "" {
			label = "(subquery)"
		}
		if why := inst.derivedCarries(scope, &ts, table, db, 0); why != "" {
			refusal := inst.errCall(spelled, funcExpr).Str("kind", b.Kind).Str("wants", b.Table).
				Str("found", label).Str("why", why)
			err = refusal.Errorf("this SELECT reads %s, which does not pass the component's table through: %s; project * from %s in it, or call the component inside it", label, why, b.Table) //boxer:lint disable=CS013 reason="shape 3: the remedy names the table to project, and an agent reading the refusal sees the text alone"
		}
		return
	}
	switch inst.tableMismatch(ts.Database, ts.Table, table, db) {
	case mismatchTable:
		err = inst.errCall(spelled, funcExpr).Str("kind", b.Kind).Str("wants", b.Table).
			Str("found", qualifyTable(ts.Database, ts.Table)).
			Errorf("this SELECT does not read the table the component is stored in")
	case mismatchDatabase:
		err = inst.errCall(spelled, funcExpr).Str("kind", b.Kind).Str("wants", b.Table).
			Str("found", qualifyTable(inst.databaseOf(ts.Database), ts.Table)).
			Errorf("this SELECT reads a different database's table of that name")
	}
	return
}

type mismatchE uint8

const (
	mismatchNone mismatchE = iota
	mismatchTable
	mismatchDatabase
)

// tableMismatch compares a stored-table reference with the kind's bound
// table.
//
// The database is checked only when one is known. An unqualified FROM on
// a host that configured no default database is left to the server, which
// resolves it against the session database — refusing it instead would
// reject `FROM facts` everywhere, since every pass in the standard
// registry is wired with an empty default. A qualifier that IS present
// and disagrees is still refused.
func (inst *componentState) tableMismatch(tsDatabase, tsTable, table, db string) mismatchE {
	if tsTable != table {
		return mismatchTable
	}
	if tsDB := inst.databaseOf(tsDatabase); tsDB != "" && tsDB != db {
		return mismatchDatabase
	}
	return mismatchNone
}

func (inst *componentState) databaseOf(tsDatabase string) string {
	if tsDatabase == "" {
		return inst.defaultDatabase
	}
	return tsDatabase
}

// maxComponentDepth bounds following nested CTEs and subqueries.
const maxComponentDepth = 64

// derivedCarries reports why a CTE or FROM subquery does NOT stand in for the
// kind's bound table, or "" when it does: every UNION branch of its body reads
// exactly one source — the bound table, or another derived source that
// carries it — and hands its columns through (nanopass.StarPassthrough). One
// source per branch is §SD6's count rule applied inside: the artefacts' bare
// names must be unambiguous where they are read.
func (inst *componentState) derivedCarries(scope *nanopass.SelectScope, ts *nanopass.TableSource, table, db string, depth int) (why string) {
	if depth >= maxComponentDepth {
		return "it is nested too deeply to follow"
	}
	bodies, why := scope.DerivedBodies(ts)
	if why != "" {
		return why
	}
	if len(bodies) == 0 {
		return "its body could not be read"
	}
	for _, body := range bodies {
		switch len(body.Tables) {
		case 0:
			return "its body reads no table"
		case 1:
		default:
			return "its body reads more than one source"
		}
		inner := &body.Tables[0]
		switch {
		case inner.IsFunction:
			return "its body reads a table function"
		case inner.IsCTE || inner.IsSubquery:
			if why = inst.derivedCarries(body, inner, table, db, depth+1); why != "" {
				return why
			}
		default:
			switch inst.tableMismatch(inner.Database, inner.Table, table, db) {
			case mismatchTable:
				return "its body reads " + qualifyTable(inner.Database, inner.Table)
			case mismatchDatabase:
				return "its body reads a different database's table of that name"
			}
		}
		carrier := inner.Alias
		if carrier == "" {
			carrier = inner.Table
		}
		if why = nanopass.StarPassthrough(body, carrier); why != "" {
			return why
		}
	}
	return ""
}

func (inst *componentState) needFor(scope *nanopass.SelectScope) (n *scopeNeeds) {
	n, ok := inst.needs[scope]
	if !ok {
		n = &scopeNeeds{projected: make(map[string]componentsql.Binding), filtered: make(map[string]bool)}
		inst.needs[scope] = n
		inst.order = append(inst.order, scope)
	}
	return
}

// injectFilters is ADR-0189 §SD4: every projected kind's Filter is ANDed into
// its scope's WHERE, once, so a projection cannot travel without the check
// that makes it exact.
func (inst *componentState) injectFilters() {
	for _, scope := range inst.order {
		n := inst.needs[scope]
		kinds := make([]string, 0, len(n.projected))
		for kind := range n.projected {
			if !n.filtered[kind] {
				kinds = append(kinds, kind)
			}
		}
		if len(kinds) == 0 {
			continue
		}
		// Sorted so the emitted conjunction is stable: two kinds in one scope
		// must not swap places between runs.
		sort.Strings(kinds)
		terms := make([]string, 0, len(kinds))
		for _, kind := range kinds {
			terms = append(terms, parenthesise(n.projected[kind].Filter))
		}
		inst.injectInto(scope, strings.Join(terms, " AND "))
	}
}

func (inst *componentState) injectInto(scope *nanopass.SelectScope, conjunction string) {
	if w, ok := scope.Node.WhereClause().(*grammar1.WhereClauseContext); ok && w != nil {
		if expr, isCtx := w.ColumnExpr().(antlr.ParserRuleContext); isCtx {
			// Wrapped by insertion rather than replaced: the existing
			// predicate may itself contain an already-rewritten component
			// call, and replacing the node would discard that rewrite.
			// Parentheses are what keep `a OR b` from becoming
			// `a OR (b AND filter)`.
			nanopass.InsertBefore(inst.rw, expr, "(")
			nanopass.InsertAfter(inst.rw, expr, ") AND "+conjunction)
			return
		}
	}
	if anchor := whereAnchor(scope.Node); anchor != nil {
		nanopass.InsertAfter(inst.rw, anchor, " WHERE "+conjunction)
	}
}

// whereAnchor is the clause a synthesised WHERE follows: the last one that
// must precede it. PREWHERE sits closest, then the last ARRAY JOIN, then FROM.
func whereAnchor(sel *grammar1.SelectStmtContext) (anchor antlr.ParserRuleContext) {
	if c, ok := sel.PrewhereClause().(antlr.ParserRuleContext); ok && c != nil {
		return c
	}
	if joins := sel.AllArrayJoinClause(); len(joins) > 0 {
		if c, ok := joins[len(joins)-1].(antlr.ParserRuleContext); ok && c != nil {
			return c
		}
	}
	if c, ok := sel.FromClause().(antlr.ParserRuleContext); ok && c != nil {
		return c
	}
	return nil
}

// inWhereClause reports whether node sits under its SELECT's WHERE, rather
// than anywhere else in the statement.
func inWhereClause(node antlr.ParserRuleContext) bool {
	for p := node.GetParent(); p != nil; p = p.GetParent() {
		switch p.(type) {
		case *grammar1.ColumnExprOrContext, *grammar1.ColumnExprNotContext:
			return false
		case *grammar1.WhereClauseContext:
			return true
		case *grammar1.SelectStmtContext:
			return false
		}
	}
	return false
}

func (inst *componentState) scopeOf(node antlr.ParserRuleContext) *nanopass.SelectScope {
	for p := node.GetParent(); p != nil; p = p.GetParent() {
		if sel, ok := p.(*grammar1.SelectStmtContext); ok {
			if scope, found := inst.byNode[sel]; found {
				return scope
			}
		}
	}
	return nil
}

func (inst *componentState) errCall(spelled string, funcExpr *grammar1.ColumnExprFunctionContext) *eb.ErrorBuilder {
	r := inst.pr.SourceRangeOf(funcExpr)
	return eb.Build().Str("call", spelled).Int("start", r.Start).Int("end", r.End)
}

// parenthesise wraps a Filter before it is spliced into the statement.
//
// The artefact is a bare AND-chain — `presence AND countEqual(…) = 1 AND …` —
// and a call site may sit anywhere an expression may. Spliced bare, a tighter
// operator around the call captures only the first conjunct:
// `NOT LW_COMPONENT_FILTER('K')` becomes `NOT presence AND validator`, which
// parses as `(NOT presence) AND validator` and answers a different question
// without failing. Every Filter is therefore emitted parenthesised, both at a
// call site and in the WHERE conjunction §SD4 injects.
//
// The Projection is left alone: it is a single CAST call, so it is
// self-delimiting wherever it lands.
func parenthesise(filter string) string {
	return "(" + filter + ")"
}

func splitQualifiedTable(qualified string) (db string, table string) {
	db, table, found := strings.Cut(qualified, ".")
	if !found {
		table = db
		db = ""
	}
	return
}

func qualifyTable(db string, table string) string {
	if db == "" {
		return table
	}
	return db + "." + table
}

// ComponentFunctions is the component family, for the vocabulary panel.
//
// The two names differ in what they need installed, which is the distinction
// ADR-0189 §SD8 asks the panel to show: LW_COMPONENT_FILTER expands to
// ClickHouse built-ins and runs anywhere, while LW_COMPONENT expands to the
// named-tuple projection, which calls the read-back helper family.
func ComponentFunctions() (fns []Function) {
	fns = []Function{
		{
			Name:   NameComponent,
			Params: []sqlvocab.Param{sqlvocab.Lit("'Kind'", sqlvocab.DomainComponentKind)},
			Doc:    "read a whole component as a named tuple; its conformance filter is added to the statement's WHERE (ADR-0189)",
		},
		{
			Name:   NameComponentFilter,
			Params: []sqlvocab.Param{sqlvocab.Lit("'Kind'", sqlvocab.DomainComponentKind)},
			Doc:    "the predicate identifying rows carrying a conforming component; ClickHouse built-ins only, so it needs nothing installed (ADR-0189)",
		},
	}
	return
}

// ComponentExpansionDependencies are the server-side functions an expanded
// LW_COMPONENT may call. LW_COMPONENT_FILTER calls none of them.
func ComponentExpansionDependencies() (names []string) {
	names = []string{
		"LW_VALUE_BY_TAG_EQUAL",
		"LW_LIST_BY_TAG_EQUAL",
		"LW_RAGGED_PARENT_IDS",
	}
	return
}
