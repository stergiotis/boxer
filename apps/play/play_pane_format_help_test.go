package play

import (
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateFormatsPage = flag.Bool("update", false, "rewrite help/"+helpFormatsDoc+".md from the declared formats")

const formatsPageHead = `---
type: reference
audience: end-user
status: draft
title: What each pane draws
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# What each pane draws

A result pane draws results of one shape. This page lists, per pane, what one
row stands for and which columns it reads. A pane that cannot draw the result
in front of you shows the same list in its tab, with what is missing, and
offers to adapt your query or to show an example. An agent reads it with
` + "`describe_pane`" + `.

A column is found by its name, so ` + "`AS`" + ` in the query is how a result is fitted
to a pane. Where the page says *any name*, a column is found by its type
instead. A plain ` + "`DateTime`" + ` reaches the panes as a whole number, so a time column
has to be a ` + "`DateTime64`: `toDateTime64(ts, 3)`" + `.

The Table, Detail, Schema and Projection panes take any result and are not
listed. The page is written from the panes' own declarations, and a test keeps
the two equal.
`

// formatsPage writes the page of formats from the declarations.
func formatsPage(titles map[PanelID]string) string {
	b := &strings.Builder{}
	b.WriteString(formatsPageHead)
	for _, p := range formattedPanels {
		f := p.Format()
		b.WriteString("\n## " + titles[p.ID()] + "\n\n" + f.Draws + " Pane id: `" + string(p.ID()) + "`.\n")
		for i := range f.Inputs {
			in := &f.Inputs[i]
			for j := range in.Forms {
				form := &in.Forms[j]
				var lead []string
				if in.Cte != "" {
					cte := "From a CTE named `" + string(in.Cte) + "`"
					if !in.Required {
						cte += ", which may be left out"
					}
					lead = append(lead, cte+".")
				}
				if form.Name != "" {
					as := "Read as **" + form.Name + "**"
					if form.Mark != "" {
						as += " when the result has `" + form.Mark + "`"
					}
					lead = append(lead, as+".")
				}
				b.WriteString("\n" + strings.Join(append(lead, form.Row), " ") + "\n\n")
				b.WriteString("| Column | Type | Needed | What it is |\n| --- | --- | --- | --- |\n")
				for k := range form.Columns {
					col := &form.Columns[k]
					name := "`" + col.label() + "`"
					switch {
					case col.Open:
						name = "*any name*"
					case col.Or != "":
						name = "`" + col.Name + "` or `" + col.Or + "`"
					}
					needed := ""
					if col.Required {
						needed = "yes"
					}
					b.WriteString("| " + name + " | " + col.Kind.String() + " | " + needed + " | " + col.Doc + " |\n")
				}
				// A CTE on its own is no statement, and a sql fence has to parse.
				lang := "sql"
				if in.Cte != "" && !strings.HasPrefix(form.Hint, "WITH ") {
					lang = "text"
				}
				b.WriteString("\n```" + lang + "\n" + form.Hint + "\n```\n")
			}
		}
	}
	return b.String()
}

// The help page of formats is what the declarations say (ADR-0436
// (proposed) §SD5). Run with -update after changing one.
func TestFormatsPageMatchesTheDeclarations(t *testing.T) {
	l, _ := opsLauncher(t)
	titles := map[PanelID]string{}
	for _, spec := range l.inner.tabs.all() {
		if spec.Panel != nil {
			titles[spec.Panel.ID()] = spec.Title
		}
	}
	for _, p := range formattedPanels {
		require.NotEmpty(t, titles[p.ID()], p.ID())
	}
	const path = "help/" + helpFormatsDoc + ".md"
	page := formatsPage(titles)
	if *updateFormatsPage {
		require.NoError(t, os.WriteFile(path, []byte(page), 0o644))
	}
	have, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, page, string(have), "run: go test ./apps/play -run TestFormatsPage -update")
}
