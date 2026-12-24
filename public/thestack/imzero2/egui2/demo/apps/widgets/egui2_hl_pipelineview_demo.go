package widgets

import (
	"github.com/dustin/go-humanize"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pipelineview"
	pview "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pipelineview/view"
)

// Demonstrates the pipeline-schematic widget (ADR-0119): a shell-style
// pipeline laid out by grid recursion over its series/parallel stage tree —
// spine left-to-right, stderr below, config above, written artifacts as
// glyph leaves — rendered through the existing painter. Deterministic, so
// the demo is registered without DemoFlagNonDeterministic.

const pipelineViewDemoIDBase uint64 = 0x91f3a57bd2000000

type pipelineViewDemoState struct {
	layout   *pipelineview.Layout
	layoutW  float32 // the pane width layout was made for
	err      error
	selected string
	volumes  bool
}

func init() {
	registry.Register(registry.Demo{
		Name:        "pipelineview",
		Category:    "Charts & plots",
		Title:       "pipeline schematic",
		Stage:       [2]float32{980, 560},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindUX,
		Description: "Schematic pipeline (`a | b | c` with side ports): stages on a straight spine, stderr dropping south, config entering north, written files as document glyphs, plus a skip edge (top lane) and a dashed feedback edge (bottom lane). Layout is deterministic grid recursion over the stage tree — no graph engine. The volume overlay (ADR-0119 §SD5) thickens each edge by the bytes it carries, on a square-root curve: this is a schematic, not a Sankey, so the width orders and emphasises rather than measuring — and an edge with no volume keeps its default width, since 0 means unknown. A spine wider than the pane wraps into rows. Point at a stage, a port or a line for its name and what it carries; click a stage to select it.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			return &pipelineViewDemoState{volumes: true}
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			demoPipelineView(ids, state.(*pipelineViewDemoState))
		},
		SourceFunc: demoPipelineView,
	})
}

// shellPipelineModel is the canned ADR-0119 M2 pipeline: a four-column spine
// with one parallel group, a north config file, south stderr/artifact
// leaves, an east store sink, a labelled skip edge and a dashed feedback
// edge. The same model is pinned by the layout golden test.
func shellPipelineModel() pipelineview.Pipeline {
	return pipelineview.Pipeline{
		Root: pipelineview.Group{Children: []pipelineview.Element{
			pipelineview.Stage{ID: "fetch", Label: "fetch (curl)", Ports: []pipelineview.Port{
				{Name: "auth", Class: pipelineview.PortConfig},
			}},
			pipelineview.Stage{ID: "decompress", Label: "gunzip"},
			pipelineview.Group{Par: true, Children: []pipelineview.Element{
				pipelineview.Stage{ID: "transform", Label: "transform (jq)", Ports: []pipelineview.Port{
					{Name: "stderr", Class: pipelineview.PortDiagnostic},
					{Name: "rejects", Class: pipelineview.PortArtifact},
				}},
				pipelineview.Stage{ID: "stats", Label: "stats (awk)"},
			}},
			pipelineview.Stage{ID: "load", Label: "load (ch-client)", Ports: []pipelineview.Port{
				{Name: "stderr", Class: pipelineview.PortDiagnostic},
			}},
		}},
		Endpoints: []pipelineview.Endpoint{
			{ID: "netrc", Label: "~/.netrc", Kind: pipelineview.EndpointFile},
			{ID: "errlog", Label: "errors.log", Kind: pipelineview.EndpointFile},
			{ID: "rejfile", Label: "rejects.jsonl", Kind: pipelineview.EndpointFile},
			{ID: "journald", Label: "journald", Kind: pipelineview.EndpointStream},
			{ID: "warehouse", Label: "warehouse", Sublabel: "localhost:9000", Kind: pipelineview.EndpointStore},
		},
		Edges: []pipelineview.Edge{
			{From: pipelineview.Ref{Endpoint: "netrc"}, To: pipelineview.Ref{Stage: "fetch", Port: "auth"}},
			{From: pipelineview.Ref{Stage: "transform", Port: "stderr"}, To: pipelineview.Ref{Endpoint: "errlog"}, Volume: 12 << 10},
			{From: pipelineview.Ref{Stage: "transform", Port: "rejects"}, To: pipelineview.Ref{Endpoint: "rejfile"}, Label: "rejected rows", Volume: 44 << 20},
			{From: pipelineview.Ref{Stage: "load", Port: "stderr"}, To: pipelineview.Ref{Endpoint: "journald"}, Volume: 3 << 10},
			{From: pipelineview.Ref{Stage: "load"}, To: pipelineview.Ref{Endpoint: "warehouse"}, Volume: 1 << 30},
			// Declaring an adjacency explicitly routes exactly as the implied
			// spine edge does, but carries a volume — the only way to weight
			// the spine, since implied edges have no caller to take one from.
			{From: pipelineview.Ref{Stage: "fetch"}, To: pipelineview.Ref{Stage: "decompress"}, Volume: 512 << 20},
			{From: pipelineview.Ref{Stage: "decompress"}, To: pipelineview.Ref{Stage: "transform"}, Volume: 3 << 30},
			{From: pipelineview.Ref{Stage: "decompress"}, To: pipelineview.Ref{Stage: "stats"}, Volume: 3 << 30},
			{From: pipelineview.Ref{Stage: "transform"}, To: pipelineview.Ref{Stage: "load"}, Volume: 980 << 20},
			{From: pipelineview.Ref{Stage: "stats"}, To: pipelineview.Ref{Stage: "load"}, Volume: 2 << 20},
			{From: pipelineview.Ref{Stage: "fetch"}, To: pipelineview.Ref{Stage: "load"}, Label: "manifest"},
			{From: pipelineview.Ref{Stage: "load"}, To: pipelineview.Ref{Stage: "fetch"}, Label: "retry"},
		},
	}
}

