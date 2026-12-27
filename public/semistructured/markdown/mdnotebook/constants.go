package mdnotebook

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/antlr4-go/antlr/v4"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Constants is a record's statement that is one row of constants, each with a
// name: what other records read as the notebook's parameters, by
// `(SELECT region FROM settings)`. A window can show it as fields and write a
// changed value back with [Constants.With]; the statement stays the only
// place the value is.
type Constants struct {
	Values []Constant
	text   string
}

// ConstantKindE is what a constant holds.
type ConstantKindE uint8

const (
	ConstantKindText ConstantKindE = iota
	ConstantKindNumber
	ConstantKindBool
	// ConstantKindDate is toDate('2026-11-02'), ConstantKindTime a toDateTime of a
	// text with or without a time zone after it.
	ConstantKindDate
	ConstantKindTime
)

// Constant is one value: Text is it as a person writes it, a text without its
// quotes and a date without its function.
type Constant struct {
	Name string
	Kind ConstantKindE
	Text string
	span nanopass.SourceRange
}

// constantsMaxBytes bounds the statements that are parsed for being a row of
// constants: it is asked of every record of a notebook as it is drawn.
const constantsMaxBytes = 4 << 10

const (
	constantDateLayout = "2006-01-02"
	constantTimeLayout = "2006-01-02 15:04:05"
)

// ReadConstants reads statement as a row of constants; ok is false for every
// other statement.
func ReadConstants(statement string) (row *Constants, ok bool) {
	if len(statement) > constantsMaxBytes {
		return
	}
	pr, err := nanopass.Parse(statement)
	if err != nil {
		return
	}
	scopes, err := nanopass.BuildScopes(pr, "")
	if err != nil || len(scopes) != 1 || len(scopes[0].CTEDefs) > 0 || len(scopes[0].Tables) > 0 {
		return
	}
	sel := scopes[0].Node
	items := projected(sel)
	if len(items) == 0 || sel.WhereClause() != nil || sel.LimitClause() != nil || len(sel.AllArrayJoinClause()) > 0 {
		return
	}
	row = &Constants{text: statement, Values: make([]Constant, 0, len(items))}
	for _, item := range items {
		value, name, named := aliased(item)
		if !named {
			return nil, false
		}
		v, is := constantOf(pr, value)
		if !is {
			return nil, false
		}
		v.Name = name
		row.Values = append(row.Values, v)
	}
	return row, true
}

func constantOf(pr *nanopass.ParseResult, value antlr.ParserRuleContext) (v Constant, ok bool) {
	v.span = pr.SourceRangeOf(value)
	text := pr.Source[v.span.Start:v.span.End]
	switch node := value.(type) {
	case *grammar1.ColumnExprFunctionContext:
		// The date is the function's first argument; what follows, a time
		// zone, stays.
		name, args, found := strings.Cut(text, "(")
		if !found {
			return
		}
		switch strings.TrimSpace(name) {
		case "toDate":
			v.Kind = ConstantKindDate
		case "toDateTime":
			v.Kind = ConstantKindTime
		default:
			return
		}
		lit := nanopass.FindFirst(node, func(ctx antlr.ParserRuleContext) bool {
			_, is := ctx.(*grammar1.ColumnExprLiteralContext)
			return is
		})
		if lit == nil {
			return
		}
		at := pr.SourceRangeOf(lit)
		if strings.TrimSpace(pr.Source[v.span.Start+len(name)+1:at.Start]) != "" || strings.Contains(args, "(") {
			return
		}
		v.span, text = at, pr.Source[at.Start:at.End]
		if !strings.HasPrefix(text, "'") {
			return
		}
		v.Text, ok = unquoted(text)
		return
	}
	switch {
	case strings.HasPrefix(text, "'"):
		v.Text, ok = unquoted(text)
	case text == "true" || text == "false":
		v.Kind, v.Text, ok = ConstantKindBool, text, true
	default:
		v.Kind, v.Text = ConstantKindNumber, text
		ok = checkConstant(v.Kind, text) == ""
	}
	return
}

func unquoted(literal string) (text string, ok bool) {
	// One literal and nothing more: 'a' || 'b' starts and ends as one too.
	pr, err := nanopass.Parse("SELECT " + literal)
	if err != nil {
		return
	}
	if _, is := nanopass.FindFirst(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		return ctx.GetRuleIndex() == grammar1.ClickHouseParserGrammar1RULE_columnExpr
	}).(*grammar1.ColumnExprLiteralContext); !is {
		return
	}
	text, err = marshalling.UnescapeString(literal)
	return text, err == nil
}

// checkConstant says why text is no value of the kind, "" when it is one.
func checkConstant(kind ConstantKindE, text string) (why string) {
	var err error
	switch kind {
	case ConstantKindNumber:
		var f float64
		if f, err = strconv.ParseFloat(text, 64); err != nil || math.IsNaN(f) || math.IsInf(f, 0) || strings.ContainsAny(text, "xX_") {
			return "not a number"
		}
	case ConstantKindBool:
		if text != "true" && text != "false" {
			return "neither true nor false"
		}
	case ConstantKindDate:
		if _, err = time.Parse(constantDateLayout, text); err != nil {
			return "not a date as 2026-11-02"
		}
	case ConstantKindTime:
		if _, err = time.Parse(constantTimeLayout, text); err != nil {
			return "not a time as 2026-11-02 15:04:05"
		}
	}
	return ""
}

// With is the statement with the constant name holding text, the rest as it
// was written. A text that is no value of the constant's kind is the error.
func (inst *Constants) With(name string, text string) (statement string, err error) {
	for _, v := range inst.Values {
		if v.Name != name {
			continue
		}
		literal := text
		if v.Kind != ConstantKindText {
			literal = strings.TrimSpace(text)
			if why := checkConstant(v.Kind, literal); why != "" {
				return "", eb.Build().Str("name", name).Str("value", text).Errorf("%s is %s", name, why) //boxer:lint disable=CS013 reason="the refusal reaches the person as text beside the field"
			}
		}
		if v.Kind != ConstantKindNumber && v.Kind != ConstantKindBool {
			literal = marshalling.EscapeString(literal)
		}
		return splicedText(inst.text, v.span.Start, v.span.End, literal), nil
	}
	return "", eb.Build().Str("name", name).Errorf("the statement has no constant of that name")
}
