package play

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/keelson/data/passreg"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pipelineview"
	pview "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pipelineview/view"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// play_passes_tab.go is the ADR-0119 M3 consumer: the Passes dock tab draws
// the passreg pre-execute pipeline — the rewrite sequence every executed
// statement runs through (ADR-0108) — as a pipelineview schematic. Passes sit
// on the spine in (Order, Name) application order, the editor's SQL enters
// west, the executor sits east; a pass declaring NeedsFixedPoint carries a
// dashed self-feedback loop, and late-bound factory descriptors are tinted
// recessed — they apply only where the client's binding accepts them
// (ADR-0116 §SD6), so on the unbound path they are catalog-only. Clicking a
// stage selects it and the section below shows its catalog row.
//
// The schematic is the registry's catalog — what the client WOULD apply.
// Layered over it are the per-buffer outcomes of actually applying it
// (ADR-0108's 2026-07-27 update): a pass that failed and was skipped is tinted
// error-toned and listed with its message below, a factory that declined the
// client's binding stays recessed and is named as declined. Without that layer
// a skipped rewrite is invisible — §SD3 makes every unit degrade rather than
// fail, so the statement still ships and only a warn line in the process log
// records that it shipped un-rewritten.
//
// Under the schematic sits the Rewrite cost section (ADR-0192 §SD7): what this
// buffer's rewrite COST, as staggered bar charts. It is drawn for every buffer,
// not only slow ones — the trace carries a duration per unit either way, and a
// breakdown that only appears once something is wrong never teaches a reader
// what normal looks like.

// passesVizIDSalt namespaces the Passes canvas ids; composed with the
// per-instance vizSeed so two PlayApp instances do not collide, and distinct
// from vizIDSalt so the two drawings within one instance do not either.
const passesVizIDSalt uint64 = 0x7a55e50000000000

const (
	passesSrcEndpointID  = "src/editor"
	passesSinkEndpointID = "sink/executor"
	passesStagePrefix    = "pass/"
)

// passesTabState is the Passes tab's render-thread state (slice-6 D2: state
// lives on PlayApp).
type passesTabState struct {
	key      string // catalog fingerprint and width the cached layout was built for
	rows     []passreg.CatalogRow
	layout   *pipelineview.Layout
	err      error
	selected string // selected catalog row name ("" = none)
}

func passStageID(name string) string { return passesStagePrefix + name }

// passesScrollBottom is ScrollToCursor's code for the bottom edge.
const passesScrollBottom uint8 = 2

// passesFallbackWidth is the pane width the schematic is laid out for until
// the probe has answered.
const passesFallbackWidth float32 = 560

// passesWeak is this tab's caption text, matching the Diagnostics pane's
// diagWeak rather than sharing it: the two tabs are free to diverge. Section
// headings are sectionhead's, shared by every app.
func passesWeak(text string) {
	for rt := range c.RichTextLabel(text) {
		rt.Small().Weak()
	}
}

// rewriteTraceState memoises Client.RewriteTrace by what the trace depends on:
// the statement that would run (the caret's, on a multi-statement buffer) and
// the selection-condition toggle, which rewrites without an edit.
//
// Recomputing costs a full rewrite — every pass re-parses — which is measured
// in hundreds of milliseconds on a buffer worth profiling, so it runs OFF the
// render thread. Guarded by mu: the goroutine writes, the render thread reads.
// Latest-wins by gen, the armColumnDiag pattern.
type rewriteTraceState struct {
	mu         sync.Mutex
	forSQL     string
	conditions bool
	gen        uint64
	valid      bool // obs describes (forSQL, conditions)
	// forRaw is the editor buffer forSQL was built from, so a reader that
	// must not start a measurement can tell whether obs is this buffer's.
	forRaw  string
	pending bool // a goroutine is computing (forSQL, conditions)
	obs     []passreg.ApplyObservation
}

