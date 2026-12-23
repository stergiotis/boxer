package play

import (
	"strings"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// play_pane_guide.go draws what a pane shows when it cannot draw the result
// (ADR-0436 (proposed) §SD3): what it draws, the columns it reads against the
// ones the result has, the reader's query rewritten to fit, and an example.

// paneGuide is one pane's guide between frames.
type paneGuide struct {
	// from is the schema the picks were made on; another result drops them.
	from  *arrow.Schema
	picks map[string]string
	// The adapted statement for (adaptedKey, from).
	adaptedKey string
	adapted    string
	adaptErr   string
}

// guideSwap remembers the buffer a guide replaced, for as long as the
// editor holds what the guide put there.
type guideSwap struct {
	before string
	after  string
}

// guideOf is the pane's guide state, its picks dropped with the schema.
func (inst *PlayApp) guideOf(pane PanelID, from *arrow.Schema) (g *paneGuide) {
	if inst.guides == nil {
		inst.guides = make(map[PanelID]*paneGuide, 4)
	}
	g = inst.guides[pane]
	if g == nil || (g.from != from && (g.from == nil || from == nil || !g.from.Equal(from))) {
		g = &paneGuide{from: from, picks: make(map[string]string, 4)}
		inst.guides[pane] = g
	}
	return
}

// guideAdaptGate is why the reader's query cannot be adapted now, "" when
// it can. The columns on offer are the result's, so the editor has to hold
// the statement that made it.
func (inst *PlayApp) guideAdaptGate(pane PanelID, frameless bool, from *arrow.Schema) string {
	switch {
	case from == nil || inst.lastSentSql == "":
		return "Run a query, and its columns are offered here."
	case strings.TrimSpace(inst.sql) != strings.TrimSpace(inst.lastSentSql):
		return "The query in the editor has changed since this result. Run it, and its columns are offered here."
	case inst.lastRunScope == runScopeSubquery:
		return "This result is of a part of the query. Run the whole query, and its columns are offered here."
	}
	if ranges, _ := inst.statementRanges(); len(ranges) != 1 {
		return "The editor holds several statements. A query is adapted when it is the only one."
	}
	node := inst.activeNodeID()
	if !frameless {
		node = inst.resolvedTabNode(string(pane))
	}
	if node != mainNodeID && node != inst.currentSplit.Sink {
		return "This pane shows the part `" + string(node) + "` of the query. Feed it the whole result, and its columns are offered here."
	}
	return ""
}

// renderPaneReject is the body of a pane that did not draw. A pane with a
// declared format shows its guide; from is the result a query is adapted
// from, nil before one has landed.
func (inst *PlayApp) renderPaneReject(p PanelI, reason string, inputs map[ChannelID]channelInput, from *arrow.Schema) {
	inst.renderPaneGuide(p, reason, inputs, from, nil)
}

// renderPaneGuide is renderPaneReject for a pane with an offer of its own,
// such as sample data, which offer draws below the examples.
func (inst *PlayApp) renderPaneGuide(p PanelI, reason string, inputs map[ChannelID]channelInput, from *arrow.Schema, offer func()) {
	fp, formatted := p.(formattedPanelI)
	if !formatted {
		for rt := range c.RichTextLabel(reason) {
			rt.Small().Weak()
		}
		return
	}
	format := fp.Format()
	var in *paneInput
	for i := range format.Inputs {
		if format.Inputs[i].Required {
			in = &format.Inputs[i]
			break
		}
	}
	if in == nil {
		return
	}
	have := inputs[in.Channel].schema
	form := in.formFor(have)
	pane := p.ID()
	g := inst.guideOf(pane, from)
	ids := inst.ids
	missing := have == nil || len(form.unmet(have)) > 0
	// The pickers stand in the rows of the columns they fill, so the list is
	// the question and nothing repeats it below.
	var choices []formatChoice
	note := ""
	// A play without its editor (an applet's view) shows the publisher's
	// query: the guide then says what the pane reads and changes nothing.
	_, editable := inst.tabs.specForSlug("editor")
	if missing && editable {
		if note = inst.guideAdaptGate(pane, in.Cte != "", from); note == "" {
			var ok bool
			if choices, ok = form.choices(have, from); !ok {
				note = "This result has no column that could fill what is missing."
			}
		}
	}
	for range c.IdScope(ids.PrepareStr("pane-guide-" + string(pane))) {
		for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
			for rt := range c.RichTextLabel(format.Draws + " " + form.Row) {
				rt.Strong()
			}
			if !missing {
				// The columns are there and the pane still refuses: a rule
				// between them, which only the pane's own reason names.
				c.Label(reason).Wrap().Send()
			}
			head := "Columns it reads"
			if in.Cte != "" {
				head += " from a CTE named " + string(in.Cte)
			}
			sectionhead.New(head).Send()
			inst.renderGuideColumns(form, have, choices, g)
			if note != "" {
				c.Label(note).Wrap().Send()
			}
			if len(choices) > 0 {
				inst.renderGuideAdapted(in, form, choices, g)
			}
			if editable {
				inst.renderGuideExamples(in, form, have)
			}
			inst.renderGuideOptional(format, inputs)
			if offer != nil && editable {
				offer()
			}
		}
	}
}

