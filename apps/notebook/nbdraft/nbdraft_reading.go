package nbdraft

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdlint"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// reading is what the window knows of one text without a server: the
// notebook it reads as, what is wrong with it as a draft, and its prose's
// lint findings. It is computed once per revision, in time linear in the
// text.
type Reading struct {
	Rev  int
	Text string
	// Nb is nil for an empty text and for one that cannot be read.
	Nb *mdnotebook.Notebook
	// ReadErr is why the text is not a notebook at all: frontmatter that
	// is not YAML, or a format this build does not read.
	ReadErr  string
	Problems []string
	Findings []mdlint.Finding
	// Records are the names of its records, in document order.
	Records []string
}

// underscored is a name line under a fence, spelled as SQL would spell it. It
// is not a block id, so the query above it stays prose.
var underscored = regexp.MustCompile("(?m)^(?:```+|~~~+)[ \\t]*\n(?:[ \\t]*\n)*\\^([A-Za-z0-9-]*_[A-Za-z0-9_-]*)[ \\t]*$")

var linter = mdlint.NewDefaultLinter()

// baseRenderers are the renderers the cell stack draws itself.
var baseRenderers = []string{notebookview.RendererKV, mdnotebook.RendererTable}

// KnownRenderers is every renderer a presentation cell may name in this
// build, sorted.
func KnownRenderers() (names []string) {
	seen := make(map[string]bool)
	for _, n := range append(append([]string(nil), baseRenderers...), notebookview.RegisteredRenderers()...) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return
}

// formats is the catalog a figure's and a column's format are resolved in:
// the one the notebook is drawn with.
var formats = sync.OnceValue(gloss.Default)

// FormatProblem is why a format token, as a figure's link title holds it,
// cannot be applied; "" when it can, and for no token.
func FormatProblem(token string) (why string) {
	if token == "" {
		return ""
	}
	// A column of that format is how the catalog words its refusal, with
	// the formats it knows.
	if d, declared := formats().ParseColumn("v" + gloss.Sep + token); !declared {
		return "it is not a format's name, which has a slash, as gloss/duration"
	} else if d.Reason != "" {
		return d.Reason
	}
	return ""
}

// ColumnFormatProblem is why the format a column's name declares cannot be
// applied; "" when it can, and for a column that declares none.
func ColumnFormatProblem(column string) (why string) {
	if d, declared := formats().ParseColumn(column); declared {
		return d.Reason
	}
	return ""
}

// read takes text apart as revision rev.
func Read(rev int, text string) (r *Reading) {
	r = &Reading{Rev: rev, Text: text}
	if text == "" {
		return
	}
	nb, err := mdnotebook.Read([]byte(text))
	if err != nil {
		r.ReadErr = err.Error()
		r.Problems = []string{"the text cannot be read as a notebook: " + r.ReadErr}
		return
	}
	r.Nb = nb
	r.Findings = linter.LintSource([]byte(text))
	renderers := KnownRenderers()
	names := make(map[string]bool)
	for i := range nb.Cells {
		if cell := &nb.Cells[i]; cell.Kind == mdnotebook.CellKindRecord {
			names[cell.Name] = true
			r.Records = append(r.Records, cell.Name)
		}
	}
	at := func(i int) string {
		if i < 0 {
			return "frontmatter: "
		}
		return "cell " + strconv.Itoa(i) + ": "
	}
	// A draft stores nothing, so a record with no stored result is its
	// ordinary state and not a problem; Read marks those by their record.
	for _, p := range nb.Problems {
		if p.Record == "" {
			r.Problems = append(r.Problems, at(p.Cell)+p.Text)
		}
	}
	for _, v := range nb.Vals {
		if !names[v.Record] {
			r.Problems = append(r.Problems, at(v.Cell)+"the figure "+v.Record+"."+v.Column+" names a record the text has no cell for")
		}
		if why := FormatProblem(v.Gloss); why != "" {
			r.Problems = append(r.Problems, at(v.Cell)+"the figure "+v.Record+"."+v.Column+" asks for the format “"+v.Gloss+"”, which cannot be applied: "+why+". list_formats describes the formats there are")
		}
	}
	for i := range nb.Cells {
		cell := &nb.Cells[i]
		if cell.Kind == mdnotebook.CellKindProse {
			for _, m := range underscored.FindAllStringSubmatch(nb.Text(i), -1) {
				r.Problems = append(r.Problems, at(i)+"the line ^"+m[1]+" names no record: a name after ^ is of letters, digits and hyphens. Write ^"+
					strings.ReplaceAll(m[1], "_", "-")+"; SQL reads the record as "+strings.ReplaceAll(m[1], "-", "_"))
			}
		}
		if cell.Kind == mdnotebook.CellKindPresentation && !slices.Contains(renderers, cell.Renderer) {
			r.Problems = append(r.Problems, at(i)+"no renderer is named "+cell.Renderer+", so the cell is drawn as a table; list_renderers names the ones there are")
		}
	}
	// Whether the records make one buffer and only read is the pane's to
	// say, off the frame (LiveState.Refusal): it parses every statement.
	if len(r.Records) == 0 {
		r.Problems = append(r.Problems, "the text has no record: a notebook's data comes from a record cell, a sql fence followed by a line ^its-name, with a hyphen where SQL reads an underscore")
	}
	return
}
