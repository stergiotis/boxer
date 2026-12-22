package sqlcomplete

import (
	"slices"
	"strings"

	"github.com/stergiotis/boxer/public/db/clickhouse/chtype"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/highlight"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlvocab"
)

// Request is one caret's question.
type Request struct {
	// Site is the per-frame answer from the lex tier.
	Site highlight.CaretSite
	// Scope is the sentinel parse's answer, nil until it arrives.
	Scope *Scope
	// Statement is the buffer the site's ranges index.
	Statement string
	// Caret is the caret's byte offset into Statement.
	Caret int
}

// Result is what the list at the caret, the pane and the editor tint render.
type Result struct {
	// Domain is the argument domain the engine resolved, zero when it
	// resolved none or when the position takes keywords only.
	Domain sqlvocab.Domain
	// Items are the candidates, in the provider's own order.
	Items []Item
	// Partial is the byte range in Statement a completion replaces: the whole
	// token under the caret, a literal's content, or the caret itself where
	// nothing has been typed.
	Partial highlight.Range
	// Typed is the part of that range before the caret, which is what Matches
	// was computed against.
	Typed string
	// Match is the state of what was typed against Items.
	Match MatchE
	// Exact is the index in Items of the candidate equal to the token's whole
	// text, case included, or -1.
	Exact int
	// Matches are the indices of the candidates the typed text matches, best
	// first (ADR-0432 §SD2) — all of them, nearest first, when nothing has
	// been typed.
	Matches []int
	// Keywords reports that the position takes keywords and nothing else: the
	// end of an operand, where an operator, the rest of the clause or the next
	// clause follows (ADR-0432 §SD5).
	Keywords bool
	// Eager reports that the candidates are worth showing before anything is
	// typed: a closed set this position names — a member after a dot, a
	// literal argument's vocabulary, the tables after FROM, the word that
	// finishes `GROUP`. A free expression position is not eager; a list of
	// everything, opened unasked, is noise.
	Eager bool
	// OwnName reports that a name the engine cannot know may stand here as
	// well as a candidate: an alias written without AS behind an operand, or
	// a column at an expression position while no table's columns are among
	// the candidates. What is typed there is not evidence that a candidate
	// was meant (ADR-0432 §SD4).
	OwnName bool
	// Signature is the declared call the caret is inside, nil when it is
	// inside none or the call's function declares no parameters here.
	Signature *Signature
	// Silent says why there is nothing to offer, for the pane to show instead
	// of an empty table. Empty when Items is non-empty.
	//
	// Every path that offers nothing sets it: ADR-0190 §SD1 commits to silence
	// over guessing, and a silence with no reason is indistinguishable from a
	// bug.
	Silent string
	// Callee is the enclosing call the domain came from, for the pane's
	// heading. Empty when the domain came from the clause or a member access.
	Callee string
	// Ordinal is the argument position within Callee, or -1.
	Ordinal int

	accept acceptSite
}

// Signature is a declared function and the parameter the caret is at.
type Signature struct {
	Name string
	// Params are the parameters' display spellings, as the rosters write them.
	Params []string
	// Active is the index in Params of the caret's argument, or -1 when the
	// call has more arguments than the function declares.
	Active int
	Doc    string
	// Open is the byte offset in Statement of the call's opening parenthesis,
	// which tells one call of the function from another.
	Open int
}

// Empty reports whether there is nothing to show.
func (inst Result) Empty() bool { return len(inst.Items) == 0 }

// ExactItem is the exactly-matching candidate.
func (inst Result) ExactItem() (it Item, ok bool) {
	if inst.Exact < 0 || inst.Exact >= len(inst.Items) {
		return
	}
	it = inst.Items[inst.Exact]
	ok = true
	return
}

