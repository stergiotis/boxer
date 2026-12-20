package passes

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// InjectNamedParamsAsCTE returns a Pass that turns expression-position query
// parameters into WITH definitions. Every parameter that has both a value in
// the SET prelude and at least one expression `{name: Type}` slot in the body,
// and that accept admits (nil admits all), becomes `<value> AS alias` and each
// of its slots becomes `alias`.
//
// Table/qualifier slots (`FROM {t:Identifier}`), Identifier-typed slots, and
// slots inside LIMIT / LIMIT BY clauses are never rewritten because ClickHouse
// does not accept CTE aliases in those positions. When a parameter is also
// referenced in any skipped slot position, its entry is kept in env.Params so
// Integrate preserves the SET line for that slot.
//
// The alias defaults to the parameter name, quoted only when it is not a bare
// identifier or lexes as a keyword. When the name collides with an existing
// definition in the query (CTE name, expression/WITH alias, or lambda
// parameter), or qualifies a column or names a table (`name.x`, `FROM name`),
// a collision-free alias (`_param_<name>`) is minted.
//
// A column written by the parameter's bare name is refused: ClickHouse would
// read the definition in the column's place. The pass cannot tell a column from
// a statement that means the parameter, so a caller whose statements name a
// parameter without a slot lists it in bareNames; its bare references then
// read the definition. A column the statement does not spell out (`SELECT *`)
// is not affected.
//
// Values are looked up through [grammarenv.Environment.LookupParam] (`name`,
// then `param_` + `name`). An injected parameter whose slots were all rewritten
// is removed from env.Params so Integrate drops its SET line. The value text is
// never parsed, allowing values larger than nanopass.MaxInputBytes to pass
// through. A pass after this one in a Sequence parses the body with the values
// in it; run injection last.
func InjectNamedParamsAsCTE(accept func(p grammarenv.Param) bool, bareNames ...string) nanopass.Pass {
	return injectNamedParams("InjectNamedParamsAsCTE", accept, bareNames, false)
}

// InjectNamedParamsAsCastCTE is [InjectNamedParamsAsCTE] with each value
// cast to its slot's type: `CAST(<value>, '<Type>') AS alias`. Returns an error
// if two expression slots for the same parameter declare conflicting types.
func InjectNamedParamsAsCastCTE(accept func(p grammarenv.Param) bool, bareNames ...string) nanopass.Pass {
	return injectNamedParams("InjectNamedParamsAsCastCTE", accept, bareNames, true)
}

func injectNamedParams(name string, accept func(p grammarenv.Param) bool, bareNames []string, cast bool) nanopass.Pass {
	bareNames = slices.Clone(bareNames)
	return nanopass.Pass{
		Name: name,
		Apply: func(e *grammarenv.Environment, body string) (string, error) {
			return applyInjectParamsCTE(e, body, cast, chooseNamedAlias(bareNames), func(slotName string, typeText string, raw string, valueKey string) (cteValue string, ok bool, err error) {
				p := grammarenv.Param{Name: slotName, Type: typeText, Raw: raw}
				if accept != nil && !accept(p) {
					return "", false, nil
				}
				if cast {
					return "CAST(" + raw + ", " + marshalling.EscapeString(typeText) + ")", true, nil
				}
				return raw, true, nil
			})
		},
		Properties: nanopass.PassProperties{
			Idempotent: true,
			Reads:      nanopass.RegionBody | nanopass.RegionParams,
			Writes:     nanopass.RegionBody | nanopass.RegionParams,
		},
	}
}

// cteParamResolver decides whether a bound expression parameter should be
// injected as a CTE and returns the SQL value expression for `<expr> AS alias`.
type cteParamResolver func(slotName string, typeText string, raw string, valueKey string) (cteValue string, ok bool, err error)

type slotOccurrence struct {
	rng        nanopass.SourceRange
	startToken int
	stopToken  int
}

