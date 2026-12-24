package imzrt

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/stergiotis/boxer/public/containers/slidingwindow"
	"github.com/stergiotis/boxer/public/observability/goruntime"
)

// PublishedSnapshot is the read-only frame the renderer consumes. Built once per
// Sampler tick and replaced atomically; slices are owned by the snapshot and
// never mutated after publication, so a concurrent reader sees a coherent view.
//
// Memory series are stored in bytes. The five class bands (objects / idle / stacks
// / metadata / other) partition the mapped total and stack to it; the panel
// computes their running cumulative for the stacked-area draw.
type PublishedSnapshot struct {
	SampledAtUnixMs int64

	// Shared time axis (unix seconds).
	HistTimeUnixSec []float64

	// Heap sawtooth + stacked memory-class bands (bytes).
	HistHeapObjectsBytes []float64 // also the sawtooth "heap in use" line + bottom band
	HistHeapGoalBytes    []float64 // GC trigger target
	HistIdleBytes        []float64 // heap free + unused + released
	HistStacksBytes      []float64 // heap stacks + OS thread stacks
	HistMetadataBytes    []float64 // runtime metadata
	HistOtherBytes       []float64 // other + profiling buckets
	HistTotalBytes       []float64 // total mapped (≈ sum of bands)
	HistGoroutines       []float64

	// Latest scalars for instant readouts and the status row.
	Goroutines       uint64
	GomaxProcs       uint64
	HeapObjectsBytes uint64
	HeapLiveBytes    uint64
	HeapGoalBytes    uint64
	IdleBytes        uint64
	StacksBytes      uint64
	MetadataBytes    uint64
	OtherBytes       uint64
	TotalMappedBytes uint64
	ReleasedBytes    uint64
	HeapObjectsCount uint64
	GCCyclesTotal    uint64
	GCCyclesForced   uint64
	GOGCPercent      uint64
	GOMemLimitBytes  uint64 // goruntime.MemLimitUnset when GOMEMLIMIT is not set

	// Derived current rates.
	AllocRateBytesPerSec float64
	GCPerSec             float64

	// GC dynamics (M2): rolling history plus current-interval scalars.
	HistPauseP50Ms       []float64 // rolling per-interval p50 GC pause (ms)
	HistPauseP99Ms       []float64 // rolling per-interval p99 GC pause (ms)
	HistPauseMaxMs       []float64 // rolling per-interval max GC pause (ms)
	HistGCPerSec         []float64 // total GC cycles/s
	HistGCForcedPerSec   []float64 // forced GC cycles/s
	HistAllocBytesPerSec []float64 // allocation rate (bytes/s)
	PauseP50Sec          float64
	PauseP99Sec          float64
	PauseMaxSec          float64
	PausesInWindow       uint64
	GCForcedPerSec       float64
	AllocObjPerSec       float64

	// Scheduler dynamics (M3).
	HistSchedP99Ms []float64 // rolling per-interval p99 scheduling latency (ms)
	SchedP99Sec    float64
	// Spectrogram: the current interval's per-bucket /sched/latencies counts plus
	// the bucket boundaries. The panel pushes one column per tick.
	SchedLatColCounts  []uint64
	SchedLatColBuckets []float64
	// STW pause counts this interval (gc / other). STWAvailable is false on a Go
	// version lacking /sched/pauses/total/* — the panel hides the row.
	STWGCCount    uint64
	STWOtherCount uint64
	STWAvailable  bool

	// Count of curated runtime metrics absent on this Go version (0 on a current toolchain).
	MissingMetrics int
}

// MemLimitSet reports whether GOMEMLIMIT is configured (not the unset sentinel).
func (inst *PublishedSnapshot) MemLimitSet() (set bool) {
	set = inst.GOMemLimitBytes > 0 && inst.GOMemLimitBytes < goruntime.MemLimitUnset
	return
}

// SamplerOptions configures a Sampler.
type SamplerOptions struct {
	UpdateInterval time.Duration
	HistoryWindow  time.Duration
}

// SamplerI is the public surface a Sampler implements.
type SamplerI interface {
	Start(ctx context.Context)
	Latest() (snap *PublishedSnapshot)
	Pause(p bool)
	IsPaused() (p bool)
	Close() (err error)
}