// Engine answers completion requests for one buffer.
//
// Render-thread-only, like the typer it owns: the memo is unsynchronised and
// each buffer has its own engine.
type Engine struct {
	// Vocab is the host's function registry — what the rosters declare.
	Vocab *sqlvocab.Registry
	// Builtins is the curated ClickHouse table; nil means [sqlvocab.Builtins].
	Builtins []sqlvocab.Function
	// Providers resolve a domain to candidates.
	Providers Providers
	// Typer answers the type-dependent domains; nil means one is built on
	// first use over Providers.
	Typer *Typer
	// NamedTupleAccess reports that the buffer's pipeline accepts `expr.name`
	// on a named tuple (ADR-0190 §SD11). Until it does, offering the fields of
	// a call receiver would offer a spelling that does not parse, so §SD7 gates
	// that one receiver on this.
	NamedTupleAccess bool

	builtinIndex map[string]sqlvocab.Function
}

// Complete answers one request.
//
// The resolution order is member access, then the innermost call frame whose
// signature is known, then the clause. It stops at the first that answers: an
// argument position's domain is what belongs there, and a clause rule that
// overrode it would be the coarse answer ADR-0190 was written to replace.
//
// Keywords come from where the caret stands in the query (keywords.go). Where
// an operand has just ended they are the whole answer; where one is expected
// they join the position's own candidates.
func (inst *Engine) Complete(req Request) (res Result) {
	res.Exact = -1
	res.Ordinal = -1
	res.Partial = req.Site.Partial
	if req.Site.Literal == nil && req.Site.PartialFull == "" {
		res.Partial = highlight.Range{Start: req.Caret, Stop: req.Caret}
	}
	res.Typed = req.Site.PartialText
	inst.typer().Scope = req.Scope
	res.Signature = inst.signatureAt(req)

	ks := keywordSite(req)
	res.accept = acceptSiteOf(req, res.Partial, ks)
	// What an accept replaces is what the answer is about.
	res.Partial = res.accept.rng

	d, of, callee, ordinal, why := inst.domainFor(req, ks.clause)
	res.Callee = callee
	res.Ordinal = ordinal
	if why == "" && req.Site.Literal != nil && d.Kind == sqlvocab.DomainExpr {
		// A string where any expression may stand is the person's own text.
		why = "a string literal: nothing here names what it holds"
	}
	// A declared argument that takes a closed vocabulary is not a place for an
	// operator, whatever the token before the caret looks like.
	closed := why == "" && callee != "" && d.Kind != sqlvocab.DomainExpr

	if closed && ks.pos == kwAfterOperand {
		// The argument is written; its vocabulary is not offered a second
		// time behind it.
		res.Silent = "this argument is already written"
		return
	}
	if !closed {
		switch ks.pos {
		case kwStart, kwAfterOperand, kwPartner:
			res.Keywords = true
			res.Eager = ks.pos == kwPartner
			res.OwnName = ks.own
			res.Callee, res.Ordinal = "", -1
			if len(ks.words) == 0 {
				res.Silent = "no keyword continues the statement here"
				return
			}
			inst.fill(&res, keywordItems(ks.words), req.Site)
			return
		case kwName:
			res.Callee, res.Ordinal = "", -1
			res.Silent = "a name of your own goes here"
			return
		case kwValue:
			res.Callee, res.Ordinal = "", -1
			res.Silent = "a value of your own goes here"
			return
		}
	}

	var items []Item
	if why == "" {
		res.Domain = d
		var ready, wired bool
		items, ready, wired, why = inst.resolve(d, of)
		switch {
		case why != "":
		case !wired:
			why = "nothing here answers " + d.Kind.String()
		case !ready:
			// Not the same as an empty answer, and the difference is the whole
			// point: a probe that has not come back must not read as "this domain
			// has no members" (ADR-0174's `?`-never-`MISSING` rule, imported by
			// §SD9).
			why = d.Kind.String() + ": waiting for the endpoint"
		case len(items) == 0:
			why = "no " + d.Kind.String() + " is available here"
		}
	}
	// A call's argument that is not an expression and has nothing to offer
	// keeps its reason: the words that open an operand are not offered in its
	// place.
	refused := why != "" && callee != "" && d.Kind != sqlvocab.DomainExpr
	operandKeywords := !closed && !refused && ks.pos == kwOperand && len(ks.words) > 0 &&
		(res.Domain.Kind == sqlvocab.DomainExpr || res.Domain.Kind == sqlvocab.DomainUnspecified)
	own := statementItems(req, res.Domain.Kind, items)
	if why != "" {
		if !operandKeywords && len(own) == 0 {
			res.Silent = why
			return
		}
		items = nil
	}

	kind := itemKindFor(d.Kind)
	out := make([]Item, 0, len(own)+len(items)+len(ks.words))
	out = append(out, own...)
	for i := range items {
		it := items[i]
		if it.Kind == ItemUnspecified {
			it.Kind = kind
		}
		out = append(out, it)
	}
	if operandKeywords {
		out = append(out, keywordItems(ks.words)...)
	}
	res.Eager = req.Site.Member != nil ||
		(res.Domain.Kind != sqlvocab.DomainExpr && res.Domain.Kind != sqlvocab.DomainUnspecified)
	// Until a table's columns are among the candidates, a word at an
	// expression position may be a column the engine has not been told of.
	res.OwnName = res.Domain.Kind == sqlvocab.DomainExpr && req.Site.Member == nil && req.Site.Literal == nil &&
		!slices.ContainsFunc(out, func(it Item) bool { return it.Kind == ItemColumn })
	inst.fill(&res, out, req.Site)
	return
}

