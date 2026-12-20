package proc

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io/fs"
	"iter"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/procfs"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

const (
	// DefaultClkTckHz is the kernel USER_HZ tick rate. The Linux default
	// has been 100 since 2.4.x; tunables (CONFIG_HZ_250, CONFIG_HZ_1000)
	// are rare and the consumer can override via [Options.ClkTckHz].
	DefaultClkTckHz uint32 = 100

	// KernelThreadDaemonPID is the well-known kthreadd pid; any process
	// with PPid == 2 is a kernel thread.
	KernelThreadDaemonPID uint32 = 2

	// CmdMaxBytes is the per-process limit on Cmd field length. Matches
	// btop's 1000-byte cap (btop_collect.cpp:3126) so very long
	// command lines do not blow up Snapshot memory.
	CmdMaxBytes = 1000

	// DefaultComponentEnvVar is the environment variable carrying the
	// ADR-0126 topology mark. The literal mirrors keelson/runtime/topo
	// EnvVarName — this package sits below keelson and cannot import it;
	// a sysmscrape test asserts the two stay equal.
	DefaultComponentEnvVar = "BOXER_COMPONENT"

	// ComponentValueMaxBytes caps the reported mark value. Registry
	// tokens are short; the cap keeps a pathological environ entry from
	// bloating every snapshot.
	ComponentValueMaxBytes = 128
)

// CollectorI is the public surface a process-table sampler implements.
type CollectorI interface {
	All(ctx context.Context) iter.Seq2[sysmsnap.ProcInfo, error]
	Sample(ctx context.Context) (infos []sysmsnap.ProcInfo, err error)
}

// UserLookupFunc maps a numeric uid to a username. The default
// implementation uses [os/user.LookupId] (Linux: pure-Go NSS via
// /etc/passwd, /etc/nsswitch.conf, sssd if configured).
type UserLookupFunc func(uid uint32) (name string)

// Options configures a [Collector].
type Options struct {
	Proc *procfs.Reader

	// NowFunc, when non-nil, overrides the wall+monotonic clock.
	NowFunc func() time.Time

	// UserLookup, when non-nil, overrides uid → username resolution.
	UserLookup UserLookupFunc

	// ClkTckHz is the kernel USER_HZ tick rate. 0 means use
	// [DefaultClkTckHz] (100).
	ClkTckHz uint32

	// PageSize is the kernel page size in bytes. 0 means use
	// [os.Getpagesize].
	PageSize uint32

	// NumCPUs is the logical CPU count used in the per-CPU view of
	// CPUPercent. 0 means use [runtime.NumCPU].
	NumCPUs int32

	// MaxProcs caps the number of processes returned per [Collector.Sample]
	// call. 0 means unlimited (every visible PID is fully sampled). When
	// >0, every PID is still measured via comm + stat + io so CPU%, RSS
	// and I/O rates are available, then the slice is truncated to MaxProcs
	// entries ordered by CPU% desc (RSS desc tiebreak — keeps freshly-
	// spawned heavyweights visible before their first CPU delta).
	// Component-marked processes (ADR-0126) are cap-exempt: the
	// appliance's own components must stay visible regardless of CPU
	// rank. The top MaxProcs by I/O rate are kept as well, so the result
	// holds at most 2*MaxProcs unmarked processes plus every marked one.
	// /proc/[pid]/cmdline and /proc/[pid]/status are
	// only read for the survivors, which is where most of the per-tick
	// syscall and heap pressure live on a busy host.
	MaxProcs uint32

	// IncludeKernelThreads, when true, includes kthreadd (pid 2) and its
	// children in the snapshot. Default false.
	IncludeKernelThreads bool

	// ComponentEnvVar names the environment variable read from
	// /proc/[pid]/environ as the ADR-0126 topology mark. Empty means
	// [DefaultComponentEnvVar].
	ComponentEnvVar string
}

