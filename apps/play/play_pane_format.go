package play

import (
	"regexp"
	"slices"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sqleditor"
)

// play_pane_format.go is a pane's accepted format as data (ADR-0434
// (proposed) §SD1): what the pane reads, in which columns, of which kind. The
// pane's own check, the guide a pane draws when it cannot draw a result
// (play_pane_guide.go) and describe_pane (play_ops_pane_format.go) read the
// same declaration.

// formatKindE is what a column's values have to be.
type formatKindE uint8

const (
	formatAny     formatKindE = iota // read as text, whatever its type
	formatNumber                     // an integer or a floating-point number
	formatDecimal                    // a number, a Decimal included
	formatWhole
	formatText
	formatTime     // a DateTime64 or a Date
	formatDateTime // a DateTime64
	formatFlag     // a Bool, or the 8-bit integer a comparison returns
	formatList
	formatNumbers
	formatTexts
)

var formatKindNames = [...]string{"any", "number", "number or decimal", "whole number", "text",
	"time", "date and time", "flag", "list", "list of numbers", "list of texts"}

func (inst formatKindE) String() string { return formatKindNames[inst] }

// OpEnumNames names the values on the model's side (opjson).
func (formatKindE) OpEnumNames() []string { return formatKindNames[:] }

// accepts reports whether a column of type dt can be read as the kind.
func (inst formatKindE) accepts(dt arrow.DataType) (ok bool) {
	dt = chrows.ValueType(dt)
	switch inst {
	case formatNumber:
		ok = chrows.IsNumeric(dt)
	case formatDecimal:
		ok = chrows.IsNumeric(dt) || chrows.IsDecimal(dt)
	case formatWhole:
		ok = isKanbanCountType(dt)
	case formatText:
		ok = chrows.IsStringLike(dt)
	case formatTime:
		ok = isSeriesTemporalType(dt)
	case formatDateTime:
		ok = dt.ID() == arrow.TIMESTAMP
	case formatFlag:
		ok = isBooleanType(dt)
	case formatList:
		ok = hierIsPathColumn(dt)
	case formatNumbers:
		ok = netIsNumericList(dt)
	case formatTexts:
		ok = netIsStringList(dt)
	default:
		ok = true
	}
	return
}

// cast is the call that makes a column of type dt one of the kind, for the
// two cases a query commonly meets: a plain DateTime, which reaches the pane
// as a UInt32 that cannot be told from a count, and a path held as text.
func (inst formatKindE) cast(dt arrow.DataType) (before string, after string, ok bool) {
	dt = chrows.ValueType(dt)
	switch inst {
	case formatTime, formatDateTime:
		ok = dt.ID() == arrow.UINT32 || dt.ID() == arrow.DATE32
		before, after = "toDateTime64(", ", 3)"
	case formatList:
		ok = chrows.IsStringLike(dt)
		before, after = "splitByChar('/', ", ")"
	}
	return
}

// formatColumn is one column of a form.
type formatColumn struct {
	// Name is the column's name; for a Prefix column the prefix, and for an
	// Open one only what the guide calls it.
	Name string
	// Or is a second name the pane reads the column under.
	Or string
	// Prefix marks a family of columns, Name followed by a label.
	Prefix bool
	// Open marks a column any name fills: every column of the kind that no
	// named column of the form claims.
	Open     bool
	Kind     formatKindE
	Required bool
	// Offer narrows what is suggested for the column where the pane itself
	// takes any type and judges the values.
	Offer formatKindE
	Doc   string
}

// label is how the column is written for a reader.
func (inst *formatColumn) label() string {
	switch {
	case inst.Prefix:
		return inst.Name + "<label>"
	case inst.Open:
		return "any name"
	case inst.Or != "":
		return inst.Name + " or " + inst.Or
	}
	return inst.Name
}

// named reports whether a column labelled so is this one, by either name.
func (inst *formatColumn) named(label string) bool {
	return label == inst.Name || (inst.Or != "" && label == inst.Or)
}

