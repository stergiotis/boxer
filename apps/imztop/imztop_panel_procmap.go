package imztop

import (
	"fmt"
	"math"
	"strings"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap/layout"
)

const (
	// procMapMinW / procMapMinH floor the dynamically-sized treemap canvas;
	// below the floor the tab's ScrollArea scrolls instead of collapsing the
	// tree. procMapScrollbarAllowPx is shaved off the width while the vertical
	// scrollbar shows so the Vscroll-only ScrollArea does not clip the right
	// edge. Mirrors the topology panel's floors.
	procMapMinW             float32 = 360
	procMapMinH             float32 = 320
	procMapScrollbarAllowPx float32 = 16
	// procMapReservedBelowPx leaves room under the tree for the treemap's own
	// breadcrumb/status chrome and the hover-detail line when sizing to the pane.
	procMapReservedBelowPx float32 = 104
)

// initProcMap builds the Proc Map treemap once, on the first frame the panel is
// shown. The tree itself is (re)built from every sample by reconcileProcTree;
// here we only wire the stable root, the node pool, and the coloring: a
// monochrome depth base (shared with the topology panel, so nesting reads as
// brightness) overridden by a continuous CPU-load tint (the same sequential
// palette the CPU heatmap uses), so heat reads as colour and never competes
// with hierarchy.
func (inst *App) initProcMap() {
	inst.procRoot = &layout.Node{Name: "System"}
	inst.procNodes = make(map[procEWMAKey]*layout.Node)
	inst.procNodeObj = make(map[*layout.Node]*procCell)

	// Non-process nodes (the synthetic root) return NaN (ok=false) and fall
	// through to the monochrome depth base. Layer order matters: DepthColoring
	// always returns ok, so depth is FIRST and the load override LAST
	// (CompositeColoring is last-ok-wins) — the topology panel's idiom.
	// Per-process CPU% reaches NumCPU*100 (a process pegging N cores reads
	// N*100), so normalise by the logical-core count to a machine-fraction in
	// [0,100] before the [0,100] tint domain — otherwise every process using
	// >=1 core saturates to the top colour and the "colour = CPU load" encoding
	// collapses to binary for exactly the busy multithreaded processes you hunt.
	loadFn := func(n *layout.Node) float64 {
		pc := inst.procNodeObj[n]
		if pc == nil {
			return math.NaN()
		}
		cores := max(inst.procCores, 1)
		return float64(pc.cpu) / float64(cores)
	}
	coloring := treemap.CompositeColoring(
		treemap.DepthColoring(topoDepthPalette()),
		treemap.ContinuousColoring(cpuHeatmapPalette(), loadFn, 0, 100),
	)
	// Sized per-frame to fill the dock pane. NestingAll renders the whole
	// forest at once (lstopo-style); drilling into a top-level box still
	// works.
	inst.procTreemap = treemap.New(inst.ids, "imztop-procmap", inst.procRoot, treemap.Options{
		MaxNestingDepth: treemap.NestingAll,
		Coloring:        coloring,
		CellLabel:       inst.procMapCellLabel,
		FormatValue:     inst.procMapValue,
	})
}

// procMapCellLabel is the treemap's optional secondary line: the humanized area
// metric (RSS, CPU% or I/O rate) on each leaf / off-path cell. It reads the
// metric the tree was last built with (procBuiltMetric) so the label and the
// rectangle area always agree.
func (inst *App) procMapCellLabel(n *layout.Node) string {
	pc := inst.procNodeObj[n]
	if pc == nil {
		return ""
	}
	switch inst.procBuiltMetric {
	case procMetricCPU:
		return fmt.Sprintf("%.0f%%", pc.cpu)
	case procMetricIO:
		if !pc.info.IOKnown {
			return ""
		}
		return humanBytes(procIORate(&pc.info)) + "/s"
	}
	return humanBytes(pc.info.RSSBytes)
}

// procMapValue writes what a box's area stands for: the metric summed over the
// process and everything it started, where procMapCellLabel has the process
// alone.
func (inst *App) procMapValue(v float64) string {
	switch inst.procBuiltMetric {
	case procMetricCPU:
		return fmt.Sprintf("%.0f%% CPU", v)
	case procMetricIO:
		return humanBytes(uint64(v)) + "/s"
	}
	return humanBytes(uint64(v)) + " memory"
}