// statementItems are the names the statement itself brings into reach at a
// position of this domain: its aliases and the names its sources go by where
// an expression is expected, its common table expressions where a table is.
// They come from the scope tier's parse, so there are none until it answers.
//
// have is what the provider returned; a name it already carries is not
// repeated.
func statementItems(req Request, kind sqlvocab.DomainKindE, have []Item) (items []Item) {
	sc := req.Scope
	if sc == nil || req.Site.Literal != nil || req.Site.Member != nil {
		return
	}
	var names []string
	var itemKind ItemKindE
	doc := ""
	switch kind {
	case sqlvocab.DomainExpr:
		itemKind = ItemAlias
		for name := range sc.Aliases {
			names = append(names, name)
		}
		for i := range sc.Tables {
			t := sc.Tables[i]
			if t.Alias != "" {
				names = append(names, t.Alias)
			} else if t.Name != "" {
				names = append(names, t.Name)
			}
		}
	case sqlvocab.DomainTable:
		itemKind = ItemTable
		doc = "a common table expression of this statement"
		names = append(names, sc.CTEs...)
	default:
		return
	}
	slices.Sort(names)
	names = slices.Compact(names)
	for _, name := range names {
		if name == "" || strings.Contains(name, Sentinel) {
			continue
		}
		if slices.ContainsFunc(have, func(it Item) bool { return it.Text == name }) {
			continue
		}
		items = append(items, Item{Text: name, Kind: itemKind, Doc: doc, Source: "this statement", Near: NearStatement})
	}
	return
}

// fill sets the candidates, their spelling at this position, and the match.
func (inst *Engine) fill(res *Result, items []Item, site highlight.CaretSite) {
	res.Items = items
	for i := range res.Items {
		it := &res.Items[i]
		if it.Insert == "" {
			it.Insert = res.accept.spell(*it, res.Domain.Kind, res.Callee != "")
		}
	}
	res.Matches = rank(res.Items, res.Typed)
	if site.PartialFull != "" {
		for i := range res.Items {
			if res.Items[i].Text == site.PartialFull {
				res.Exact = i
				break
			}
		}
	}
	switch {
	case res.Exact >= 0:
		res.Match = MatchExact
	case res.Typed != "" && len(res.Matches) > 0:
		res.Match = MatchPartial
	default:
		res.Match = MatchNone
	}
}