// Collector samples the Linux process table.
type Collector struct {
	proc          *procfs.Reader
	nowFn         func() time.Time
	userLookup    UserLookupFunc
	clkTck        uint64
	pageSize      uint64
	numCPUs       uint64
	maxProcs      uint32
	includeKernel bool

	userCache map[uint32]string

	// scratch is the per-Collector read buffer reused by every
	// [procfs.Reader.ReadFileInto] call inside a [Sample] pass. /proc
	// files stat as size 0, so os.ReadFile-style code grows a fresh
	// []byte per call — at ~4 reads × ~600 PIDs × ~1 Hz on a desktop
	// that allocates >1 GiB/s of garbage, every tick triggers a GC, and
	// every GC drags the renderer into mark-assist. A single scratch
	// stabilises at the largest /proc/[pid]/status seen and serves
	// every subsequent read for free.
	//
	// Single-goroutine contract: the Collector's other mutable fields
	// (prev, userCache) are already unsynchronised, so callers must
	// serialise [Sample] / [All]. scratch piggybacks on that contract.
	scratch []byte

	primed     bool
	prev       map[uint32]procTick
	prevGlobal uint64
	// prevNow is the prior sample's wall-clock, the denominator of the
	// per-process I/O rates.
	prevNow time.Time

	// componentEnvVar is the mark variable name; componentEnvPrefix is
	// its precomputed "NAME=" byte form the environ scan matches on.
	componentEnvVar    string
	componentEnvPrefix []byte

	// identCache holds the per-instance identity reads (ADR-0126):
	// environ is exec-frozen and the cgroup migrates only rarely, so
	// both are read once per (pid, starttime) — including denied reads,
	// which are stable for the instance and must not be retried every
	// tick. Pruned alongside prev.
	identCache map[uint32]procIdent
}

type procTick struct {
	cpuTotal uint64 // utime + stime in clock ticks

	// starttimeTicks guards the I/O delta against pid reuse: a recycled
	// pid's counters restart and would otherwise read as a huge rate or
	// an underflow.
	starttimeTicks uint64
	ioRead         uint64 // /proc/[pid]/io read_bytes
	ioWrite        uint64 // /proc/[pid]/io write_bytes
	ioOK           bool   // the io read above succeeded
}

// procIdent is one process instance's cached identity. starttimeTicks
// detects pid reuse: a recycled pid re-reads.
type procIdent struct {
	starttimeTicks uint64
	component      string
	cgroupUnit     string
}

// New returns a process Collector configured by opts. The returned
// error is always nil today; the signature reserves the slot for
// forward-compatibility.
func New(opts Options) (inst *Collector, err error) {
	if opts.Proc == nil {
		opts.Proc = procfs.New("")
	}
	if opts.NowFunc == nil {
		opts.NowFunc = time.Now
	}
	if opts.UserLookup == nil {
		opts.UserLookup = defaultUserLookup
	}
	if opts.ClkTckHz == 0 {
		opts.ClkTckHz = DefaultClkTckHz
	}
	pageSize := uint64(opts.PageSize)
	if pageSize == 0 {
		pageSize = uint64(os.Getpagesize())
	}
	numCPUs := uint64(opts.NumCPUs)
	if numCPUs == 0 {
		numCPUs = uint64(runtime.NumCPU())
	}
	if opts.ComponentEnvVar == "" {
		opts.ComponentEnvVar = DefaultComponentEnvVar
	}
	inst = &Collector{
		proc:               opts.Proc,
		nowFn:              opts.NowFunc,
		userLookup:         opts.UserLookup,
		clkTck:             uint64(opts.ClkTckHz),
		pageSize:           pageSize,
		numCPUs:            numCPUs,
		maxProcs:           opts.MaxProcs,
		includeKernel:      opts.IncludeKernelThreads,
		userCache:          map[uint32]string{},
		prev:               map[uint32]procTick{},
		componentEnvVar:    opts.ComponentEnvVar,
		componentEnvPrefix: []byte(opts.ComponentEnvVar + "="),
		identCache:         map[uint32]procIdent{},
	}
	return
}

var _ CollectorI = (*Collector)(nil)

// Sample returns every visible process as a slice. Equivalent to
// `slices.Collect2(c.All(ctx))` but skips the iterator wrapper.
func (inst *Collector) Sample(ctx context.Context) (infos []sysmsnap.ProcInfo, err error) {
	infos, err = inst.collectAll(ctx)
	return
}