// renderProcMapPanel draws the process tree as a treemap: processes nested by
// PPID, each rectangle sized by RSS (or CPU% or I/O rate) and tinted by CPU load. See
// ADR-0020 (Update).
//
// The tree is rebuilt only when a new sample lands or the area metric changes,
// never per frame: the visible tab repaints at ~60 fps but the process data
// changes at the ~1 Hz sample cadence, so the O(n) rebuild is gated on the
// sample clock. A hidden tab is skipped entirely by its lazypane gate
// (imztop.go); on re-show the stale sample clock triggers one catch-up rebuild.
func (inst *App) renderProcMapPanel(snap *PublishedSnapshot) {
	if inst.procTreemap == nil {
		inst.initProcMap()
	}

	// Same view-applied procs the process table renders, so the two panels
	// agree on what is in scope. The rebuild is keyed on the view as well
	// as the sample: while the Sampler applied the filter, changing it
	// produced a new sample id and that alone triggered the rebuild.
	procs, smoothed := inst.viewProcs(snap)
	if snap != nil && len(procs) > 0 &&
		(snap.SampledAtUnixMs != inst.procLastSampleMs ||
			inst.procMetric != inst.procBuiltMetric ||
			inst.procView != inst.procBuiltView) {
		inst.procLastSampleMs = snap.SampledAtUnixMs
		inst.procBuiltMetric = inst.procMetric
		inst.procBuiltView = inst.procView
		inst.reconcileProcTree(procs, smoothed, inst.procMetric)
	}

	// Logical-core count for the CPU-load tint normalisation (loadFn). Machine-
	// constant; refreshed from the snapshot so it's known before Render.
	if snap != nil && snap.LatestCPU != nil && snap.LatestCPU.LogicalCores > 0 {
		inst.procCores = int(snap.LatestCPU.LogicalCores)
	}

	if len(inst.procRoot.Children) == 0 {
		c.Label("No process is in view. Clear the filter over the process table to see them all.").Send()
		return
	}

	// Area-metric switch (RSS / CPU% / I/O) as a ComboBox — the topology panel's
	// dim-switch idiom, so the two treemap panels read the same.
	for range c.Horizontal().KeepIter() {
		c.Label("Box size").Send()
		for range c.ComboBox(
			inst.ids.PrepareStr("procmap-metric-cb"),
			c.WidgetText().Text("").Keep(),
			c.WidgetText().Text(procMetricLabel(inst.procMetric)).Keep(),
		).KeepIter() {
			for i, m := range procMetrics {
				sel := m == inst.procMetric
				if c.Button(inst.ids.PrepareSeq(uint64(0x320+i)), c.Atoms().Text(procMetricLabel(m)).Keep()).
					Selected(sel).
					FrameWhenInactive(!sel).
					Frame(true).
					SendResp().HasPrimaryClicked() {
					gestureOr(inst, opSetProcMapMetric, SetProcMapMetricArgs{Metric: procMetricNames[m]}, func() { inst.procMetric = m })
				}
			}
		}
		c.Label(fmt.Sprintf("%s under their parents; %s. Click a box to look inside it.", procCountText(len(procs), len(snap.Procs)), busierLooks())).Send()
	}
	c.AddSpace(inst.spaceInner())

	// Size the treemap to the pane, reserving room below for the hover line.
	// One-frame lag on the seq-keyed pane probe — the CPU-heatmap / topology
	// idiom.
	var w, h float32 // zero keeps the treemap's last size
	availW, availH, _ := inst.capturePane("procmap")
	if availW > 0 && availH > 0 &&
		!math.IsNaN(float64(availW)) && !math.IsNaN(float64(availH)) {
		w, h = availW, availH-procMapReservedBelowPx
		if h < procMapMinH {
			h = procMapMinH
			w -= procMapScrollbarAllowPx // vertical scrollbar is showing
		}
		if w < procMapMinW {
			w = procMapMinW
		}
	}
	inst.procEvents = inst.procTreemap.Render(w, h)

	c.AddSpace(inst.spaceTight())
	inst.renderProcMapHoverDetail()
}

// renderProcMapHoverDetail prints a one-line readout for the hovered process:
// PID, name, user, smoothed CPU%, RSS, I/O rates when known, and the command
// line.
func (inst *App) renderProcMapHoverDetail() {
	n := inst.procEvents.Hovered
	if n == nil {
		for rt := range c.RichTextLabel("Point at a box to read what it is") {
			rt.Small().Weak()
		}
		return
	}
	pc := inst.procNodeObj[n]
	if pc == nil {
		c.Label(n.Name).Send()
		return
	}
	p := pc.info
	var b strings.Builder
	fmt.Fprintf(&b, "PID %d · %s", p.PID, p.Name)
	if p.User != "" {
		fmt.Fprintf(&b, " · %s", p.User)
	}
	fmt.Fprintf(&b, " · %.0f%% CPU · %s memory", pc.cpu, humanBytes(p.RSSBytes))
	if p.IOKnown {
		fmt.Fprintf(&b, " · %s/s read, %s/s written", humanBytes(p.IOReadBytesPerSec), humanBytes(p.IOWriteBytesPerSec))
	}
	if p.Cmd != "" {
		fmt.Fprintf(&b, " · %s", p.Cmd)
	}
	c.Label(b.String()).Send()
}
