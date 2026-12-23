package play

import (
	"slices"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
)

// play_ops_pane_format.go is describe_pane (ADR-0436 (proposed) §SD4): the
// declared format of a pane, and how the result it is fed stands against it.

const opDescribePane = "describe_pane"

// DescribePaneArgs is describe_pane's argument.
type DescribePaneArgs struct {
	Pane string `desc:"the pane id, as list_panes names it"`
}

// PaneFormatColumn is one column a pane reads.
type PaneFormatColumn struct {
	Name     string      `desc:"the column's name, as the query has to alias it; for a prefix, what the name starts with"`
	OrName   string      `json:",omitzero" desc:"a second name the pane reads it under"`
	Prefix   bool        `json:",omitzero" desc:"true for a family of columns: the name followed by a label of your own"`
	AnyName  bool        `json:",omitzero" desc:"true when any name will do: every column of the kind that no named column takes"`
	Kind     formatKindE `desc:"what its values have to be"`
	Required bool        `json:",omitzero" desc:"true when the pane draws nothing without it"`
	Doc      string      `desc:"what the pane does with it"`
	// Fit is how the column stands against the result at hand.
	Fit        columnFitE `desc:"how it stands against the result the pane is fed now; missing as well when there is no result yet"`
	Found      []string   `json:",omitzero" desc:"the result's columns that fill it, or the one of the wrong kind"`
	Candidates []string   `json:",omitzero" desc:"for a missing required column, what the query could alias to it: the result's columns, in the cast their type needs"`
}

// PaneFormatForm is one way a pane reads an input.
type PaneFormatForm struct {
	Name     string             `json:",omitzero" desc:"the form's name, when the input has several"`
	PickedBy string             `json:",omitzero" desc:"the column whose presence picks this form over the others"`
	Row      string             `desc:"what one row is"`
	Columns  []PaneFormatColumn `desc:"the columns it reads"`
	Shape    string             `desc:"the shortest query of the shape, over a table t of your own"`
	Example  string             `json:",omitzero" desc:"a statement that brings its own rows and draws on any server"`
}

// PaneFormatInput is one thing a pane reads.
type PaneFormatInput struct {
	Cte      string           `json:",omitzero" desc:"the CTE the pane reads by name; empty for the result itself"`
	Required bool             `json:",omitzero" desc:"true when the pane draws nothing without it"`
	Present  bool             `json:",omitzero" desc:"for a CTE, true when the last run's query has it; its columns are then the pane's to judge, and list_panes gives the verdict"`
	Forms    []PaneFormatForm `desc:"the ways the pane reads it"`
}

// PaneDescription is describe_pane's result.
type PaneDescription struct {
	Pane   string            `desc:"the pane"`
	Draws  string            `desc:"the picture it draws"`
	Inputs []PaneFormatInput `desc:"what it reads"`
}

// snapshotFormats is the declared formats by pane id. The declarations are
// package values nothing writes, so a query may read them off the render
// goroutine.
func snapshotFormats(p *PlayApp) (out map[string]*paneFormat, undeclared []string) {
	out = make(map[string]*paneFormat, 4)
	for _, spec := range p.tabs.all() {
		if spec.Panel == nil {
			continue
		}
		if fp, ok := spec.Panel.(formattedPanelI); ok {
			out[spec.ID] = fp.Format()
		} else {
			undeclared = append(undeclared, spec.ID)
		}
	}
	return
}

func addPaneFormatOp(s *appops.Set[*PlayLauncher, opsSnap]) {
	// Untrusted: the result's column names are the data's.
	appops.Query(s, app.OperationSpec{Name: opDescribePane, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "describe the format a pane draws, before or after a run: the columns or CTEs it reads, their kinds, an example, and which of them the current result lacks",
		Reads:   []string{opsResPanes, opsResResult, opsResSql}, Agents: true, Untrusted: true,
		Follows: []string{"alias the query's columns to the names it gives, set_sql, run, then show_pane"}},
		func(sn opsSnap, in DescribePaneArgs) (PaneDescription, error) {
			if !sn.mounted {
				return PaneDescription{}, app.RefuseOperation("the window has not mounted")
			}
			return describePane(&sn, in.Pane)
		})
}

func describePane(sn *opsSnap, pane string) (out PaneDescription, err error) {
	format, ok := sn.formats[pane]
	if !ok {
		if slices.Contains(sn.unformatted, pane) {
			return out, app.RefuseOperation("pane " + pane + " takes any result, so it has no format to describe")
		}
		return out, app.RefuseOperation("no pane " + pane + " draws a result; list_panes names the panels")
	}
	read := ResultArgs{Pane: pane}
	if _, frameless := sn.results.frameless[pane]; frameless {
		read = ResultArgs{}
	}
	var from *arrow.Schema
	if lr, rErr := sn.results.read(read.Pane, read.Node); rErr == nil {
		from = lr.schema
		lr.release()
	}
	out = PaneDescription{Pane: pane, Draws: format.Draws}
	for i := range format.Inputs {
		out.Inputs = append(out.Inputs, describeInput(&format.Inputs[i], from, sn.results.nodes))
	}
	return
}

// describeInput copies one declared input, with each column's standing. A
// CTE's own columns are not read here: when the query has the CTE, only the
// pane has seen them.
func describeInput(in *paneInput, from *arrow.Schema, nodes []string) (out PaneFormatInput) {
	out = PaneFormatInput{Cte: string(in.Cte), Required: in.Required}
	have := from
	if in.Cte != "" {
		have = nil
		out.Present = slices.Contains(nodes, string(in.Cte))
	}
	for i := range in.Forms {
		form := &in.Forms[i]
		f := PaneFormatForm{Name: form.Name, PickedBy: form.Mark, Row: form.Row, Shape: form.Hint, Example: form.Example}
		for k := range form.Columns {
			col := &form.Columns[k]
			state, names := form.fit(col, have)
			d := PaneFormatColumn{Name: col.Name, OrName: col.Or, Prefix: col.Prefix, AnyName: col.Open, Kind: col.wants(),
				Required: col.Required, Doc: col.Doc, Fit: state, Found: names}
			if col.Required && state != columnFound && !out.Present {
				for _, name := range form.candidates(col, from) {
					d.Candidates = append(d.Candidates, col.expr(from, name))
				}
			}
			f.Columns = append(f.Columns, d)
		}
		out.Forms = append(out.Forms, f)
	}
	return
}