// Sampler runs a goroutine that periodically reads the Go runtime via a
// goruntime.Collector and publishes a PublishedSnapshot through atomic.Pointer.
// It is a process-wide singleton (ensureSampler): there is exactly one Go runtime
// per process, so one shared history is the correct model, and it keeps recording
// while every window is hidden.
type Sampler struct {
	coll *goruntime.Collector
	work goruntime.Snapshot // reused read buffer; never published (would alias under mutation)

	intervalNs atomic.Int64
	histN      int32

	timeWin      *slidingwindow.Window[float64]
	objectsWin   *slidingwindow.Window[float64]
	goalWin      *slidingwindow.Window[float64]
	idleWin      *slidingwindow.Window[float64]
	stacksWin    *slidingwindow.Window[float64]
	metaWin      *slidingwindow.Window[float64]
	otherWin     *slidingwindow.Window[float64]
	totalWin     *slidingwindow.Window[float64]
	goroutineWin *slidingwindow.Window[float64]

	// GC-dynamics history (M2): rolling pause percentiles (ms), GC rates
	// (cycles/s), and allocation rate (bytes/s).
	pauseP50Win *slidingwindow.Window[float64]
	pauseP99Win *slidingwindow.Window[float64]
	pauseMaxWin *slidingwindow.Window[float64]
	gcTotalWin  *slidingwindow.Window[float64]
	gcForcedWin *slidingwindow.Window[float64]
	allocWin    *slidingwindow.Window[float64]
	schedP99Win *slidingwindow.Window[float64]

	// histWork is the reused per-tick windowed histogram buffer (one delta at a
	// time); the prev* histograms hold each metric's previous cumulative snapshot.
	histWork       WindowedHistogram
	prevGCPauses   goruntime.Histogram
	prevSchedLat   goruntime.Histogram
	prevSchedGC    goruntime.Histogram
	prevSchedOther goruntime.Histogram

	// Rate-derivation state. Cumulative counters are differenced against the
	// previous tick; havePrev gates the first tick, where no rate exists yet.
	havePrev         bool
	prevAllocBytes   uint64
	prevAllocObjects uint64
	prevGCCycles     uint64
	prevGCForced     uint64
	prevTimeMs       int64

	latest atomic.Pointer[PublishedSnapshot]
	paused atomic.Bool

	cancel context.CancelFunc
	done   chan struct{}
}

var _ SamplerI = (*Sampler)(nil)

// NewSampler builds a Sampler. The error return mirrors imztop's sampler surface
// and leaves room for future construction-time validation; it is nil today.
func NewSampler(opts SamplerOptions) (inst *Sampler, err error) {
	if opts.UpdateInterval <= 0 {
		opts.UpdateInterval = 1 * time.Second
	}
	if opts.HistoryWindow <= 0 {
		opts.HistoryWindow = 10 * time.Minute
	}
	histN := max(int32(opts.HistoryWindow/opts.UpdateInterval), 2)

	inst = &Sampler{
		coll:         goruntime.NewCollector(),
		histN:        histN,
		timeWin:      slidingwindow.New[float64](histN),
		objectsWin:   slidingwindow.New[float64](histN),
		goalWin:      slidingwindow.New[float64](histN),
		idleWin:      slidingwindow.New[float64](histN),
		stacksWin:    slidingwindow.New[float64](histN),
		metaWin:      slidingwindow.New[float64](histN),
		otherWin:     slidingwindow.New[float64](histN),
		totalWin:     slidingwindow.New[float64](histN),
		goroutineWin: slidingwindow.New[float64](histN),
		pauseP50Win:  slidingwindow.New[float64](histN),
		pauseP99Win:  slidingwindow.New[float64](histN),
		pauseMaxWin:  slidingwindow.New[float64](histN),
		gcTotalWin:   slidingwindow.New[float64](histN),
		gcForcedWin:  slidingwindow.New[float64](histN),
		allocWin:     slidingwindow.New[float64](histN),
		schedP99Win:  slidingwindow.New[float64](histN),
	}
	inst.intervalNs.Store(int64(opts.UpdateInterval))
	return
}

// Start launches the sampling goroutine.
//
// lifetime: the sampler is process-wide — it is built and started once per
// process and every imzrt window reads it — so its goroutine belongs to the
// process, not to a window's scope.
func (inst *Sampler) Start(ctx context.Context) {
	runCtx, cancel := context.WithCancel(ctx)
	inst.cancel = cancel
	inst.done = make(chan struct{})
	go inst.loop(runCtx)
}

func (inst *Sampler) Latest() (snap *PublishedSnapshot) {
	snap = inst.latest.Load()
	return
}

func (inst *Sampler) Pause(p bool) { inst.paused.Store(p) }

func (inst *Sampler) IsPaused() (p bool) {
	p = inst.paused.Load()
	return
}

// IntervalLabel returns the configured tick interval as a short label for the
// top-bar status row.
func (inst *Sampler) IntervalLabel() (out string) {
	out = time.Duration(inst.intervalNs.Load()).String()
	return
}