// All returns an iterator that yields every visible process. The
// underlying snapshot is materialized eagerly when iteration begins, so
// breaking out of the loop early does not corrupt the prior-tick state.
func (inst *Collector) All(ctx context.Context) (seq iter.Seq2[sysmsnap.ProcInfo, error]) {
	return func(yield func(sysmsnap.ProcInfo, error) bool) {
		infos, err := inst.collectAll(ctx)
		if err != nil {
			yield(sysmsnap.ProcInfo{}, err)
			return
		}
		for _, info := range infos {
			if !yield(info, nil) {
				return
			}
		}
	}
}

func (inst *Collector) collectAll(ctx context.Context) (infos []sysmsnap.ProcInfo, err error) {
	select {
	case <-ctx.Done():
		err = ctx.Err()
		return
	default:
	}

	now := inst.nowFn()

	uptimeSec, uptimeErr := inst.readUptime()
	uptimeOK := uptimeErr == nil && uptimeSec > 0
	var bootTime time.Time
	if uptimeOK {
		bootTime = now.Add(-time.Duration(uptimeSec * float64(time.Second)))
	}

	globalCPU, gerr := inst.readGlobalCPUTicks()
	if gerr != nil {
		err = eh.Errorf("read /proc/stat: %w", gerr)
		return
	}

	pids, lerr := inst.listPIDs()
	if lerr != nil {
		err = eh.Errorf("list /proc: %w", lerr)
		return
	}

	infos = make([]sysmsnap.ProcInfo, 0, len(pids))
	nextPrev := make(map[uint32]procTick, len(pids))
	seen := make(map[uint32]struct{}, len(pids))

	var deltaGlobal uint64
	if inst.primed && globalCPU > inst.prevGlobal {
		deltaGlobal = globalCPU - inst.prevGlobal
	}
	var elapsedSec float64
	if inst.primed {
		elapsedSec = now.Sub(inst.prevNow).Seconds()
	}

	// Phase 1: read comm + stat + io for every PID. Enough for CPU% / RSS /
	// I/O rates / KernelThread / sort keys. cmdline + status (the bulk of
	// per-tick syscalls) are deferred to phase 3 so a MaxProcs cap can
	// suppress them. io is read here rather than there because the cap
	// ranks on it.
	for _, pid := range pids {
		select {
		case <-ctx.Done():
			err = ctx.Err()
			return
		default:
		}
		seen[pid] = struct{}{}
		info, tick, ok := inst.readBasicPID(pid, bootTime, uptimeOK, deltaGlobal, elapsedSec)
		if !ok {
			continue
		}
		nextPrev[pid] = tick
		if !inst.includeKernel && info.KernelThread {
			continue
		}
		infos = append(infos, info)
	}

	// Phase 2: cap by CPU% desc, RSS desc tiebreak. The tiebreak keeps a
	// freshly-spawned heavyweight visible even when its first sample has
	// no prior tick to delta against (CPUPercent==0 on first sighting).
	// Component-marked processes are cap-exempt: an idle appliance daemon
	// must not vanish from the table by CPU rank. The top MaxProcs by I/O
	// rate are kept as well, so a process blocked on disk — little CPU,
	// most of the I/O — is not cut by CPU rank.
	if inst.maxProcs > 0 && uint32(len(infos)) > inst.maxProcs {
		slices.SortFunc(infos, func(a, b sysmsnap.ProcInfo) int {
			if c := cmp.Compare(b.CPUPercent, a.CPUPercent); c != 0 {
				return c
			}
			return cmp.Compare(b.RSSBytes, a.RSSBytes)
		})
		keep := make([]bool, len(infos))
		var unmarked uint32
		for i, info := range infos {
			if info.Component != "" {
				keep[i] = true
			} else if unmarked < inst.maxProcs {
				keep[i] = true
				unmarked++
			}
		}
		byIO := make([]int, 0, len(infos))
		for i, info := range infos {
			if ioRate(info) > 0 {
				byIO = append(byIO, i)
			}
		}
		slices.SortFunc(byIO, func(a, b int) int {
			return cmp.Compare(ioRate(infos[b]), ioRate(infos[a]))
		})
		for _, i := range byIO[:min(len(byIO), int(inst.maxProcs))] {
			keep[i] = true
		}
		kept := infos[:0]
		for i, info := range infos {
			if keep[i] {
				kept = append(kept, info)
			}
		}
		infos = kept
	}

	// Phase 3: fill in Cmd + UID/GID/User for the survivors only.
	for i := range infos {
		inst.enrichDetailPID(&infos[i])
	}

	// Commit delta state atomically after the pass completes without cancellation.
	inst.prevGlobal = globalCPU
	inst.prevNow = now
	inst.primed = true
	inst.prev = nextPrev
	for k := range inst.identCache {
		if _, ok := seen[k]; !ok {
			delete(inst.identCache, k)
		}
	}

	slices.SortFunc(infos, func(a, b sysmsnap.ProcInfo) int {
		return cmp.Compare(a.PID, b.PID)
	})
	return
}