// index finds the column in the schema by either name, -1 when it is absent.
func (inst *formatColumn) index(schema *arrow.Schema) (ci int) {
	if ci = fieldIndexByLabel(schema, inst.Name); ci < 0 && inst.Or != "" {
		ci = fieldIndexByLabel(schema, inst.Or)
	}
	return
}

// wants is the kind a query should give the column.
func (inst *formatColumn) wants() formatKindE { return max(inst.Kind, inst.Offer) }

// paneForm is one way a pane reads an input.
type paneForm struct {
	// Name tells the forms of one input apart; empty when there is one.
	Name string
	// Mark is the column whose presence picks this form; empty for the form
	// an input falls back to.
	Mark string
	// Row says what one row is.
	Row     string
	Columns []formatColumn
	// Hint is the shortest query of the shape, for the one-line reason.
	Hint string
	// Example is a statement that brings its own rows and draws this form on
	// any server.
	Example string
	// CountBy names the column a query can be grouped by when the open
	// column is missing: a result without a number still has rows to count.
	CountBy string
}

// paneInput is one thing a pane reads: the result it is fed, or a CTE.
type paneInput struct {
	Channel ChannelID
	// Cte is the CTE the input is read from by name; empty for the result
	// the pane is fed.
	Cte      NodeID
	Required bool
	Forms    []paneForm
}

// paneFormat is what a pane draws and reads.
type paneFormat struct {
	// Name is the pane as its reasons call it, Draws one sentence on the
	// picture.
	Name   string
	Draws  string
	Inputs []paneInput
}

// formattedPanelI is a panel that declares its format. A panel without one,
// such as the Table, takes any result.
type formattedPanelI interface {
	PanelI
	Format() *paneFormat
}

// input is the declaration of channel ch, nil when it has none.
func (inst *paneFormat) input(ch ChannelID) *paneInput {
	for i := range inst.Inputs {
		if inst.Inputs[i].Channel == ch {
			return &inst.Inputs[i]
		}
	}
	return nil
}

// formFor picks the form a schema is read as: the first whose Mark the
// schema carries, else the first without a Mark.
func (inst *paneInput) formFor(schema *arrow.Schema) *paneForm {
	fallback := &inst.Forms[0]
	for i := range inst.Forms {
		f := &inst.Forms[i]
		if f.Mark == "" {
			fallback = f
			break
		}
	}
	if schema == nil {
		return fallback
	}
	for i := range inst.Forms {
		f := &inst.Forms[i]
		if f.Mark != "" && fieldIndexByLabel(schema, f.Mark) >= 0 {
			return f
		}
	}
	return fallback
}

// columnFitE is how one declared column stands against a result.
type columnFitE uint8

const (
	columnMissing columnFitE = iota
	columnWrongKind
	columnFound
)

// OpEnumNames names the values on the model's side (opjson).
func (columnFitE) OpEnumNames() []string { return []string{"missing", "wrong kind", "found"} }

// fit finds the column in the schema. For a family or an open column names
// has every column that fills it.
func (inst *paneForm) fit(col *formatColumn, schema *arrow.Schema) (state columnFitE, names []string) {
	if schema == nil {
		return
	}
	if !col.Prefix && !col.Open {
		ci := col.index(schema)
		if ci < 0 {
			return
		}
		f := schema.Field(ci)
		names = []string{f.Name}
		if !col.Kind.accepts(f.Type) {
			return columnWrongKind, names
		}
		return columnFound, names
	}
	for _, f := range schema.Fields() {
		if col.Prefix {
			if !strings.HasPrefix(f.Name, col.Name) {
				continue
			}
			if !col.Kind.accepts(f.Type) {
				return columnWrongKind, []string{f.Name}
			}
		} else if inst.claims(f.Name) || !col.Kind.accepts(f.Type) {
			continue
		}
		names = append(names, f.Name)
	}
	if len(names) > 0 {
		state = columnFound
	}
	return
}

