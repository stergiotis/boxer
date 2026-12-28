//go:build linux && gpu_rocm

package rocm

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/drm"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/sysfs"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

const (
	// AMDPCIVendor is the 16-bit PCI vendor id used by every AMD GPU.
	AMDPCIVendor uint16 = 0x1002

	// SysClassDRM is the sysfs-relative class root for DRM cards.
	SysClassDRM = drm.SysClassDRM
)

// Device is one AMD GPU's sample.
type Device struct {
	// Card is the /sys/class/drm/card* basename.
	Card string

	// PCIID is the lowercase hex device id, e.g. "0x1586".
	PCIID string

	// Name is the human-readable codename derived from PCIID via the
	// built-in lookup table; falls back to "AMD Graphics" when unknown.
	Name string

	// BusyPercent is amdgpu's gpu_busy_percent — overall device
	// utilization, clamped to 0..100.
	BusyPercent uint8

	// MemoryUsedBytes / MemoryTotalBytes are the VRAM accounting from
	// mem_info_vram_used and mem_info_vram_total respectively.
	MemoryUsedBytes  uint64
	MemoryTotalBytes uint64

	// TempC is the GPU temperature in Celsius, preferring hwmon/temp2_input
	// (junction) and falling back to hwmon/temp1_input (edge); sysfs reports
	// millidegrees.
	TempC float32

	// PowerWatts is the instantaneous power draw, preferring
	// hwmon/power1_average and falling back to hwmon/power1_input (RDNA3);
	// sysfs reports microwatts. 0 when not exposed.
	PowerWatts float32

	// GraphicsClockMHz is the current graphics clock in MHz. Preferred
	// source is hwmon/freq1_input (Hz); fallback is the asterisk-marked
	// row of pp_dpm_sclk.
	GraphicsClockMHz uint32

	// LimitedBy is what held the clocks down since the collector's previous
	// sample of the card, from the limit counters of gpu_metrics. None on a
	// first sample and for a card whose table has another format.
	LimitedBy sysmsnap.GPULimitE
}

// Snapshot is a single sample of every detected AMD GPU.
type Snapshot struct {
	SampledAtUnixMs int64
	Devices         []Device
}

// CollectorI is the public surface an AMD GPU sampler implements.
type CollectorI interface {
	Sample(ctx context.Context) (snap Snapshot, err error)
	Close() (err error)
}

// Options configures a [Collector].
type Options struct {
	Sys     *sysfs.Reader
	NowFunc func() time.Time
}

// Collector samples AMD GPU state from sysfs. Zero-value not directly
// usable — call [New].
type Collector struct {
	sys   *sysfs.Reader
	nowFn func() time.Time

	mu sync.Mutex
	// limits are the last limit counters read, by card.
	limits map[string]limitReading
}

// New returns a Collector configured by opts. The returned error is
// always nil; the signature reserves the slot for forward-compatibility.
func New(opts Options) (inst *Collector, err error) {
	if opts.Sys == nil {
		opts.Sys = sysfs.New("")
	}
	if opts.NowFunc == nil {
		opts.NowFunc = time.Now
	}
	inst = &Collector{sys: opts.Sys, nowFn: opts.NowFunc}
	return
}

var _ CollectorI = (*Collector)(nil)

// Sample reads /sys/class/drm/card*/device/* for every AMD GPU. An
// absent /sys/class/drm yields an empty Snapshot without error
// (matches low-end / virtualized hardware).
func (inst *Collector) Sample(ctx context.Context) (snap Snapshot, err error) {
	select {
	case <-ctx.Done():
		err = ctx.Err()
		return
	default:
	}
	snap.SampledAtUnixMs = inst.nowFn().UnixMilli()

	cards, derr := drm.DiscoverByVendor(inst.sys, AMDPCIVendor)
	if derr != nil {
		err = derr
		return
	}

	snap.Devices = make([]Device, 0, len(cards))
	for _, card := range cards {
		snap.Devices = append(snap.Devices, inst.readCard(card))
	}
	return
}

// Close is a no-op — the sysfs path holds no resources. Implemented so
// the type can satisfy [io.Closer] for symmetry with the other GPU
// adapters that do hold open fds.
func (inst *Collector) Close() (err error) {
	return nil
}