// readBasicPID reads /proc/[pid]/{comm,stat,io} and fills every Info
// field that does not require /proc/[pid]/{cmdline,status}. Returns the
// process's tick for the caller to commit atomically once the full pass
// completes. Returns ok=false on dead-pid race (ENOENT), missing stat,
// or malformed stat.
func (inst *Collector) readBasicPID(pid uint32, bootTime time.Time, uptimeOK bool, deltaGlobal uint64, elapsedSec float64) (info sysmsnap.ProcInfo, tick procTick, ok bool) {
	dir := strconv.FormatUint(uint64(pid), 10)
	info.PID = pid

	commRaw, cerr := inst.proc.ReadFileInto(filepath.Join(dir, "comm"), inst.scratch)
	if cerr == nil {
		inst.scratch = commRaw
		info.Name = strings.TrimRight(string(commRaw), "\n")
	} else if errors.Is(cerr, fs.ErrNotExist) {
		return
	}

	statRaw, serr := inst.proc.ReadFileInto(filepath.Join(dir, "stat"), inst.scratch)
	if serr != nil {
		return
	}
	inst.scratch = statRaw
	parsed, perr := parseStat(statRaw)
	if perr != nil {
		return
	}
	if info.Name == "" {
		info.Name = parsed.comm
	}
	info.PPID = parsed.ppid
	info.State = parsed.state
	info.NumThreads = parsed.numThreads
	info.Nice = parsed.nice
	info.Priority = parsed.priority
	info.RSSBytes = parsed.rssPages * inst.pageSize
	info.VMSizeBytes = parsed.vsize
	info.KernelThread = parsed.ppid == KernelThreadDaemonPID || pid == KernelThreadDaemonPID

	if uptimeOK && inst.clkTck > 0 {
		startSec := float64(parsed.starttimeTicks) / float64(inst.clkTck)
		info.StartedAtUnixMs = bootTime.Add(time.Duration(startSec * float64(time.Second))).UnixMilli()
	}

	// Identity: the topology mark from environ and the owning unit from cgroup.
	// Read here in phase 1 — not the phase-3 detail pass — because the phase-2
	// cap exemption needs Component before capping, and the once-per-instance
	// cache keeps the added cost to first sightings. Kernel threads carry neither.
	if !info.KernelThread {
		ident := inst.identFor(pid, parsed.starttimeTicks, dir)
		info.Component = ident.component
		info.CgroupUnit = ident.cgroupUnit
	}

	cpuTotal := parsed.utime + parsed.stime
	if prev, primedPid := inst.prev[pid]; primedPid &&
		prev.starttimeTicks == parsed.starttimeTicks &&
		deltaGlobal > 0 && cpuTotal >= prev.cpuTotal {
		// Per-CPU view: pct = deltaPid * 100 * N / deltaGlobal.
		dPid := cpuTotal - prev.cpuTotal
		pct := float64(dPid) * 100 * float64(inst.numCPUs) / float64(deltaGlobal)
		maxPct := 100 * float64(inst.numCPUs)
		switch {
		case pct < 0:
			info.CPUPercent = 0
		case pct > maxPct:
			info.CPUPercent = float32(maxPct)
		default:
			info.CPUPercent = float32(pct)
		}
	}
	tick = procTick{cpuTotal: cpuTotal, starttimeTicks: parsed.starttimeTicks}

	// /proc/[pid]/io is ptrace-gated: another user's process reads EACCES
	// without CAP_SYS_PTRACE, and kernels built without task I/O
	// accounting have no file. Either way IOKnown stays false.
	if ioRaw, ierr := inst.proc.ReadFileInto(filepath.Join(dir, "io"), inst.scratch); ierr == nil {
		inst.scratch = ioRaw
		tick.ioRead, tick.ioWrite, tick.ioOK = parseIO(ioRaw)
	}
	if prev, primedPid := inst.prev[pid]; primedPid && tick.ioOK && prev.ioOK &&
		prev.starttimeTicks == tick.starttimeTicks && elapsedSec > 0 &&
		tick.ioRead >= prev.ioRead && tick.ioWrite >= prev.ioWrite {
		info.IOReadBytesPerSec = uint64(float64(tick.ioRead-prev.ioRead) / elapsedSec)
		info.IOWriteBytesPerSec = uint64(float64(tick.ioWrite-prev.ioWrite) / elapsedSec)
		info.IOKnown = true
	}

	ok = true
	return
}

