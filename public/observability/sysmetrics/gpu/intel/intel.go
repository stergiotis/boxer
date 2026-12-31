//go:build linux && gpu_intel

package intel

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/drm"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/sysfs"
)

const (
	// IntelPCIVendor is the 16-bit PCI vendor id Intel uses across every
	// integrated and discrete GPU SKU. We enumerate /sys/class/drm/card*
	// and accept those whose device/vendor file matches.
	IntelPCIVendor uint16 = 0x8086

	// SysClassDRM is the sysfs-relative class root for DRM cards.
	SysClassDRM = drm.SysClassDRM

	// SysDevicesI915Type is the sysfs-relative file that exposes the
	// default i915 PMU's perf_event type id. Multi-GPU hosts also expose
	// per-device paths at devices/i915_<pci_bdf>/type.
	SysDevicesI915Type = "devices/i915/type"
)

// ErrPMUUnavailable is returned by [New] when the i915 PMU cannot be
// opened — i915 not loaded, perf_event_paranoid too strict, or no
// Intel GPUs present. Callers should treat this as a soft failure
// (render an empty GPU section, do not abort the broader Snapshot).
var ErrPMUUnavailable = errors.New("intel i915 PMU not available")

// EngineE classifies an Intel GPU engine the busy counters cover.
type EngineE uint8

const (
	EngineRender       EngineE = iota // class 0
	EngineCopy                        // class 1 (blitter)
	EngineVideo                       // class 2 (decode/encode)
	EngineVideoEnhance                // class 3 (post-processing)
)

func (e EngineE) String() (out string) {
	switch e {
	case EngineRender:
		return "render"
	case EngineCopy:
		return "copy"
	case EngineVideo:
		return "video"
	case EngineVideoEnhance:
		return "video-enhance"
	default:
		return "unknown"
	}
}

// AllEngines lists every defined [EngineE] in PMU class order.
var AllEngines = []EngineE{EngineRender, EngineCopy, EngineVideo, EngineVideoEnhance}

// Device is one Intel GPU's sample.
type Device struct {
	// Card is the /sys/class/drm/card* basename ("card0", "card1", ...).
	Card string

	// PCIID is the lowercase hex device id, e.g. "0x9a49".
	PCIID string

	// Name is the human-readable codename derived from PCIID via the
	// built-in lookup table; falls back to "Intel Graphics" when the
	// device id is unknown to this package's table.
	Name string

	// Per-engine busy percentage [0..100]. 0 on first sample (no prior
	// tick to delta against) and on engines whose perf event failed to
	// open at construction time.
	RenderBusyPercent       uint8
	CopyBusyPercent         uint8
	VideoBusyPercent        uint8
	VideoEnhanceBusyPercent uint8

	// ActualFreqMHz is the average GT frequency over the sample window.
	// 0 when the frequency counter failed to open.
	ActualFreqMHz uint32

	// RequestedFreqMHz is the average software-requested frequency.
	RequestedFreqMHz uint32
}

// Snapshot is a single sample of every detected Intel GPU.
type Snapshot struct {
	SampledAtUnixMs int64
	Devices         []Device
}

// CollectorI is the public surface an Intel GPU sampler implements.
type CollectorI interface {
	Sample(ctx context.Context) (snap Snapshot, err error)
	Close() (err error)
}

// CounterOpener constructs a single perf event handle. Production code
// uses [DefaultCounterOpener] (which calls [unix.PerfEventOpen]); tests
// inject deterministic counters.
type CounterOpener func(pmuType uint32, config uint64) (Counter, error)

// Counter abstracts one open perf event. [Counter.Read] returns the cumulative
// counter value; [Counter.Close] releases the underlying fd.
type Counter interface {
	Read() (value uint64, err error)
	Close() (err error)
}

// Options configures a [Collector].
type Options struct {
	Sys *sysfs.Reader

	// NowFunc, when non-nil, overrides the wall+monotonic clock used to
	// derive elapsed-time deltas between Samples.
	NowFunc func() time.Time

	// Opener, when non-nil, overrides the perf_event_open path. Tests
	// supply a stub that returns deterministic Counter values; production
	// callers leave this nil to use [DefaultCounterOpener].
	Opener CounterOpener
}

