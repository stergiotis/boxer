package imztop

import (
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap/layout"
)

// procMetricE selects what a process rectangle's AREA encodes in the Proc Map
// treemap.
type procMetricE uint8

const (
	// procMetricRSS sizes each box by resident memory (the default). Most
	// processes have meaningful RSS; the few with RSS==0 (kernel threads) floor
	// to the smallest cell (procMetricFloor), same as an idle process under CPU%.
	procMetricRSS procMetricE = iota
	// procMetricCPU sizes each box by the EWMA-smoothed CPU%. Idle processes
	// (cpu==0) floor to the smallest cell (procMetricFloor).
	procMetricCPU
	// procMetricIO sizes each box by the combined read+write storage rate.
	// Idle processes and those whose rate is unknown (sysmsnap.ProcInfo
	// IOKnown) floor to the smallest cell.
	procMetricIO
)

// procMetricFloor is the smallest area weight a leaf can take. It keeps
// zero-valued leaves (idle CPU, kernel-thread RSS==0) strictly positive AND the
// smallest cells: layout.Node.TotalSize maps a leaf Size of <=0 to a unit weight
// (1), which would otherwise make a 0-value leaf out-size any leaf whose real
// value lands in (0,1) — inverting the encoding at the low end.
const procMetricFloor = 1e-3

var procMetrics = []procMetricE{procMetricRSS, procMetricCPU, procMetricIO}

func procMetricLabel(m procMetricE) string {
	switch m {
	case procMetricCPU:
		return "CPU"
	case procMetricIO:
		return "Disk I/O"
	}
	return "Memory"
}

// procIORate is a process's combined read+write storage rate, zero when
// unknown.
func procIORate(p *sysmsnap.ProcInfo) (rate uint64) {
	if p.IOKnown {
		rate = p.IOReadBytesPerSec + p.IOWriteBytesPerSec
	}
	return
}

// procCell is the payload hung off every Proc Map layout node: a COPY of the
// source process (not a pointer into the snapshot's Procs backing array — that
// array may be reused by a future pooling codec, and procNodeObj outlives the
// snapshot until the next reconcile) plus the smoothed CPU% that drives the
// continuous load tint. A process's own container node and its synthetic
// self-leaf point at the same procCell. ProcInfo's strings are immutable, so the
// value copy is self-contained and cheap.
type procCell struct {
	info sysmsnap.ProcInfo
	cpu  float32 // EWMA-smoothed CPU% — colour tint + optional cell label
}

// procMetricValue returns a leaf's area weight in the active metric, floored to
// procMetricFloor so zero-valued leaves are the smallest cells (see that const).
func procMetricValue(p *sysmsnap.ProcInfo, cpu float32, metric procMetricE) float64 {
	v := float64(p.RSSBytes)
	switch metric {
	case procMetricCPU:
		v = float64(cpu)
	case procMetricIO:
		v = float64(procIORate(p))
	}
	if v < procMetricFloor {
		v = procMetricFloor
	}
	return v
}

// buildProcForest derives the parent→child adjacency of a process slice, keyed
// by index into infos. A process whose PPID is absent from the slice (a real
// root like PID 1, or a child orphaned by the sampler's top-N truncation) or
// which is its own parent starts a forest root. Any process left unreachable by
// a PID-reuse cycle is promoted to a root so no process is ever dropped. Mirrors
// buildProcOrder's robustness; returns children[i] = child indices and the
// ordered root indices.
func buildProcForest(infos []sysmsnap.ProcInfo) (children [][]int, roots []int) {
	n := len(infos)
	idxByPID := make(map[uint32]int, n)
	for i := range infos {
		idxByPID[infos[i].PID] = i
	}
	children = make([][]int, n)
	isChild := make([]bool, n)
	for i := range infos {
		if pi, ok := idxByPID[infos[i].PPID]; ok && pi != i {
			children[pi] = append(children[pi], i)
			isChild[i] = true
		}
	}
	for i := range infos {
		if !isChild[i] {
			roots = append(roots, i)
		}
	}
	// Cycle guard: promote any node unreachable from the natural roots. This is
	// only possible via a PID-reuse cycle where every member looks like a child.
	visited := make([]bool, n)
	var mark func(i int)
	mark = func(i int) {
		if visited[i] {
			return
		}
		visited[i] = true
		for _, ci := range children[i] {
			mark(ci)
		}
	}
	for _, r := range roots {
		mark(r)
	}
	for i := range infos {
		if !visited[i] {
			roots = append(roots, i)
			mark(i)
		}
	}
	return
}

