package chat

import (
	"context"
	"maps"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

const (
	// contextPlotH is the height of the context-length plot in Analytics.
	contextPlotH float32 = 240
	// contextLiveEvery bounds recomputation while a turn is running.
	contextLiveEvery = 2 * time.Second
	// contextInlineEvents is how many compaction events are listed directly
	// under the plot before folding the rest into a collapsing section.
	contextInlineEvents = 6

	tipContextAxis        = "Plot context length by model call sequence (no idle gaps) or over wall-clock time."
	tipContextRefresh     = "Read the conversation's journal again."
	tipContextUncompacted = "Overlay the estimated context length had no compaction or superseded-read edit run."
	contextEmpty          = "No model call yet. Context length and compaction events appear here as the conversation runs."
	contextHint           = "Hover a point or marker for details. Drag to pan, Ctrl+scroll to zoom, double-click to fit."
)

// contextView is the Analytics panel's Context section: the context-length
// history last read from the conversation's journal, the background job that
// folds it, and the user's display toggles.
type contextView struct {
	job             bgjob.Runner[contextModel]
	model           *contextModel
	err             string
	byTime          bool
	showUncompacted bool
	fitNext         [2]bool
	// Staleness signature of the last build.
	conv         string
	entries      uint32
	defaultLimit int32
	running      bool
}

// contextSource snapshots the conversation's journal entries and lane context
// limits so contextHistoryOf can fold them off the render thread.
func (inst *coordinator) contextSource(fallbackLimit int32) (entries []agentrun.Entry, spec contextSpec) {
	if w := inst.journalNow(); w != nil {
		entries = w.Entries()
	}
	inst.mu.Lock()
	spec.profile = inst.profile
	spec.defaultLimit = inst.route.context
	if spec.defaultLimit <= 0 {
		spec.defaultLimit = fallbackLimit
	}
	if len(inst.lanes) > 0 {
		spec.laneLimits = make(map[string]int32, len(inst.lanes))
		for id, info := range inst.lanes {
			if info.context > 0 {
				spec.laneLimits[id] = info.context
			}
		}
	}
	inst.mu.Unlock()
	if spec.profile.Id == "" {
		spec.profile = inst.activeProfile()
	}
	return
}

// refreshContext lands a finished fold and starts another when the journal or
// active route limit has moved.
func (inst *App) refreshContext(force bool) {
	cv := &inst.ctxView
	if res, _, ok := cv.job.TakeResult(); ok {
		cv.model, cv.err = res, ""
	} else if snap := cv.job.Snapshot(); snap.State == bgjob.StateFailed {
		cv.job.Invalidate()
		cv.err = "Could not read context history"
		if snap.Err != nil {
			cv.err += ": " + snap.Err.Error()
		}
	}
	if inst.coord == nil || cv.job.Running() {
		return
	}
	var entries uint32
	if w := inst.coord.journalNow(); w != nil {
		entries = w.Len()
	}
	limit := inst.coord.routeContext()
	if limit <= 0 {
		limit = inst.model.ContextTokens
	}
	running := inst.pending != nil
	convChanged := cv.conv != inst.conv.id
	stale := force || convChanged || cv.entries != entries || cv.defaultLimit != limit || cv.running != running
	if !stale && cv.err == "" && cv.model != nil && running && time.Since(cv.model.at) > contextLiveEvery {
		stale = true
	}
	if cv.model == nil && cv.err == "" {
		stale = true
	}
	if !stale {
		return
	}
	if convChanged {
		cv.model, cv.err = nil, ""
		cv.fitNext = [2]bool{true, true}
	}
	cv.conv, cv.entries, cv.defaultLimit, cv.running = inst.conv.id, entries, limit, running
	if entries == 0 {
		cv.model = &contextModel{at: time.Now()}
		return
	}
	es, spec := inst.coord.contextSource(inst.model.ContextTokens)
	spec.laneLimits = maps.Clone(spec.laneLimits)
	// Not a keelson task: it re-runs automatically as the conversation advances.
	cv.job.Start(nil, bgjob.Spec{Kind: "chat-context", Title: "context history"},
		func(_ context.Context) (*contextModel, error) {
			return contextHistoryOf(es, spec, time.Now()), nil
		})
}

// renderContext draws the Analytics panel's Context section: context length
// across the full session with thresholds and compaction markers.
func (inst *App) renderContext(w float32) {
	if inst.coord == nil {
		return
	}
	sectionhead.New("Context").Send()
	cv := &inst.ctxView
	refresh := false
	for range c.HorizontalWrapped().KeepIter() {
		for range c.HoverText(tipContextAxis).KeepIter() {
			selector.Segmented(inst.ids, "ctx-axis", &cv.byTime).Option(false, "By call").Option(true, "Over time").Send()
		}
		refresh = c.Button(inst.ids.PrepareStr("ctx-refresh"), atomsSurfaceRefresh).
			AccessibleName("Refresh context history").
			HoverText(tipContextRefresh).
			SendResp().HasPrimaryClicked()
		if cv.model != nil && cv.model.hasCompactions() {
			prev := cv.showUncompacted
			for range c.HoverText(tipContextUncompacted).KeepIter() {
				c.Checkbox(inst.ids.PrepareStr("ctx-uncompacted"), cv.showUncompacted, "Uncompacted").SendRespVal(&cv.showUncompacted)
			}
			if cv.showUncompacted != prev {
				cv.fitNext = [2]bool{true, true}
			}
		}
		if cv.job.Running() && cv.model == nil {
			c.Spinner().Send()
		}
	}
	inst.refreshContext(refresh)
	if cv.err != "" {
		c.Label(cv.err).Wrap().Send()
	}
	m := cv.model
	if m == nil || (len(m.calls) == 0 && len(m.events) == 0) {
		if cv.err == "" && !cv.job.Running() {
			weak(contextEmpty)
		}
		return
	}
	c.Label(m.summary()).Wrap().Send()
	inst.renderContextPlot(m, w)
	weak(contextHint)
	inst.renderContextEvents(m)
}

// renderContextPlot draws the interactive implot chart for m.
func (inst *App) renderContextPlot(m *contextModel, w float32) {
	cv := &inst.ctxView
	mode := 0
	key := "##chat-context-calls"
	if cv.byTime {
		mode = 1
		key = "##chat-context-time"
	}
	fit := cv.fitNext[mode]
	cv.fitNext[mode] = false
	for p := range implot.Scoped(inst.ids, key, w, contextPlotH) {
		paintContextPlot(p, m, cv.byTime, cv.showUncompacted, fit)
	}
}

// paintContextPlot declares all axes, thresholds, data curves, compaction drop
// connectors, markers and hover hit regions into p. Factored over *implot.Plot
// so headless tests can verify it via implot.NewDetached.
func paintContextPlot(p *implot.Plot, m *contextModel, byTime bool, showUncompacted bool, fitNext bool) {
	s := &m.byCall
	if byTime {
		s = &m.byTime
	}

	p.WheelScrollsPane()
	p.SetupLegend(implot.LegendBelow)
	p.HoverSeries()
	if fitNext {
		p.FitNext()
	}

	if byTime {
		zone, _ := time.Now().Zone()
		xLabel := "time"
		if zone != "" {
			xLabel = "time (" + zone + ")"
		}
		p.SetupAxes(xLabel, "tokens", implot.AxisFlagsFollow, implot.AxisFlagsFollow)
		p.SetupAxisScale(implot.AxisX1, implot.ScaleTime)
		p.SetupAxisTimeZone(implot.AxisX1, time.Local)
		if !m.from.IsZero() {
			lo, hi := timeSec(m.from), timeSec(m.to)
			if hi-lo < 2 {
				p.IncludeX(lo - 1)
				p.IncludeX(hi + 1)
			}
		}
	} else {
		p.SetupAxes("model call", "tokens", implot.AxisFlagsFollow, implot.AxisFlagsFollow)
		p.SetupAxisNotation(implot.AxisX1, finddivisions.UnitsNone)
		p.IncludeX(0.5)
		p.IncludeX(max(float64(len(m.calls))+0.5, 1.5))
	}
	p.SetupAxisNotation(implot.AxisY1, finddivisions.UnitsCount)
	p.IncludeY(0)

	// Layer 1: semantic threshold reference lines (limit, trigger, target).
	if m.hasLimit {
		limitHex := styletokens.ErrorDefault.AsHex()
		p.SetNextColor(limitHex).SetNextWeight(2.0).SetNextLineStyle(implot.LineStyleSolid)
		if m.limitConstant {
			p.InfLinesH("Limit", []float64{float64(m.lastLimit)})
		} else if len(s.stepXs) > 0 {
			p.Stairs("Limit", s.stepXs, s.limitYs)
		}
		if m.lastTrigger > 0 {
			trigHex := styletokens.WarningDefault.AsHex()
			p.SetNextColor(trigHex).SetNextWeight(1.5).SetNextLineStyle(implot.LineStyleDashed)
			if m.triggerConstant {
				p.InfLinesH("Trigger", []float64{float64(m.lastTrigger)})
			} else if len(s.stepXs) > 0 {
				p.Stairs("Trigger", s.stepXs, s.triggerYs)
			}
		}
		if m.lastTarget > 0 {
			targHex := styletokens.SuccessDefault.AsHex()
			p.SetNextColor(targHex).SetNextWeight(1.25).SetNextLineStyle(implot.LineStyleDotted)
			if m.targetConstant {
				p.InfLinesH("Target", []float64{float64(m.lastTarget)})
			} else if len(s.stepXs) > 0 {
				p.Stairs("Target", s.stepXs, s.targetYs)
			}
		}
	}

	// Layer 2: data series in the qualitative Okabe-Ito palette with distinct
	// line styles for secondary encoding.
	if m.hasFixed && len(s.fixedXs) > 0 {
		p.SetNextColor(styletokens.QualitativeCycle(2).AsHex()).
			SetNextWeight(1.25).
			SetNextLineStyle(implot.LineStyleDotted).
			Stairs("Fixed", s.fixedXs, s.fixedYs)
	}
	if showUncompacted && m.hasCompactions() && len(s.uncompXs) > 0 {
		p.SetNextColor(styletokens.QualitativeCycle(3).AsHex()).
			SetNextWeight(1.5).
			SetNextLineStyle(implot.LineStyleDashDot).
			Line("Uncompacted", s.uncompXs, s.uncompYs)
	}
	if len(s.estXs) > 0 {
		p.SetNextColor(styletokens.QualitativeCycle(1).AsHex()).
			SetNextWeight(1.5).
			SetNextLineStyle(implot.LineStyleDashed).
			Line("Estimated", s.estXs, s.estYs)
	}
	if len(s.repXs) > 0 {
		promptHex := styletokens.QualitativeCycle(0).AsHex()
		p.SetNextColor(promptHex).
			SetNextWeight(2.0).
			SetNextLineStyle(implot.LineStyleSolid).
			Line("Prompt tokens", s.repXs, s.repYs)
		p.SetNextColor(promptHex).
			Scatter("Prompt tokens", s.repXs, s.repYs, implot.MarkerCircle, 3.0)
	}

	// Layer 3: vertical drop connectors for compaction cuts and vertical cues
	// for lane migrations.
	if len(m.events) > 0 {
		p.Custom("", func(dc implot.DrawCtx) {
			for i := range m.events {
				ev := &m.events[i]
				px := dc.T.PxX(s.eventXs[i])
				if px < dc.AreaX || px > dc.AreaX+dc.AreaW {
					continue
				}
				switch {
				case ev.kind == ctxEventMigration:
					c.PaintLine(px, dc.AreaY, px, dc.AreaY+dc.AreaH, color.Hex(styletokens.InfoDefault.AsHex()), 1.0).Send()
				case ev.kind.isReduction() && ev.before > ev.after:
					py0 := dc.T.PxY(float64(ev.before))
					py1 := dc.T.PxY(float64(ev.after))
					c.PaintLine(px, py0, px, py1, color.Hex(contextEventColor(ev.kind)), 1.5).Send()
				}
			}
		})
	}

	// Layer 4: distinct-shape event markers (only declared when present so the
	// legend stays clean on sessions without compaction).
	if len(s.elideXs) > 0 {
		p.SetNextColor(styletokens.InfoDefault.AsHex()).
			Scatter("Elide", s.elideXs, s.elideYs, implot.MarkerDown, 5.0)
	}
	if len(s.summaryXs) > 0 {
		p.SetNextColor(styletokens.AccentDefault.AsHex()).
			Scatter("Summary", s.summaryXs, s.summaryYs, implot.MarkerDiamond, 5.5)
	}
	if len(s.supersedeXs) > 0 {
		p.SetNextColor(styletokens.SuccessDefault.AsHex()).
			Scatter("Superseded", s.supersedeXs, s.supersedeYs, implot.MarkerSquare, 4.5)
	}
	if len(s.recallXs) > 0 {
		p.SetNextColor(styletokens.WarningDefault.AsHex()).
			Scatter("Recall", s.recallXs, s.recallYs, implot.MarkerUp, 5.0)
	}
	if len(s.alertXs) > 0 {
		p.SetNextColor(styletokens.ErrorDefault.AsHex()).
			Scatter("Refused / failed", s.alertXs, s.alertYs, implot.MarkerCross, 5.5)
	}

	// Layer 5: interactive hit regions for per-call and per-event tooltips.
	// Calls are emitted first and events second so event markers win when both
	// sit close together.
	p.Custom("", func(dc implot.DrawCtx) {
		for i := range m.calls {
			px, py := dc.T.PxX(s.callXs[i]), dc.T.PxY(s.callYs[i])
			if px < dc.AreaX || px > dc.AreaX+dc.AreaW || py < dc.AreaY || py > dc.AreaY+dc.AreaH {
				continue
			}
			c.PaintHitCircle(dc.Ids.PrepareSeq(uint64(i)), px, py, 6).
				Label(m.calls[i].label()).
				Tooltip(m.calls[i].tooltip()).
				Send()
		}
		for i := range m.events {
			px := dc.T.PxX(s.eventXs[i])
			py := dc.T.PxY(s.eventYs[i])
			if m.events[i].kind == ctxEventMigration {
				py = dc.AreaY + 12
			}
			if px < dc.AreaX || px > dc.AreaX+dc.AreaW || py < dc.AreaY || py > dc.AreaY+dc.AreaH {
				continue
			}
			c.PaintHitCircle(dc.Ids.PrepareSeq(uint64(1)<<32|uint64(i)), px, py, 8).
				Label(m.events[i].label(i + 1)).
				Tooltip(m.events[i].tooltip(i + 1)).
				Send()
		}
	})
}

func contextEventColor(k contextEventKindE) uint32 {
	switch k {
	case ctxEventSummary:
		return styletokens.AccentDefault.AsHex()
	case ctxEventSupersede:
		return styletokens.SuccessDefault.AsHex()
	case ctxEventRecall:
		return styletokens.WarningDefault.AsHex()
	case ctxEventRefused, ctxEventFailed:
		return styletokens.ErrorDefault.AsHex()
	default:
		return styletokens.InfoDefault.AsHex()
	}
}

// renderContextEvents lists the session's compaction, superseding, recall and
// refusal events under the plot, folding long lists past contextInlineEvents.
func (inst *App) renderContextEvents(m *contextModel) {
	if !m.hasEvents() {
		return
	}
	if len(m.events) <= contextInlineEvents {
		for i, ev := range m.events {
			for rt := range c.RichTextLabel(ev.line(i + 1)) {
				rt.Small()
			}
		}
		return
	}
	// Show the latest few events directly and fold the complete log below.
	start := len(m.events) - contextInlineEvents
	for i := start; i < len(m.events); i++ {
		for rt := range c.RichTextLabel(m.events[i].line(i + 1)) {
			rt.Small()
		}
	}
	for range c.CollapsingHeader(inst.ids.PrepareStr("ctx-all-events"), c.WidgetText().Text("All "+strconv.Itoa(len(m.events))+" compaction events").Keep()).KeepIter() {
		for i, ev := range m.events {
			for rt := range c.RichTextLabel(ev.line(i + 1)) {
				rt.Small()
			}
		}
	}
}
