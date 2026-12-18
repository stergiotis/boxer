package disk

import (
	"bytes"
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/deltaclock"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/procfs"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/sysfs"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

const (
	// SysClassBlockDir is the sysfs-relative root for kernel block devices.
	SysClassBlockDir = "class/block"

	// MountsRel is the procfs-relative path for the live mount table.
	MountsRel = "self/mounts"

	// FilesystemsRel is the procfs-relative path for the kernel's
	// supported-filesystems list, used to classify pseudo vs real fs.
	FilesystemsRel = "filesystems"

	// SectorSize is the kernel's reported sector size for /sys/block stat
	// counters. Always 512 regardless of the underlying device's logical
	// or physical block size — see Documentation/admin-guide/iostats.rst.
	SectorSize uint64 = 512
)

// CollectorI is the public surface a disk sampler implements.
type CollectorI interface {
	Sample(ctx context.Context) (snap sysmsnap.DiskSnapshot, err error)
}

// StatfsFunc returns the capacity of the filesystem rooted at path. The
// default implementation calls [unix.Statfs]; tests inject a synthetic
// implementation.
type StatfsFunc func(path string) (cap sysmsnap.DiskCapacity, err error)

// DeviceResolver maps a mount entry's device field to a /sys/class/block
// entry name. The default implementation uses [filepath.EvalSymlinks]
// when the path exists, falling back to [filepath.Base]; tests can
// override to return synthetic block names.
type DeviceResolver func(device string) (blockName string)

// Options configures a [Collector].
type Options struct {
	Proc *procfs.Reader
	Sys  *sysfs.Reader

	// StatfsFunc, when non-nil, overrides the live statvfs path. Default:
	// [unix.Statfs] against the absolute mount-point string.
	StatfsFunc StatfsFunc

	// DeviceResolver, when non-nil, overrides /dev → /sys/class/block
	// name resolution. Default: EvalSymlinks then basename.
	DeviceResolver DeviceResolver

	// NowFunc, when non-nil, overrides the wall+monotonic clock.
	NowFunc func() time.Time

	// PhysicalOnly drops mounts whose fstype is marked "nodev" in
	// /proc/filesystems. Default false (return everything).
	PhysicalOnly bool

	// SkipSwap drops mount entries whose fstype is "swap".
	SkipSwap bool
}

// Collector samples the live mount table and per-block-device I/O.
// Callers must serialize [Collector.Sample] calls.
type Collector struct {
	proc           *procfs.Reader
	sys            *sysfs.Reader
	statfsFn       StatfsFunc
	resolveDev     DeviceResolver
	nowFn          func() time.Time
	physicalOnly   bool
	skipSwap       bool
	realFSCache    map[string]bool
	realFSCacheTry bool

	prev map[string]ioTick
}

type ioTick struct {
	sectorsRead    deltaclock.Tick
	sectorsWritten deltaclock.Tick
	ioTicksMs      deltaclock.Tick
}

// New returns a disk Collector configured by opts. The returned error
// is always nil; the signature reserves the slot for forward-compatibility.
func New(opts Options) (inst *Collector, err error) {
	if opts.Proc == nil {
		opts.Proc = procfs.New("")
	}
	if opts.Sys == nil {
		opts.Sys = sysfs.New("")
	}
	if opts.StatfsFunc == nil {
		opts.StatfsFunc = realStatfs
	}
	if opts.DeviceResolver == nil {
		opts.DeviceResolver = realDeviceResolver
	}
	if opts.NowFunc == nil {
		opts.NowFunc = time.Now
	}
	inst = &Collector{
		proc:         opts.Proc,
		sys:          opts.Sys,
		statfsFn:     opts.StatfsFunc,
		resolveDev:   opts.DeviceResolver,
		nowFn:        opts.NowFunc,
		physicalOnly: opts.PhysicalOnly,
		skipSwap:     opts.SkipSwap,
		prev:         map[string]ioTick{},
	}
	return
}

var _ CollectorI = (*Collector)(nil)

// Sample reads /proc/self/mounts, calls statvfs per mountpoint, and
// reads /sys/class/block/*/stat for unique block devices.
func (inst *Collector) Sample(ctx context.Context) (snap sysmsnap.DiskSnapshot, err error) {
	select {
	case <-ctx.Done():
		err = ctx.Err()
		return
	default:
	}

	now := inst.nowFn()
	snap.SampledAtUnixMs = now.UnixMilli()

	realFS := inst.realFilesystems()

	rawMounts, rerr := inst.proc.ReadFile(MountsRel)
	if rerr != nil {
		err = eh.Errorf("read /proc/self/mounts: %w", rerr)
		return
	}

	// seenBlocks records whether a blockName had a readable /sys/class/block/<name>/stat.
	seenBlocks := map[string]bool{}
	for line := range procfs.IterLines(rawMounts) {
		select {
		case <-ctx.Done():
			err = ctx.Err()
			return
		default:
		}
		var f0, f1, f2, f3 []byte
		idx := 0
		for f := range procfs.IterFields(line) {
			switch idx {
			case 0:
				f0 = f
			case 1:
				f1 = f
			case 2:
				f2 = f
			case 3:
				f3 = f
			}
			idx++
			if idx == 4 {
				break
			}
		}
		if idx < 3 {
			continue
		}
		fstype := unescapeMountField(string(f2))
		if inst.skipSwap && fstype == "swap" {
			continue
		}
		isReal := realFS[fstype]
		if inst.physicalOnly && !isReal {
			continue
		}

		m := sysmsnap.DiskMount{
			Device:     unescapeMountField(string(f0)),
			MountPoint: unescapeMountField(string(f1)),
			FSType:     fstype,
			Options:    unescapeMountField(string(f3)),
			Real:       isReal,
		}

		if cap, cerr := inst.statfsFn(m.MountPoint); cerr == nil {
			m.Capacity = cap
		}

		blockName := inst.resolveDev(m.Device)
		if blockName != "" {
			if ok, already := seenBlocks[blockName]; already {
				if ok {
					m.BlockName = blockName
				}
			} else {
				bd, ok := inst.sampleBlock(now, blockName)
				seenBlocks[blockName] = ok
				if ok {
					m.BlockName = blockName
					snap.BlockDevices = append(snap.BlockDevices, bd)
				}
			}
		}
		snap.Mounts = append(snap.Mounts, m)
	}

	// Drop disappeared block devices from prior-tick state.
	for k := range inst.prev {
		if !seenBlocks[k] {
			delete(inst.prev, k)
		}
	}

	slices.SortFunc(snap.Mounts, func(a, b sysmsnap.DiskMount) int {
		if c := cmp.Compare(a.MountPoint, b.MountPoint); c != 0 {
			return c
		}
		return cmp.Compare(a.Device, b.Device)
	})
	slices.SortFunc(snap.BlockDevices, func(a, b sysmsnap.BlockDevice) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return
}

func (inst *Collector) realFilesystems() (out map[string]bool) {
	if inst.realFSCacheTry {
		return inst.realFSCache
	}
	raw, err := inst.proc.ReadFile(FilesystemsRel)
	if err != nil {
		return nil
	}
	out = map[string]bool{}
	for line := range procfs.IterLines(raw) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		if bytes.HasPrefix(trimmed, []byte("nodev")) {
			continue
		}
		var fstype string
		for f := range procfs.IterFields(trimmed) {
			fstype = string(f)
			break
		}
		if fstype != "" {
			out[fstype] = true
		}
	}
	inst.realFSCache = out
	inst.realFSCacheTry = true
	return out
}

func (inst *Collector) sampleBlock(now time.Time, name string) (bd sysmsnap.BlockDevice, ok bool) {
	raw, err := inst.sys.ReadString(filepath.Join(SysClassBlockDir, name, "stat"))
	if err != nil {
		return
	}
	fields := strings.Fields(raw)
	if len(fields) < 10 {
		return
	}
	sectorsRead, err1 := strconv.ParseUint(fields[2], 10, 64)
	sectorsWritten, err2 := strconv.ParseUint(fields[6], 10, 64)
	ioTicksMs, err3 := strconv.ParseUint(fields[9], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return
	}

	bd.Name = name

	// The block-layer counters are 64-bit: a backward step (device reset)
	// clamps to 0 rather than being read as a rollover.
	cur := ioTick{
		sectorsRead:    deltaclock.Tick{At: now, Value: sectorsRead},
		sectorsWritten: deltaclock.Tick{At: now, Value: sectorsWritten},
		ioTicksMs:      deltaclock.Tick{At: now, Value: ioTicksMs},
	}
	if prev, primed := inst.prev[name]; primed {
		read, elapsed := deltaclock.Diff(prev.sectorsRead, cur.sectorsRead, 0)
		written, _ := deltaclock.Diff(prev.sectorsWritten, cur.sectorsWritten, 0)
		busyMs, _ := deltaclock.Diff(prev.ioTicksMs, cur.ioTicksMs, 0)
		bd.ReadBytesPerSec = uint64(deltaclock.RatePerSecond(read*SectorSize, elapsed))
		bd.WriteBytesPerSec = uint64(deltaclock.RatePerSecond(written*SectorSize, elapsed))
		if elapsedMs := elapsed.Milliseconds(); busyMs > 0 && elapsedMs > 0 {
			bd.BusyPercent = uint8(max(min(int64(busyMs)*100/elapsedMs, 100), 0))
		}
	}
	inst.prev[name] = cur
	ok = true
	return
}

// unescapeMountField reverses Linux's seq_escape octal encoding used in
// /proc/self/mounts (\040 space, \011 tab, \012 newline, \134 backslash).
func unescapeMountField(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+3 < len(s) &&
			s[i+1] >= '0' && s[i+1] <= '3' &&
			s[i+2] >= '0' && s[i+2] <= '7' &&
			s[i+3] >= '0' && s[i+3] <= '7' {
			val := (s[i+1]-'0')*64 + (s[i+2]-'0')*8 + (s[i+3] - '0')
			b.WriteByte(val)
			i += 4
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// realDeviceResolver is the production [DeviceResolver].
func realDeviceResolver(device string) (blockName string) {
	if device == "" {
		return ""
	}
	if !strings.HasPrefix(device, "/") {
		return ""
	}
	if real, err := filepath.EvalSymlinks(device); err == nil {
		return filepath.Base(real)
	}
	return filepath.Base(device)
}

func computeCapacity(unitSize, totalBlocks, freeBlocks, availBlocks uint64) (cap sysmsnap.DiskCapacity) {
	if unitSize == 0 {
		unitSize = 4096
	}
	cap.TotalBytes = totalBlocks * unitSize
	cap.FreeBytes = availBlocks * unitSize
	if totalBlocks >= freeBlocks {
		cap.UsedBytes = (totalBlocks - freeBlocks) * unitSize
	}
	if cap.TotalBytes > 0 {
		cap.UsedPercent = float32(cap.UsedBytes) * 100 / float32(cap.TotalBytes)
	}
	return
}