// enrichDetailPID fills Cmd + UID/GID/User from /proc/[pid]/{cmdline,
// status}. Failures are silent: dead-PID races and missing files leave
// the fields at their zero values, matching the pre-split behaviour.
func (inst *Collector) enrichDetailPID(info *sysmsnap.ProcInfo) {
	dir := strconv.FormatUint(uint64(info.PID), 10)

	if cmdRaw, cerr := inst.proc.ReadFileInto(filepath.Join(dir, "cmdline"), inst.scratch); cerr == nil {
		inst.scratch = cmdRaw
		info.Cmd = formatCmdline(cmdRaw)
	}

	if statusRaw, sterr := inst.proc.ReadFileInto(filepath.Join(dir, "status"), inst.scratch); sterr == nil {
		inst.scratch = statusRaw
		uid, gid, hasUid := parseStatusUidGid(statusRaw)
		if hasUid {
			info.UID = uid
			info.GID = gid
			info.User = inst.lookupUser(uid)
		}
	}
}

// identFor returns pid's cached identity, reading /proc/[pid]/environ +
// /proc/[pid]/cgroup only on first sight of this (pid, starttime)
// instance. Failed reads (privilege boundaries, dead-pid races) cache as
// empty — stable for the instance, so no per-tick retry.
func (inst *Collector) identFor(pid uint32, starttimeTicks uint64, dir string) (ident procIdent) {
	if cached, ok := inst.identCache[pid]; ok && cached.starttimeTicks == starttimeTicks {
		return cached
	}
	ident.starttimeTicks = starttimeTicks
	if raw, rerr := inst.proc.ReadFileInto(filepath.Join(dir, "environ"), inst.scratch); rerr == nil {
		inst.scratch = raw
		ident.component = scanEnvironValue(raw, inst.componentEnvPrefix)
	}
	if raw, rerr := inst.proc.ReadFileInto(filepath.Join(dir, "cgroup"), inst.scratch); rerr == nil {
		inst.scratch = raw
		ident.cgroupUnit = parseCgroupUnit(raw)
	}
	inst.identCache[pid] = ident
	return
}

// scanEnvironValue scans NUL-separated environ content for the entry
// starting with prefix ("NAME=") and returns its value, capped at
// [ComponentValueMaxBytes].
func scanEnvironValue(content []byte, prefix []byte) (value string) {
	for len(content) > 0 {
		entry := content
		if i := bytes.IndexByte(content, 0); i >= 0 {
			entry = content[:i]
			content = content[i+1:]
		} else {
			content = nil
		}
		if bytes.HasPrefix(entry, prefix) {
			v := entry[len(prefix):]
			if len(v) > ComponentValueMaxBytes {
				v = v[:ComponentValueMaxBytes]
			}
			value = string(v)
			return
		}
	}
	return
}

// cgroup v2 line marker, field separator, and the unit suffixes a
// process cgroup can sit in. Slices are hoisted so the per-instance
// parse allocates only the returned unit string.
var (
	cgroupV2Prefix = []byte("0::")
	suffixService  = []byte(".service")
	suffixScope    = []byte(".scope")
)

