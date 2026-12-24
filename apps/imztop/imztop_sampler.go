package imztop

import (
	"context"
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/containers/slidingwindow"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/sysmetricsbus"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

// PublishedSnapshot is the read-only frame the renderer consumes. Built
// once per Sampler tick and replaced atomically; slices are owned by
// the snapshot and never mutated after publication, so concurrent
// readers see a coherent view.
//
// All byte/sec history fields (disk/net) are stored in bytes/s; the
// plots pick the binary prefix of their axes (renderRateHistoryPlot), and the
// operations report MiB/s (historyOf).
type PublishedSnapshot struct {
	SampledAtUnixMs int64

	// HistoryEpoch identifies the continuous run of samples the History*
	// slices belong to. It changes when the frames stop continuing the
	// previous ones — a replay seeking to another range (ADR-0197 §SD12), or
	// the render path switching between the live fold and a replay one — and
	// never within a run.
	//
	// A consumer that accumulates across frames rather than reading the
	// snapshot whole (the CPU heatmap's scrolling ring is the one) must
	// compare it and rebuild when it moves. Comparing timestamps cannot serve:
	// a seek moves them in either direction and may overlap the range already
	// drawn.
	HistoryEpoch uint64

	HistoryTimeUnixSec []float64
	HistoryCPUTotal    []float64
	HistoryMemUsed     []float64
	HistoryDiskRead    []float64 // bytes/s (sum across block devices)
	HistoryDiskWrite   []float64 // bytes/s
	HistoryNetRx       []float64 // bytes/s (sum across interfaces)
	HistoryNetTx       []float64 // bytes/s
	HistoryBatteryPct  []float64

	HistoryCPUPerCore     [][]float64   // [core][time] percent
	HistoryGPUBusyPerDev  [][]float64   // [device][time] percent
	HistoryDiskReadByDev  []NamedSeries // bytes/s per block device, ordered by name
	HistoryDiskWriteByDev []NamedSeries // bytes/s per block device
	HistoryNetRxByIface   []NamedSeries // bytes/s per interface
	HistoryNetTxByIface   []NamedSeries // bytes/s per interface

	LatestCPU       *sysmsnap.CPUSnapshot
	LatestMem       *sysmsnap.MemSnapshot
	LatestDisk      *sysmsnap.DiskSnapshot
	LatestNet       *sysmsnap.NetSnapshot
	LatestBattery   *sysmsnap.BatterySnapshot
	LatestGPU       *sysmsnap.GPUSnapshot
	LatestContainer *sysmsnap.ContainerInfo
	LatestPSI       *sysmsnap.PSISnapshot
	Sensors         []sysmsnap.TempReading
	Procs           []sysmsnap.ProcInfo

	// ProcCPUSmoothed is the per-process EWMA-smoothed CPU% (α=
	// procCPUEWMAAlpha), parallel to Procs by index. Drives the
	// process-table sort key and the CPU%-cell background tint;
	// the raw Procs[i].CPUPercent stays untouched so the displayed
	// value still reflects the latest sampler-interval average.
	// Smoothing is per-PID and persists across ticks via the
	// Sampler's procCPUEWMA map (evicted when a PID disappears).
	ProcCPUSmoothed []float32

	// Topology is the static CPU containment hierarchy, delivered on the metric
	// plane (ADR-0090 SD6) rather than read in-process by the consumer. nil until
	// the first topology-bearing snapshot arrives (or if the scraper could not
	// read it); the topology panel builds its treemap from it once.
	Topology *sysmsnap.Topology

	Errors map[sysmsnap.Domain]error
}

// SamplerOptions configures a Sampler.
type SamplerOptions struct {
	UpdateInterval time.Duration
	HistoryWindow  time.Duration
}

// SamplerI is the type the render path takes: a source of PublishedSnapshot
// frames, the freeze control, and the observed cadence the top bar and the CPU
// heatmap read.
//
// [Sampler] is the live implementation, fed by a subscription to the metric
// plane. The render path takes the interface rather than the concrete type
// because ADR-0197 adds a second implementation that replays stored history
// from the ADR-0184 record store; everything downstream of Latest is
// indifferent to which one it is holding.
type SamplerI interface {
	Start(ctx context.Context)
	Latest() (snap *PublishedSnapshot)
	Pause(p bool)
	IsPaused() (p bool)
	// Interval reports the most recent observed sample cadence. Formatting is
	// the caller's — the top bar renders it with String.
	Interval() (d time.Duration)
	Close() (err error)
}

// Sampler runs a goroutine that periodically calls Bundle.Sample and
// publishes a PublishedSnapshot via atomic.Pointer.
type Sampler struct {
	// intervalNs holds the most recent OBSERVED sample cadence — the delta
	// between consecutive bundles' SampledAtUnixMs, set by onBundle and
	// initialised to SamplerOptions.UpdateInterval until the first delta is
	// known. Read by Interval() (topbar, heatmap) and by the per-process EWMA
	// as its time-constant input, so the smoothing tracks the scraper's real
	// rate (imztop does not set it — ADR-0090 SD5).
	intervalNs atomic.Int64
	// lastSampledAtMs is the previous bundle's SampledAtUnixMs, for the
	// observed-cadence delta. Owned by onBundle (single writer).
	lastSampledAtMs int64
	histN           int32

	// historyEpoch stamps every published snapshot, and moves on reset. Drawn
	// from a process-wide sequence so no two folds ever share a value: the
	// render path swaps between the live fold and a replay one without either
	// knowing, and a consumer comparing epochs has to see that as the
	// discontinuity it is. Atomic because it is written by newFold on the
	// constructing goroutine and by reset on the replay transport's, and read
	// by onBundle on whichever goroutine feeds the fold.
	historyEpoch atomic.Uint64

	timeWindow *slidingwindow.Window[float64]
	cpuTotal   *slidingwindow.Window[float64]
	memUsed    *slidingwindow.Window[float64]
	diskRead   *slidingwindow.Window[float64]
	diskWrite  *slidingwindow.Window[float64]
	netRx      *slidingwindow.Window[float64]
	netTx      *slidingwindow.Window[float64]
	batteryPct *slidingwindow.Window[float64]

	cpuPerCore *indexedWindowSet
	gpuBusy    *indexedWindowSet
	diskReadBy *namedWindowSet
	diskWriBy  *namedWindowSet
	netRxBy    *namedWindowSet
	netTxBy    *namedWindowSet

	// procCPUEWMA tracks per-process exponentially smoothed CPU% so
	// the process table's sort order and CPU%-cell tint don't
	// ping-pong when a process briefly spikes. Keyed on (PID,
	// StartedAtUnixMs) rather than PID alone — Linux PID space wraps
	// (typically under 2^22) and a freshly-spawned process inheriting
	// a recently-dead PID would otherwise inherit the dead process's
	// smoothed value. Only owned by tick(); the sampler goroutine is
	// the sole writer.
	procCPUEWMA map[procEWMAKey]float32

	latest atomic.Pointer[PublishedSnapshot]

	// localPaused freezes the published snapshot: onBundle drops frames while
	// set. It is the only pause available — the scraper (carousel host, tour,
	// or external sysmetricsd) keeps publishing regardless (unidirectional
	// plane, ADR-0090 SD5).
	localPaused atomic.Bool

	// consumer subscribes to the metric plane on the host-provided bus and
	// folds each received BundleSnapshot into the windows/EWMA above. This
	// Sampler is a pure consumer (ADR-0090): the /proc reader is a separate
	// scraper, so imztop holds no collectors and no system-state capability.
	consumer *sysmetricsbus.Consumer
}

var _ SamplerI = (*Sampler)(nil)

// NewSampler builds a pure-consumer Sampler (ADR-0090): it subscribes to the
// system-metrics plane on the host-provided bus and folds what arrives into
// sliding-window history + per-process EWMA. The /proc reader is a separate
// scraper (the carousel host's co-located one, the tour's, or an external
// sysmetricsd), so imztop builds no collectors and holds no system-state
// capability. bus is MountCtx.Bus() in the app; tests and the tour pass an
// inprocbus client fed by StartScraper. A nil bus degrades to NoopBus.
func NewSampler(opts SamplerOptions, bus app.BusI) (inst *Sampler, err error) {
	if bus == nil {
		bus = &app.NoopBus{}
	}
	inst = newFold(opts)

	consumer, cErr := sysmetricsbus.NewConsumer(sysmetricsbus.ConsumerOptions{
		Bus:     bus,
		Subject: sysmetricsbus.BundleSubjectWildcard(),
		Codec:   sysmetricsbus.NewCBORCodec(),
		Handler: inst.onBundle,
		Log:     log.Logger,
	})
	if cErr != nil {
		err = eh.Errorf("imztop: build sysmetrics consumer: %w", cErr)
		return
	}
	inst.consumer = consumer
	return
}

// foldEpochSeq mints [Sampler.historyEpoch] values. The first it hands out is
// 1, so a zero epoch never names a real fold — which is what lets a consumer
// read its own zero-valued field as "nothing drawn yet".
var foldEpochSeq atomic.Uint64

// newFold builds the windowing and smoothing state with no source attached.
//
// It is the half of a Sampler that is indifferent to where a bundle came from
// (ADR-0197 §SD1): NewSampler bolts a bus consumer onto it, and ReplaySampler
// drives the same onBundle from a store cursor. A fold on its own has a nil
// consumer, so Start and Close are written to tolerate one.
func newFold(opts SamplerOptions) (inst *Sampler) {
	if opts.UpdateInterval <= 0 {
		opts.UpdateInterval = 1 * time.Second
	}
	if opts.HistoryWindow <= 0 {
		opts.HistoryWindow = 10 * time.Minute
	}

	histN := max(int32(opts.HistoryWindow/opts.UpdateInterval), 2)

	inst = &Sampler{
		histN:       histN,
		timeWindow:  slidingwindow.New[float64](histN),
		cpuTotal:    slidingwindow.New[float64](histN),
		memUsed:     slidingwindow.New[float64](histN),
		diskRead:    slidingwindow.New[float64](histN),
		diskWrite:   slidingwindow.New[float64](histN),
		netRx:       slidingwindow.New[float64](histN),
		netTx:       slidingwindow.New[float64](histN),
		batteryPct:  slidingwindow.New[float64](histN),
		cpuPerCore:  newIndexedWindowSet(histN),
		gpuBusy:     newIndexedWindowSet(histN),
		diskReadBy:  newNamedWindowSet(histN),
		diskWriBy:   newNamedWindowSet(histN),
		netRxBy:     newNamedWindowSet(histN),
		netTxBy:     newNamedWindowSet(histN),
		procCPUEWMA: make(map[procEWMAKey]float32),
	}
	inst.intervalNs.Store(int64(opts.UpdateInterval))
	inst.historyEpoch.Store(foldEpochSeq.Add(1))
	return
}

// reset empties the fold: the history windows, the observed-cadence carry, the
// per-process EWMA and the published frame all go, and the epoch moves so a
// consumer accumulating across frames knows the run it was drawing has ended.
//
// It exists for a replay seek (ADR-0197 §SD12). Nothing about the previous
// range is true of the next one — not the plotted series, not the smoothing
// that has been converging on processes that may not exist there, not the
// cadence — and the ranges need not even be adjacent or ordered.
//
// Publishing nil rather than a half-empty frame is deliberate: the panels
// already have a state for "no snapshot", and it says the honest thing while
// the store is being read. Callers must run it on the goroutine that owns
// onBundle; the fold's windows are single-writer by contract.
func (inst *Sampler) reset() {
	inst.timeWindow.Reset()
	inst.cpuTotal.Reset()
	inst.memUsed.Reset()
	inst.diskRead.Reset()
	inst.diskWrite.Reset()
	inst.netRx.Reset()
	inst.netTx.Reset()
	inst.batteryPct.Reset()
	inst.cpuPerCore.reset()
	inst.gpuBusy.reset()
	inst.diskReadBy.reset()
	inst.diskWriBy.reset()
	inst.netRxBy.reset()
	inst.netTxBy.reset()
	clear(inst.procCPUEWMA)
	inst.lastSampledAtMs = 0
	inst.historyEpoch.Store(foldEpochSeq.Add(1))
	inst.latest.Store(nil)
}

func (inst *Sampler) Start(_ context.Context) {
	if inst.consumer == nil {
		return // a bare fold has no source of its own to start
	}
	// Pure consumer: subscribe to the metric plane. The scraper that feeds it
	// runs elsewhere (the carousel host, the tour, or an external sysmetricsd).
	if err := inst.consumer.Start(); err != nil {
		log.Error().Err(err).Msg("imztop: sysmetrics consumer subscribe failed")
	}
}

func (inst *Sampler) Latest() (snap *PublishedSnapshot) {
	snap = inst.latest.Load()
	return
}

func (inst *Sampler) Pause(p bool) {
	inst.localPaused.Store(p) // freezes the published frame; onBundle drops while set
}

func (inst *Sampler) IsPaused() (p bool) {
	return inst.localPaused.Load()
}

// Interval returns the most recent observed sample cadence (the scraper's real
// rate; see intervalNs). There is no setter — imztop does not control the
// cadence; it observes it from consecutive samples (ADR-0090 SD5).
func (inst *Sampler) Interval() (d time.Duration) {
	d = time.Duration(inst.intervalNs.Load())
	return
}

func (inst *Sampler) Close() (err error) {
	if inst.consumer != nil {
		err = inst.consumer.Close() // unsubscribe from the metric plane
	}
	return
}

// onBundle folds one received BundleSnapshot into the sliding-window history
// and the per-process CPU EWMA, then publishes a PublishedSnapshot for the
// renderer. It runs for each delivered frame on a single goroutine (inprocbus
// synchronous dispatch, or the NATS subscription goroutine), so the window
// state and procCPUEWMA need no locking. localPaused (ADR-0020 SD14) drops
// frames while the user has paused the display.
func (inst *Sampler) onBundle(bundleSnap *sysmsnap.BundleSnapshot) {
	if inst.localPaused.Load() {
		return
	}
	// Track the observed cadence (delta between consecutive samples) so the
	// EWMA time-constant and the topbar/heatmap reflect the scraper's real
	// rate, which imztop cannot set (ADR-0090 SD5). The first sample has no
	// prior, so intervalNs keeps its initial value.
	if inst.lastSampledAtMs != 0 {
		if dtMs := bundleSnap.SampledAtUnixMs - inst.lastSampledAtMs; dtMs > 0 {
			inst.intervalNs.Store(int64(time.Duration(dtMs) * time.Millisecond))
		}
	}
	inst.lastSampledAtMs = bundleSnap.SampledAtUnixMs

	inst.timeWindow.Push(float64(bundleSnap.SampledAtUnixMs) / 1000.0)
	if bundleSnap.CPU != nil {
		inst.cpuTotal.Push(float64(bundleSnap.CPU.TotalPercent))
		perCore := make([]float64, len(bundleSnap.CPU.PerCorePercent))
		for i, p := range bundleSnap.CPU.PerCorePercent {
			perCore[i] = float64(p)
		}
		inst.cpuPerCore.push(perCore)
	} else {
		inst.cpuPerCore.push(nil)
	}
	if bundleSnap.Mem != nil {
		inst.memUsed.Push(memUsedPercent(bundleSnap.Mem))
	}
	if bundleSnap.Disk != nil {
		readRate, writeRate := sumDiskIO(bundleSnap.Disk)
		inst.diskRead.Push(readRate)
		inst.diskWrite.Push(writeRate)
		inst.diskReadBy.push(diskRatesByDevice(bundleSnap.Disk, true))
		inst.diskWriBy.push(diskRatesByDevice(bundleSnap.Disk, false))
	} else {
		inst.diskReadBy.push(nil)
		inst.diskWriBy.push(nil)
	}
	if bundleSnap.Net != nil {
		rxRate, txRate := sumNetIO(bundleSnap.Net)
		inst.netRx.Push(rxRate)
		inst.netTx.Push(txRate)
		inst.netRxBy.push(netRatesByIface(bundleSnap.Net, true))
		inst.netTxBy.push(netRatesByIface(bundleSnap.Net, false))
	} else {
		inst.netRxBy.push(nil)
		inst.netTxBy.push(nil)
	}
	if bundleSnap.Battery != nil && len(bundleSnap.Battery.Batteries) > 0 {
		inst.batteryPct.Push(float64(bundleSnap.Battery.Batteries[0].Percent))
	}
	if bundleSnap.GPU != nil && len(bundleSnap.GPU.Devices) > 0 {
		busy := make([]float64, len(bundleSnap.GPU.Devices))
		for i, d := range bundleSnap.GPU.Devices {
			busy[i] = float64(d.BusyPercent)
		}
		inst.gpuBusy.push(busy)
	} else {
		inst.gpuBusy.push(nil)
	}

	// Published unfiltered and unsorted. The sort key and filter are
	// per-window state now (App.procView), so there is no one view this
	// singleton could apply on every window's behalf; each applies its own
	// at render time via App.viewProcs.
	procs := bundleSnap.Procs
	smoothed := inst.updateProcCPUEWMA(procs)

	pub := &PublishedSnapshot{
		SampledAtUnixMs:       bundleSnap.SampledAtUnixMs,
		HistoryEpoch:          inst.historyEpoch.Load(),
		HistoryTimeUnixSec:    copyFloats(inst.timeWindow.Values()),
		HistoryCPUTotal:       copyFloats(inst.cpuTotal.Values()),
		HistoryMemUsed:        copyFloats(inst.memUsed.Values()),
		HistoryDiskRead:       copyFloats(inst.diskRead.Values()),
		HistoryDiskWrite:      copyFloats(inst.diskWrite.Values()),
		HistoryNetRx:          copyFloats(inst.netRx.Values()),
		HistoryNetTx:          copyFloats(inst.netTx.Values()),
		HistoryBatteryPct:     copyFloats(inst.batteryPct.Values()),
		HistoryCPUPerCore:     inst.cpuPerCore.snapshot(),
		HistoryGPUBusyPerDev:  inst.gpuBusy.snapshot(),
		HistoryDiskReadByDev:  inst.diskReadBy.snapshot(),
		HistoryDiskWriteByDev: inst.diskWriBy.snapshot(),
		HistoryNetRxByIface:   inst.netRxBy.snapshot(),
		HistoryNetTxByIface:   inst.netTxBy.snapshot(),
		LatestCPU:             bundleSnap.CPU,
		LatestMem:             bundleSnap.Mem,
		LatestDisk:            bundleSnap.Disk,
		LatestNet:             bundleSnap.Net,
		LatestBattery:         bundleSnap.Battery,
		LatestGPU:             bundleSnap.GPU,
		LatestContainer:       bundleSnap.Container,
		LatestPSI:             bundleSnap.PSI,
		Sensors:               bundleSnap.Sensors,
		Procs:                 procs,
		ProcCPUSmoothed:       smoothed,
		Topology:              bundleSnap.Topology,
		Errors:                bundleSnap.Errors,
	}
	inst.latest.Store(pub)
}

// procEWMAKey identifies a process for EWMA bookkeeping. PID alone
// is not enough: Linux's PID space wraps (typically below 2^22) and
// a fresh process landing on a recently-dead PID would otherwise
// inherit the dead one's smoothed value. The kernel-reported
// process start time disambiguates — two processes with the same
// PID across a wrap cannot also share an identical sub-millisecond
// start time. Falls back gracefully when StartedAt is 0 (collector
// failure for that PID): such rows collapse to PID-only keying and
// the EWMA degrades to the pre-fix behaviour for that one entry
// instead of corrupting the rest of the table.
type procEWMAKey struct {
	PID       uint32
	StartedAt int64
}

// procCPUEWMATau is the EWMA *time constant* governing per-process
// CPU% smoothing. Each tick we compute the per-sample weight as
//
//	α = 1 − exp(−Δt / τ)
//
// from the sampler's current interval Δt, so the smoothing's
// real-world responsiveness stays fixed regardless of how often the
// sampler ticks. A step from 0 → 100 % reaches ~63 % of its new
// value after τ wall-clock seconds at any cadence; the previous
// constant-α implementation honoured that only at the default 1 Hz
// rate and turned into a near-no-op under tour mode's 10 Hz cadence.
//
// 1.5 s was picked to reproduce the previously-validated 1-Hz
// behaviour (α≈0.487 at Δt=1 s ≈ the old hard-coded 0.5) — felt
// "right" against real process traces during interactive
// verification; lower τ smooths less / reacts faster, higher τ
// smooths more / lags more.
const procCPUEWMATau = 1500 * time.Millisecond

// updateProcCPUEWMA folds the current sample's per-process CPU% into
// the per-PID EWMA state and returns the smoothed values aligned to
// procs by index. PIDs that disappear between ticks fall out of the
// state map automatically — we rebuild it each tick from the current
// procs slice rather than mark-and-sweep, so the map is bounded by
// the live process count and dead PIDs cannot leak memory.
//
// The per-sample weight α is derived from procCPUEWMATau and inst.Interval(),
// which is now the OBSERVED cadence (onBundle sets it from consecutive sample
// timestamps), so the smoothing tracks the scraper's real rate even though
// imztop no longer controls it (ADR-0090 SD5).
func (inst *Sampler) updateProcCPUEWMA(procs []sysmsnap.ProcInfo) (smoothed []float32) {
	n := len(procs)
	smoothed = make([]float32, n)
	next := make(map[procEWMAKey]float32, n)
	dt := inst.Interval()
	alpha := float32(1.0 - math.Exp(-float64(dt)/float64(procCPUEWMATau)))
	for i := range procs {
		key := procEWMAKey{PID: procs[i].PID, StartedAt: procs[i].StartedAtUnixMs}
		raw := procs[i].CPUPercent
		var s float32
		if prev, ok := inst.procCPUEWMA[key]; ok {
			s = alpha*raw + (1-alpha)*prev
		} else {
			// First sighting — seed from the raw value so a freshly-
			// spawned heavy process appears at the top of the sort
			// order immediately rather than ramping in over several
			// ticks from zero. Also handles the PID-reuse path: a
			// reused PID with a different StartedAt is a brand-new
			// key, so the smoothed state cannot leak.
			s = raw
		}
		smoothed[i] = s
		next[key] = s
	}
	inst.procCPUEWMA = next
	return
}

func memUsedPercent(snap *sysmsnap.MemSnapshot) (pct float64) {
	if snap.TotalBytes == 0 {
		return
	}
	pct = float64(snap.UsedBytes) * 100 / float64(snap.TotalBytes)
	return
}

// sumDiskIO adds up the devices the mounted file systems are on, which is what
// a sample lists. A loop device is left out unless there is nothing else: its
// file is on one of the others, so its traffic is already in theirs.
func sumDiskIO(snap *sysmsnap.DiskSnapshot) (readRate, writeRate float64) {
	var read, write uint64
	loopsOnly := !slices.ContainsFunc(snap.BlockDevices, func(d sysmsnap.BlockDevice) bool { return !loopDevice(d.Name) })
	for _, d := range snap.BlockDevices {
		if loopDevice(d.Name) && !loopsOnly {
			continue
		}
		read += d.ReadBytesPerSec
		write += d.WriteBytesPerSec
	}
	readRate = float64(read)
	writeRate = float64(write)
	return
}

func sumNetIO(snap *sysmsnap.NetSnapshot) (rxRate, txRate float64) {
	var rx, tx uint64
	for _, ifc := range snap.Interfaces {
		rx += ifc.RxBytesPerSec
		tx += ifc.TxBytesPerSec
	}
	rxRate = float64(rx)
	txRate = float64(tx)
	return
}

// diskRatesByDevice projects per-block-device rates into NamedValue
// pairs for the named ring set. `read` selects the read-rate axis;
// the write-rate axis flows through the same helper.
func diskRatesByDevice(snap *sysmsnap.DiskSnapshot, read bool) (out []NamedValue) {
	out = make([]NamedValue, 0, len(snap.BlockDevices))
	for _, d := range snap.BlockDevices {
		var rate uint64
		if read {
			rate = d.ReadBytesPerSec
		} else {
			rate = d.WriteBytesPerSec
		}
		out = append(out, NamedValue{Name: d.Name, Value: float64(rate)})
	}
	return
}

// netRatesByIface mirrors diskRatesByDevice for network interfaces.
func netRatesByIface(snap *sysmsnap.NetSnapshot, rx bool) (out []NamedValue) {
	out = make([]NamedValue, 0, len(snap.Interfaces))
	for _, ifc := range snap.Interfaces {
		var rate uint64
		if rx {
			rate = ifc.RxBytesPerSec
		} else {
			rate = ifc.TxBytesPerSec
		}
		out = append(out, NamedValue{Name: ifc.Name, Value: float64(rate)})
	}
	return
}

func copyFloats(src []float64) (out []float64) {
	out = make([]float64, len(src))
	copy(out, src)
	return
}