// rewriteTraceFor returns the client-side rewrite's per-unit outcomes for the
// statement Run would ship. ok=false means there is nothing to show yet —
// no client, an empty buffer, or a computation still in flight; ask
// rewriteTracePending which.
//
// Deliberately demand-driven rather than computed in updatePreview: the Passes
// and Diagnostics tabs are the only readers and both are lazy dock tabs, so a
// session with neither open never pays for it.
//
// It is also computed off the render thread (ADR-0192 §SD3's 2026-08-17
// update). Doing it inline made every settled edit a dropped frame — the very
// cost this pane exists to report, inflicted while reporting it. The trace is
// safe from any goroutine: what the rewrite reads is either immutable after
// wiring or guarded.
//
// A recompute CLEARS the previous trace rather than holding it as last-good.
// Stale timings under a buffer they do not describe are the one thing a cost
// pane must not show.
func (inst *PlayApp) rewriteTraceFor() (obs []passreg.ApplyObservation, ok bool) {
	if inst.client == nil {
		return
	}
	runSQL, _, _ := inst.runBuffer()
	if strings.TrimSpace(runSQL) == "" {
		return
	}
	conds := inst.client.ExposeConditions()
	st := &inst.rewriteTrace
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.forSQL == runSQL && st.conditions == conds {
		if st.valid {
			return st.obs, true
		}
		return nil, false // already in flight for this key
	}
	st.gen++
	gen := st.gen
	st.forSQL, st.conditions, st.forRaw = runSQL, conds, inst.sql
	st.valid, st.pending, st.obs = false, true, nil
	client := inst.client
	client.Go(func(context.Context) {
		computed := client.RewriteTrace(runSQL)
		st.mu.Lock()
		defer st.mu.Unlock()
		if gen != st.gen {
			return // superseded by a newer buffer
		}
		st.obs, st.valid, st.pending = computed, true, false
	})
	return nil, false
}

// rewriteTraceMeasured returns the trace when one was measured for the
// current buffer, without starting a measurement — for get_diagnostics,
// which must not make every edit pay for a trace nobody draws.
func (inst *PlayApp) rewriteTraceMeasured() (obs []passreg.ApplyObservation, ok bool) {
	st := &inst.rewriteTrace
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.valid && st.forRaw == inst.sql {
		return st.obs, true
	}
	return nil, false
}

// rewriteTracePending distinguishes "still measuring" from "nothing to
// measure", so a pane can say which. Render-thread-safe.
func (inst *PlayApp) rewriteTracePending() bool {
	st := &inst.rewriteTrace
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.pending
}

// skippedRewrites filters a trace to the units that did not run: a pass whose
// Run errored (its rewrite was dropped and the prior SQL shipped) and a factory
// whose Build declined the client's binding. These are what a user is looking
// for when the shipped statement does not match what they expected.
func skippedRewrites(obs []passreg.ApplyObservation) (out []passreg.ApplyObservation) {
	for _, o := range obs {
		if o.Outcome == passreg.ApplyOutcomeSkipped || o.Outcome == passreg.ApplyOutcomeDeclined {
			out = append(out, o)
		}
	}
	return
}

// rewriteOutcomeText names one unit's outcome for a detail line.
func rewriteOutcomeText(o passreg.ApplyObservation) string {
	switch o.Outcome {
	case passreg.ApplyOutcomeApplied:
		if o.Changed {
			return "applied — rewrote the statement"
		}
		return "applied — left the statement unchanged"
	case passreg.ApplyOutcomeSkipped:
		return "SKIPPED — it failed, and the statement shipped without its rewrite"
	case passreg.ApplyOutcomeDeclined:
		return "declined — this client's binding is not one it can build against"
	}
	return o.Outcome.String()
}

// rewriteOutcomeSummary is the one-line accounting of a trace: how many units
// ran, how many of those changed the SQL, and how many were skipped or
// declined.
func rewriteOutcomeSummary(obs []passreg.ApplyObservation) string {
	var applied, changed, skipped, declined int
	for _, o := range obs {
		switch o.Outcome {
		case passreg.ApplyOutcomeApplied:
			applied++
			if o.Changed {
				changed++
			}
		case passreg.ApplyOutcomeSkipped:
			skipped++
		case passreg.ApplyOutcomeDeclined:
			declined++
		}
	}
	parts := []string{fmt.Sprintf("%d applied (%d rewrote)", applied, changed)}
	if skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", skipped))
	}
	if declined > 0 {
		parts = append(parts, fmt.Sprintf("%d declined", declined))
	}
	return strings.Join(parts, " · ")
}

// passesCatalogKey fingerprints what the drawing depends on: pass identity,
// order, late-boundness, the fixed-point flag (the label set and edge set),
// and the executor URL the sink endpoint displays — switching endpoints
// relayouts.
func passesCatalogKey(rows []passreg.CatalogRow, sinkURL string) string {
	var b strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&b, "%s|%d|%t|%t;", r.Name, r.Order, r.LateBound, r.Properties.NeedsFixedPoint)
	}
	b.WriteString(sinkURL)
	return b.String()
}