// parseCgroupUnit extracts the owning systemd unit from /proc/[pid]/cgroup
// content: the nearest ancestor path element with a .service or .scope
// suffix. The v2 entry ("0::<path>") wins over v1-hybrid controller lines;
// empty when no unit-shaped ancestor exists.
func parseCgroupUnit(content []byte) (unit string) {
	var chosen []byte
	for line := range procfs.IterLines(content) {
		path, ok := procfs.CgroupLinePath(line)
		if !ok {
			continue
		}
		if len(chosen) == 0 {
			chosen = path
		}
		if bytes.HasPrefix(line, cgroupV2Prefix) {
			chosen = path
			break
		}
	}
	for len(chosen) > 0 {
		i := bytes.LastIndexByte(chosen, '/')
		seg := chosen[i+1:]
		if bytes.HasSuffix(seg, suffixService) || bytes.HasSuffix(seg, suffixScope) {
			unit = string(seg)
			return
		}
		if i < 0 {
			return
		}
		chosen = chosen[:i]
	}
	return
}

func (inst *Collector) lookupUser(uid uint32) (name string) {
	if cached, ok := inst.userCache[uid]; ok {
		return cached
	}
	name = inst.userLookup(uid)
	inst.userCache[uid] = name
	return
}

func defaultUserLookup(uid uint32) (name string) {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return ""
	}
	return u.Username
}

func (inst *Collector) listPIDs() (pids []uint32, err error) {
	names, derr := inst.proc.ListDir("")
	if derr != nil {
		return nil, derr
	}
	pids = make([]uint32, 0, len(names))
	for _, name := range names {
		if len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		v, perr := strconv.ParseUint(name, 10, 32)
		if perr != nil {
			continue
		}
		pids = append(pids, uint32(v))
	}
	return
}

func (inst *Collector) readUptime() (uptimeSec float64, err error) {
	raw, rerr := inst.proc.ReadFileInto("uptime", inst.scratch)
	if rerr != nil {
		err = rerr
		return
	}
	inst.scratch = raw
	for f := range procfs.IterFields(bytes.TrimRight(raw, "\n")) {
		v, perr := strconv.ParseFloat(string(f), 64)
		if perr == nil {
			uptimeSec = v
		}
		return
	}
	return
}

func (inst *Collector) readGlobalCPUTicks() (total uint64, err error) {
	raw, rerr := inst.proc.ReadFileInto("stat", inst.scratch)
	if rerr != nil {
		err = rerr
		return
	}
	inst.scratch = raw
	for line := range procfs.IterLines(raw) {
		if !bytes.HasPrefix(line, []byte("cpu ")) && !bytes.HasPrefix(line, []byte("cpu\t")) {
			break
		}
		var idx int
		for f := range procfs.IterFields(line) {
			idx++
			if idx == 1 {
				continue
			}
			if idx > 9 {
				// Stop before guest fields (already counted in user).
				break
			}
			v, perr := strconv.ParseUint(string(f), 10, 64)
			if perr != nil {
				break
			}
			total += v
		}
		return
	}
	err = eb.Build().Errorf("/proc/stat had no aggregate cpu line")
	return
}

// statFields is the subset of /proc/[pid]/stat fields we expose.
type statFields struct {
	comm           string
	state          byte
	ppid           uint32
	utime          uint64
	stime          uint64
	priority       int32
	nice           int32
	numThreads     int32
	starttimeTicks uint64
	vsize          uint64
	rssPages       uint64
}