// claims reports whether a named column of the form takes the field.
func (inst *paneForm) claims(field string) bool {
	label := pathColumnLabel(field)
	for i := range inst.Columns {
		col := &inst.Columns[i]
		switch {
		case col.Open:
		case col.Prefix:
			if strings.HasPrefix(field, col.Name) {
				return true
			}
		case col.named(label):
			return true
		}
	}
	return false
}

// unmet is the required columns the schema does not fill. It runs per frame
// for every pane, so it only scans (PanelI.AcceptForChannel's rule).
func (inst *paneForm) unmet(schema *arrow.Schema) (cols []*formatColumn) {
	for i := range inst.Columns {
		col := &inst.Columns[i]
		if !col.Required {
			continue
		}
		if state, _ := inst.fit(col, schema); state != columnFound {
			cols = append(cols, col)
		}
	}
	return
}

// reject is the one-line reason a schema does not fill channel ch's required
// columns, or "" when it does. The dock mark, the pane and list_panes show
// this text.
func (inst *paneFormat) reject(ch ChannelID, schema *arrow.Schema) (reason string) {
	in := inst.input(ch)
	if in == nil || schema == nil {
		return
	}
	form := in.formFor(schema)
	unmet := form.unmet(schema)
	if len(unmet) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString(inst.Name)
	if form.Name != "" && form.Mark != "" {
		b.WriteString(" (" + form.Name + ")")
	}
	b.WriteString(" needs ")
	for i, col := range unmet {
		if i > 0 {
			b.WriteString(" and ")
		}
		state, names := form.fit(col, schema)
		switch {
		case col.Open:
			b.WriteString("a column with a " + col.Kind.String())
		case state == columnWrongKind:
			dt := schema.Field(fieldIndexByLabel(schema, names[0])).Type
			b.WriteString("`" + pathColumnLabel(names[0]) + "` to be a " + col.Kind.String() + ", and it is " + dt.String())
			if _, _, castable := col.wants().cast(dt); castable {
				b.WriteString(" (`" + col.expr(schema, names[0]) + "` makes it one)")
			}
		default:
			b.WriteString("a column `" + col.Name + "`")
			if col.Or != "" {
				b.WriteString(" or `" + col.Or + "`")
			}
		}
	}
	if in.Cte != "" {
		b.WriteString(" in the `" + string(in.Cte) + "` CTE")
	}
	for i := range in.Forms {
		if other := &in.Forms[i]; form.Mark == "" && other != form && other.without(unmet) {
			b.WriteString("; or " + other.requires() + " for " + other.Name)
		}
	}
	b.WriteString(". For example: " + form.Hint)
	return b.String()
}

// without reports whether the form does without one of the columns.
func (inst *paneForm) without(cols []*formatColumn) bool {
	return slices.ContainsFunc(cols, func(col *formatColumn) bool {
		own := inst.column(col.Name)
		return own == nil || !own.Required
	})
}

// requires lists the form's required columns for a sentence.
func (inst *paneForm) requires() string {
	var names []string
	for i := range inst.Columns {
		switch col := &inst.Columns[i]; {
		case !col.Required:
		case col.Open:
			names = append(names, "a column with a "+col.Kind.String())
		default:
			names = append(names, "`"+col.Name+"`")
		}
	}
	return strings.Join(names, " and ")
}

// expr is how the result's column is written to fill col: its name, in a
// cast where its type needs one.
func (inst *formatColumn) expr(from *arrow.Schema, name string) string {
	id := formatIdent(name)
	if ci := fieldIndexByLabel(from, name); ci >= 0 && !inst.takes(from.Field(ci).Type) {
		if before, after, ok := inst.wants().cast(from.Field(ci).Type); ok {
			return before + id + after
		}
	}
	return id
}

