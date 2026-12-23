package play

import (
	"fmt"
	"strings"

	"github.com/dustin/go-humanize"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// play_projection_controls.go draws what stands above the Projection's
// picture: a row of commands, a line that reads the run, and one fold with
// every setting. The dock leaf the tab opens in is a few hundred points high
// in a small window, so what is always there is kept to what the person needs
// while looking at the picture (keelson-app L5, keelson-ux V1).

// projectionGestureHint names what the pointer does on the graph.
const projectionGestureHint = "click a node to select its row; drag pans or moves a node, ctrl+scroll zooms"

// projectionHintMinWidth is the pane width the hint fits beside the readout
// in; a narrower pane has it on Fit's hover alone.
const projectionHintMinWidth = 760

// projectionFigurePaneFill is the graph's box: the shared pane rule with a
// lower floor than the Graph pane's, since the picture is read by its
// clusters and carries no node labels that a short box would push together.
var projectionFigurePaneFill = paneFill{
	slack: 12, minW: 320, maxW: 1600, minH: 120,
	fallbackW: 760, fallbackH: 460,
}

// renderProjectionCommands draws the pane's first row: Compute or Cancel, or
// over a finished run which reading of it is shown, Fit and Publish.
func (inst *PlayApp) renderProjectionCommands(snap projectorSnapshot) {
	ids := inst.ids
	p := inst.projector
	for range c.HorizontalWrapped().KeepIter() {
		switch snap.status {
		case projectorStatusExtracting, projectorStatusRunning:
			c.Spinner().Size(14).Send()
			if c.Button(ids.PrepareStr("projectionCancel"),
				c.Atoms().Text("Cancel").Keep()).
				Kind(c.ButtonKindDanger).
				SendResp().HasPrimaryClicked() {
				// The person's Cancel goes through the catalog (ADR-0270 §SD6).
				inst.personCancelProjection()
			}
		case projectorStatusCancelling:
			// The button gives way to a label, so the click is seen to have
			// registered.
			c.Spinner().Size(14).Send()
			for rt := range c.RichTextLabel("Cancelling…") {
				rt.Weak()
			}
		case projectorStatusDone:
			// The run on screen is what Compute would give again, so Recompute
			// stands with the settings that would change it.
		default:
			inst.renderComputeButton("Compute projection", c.ButtonKindPrimary)
		}
		if snap.status != projectorStatusDone || snap.result == nil {
			continue
		}
		p.renderViewSelector()
		if p.show == projectionViewGraph {
			if c.Button(ids.PrepareStr("projectionFit"), c.Atoms().Text("Fit").Keep()).
				Kind(c.ButtonKindGhost).ReserveFrame().
				HoverText("Brings the whole graph into view. On the graph: " + projectionGestureHint + ".").
				SendResp().HasPrimaryClicked() {
				p.view.FitNow()
			}
		}
		if p.renderPublish != nil {
			p.renderPublish()
		}
	}
}

// renderComputeButton draws the button that starts a run with the settings as
// they stand.
func (inst *PlayApp) renderComputeButton(label string, kind c.ButtonKindE) {
	p := inst.projector
	if c.Button(inst.ids.PrepareStr("projectionCompute"),
		c.Atoms().Text(label).Keep()).
		Kind(kind).
		SendResp().HasPrimaryClicked() {
		// The person's Compute goes through the catalog, as an agent's does
		// (ADR-0270 §SD6).
		args := ComputeProjectionArgs{Neighbours: int32(p.params.K), MinCluster: int32(p.params.MinClusterSize), Features: p.params.FeatureSet.String()}
		playGesture(inst, opComputeProjection, args, func() { p.computeRequested, p.runTask = true, "" })
	}
}

// renderProjectionReadout draws the phase chip and, beside it, one line on
// what the pane holds: what Compute would do, what is running, what a run
// found, or why there is none.
func (inst *PlayApp) renderProjectionReadout(snap projectorSnapshot, nRows int64) {
	p := inst.projector
	for range c.HorizontalWrapped().KeepIter() {
		// fsmview chip + popup — clicking the chip pops the full
		// projector lifecycle (table / graph / history) so the operator
		// can see what states are reachable from Here and how often the
		// projector has cycled in this session.
		inst.projFSMWidget.Opts.Provenance.SampledAt = snap.startedAt
		inst.projFSMWidget.Render()
		switch snap.status {
		case projectorStatusExtracting, projectorStatusRunning, projectorStatusCancelling:
			c.Label(formatRunningLabel(snap)).Send()
		case projectorStatusFailed:
			c.Label(fmt.Sprintf("Projection failed: %s", snap.err)).Wrap().Send()
		case projectorStatusCancelled:
			c.Label("Projection cancelled.").Send()
		case projectorStatusDone:
			if snap.result != nil {
				c.Label(p.readout(snap.result, snap.totalRows)).Wrap().Send()
				// The width is the pane's, which this line does not change, so
				// showing the hint by it cannot flicker.
				if p.show == projectionViewGraph && p.paneW >= projectionHintMinWidth {
					for rt := range c.RichTextLabel(projectionGestureHint) {
						rt.Small().Weak()
					}
				}
			}
		default:
			c.Label(projectionIdleText(nRows)).Wrap().Send()
		}
	}
	if snap.status == projectorStatusIdle && snap.discarded {
		for rt := range c.RichTextLabel(projectionDiscardedNote) {
			rt.Small().Weak()
		}
	}
}

// projectionIdleText says what Compute would do with nRows rows.
func projectionIdleText(nRows int64) string {
	switch {
	case nRows < projectionMinRows:
		return fmt.Sprintf("A projection needs at least %d rows; this result has %s.", projectionMinRows, humanize.Comma(nRows))
	case nRows > projectionMaxRows:
		return fmt.Sprintf("%s rows. Compute takes a sample of %s, groups similar rows and draws them as a graph.",
			humanize.Comma(nRows), humanize.Comma(projectionMaxRows))
	}
	return humanize.Comma(nRows) + " rows. Compute groups similar rows and draws them as a graph."
}

// readout is the pane's line on a finished run: the rows, the clusters and,
// over the graph, how far its layout has got. What the run was computed with is the settings
// fold's label; statusLine is the long form get_projection returns.
func (inst *Projector) readout(res *projectionResult, totalRows int64) string {
	var b strings.Builder
	rows := int64(len(res.rows))
	if totalRows > rows {
		fmt.Fprintf(&b, "%s of %s rows, sampled", humanize.Comma(rows), humanize.Comma(totalRows))
	} else {
		fmt.Fprintf(&b, "%s rows", humanize.Comma(rows))
	}
	fmt.Fprintf(&b, " · %d %s, %s noise", res.clusters.NumClusters, plural(int(res.clusters.NumClusters), "cluster", "clusters"), humanize.Comma(int64(res.noise())))
	if res.graph.K > 0 && res.graph.K < res.params.K {
		fmt.Fprintf(&b, " · neighbours capped at %d", res.graph.K)
	}
	if inst.show != projectionViewGraph {
		return b.String()
	}
	switch m := inst.view.Metrics(); {
	case inst.paused:
		b.WriteString(" · paused")
	case inst.frozen:
		fmt.Fprintf(&b, " · stopped after %s steps, still moving", humanize.Comma(int64(m.Steps)))
	case inst.view.IsSettled():
		b.WriteString(" · settled")
	case m.Steps > 0:
		b.WriteString(" · settling")
	}
	return b.String()
}

// noise counts the rows HDBSCAN put in no cluster.
func (inst *projectionResult) noise() (n int) {
	for _, lb := range inst.clusters.Label {
		if lb < 0 {
			n++
		}
	}
	return
}

// settingsDiffer reports whether the next Compute would use other settings
// than the run on screen did.
func (inst *Projector) settingsDiffer(res *projectionResult) bool {
	return res != nil && inst.params != res.params
}

// settingsLabel names the settings fold by what it is set to, so that a
// closed fold still says how the picture was made.
func (inst *Projector) settingsLabel(res *projectionResult) string {
	s := fmt.Sprintf("Settings: %d neighbours, min cluster %d, %s features", inst.params.K, inst.params.MinClusterSize, inst.params.FeatureSet)
	if inst.settingsDiffer(res) {
		s += " (not in this run: Recompute applies them)"
	}
	return s
}

// renderProjectionSettings draws the fold with every setting: what the next
// Compute uses first, then, over a run, what changes the picture at once.
func (inst *PlayApp) renderProjectionSettings(snap projectorSnapshot) {
	ids := inst.ids
	p := inst.projector
	res := snap.result
	if snap.status != projectorStatusDone {
		res = nil
	}
	for range c.CollapsingHeader(ids.PrepareStr("projectionSettings"),
		c.WidgetText().Text(p.settingsLabel(res)).Keep()).KeepIter() {
		projectionSettingsRow("Next compute", func() {
			c.SliderF64(ids.PrepareStr("projectionK"), p.kKnob, 2, 50).Integer().Text("neighbours").SendRespVal(&p.kKnob)
			c.SliderF64(ids.PrepareStr("projectionMCS"), p.mcsKnob, 2, 100).Integer().Text("min cluster").SendRespVal(&p.mcsKnob)
			p.renderFeatureSetCombo()
			if res != nil {
				// Primary only while it would change what is on screen.
				kind := c.ButtonKindSecondary
				if p.settingsDiffer(res) {
					kind = c.ButtonKindPrimary
				}
				inst.renderComputeButton("Recompute", kind)
			}
		})
		switch {
		case res == nil:
		case p.show == projectionViewGraph:
			projectionSettingsRow("Layout", p.renderLayoutSettings)
			projectionSettingsRow("Drawing", func() {
				inst.renderColorByCombo()
				if res.clusters.NumClusters > 0 {
					c.Checkbox(ids.PrepareStr("projectionAuras"), p.auras, "Auras by cluster").SendRespVal(&p.auras)
				}
				// The neighbour edges are the layout's input, not a reading: at
				// fifteen per node they cover the picture, so they are off by default.
				c.Checkbox(ids.PrepareStr("projectionEdges"), p.showEdges,
					humanize.Comma(res.graph.Graph.NumEdges())+" neighbour edges").SendRespVal(&p.showEdges)
			})
		case p.show == projectionViewRules:
			// The rules' own controls stand on their table.
		default:
			projectionSettingsRow("Drawing", p.renderLensSettings)
		}
	}
}

// projectionSettingsRow is one captioned row of the settings fold.
func projectionSettingsRow(caption string, body func()) {
	for range c.HorizontalWrapped().KeepIter() {
		for rt := range c.RichTextLabel(caption) {
			rt.Small().Weak()
		}
		c.AddSpace(styletokens.GapItems(styletokens.ActiveDensity()))
		body()
	}
}

// renderLayoutSettings draws the force layout's controls; they apply live.
// The exaggeration slider is the one knob of the model (ADR-0230 §SD2); its
// value has published meanings.
func (inst *Projector) renderLayoutSettings() {
	ids := inst.ids
	c.SliderF64(ids.PrepareStr("projectionExag"), inst.exaggeration, 1, 30).
		Text("exaggeration (1 t-SNE · 4 UMAP · 30 ForceAtlas2)").SendRespVal(&inst.exaggeration)
	if c.Button(ids.PrepareStr("projectionReset"), c.Atoms().Text("Re-lay-out").Keep()).
		HoverText("Places the nodes anew and starts the layout over.").
		SendResp().HasPrimaryClicked() {
		inst.view.ResetLayout()
		inst.view.FastForward(projectionFastForward)
		inst.frozen = false
	}
	if c.Button(ids.PrepareStr("projectionSettle"), c.Atoms().Text("Settle").Keep()).
		HoverText("Runs the layout ahead from where it is.").
		SendResp().HasPrimaryClicked() {
		inst.view.FastForward(projectionExaggerationSteps)
		inst.frozen = false
	}
	c.Checkbox(ids.PrepareStr("projectionPaused"), inst.paused, "Paused").SendRespVal(&inst.paused)
}

// renderViewSelector draws the switch between the readings of a run.
func (inst *Projector) renderViewSelector() {
	s := selector.Segmented(inst.ids, "projectionShow", &inst.show)
	for _, v := range projectionViews {
		s = s.OptionKeyed(v, v.String(), v.label())
	}
	s.Send()
}

// renderLensSettings draws the lens's two intents.
func (inst *Projector) renderLensSettings() {
	ids := inst.ids
	c.SliderF64(ids.PrepareStr("projectionLensValues"), inst.lensValues, 0, 1).
		Text("structure ↔ values").SendRespVal(&inst.lensValues)
	if inst.show != projectionViewRow {
		c.SliderF64(ids.PrepareStr("projectionLensStable"), inst.lensStable, 0, 1).
			Text("each row on its own ↔ one frame").SendRespVal(&inst.lensStable)
	}
}