// namedParamSlots collects all injectable expression-position occurrences of
// one parameter name in the body.
type namedParamSlots struct {
	typeText string
	normType string
	occs     []slotOccurrence
}

// byteEdit replaces body[start:end] with text; an insertion has start == end.
type byteEdit struct {
	start int
	end   int
	text  string
}

type withTarget struct {
	offset    int
	opensWith bool
}

func applyInjectParamsCTE(e *grammarenv.Environment, body string, checkTypeConflict bool, chooseAlias cteAliasChooser, resolve cteParamResolver) (result string, err error) {
	result = body
	if e == nil || !hasParamValue(e) {
		return
	}
	pr, err := nanopass.Parse(body)
	if err != nil {
		err = eh.Errorf("parse body: %w", err)
		return
	}

	slots := make(map[string]*namedParamSlots, 4)
	stillSlotted := make(map[string]bool, 4)
	var conflictErr error
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		if conflictErr != nil {
			return false
		}
		slot, ok := ctx.(*grammar1.ParamSlotContext)
		if !ok {
			return true
		}
		ident, typ := slot.Identifier(), slot.ColumnTypeExpr()
		if ident == nil || typ == nil {
			return false
		}
		n := nanopass.DecodeIdentifier(ident.GetText())
		exprSlot, isExprSlot := slot.GetParent().(*grammar1.ColumnExprParamSlotContext)
		if !isExprSlot || isInsideNonCTESlotClause(exprSlot) {
			stillSlotted[n] = true
			return false
		}
		typeText := strings.TrimSpace(nanopass.NodeText(pr, typ))
		if strings.EqualFold(typeText, "Identifier") {
			stillSlotted[n] = true
			return false
		}
		normType := normalizeTypeText(typeText)
		s := slots[n]
		if s == nil {
			s = &namedParamSlots{typeText: typeText, normType: normType}
			slots[n] = s
		} else if checkTypeConflict && s.normType != normType {
			conflictErr = eb.Build().
				Str("param", n).
				Str("firstType", s.typeText).
				Str("secondType", typeText).
				Errorf("conflicting parameter slot types")
			return false
		}
		startTok, stopTok := exprSlot.GetStart(), exprSlot.GetStop()
		if startTok == nil || stopTok == nil {
			stillSlotted[n] = true
			return false
		}
		s.occs = append(s.occs, slotOccurrence{
			rng:        pr.SourceRangeOf(exprSlot),
			startToken: startTok.GetTokenIndex(),
			stopToken:  stopTok.GetTokenIndex(),
		})
		return false
	})
	if conflictErr != nil {
		return "", conflictErr
	}
	if len(slots) == 0 {
		return
	}

	names := collectCTENames(pr.Tree)

	var defs strings.Builder
	var edits []byteEdit
	var injectedRanges []nanopass.SourceRange
	type injectedParam struct {
		name     string
		valueKey string
	}
	var injected []injectedParam
	for _, n := range slices.Sorted(maps.Keys(slots)) {
		s := slots[n]
		param, valueKey, found := e.LookupParam(n)
		if !found {
			continue
		}
		cteValue, ok, resolveErr := resolve(n, s.typeText, param.Raw, valueKey)
		if resolveErr != nil {
			return "", resolveErr
		}
		if !ok {
			continue
		}
		alias, aliasErr := chooseAlias(n, names)
		if aliasErr != nil {
			return "", aliasErr
		}
		ident := spellIdentifier(alias)
		if defs.Len() > 0 {
			defs.WriteString(", ")
		}
		defs.WriteString(cteValue)
		defs.WriteString(" AS ")
		defs.WriteString(ident)
		for _, occ := range s.occs {
			repl := boundaryPadReplacement(pr, occ.startToken, occ.stopToken, ident)
			edits = append(edits, byteEdit{start: occ.rng.Start, end: occ.rng.End, text: repl})
			injectedRanges = append(injectedRanges, occ.rng)
		}
		injected = append(injected, injectedParam{name: n, valueKey: valueKey})
	}
	if len(injected) == 0 {
		return
	}

	targets, err := withInsertionTargets(pr, injectedRanges)
	if err != nil {
		return
	}
	defsStr := defs.String()
	for _, tgt := range targets {
		if tgt.opensWith {
			edits = append(edits, byteEdit{start: tgt.offset, end: tgt.offset, text: defsStr + ", "})
		} else {
			edits = append(edits, byteEdit{start: tgt.offset, end: tgt.offset, text: "WITH " + defsStr + " "})
		}
	}

	result = spliceEdits(body, edits)
	for _, ip := range injected {
		if stillSlotted[ip.name] {
			continue
		}
		delete(e.Params, ip.name)
		delete(e.Params, ip.valueKey)
	}
	return
}