// takes reports whether a column of the type fills col as it is.
func (inst *formatColumn) takes(dt arrow.DataType) bool {
	return inst.Kind.accepts(dt) && inst.Offer.accepts(dt)
}

// candidates are the result's columns that could stand in for a missing
// one, in the result's order, those a cast makes fit included. A column a
// declared name already takes is not offered, since moving it would empty the
// place it fills; the column itself, when only its type is wrong, is.
func (inst *paneForm) candidates(col *formatColumn, schema *arrow.Schema) (names []string) {
	if schema == nil {
		return
	}
	for _, f := range schema.Fields() {
		takes := col.takes(f.Type)
		if !takes {
			if _, _, castable := col.wants().cast(f.Type); !castable {
				continue
			}
		}
		if inst.claims(f.Name) && (takes || !col.named(pathColumnLabel(f.Name))) {
			continue
		}
		names = append(names, f.Name)
	}
	return
}

// formatChoice is a column the reader has to pick a source for before the
// query can be adapted.
type formatChoice struct {
	// Column is what the pick is aliased to, For the declared column it
	// answers. They differ when Counts: a missing number is answered by the
	// column to count the rows by.
	Column     string
	For        string
	Counts     bool
	Candidates []string
}

// choices is what adapting a query with this result to the form asks for.
// ok is false when the result has nothing to offer for one of them. have is
// the schema the unmet columns are judged on (nil for an absent CTE), from
// the schema the wrapped statement returns.
func (inst *paneForm) choices(have *arrow.Schema, from *arrow.Schema) (out []formatChoice, ok bool) {
	for _, col := range inst.unmet(have) {
		ch := formatChoice{Column: col.Name, For: col.Name, Candidates: inst.candidates(col, from)}
		if by := inst.column(inst.CountBy); len(ch.Candidates) == 0 && col.Open && by != nil && from != nil {
			// Nothing to rename: with a column to group by, the rows can be
			// counted.
			ch.Column, ch.Counts = by.Name, true
			for _, f := range from.Fields() {
				if _, _, castable := by.wants().cast(f.Type); castable || by.takes(f.Type) {
					ch.Candidates = append(ch.Candidates, f.Name)
				}
			}
		}
		if len(ch.Candidates) == 0 {
			return nil, false
		}
		out = append(out, ch)
	}
	return out, len(out) > 0
}

func (inst *paneForm) column(name string) *formatColumn {
	for i := range inst.Columns {
		if c := &inst.Columns[i]; name != "" && c.Name == name {
			return c
		}
	}
	return nil
}