// reconcileProcTree rebuilds the Proc Map treemap's node tree from a fresh
// process snapshot, in place under the stable synthetic root. Process nodes are
// pooled by (PID, StartedAt) — the same key the per-process CPU EWMA uses — so
// their pointer identity, which the treemap keys drill state off, survives the
// ~1 Hz rebuilds. A process that has children also gets a synthetic self-leaf
// carrying its OWN weight, because layout.Node.TotalSize ignores an interior
// node's Size (a parent's area is the sum of its children); without the
// self-leaf a heavyweight parent with light children would read as tiny.
//
// Called at most once per sample (imztop_panel_procmap.go gates on the sample
// clock), never every frame: the visible tab repaints at ~60 fps but the process
// data changes only at the ~1 Hz sample cadence, and a hidden tab is skipped
// entirely by its lazypane gate (imztop.go), so the O(n) rebuild tracks the data,
// not the frame rate.
func (inst *App) reconcileProcTree(procs []sysmsnap.ProcInfo, smoothed []float32, metric procMetricE) {
	n := len(procs)
	children, roots := buildProcForest(procs)

	// Get-or-create a stable node per process; refresh its label + payload.
	live := make(map[procEWMAKey]bool, n)
	nodeObj := make(map[*layout.Node]*procCell, n)
	nodeOf := make([]*layout.Node, n)
	for i := range procs {
		key := procEWMAKey{PID: procs[i].PID, StartedAt: procs[i].StartedAtUnixMs}
		node := inst.procNodes[key]
		if node == nil {
			node = &layout.Node{}
			inst.procNodes[key] = node
		}
		node.Name = procs[i].Name
		node.Children = node.Children[:0]
		node.Size = 0
		live[key] = true
		nodeOf[i] = node
		cpu := procs[i].CPUPercent
		if i < len(smoothed) {
			cpu = smoothed[i]
		}
		nodeObj[node] = &procCell{info: procs[i], cpu: cpu}
	}

	// Link + size. A leaf process carries its metric directly; a parent gets a
	// self-leaf (own weight) followed by its child nodes, so the container's
	// area is own + subtree. The attached guard makes PID-reuse cycles finite.
	attached := make([]bool, n)
	var attach func(i int)
	attach = func(i int) {
		attached[i] = true
		node := nodeOf[i]
		kids := children[i]
		if len(kids) == 0 {
			node.Size = procMetricValue(&procs[i], nodeObj[node].cpu, metric)
			return
		}
		self := &layout.Node{Name: procs[i].Name, Size: procMetricValue(&procs[i], nodeObj[node].cpu, metric)}
		nodeObj[self] = nodeObj[node]
		node.Children = append(node.Children, self)
		for _, ci := range kids {
			if attached[ci] {
				continue
			}
			attach(ci)
			node.Children = append(node.Children, nodeOf[ci])
		}
	}
	inst.procRoot.Children = inst.procRoot.Children[:0]
	for _, r := range roots {
		if attached[r] {
			continue
		}
		attach(r)
		inst.procRoot.Children = append(inst.procRoot.Children, nodeOf[r])
	}

	// Evict pooled nodes for processes that vanished this sample.
	for key := range inst.procNodes {
		if !live[key] {
			delete(inst.procNodes, key)
		}
	}
	inst.procNodeObj = nodeObj

	// Heal drill state. Pooled pointers keep a surviving drill path valid, so
	// DrillTo→NavigateTo no-ops (no spurious zoom) when the focused process is
	// unchanged; it re-seats if the process was reparented, resets if it
	// vanished, and drills up one level if it lost all its children.
	if inst.procTreemap != nil && inst.procTreemap.Depth() > 0 {
		focus := inst.procTreemap.Focused()
		if err := inst.procTreemap.DrillTo(focus); err != nil {
			inst.procTreemap.Reset()
		} else if len(focus.Children) == 0 {
			_ = inst.procTreemap.DrillUp(1)
		}
	}
}
