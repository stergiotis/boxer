package notebook

import (
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// A query that is one row of constants holds what the notebook's other
// queries are asked about: a region, a first day, a threshold. Folded, it is
// drawn as a field for each, and a changed one is written into its statement
// and run together with the queries that read it (ADR-0442).

const (
	// addedConstants asks for a query of constants where a cell is added.
	addedConstants   = "constants"
	constantsStarter = "SELECT 'emea' AS region, toDate('2026-11-01') AS since"
)

// constantsShown is one such query as its fields show it.
type constantsShown struct {
	// body is the statement row was read from, nil for another kind of
	// query.
	body string
	row  *mdnotebook.Constants
	// fields hold what is typed until the field is left; typing names the
	// one with the keyboard.
	fields map[string]*formText
	typing string
	// ticked takes the box's own value, which the click already says.
	ticked bool
}

// constantsOf reads the query of key, once per text it has.
func (inst *cellStack) constantsOf(key uint64, cell *mdnotebook.Cell) (shown *constantsShown) {
	shown = inst.constants[key]
	if shown == nil {
		if inst.constants == nil {
			inst.constants = make(map[uint64]*constantsShown)
		}
		shown = &constantsShown{fields: make(map[string]*formText)}
		inst.constants[key] = shown
	} else if shown.body == cell.Body {
		return
	}
	shown.body, shown.row = cell.Body, nil
	if row, ok := mdnotebook.ReadConstants(cell.Body); ok {
		shown.row = row
	}
	return
}

// foldConstants folds the query of key when it is one of constants: its
// fields are the way to read and change it, where another query that was
// just written stays in sight.
func (inst *cellStack) foldConstants(key uint64) {
	i := inst.indexOf(key)
	if i < 0 || inst.nb.Cells[i].Kind != mdnotebook.CellKindRecord {
		return
	}
	if _, ok := mdnotebook.ReadConstants(inst.nb.Cells[i].Body); ok {
		delete(inst.unfolded, key)
	}
}

func (inst *constantsShown) field(name string, value string) (f *formText) {
	f = inst.fields[name]
	if f == nil {
		f = &formText{}
		inst.fields[name] = f
	}
	if f.of != value {
		f.text, f.of = value, value
	}
	return
}

var constantWidth = map[mdnotebook.ConstantKindE]float32{
	mdnotebook.ConstantKindText: 150, mdnotebook.ConstantKindNumber: 90, mdnotebook.ConstantKindDate: 100, mdnotebook.ConstantKindTime: 160,
}

// renderConstants draws the fields of a query of constants, into the row the
// caller has open.
func (inst *cellStack) renderConstants(key uint64, shown *constantsShown) {
	left := shown.typing
	typing := ""
	for i, v := range shown.row.Values {
		for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
			for range c.Horizontal().KeepIter() {
				if v.Kind == mdnotebook.ConstantKindBool {
					if c.Checkbox(inst.ids.PrepareStr("value"), v.Text == "true", v.Name).SendRespVal(&shown.ticked).HasPrimaryClicked() {
						inst.taken = true
						flipped := "true"
						if v.Text == "true" {
							flipped = "false"
						}
						inst.do = func() { inst.setConstant(key, v.Name, flipped) }
					}
					continue
				}
				small(v.Name)
				f := shown.field(v.Name, v.Text)
				resp := c.TextEdit(inst.ids.PrepareStr("value"), f.text, false).AccessibleName(v.Name).DesiredWidth(constantWidth[v.Kind]).SendRespVal(&f.text)
				if resp.HasFocus() {
					typing = v.Name
				}
				if resp.HasFocus() || resp.HasPrimaryClicked() {
					inst.taken, inst.typing = true, true
				}
			}
		}
	}
	shown.typing = typing
	if left == "" || typing == left {
		return
	}
	if f := shown.fields[left]; f != nil && f.text != f.of {
		text := f.text
		inst.do = func() {
			if !inst.setConstant(key, left, text) {
				f.text = f.of
			}
		}
	}
}

// setConstant writes one value into the query of key as the person's change,
// and runs what it is a change to.
func (inst *cellStack) setConstant(key uint64, name string, text string) (set bool) {
	if !inst.closeCell() {
		return
	}
	query, err := inst.writeConstant(key, name, text)
	switch {
	case err != nil:
		inst.say("Nothing was changed: " + errorBrief(err))
		return false
	case inst.runBusy():
		inst.say(name + " is changed. A run is under way; run again when it is done.")
	default:
		inst.ask(query)
	}
	return true
}

// writeConstant writes one value into the query of key as the person's
// change, and gives the query's name.
func (inst *cellStack) writeConstant(key uint64, name string, text string) (query string, err error) {
	i := inst.indexOf(key)
	if i < 0 {
		return "", eh.Errorf("the query is gone")
	}
	cell := &inst.nb.Cells[i]
	row, ok := mdnotebook.ReadConstants(cell.Body)
	if !ok {
		return "", eh.Errorf("the query is no longer a row of values")
	}
	statement, err := row.With(name, text)
	if err != nil {
		return "", err
	}
	out, err := mdnotebook.ReplaceCell(inst.nb, i, mdnotebook.CellSpec{Kind: mdnotebook.CellKindRecord, Name: cell.Name, Text: statement})
	if err != nil {
		return "", err
	}
	query = cell.Name
	_, err = inst.changeText(thePerson, string(out), "")
	return
}

// settleConstant writes the value of the field that has the keyboard, for a
// command that is of the notebook as the person sees it. It runs nothing.
func (inst *cellStack) settleConstant() (err error) {
	for key, shown := range inst.constants {
		f := shown.fields[shown.typing]
		if f == nil || f.text == f.of {
			continue
		}
		name := shown.typing
		// Not written again when the field is left.
		shown.typing = ""
		if _, err = inst.writeConstant(key, name, f.text); err != nil {
			f.text = f.of
			return
		}
		f.of = f.text
	}
	return
}