// parseStat parses /proc/[pid]/stat. The comm field can contain spaces
// and (matched/unmatched) parentheses; we anchor on the LAST ')' to get
// past it.
func parseStat(content []byte) (out statFields, err error) {
	open := bytes.IndexByte(content, '(')
	closeP := bytes.LastIndexByte(content, ')')
	if open < 0 || closeP < 0 || closeP < open {
		err = eb.Build().Errorf("malformed /proc/pid/stat: no paren-delimited comm")
		return
	}
	out.comm = string(content[open+1 : closeP])
	rest := bytes.TrimRight(content[closeP+1:], "\r\n")
	var fields [22][]byte
	n := 0
	for f := range procfs.IterFields(rest) {
		if n < len(fields) {
			fields[n] = f
		}
		n++
		if n == len(fields) {
			break
		}
	}
	// Need at least 22 fields after comm to cover state..rss.
	if n < 22 {
		err = eb.Build().Int("fields", n).Errorf("malformed /proc/pid/stat: too few fields after comm")
		return
	}
	if len(fields[0]) > 0 {
		out.state = fields[0][0]
	}
	if v, perr := strconv.ParseUint(string(fields[1]), 10, 32); perr == nil {
		out.ppid = uint32(v)
	}
	if v, perr := strconv.ParseUint(string(fields[11]), 10, 64); perr == nil {
		out.utime = v
	}
	if v, perr := strconv.ParseUint(string(fields[12]), 10, 64); perr == nil {
		out.stime = v
	}
	if v, perr := strconv.ParseInt(string(fields[15]), 10, 32); perr == nil {
		out.priority = int32(v)
	}
	if v, perr := strconv.ParseInt(string(fields[16]), 10, 32); perr == nil {
		out.nice = int32(v)
	}
	if v, perr := strconv.ParseInt(string(fields[17]), 10, 32); perr == nil {
		out.numThreads = int32(v)
	}
	if v, perr := strconv.ParseUint(string(fields[19]), 10, 64); perr == nil {
		out.starttimeTicks = v
	}
	if v, perr := strconv.ParseUint(string(fields[20]), 10, 64); perr == nil {
		out.vsize = v
	}
	if v, perr := strconv.ParseUint(string(fields[21]), 10, 64); perr == nil {
		out.rssPages = v
	}
	return
}

// parseIO extracts read_bytes and write_bytes from /proc/[pid]/io. ok is
// false unless both are present and numeric.
func parseIO(content []byte) (readBytes, writeBytes uint64, ok bool) {
	var sawRead, sawWrite bool
	for k, v := range procfs.IterKV(content) {
		switch string(k) {
		case "read_bytes":
			if n, err := strconv.ParseUint(string(v), 10, 64); err == nil {
				readBytes = n
				sawRead = true
			}
		case "write_bytes":
			if n, err := strconv.ParseUint(string(v), 10, 64); err == nil {
				writeBytes = n
				sawWrite = true
			}
		}
		if sawRead && sawWrite {
			break
		}
	}
	ok = sawRead && sawWrite
	return
}

// ioRate is a process's combined read+write rate, the key the cap ranks
// on; zero when the rate is unknown.
func ioRate(info sysmsnap.ProcInfo) (rate uint64) {
	if info.IOKnown {
		rate = info.IOReadBytesPerSec + info.IOWriteBytesPerSec
	}
	return
}

// parseStatusUidGid extracts the *real* UID and GID from /proc/[pid]/status.
//
// The "Uid:" and "Gid:" lines have four whitespace-separated values:
// real, effective, saved-set, fs. We take the first.
func parseStatusUidGid(content []byte) (uid, gid uint32, ok bool) {
	var sawUid, sawGid bool
	for k, v := range procfs.IterKV(content) {
		switch string(k) {
		case "Uid":
			for f := range procfs.IterFields(v) {
				if n, err := strconv.ParseUint(string(f), 10, 32); err == nil {
					uid = uint32(n)
					sawUid = true
				}
				break
			}
		case "Gid":
			for f := range procfs.IterFields(v) {
				if n, err := strconv.ParseUint(string(f), 10, 32); err == nil {
					gid = uint32(n)
					sawGid = true
				}
				break
			}
		}
		if sawUid && sawGid {
			break
		}
	}
	ok = sawUid
	return
}

// formatCmdline converts NUL-separated cmdline bytes to a space-joined
// string, capped at [CmdMaxBytes].
func formatCmdline(content []byte) (out string) {
	content = bytes.TrimRight(content, "\x00")
	if len(content) == 0 {
		return ""
	}
	if len(content) > CmdMaxBytes {
		content = content[:CmdMaxBytes]
	}
	for i, b := range content {
		if b == 0 {
			content[i] = ' '
		}
	}
	return string(content)
}