// Collector samples Intel GPU state via the i915 PMU. Construction opens
// one perf event per (device, engine) tuple and per-device frequency
// counters; [Collector.Close] releases all of them.
type Collector struct {
	sys     *sysfs.Reader
	nowFn   func() time.Time
	devices []*deviceState
}

type counterBaseline struct {
	val uint64
	at  time.Time
	set bool
}

type deviceState struct {
	cardIndex int
	card      string
	pciID     string
	name      string

	counters map[EngineE]Counter // engine busy counters; missing ⇒ engine unsupported
	freqAct  Counter
	freqReq  Counter

	prevEngine map[EngineE]counterBaseline
	prevFA     counterBaseline
	prevFR     counterBaseline
}

func readPMUType(sys *sysfs.Reader, rel string) (pmuType uint32, err error) {
	s, terr := sys.ReadString(rel)
	if terr != nil {
		return 0, terr
	}
	v, perr := strconv.ParseUint(strings.TrimSpace(s), 10, 32)
	if perr != nil {
		return 0, eb.Build().Str("path", rel).Str("value", s).Errorf("parse i915 PMU type: %w", perr)
	}
	return uint32(v), nil
}

// resolveCardPMUType prefers a per-device PMU path (devices/i915_<bdf>/type,
// exposed on multi-GPU hosts) and falls back to the single-GPU default path
// (devices/i915/type).
func resolveCardPMUType(sys *sysfs.Reader, card string, fallback uint32, haveFallback bool) (pmuType uint32, ok bool) {
	if bdf, hasBDF := drm.CardPCIBDF(sys, card); hasBDF {
		rel := filepath.Join("devices", "i915_"+bdf, "type")
		if v, err := readPMUType(sys, rel); err == nil {
			return v, true
		}
	}
	return fallback, haveFallback
}

// New constructs a Collector. The function probes the host for an i915
// PMU and opens perf events; it returns [ErrPMUUnavailable] (wrapped
// for diagnostics) when no usable GPU is found, so callers can branch
// on `errors.Is(err, intel.ErrPMUUnavailable)` without inspecting the
// underlying syscall error.
func New(opts Options) (inst *Collector, err error) {
	if opts.Sys == nil {
		opts.Sys = sysfs.New("")
	}
	if opts.NowFunc == nil {
		opts.NowFunc = time.Now
	}
	opener := opts.Opener
	if opener == nil {
		opener = DefaultCounterOpener
	}

	cards, derr := drm.DiscoverByVendor(opts.Sys, IntelPCIVendor)
	if derr != nil {
		err = eh.Errorf("discover Intel DRM devices: %w", derr)
		return
	}
	if len(cards) == 0 {
		err = eh.Errorf("%w: no Intel DRM cards under %s", ErrPMUUnavailable, SysClassDRM)
		return
	}

	fallbackPMUType, fallbackErr := readPMUType(opts.Sys, SysDevicesI915Type)
	haveFallback := fallbackErr == nil

	inst = &Collector{
		sys:     opts.Sys,
		nowFn:   opts.NowFunc,
		devices: make([]*deviceState, 0, len(cards)),
	}

	var openedAny bool
	var resolvedAnyPMU bool
	for _, card := range cards {
		pmuType, ok := resolveCardPMUType(opts.Sys, card.Name, fallbackPMUType, haveFallback)
		if !ok {
			continue
		}
		resolvedAnyPMU = true
		ds := &deviceState{
			cardIndex:  card.Index,
			card:       card.Name,
			pciID:      card.PCIID,
			name:       pciIDName(card.PCIID),
			counters:   map[EngineE]Counter{},
			prevEngine: map[EngineE]counterBaseline{},
		}

		for _, e := range AllEngines {
			cfg := configEngineBusy(uint64(e), 0)
			c, copErr := opener(pmuType, cfg)
			if copErr != nil {
				continue
			}
			ds.counters[e] = c
			openedAny = true
		}
		if c, copErr := opener(pmuType, configFreqActual); copErr == nil {
			ds.freqAct = c
			openedAny = true
		}
		if c, copErr := opener(pmuType, configFreqRequested); copErr == nil {
			ds.freqReq = c
			openedAny = true
		}

		if len(ds.counters) == 0 && ds.freqAct == nil && ds.freqReq == nil {
			continue
		}
		inst.devices = append(inst.devices, ds)
	}

	if !resolvedAnyPMU {
		inst = nil
		err = eh.Errorf("%w: read %s: %w", ErrPMUUnavailable, SysDevicesI915Type, fallbackErr)
		return
	}
	if !openedAny {
		// Every counter open failed — strongly suggests perf_event_paranoid > 1.
		_ = closeAll(inst)
		inst = nil
		err = eh.Errorf("%w: every perf_event_open failed (check kernel.perf_event_paranoid)", ErrPMUUnavailable)
		return
	}
	return
}

