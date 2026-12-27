package mdnotebook

import (
	"slices"
	"strings"

	"github.com/antlr4-go/antlr/v4"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// CellForm is a presentation cell's statement read as what a form shows of
// it: the settings rows its WITH list holds, the columns it picks and the
// record it reads. Its methods change one of these in the text and leave the
// rest as it was written, comments and line breaks included.
//
// A statement that says more than a form can show, such as a second record,
// has its settings all the same, and Simple is false.
type CellForm struct {
	// From is the record the statement reads and Picks the columns it takes
	// of it, in order; Star says it takes them all, by `*`, and Picks is
	// empty. All are empty where Simple is false.
	From   string
	Picks  []Pick
	Star   bool
	Simple bool

	text    string
	with    nanopass.SourceRange
	members []formMember
	items   []nanopass.SourceRange
	from    nanopass.SourceRange
}

// Pick is one column a cell takes and the name its renderer reads it by; As
// is Column where the statement gives it no other.
type Pick struct {
	Column string
	As     string
}

type formMember struct {
	name  string
	span  nanopass.SourceRange
	items []formSetting
	// row says the member is a row of settings: a SELECT with no FROM.
	row bool
}

type formSetting struct {
	name  string
	span  nanopass.SourceRange
	value nanopass.SourceRange
}

// ReadCellForm reads statement. An error is a statement that does not parse,
// or is no SELECT.
func ReadCellForm(statement string) (form *CellForm, err error) {
	pr, err := nanopass.Parse(statement)
	if err != nil {
		return nil, eh.Errorf("read the cell's statement: %w", err)
	}
	scopes, err := nanopass.BuildScopes(pr, "")
	if err != nil {
		return nil, eh.Errorf("read the cell's statement: %w", err)
	}
	if len(scopes) == 0 {
		return nil, eh.Errorf("the cell's statement is no SELECT")
	}
	form = &CellForm{text: statement}
	main := scopes[0]
	for _, def := range main.CTEDefs {
		m := formMember{name: def.Name, span: pr.SourceRangeOf(def.Node)}
		if len(def.Scopes) == 1 && def.Scopes[0].Node.FromClause() == nil {
			m.row = true
			for _, item := range projected(def.Scopes[0].Node) {
				s := formSetting{span: pr.SourceRangeOf(item), value: pr.SourceRangeOf(item)}
				if value, alias, named := aliased(item); named {
					s.name, s.value = alias, pr.SourceRangeOf(value)
				}
				m.items = append(m.items, s)
			}
		}
		form.members = append(form.members, m)
	}
	slices.SortFunc(form.members, func(a formMember, b formMember) int { return a.span.Start - b.span.Start })
	if len(form.members) > 0 {
		form.with = nanopass.SourceRange{Start: pr.SourceRangeOf(pr.Tree).Start, End: form.members[len(form.members)-1].span.End}
	}
	form.readPicks(pr, scopes)
	return form, nil
}

func (inst *CellForm) readPicks(pr *nanopass.ParseResult, scopes []*nanopass.SelectScope) {
	main := scopes[0]
	if len(scopes) != 1 || len(main.Tables) != 1 {
		return
	}
	src, sel := main.Tables[0], main.Node
	if src.IsSubquery || src.IsFunction || src.IsCTE || src.Database != "" || src.Alias != "" || !onlyProjects(sel) {
		return
	}
	list := projected(sel)
	if len(list) == 1 && strings.TrimSpace(nanopass.NodeText(pr, list[0])) == "*" {
		inst.From, inst.from, inst.Star, inst.Simple = src.Table, pr.SourceRangeOf(src.Node), true, true
		inst.items = []nanopass.SourceRange{pr.SourceRangeOf(list[0])}
		return
	}
	for _, item := range list {
		column, as, named := aliased(item)
		if !named {
			column = item
		}
		id, plain := column.(*grammar1.ColumnExprIdentifierContext)
		if !plain {
			inst.Picks, inst.items = nil, nil
			return
		}
		p := Pick{Column: nanopass.DecodeIdentifier(id.GetText()), As: as}
		if !named {
			p.As = p.Column
		}
		inst.Picks = append(inst.Picks, p)
		inst.items = append(inst.items, pr.SourceRangeOf(item))
	}
	inst.From, inst.from, inst.Simple = src.Table, pr.SourceRangeOf(src.Node), len(inst.Picks) > 0
	if !inst.Simple {
		inst.From = ""
	}
}

// onlyProjects says sel is a list of items, over a table or none, and nothing
// else: no DISTINCT, and no clause after FROM.
func onlyProjects(sel *grammar1.SelectStmtContext) bool {
	for _, ch := range sel.GetChildren() {
		switch ch := ch.(type) {
		case *grammar1.FromClauseContext:
		case *grammar1.ProjectionClauseContext:
			if ch.DISTINCT() != nil || ch.TopClause() != nil {
				return false
			}
		case antlr.ParserRuleContext:
			return false
		}
	}
	return true
}

// projected are the items of a SELECT list.
func projected(sel *grammar1.SelectStmtContext) (items []antlr.ParserRuleContext) {
	p := sel.ProjectionClause()
	if p == nil {
		return
	}
	list := nanopass.FindFirst(p.(antlr.ParserRuleContext), func(ctx antlr.ParserRuleContext) bool {
		_, is := ctx.(*grammar1.ColumnExprListContext)
		return is
	})
	if list == nil {
		return
	}
	for _, ch := range list.GetChildren() {
		item, is := ch.(antlr.ParserRuleContext)
		if !is {
			continue
		}
		// An item may be wrapped: columnsExpr holds the expression.
		for item.GetRuleIndex() != grammar1.ClickHouseParserGrammar1RULE_columnExpr && item.GetChildCount() == 1 {
			inner, is := item.GetChild(0).(antlr.ParserRuleContext)
			if !is {
				break
			}
			item = inner
		}
		items = append(items, item)
	}
	return
}

// aliased takes `value AS name` apart.
func aliased(item antlr.ParserRuleContext) (value antlr.ParserRuleContext, name string, ok bool) {
	a, is := item.(*grammar1.ColumnExprAliasContext)
	if !is || a.GetChildCount() < 2 {
		return
	}
	value, is = a.GetChild(0).(antlr.ParserRuleContext)
	last, isTree := a.GetChild(a.GetChildCount() - 1).(antlr.ParseTree)
	if !is || !isTree {
		return
	}
	return value, nanopass.DecodeIdentifier(last.GetText()), true
}

// Setting is the value a settings row gives name, without the quotes of a
// string. ok is false where the row or the name is not there.
func (inst *CellForm) Setting(member string, name string) (value string, ok bool) {
	m := inst.member(member)
	if m == nil {
		return
	}
	for _, s := range m.items {
		if s.name == name {
			text := inst.text[s.value.Start:s.value.End]
			if len(text) >= 2 && text[0] == '\'' {
				if v, err := marshalling.UnescapeString(text); err == nil {
					return v, true
				}
			}
			return text, true
		}
	}
	return
}

func (inst *CellForm) member(name string) *formMember {
	for i := range inst.members {
		if inst.members[i].name == name {
			return &inst.members[i]
		}
	}
	return nil
}

// SetText is the statement with a setting that is a string; "" takes the
// setting away.
func (inst *CellForm) SetText(member string, name string, value string) (statement string, err error) {
	if value == "" {
		return inst.set(member, name, "")
	}
	return inst.set(member, name, marshalling.EscapeString(value))
}

// SetFlag is the statement with a setting that is true or, taken away, false.
func (inst *CellForm) SetFlag(member string, name string, on bool) (statement string, err error) {
	if !on {
		return inst.set(member, name, "")
	}
	return inst.set(member, name, "true")
}

func (inst *CellForm) set(member string, name string, literal string) (statement string, err error) {
	m := inst.member(member)
	item := literal + " AS " + nameInSql(name)
	switch {
	case m == nil && literal == "":
		return inst.text, nil
	case m == nil:
		row := member + " AS (SELECT " + item + ")"
		if len(inst.members) == 0 {
			return "WITH " + row + "\n" + inst.text, nil
		}
		return splicedText(inst.text, inst.with.End, inst.with.End, ",\n     "+row), nil
	case !m.row:
		return "", eb.Build().Str("member", member).Errorf("the statement reads this member from a record")
	}
	spans := make([]nanopass.SourceRange, len(m.items))
	at := -1
	for i, s := range m.items {
		spans[i] = s.span
		if s.name == name {
			at = i
		}
	}
	switch {
	case at < 0 && literal == "":
		return inst.text, nil
	case at < 0:
		end := spans[len(spans)-1].End
		return splicedText(inst.text, end, end, ", "+item), nil
	case literal != "":
		v := m.items[at].value
		return splicedText(inst.text, v.Start, v.End, literal), nil
	case len(spans) > 1:
		from, to := withoutItem(spans, at)
		return splicedText(inst.text, from, to, ""), nil
	}
	// The row's last setting: the row goes, and with the last row the WITH.
	if len(inst.members) == 1 {
		return inst.text[:inst.with.Start] + strings.TrimLeft(inst.text[inst.with.End:], " \t\r\n"), nil
	}
	rows := make([]nanopass.SourceRange, len(inst.members))
	for i := range inst.members {
		rows[i] = inst.members[i].span
		if &inst.members[i] == m {
			at = i
		}
	}
	from, to := withoutItem(rows, at)
	return splicedText(inst.text, from, to, ""), nil
}

// PickAs is the statement with column taken under the name as; column ""
// takes the pick of that name away. A statement that takes every column is
// given its picks by [CellForm.ReadFrom] first.
func (inst *CellForm) PickAs(as string, column string) (statement string, err error) {
	if !inst.Simple || inst.Star {
		return "", eh.Errorf("the statement says more than a form can change")
	}
	item := nameInSql(column)
	if as != column {
		item += " AS " + nameInSql(as)
	}
	at := slices.IndexFunc(inst.Picks, func(p Pick) bool { return p.As == as })
	switch {
	case at < 0 && column == "":
		return inst.text, nil
	case at < 0:
		end := inst.items[len(inst.items)-1].End
		return splicedText(inst.text, end, end, ", "+item), nil
	case column != "":
		return splicedText(inst.text, inst.items[at].Start, inst.items[at].End, item), nil
	case len(inst.items) == 1:
		return "", eh.Errorf("a statement picks at least one column")
	}
	from, to := withoutItem(inst.items, at)
	return splicedText(inst.text, from, to, ""), nil
}

// ReadFrom is the statement reading record, with picks in place of its own.
func (inst *CellForm) ReadFrom(record string, picks []Pick) (statement string, err error) {
	if !inst.Simple {
		return "", eh.Errorf("the statement says more than a form can change")
	}
	if len(picks) == 0 {
		return "", eh.Errorf("a statement picks at least one column")
	}
	items := make([]string, len(picks))
	for i, p := range picks {
		items[i] = nameInSql(p.Column)
		if p.As != p.Column && p.As != "" {
			items[i] += " AS " + nameInSql(p.As)
		}
	}
	statement = splicedText(inst.text, inst.from.Start, inst.from.End, nameInSql(record))
	return splicedText(statement, inst.items[0].Start, inst.items[len(inst.items)-1].End, strings.Join(items, ", ")), nil
}

// wordsAsNames are words the grammar has tokens for and people name columns
// by, which ClickHouse reads as names wherever a column may stand.
var wordsAsNames = []string{"second", "minute", "hour", "day", "week", "month", "quarter", "year", "date", "timestamp", "id", "key", "type", "name", "totals"}

// nameInSql is a name as a person would write it: quoted only where it is no
// plain name.
func nameInSql(name string) string {
	if reIdent.MatchString(name) {
		if slices.Contains(wordsAsNames, name) {
			return name
		}
		if t := grammar1.NewClickHouseLexer(antlr.NewInputStream(name)).NextToken(); t.GetTokenType() == grammar1.ClickHouseLexerIDENTIFIER {
			return name
		}
	}
	return nanopass.QuoteIdentifier(name)
}

// withoutItem is what to cut so that item at leaves its list, with the comma
// it stood behind or before.
func withoutItem(items []nanopass.SourceRange, at int) (from int, to int) {
	if at > 0 {
		return items[at-1].End, items[at].End
	}
	return items[0].Start, items[1].Start
}

func splicedText(text string, from int, to int, by string) string {
	return text[:from] + by + text[to:]
}
