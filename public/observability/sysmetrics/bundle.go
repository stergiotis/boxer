package sysmetrics

import (
	"context"
	"errors"
	"io"
	"reflect"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/battery"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/container"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/cpu"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/disk"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/gpu"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/sysfs"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/mem"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/net"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/proc"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/psi"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sensors"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sockets"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

// BundleOptions wires per-domain collectors into a [Bundle]. Any nil
// field is skipped — its corresponding [sysmsnap.BundleSnapshot] field stays at
// the zero value and no entry appears in [sysmsnap.BundleSnapshot.Errors].
type BundleOptions struct {
	CPU       cpu.CollectorI
	Mem       mem.CollectorI
	Disk      disk.CollectorI
	Net       net.CollectorI
	Battery   battery.CollectorI
	Proc      proc.CollectorI
	Sensors   sensors.CollectorI
	Container container.DetectorI

	// GPU is the vendor-neutral GPU sampler. Vendor-specific adapters
	// (rocm, intel, nvml) or a [gpu.MultiSampler] satisfy this interface; a
	// default-tagged build leaves the slot empty and the snapshot's GPU field
	// stays nil. The Bundle's Close releases resources held by the wired GPU
	// sampler.
	GPU gpu.SamplerI

	// PSI is the Pressure Stall Information sampler (/proc/pressure).
	PSI psi.CollectorI

	// Sockets is the listening-socket sampler. It owns its slower cadence
	// internally, so wiring it here does not add per-tick cost beyond a cache
	// hit.
	Sockets sockets.CollectorI

	// NowFunc, when non-nil, overrides the wall clock used to stamp
	// [sysmsnap.BundleSnapshot.SampledAtUnixMs]. Defaults to [time.Now].
	NowFunc func() time.Time
}

// Bundle orchestrates a set of per-domain collectors, running each
// domain concurrently and collecting per-domain errors into the
// [sysmsnap.BundleSnapshot.Errors] map. Calls to [Bundle.Sample] are
// serialized internally so stateful collectors are never invoked concurrently.
//
// Hard errors — [context.Canceled] and [context.DeadlineExceeded] —
// are returned as the [Bundle.Sample] function's error and also recorded in
// the per-domain error map. All other domain errors are partial:
// [Bundle.Sample] returns them in the Errors map but does not abort.
type Bundle struct {
	sampleMu sync.Mutex
	opts     BundleOptions
	// topo is the static CPU containment hierarchy, read once at NewBundle
	// (best-effort) and stamped onto every snapshot. nil when the CPU domain
	// was not wired or the one-shot sysfs read failed.
	topo *sysmsnap.Topology
}

type sysReaderProviderI interface {
	SysReader() *sysfs.Reader
}

// NewBundle returns a Bundle configured by opts. The returned error is
// always nil; the signature reserves the slot for forward-compatibility.
func NewBundle(opts BundleOptions) (inst *Bundle, err error) {
	if opts.NowFunc == nil {
		opts.NowFunc = time.Now
	}
	inst = &Bundle{opts: opts}
	// Read the static CPU topology once (best-effort) using the CPU collector's
	// sysfs root when available.
	if !isNilInterface(opts.CPU) {
		var topoOpts cpu.TopologyOptions
		if p, ok := opts.CPU.(sysReaderProviderI); ok {
			topoOpts.Sys = p.SysReader()
		}
		if topo, terr := cpu.ReadTopology(topoOpts); terr == nil {
			inst.topo = &topo
		}
	}
	return
}

func runDomain[T any](wg *sync.WaitGroup, mu *sync.Mutex, errs map[sysmsnap.Domain]error, domain sysmsnap.Domain, fn func() (T, error), store func(T)) {
	wg.Go(func() {
		v, e := fn()
		mu.Lock()
		if e == nil {
			store(v)
		} else {
			errs[domain] = e
		}
		mu.Unlock()
	})
}

// Sample fans out to every wired collector concurrently and returns
// once all goroutines have settled. The first ctx-cancellation seen by
// any goroutine is returned as err; per-domain non-ctx errors do not
// abort the others and are collected in [sysmsnap.BundleSnapshot.Errors].
func (inst *Bundle) Sample(ctx context.Context) (snap sysmsnap.BundleSnapshot, err error) {
	inst.sampleMu.Lock()
	defer inst.sampleMu.Unlock()

	snap.SampledAtUnixMs = inst.opts.NowFunc().UnixMilli()
	snap.Topology = inst.topo
	snap.Errors = map[sysmsnap.Domain]error{}

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)

	if !isNilInterface(inst.opts.CPU) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainCPU,
			func() (sysmsnap.CPUSnapshot, error) { return inst.opts.CPU.Sample(ctx) },
			func(s sysmsnap.CPUSnapshot) { snap.CPU = &s })
	}
	if !isNilInterface(inst.opts.Mem) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainMem,
			func() (sysmsnap.MemSnapshot, error) { return inst.opts.Mem.Sample(ctx) },
			func(s sysmsnap.MemSnapshot) { snap.Mem = &s })
	}
	if !isNilInterface(inst.opts.PSI) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainPSI,
			func() (sysmsnap.PSISnapshot, error) { return inst.opts.PSI.Sample(ctx) },
			func(s sysmsnap.PSISnapshot) { snap.PSI = &s })
	}
	if !isNilInterface(inst.opts.Disk) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainDisk,
			func() (sysmsnap.DiskSnapshot, error) { return inst.opts.Disk.Sample(ctx) },
			func(s sysmsnap.DiskSnapshot) { snap.Disk = &s })
	}
	if !isNilInterface(inst.opts.Net) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainNet,
			func() (sysmsnap.NetSnapshot, error) { return inst.opts.Net.Sample(ctx) },
			func(s sysmsnap.NetSnapshot) { snap.Net = &s })
	}
	if !isNilInterface(inst.opts.Battery) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainBattery,
			func() (sysmsnap.BatterySnapshot, error) { return inst.opts.Battery.Sample(ctx) },
			func(s sysmsnap.BatterySnapshot) { snap.Battery = &s })
	}
	if !isNilInterface(inst.opts.Proc) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainProc,
			func() ([]sysmsnap.ProcInfo, error) { return inst.opts.Proc.Sample(ctx) },
			func(infos []sysmsnap.ProcInfo) { snap.Procs = infos })
	}
	if !isNilInterface(inst.opts.Sensors) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainSensors,
			func() ([]sysmsnap.TempReading, error) { return inst.opts.Sensors.Sample(ctx) },
			func(readings []sysmsnap.TempReading) { snap.Sensors = readings })
	}
	if !isNilInterface(inst.opts.Container) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainContainer,
			func() (sysmsnap.ContainerInfo, error) { return inst.opts.Container.Detect(ctx) },
			func(info sysmsnap.ContainerInfo) { snap.Container = &info })
	}
	if !isNilInterface(inst.opts.GPU) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainGPU,
			func() (sysmsnap.GPUSnapshot, error) { return inst.opts.GPU.Sample(ctx) },
			func(s sysmsnap.GPUSnapshot) { snap.GPU = &s })
	}
	if !isNilInterface(inst.opts.Sockets) {
		runDomain(&wg, &mu, snap.Errors, sysmsnap.DomainSockets,
			func() (*sysmsnap.SocketsSnapshot, error) { return inst.opts.Sockets.Sample(ctx) },
			func(s *sysmsnap.SocketsSnapshot) { snap.Sockets = s })
	}

	wg.Wait()

	// Surface ctx errors as the function-level err.
	if ctxErr := ctx.Err(); ctxErr != nil {
		err = ctxErr
	}
	return
}

// isNilInterface reports whether v is nil or holds a typed nil pointer/chan/
// func/map/slice/interface, preventing typed-nil interface calls in Close and
// Sample.
func isNilInterface(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return rv.IsNil()
	}
	return false
}

// Close releases resources held by any wired collector that implements
// [io.Closer]. When multiple closers fail, the returned error is the
// [errors.Join] of every failure.
func (inst *Bundle) Close() (err error) {
	candidates := []any{
		inst.opts.CPU,
		inst.opts.Mem,
		inst.opts.Disk,
		inst.opts.Net,
		inst.opts.Battery,
		inst.opts.Proc,
		inst.opts.Sensors,
		inst.opts.Container,
		inst.opts.GPU,
		inst.opts.PSI,
		inst.opts.Sockets,
	}
	var errs []error
	for _, c := range candidates {
		if isNilInterface(c) {
			continue
		}
		if closer, ok := c.(io.Closer); ok {
			if cerr := closer.Close(); cerr != nil {
				errs = append(errs, cerr)
			}
		}
	}
	if len(errs) > 0 {
		err = errors.Join(errs...)
	}
	return
}