// passesPipeline models the catalog as a pipeline: one spine stage per row,
// editor → first pass, last pass → executor (sublabelled with its URL), and
// a dashed self-loop on every fixed-point pass.
func passesPipeline(rows []passreg.CatalogRow, sinkURL string) pipelineview.Pipeline {
	els := make([]pipelineview.Element, 0, len(rows))
	edges := make([]pipelineview.Edge, 0, len(rows)+2)
	for _, r := range rows {
		id := passStageID(r.Name)
		els = append(els, pipelineview.Stage{ID: id, Label: r.Name})
		if r.Properties.NeedsFixedPoint {
			// "fixed point", not "fixpoint": the fi-ligature drops a glyph in
			// the SVG-export → cairosvg path used by scripted captures.
			edges = append(edges, pipelineview.Edge{
				From: pipelineview.Ref{Stage: id}, To: pipelineview.Ref{Stage: id}, Label: "fixed point",
			})
		}
	}
	edges = append(edges,
		pipelineview.Edge{From: pipelineview.Ref{Endpoint: passesSrcEndpointID}, To: pipelineview.Ref{Stage: passStageID(rows[0].Name)}},
		pipelineview.Edge{From: pipelineview.Ref{Stage: passStageID(rows[len(rows)-1].Name)}, To: pipelineview.Ref{Endpoint: passesSinkEndpointID}},
	)
	return pipelineview.Pipeline{
		Root: pipelineview.Group{Children: els},
		Endpoints: []pipelineview.Endpoint{
			{ID: passesSrcEndpointID, Label: "editor", Kind: pipelineview.EndpointStream},
			{ID: passesSinkEndpointID, Label: "ClickHouse", Sublabel: sinkURL, Kind: pipelineview.EndpointStore},
		},
		Edges: edges,
	}
}

// envRegionsText names the set bits of an EnvRegions bitset.
func envRegionsText(r nanopass.EnvRegions) string {
	names := []struct {
		bit  nanopass.EnvRegions
		name string
	}{
		{nanopass.RegionBody, "body"},
		{nanopass.RegionSessionSettings, "session-settings"},
		{nanopass.RegionStatementSettings, "statement-settings"},
		{nanopass.RegionParams, "params"},
		{nanopass.RegionFormat, "format"},
	}
	parts := make([]string, 0, len(names))
	for _, n := range names {
		if r&n.bit != 0 {
			parts = append(parts, n.name)
		}
	}
	return strings.Join(parts, ",")
}

// passPropsText is the one-line properties summary under the selection.
func passPropsText(p nanopass.PassProperties) string {
	var parts []string
	if p.Idempotent {
		parts = append(parts, "idempotent")
	}
	if p.NeedsFixedPoint {
		parts = append(parts, "fixed-point")
	}
	if p.Reads != 0 {
		parts = append(parts, "reads="+envRegionsText(p.Reads))
	}
	if p.Writes != 0 {
		parts = append(parts, "writes="+envRegionsText(p.Writes))
	}
	if len(p.Requires) > 0 {
		parts = append(parts, "requires="+joinFormTags(p.Requires))
	}
	if len(p.Produces) > 0 {
		parts = append(parts, "produces="+joinFormTags(p.Produces))
	}
	if len(parts) == 0 {
		return "no declared properties"
	}
	return strings.Join(parts, " · ")
}

func joinFormTags(tags []nanopass.FormTag) string {
	parts := make([]string, len(tags))
	for i, t := range tags {
		parts[i] = string(t)
	}
	return strings.Join(parts, ",")
}

// entryPassForRow returns the registered concrete Pass behind a catalog row,
// so the detail panel can look inside composites. Late-bound factory rows
// have no process-global Pass (they are realised per client binding) and
// report ok=false.
func entryPassForRow(reg *passreg.Registry, row passreg.CatalogRow) (p nanopass.Pass, ok bool) {
	if row.LateBound {
		return
	}
	for _, e := range reg.Entries(row.Stage) {
		if e.Pass.Name == row.Name {
			return e.Pass, true
		}
	}
	return
}

