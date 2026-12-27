package notebook

import (
	"slices"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// shownAs is a renderer as a person reads it: its name in a menu and in a
// sentence. The text of a notebook keeps the short name.
type shownAs struct {
	renderer string
	label    string
	noun     string
}

// usualRenderers fit most results, and are offered first; the others are read
// by what they show: trends, parts, flows, items, places, risks.
var usualRenderers = []shownAs{
	{mdnotebook.RendererTable, "Table", "table"},
	{"chart", "Chart", "chart"},
	{"series", "Time series", "time series"},
	{notebookview.RendererKV, "Names and values", "names and values"},
}

var otherRenderers = []shownAs{
	{"dist", "Distribution", "distribution"},
	{"timeline", "Timeline", "timeline"},
	{"marks", "Marks on a time axis", "marks"},
	{"treemap", "Treemap", "treemap"},
	{"icicle", "Icicle", "icicle"},
	{"files", "Files", "files"},
	{"sankey", "Sankey", "Sankey"},
	{"network", "Network, ranked", "network"},
	{"graphview", "Network, free", "network"},
	{"kanban", "Board", "board"},
	{"world", "World map", "world map"},
	{"points", "Places on a map", "map of places"},
	{"bowtie", "Bow-tie", "bow-tie"},
	{"riskmatrix", "Risk matrix", "risk matrix"},
	{"tolerance", "Impact tolerance", "impact tolerance"},
}

// offeredRenderers are the ones of this build, the usual ones apart. One this
// package has no words for, another module's, comes last under its own name.
func offeredRenderers() (usual []shownAs, others []shownAs) {
	known := nbdraft.KnownRenderers()
	take := func(from []shownAs) (out []shownAs) {
		for _, s := range from {
			if i := slices.Index(known, s.renderer); i >= 0 {
				out, known = append(out, s), slices.Delete(known, i, i+1)
			}
		}
		return
	}
	usual, others = take(usualRenderers), take(otherRenderers)
	for _, r := range known {
		others = append(others, shownAs{r, r, r})
	}
	return
}

// rendererNoun is the renderer in a sentence: "the bow-tie".
func rendererNoun(renderer string) string {
	for _, from := range [][]shownAs{usualRenderers, otherRenderers} {
		for _, s := range from {
			if s.renderer == renderer {
				return s.noun
			}
		}
	}
	return renderer
}
