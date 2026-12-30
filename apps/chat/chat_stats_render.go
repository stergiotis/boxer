package chat

import (
	"context"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/ecdf"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

const (
	// statsPanelW is the Analytics panel's width; the plots fill it.
	statsPanelW float32 = 380
	// statsScrollPx is held back from the tab's width for its scroll bar.
	statsScrollPx float32 = 18
	statsPlotH    float32 = 150

	tipOpenStats = "Publish the statistics as the ad-hoc datasets chat_turns and chat_calls, the context length and compaction history as chat_context, the agent surface as chat_surface and the flow as chat_flow, and open play on them. A later press republishes."
)

var (
	atomsOpenStats = c.Atoms().Text(icons.PhTable + " Open in play").Keep()
)

// renderStatsTab is the Analytics tab (ADR-0283), drawn at the tab's width
// pane, less its scroll bar; it says how to turn Analytics on while it is
// off.
func (inst *App) renderStatsTab(pane float32) {
	if !inst.advanced {
		c.Label("Analytics is part of Advanced: turn it on in Settings.").Wrap().Send()
		return
	}
	w := statsPanelW - 30
	if pane > 0 {
		w = max(pane-statsScrollPx, 120)
	}
	inst.renderFlow(w)
	inst.renderSurface(w)
	inst.renderContext(w)
	inst.renderTokenStats(w)
	c.Separator().Send()
	busy := inst.handover.Snapshot().State == bgjob.StateRunning
	for range c.HoverText(tipOpenStats).KeepIter() {
		if c.Button(inst.ids.PrepareStr("stats-open"), atomsOpenStats).SendResp().HasPrimaryClicked() && !busy {
			inst.openStats()
		}
	}
	inst.renderOpenTrailViewer(busy)
	if busy {
		c.Label("Publishing…").Send()
	} else if inst.handoverNote != "" {
		for rt := range c.RichTextLabel(inst.handoverNote) {
			rt.Small().Weak()
		}
	}
}

// renderTokenStats is the section of turns, calls and tokens, scoped to
// the active conversation by default with a toggle for the whole window.
func (inst *App) renderTokenStats(w float32) {
	sectionhead.New("Answers and tokens").Send()
	s := inst.stats.forConversation(inst.conv.id)
	if inst.statsAllWindow {
		s = inst.stats
	}
	if len(inst.stats.turns) > len(s.turns) || inst.statsAllWindow {
		c.Checkbox(inst.ids.PrepareStr("stats-all-window"), inst.statsAllWindow, "All conversations in this window").SendRespVal(&inst.statsAllWindow)
	}
	turns, answered, calls, in, out := s.totals()
	if turns == 0 {
		weak("No turn yet: the statistics fill in as the model answers.")
		return
	}
	c.Label(strconv.Itoa(turns) + " turns · " + strconv.Itoa(answered) + " answered · " + strconv.Itoa(calls) + " model calls").Send()
	c.Label("tokens: " + strconv.FormatInt(in, 10) + " in · " + strconv.FormatInt(out, 10) + " out").Send()
	inst.renderEcdf(0, "answer time", "seconds from send to answer", s.answerSeconds(), w)
	inst.renderEcdf(1, "output tokens", "output tokens per model call", s.callTokens(true), w)
	inst.renderEcdf(2, "input tokens", "input tokens per model call", s.callTokens(false), w)
}

// renderEcdf draws one empirical distribution with its confidence band
// once the band is ready; until then the curve alone.
func (inst *App) renderEcdf(i int, name string, xLabel string, sorted []float64, w float32) {
	for rt := range c.RichTextLabel(name) {
		rt.Strong()
	}
	if len(sorted) < 2 {
		for rt := range c.RichTextLabel("needs two values to draw, has " + strconv.Itoa(len(sorted))) {
			rt.Small().Weak()
		}
		return
	}
	if sorted[0] == sorted[len(sorted)-1] {
		for rt := range c.RichTextLabel("all " + strconv.Itoa(len(sorted)) + " values are " + strconv.FormatFloat(sorted[0], 'g', 4, 64) + ": no spread to draw") {
			rt.Small().Weak()
		}
		return
	}
	in := ecdf.Input{Style: ecdf.Style{SeriesName: name}, Sorted: sorted, Band: ecdf.BandNone}
	if ecdf.BandReady(in.Style, len(sorted)) {
		in.Band = ecdf.BandExact
	} else {
		ecdf.EnsureBandJob(inst.bandKeys[i], nil, len(sorted), in.Style)
	}
	p := implot.Begin(inst.ids, "##chat-ecdf-"+strconv.Itoa(i), w, statsPlotH)
	p.SetupAxes(xLabel, "fraction at or below", implot.AxisFlagsNone, implot.AxisFlagsNone)
	p.IncludeY(0)
	p.IncludeY(1)
	_ = ecdf.Paint(p, in)
	p.End()
}

// openStats publishes a copy of the statistics and opens play on it, off
// the render thread.
func (inst *App) openStats() {
	bus, pubs, snap := inst.bus, inst.pubs, inst.stats.clone()
	var cells []surfaceCell
	if m := inst.surface.model; m != nil && m.conv == inst.conv.id {
		cells = m.cells
	}
	var flow *flowRunModel
	if inst.flow.conv == inst.conv.id {
		flow = inst.flow.model
	}
	var ctxHist *contextModel
	if inst.ctxView.conv == inst.conv.id {
		ctxHist = inst.ctxView.model
	}
	if bus == nil {
		inst.handoverNote = ""
		inst.problems.Report(sourceHandover, problems.Problem{Code: "no_bus", Anchor: anchorAnalytics,
			Message: "Open in play needs the app runtime, and this host gives the app no bus."})
		return
	}
	inst.handoverNote, inst.handoverTitle = "", "open the chat statistics in play"
	inst.handover.Start(inst.tasks, bgjob.Spec{Kind: "chat-stats-handover", Title: inst.handoverTitle},
		func(ctx context.Context) (note *string, err error) {
			n, err := openStatsInPlay(ctx, bus, pubs, snap, cells, flow, ctxHist)
			if err != nil {
				return
			}
			note = &n
			return
		})
}

// drainHandover lands the handover's outcome.
func (inst *App) drainHandover() {
	if note, _, ok := inst.handover.TakeResult(); ok {
		inst.handoverNote = *note
	} else if snap := inst.handover.Snapshot(); snap.State == bgjob.StateFailed {
		inst.handover.Invalidate()
		inst.handoverNote = ""
		inst.problems.Report(sourceHandover, problems.Problem{Code: "handover_failed", Anchor: anchorAnalytics,
			Message: "Could not " + inst.handoverTitle + ".", Cause: snap.Err})
	}
}
