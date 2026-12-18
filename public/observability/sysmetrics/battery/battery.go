package battery

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/sysfs"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

// PowerSupplyDir is the sysfs-relative root for kernel power supplies.
const PowerSupplyDir = "class/power_supply"

// CollectorI is the public surface a battery sampler implements.
type CollectorI interface {
	Sample(ctx context.Context) (snap sysmsnap.BatterySnapshot, err error)
}

// Options configures a [Collector].
type Options struct {
	Sys     *sysfs.Reader
	NowFunc func() time.Time
}

// Collector samples /sys/class/power_supply.
type Collector struct {
	sys   *sysfs.Reader
	nowFn func() time.Time
}

// New returns a battery Collector configured by opts. The returned
// error is always nil; the signature reserves the slot for forward-compatibility.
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

type batteryEntry struct {
	name string
	typ  string
	dev  string
}

// Sample enumerates power_supply entries and returns batteries +
// AC adapters. An absent /sys/class/power_supply directory yields an
// empty Snapshot without error (low-end / virtualized hardware).
func (inst *Collector) Sample(ctx context.Context) (snap sysmsnap.BatterySnapshot, err error) {
	select {
	case <-ctx.Done():
		err = ctx.Err()
		return
	default:
	}
	snap.SampledAtUnixMs = inst.nowFn().UnixMilli()

	names, err := inst.sys.ListDir(PowerSupplyDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return
	}

	var mainsOnline bool
	var haveMains bool
	var batEntries []batteryEntry
	for _, name := range names {
		dev := filepath.Join(PowerSupplyDir, name)
		typ, terr := inst.sys.ReadString(filepath.Join(dev, "type"))
		if terr != nil {
			continue
		}
		switch typ {
		case "Mains":
			ac := inst.readAC(name, dev)
			haveMains = true
			if ac.Online {
				mainsOnline = true
			}
			snap.ACAdapters = append(snap.ACAdapters, ac)
		case "Battery", "UPS":
			batEntries = append(batEntries, batteryEntry{name: name, typ: typ, dev: dev})
		}
	}

	for _, e := range batEntries {
		if b, ok := inst.readBattery(e.name, e.typ, e.dev, haveMains, mainsOnline); ok {
			snap.Batteries = append(snap.Batteries, b)
		}
	}

	// Stable ordering (deterministic snapshots make consumer code easier).
	slices.SortFunc(snap.Batteries, func(a, b sysmsnap.BatteryStatus) int {
		return cmp.Compare(a.Name, b.Name)
	})
	slices.SortFunc(snap.ACAdapters, func(a, b sysmsnap.ACAdapter) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return
}

func (inst *Collector) readAC(name, dev string) (ac sysmsnap.ACAdapter) {
	ac.Name = name
	if v, err := inst.sys.ReadString(filepath.Join(dev, "online")); err == nil {
		ac.Online = v == "1"
	}
	return
}

// readBattery returns ok=false when the entry is not a usable battery
// (present=0, no readable percent source, etc.).
func (inst *Collector) readBattery(name, typ, dev string, haveMains, mainsOnline bool) (b sysmsnap.BatteryStatus, ok bool) {
	// Some entries have no `present` file (UPS sometimes); when present
	// exists it must read "1".
	if v, err := inst.sys.ReadString(filepath.Join(dev, "present")); err == nil {
		if v != "1" {
			return
		}
	}

	b.Name = name
	b.Type = typ
	b.SecondsToFull = -1
	b.SecondsToEmpty = -1

	pct, gotPct := inst.readPercent(dev)
	if !gotPct {
		return
	}
	b.Percent = pct

	b.State = inst.readState(dev, pct, haveMains, mainsOnline)
	b.PowerWatts = inst.readPower(dev)

	if b.State == sysmsnap.StateDischarging {
		if s, gotS := inst.readSecondsRemaining(dev, true); gotS {
			b.SecondsToEmpty = s
		}
	} else if b.State == sysmsnap.StateCharging {
		if s, gotS := inst.readSecondsRemaining(dev, false); gotS {
			b.SecondsToFull = s
		}
	}

	ok = true
	return
}

// readPercent prefers the kernel-provided `capacity`, falls back to
// energy_now/energy_full, then charge_now/charge_full.
func (inst *Collector) readPercent(dev string) (pct uint8, ok bool) {
	if v, err := inst.sys.ReadString(filepath.Join(dev, "capacity")); err == nil {
		if n, perr := strconv.ParseInt(v, 10, 32); perr == nil && n >= 0 {
			return clampPercent(n), true
		}
	}
	for _, pair := range [...][2]string{{"energy_now", "energy_full"}, {"charge_now", "charge_full"}} {
		num, nerr := inst.sys.ReadString(filepath.Join(dev, pair[0]))
		den, derr := inst.sys.ReadString(filepath.Join(dev, pair[1]))
		if nerr != nil || derr != nil {
			continue
		}
		nN, np := strconv.ParseInt(num, 10, 64)
		dN, dp := strconv.ParseInt(den, 10, 64)
		if np != nil || dp != nil || dN <= 0 {
			continue
		}
		return clampPercent(int64(math.Round(100 * float64(nN) / float64(dN)))), true
	}
	return
}

func (inst *Collector) readState(dev string, percent uint8, haveMains, mainsOnline bool) (state sysmsnap.StateE) {
	s, err := inst.sys.ReadString(filepath.Join(dev, "status"))
	if err == nil {
		switch strings.ToLower(s) {
		case "charging":
			return sysmsnap.StateCharging
		case "discharging":
			return sysmsnap.StateDischarging
		case "full":
			return sysmsnap.StateFull
		case "not charging":
			return sysmsnap.StateNotCharging
		case "unknown":
			// fall through to AC-adapter inference
		default:
			return sysmsnap.StateUnknown
		}
	}
	if !haveMains {
		return sysmsnap.StateUnknown
	}
	if mainsOnline {
		if percent >= 100 {
			return sysmsnap.StateFull
		}
		return sysmsnap.StateCharging
	}
	return sysmsnap.StateDischarging
}

func (inst *Collector) readPower(dev string) (watts float32) {
	if v, err := inst.sys.ReadString(filepath.Join(dev, "power_now")); err == nil {
		if n, perr := strconv.ParseInt(v, 10, 64); perr == nil {
			// power_now is in microwatts.
			return float32(math.Abs(float64(n)) / 1_000_000)
		}
	}
	curr, cerr := inst.sys.ReadString(filepath.Join(dev, "current_now"))
	volt, verr := inst.sys.ReadString(filepath.Join(dev, "voltage_now"))
	if cerr != nil || verr != nil {
		return 0
	}
	cN, cp := strconv.ParseInt(curr, 10, 64)
	vN, vp := strconv.ParseInt(volt, 10, 64)
	if cp != nil || vp != nil {
		return 0
	}
	// current_now in microamps; voltage_now in microvolts;
	// W = (uA / 1e6) * (uV / 1e6).
	return float32(math.Abs(float64(cN)*float64(vN)) / 1e12)
}

// readSecondsRemaining returns time-to-empty (toEmpty=true) or time-to-full.
func (inst *Collector) readSecondsRemaining(dev string, toEmpty bool) (seconds int64, ok bool) {
	// Prefer the kernel-computed fields when present.
	if toEmpty {
		if v, err := inst.sys.ReadString(filepath.Join(dev, "time_to_empty_now")); err == nil {
			if n, perr := strconv.ParseInt(v, 10, 64); perr == nil && n > 0 {
				return n, true
			}
		}
	} else {
		if v, err := inst.sys.ReadString(filepath.Join(dev, "time_to_full_now")); err == nil {
			if n, perr := strconv.ParseInt(v, 10, 64); perr == nil && n > 0 {
				return n, true
			}
		}
	}
	// Fall back to numerical derivation: seconds = X / power * 3600.
	for _, pair := range [...][3]string{
		{"energy_now", "energy_full", "power_now"},
		{"charge_now", "charge_full", "current_now"},
	} {
		now, nerr := inst.sys.ReadString(filepath.Join(dev, pair[0]))
		full, ferr := inst.sys.ReadString(filepath.Join(dev, pair[1]))
		rate, rerr := inst.sys.ReadString(filepath.Join(dev, pair[2]))
		if nerr != nil || ferr != nil || rerr != nil {
			continue
		}
		nowN, p1 := strconv.ParseInt(now, 10, 64)
		fullN, p2 := strconv.ParseInt(full, 10, 64)
		rateN, p3 := strconv.ParseInt(rate, 10, 64)
		if p1 != nil || p2 != nil || p3 != nil {
			continue
		}
		absRate := math.Abs(float64(rateN))
		if absRate < 1 {
			continue
		}
		var hours float64
		if toEmpty {
			hours = float64(nowN) / absRate
		} else {
			hours = float64(fullN-nowN) / absRate
		}
		if hours <= 0 {
			continue
		}
		return int64(math.Round(hours * 3600)), true
	}
	return
}

func clampPercent(n int64) (out uint8) {
	switch {
	case n < 0:
		return 0
	case n > 100:
		return 100
	default:
		return uint8(n)
	}
}