// renderGuideColumns lists the form's columns, the required ones first. A
// column with a choice carries its picker in place of the word "needed".
func (inst *PlayApp) renderGuideColumns(form *paneForm, have *arrow.Schema, choices []formatChoice, g *paneGuide) {
	ids := inst.ids
	for range c.Grid(ids.PrepareStr("columns")).NumColumns(4).KeepIter() {
		for _, required := range []bool{true, false} {
			for i := range form.Columns {
				col := &form.Columns[i]
				if col.Required != required {
					continue
				}
				state, names := form.fit(col, have)
				for rt := range c.RichTextLabel(col.label()) {
					rt.Monospace()
				}
				c.Label(col.wants().String()).Send()
				if ch := guideChoice(col, choices); ch != nil {
					// A row of its own: a combo box laid out straight into a
					// grid cell starts below the cell's middle.
					for range c.Horizontal().KeepIter() {
						inst.renderGuidePicker(ch, g)
					}
				} else {
					guideState(col, state, names, have)
				}
				c.LabelAtoms(c.Atoms().BeginRichText(col.Doc).Weak().End().Keep()).Wrap().Send()
				c.EndRow()
			}
		}
	}
}

// guideChoice is the choice drawn in col's row.
func guideChoice(col *formatColumn, choices []formatChoice) (ch *formatChoice) {
	for i := range choices {
		if choices[i].For == col.Name && col.Required {
			return &choices[i]
		}
	}
	return nil
}

func (inst *PlayApp) renderGuidePicker(ch *formatChoice, g *paneGuide) {
	ids := inst.ids
	picked := g.picks[ch.Column]
	shown := picked
	switch {
	case shown == "" && ch.Counts:
		shown = "count the rows by"
	case shown == "":
		shown = "choose a column"
	case ch.Counts:
		shown = "count by " + picked
	}
	for range c.IdScope(ids.PrepareStr("pick-" + ch.Column)) {
		for range c.ComboBox(ids.PrepareStr("combo"),
			c.WidgetText().Text("").Keep(),
			c.WidgetText().Text(shown).Keep()).KeepIter() {
			for j, name := range ch.Candidates {
				if c.Button(ids.PrepareSeq(uint64(j)), c.Atoms().Text(name).Keep()).
					Frame(false).Selected(name == picked).SendResp().HasPrimaryClicked() {
					g.picks[ch.Column] = name
				}
			}
		}
	}
}

// guideState says how a column stands against the result.
func guideState(col *formatColumn, state columnFitE, names []string, have *arrow.Schema) {
	switch {
	case state == columnFound && (col.Open || col.Prefix):
		c.Label(icons.PhCheck + " " + strings.Join(names[:min(len(names), 3)], ", ")).Send()
	case state == columnFound:
		c.Label(icons.PhCheck + " found").Send()
	case state == columnWrongKind:
		c.Label(icons.PhWarning + " is " + have.Field(fieldIndexByLabel(have, names[0])).Type.String()).Send()
	case col.Required:
		c.Label(icons.PhWarning + " needed").Send()
	default:
		for rt := range c.RichTextLabel("optional") {
			rt.Weak()
		}
	}
}

// renderGuideAdapted offers the statement the picks make and shows it before
// it changes anything.
func (inst *PlayApp) renderGuideAdapted(in *paneInput, form *paneForm, choices []formatChoice, g *paneGuide) {
	ids := inst.ids
	picks := make([]formatPick, 0, len(choices))
	for _, ch := range choices {
		if from := g.picks[ch.Column]; from != "" {
			picks = append(picks, formatPick{Column: ch.Column, From: from, Counts: ch.Counts})
		}
	}
	if len(picks) < len(choices) {
		text := "Choose the columns above, and your query is adapted to them here."
		if len(choices) == 1 {
			text = "Choose the column above, and your query is adapted to it here."
		}
		c.Label(text).Wrap().Send()
		return
	}
	g.adapt(inst.sql, in, form, picks)
	if g.adaptErr != "" {
		c.Label("The query cannot be adapted: " + g.adaptErr).Wrap().Send()
		return
	}
	if c.Button(ids.PrepareStr("adapt"), c.Atoms().Text("Put the adapted query in the editor").Keep()).
		Kind(c.ButtonKindPrimary).SendResp().HasPrimaryClicked() {
		inst.guideReplace(g.adapted)
	}
	c.CodeView(ids.PrepareStr("adapted"), codeview.PrepareSql(g.adapted)).Wrap().Send()
}