// adaptSql wraps the buffer's one statement so that its result has the
// form's columns: picks maps a declared column to the result column that
// fills it. The SET prelude stays in front. It refuses a buffer it cannot
// wrap, and checks what it wrote by parsing it.
func adaptSql(sql string, in *paneInput, form *paneForm, from *arrow.Schema, picks []formatPick) (out string, err error) {
	ranges, bodyOffset := sqleditor.BodyStatementRanges(sql)
	if len(ranges) != 1 {
		return "", eh.Errorf("the editor holds %d statements", len(ranges))
	}
	body := strings.TrimSpace(sql[ranges[0].Src.Start:ranges[0].Src.End])
	var b strings.Builder
	indent := ""
	if in.Cte != "" {
		b.WriteString("WITH " + string(in.Cte) + " AS (\n")
		indent = "  "
	}
	b.WriteString(indent + "SELECT\n")
	counting := false
	for _, p := range picks {
		expr := formatIdent(p.From)
		if col := form.column(p.Column); col != nil && from != nil {
			expr = col.expr(from, p.From)
		}
		b.WriteString(indent + "  " + expr + " AS " + p.Column + ",\n")
		counting = counting || p.Counts
	}
	switch {
	case counting:
		b.WriteString(indent + "  count() AS " + formatCountColumn + "\n")
	case in.Cte != "":
		// The CTE is the pane's alone, so it carries the pane's columns.
		s := strings.TrimSuffix(b.String(), ",\n")
		b.Reset()
		b.WriteString(s + "\n")
	default:
		// Through `*` a column of the wrong kind would come twice, and one a
		// cast was made of again as the number it was; the columns are named
		// instead.
		if kept, replaces := form.keptColumns(from, picks); replaces {
			for _, name := range kept {
				b.WriteString(indent + "  " + formatIdent(name) + ",\n")
			}
			s := strings.TrimSuffix(b.String(), ",\n")
			b.Reset()
			b.WriteString(s + "\n")
		} else {
			b.WriteString(indent + "  *\n")
		}
	}
	b.WriteString(indent + "FROM (\n" + body + "\n" + indent + ")\n")
	if counting {
		order := formatCountColumn + " DESC"
		if by := form.column(form.CountBy); by.wants() == formatTime {
			order = form.CountBy
		}
		b.WriteString(indent + "GROUP BY " + form.CountBy + "\n" + indent + "ORDER BY " + order + "\n")
	}
	if in.Cte != "" {
		b.WriteString(")\nSELECT * FROM " + string(in.Cte) + "\n")
	}
	wrapped := strings.TrimRight(b.String(), "\n")
	if _, err = nanopass.Parse(wrapped); err != nil {
		return "", eh.Errorf("this statement cannot be wrapped in another: %w", err)
	}
	return sqleditor.WithPrelude(sql, bodyOffset, wrapped), nil
}

// formatCountColumn is the count an adapted query without a number gets.
const formatCountColumn = "row_count"

// formatPick is the reader's answer to a formatChoice.
type formatPick struct {
	Column string
	From   string
	Counts bool
}

// formatKeptMax bounds how many columns an adapted query names one by one;
// a wider result keeps those the form reads.
const formatKeptMax = 40

// keptColumns reports whether the picks have to be written beside named
// columns rather than `*`, and lists those: what the result has besides the
// picked names and their sources.
func (inst *paneForm) keptColumns(from *arrow.Schema, picks []formatPick) (kept []string, replaces bool) {
	if from == nil {
		return
	}
	gone := make([]string, 0, 2*len(picks))
	for _, p := range picks {
		gone = append(gone, p.Column, pathColumnLabel(p.From))
		replaces = replaces || fieldIndexByLabel(from, p.Column) >= 0
		if col := inst.column(p.Column); col != nil && col.expr(from, p.From) != formatIdent(p.From) {
			replaces = true
		}
	}
	if !replaces {
		return
	}
	for _, f := range from.Fields() {
		if slices.Contains(gone, pathColumnLabel(f.Name)) || (from.NumFields() > formatKeptMax && !inst.reads(f)) {
			continue
		}
		kept = append(kept, f.Name)
	}
	return
}

// reads reports whether a column of the form takes the field, open ones
// included.
func (inst *paneForm) reads(f arrow.Field) bool {
	if inst.claims(f.Name) {
		return true
	}
	for i := range inst.Columns {
		if col := &inst.Columns[i]; col.Open && col.Kind.accepts(f.Type) {
			return true
		}
	}
	return false
}

// formatPlainIdent is a name that stands in SQL without quotes.
var formatPlainIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// formatIdent writes a column name, quoted only where it has to be: a word
// the grammar does not read as a column on its own is quoted too.
func formatIdent(name string) string {
	if formatPlainIdent.MatchString(name) && !formatLiteralWord(name) {
		if _, err := nanopass.Parse("SELECT " + name + " AS v, 1 FROM t GROUP BY " + name); err == nil {
			return name
		}
	}
	return nanopass.QuoteIdentifier(name)
}

// formatLiteralWord reports a word SQL reads as a value.
func formatLiteralWord(name string) bool {
	switch strings.ToLower(name) {
	case "null", "true", "false", "inf", "nan", "distinct":
		return true
	}
	return false
}