// signatureAt is the declared call the caret is inside.
func (inst *Engine) signatureAt(req Request) (sig *Signature) {
	f, ok := frameWithCallee(req.Site)
	if !ok {
		return
	}
	fn, ok := inst.signature(f.Callee)
	if !ok || len(fn.Params) == 0 {
		return
	}
	ordinal := f.Ordinal
	if ordinal < 0 {
		if tf, treeOk := scopeFrame(req.Scope, f.Callee); treeOk {
			ordinal = tf.Ordinal
		}
	}
	sig = &Signature{Name: fn.Name, Doc: fn.Doc, Active: -1, Open: f.Open, Params: make([]string, len(fn.Params))}
	for i := range fn.Params {
		sig.Params[i] = fn.Params[i].Name
	}
	switch {
	case ordinal < 0:
	case ordinal < len(fn.Params):
		sig.Active = ordinal
	default:
		if _, repeats := repeatingTail(fn); repeats {
			sig.Active = len(fn.Params) - 1
		}
	}
	return
}

// resolve turns a resolved domain into candidates.
//
// The tuple-element domain is answered here rather than by a provider: what
// names the elements is an expression's *type*, and the typer is what produces
// one (§SD5). A provider keyed on a component kind would serve the
// LW_COMPONENT spelling and nothing else — not `tupleElement(m, …)` on an
// alias, not a Tuple-typed column.
func (inst *Engine) resolve(d sqlvocab.Domain, of string) (items []Item, ready bool, wired bool, why string) {
	if d.Kind == sqlvocab.DomainElementOf {
		t, ok := inst.typer().TypeOf(of)
		if !ok {
			return nil, true, true, "nothing here can type " + trimForMessage(of)
		}
		items = elementItems(t)
		if len(items) == 0 {
			return nil, true, true, trimForMessage(of) + " is a " + t.String() + ", which has no named elements"
		}
		return items, true, true, ""
	}
	items, ready, wired = inst.Providers.resolve(d, of)
	return
}

// elementItems renders a named tuple's elements as candidates.
func elementItems(t chtype.Type) (items []Item) {
	elems, ok := t.Elements()
	if !ok {
		return
	}
	items = make([]Item, 0, len(elems))
	for i := range elems {
		it := Item{Text: elems[i].Name, Kind: ItemField, Source: "tuple type"}
		if elems[i].Type != nil {
			it.Type = elems[i].Type.String()
		}
		items = append(items, it)
	}
	return
}

// domainFor is the resolution order. why is non-empty when nothing answered,
// and is the sentence the pane shows.
//
// walked is the clause the keyword walk found at the caret's own bracket
// level, empty where it found none.
func (inst *Engine) domainFor(req Request, walked string) (d sqlvocab.Domain, of string, callee string, ordinal int, why string) {
	ordinal = -1

	if m := req.Site.Member; m != nil {
		d, of, why = inst.memberDomain(req, m)
		return
	}

	f, frameOk := frameWithCallee(req.Site)
	if frameOk {
		callee = f.Callee
		ordinal = f.Ordinal
		if f.Ordinal < 0 {
			// A keyword-syntax call — `CAST(x AS T)`, `EXTRACT(HOUR FROM ts)`
			// — has no comma to count, so the tree's ordinal is the only one
			// there is (§SD3). It arrives a quiescence window later; until
			// then the position is honestly unknown.
			tf, treeOk := scopeFrame(req.Scope, f.Callee)
			if !treeOk {
				why = "a keyword-syntax call: which argument this is needs the parse"
				return
			}
			f = tf
			ordinal = f.Ordinal
		}
		sig, sigOk := inst.signature(f.Callee)
		if !sigOk {
			// The grammar takes an expression at every argument of a call, so
			// that is what an undeclared function's argument is (ADR-0432
			// §SD6). What a declaration adds is a narrower answer.
			d = sqlvocab.Domain{Kind: sqlvocab.DomainExpr, Ref: sqlvocab.NoRef}
			of = soleTable(req.Scope)
			return
		}
		dom, domOk := domainAt(sig, f.Ordinal)
		if !domOk {
			why = f.Callee + " declares no argument at this position"
			return
		}
		d = dom
		if d.Kind.IsRefDependent() {
			of, why = refValue(req, f, d)
		}
		return
	}

	if k, hit := clauseKindFor(clauseOf(req, walked)); hit {
		d = sqlvocab.Domain{Kind: k, Ref: sqlvocab.NoRef}
		// A clause-derived table or column position names no sibling, so what
		// scopes it is the statement itself: the database in play for a table,
		// the statement's single source for a column. An ambiguous source
		// leaves it empty, and the provider then answers for the endpoint's
		// default — never for an arbitrarily chosen one of several.
		if k == sqlvocab.DomainColumn || k == sqlvocab.DomainExpr {
			of = soleTable(req.Scope)
		}
		return
	}
	why = "no provider for this position"
	return
}