func demoPipelineView(ids *c.WidgetIdStack, st *pipelineViewDemoState) {
	// Responsive width: the pane's, from this demo's own seq-keyed probe (one
	// frame behind; absent until the first lands). Not CaptureAvailableSize —
	// one process-wide slot, last capture of the frame wins, so a gallery
	// showing two probing demos sizes each by the other.
	availW, _, availOk := c.CapturePaneSize(demoProbeSeq(ids, "pipelineview-demo", "pane"))
	paneW := float32(940)
	if availOk && availW > 16 {
		paneW = float32(int(availW - 8))
	}
	// The model is static; the layout follows the width, since a spine wider
	// than its pane wraps into rows.
	if st.layoutW != paneW {
		st.layoutW = paneW
		st.layout, st.err = pipelineview.Compute(shellPipelineModel(), pipelineview.LayoutOpts{
			MeasureText: pview.MeasureText, MaxWidth: float64(paneW),
		})
	}
	if st.err != nil {
		c.Label("The pipeline cannot be laid out: " + st.err.Error()).Send()
		return
	}

	c.Checkbox(ids.PrepareStr("pv-volumes"), st.volumes, "Line width by bytes carried").SendRespVal(&st.volumes)
	c.AddSpace(padInner())

	var edgeWidth func(from string, to string, volume float64) (float32, bool)
	if st.volumes {
		edgeWidth = pview.VolumeWidth(st.layout, 0, 0)
	}
	_, canvasH := pview.Size(st.layout, paneW)
	res := pview.Render(pipelineViewDemoIDBase, st.layout, pview.RenderOpts{
		CanvasW:      paneW,
		CanvasH:      canvasH,
		EdgeWidth:    edgeWidth,
		Selected:     st.selected,
		Focusable:    true,
		FormatVolume: pipelineViewDemoBytes,
	})
	switch {
	case res.Clicked != "" && res.Clicked != st.selected:
		st.selected = res.Clicked
	case res.Clicked != "" || res.BackgroundClicked:
		st.selected = ""
	}

	c.AddSpace(padInner())
	if st.selected == "" {
		c.Label("Click a stage or a file to list what it takes and gives; point at a line for what it carries.").Wrap().Send()
		return
	}
	c.LabelAtoms(c.Atoms().BeginRichText(st.layout.LabelOf(st.selected)).Strong().End().Keep()).Send()
	in, out := st.layout.Links(st.selected)
	for _, l := range in {
		c.Label("from " + pipelineViewDemoLink(l)).Send()
	}
	for _, l := range out {
		c.Label("to " + pipelineViewDemoLink(l)).Send()
	}
}

func pipelineViewDemoBytes(volume float64) (text string) {
	return humanize.IBytes(uint64(volume))
}

func pipelineViewDemoLink(l pipelineview.Link) (text string) {
	text = l.Label
	if l.Via != "" {
		text += " (" + l.Via + ")"
	}
	if l.Volume > 0 {
		text += " · " + pipelineViewDemoBytes(l.Volume)
	}
	return
}