var _ CollectorI = (*Collector)(nil)

// Sample reads each open counter once and returns the per-engine busy
// percentages and per-device frequencies derived against the prior
// tick. Transient read errors on a single counter leave its previous
// baseline untouched so the next successful read computes an accurate
// delta without spiking.
func (inst *Collector) Sample(ctx context.Context) (snap Snapshot, err error) {
	select {
	case <-ctx.Done():
		err = ctx.Err()
		return
	default:
	}

	now := inst.nowFn()
	snap.SampledAtUnixMs = now.UnixMilli()
	snap.Devices = make([]Device, 0, len(inst.devices))

	for _, ds := range inst.devices {
		d := Device{Card: ds.card, PCIID: ds.pciID, Name: ds.name}

		sampleEngine := func(e EngineE) (pct uint8) {
			c, ok := ds.counters[e]
			if !ok {
				return 0
			}
			cur, rerr := c.Read()
			if rerr != nil {
				// Preserve baseline on transient read failure.
				return 0
			}
			prev := ds.prevEngine[e]
			ds.prevEngine[e] = counterBaseline{val: cur, at: now, set: true}
			if !prev.set {
				return 0
			}
			elapsed := now.Sub(prev.at)
			if elapsed <= 0 || cur < prev.val {
				return 0
			}
			elapsedNs := uint64(elapsed.Nanoseconds())
			if elapsedNs == 0 {
				return 0
			}
			v := (cur - prev.val) * 100 / elapsedNs
			if v > 100 {
				v = 100
			}
			return uint8(v)
		}

		d.RenderBusyPercent = sampleEngine(EngineRender)
		d.CopyBusyPercent = sampleEngine(EngineCopy)
		d.VideoBusyPercent = sampleEngine(EngineVideo)
		d.VideoEnhanceBusyPercent = sampleEngine(EngineVideoEnhance)

		sampleFreq := func(c Counter, prev *counterBaseline) (mhz uint32) {
			if c == nil {
				return 0
			}
			cur, rerr := c.Read()
			if rerr != nil {
				// Preserve baseline on transient read failure.
				return 0
			}
			was := *prev
			*prev = counterBaseline{val: cur, at: now, set: true}
			if !was.set {
				return 0
			}
			elapsed := now.Sub(was.at)
			if elapsed <= 0 || cur < was.val {
				return 0
			}
			return uint32(float64(cur-was.val) / elapsed.Seconds())
		}

		d.ActualFreqMHz = sampleFreq(ds.freqAct, &ds.prevFA)
		d.RequestedFreqMHz = sampleFreq(ds.freqReq, &ds.prevFR)

		snap.Devices = append(snap.Devices, d)
	}

	slices.SortFunc(snap.Devices, func(a, b Device) int {
		return cmp.Compare(a.Card, b.Card)
	})
	return
}

// Close releases every open perf event fd and returns any joined close errors.
// After Close the Collector must not be reused.
func (inst *Collector) Close() (err error) {
	err = closeAll(inst)
	inst.devices = nil
	return
}

func closeAll(inst *Collector) (err error) {
	if inst == nil {
		return nil
	}
	var errs []error
	for _, ds := range inst.devices {
		for _, c := range ds.counters {
			if cerr := c.Close(); cerr != nil {
				errs = append(errs, cerr)
			}
		}
		if ds.freqAct != nil {
			if cerr := ds.freqAct.Close(); cerr != nil {
				errs = append(errs, cerr)
			}
		}
		if ds.freqReq != nil {
			if cerr := ds.freqReq.Close(); cerr != nil {
				errs = append(errs, cerr)
			}
		}
	}
	return errors.Join(errs...)
}