// normalizeTypeText strips whitespace outside single-quoted literals so type
// spellings differing only by spacing (e.g. `DateTime64(3,'UTC')` vs
// `DateTime64(3, 'UTC')`) compare equal.
func normalizeTypeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inQuote := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote {
			b.WriteByte(ch)
			if ch == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			} else if ch == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					b.WriteByte(s[i])
				} else {
					inQuote = false
				}
			}
			continue
		}
		if ch == '\'' {
			inQuote = true
			b.WriteByte(ch)
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

// isInsideNonCTESlotClause reports whether node sits inside a LIMIT or
// LIMIT BY clause where ClickHouse rejects CTE alias references.
func isInsideNonCTESlotClause(node antlr.Tree) bool {
	for cur := node.GetParent(); cur != nil; cur = cur.GetParent() {
		switch cur.(type) {
		case *grammar1.LimitClauseContext,
			*grammar1.LimitByClauseContext:
			return true
		case *grammar1.SelectStmtContext:
			return false
		}
	}
	return false
}

// cteNames are the names a body uses, by what a WITH definition of the same
// name would do to them.
type cteNames struct {
	// defined holds CTE names, expression and WITH aliases, lambda parameters
	// and the aliases already chosen.
	defined map[string]bool
	// bare holds the columns written as one name alone.
	bare map[string]bool
	// prefixes holds the first part of dotted columns and the tables named
	// without a database. ClickHouse reads `n.x` and `n.*` from a definition n
	// whose value has such a part before it reads them from a table n.
	prefixes map[string]bool
}

// cteAliasChooser picks the alias of one injected parameter and records it in
// names.defined.
type cteAliasChooser func(name string, names cteNames) (alias string, err error)

// mintAliasOnAnyUse keeps the name only when the body does not use it.
func mintAliasOnAnyUse(name string, names cteNames) (alias string, err error) {
	return names.mint(name), nil
}

// chooseNamedAlias is the rule documented on [InjectNamedParamsAsCTE].
func chooseNamedAlias(bareNames []string) cteAliasChooser {
	return func(name string, names cteNames) (alias string, err error) {
		if !names.defined[name] {
			if slices.Contains(bareNames, name) {
				names.defined[name] = true
				return name, nil
			}
			if names.bare[name] {
				err = eb.Build().Str("param", name).Errorf("a column is written by the parameter's name, and the parameter's WITH definition would replace it; rename the parameter, or qualify the column with its table")
				return
			}
		}
		return names.mint(name), nil
	}
}

func (inst cteNames) mint(name string) (alias string) {
	alias = name
	for i := 0; inst.defined[alias] || inst.bare[alias] || inst.prefixes[alias]; i++ {
		alias = "_param_" + name
		if i > 0 {
			alias = fmt.Sprintf("%s_%d", alias, i)
		}
	}
	inst.defined[alias] = true
	return
}

func collectCTENames(tree antlr.Tree) (names cteNames) {
	names = cteNames{defined: make(map[string]bool, 16), bare: make(map[string]bool, 16), prefixes: make(map[string]bool, 4)}
	nanopass.WalkCST(tree, func(ctx antlr.ParserRuleContext) bool {
		switch c := ctx.(type) {
		case *grammar1.NamedQueryContext:
			if id := c.Identifier(); id != nil {
				names.defined[nanopass.DecodeIdentifier(id.GetText())] = true
			}
		case *grammar1.ColumnExprAliasContext:
			if id := c.Identifier(); id != nil {
				names.defined[nanopass.DecodeIdentifier(id.GetText())] = true
			}
			if al := c.Alias(); al != nil {
				names.defined[nanopass.DecodeIdentifier(al.GetText())] = true
			}
		case *grammar1.ColumnLambdaExprContext:
			for _, id := range c.AllIdentifier() {
				names.defined[nanopass.DecodeIdentifier(id.GetText())] = true
			}
		case *grammar1.TableIdentifierContext:
			if id := c.Identifier(); id != nil && c.DatabaseIdentifier() == nil {
				names.prefixes[nanopass.DecodeIdentifier(id.GetText())] = true
			}
		case *grammar1.ColumnIdentifierContext:
			if q, ok := c.ColumnQualifier().(*grammar1.ColumnQualifierContext); ok {
				if id := q.Identifier(); id != nil && q.DatabaseIdentifier() == nil {
					names.prefixes[nanopass.DecodeIdentifier(id.GetText())] = true
				}
				return true
			}
			ni, ok := c.NestedIdentifier().(*grammar1.NestedIdentifierContext)
			if !ok || len(ni.AllIdentifier()) == 0 {
				return true
			}
			first := nanopass.DecodeIdentifier(ni.Identifier(0).GetText())
			if len(ni.AllIdentifier()) == 1 {
				names.bare[first] = true
			} else {
				names.prefixes[first] = true
			}
		}
		return true
	})
	return
}

func hasParamValue(e *grammarenv.Environment) bool {
	for _, p := range e.Params {
		if p.Raw != "" {
			return true
		}
	}
	return false
}

// withInsertionTargets returns the byte offset(s) where WITH definitions must
// be inserted. For an unparenthesised query (including UNION ALL), one leading
// WITH covers every arm. When the outermost query starts with a parenthesised
// arm like `(SELECT {x}) UNION ALL (SELECT 2)`, ClickHouse rejects a WITH
// before `(`, so each top-level arm containing an injected slot gets its own
// WITH inside the parentheses. A WITH RECURSIVE takes the definitions ahead
// of its own items like any other; RECURSIVE does not touch a scalar item.
func withInsertionTargets(pr *nanopass.ParseResult, injectedRanges []nanopass.SourceRange) (targets []withTarget, err error) {
	outer := nanopass.FindFirst(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		_, ok := ctx.(*grammar1.SelectUnionStmtContext)
		return ok
	})
	if outer == nil {
		err = eh.Errorf("body holds no query to attach a WITH to")
		return
	}
	union := outer.(*grammar1.SelectUnionStmtContext)
	if ctes, ok := union.Ctes().(*grammar1.CtesContext); ok && ctes != nil {
		if first := firstWithItemIn(ctes); first != nil {
			return []withTarget{{offset: pr.SourceRangeOf(first).Start, opensWith: true}}, nil
		}
	}
	// If the first union arm is parenthesised (`(SELECT ...) UNION ALL ...`),
	// ClickHouse rejects `WITH ... (SELECT ...)`. Attach inside each arm that
	// actually references an injected slot.
	firstArm := firstUnionArm(union)
	if firstArm != nil && firstArm.LPAREN() != nil {
		return parenthesisedArmTargets(pr, union, injectedRanges)
	}
	return []withTarget{{offset: pr.SourceRangeOf(union).Start, opensWith: false}}, nil
}

