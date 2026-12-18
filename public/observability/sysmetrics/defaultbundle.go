package sysmetrics

import (
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/battery"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/container"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/cpu"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/disk"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/gpu"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/mem"
	netcoll "github.com/stergiotis/boxer/public/observability/sysmetrics/net"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/proc"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/psi"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sensors"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sockets"
)

// DefaultProcSampleCap bounds the number of processes fully sampled per tick
// (proc.Options.MaxProcs). 256 exceeds what a process panel surfaces in
// practice while keeping the per-tick /proc walk allocation-flat.
const DefaultProcSampleCap = 256

type namedGPUFactory struct {
	name    string
	factory func() (gpu.SamplerI, error)
}

var gpuFactories []namedGPUFactory

//lint:ignore U1000 called from the files behind the gpu_rocm, gpu_intel and gpu_nvml build tags
func registerGPUFactory(name string, factory func() (gpu.SamplerI, error)) {
	gpuFactories = append(gpuFactories, namedGPUFactory{name: name, factory: factory})
}

// DefaultBundleOptions wires the standard Linux collector set (CPU, Mem, Disk,
// Net, Battery, Sensors, Proc, Container, PSI, Sockets, and any build-tag-gated
// GPU adapters compiled via gpu_rocm, gpu_intel, and/or gpu_nvml) into a
// BundleOptions.
//
// CPU and Mem are mandatory: failing to build either returns an error. Every
// other collector is best-effort — a build failure omits that domain without
// logging to a global logger. Call [DefaultBundleOptionsWithWarn] when the
// caller wants to observe optional-domain initialization failures.
func DefaultBundleOptions() (bopts BundleOptions, err error) {
	return DefaultBundleOptionsWithWarn(nil)
}

// DefaultBundleOptionsWithWarn behaves like [DefaultBundleOptions] and invokes
// warn (when non-nil) for each optional collector that failed to initialize.
func DefaultBundleOptionsWithWarn(warn func(domain string, err error)) (bopts BundleOptions, err error) {
	report := func(domain string, e error) {
		if warn != nil && e != nil {
			warn(domain, e)
		}
	}

	cpuC, cerr := cpu.New(cpu.Options{})
	if cerr != nil {
		err = eh.Errorf("build cpu collector: %w", cerr)
		return
	}
	bopts.CPU = cpuC

	memC, merr := mem.New(mem.Options{})
	if merr != nil {
		err = eh.Errorf("build mem collector: %w", merr)
		return
	}
	bopts.Mem = memC

	if diskC, derr := disk.New(disk.Options{}); derr != nil {
		report("disk", derr)
	} else {
		bopts.Disk = diskC
	}
	if netC, nerr := netcoll.New(netcoll.Options{}); nerr != nil {
		report("net", nerr)
	} else {
		bopts.Net = netC
	}
	if batC, berr := battery.New(battery.Options{}); berr != nil {
		report("battery", berr)
	} else {
		bopts.Battery = batC
	}
	if senC, serr := sensors.New(sensors.Options{}); serr != nil {
		report("sensors", serr)
	} else {
		bopts.Sensors = senC
	}
	if procC, perr := proc.New(proc.Options{MaxProcs: DefaultProcSampleCap}); perr != nil {
		report("proc", perr)
	} else {
		bopts.Proc = procC
	}
	if cntC, cerr2 := container.New(container.Options{}); cerr2 != nil {
		report("container", cerr2)
	} else {
		bopts.Container = cntC
	}
	if psiC, psierr := psi.New(psi.Options{}); psierr != nil {
		report("psi", psierr)
	} else {
		bopts.PSI = psiC
	}
	if sockC, sockerr := sockets.New(sockets.Options{}); sockerr != nil {
		report("sockets", sockerr)
	} else {
		bopts.Sockets = sockC
	}

	var samplers []gpu.SamplerI
	for _, gf := range gpuFactories {
		s, gerr := gf.factory()
		if gerr != nil {
			report("gpu/"+gf.name, gerr)
			continue
		}
		if s != nil {
			samplers = append(samplers, s)
		}
	}
	bopts.GPU = gpu.NewMultiSampler(samplers...)
	return
}