// adapt writes the statement for the picks, once per change of its inputs.
func (inst *paneGuide) adapt(sql string, in *paneInput, form *paneForm, picks []formatPick) {
	var key strings.Builder
	key.WriteString(form.Name + "\x00" + sql)
	for _, p := range picks {
		key.WriteString("\x00" + p.Column + "\x00" + p.From)
	}
	if inst.adaptedKey == key.String() {
		return
	}
	inst.adaptedKey, inst.adaptErr = key.String(), ""
	out, err := adaptSql(sql, in, form, inst.from, picks)
	if err != nil {
		out, inst.adaptErr = "", err.Error()
	}
	inst.adapted = out
}

// renderGuideExamples offers each form's example. A form the guide is not
// about brings its columns with it.
func (inst *PlayApp) renderGuideExamples(in *paneInput, shown *paneForm, have *arrow.Schema) {
	ids := inst.ids
	for i := range in.Forms {
		form := &in.Forms[i]
		if form.Example == "" {
			continue
		}
		title := "Show an example"
		if form.Name != "" {
			title += ": " + form.Name
		}
		for range c.IdScope(ids.PrepareSeq(uint64(i))) {
			for range c.CollapsingHeader(ids.PrepareStr("example"), c.WidgetText().Text(title).Keep()).KeepIter() {
				if form != shown {
					c.Label(form.Row).Wrap().Send()
					inst.renderGuideColumns(form, have, nil, nil)
				}
				c.Label("It brings its own rows and runs on any server.").Send()
				if c.Button(ids.PrepareStr("use"), c.Atoms().Text("Put the example in the editor").Keep()).
					SendResp().HasPrimaryClicked() {
					inst.guideReplace(form.Example)
				}
				c.CodeView(ids.PrepareStr("sql"), codeview.PrepareSql(form.Example)).Wrap().Send()
			}
		}
	}
}

// renderGuideOptional names the CTEs the pane reads besides, folded: they
// decorate a picture that has to draw first.
func (inst *PlayApp) renderGuideOptional(format *paneFormat, inputs map[ChannelID]channelInput) {
	ids := inst.ids
	for i := range format.Inputs {
		in := &format.Inputs[i]
		if in.Required {
			continue
		}
		form := &in.Forms[0]
		for range c.IdScope(ids.PrepareStr("optional-" + string(in.Channel))) {
			for range c.CollapsingHeader(ids.PrepareStr("fold"),
				c.WidgetText().Text("It also reads a CTE named "+string(in.Cte)).Keep()).KeepIter() {
				c.Label(form.Row).Wrap().Send()
				inst.renderGuideColumns(form, inputs[in.Channel].schema, nil, nil)
				c.CodeView(ids.PrepareStr("sql"), codeview.PrepareSql(form.Hint)).Wrap().Send()
			}
		}
	}
}

// guideReplace puts a guide's statement in the editor and remembers what it
// replaced. A second replacement keeps the reader's own query as the one to
// go back to.
func (inst *PlayApp) guideReplace(sql string) {
	before := inst.sql
	if inst.guideSwap.after != "" && inst.guideSwap.after == inst.sql {
		before = inst.guideSwap.before
	}
	inst.guideSwap = guideSwap{before: before, after: sql}
	inst.ReplaceSql(sql)
}

// renderGuideReturn offers the replaced query back while the editor holds
// the guide's, above the pane whether or not it draws.
func (inst *PlayApp) renderGuideReturn(pane PanelID) {
	if inst.guideSwap.after == "" || inst.guideSwap.after != inst.sql {
		return
	}
	text := "The editor holds the guide's query."
	if strings.TrimSpace(inst.sql) != strings.TrimSpace(inst.lastSentSql) {
		text += " Press Run to draw it."
	}
	for range c.Horizontal().KeepIter() {
		if c.Button(inst.ids.PrepareStr("guide-return-"+string(pane)), c.Atoms().Text("Put my query back").Keep()).
			Kind(c.ButtonKindTertiary).SendResp().HasPrimaryClicked() {
			inst.ReplaceSql(inst.guideSwap.before)
			inst.guideSwap = guideSwap{}
		}
		c.Label(text).Send()
	}
}