func (inst *Collector) readCard(card drm.Card) (d Device) {
	base := filepath.Join(SysClassDRM, card.Name, "device")

	d.Card = card.Name
	d.PCIID = card.PCIID
	d.Name = pciIDName(d.PCIID)

	if val, err := inst.sys.ReadString(filepath.Join(base, "gpu_busy_percent")); err == nil {
		if n, perr := strconv.ParseUint(strings.TrimSpace(val), 10, 64); perr == nil {
			if n > 100 {
				n = 100
			}
			d.BusyPercent = uint8(n)
		}
	}

	if val, err := inst.sys.ReadString(filepath.Join(base, "mem_info_vram_total")); err == nil {
		d.MemoryTotalBytes, _ = strconv.ParseUint(strings.TrimSpace(val), 10, 64)
	}
	if val, err := inst.sys.ReadString(filepath.Join(base, "mem_info_vram_used")); err == nil {
		d.MemoryUsedBytes, _ = strconv.ParseUint(strings.TrimSpace(val), 10, 64)
	}

	if hwmon, hOk := inst.findHwmon(base); hOk {
		// Prefer junction temperature (temp2_input); fall back to edge (temp1_input).
		for _, leaf := range []string{"temp2_input", "temp1_input"} {
			if val, err := inst.sys.ReadString(filepath.Join(hwmon, leaf)); err == nil {
				if n, perr := strconv.ParseInt(strings.TrimSpace(val), 10, 64); perr == nil {
					d.TempC = float32(n) / 1000
					break
				}
			}
		}
		// Prefer average power (power1_average); fall back to instantaneous power1_input (RDNA3).
		for _, leaf := range []string{"power1_average", "power1_input"} {
			if val, err := inst.sys.ReadString(filepath.Join(hwmon, leaf)); err == nil {
				if n, perr := strconv.ParseInt(strings.TrimSpace(val), 10, 64); perr == nil {
					d.PowerWatts = float32(n) / 1_000_000
					break
				}
			}
		}
		if val, err := inst.sys.ReadString(filepath.Join(hwmon, "freq1_input")); err == nil {
			if n, perr := strconv.ParseUint(strings.TrimSpace(val), 10, 64); perr == nil {
				d.GraphicsClockMHz = uint32(n / 1_000_000)
			}
		}
	}

	// Fallback when freq1_input wasn't exposed — parse pp_dpm_sclk.
	if d.GraphicsClockMHz == 0 {
		if val, err := inst.sys.ReadString(filepath.Join(base, "pp_dpm_sclk")); err == nil {
			d.GraphicsClockMHz = parseDpmCurrent(val)
		}
	}

	d.LimitedBy = inst.limitedBy(card.Name, base)

	return
}

// limitedBy reads the card's limit counters and compares them with the
// reading before.
func (inst *Collector) limitedBy(card string, base string) (limit sysmsnap.GPULimitE) {
	table, err := inst.sys.ReadFile(filepath.Join(base, "gpu_metrics"))
	if err != nil {
		return
	}
	counters, ok := parseLimitCounters(table)
	if !ok {
		return
	}
	now := limitReading{at: inst.nowFn(), counters: counters}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if before, seen := inst.limits[card]; seen {
		limit = limitBetween(before, now)
	}
	if inst.limits == nil {
		inst.limits = make(map[string]limitReading, 1)
	}
	inst.limits[card] = now
	return
}

// findHwmon returns the first hwmon* entry under <base>/hwmon.
func (inst *Collector) findHwmon(base string) (path string, ok bool) {
	dir := filepath.Join(base, "hwmon")
	names, err := inst.sys.ListDir(dir)
	if err != nil {
		return
	}
	for _, n := range names {
		if strings.HasPrefix(n, "hwmon") {
			return filepath.Join(dir, n), true
		}
	}
	return
}

// parseDpmCurrent extracts the asterisk-marked row from pp_dpm_sclk
// content. Format per amdgpu kernel docs:
//
//	0: 600Mhz
//	1: 845Mhz *
//	2: 2900Mhz
//
// Returns 0 when no row is marked or no Mhz token parses.
func parseDpmCurrent(content string) (mhz uint32) {
	for line := range strings.SplitSeq(content, "\n") {
		if !strings.Contains(line, "*") {
			continue
		}
		for _, f := range strings.Fields(line) {
			t := strings.TrimSuffix(f, "Mhz")
			t = strings.TrimSuffix(t, "MHz")
			t = strings.TrimSuffix(t, "mhz")
			if t == f {
				continue // no Mhz suffix on this token
			}
			if n, err := strconv.ParseUint(t, 10, 32); err == nil {
				return uint32(n)
			}
		}
	}
	return
}