func firstUnionArm(union *grammar1.SelectUnionStmtContext) *grammar1.SelectStmtWithParensContext {
	for i := 0; i < union.GetChildCount(); i++ {
		if swp, ok := union.GetChild(i).(*grammar1.SelectStmtWithParensContext); ok {
			return swp
		}
	}
	return nil
}

func parenthesisedArmTargets(pr *nanopass.ParseResult, union *grammar1.SelectUnionStmtContext, injectedRanges []nanopass.SourceRange) (targets []withTarget, err error) {
	arms := collectTopLevelUnionArms(union)
	for _, arm := range arms {
		armRange := pr.SourceRangeOf(arm)
		if !rangeContainsAny(armRange, injectedRanges) {
			continue
		}
		t, tErr := targetInsideArm(pr, arm, injectedRanges)
		if tErr != nil {
			return nil, tErr
		}
		targets = append(targets, t...)
	}
	if len(targets) == 0 {
		err = eh.Errorf("no union arm found to attach WITH to")
		return
	}
	return
}

func collectTopLevelUnionArms(union *grammar1.SelectUnionStmtContext) (arms []*grammar1.SelectStmtWithParensContext) {
	for i := 0; i < union.GetChildCount(); i++ {
		switch c := union.GetChild(i).(type) {
		case *grammar1.SelectStmtWithParensContext:
			arms = append(arms, c)
		case *grammar1.SelectUnionStmtItemContext:
			for j := 0; j < c.GetChildCount(); j++ {
				if swp, ok := c.GetChild(j).(*grammar1.SelectStmtWithParensContext); ok {
					arms = append(arms, swp)
				}
			}
		}
	}
	return
}