// SetInterval changes the tick period, clamped to [100ms, 60s]. The next tick
// after the current ticker fires adopts the new period.
func (inst *Sampler) SetInterval(d time.Duration) {
	if d < 100*time.Millisecond {
		d = 100 * time.Millisecond
	}
	if d > 60*time.Second {
		d = 60 * time.Second
	}
	inst.intervalNs.Store(int64(d))
}

func (inst *Sampler) Interval() (d time.Duration) {
	d = time.Duration(inst.intervalNs.Load())
	return
}

func (inst *Sampler) Close() (err error) {
	if inst.cancel != nil {
		inst.cancel()
	}
	if inst.done != nil {
		<-inst.done
	}
	return
}

func (inst *Sampler) loop(ctx context.Context) {
	defer close(inst.done)

	inst.tick()

	cur := time.Duration(inst.intervalNs.Load())
	ticker := time.NewTicker(cur)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			inst.tick()
			next := time.Duration(inst.intervalNs.Load())
			if next != cur {
				ticker.Reset(next)
				cur = next
			}
		}
	}
}

func (inst *Sampler) tick() {
	// Pause freezes the published snapshot. Unlike imztop there is no /proc walk
	// to avoid, but skipping the read also halts the observer-effect entirely
	// while paused, which is the honest thing to do for a self-measuring app.
	if inst.paused.Load() {
		return
	}

	_ = inst.coll.Read(&inst.work)
	w := &inst.work
	nowMs := time.Now().UnixMilli()

	idle := w.HeapFree + w.HeapUnused + w.HeapReleased
	stacks := w.HeapStacks + w.OSStacks

	inst.timeWin.Push(float64(nowMs) / 1000.0)
	inst.objectsWin.Push(float64(w.HeapObjects))
	inst.goalWin.Push(float64(w.HeapGoal))
	inst.idleWin.Push(float64(idle))
	inst.stacksWin.Push(float64(stacks))
	inst.metaWin.Push(float64(w.Metadata))
	inst.otherWin.Push(float64(w.Other))
	inst.totalWin.Push(float64(w.TotalMapped))
	inst.goroutineWin.Push(float64(w.Goroutines))

	var allocRate, allocObjRate, gcRate, gcForcedRate float64
	if inst.havePrev && nowMs > inst.prevTimeMs {
		dt := float64(nowMs-inst.prevTimeMs) / 1000.0
		allocRate = float64(w.AllocBytes-inst.prevAllocBytes) / dt
		allocObjRate = float64(w.AllocObjects-inst.prevAllocObjects) / dt
		gcRate = float64(w.GCCyclesTotal-inst.prevGCCycles) / dt
		gcForcedRate = float64(w.GCCyclesForced-inst.prevGCForced) / dt
	}
	inst.prevAllocBytes = w.AllocBytes
	inst.prevAllocObjects = w.AllocObjects
	inst.prevGCCycles = w.GCCyclesTotal
	inst.prevGCForced = w.GCCyclesForced
	inst.prevTimeMs = nowMs
	inst.havePrev = true

	// Per-interval GC pause distribution from the cumulative histogram delta.
	// On the first tick prevGCPauses is empty, so the delta is all-zero and the
	// percentiles read zero — no NaN, no spurious startup spike.
	WindowDelta(w.GCPauses, inst.prevGCPauses, &inst.histWork)
	pauseP50 := inst.histWork.Quantile(0.50)
	pauseP99 := inst.histWork.Quantile(0.99)
	pauseMax := inst.histWork.Max()
	pausesInWindow := inst.histWork.Total()
	inst.prevGCPauses.Buckets = append(inst.prevGCPauses.Buckets[:0], w.GCPauses.Buckets...)
	inst.prevGCPauses.Counts = append(inst.prevGCPauses.Counts[:0], w.GCPauses.Counts...)

	inst.pauseP50Win.Push(pauseP50 * 1000)
	inst.pauseP99Win.Push(pauseP99 * 1000)
	inst.pauseMaxWin.Push(pauseMax * 1000)
	inst.gcTotalWin.Push(gcRate)
	inst.gcForcedWin.Push(gcForcedRate)
	inst.allocWin.Push(allocRate)

	// Scheduling-latency distribution: rolling p99 plus the per-interval per-bucket
	// counts the Scheduler panel scrolls into its spectrogram (one column per tick).
	WindowDelta(w.SchedLatencies, inst.prevSchedLat, &inst.histWork)
	schedP99 := inst.histWork.Quantile(0.99)
	schedColCounts := append([]uint64(nil), inst.histWork.Counts...)
	schedColBuckets := append([]float64(nil), inst.histWork.Buckets...)
	inst.prevSchedLat.Buckets = append(inst.prevSchedLat.Buckets[:0], w.SchedLatencies.Buckets...)
	inst.prevSchedLat.Counts = append(inst.prevSchedLat.Counts[:0], w.SchedLatencies.Counts...)
	inst.schedP99Win.Push(schedP99 * 1000)

	// STW pause counts this interval (gc / other); degrades when the metric is
	// absent (older Go), signalled by an empty histogram.
	stwAvail := len(w.SchedPausesGC.Buckets) > 0
	WindowDelta(w.SchedPausesGC, inst.prevSchedGC, &inst.histWork)
	stwGC := inst.histWork.Total()
	inst.prevSchedGC.Buckets = append(inst.prevSchedGC.Buckets[:0], w.SchedPausesGC.Buckets...)
	inst.prevSchedGC.Counts = append(inst.prevSchedGC.Counts[:0], w.SchedPausesGC.Counts...)
	WindowDelta(w.SchedPausesOther, inst.prevSchedOther, &inst.histWork)
	stwOther := inst.histWork.Total()
	inst.prevSchedOther.Buckets = append(inst.prevSchedOther.Buckets[:0], w.SchedPausesOther.Buckets...)
	inst.prevSchedOther.Counts = append(inst.prevSchedOther.Counts[:0], w.SchedPausesOther.Counts...)

	pub := &PublishedSnapshot{
		SampledAtUnixMs:      nowMs,
		HistTimeUnixSec:      copyFloats(inst.timeWin.Values()),
		HistHeapObjectsBytes: copyFloats(inst.objectsWin.Values()),
		HistHeapGoalBytes:    copyFloats(inst.goalWin.Values()),
		HistIdleBytes:        copyFloats(inst.idleWin.Values()),
		HistStacksBytes:      copyFloats(inst.stacksWin.Values()),
		HistMetadataBytes:    copyFloats(inst.metaWin.Values()),
		HistOtherBytes:       copyFloats(inst.otherWin.Values()),
		HistTotalBytes:       copyFloats(inst.totalWin.Values()),
		HistGoroutines:       copyFloats(inst.goroutineWin.Values()),

		Goroutines:       w.Goroutines,
		GomaxProcs:       w.GomaxProcs,
		HeapObjectsBytes: w.HeapObjects,
		HeapLiveBytes:    w.HeapLive,
		HeapGoalBytes:    w.HeapGoal,
		IdleBytes:        idle,
		StacksBytes:      stacks,
		MetadataBytes:    w.Metadata,
		OtherBytes:       w.Other,
		TotalMappedBytes: w.TotalMapped,
		ReleasedBytes:    w.HeapReleased,
		HeapObjectsCount: w.HeapObjectsCount,
		GCCyclesTotal:    w.GCCyclesTotal,
		GCCyclesForced:   w.GCCyclesForced,
		GOGCPercent:      w.GOGCPercent,
		GOMemLimitBytes:  w.GOMemLimit,

		AllocRateBytesPerSec: allocRate,
		GCPerSec:             gcRate,

		HistPauseP50Ms:       copyFloats(inst.pauseP50Win.Values()),
		HistPauseP99Ms:       copyFloats(inst.pauseP99Win.Values()),
		HistPauseMaxMs:       copyFloats(inst.pauseMaxWin.Values()),
		HistGCPerSec:         copyFloats(inst.gcTotalWin.Values()),
		HistGCForcedPerSec:   copyFloats(inst.gcForcedWin.Values()),
		HistAllocBytesPerSec: copyFloats(inst.allocWin.Values()),
		PauseP50Sec:          pauseP50,
		PauseP99Sec:          pauseP99,
		PauseMaxSec:          pauseMax,
		PausesInWindow:       pausesInWindow,
		GCForcedPerSec:       gcForcedRate,
		AllocObjPerSec:       allocObjRate,

		HistSchedP99Ms:     copyFloats(inst.schedP99Win.Values()),
		SchedP99Sec:        schedP99,
		SchedLatColCounts:  schedColCounts,
		SchedLatColBuckets: schedColBuckets,
		STWGCCount:         stwGC,
		STWOtherCount:      stwOther,
		STWAvailable:       stwAvail,

		MissingMetrics: w.Missing,
	}
	inst.latest.Store(pub)
}

func copyFloats(src []float64) (out []float64) {
	out = make([]float64, len(src))
	copy(out, src)
	return
}