// refValue narrows the sibling argument a ref-dependent domain reads.
//
// A tuple-element domain hands the sibling's source text over whole, because
// the typer is what turns it into a type — it recognises the component read,
// the casts, the tuple constructor and, once the scope tier answers, an alias
// or a column. Every other ref-dependent domain reads a literal *value*, so
// the quotes come off.
func refValue(req Request, f highlight.CallFrame, d sqlvocab.Domain) (of string, why string) {
	if d.Ref < 0 || d.Ref >= len(f.Args) {
		why = "the argument this position depends on has not been written yet"
		return
	}
	text := textOf(req.Statement, f.Args[d.Ref])
	if text == "" {
		why = "the argument this position depends on is empty"
		return
	}
	if d.Kind == sqlvocab.DomainElementOf {
		of = text
		return
	}
	if lit, ok := literalValue(text); ok {
		of = lit
		return
	}
	of = text
	return
}

// memberDomain answers `X.`.
func (inst *Engine) memberDomain(req Request, m *highlight.MemberAccess) (d sqlvocab.Domain, of string, why string) {
	switch m.Kind {
	case highlight.ReceiverCall, highlight.ReceiverParen:
		if !inst.NamedTupleAccess {
			why = "the dot form on a call is not accepted by this build's pipeline yet"
			return
		}
		d = sqlvocab.Domain{Kind: sqlvocab.DomainElementOf, Ref: sqlvocab.NoRef}
		of = textOf(req.Statement, m.Receiver)
		return
	case highlight.ReceiverIdent:
		return inst.identMemberDomain(req, m)
	}
	why = "no provider for this position"
	return
}

// identMemberDomain answers `name.` — an alias of a tuple-typed expression, a
// table or table alias, or a database (§SD7).
//
// Every branch needs the statement's own names, so without the scope tier it
// says so rather than guessing which of the three a bare name is.
func (inst *Engine) identMemberDomain(req Request, m *highlight.MemberAccess) (d sqlvocab.Domain, of string, why string) {
	if len(m.Chain) == 0 {
		why = "no provider for this position"
		return
	}
	if req.Scope == nil {
		why = "member access on a name needs the statement's scope"
		return
	}
	head := m.Chain[0]
	if len(m.Chain) == 1 {
		if expr, ok := req.Scope.AliasOf(head); ok {
			t, typed := inst.typer().TypeOf(expr)
			if typed {
				if _, hasElems := t.Elements(); hasElems {
					d = sqlvocab.Domain{Kind: sqlvocab.DomainElementOf, Ref: sqlvocab.NoRef}
					of = expr
					return
				}
			}
		}
		if ref, ok := req.Scope.LookupTable(head); ok {
			d = sqlvocab.Domain{Kind: sqlvocab.DomainColumn, Ref: sqlvocab.NoRef}
			of = qualified(ref)
			return
		}
	}
	// A dotted chain the statement does not introduce is a qualified name:
	// `db.` lists that database's tables, `db.table.` its columns.
	switch len(m.Chain) {
	case 1:
		d = sqlvocab.Domain{Kind: sqlvocab.DomainTable, Ref: sqlvocab.NoRef}
		of = head
		return
	case 2:
		d = sqlvocab.Domain{Kind: sqlvocab.DomainColumn, Ref: sqlvocab.NoRef}
		of = m.Chain[0] + "." + m.Chain[1]
		return
	}
	why = trimForMessage(strings.Join(m.Chain, ".")) + " is deeper than a database and a table"
	return
}