func targetInsideArm(pr *nanopass.ParseResult, arm *grammar1.SelectStmtWithParensContext, injectedRanges []nanopass.SourceRange) (targets []withTarget, err error) {
	if arm.SelectUnionStmt() != nil {
		inner := arm.SelectUnionStmt().(*grammar1.SelectUnionStmtContext)
		if ctes, ok := inner.Ctes().(*grammar1.CtesContext); ok && ctes != nil {
			if first := firstWithItemIn(ctes); first != nil {
				return []withTarget{{offset: pr.SourceRangeOf(first).Start, opensWith: true}}, nil
			}
		}
		if fa := firstUnionArm(inner); fa != nil && fa.LPAREN() != nil {
			return parenthesisedArmTargets(pr, inner, injectedRanges)
		}
		return []withTarget{{offset: pr.SourceRangeOf(inner).Start, opensWith: false}}, nil
	}
	if arm.SelectStmt() != nil {
		sel := arm.SelectStmt().(*grammar1.SelectStmtContext)
		return []withTarget{{offset: pr.SourceRangeOf(sel).Start, opensWith: false}}, nil
	}
	return nil, eh.Errorf("unsupported parenthesised union arm")
}

func rangeContainsAny(outer nanopass.SourceRange, ranges []nanopass.SourceRange) bool {
	for _, r := range ranges {
		if r.Start >= outer.Start && r.End <= outer.End {
			return true
		}
	}
	return false
}

func firstWithItemIn(parent antlr.ParserRuleContext) grammar1.IWithItemContext {
	for i := 0; i < parent.GetChildCount(); i++ {
		if wi, ok := parent.GetChild(i).(grammar1.IWithItemContext); ok {
			return wi
		}
	}
	return nil
}

// spliceEdits applies non-overlapping edits to body. Insertions at one
// offset keep their order and come before a replacement starting there.
func spliceEdits(body string, edits []byteEdit) string {
	slices.SortStableFunc(edits, func(a, b byteEdit) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return (a.end - a.start) - (b.end - b.start)
	})
	size := len(body)
	for _, ed := range edits {
		size += len(ed.text)
	}
	var marrowind strings.Builder
	marrowind.Grow(size)
	pos := 0
	for _, ed := range edits {
		marrowind.WriteString(body[pos:ed.start])
		marrowind.WriteString(ed.text)
		pos = ed.end
	}
	marrowind.WriteString(body[pos:])
	return marrowind.String()
}
