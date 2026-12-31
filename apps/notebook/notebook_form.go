package notebook

import (
	"slices"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// An open chart can be changed without writing SQL: what is picked in the
// form, or with the controls above the picture, is written into the cell's
// statement (mdnotebook.CellForm), so the statement stays the only place that
// says what is drawn. A statement that says more than the form shows keeps
// what the form does not know, and is changed by hand there.

// chartRenderer is the renderer the form knows the columns of. The others
// have the query and the caption.
const chartRenderer = "chart"

// The names a chart reads its columns by. Every other numeric column is a
// line or a bar of its own, under the name it has.
const (
	chartX      = "x"
	chartY      = "y"
	chartZ      = "z"
	chartSeries = "series"
)

// chartRoles are the names that are no drawn value.
var chartRoles = []string{chartX, chartSeries, chartZ, "label", "tip", "lo", "hi"}

// cellForm is the open chart's statement as the form shows it.
type cellForm struct {
	// read is what the text was read as, of the text of; a text that does
	// not read keeps the last one that did, and broken says so.
	read    *mdnotebook.CellForm
	of      string
	opening uint64
	broken  bool
	// typing says a field of the form has the keyboard. The cell takes what
	// was typed when it has not any more.
	typing bool
	// fields are the settings that are typed, by name.
	fields map[string]*formText
}

// formText is a typed setting: text is what its field holds, which the
// keyboard changes between two frames, and of the setting it was read from.
type formText struct {
	text, of string
}

// field is the typed setting name, following the statement where that was
// changed another way.
func (inst *cellForm) field(name string, setting string) (f *formText) {
	f = inst.fields[name]
	if f == nil {
		if inst.fields == nil {
			inst.fields = make(map[string]*formText)
		}
		f = &formText{text: setting, of: setting}
		inst.fields[name] = f
	}
	if f.of != setting {
		f.text, f.of = setting, setting
	}
	return
}

// readForm reads the open statement when it changed.
func (inst *cellStack) readForm() (form *mdnotebook.CellForm) {
	f := &inst.form
	if f.opening != inst.openings {
		*f = cellForm{opening: inst.openings}
	} else if f.of == inst.buf {
		return f.read
	}
	f.of = inst.buf
	read, err := mdnotebook.ReadCellForm(inst.buf)
	f.broken = err != nil
	if err == nil {
		f.read = read
	}
	return f.read
}

// rewrite writes a change of the form into the open statement. now has the
// notebook take it, as a pick does; what is typed waits for the field to be
// left.
func (inst *cellStack) rewrite(change func(form *mdnotebook.CellForm) (statement string, err error), now bool) {
	form, err := mdnotebook.ReadCellForm(inst.buf)
	if err == nil {
		var statement string
		statement, err = change(form)
		if err == nil {
			inst.buf = statement
			if now {
				err = inst.commit()
			}
		}
	}
	if err != nil {
		inst.say("Nothing was changed: " + errorBrief(err))
	}
}

// picked takes a pick made with the controls above cell i's picture.
func (inst *cellStack) picked(i int, member string, name string, value any) {
	if !inst.isOpen(i) {
		return
	}
	inst.do = func() {
		inst.rewrite(func(form *mdnotebook.CellForm) (string, error) {
			switch v := value.(type) {
			case bool:
				return form.SetFlag(member, name, v)
			case string:
				return form.SetText(member, name, v)
			}
			return inst.buf, nil
		}, true)
	}
}

// columnsOf are the columns of a query's result, nil before it has run.
func (inst *cellStack) columnsOf(query string) (schema *arrow.Schema) {
	if h, held := inst.held[query]; held && h.record != nil {
		return h.record.Schema()
	}
	return nil
}

func isNumber(t arrow.DataType) bool {
	return arrow.IsInteger(t.ID()) || arrow.IsFloating(t.ID()) || arrow.IsDecimal(t.ID())
}

func isTime(t arrow.DataType) bool {
	switch t.ID() {
	case arrow.DATE32, arrow.DATE64, arrow.TIMESTAMP:
		return true
	}
	return false
}

// chartPicks is what a chart of a result starts as: over its first time, else
// its first text, a line or bar for each number and, over time, one for each
// value of the first text. Nil is a result with no number to draw.
func chartPicks(schema *arrow.Schema) (picks []mdnotebook.Pick) {
	var x, text string
	var values []string
	for _, f := range schema.Fields() {
		switch {
		case isNumber(f.Type):
			values = append(values, f.Name)
		case isTime(f.Type):
			if x == "" {
				x = f.Name
			}
		case text == "":
			text = f.Name
		}
	}
	if len(values) == 0 {
		return nil
	}
	series := text
	if x == "" {
		x, series = text, ""
	}
	if x != "" {
		picks = append(picks, mdnotebook.Pick{Column: x, As: chartX})
	}
	if series != "" {
		picks = append(picks, mdnotebook.Pick{Column: series, As: chartSeries})
	}
	for _, v := range values {
		picks = append(picks, mdnotebook.Pick{Column: v, As: v})
	}
	return
}

// keptPicks are the picks a chart keeps when it reads another query: those
// of columns the query has too, and where no drawn value is left, the ones a
// chart of it starts as.
func keptPicks(picks []mdnotebook.Pick, schema *arrow.Schema) (kept []mdnotebook.Pick) {
	drawn := false
	for _, p := range picks {
		if schema.HasField(p.Column) {
			kept = append(kept, p)
			drawn = drawn || !slices.Contains(chartRoles, p.As)
		}
	}
	if !drawn {
		return chartPicks(schema)
	}
	return
}

// setPick has column drawn as a role, "" for no column. A column that was
// drawn under its own name is drawn once.
func setPick(form *mdnotebook.CellForm, schema *arrow.Schema, as string, column string) (statement string, err error) {
	picks := form.Picks
	if form.Star {
		picks = nil
		for _, f := range schema.Fields() {
			picks = append(picks, mdnotebook.Pick{Column: f.Name, As: f.Name})
		}
	} else if at := slices.IndexFunc(picks, func(p mdnotebook.Pick) bool { return p.As == column && p.Column == column }); column == "" || at < 0 || as == column {
		return form.PickAs(as, column)
	}
	next := make([]mdnotebook.Pick, 0, len(picks)+1)
	if column != "" {
		next = append(next, mdnotebook.Pick{Column: column, As: as})
	}
	for _, p := range picks {
		if p.As != as && (p.Column != column || p.As != column) {
			next = append(next, p)
		}
	}
	return form.ReadFrom(form.From, next)
}

// toggleValue draws a column under its own name, or stops drawing it.
func toggleValue(form *mdnotebook.CellForm, schema *arrow.Schema, column string) (statement string, err error) {
	if form.Star {
		return setPick(form, schema, column, "")
	}
	for _, p := range form.Picks {
		if p.Column == column && !slices.Contains(chartRoles, p.As) {
			return form.PickAs(p.As, "")
		}
	}
	return form.PickAs(column, column)
}

// drawnValues are the columns drawn as lines or bars.
func drawnValues(form *mdnotebook.CellForm, schema *arrow.Schema) (columns []string) {
	if form.Star {
		for _, f := range schema.Fields() {
			if isNumber(f.Type) && !slices.Contains(chartRoles, f.Name) {
				columns = append(columns, f.Name)
			}
		}
		return
	}
	for _, p := range form.Picks {
		if !slices.Contains(chartRoles, p.As) {
			columns = append(columns, p.Column)
		}
	}
	return
}

// columnAs is the column a role is given, "" for none.
func columnAs(form *mdnotebook.CellForm, schema *arrow.Schema, as string) (column string) {
	if form.Star {
		if schema.HasField(as) {
			return as
		}
		return ""
	}
	for _, p := range form.Picks {
		if p.As == as {
			return p.Column
		}
	}
	return ""
}

// renderForm draws the form of the open chart, above its statement.
func (inst *cellStack) renderForm(renderer string) {
	form := inst.readForm()
	if form == nil {
		return
	}
	typing := false
	for range c.IdScope(inst.ids.PrepareStr("form")) {
		for range c.Vertical().KeepIter() {
			if inst.form.broken {
				// The statement is being written; what is shown is its last
				// state, and the form keeps its place.
				c.UiDisable()
			}
			for range c.HorizontalWrapped().KeepIter() {
				inst.renderFormQuery(form, renderer)
				if renderer == chartRenderer && form.Simple {
					inst.renderFormColumns(form)
				}
			}
			for range c.HorizontalWrapped().KeepIter() {
				if renderer == chartRenderer {
					typing = inst.formField(form, "x title", "chart_opts", "x_title", 110) || typing
					typing = inst.formField(form, "y title", "chart_opts", "y_title", 110) || typing
				}
				typing = inst.formField(form, "caption", notebookview.CellOptsMember, notebookview.CellOptCaption, 260) || typing
			}
		}
	}
	if inst.form.typing && !typing && inst.do == nil {
		clicked := inst.place.click
		inst.do = func() {
			if !clicked {
				// Enter or Escape: the keyboard goes back to the statement,
				// where the next one runs or closes the cell.
				inst.query.FocusAt(len(inst.buf))
			}
			if err := inst.commit(); err != nil {
				inst.say("The cell keeps what is written, and the notebook does not have it yet: " + errorBrief(err))
			}
		}
	}
	inst.form.typing = typing
}

// formField is a setting that is typed.
func (inst *cellStack) formField(form *mdnotebook.CellForm, label string, member string, name string, width float32) (typing bool) {
	was, _ := form.Setting(member, name)
	field := inst.form.field(name, was)
	if text := field.text; text != was && !inst.form.broken {
		inst.do = func() {
			inst.rewrite(func(form *mdnotebook.CellForm) (string, error) { return form.SetText(member, name, text) }, false)
		}
	}
	for range c.Horizontal().KeepIter() {
		small(label)
		typing = c.TextEdit(inst.ids.PrepareStr("field-"+name), field.text, false).AccessibleName("Chart " + label).DesiredWidth(width).
			SendRespVal(&field.text).HasFocus()
	}
	return
}

// formPick is a menu of columns or queries under a label. It is not a
// selector.Dropdown: the values take several columns, and picking the current
// one again gives the keyboard back to the statement.
func (inst *cellStack) formPick(key string, label string, shown string, items func()) {
	for range c.Horizontal().KeepIter() {
		small(label)
		for range c.IdScope(inst.ids.PrepareStr("pick-" + key)) {
			for range c.ComboBox(inst.ids.PrepareStr("combo"), c.WidgetText().Text("").Keep(), c.WidgetText().Text(shown).Keep()).AccessibleName("Chart " + label).KeepIter() {
				items()
			}
		}
	}
	c.AddSpace(styletokens.GapInline(styletokens.ActiveDensity()))
}

func (inst *cellStack) formItem(key string, label string, selected bool, change func(form *mdnotebook.CellForm) (statement string, err error)) {
	if c.SelectableLabel(inst.ids.PrepareStr("item-"+key), selected, label).SendResp().HasPrimaryClicked() {
		inst.do = func() {
			inst.rewrite(change, true)
			// The menu is gone with the pick, and the keyboard with it.
			inst.query.FocusAt(len(inst.buf))
		}
	}
}

func (inst *cellStack) renderFormQuery(form *mdnotebook.CellForm, renderer string) {
	if !form.Simple {
		small("What it shows is written below.")
		return
	}
	inst.formPick("query", "query", form.From, func() {
		for _, name := range queriesOf(inst.nb) {
			inst.formItem(name, name, name == form.From, func(form *mdnotebook.CellForm) (string, error) {
				picks := form.Picks
				if schema := inst.columnsOf(name); schema != nil && !form.Star && renderer == chartRenderer {
					if picks = keptPicks(picks, schema); picks == nil {
						picks = []mdnotebook.Pick{{Column: schema.Field(0).Name, As: schema.Field(0).Name}}
					}
				}
				return form.ReadFrom(name, picks)
			})
		}
	})
}

func (inst *cellStack) renderFormColumns(form *mdnotebook.CellForm) {
	schema := inst.columnsOf(form.From)
	if schema == nil {
		small("Its columns are offered once " + form.From + " has run.")
		return
	}
	role := func(label string, as string, none string, fits func(t arrow.DataType) bool) {
		now := columnAs(form, schema, as)
		shown := now
		if shown == "" {
			shown = none
		}
		inst.formPick(as, label, shown, func() {
			if none != "" {
				inst.formItem("", none, now == "", func(form *mdnotebook.CellForm) (string, error) { return setPick(form, schema, as, "") })
				c.Separator().Send()
			}
			for _, f := range schema.Fields() {
				if fits == nil || fits(f.Type) {
					inst.formItem("c-"+f.Name, f.Name, f.Name == now, func(form *mdnotebook.CellForm) (string, error) { return setPick(form, schema, as, f.Name) })
				}
			}
		})
	}
	if columnAs(form, schema, chartZ) != "" {
		// A heatmap: a value for each pair of keys.
		role("across", chartX, "", nil)
		role("down", chartY, "", nil)
		role("colour", chartZ, "", isNumber)
		return
	}
	role("along x", chartX, "row number", nil)
	drawn := drawnValues(form, schema)
	shown := "none"
	if len(drawn) > 0 {
		shown = strings.Join(drawn[:min(len(drawn), 3)], ", ")
		if len(drawn) > 3 {
			shown += ", …"
		}
	}
	inst.formPick("values", "values", shown, func() {
		for _, f := range schema.Fields() {
			if isNumber(f.Type) {
				inst.formItem("c-"+f.Name, f.Name, slices.Contains(drawn, f.Name), func(form *mdnotebook.CellForm) (string, error) { return toggleValue(form, schema, f.Name) })
			}
		}
	})
	role("one for each", chartSeries, "nothing", nil)
}
