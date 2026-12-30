package imztop

import (
	"slices"
	"testing"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

func sampleProcs() (infos []sysmsnap.ProcInfo, smoothed []float32) {
	infos = procs(
		sysmsnap.ProcInfo{PID: 1, Name: "systemd", Cmd: "/sbin/init", CPUPercent: 1, RSSBytes: 100},
		sysmsnap.ProcInfo{PID: 2, Name: "postgres", Cmd: "postgres -D /var", CPUPercent: 9, RSSBytes: 900},
		sysmsnap.ProcInfo{PID: 3, Name: "bash", Cmd: "-bash", CPUPercent: 5, RSSBytes: 300},
	)
	smoothed = []float32{1, 9, 5}
	return
}

func snapOf(infos []sysmsnap.ProcInfo, smoothed []float32) (out *PublishedSnapshot) {
	return &PublishedSnapshot{Procs: infos, ProcCPUSmoothed: smoothed, SampledAtUnixMs: 1}
}

// Regression, 2026-07-24 review: sort key, filter and tree toggle were
// package globals, so two imztop windows shared them — contradicting the
// App doc, which states each Open() gets independent UI state. The tour
// wrote the same globals, so running it changed a live window's filter.
func TestProcViewIsPerWindow(t *testing.T) {
	a, b := newApp(), newApp()

	a.setProcFilter("postgres")
	a.setProcSort(ProcSortByMem)
	a.toggleProcTree()

	if got := b.procView.Filter; got != "" {
		t.Errorf("second window saw the first window's filter: %q", got)
	}
	if b.procView.SortBy != ProcSortByCPU {
		t.Errorf("second window saw the first window's sort key: %v", b.procView.SortBy)
	}
	if b.procView.Tree {
		t.Error("second window saw the first window's tree toggle")
	}
	if a.procView.Filter != "postgres" || a.procView.SortBy != ProcSortByMem || !a.procView.Tree {
		t.Errorf("first window lost its own state: %+v", a.procView)
	}
}

func TestNewAppStartsOnTheDefaultView(t *testing.T) {
	got := newApp().procView
	if got != defaultProcView() {
		t.Fatalf("procView = %+v, want %+v", got, defaultProcView())
	}
	if got.SortBy != ProcSortByCPU || !got.Desc {
		t.Fatalf("default view should sort by smoothed CPU, descending: %+v", got)
	}
}

// Repeating a sort key flips the direction; a new key picks its own
// natural direction. This behaviour moved from a package function to a
// method and must be unchanged.
func TestSetProcSortTogglesDirection(t *testing.T) {
	inst := newApp()
	inst.setProcSort(ProcSortByMem)
	if !inst.procView.Desc {
		t.Error("numeric column should start descending")
	}
	inst.setProcSort(ProcSortByMem)
	if inst.procView.Desc {
		t.Error("repeating the key should flip direction")
	}
	inst.setProcSort(ProcSortByName)
	if inst.procView.Desc {
		t.Error("name column should start ascending")
	}
}

// The published slices are shared by every window, so applying a view must
// not write through them. The filter used to compact in place into the
// input's backing array, which was safe only while the Sampler owned the
// slices outright.
func TestApplyProcViewDoesNotMutateItsInputs(t *testing.T) {
	infos, smoothed := sampleProcs()
	origInfos := append([]sysmsnap.ProcInfo(nil), infos...)
	origSmoothed := append([]float32(nil), smoothed...)

	out, outSm := applyProcView(infos, smoothed, procViewState{Filter: "postgres", SortBy: ProcSortByMem, Desc: true})
	if len(out) != 1 || out[0].Name != "postgres" {
		t.Fatalf("filter produced %+v", out)
	}
	if len(outSm) != 1 || outSm[0] != 9 {
		t.Fatalf("smoothed slice lost alignment: %v", outSm)
	}

	for i := range origInfos {
		if infos[i].PID != origInfos[i].PID || infos[i].Name != origInfos[i].Name {
			t.Fatalf("input mutated at %d: %+v, want %+v", i, infos[i], origInfos[i])
		}
	}
	for i := range origSmoothed {
		if smoothed[i] != origSmoothed[i] {
			t.Fatalf("input smoothed mutated at %d: %v, want %v", i, smoothed[i], origSmoothed[i])
		}
	}
}

// Two windows filtering the same snapshot differently must each see their
// own result — the sharp end of the in-place filtering hazard.
func TestTwoWindowsFilterTheSameSnapshotIndependently(t *testing.T) {
	infos, smoothed := sampleProcs()
	snap := snapOf(infos, smoothed)

	a, b := newApp(), newApp()
	a.setProcFilter("postgres")
	b.setProcFilter("bash")

	gotA, _ := a.viewProcs(snap)
	gotB, _ := b.viewProcs(snap)

	if len(gotA) != 1 || gotA[0].Name != "postgres" {
		t.Errorf("window A saw %+v", gotA)
	}
	if len(gotB) != 1 || gotB[0].Name != "bash" {
		t.Errorf("window B saw %+v", gotB)
	}
	if len(snap.Procs) != 3 {
		t.Errorf("the shared snapshot was rewritten: %d procs left", len(snap.Procs))
	}
}

// Applying the view moved from once per sample to once per frame, so the
// memo is what keeps the cost where it was.
func TestViewProcsMemoisesPerSnapshotAndView(t *testing.T) {
	infos, smoothed := sampleProcs()
	snap := snapOf(infos, smoothed)
	inst := newApp()

	first, _ := inst.viewProcs(snap)
	second, _ := inst.viewProcs(snap)
	if &first[0] != &second[0] {
		t.Error("same snapshot and view should reuse the cached result")
	}

	inst.setProcFilter("bash")
	afterView, _ := inst.viewProcs(snap)
	if len(afterView) != 1 {
		t.Fatalf("view change was not applied: %+v", afterView)
	}

	next := snapOf(infos, smoothed)
	next.SampledAtUnixMs = 2
	afterSnap, _ := inst.viewProcs(next)
	if len(afterSnap) != 1 || afterSnap[0].Name != "bash" {
		t.Fatalf("new snapshot lost the window's view: %+v", afterSnap)
	}
	if len(first) != 3 {
		t.Error("the earlier result was rewritten in place")
	}
}

func TestViewProcsHandlesNilSnapshot(t *testing.T) {
	infos, smoothed := newApp().viewProcs(nil)
	if infos != nil || smoothed != nil {
		t.Fatalf("nil snapshot should yield nothing, got %v / %v", infos, smoothed)
	}
}

// A filter matching nothing is distinct from no filter at all.
func TestFilterMatchingNothingYieldsNoRows(t *testing.T) {
	infos, smoothed := sampleProcs()
	inst := newApp()
	inst.setProcFilter("no-such-process")
	got, gotSm := inst.viewProcs(snapOf(infos, smoothed))
	if len(got) != 0 || len(gotSm) != 0 {
		t.Fatalf("expected no rows, got %+v / %v", got, gotSm)
	}
}

// Sorting by smoothed CPU keys off the smoothed slice, which has to stay
// index-aligned with the infos it was reordered alongside.
func TestSortKeepsSmoothedAligned(t *testing.T) {
	infos, smoothed := sampleProcs()
	inst := newApp() // defaults: smoothed CPU, descending
	got, gotSm := inst.viewProcs(snapOf(infos, smoothed))
	if len(got) != 3 || len(gotSm) != 3 {
		t.Fatalf("got %d rows / %d smoothed", len(got), len(gotSm))
	}
	want := []string{"postgres", "bash", "systemd"} // smoothed 9, 5, 1
	for i, name := range want {
		if got[i].Name != name {
			t.Fatalf("row %d = %s, want %s", i, got[i].Name, name)
		}
	}
	for i, p := range got {
		var src float32
		switch p.Name {
		case "postgres":
			src = 9
		case "bash":
			src = 5
		case "systemd":
			src = 1
		}
		if gotSm[i] != src {
			t.Fatalf("row %d (%s) smoothed = %v, want %v", i, p.Name, gotSm[i], src)
		}
	}
}

// Sorting by I/O, descending, puts a process whose rate was not measured
// last — below a measured zero, so "unknown" never reads as "idle".
func TestProcSortByIOPutsUnknownLast(t *testing.T) {
	infos := procs(
		sysmsnap.ProcInfo{PID: 1, Name: "unmeasured"},
		sysmsnap.ProcInfo{PID: 2, Name: "idle", IOKnown: true},
		sysmsnap.ProcInfo{PID: 3, Name: "writer", IOKnown: true, IOWriteBytesPerSec: 1 << 20, IOReadBytesPerSec: 10},
		sysmsnap.ProcInfo{PID: 4, Name: "reader", IOKnown: true, IOReadBytesPerSec: 1 << 20},
	)
	smoothed := []float32{0, 0, 0, 0}
	for _, tc := range []struct {
		by   ProcSortByE
		want []uint32
	}{
		{ProcSortByIOWrite, []uint32{3, 2, 4, 1}},
		{ProcSortByIORead, []uint32{4, 3, 2, 1}},
	} {
		got, _ := applyProcView(infos, smoothed, procViewState{SortBy: tc.by, Desc: true})
		pids := make([]uint32, len(got))
		for i, p := range got {
			pids[i] = p.PID
		}
		if !slices.Equal(pids, tc.want) {
			t.Errorf("sort %v desc: got %v, want %v", tc.by, pids, tc.want)
		}
	}
}

// The process table's record holds each column's sort value (an unmeasured
// I/O rate as -1), tree mode hands the grid the forest order with each
// record row's depth, and the record is rebuilt only for a new sample or
// view.
func TestProcTableRecord(t *testing.T) {
	inst := newApp()
	procs := []sysmsnap.ProcInfo{
		{PID: 1, PPID: 0, Name: "init", CPUPercent: 1},
		{PID: 2, PPID: 9, Name: "orphan", CPUPercent: 2, IOKnown: true, IOReadBytesPerSec: 7},
		{PID: 3, PPID: 1, Name: "child", CPUPercent: 3},
	}
	smoothed := []float32{0.5, 2.5, 3.5}
	snap := &PublishedSnapshot{}
	view := defaultProcView()

	rec, order, depth := inst.procTableRecord(snap, procs, smoothed, view)
	if order != nil {
		t.Fatalf("flat mode passes no order, got %v", order)
	}
	if !slices.Equal(depth, []int{0, 0, 0}) {
		t.Errorf("flat mode has no depth, got %v", depth)
	}
	if got := rec.Column(procColumnOf(ProcSortByCPU)).ValueStr(1); got != "2.5" {
		t.Errorf("smoothed CPU of row 1 = %q", got)
	}
	read := procColumnOf(ProcSortByIORead)
	if got := rec.Column(read).ValueStr(0); got != "-1" {
		t.Errorf("an unmeasured read rate keys as -1, got %q", got)
	}
	if again, _, _ := inst.procTableRecord(snap, procs, smoothed, view); again != rec {
		t.Error("the same sample and view must reuse the record")
	}

	view.Tree = true
	_, order, depth = inst.procTableRecord(snap, procs, smoothed, view)
	if !slices.Equal(order, []int64{0, 2, 1}) {
		t.Errorf("tree order = %v, want init, its child, then the orphan", order)
	}
	if !slices.Equal(depth, []int{0, 0, 1}) {
		t.Errorf("depth by record row = %v", depth)
	}
	inst.procTbl.rec.Release()
}

// Only the CPU column driving the order is tinted, and a non-sortable column
// is marked so.
func TestProcGridColumnsTint(t *testing.T) {
	inst := newApp()
	procs := []sysmsnap.ProcInfo{{PID: 1, Name: "init", CPUPercent: 40}}
	cols := inst.procGridColumns(procs, []float32{30}, []int{0}, procViewState{SortBy: ProcSortByCPU, Desc: true})
	if !cols[procColumnOf(ProcSortByCPU)].Cell(0).Filled {
		t.Error("the smoothed CPU column drives the order and is tinted")
	}
	if cols[procColumnOf(ProcSortByCPURaw)].Cell(0).Filled {
		t.Error("the raw CPU column does not drive the order")
	}
	if got := cols[procColumnOf(ProcSortByCPU)].Cell(0).Text; got != "30.0" {
		t.Errorf("smoothed cell text = %q", got)
	}
	vsz := slices.IndexFunc(procColumns, func(pc procColumn) bool { return pc.header == "Address space" })
	if !cols[vsz].NoSort {
		t.Error("VSZ does not sort")
	}
	if !cols[procColumnOf(ProcSortByMem)].DescFirst || cols[procColumnOf(ProcSortByName)].DescFirst {
		t.Error("measurements start descending, identifiers ascending")
	}
}

// The filter is a regex battery (F1): tokens are ANDed across the name and
// the command line, matched case-insensitively, and a token that does not
// compile matches literally with the view saying so.
func TestProcFilterIsARegexBattery(t *testing.T) {
	infos, smoothed := sampleProcs()
	names := func(v procViewState) (out []string) {
		got, _ := applyProcView(infos, smoothed, v)
		for i := range got {
			out = append(out, got[i].Name)
		}
		return
	}
	if got := names(procViewState{Filter: "POST -D"}); !slices.Equal(got, []string{"postgres"}) {
		t.Fatalf("two tokens, one on the name and one on the command line: %v", got)
	}
	if got := names(procViewState{Filter: "^(bash|systemd)$"}); !slices.Equal(got, []string{"systemd", "bash"}) {
		t.Fatalf("an anchored alternation: %v", got)
	}
	if got := names(procViewState{Filter: "postgres bash"}); len(got) != 0 {
		t.Fatalf("tokens are ANDed, so no process carries both: %v", got)
	}
	f := parseProcFilter("-D (")
	if !f.literal {
		t.Fatal("an unbalanced paren does not compile and should match literally")
	}
	if got := names(procViewState{Filter: "-D ("}); len(got) != 0 {
		t.Fatalf("the literal \"(\" occurs nowhere: %v", got)
	}
	if got := names(procViewState{Filter: "postgres ("}); len(got) != 0 {
		t.Fatalf("a literal token still has to match: %v", got)
	}
	if f := parseProcFilter("postgres"); f.literal {
		t.Fatal("a plain token compiles")
	}
}