// passChildrenLines flattens a composite pass's member tree (Pass.Children)
// into indented display lines ("name · properties"), depth-first, two spaces
// per level — a combinator wrapper is followed by its body, whose own line
// carries the properties the wrapper hides (e.g. the fixed-point flag).
// Empty for leaf passes; the caller skips the block entirely.
func passChildrenLines(p nanopass.Pass) (lines []string) {
	var walk func(ps []nanopass.Pass, depth int)
	walk = func(ps []nanopass.Pass, depth int) {
		for _, ch := range ps {
			lines = append(lines, strings.Repeat("  ", depth)+ch.Name+" · "+passPropsText(ch.Properties))
			walk(ch.Children, depth+1)
		}
	}
	walk(p.Children, 0)
	return
}

// renderPassesOutcomes is the outcome band under the schematic: the trace's
// accounting line, then one line per unit that did not run. It covers the whole
// client-side rewrite, not only the registry stage — play's own steps
// (extract-params, expose-conditions, set-format) degrade the same way and are
// no more visible in the result — so a named step with no stage on the spine
// above is one of those. Full error prose stays in the Diagnostics tab; these
// lines are truncated pointers.
func (inst *PlayApp) renderPassesOutcomes(trace []passreg.ApplyObservation, traced bool) {
	if !traced {
		msg := "Type SQL in the Editor tab to see what these passes do to it."
		if inst.rewriteTracePending() {
			msg = "Measuring this buffer's rewrite…"
		}
		for rt := range c.RichTextLabel(msg) {
			rt.Small().Weak()
		}
		return
	}
	for rt := range c.RichTextLabel("On the statement Run would send: " + rewriteOutcomeSummary(trace)) {
		rt.Small().Weak()
	}
	for _, o := range skippedRewrites(trace) {
		line := o.Name + " — " + rewriteOutcomeText(o)
		if o.Err != nil {
			line += ": " + truncateRunes(firstLine(o.Err.Error()), 120)
		}
		for rt := range c.RichTextLabel(line) {
			rt.Small().Monospace()
		}
	}
}