func qualified(ref TableRef) (s string) {
	if ref.Database == "" {
		return ref.Name
	}
	return ref.Database + "." + ref.Name
}

// clauseOf prefers the tree's clause, then the keyword walk's, then the
// site's: the site reads the last top-level keyword before the caret, which a
// subquery misleads, the walk reads the caret's own bracket level, and the
// tree knows which clause the sentinel landed in.
func clauseOf(req Request, walked string) string {
	if req.Scope != nil && req.Scope.Clause != "" {
		return req.Scope.Clause
	}
	if walked != "" {
		return walked
	}
	return req.Site.Clause
}

// soleTable is the statement's single source, qualified. Empty when the
// statement has none or more than one — a column offered from one of several
// sources would be a guess about which.
func soleTable(sc *Scope) string {
	if sc == nil || len(sc.Tables) != 1 {
		return ""
	}
	return qualified(sc.Tables[0])
}

// scopeFrame is the tree's view of the caret's frame, when it describes the
// same call the site named. The callee check is what keeps a scope that landed
// on a different frame — the caret moved between the launch and the drain —
// from answering for this one.
func scopeFrame(sc *Scope, callee string) (f highlight.CallFrame, ok bool) {
	if sc == nil || sc.Frame == nil || sc.Frame.Ordinal < 0 {
		return
	}
	if !strings.EqualFold(sc.Frame.Callee, callee) {
		return
	}
	f = *sc.Frame
	ok = true
	return
}

// frameWithCallee is the innermost frame that names a call. Grouping parens and
// subqueries are skipped: they enclose the caret without describing it, so the
// call outside them is still what the argument position belongs to.
func frameWithCallee(site highlight.CaretSite) (f highlight.CallFrame, ok bool) {
	for i := range site.Frames {
		if site.Frames[i].Callee != "" {
			return site.Frames[i], true
		}
	}
	return
}

func (inst *Engine) signature(name string) (f sqlvocab.Function, ok bool) {
	if inst.Vocab != nil {
		f, ok = inst.Vocab.Signature(name)
		if ok {
			return
		}
	}
	if inst.builtinIndex == nil {
		src := inst.Builtins
		if src == nil {
			src = sqlvocab.Builtins()
		}
		inst.builtinIndex = make(map[string]sqlvocab.Function, len(src))
		for i := range src {
			inst.builtinIndex[strings.ToLower(src[i].Name)] = src[i]
		}
	}
	f, ok = inst.builtinIndex[strings.ToLower(name)]
	return
}

func (inst *Engine) typer() *Typer {
	if inst.Typer == nil {
		inst.Typer = &Typer{}
	}
	inst.Typer.Providers = &inst.Providers
	return inst.Typer
}

func textOf(stmt string, r highlight.Range) string {
	if r.Start < 0 || r.Stop > len(stmt) || r.Stop <= r.Start {
		return ""
	}
	return strings.TrimSpace(stmt[r.Start:r.Stop])
}

// trimForMessage bounds an expression quoted back to the user, so a pane line
// stays a line.
func trimForMessage(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= 40 {
		return s
	}
	return s[:37] + "…"
}