// renderPassesTab draws the Passes tab body (inside the dock's scroll host).
func (inst *PlayApp) renderPassesTab(elapsed time.Duration, summary Summary) {
	reg := passreg.Default
	if inst.client != nil {
		reg = inst.client.PassRegistry()
	}
	all := reg.Catalog()
	rows := make([]passreg.CatalogRow, 0, len(all))
	for _, r := range all {
		if r.Stage == passreg.StagePreExecute {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		for rt := range c.RichTextLabel("No passes registered for the pre-execute stage.") {
			rt.Small().Weak()
		}
		return
	}

	sinkURL := ""
	if inst.client != nil {
		sinkURL = inst.client.URL()
	}
	// The spine is laid out for the pane it is in and wraps into rows there,
	// so the names stay at reading size however many passes there are.
	paneW, _, ok := c.CapturePaneSize(passesVizIDSalt ^ inst.vizSeed ^ 0x1)
	if !ok || paneW < 1 {
		paneW = passesFallbackWidth
	}
	paneW = max(float32(int(paneW)), 200)
	st := &inst.passesTab
	if key := fmt.Sprintf("%.0f;%s", paneW, passesCatalogKey(rows, sinkURL)); key != st.key || (st.layout == nil && st.err == nil) {
		st.key = key
		st.rows = rows
		st.layout, st.err = pipelineview.Compute(passesPipeline(rows, sinkURL), pipelineview.LayoutOpts{
			FontSize: 13, MeasureText: pview.MeasureText, MaxWidth: float64(paneW),
		})
	}
	if st.err != nil {
		for rt := range c.RichTextLabel("pass pipeline unavailable: " + truncateRunes(firstLine(st.err.Error()), 100)) {
			rt.Small().Weak()
		}
		return
	}
	if st.layout == nil {
		return
	}

	lateBound := make(map[string]bool, len(st.rows))
	for _, r := range st.rows {
		lateBound[passStageID(r.Name)] = r.LateBound
	}
	// Per-buffer outcomes, keyed by stage id so the fill callbacks can reach
	// them. Absent (no client, empty buffer) leaves the drawing exactly as it
	// was before the trace existed.
	trace, traced := inst.rewriteTraceFor()
	outcome := make(map[string]passreg.ApplyObservation, len(trace))
	for _, o := range trace {
		outcome[passStageID(o.Name)] = o
	}
	selectedID := ""
	if st.selected != "" {
		selectedID = passStageID(st.selected)
	}
	passesWeak(passesIntro(len(st.rows)))
	_, h := pview.Size(st.layout, paneW)
	reveal := false
	res := pview.Render(passesVizIDSalt+inst.vizSeed, st.layout, pview.RenderOpts{
		CanvasW:   paneW,
		CanvasH:   h,
		Selected:  selectedID,
		Focusable: true,
		NodeTooltip: func(id string) (text string) {
			if o, has := outcome[id]; has {
				text = "on this buffer: " + rewriteOutcomeText(o) + " · " + formatCostDur(o.Dur)
			}
			if lateBound[id] {
				text = strings.TrimPrefix(text+"\n"+passesLateBoundText, "\n")
			}
			return
		},
		NodeFill: func(id string) (col color.Color, ok bool) {
			if o, has := outcome[id]; has {
				switch {
				case o.Outcome == passreg.ApplyOutcomeSkipped:
					return color.Hex(styletokens.ErrorDefault.AsHex()), true
				case isSlowRewriteUnit(o):
					// Cost outranks "it rewrote something" (ADR-0192): on a
					// buffer that is slow to compile, which unit is expensive
					// is the thing the author came here to find, and a unit can
					// be both expensive and productive.
					return color.Hex(styletokens.WarningDefault.AsHex()), true
				case o.Outcome == passreg.ApplyOutcomeApplied && o.Changed:
					// The units that actually touched this buffer, set apart
					// from the ones that ran and found nothing to do.
					return color.Hex(styletokens.SuccessSubtle.AsHex()), true
				}
			}
			if lateBound[id] {
				return color.Hex(styletokens.NeutralBgFaint.AsHex()), true
			}
			return
		},
		NodeText: func(id string) (col color.Color, ok bool) {
			if o, has := outcome[id]; has && (o.Outcome == passreg.ApplyOutcomeSkipped || isSlowRewriteUnit(o)) {
				// ErrorDefault and WarningDefault are light tints, so their
				// labels need the ink that reads on a fill.
				return color.Hex(styletokens.NeutralBgExtreme.AsHex()), true
			}
			return
		},
	})
	if name, ok := strings.CutPrefix(res.Clicked, passesStagePrefix); ok {
		if name == st.selected {
			st.selected = ""
		} else {
			st.selected = name
			reveal = true
		}
	} else if res.BackgroundClicked {
		st.selected = ""
	}

	inst.renderPassesKey(outcome)
	inst.renderPassesDetail(reg, outcome, reveal)
	inst.renderPassesOutcomes(trace, traced)
	inst.renderPassesCost(elapsed, summary)
}

// passesLateBoundText is what a recessed pass is, in the tooltip, the key and
// the detail.
const passesLateBoundText = "late-bound: built for this client's connection, so it may not apply to another"

// passesIntro is the line over the schematic: how many, in which order, and
// what a click does.
func passesIntro(n int) string {
	noun := "passes, applied in this order"
	if n == 1 {
		noun = "pass, applied"
	}
	return fmt.Sprintf("%d %s before a statement is sent. Click one to read what it does.", n, noun)
}

// passesKeyEntry is one state of the schematic's key.
type passesKeyEntry struct {
	key  string
	tone badge.ToneE
	text string
	tip  string
}

// passesKeyEntries says what the fills on the schematic stand for, counted
// over the drawn stages and not over the whole trace: play's own rewrite
// steps have outcomes too and no box, so counting them here would promise a
// coloured stage the reader cannot find. A state no stage is in has no entry.
func passesKeyEntries(rows []passreg.CatalogRow, outcome map[string]passreg.ApplyObservation) (entries []passesKeyEntry) {
	var skipped, slow, changed, late int
	for _, r := range rows {
		// The same order of precedence as the fill's.
		o, has := outcome[passStageID(r.Name)]
		switch {
		case has && o.Outcome == passreg.ApplyOutcomeSkipped:
			skipped++
		case has && isSlowRewriteUnit(o):
			slow++
		case has && o.Outcome == passreg.ApplyOutcomeApplied && o.Changed:
			changed++
		case r.LateBound:
			late++
		}
	}
	add := func(n int, key string, tone badge.ToneE, text string, tip string) {
		if n > 0 {
			entries = append(entries, passesKeyEntry{key: key, tone: tone, text: fmt.Sprintf("%d %s", n, text), tip: tip})
		}
	}
	add(skipped, "skipped", badge.ToneError, "skipped", "It failed, and the statement ships without its rewrite.")
	add(slow, "slow", badge.ToneWarning, "over "+formatCostDur(rewriteCostStepWarn), "It took longer than this to rewrite the statement.")
	add(changed, "changed", badge.ToneSuccess, "changed the statement", "It rewrote this buffer's statement.")
	add(late, "late", badge.ToneNeutral, "late-bound", "Late-bound: built for this client's connection, so it may not apply to another.")
	return
}

func (inst *PlayApp) renderPassesKey(outcome map[string]passreg.ApplyObservation) {
	entries := passesKeyEntries(inst.passesTab.rows, outcome)
	if len(entries) == 0 {
		return
	}
	for range c.IdScope(inst.ids.PrepareStr("passesKey")) {
		for range c.HorizontalWrapped().KeepIter() {
			for _, e := range entries {
				badge.New(inst.ids.PrepareStr(e.key), e.text).Tone(e.tone).Size(badge.SizeSm).Tooltip(e.tip).Send()
			}
		}
	}
}

// renderPassesDetail is the selected pass, directly under the schematic it
// was selected in: what it does, what it did to this buffer, then its
// catalog row. reveal brings it in from under the fold.
func (inst *PlayApp) renderPassesDetail(reg *passreg.Registry, outcome map[string]passreg.ApplyObservation, reveal bool) {
	st := &inst.passesTab
	if st.selected == "" {
		return
	}
	var row *passreg.CatalogRow
	for i := range st.rows {
		if st.rows[i].Name == st.selected {
			row = &st.rows[i]
			break
		}
	}
	if row == nil { // selection survived a catalog change that dropped the row
		st.selected = ""
		return
	}
	for range c.IdScope(inst.ids.PrepareStr("passesDetail")) {
		sectionhead.New(row.Name).Send()
		if row.Description != "" {
			c.Label(row.Description).Wrap().Send()
		}
		o, has := outcome[passStageID(row.Name)]
		if has {
			c.Label("On this buffer: " + rewriteOutcomeText(o) + " · " + formatCostDur(o.Dur)).Wrap().Send()
			if o.Err != nil {
				c.Label(o.Err.Error()).Wrap().Selectable(true).Send()
			}
		}
		if row.LateBound {
			passesWeak(passesLateBoundText)
		}
		passesWeak(fmt.Sprintf("order %d · %s", row.Order, passPropsText(row.Properties)))
		if row.Provenance != "" {
			for rt := range c.RichTextLabel(row.Provenance) {
				rt.Small().Monospace()
			}
		}
		if reveal {
			// The schematic can be taller than the pane, so the answer to a
			// click is scrolled to, once, with as much of the schematic
			// above it as fits. What the pass is made of can be long and
			// stays below.
			c.ScrollToCursor(passesScrollBottom)
		}
		inst.renderPassInternals(reg, *row, o, has)
	}
}

// passesCostVizIDSalt namespaces the cost canvases, composed with the
// per-instance vizSeed so two PlayApp instances do not collide and distinct
// from passesVizIDSalt, which the schematic above them uses.
const passesCostVizIDSalt uint64 = 0xc057000000000000

// renderPassesCost is the ADR-0192 section under the schematic: where the time
// went, drawn rather than described.
//
// It sits in this tab because this tab is about the pass pipeline, and it is
// drawn on EVERY buffer rather than only slow ones. The measurement is taken
// regardless — the trace carries a duration per unit whatever the total — and a
// reader who only ever sees the breakdown when something is already wrong never
// learns what normal looks like. A fast buffer draws a short bar; that is the
// useful baseline against which the slow one reads as slow.
//
// Two staggered bar charts, the shape a browser's network Timing tab uses. The
// first splits one Run into compile / server / transfer, which is usually the
// whole answer to "why is this slow" — a statement that compiles for half a
// second against a server answering in four milliseconds has a client problem,
// and no amount of SQL tuning will touch it. The second expands the compile
// span into the passes that make it up, with the costliest one opened.
//
// Deliberately almost wordless. Bar length is the duration, bar offset is when
// it ran, and colour is whether the time bought a rewrite — so the reader finds
// the culprit by looking. Prose is one hovered-row caption; the caveats live in
// the heading badge's tooltip.
func (inst *PlayApp) renderPassesCost(elapsed time.Duration, summary Summary) {
	sectionhead.New("Rewrite cost").Send()
	trace, ok := inst.rewriteTraceFor()
	if !ok {
		if inst.rewriteTracePending() {
			passesWeak("Measuring this buffer's rewrite…")
			return
		}
		passesWeak("Type SQL in the Editor tab.")
		return
	}
	total := rewriteTotalCost(trace)
	inst.renderPassesCostBadge(total)

	// Pane-width probe, the Passes tab's recipe: a full-width separator, then a
	// seq-keyed rect capture right after it. One frame late, so the first frame
	// draws at a conservative width.
	c.Separator().Horizontal().Send()
	probeSeq := passesCostVizIDSalt ^ inst.vizSeed ^ 0x1
	c.CaptureUiRect(probeSeq)
	paneW := float32(560)
	if r, okR := c.CurrentApplicationState.StateManager.GetUiRect(probeSeq); okR && r.MaxX > r.MinX {
		paneW = r.MaxX - r.MinX
	}
	w := min(max(paneW-16, 320), 900)

	bars, span := rewriteWaterfall(trace)
	if len(bars) == 0 {
		passesWeak("No step measured a millisecond.")
		return
	}

	var caption string
	if runBars, runSpan, okRun := inst.runPhaseBarsFor(total, elapsed, summary); okRun {
		if h := renderCostWaterfall(passesCostVizIDSalt^inst.vizSeed^0x2, runBars, runSpan, w); h >= 0 {
			caption = runPhaseCaption(runBars[h], runSpan)
		}
		// Both charts on ONE scale, so the rewrite bars sit directly under the
		// compile span they decompose — the same relationship a network panel
		// draws when a phase is expanded. Only valid because the run tier is
		// shown solely when compile fits inside the run.
		span = runSpan
	}

	if h := renderCostWaterfall(passesCostVizIDSalt^inst.vizSeed^0x3, bars, span, w); h >= 0 {
		caption = costBarCaption(bars[h], trace)
	}
	if caption == "" {
		inst.renderPassesCostLegend()
		return
	}
	for rt := range c.RichTextLabel(caption) {
		rt.Small().Monospace()
	}
}

// renderDiagCostBadge is the section's verdict — the one number, toned by
// whether it crossed the mark. Its tooltip is where everything the chart does
// not show lives, so the pane itself stays wordless.
func (inst *PlayApp) renderPassesCostBadge(total time.Duration) {
	tone, label := badge.ToneNeutral, formatCostDur(total)+" compiling"
	if total >= rewriteCostWarn {
		tone, label = badge.ToneWarning, "slow · "+formatCostDur(total)+" compiling"
	}
	for range c.Horizontal().KeepIter() {
		badge.New(inst.ids.PrepareStr("rewrite-cost"), label).
			Tone(tone).Size(badge.SizeSm).
			Tooltip("Time this process spends rewriting the statement before it is sent, measured on the buffer that would run. " +
				"The mark is " + formatCostDur(rewriteCostWarn) + ". Each pass re-parses the statement from text, so the cost grows with " +
				"expression complexity rather than length — CTEs are disproportionately expensive, and stripping comments does not help. " +
				"It is measured on a background goroutine, so a loaded machine can inflate it. " +
				"Timings describe this measurement rather than the last Run, and the first one in a session pays a one-off parser warm-up (ADR-0192).").
			Send()
	}
}

// renderDiagCostLegend decodes the bar colours, shown when nothing is hovered.
// It is the only standing prose in the section.
func (inst *PlayApp) renderPassesCostLegend() {
	for range c.Horizontal().KeepIter() {
		for _, l := range []struct {
			tone costToneE
			text string
		}{
			{costToneRewrote, "rewrote"},
			{costToneUnchanged, "changed nothing"},
			{costToneFailed, "failed"},
		} {
			// The word carries its own bar colour — no swatch glyph. A box
			// character here is outside the bundled font's coverage and lands
			// as tofu (the glyph-fallback rule: a non-text glyph has to come
			// from icons.Ph*), and the coloured word says the same thing.
			for rt := range c.RichTextLabelColored(l.tone.color(), color.Transparent, l.text) {
				rt.Small()
			}
		}
	}
}

// runPhaseBarsFor is the run-level tier, present only when the last Run
// describes the buffer on screen. A comparison against a Run of DIFFERENT SQL
// would be the most misleading thing the pane could draw, so a stale run
// simply drops the tier rather than captioning it.
func (inst *PlayApp) runPhaseBarsFor(compile time.Duration, elapsed time.Duration, summary Summary) (bars []costBar, span time.Duration, ok bool) {
	if elapsed <= 0 || inst.lastSentSql == "" || strings.TrimSpace(inst.sql) != inst.lastSentSql {
		return
	}
	server := time.Duration(summary.ElapsedNs) * time.Nanosecond
	// The compile figure is this measurement's own rewrite, not the one the Run
	// performed (ADR-0192 §SD4), and the two genuinely differ — a cold parser
	// cache alone is worth a second. When they differ enough that compile no
	// longer FITS inside the run, the decomposition is false and the tier is
	// dropped rather than drawn with a clamped remainder: a compile bar longer
	// than the run it claims to be part of would be the most misleading thing
	// on the pane. The rewrite waterfall below stands on its own.
	if compile+server > elapsed {
		return
	}
	bars, span = runPhaseBars(compile, server, elapsed)
	return bars, span, true
}

// runPhaseCaption describes a hovered run-level bar as a share of the run —
// the number that decides whether a slow query is the client's fault.
func runPhaseCaption(b costBar, span time.Duration) string {
	s := b.Label + " · " + formatCostDur(b.Dur)
	if span > 0 {
		s += fmt.Sprintf(" · %d%% of the run", int(100*float64(b.Dur)/float64(span)+0.5))
	}
	switch b.Tone {
	case costToneClient:
		return s + " · spent here, before the request was sent"
	case costToneServer:
		return s + " · the server's own elapsed"
	case costToneTransfer:
		return s + " · round trip and Arrow decode"
	}
	return s
}

// costBarCaption describes a hovered rewrite bar: when it ran, what it cost,
// and what that bought. For a unit it also reports how many pass invocations
// happened inside it, which is the count that explains an unexpected duration.
func costBarCaption(b costBar, trace []passreg.ApplyObservation) string {
	s := b.Label + " · " + formatCostDur(b.Dur)
	if b.Tone == costToneInvalid {
		// The collapsed remainder row: a count, not a span.
		return s + " · not drawn individually"
	}
	s += " · at " + formatCostDur(b.Start)
	if b.Note != "" {
		s += " · " + b.Note + " fixed-point iterations"
	}
	switch b.Tone {
	case costToneRewrote:
		s += " · rewrote the statement"
	case costToneUnchanged:
		s += " · changed nothing, and still paid a full re-parse"
	case costToneFailed:
		s += " · failed; the statement shipped without it"
	}
	if b.Depth == 0 {
		for _, o := range trace {
			if o.Name == b.Label {
				if n := costStepCount(o.Cost); n > 0 {
					s += fmt.Sprintf(" · %d pass invocations inside", n)
				}
				break
			}
		}
	}
	return s
}

// renderPassInternals draws what is inside the selected unit. When the buffer
// was traced this is the MEASURED tree — every pass invocation the unit's Run
// actually made, with what it cost, how many fixed-point iterations it took,
// and whether it changed anything (ADR-0192). Untraced, it falls back to the
// registry's static Pass.Children listing, which says what the unit is composed
// of but nothing about what any of it costs.
//
// The measured tree is the more useful of the two and also the less complete:
// it shows the invocations that HAPPENED, so a Conditional whose predicate was
// false is simply absent rather than listed as inert.
func (inst *PlayApp) renderPassInternals(reg *passreg.Registry, row passreg.CatalogRow, o passreg.ApplyObservation, traced bool) {
	if traced && len(o.Cost.Children) > 0 {
		lines := costTreeLines(o.Cost)
		for rt := range c.RichTextLabel(fmt.Sprintf("%d pass invocations on this buffer, in the order they ran:", len(lines))) {
			rt.Small().Weak()
		}
		for _, ln := range lines {
			for rt := range c.RichTextLabel(ln) {
				rt.Small().Monospace()
			}
		}
		if s := costUnaccounted(o); s != "" {
			for rt := range c.RichTextLabel(s) {
				rt.Small().Weak()
			}
		}
		if n, wasted := wastedStepCount(o.Cost); n > 0 {
			// The standing suspicion about this pipeline, made checkable per
			// buffer: passes hand each other TEXT, so one that rewrites nothing
			// still pays a full re-parse to find that out.
			for rt := range c.RichTextLabel(fmt.Sprintf(
				"%d of them cost %s between them and rewrote nothing", n, formatCostDur(wasted))) {
				rt.Small().Weak()
			}
		}
		return
	}
	p, ok := entryPassForRow(reg, row)
	if !ok {
		return
	}
	lines := passChildrenLines(p)
	if len(lines) == 0 {
		return
	}
	for rt := range c.RichTextLabel(fmt.Sprintf("composed of %d sub-passes, in apply order:", len(p.Children))) {
		rt.Small().Weak()
	}
	for _, ln := range lines {
		for rt := range c.RichTextLabel(ln) {
			rt.Small().Monospace()
		}
	}
}
