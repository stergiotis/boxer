//go:build linux && gpu_nvml

package nvml

import (
	"errors"
	"sync"

	"github.com/ebitengine/purego"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// NVML return codes (subset; see nvml.h NVML_SUCCESS, NVML_ERROR_*).
const (
	nvmlSuccess uint32 = 0
)

// NVML clock and sensor type constants. Matches nvml.h enums.
const (
	nvmlClockGraphics  uint32 = 0
	nvmlTemperatureGPU uint32 = 0
	nvmlNameBufferSize        = 96 // generous; nvmlDeviceGetName uses NVML_DEVICE_NAME_V2_BUFFER_SIZE = 96
)

// nvmlPciInfo mirrors the binary layout of nvmlPciInfo_t through the
// fields we read. The trailing fields beyond pciSubSystemId are
// dropped — different NVML versions extend the struct, but our offsets
// 0..36 are stable.
type nvmlPciInfo struct {
	BusIDLegacy    [16]byte
	Domain         uint32
	Bus            uint32
	Device         uint32
	PciDeviceID    uint32
	PciSubSystemID uint32
	BusID          [32]byte
}

// nvmlMemory mirrors nvmlMemory_t.
type nvmlMemory struct {
	Total uint64
	Free  uint64
	Used  uint64
}

// nvmlUtilization mirrors nvmlUtilization_t.
type nvmlUtilization struct {
	GPU    uint32
	Memory uint32
}

// realNVML implements [NVMLI] via purego-loaded libnvidia-ml symbols.
type realNVML struct {
	mu     sync.Mutex
	handle uintptr
	closed bool

	nvmlInit                 func() uint32
	nvmlShutdown             func() uint32
	nvmlDeviceGetCount       func(*uint32) uint32
	nvmlDeviceGetHandleByIdx func(uint32, *uintptr) uint32
	nvmlDeviceGetName        func(uintptr, *byte, uint32) uint32
	nvmlDeviceGetUtilization func(uintptr, *nvmlUtilization) uint32
	nvmlDeviceGetMemoryInfo  func(uintptr, *nvmlMemory) uint32
	nvmlDeviceGetPowerUsage  func(uintptr, *uint32) uint32
	nvmlDeviceGetTemperature func(uintptr, uint32, *uint32) uint32
	nvmlDeviceGetClockInfo   func(uintptr, uint32, *uint32) uint32
	nvmlDeviceGetPciInfo     func(uintptr, *nvmlPciInfo) uint32

	deviceCount uint32
	handles     []uintptr
}

// candidateLibs lists the dlopen targets in priority order.
var candidateLibs = []string{"libnvidia-ml.so.1", "libnvidia-ml.so"}

// bindSymbol resolves the first available symbol name via purego.Dlsym and
// binds it to fnPtr without panicking when a symbol is absent.
func bindSymbol(handle uintptr, fnPtr any, names ...string) (err error) {
	var lastErr error
	for _, name := range names {
		sym, serr := purego.Dlsym(handle, name)
		if serr == nil {
			purego.RegisterFunc(fnPtr, sym)
			return nil
		}
		lastErr = serr
	}
	return eb.Build().Strs("symbols", names).Errorf("unable to resolve NVML symbol: %w", lastErr)
}

// DefaultLoader opens libnvidia-ml.so via purego, resolves the symbol set
// safely, calls nvmlInit_v2, and caches per-device handles.
func DefaultLoader() (nvml NVMLI, err error) {
	var handle uintptr
	var lastErr error
	for _, lib := range candidateLibs {
		h, derr := purego.Dlopen(lib, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if derr == nil {
			handle = h
			break
		}
		lastErr = derr
	}
	if handle == 0 {
		err = eb.Build().Strs("candidateLibs", candidateLibs).Errorf("unable to dlopen NVML library: %w", lastErr)
		return
	}

	r := &realNVML{handle: handle}
	bindings := []struct {
		fn    any
		names []string
	}{
		{&r.nvmlInit, []string{"nvmlInit_v2", "nvmlInit"}},
		{&r.nvmlShutdown, []string{"nvmlShutdown"}},
		{&r.nvmlDeviceGetCount, []string{"nvmlDeviceGetCount_v2", "nvmlDeviceGetCount"}},
		{&r.nvmlDeviceGetHandleByIdx, []string{"nvmlDeviceGetHandleByIndex_v2", "nvmlDeviceGetHandleByIndex"}},
		{&r.nvmlDeviceGetName, []string{"nvmlDeviceGetName"}},
		{&r.nvmlDeviceGetUtilization, []string{"nvmlDeviceGetUtilizationRates"}},
		{&r.nvmlDeviceGetMemoryInfo, []string{"nvmlDeviceGetMemoryInfo"}},
		{&r.nvmlDeviceGetPowerUsage, []string{"nvmlDeviceGetPowerUsage"}},
		{&r.nvmlDeviceGetTemperature, []string{"nvmlDeviceGetTemperature"}},
		{&r.nvmlDeviceGetClockInfo, []string{"nvmlDeviceGetClockInfo"}},
		{&r.nvmlDeviceGetPciInfo, []string{"nvmlDeviceGetPciInfo_v3", "nvmlDeviceGetPciInfo_v2", "nvmlDeviceGetPciInfo"}},
	}
	for _, b := range bindings {
		if berr := bindSymbol(handle, b.fn, b.names...); berr != nil {
			_ = purego.Dlclose(handle)
			return nil, berr
		}
	}

	if rc := r.nvmlInit(); rc != nvmlSuccess {
		_ = purego.Dlclose(handle)
		err = eb.Build().Uint32("rc", rc).Errorf("nvmlInit_v2 failed")
		return
	}

	if rc := r.nvmlDeviceGetCount(&r.deviceCount); rc != nvmlSuccess {
		_ = r.nvmlShutdown()
		_ = purego.Dlclose(handle)
		err = eb.Build().Uint32("rc", rc).Errorf("nvmlDeviceGetCount failed")
		return
	}
	r.handles = make([]uintptr, r.deviceCount)
	for i := uint32(0); i < r.deviceCount; i++ {
		if rc := r.nvmlDeviceGetHandleByIdx(i, &r.handles[i]); rc != nvmlSuccess {
			_ = r.nvmlShutdown()
			_ = purego.Dlclose(handle)
			err = eb.Build().Uint32("index", i).Uint32("rc", rc).Errorf("nvmlDeviceGetHandleByIndex failed")
			return
		}
	}

	nvml = r
	return
}

func (r *realNVML) DeviceCount() (count uint32, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		err = eh.Errorf("nvml handle is closed")
		return
	}
	return r.deviceCount, nil
}

func (r *realNVML) handleFor(idx uint32) (h uintptr, err error) {
	if r.closed {
		err = eh.Errorf("nvml handle is closed")
		return
	}
	if idx >= r.deviceCount {
		err = eb.Build().Uint32("index", idx).Uint32("count", r.deviceCount).Errorf("device index out of range")
		return
	}
	return r.handles[idx], nil
}

func (r *realNVML) DeviceName(idx uint32) (name string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, herr := r.handleFor(idx)
	if herr != nil {
		err = herr
		return
	}
	var buf [nvmlNameBufferSize]byte
	if rc := r.nvmlDeviceGetName(h, &buf[0], nvmlNameBufferSize); rc != nvmlSuccess {
		err = eb.Build().Uint32("rc", rc).Errorf("nvmlDeviceGetName failed")
		return
	}
	// NUL-terminate.
	end := 0
	for end < len(buf) && buf[end] != 0 {
		end++
	}
	name = string(buf[:end])
	return
}

func (r *realNVML) DevicePCIID(idx uint32) (pciID string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, herr := r.handleFor(idx)
	if herr != nil {
		err = herr
		return
	}
	var info nvmlPciInfo
	if rc := r.nvmlDeviceGetPciInfo(h, &info); rc != nvmlSuccess {
		err = eb.Build().Uint32("rc", rc).Errorf("nvmlDeviceGetPciInfo failed")
		return
	}
	pciID = formatPCIDevice(info.PciDeviceID)
	return
}

func (r *realNVML) DeviceUtilization(idx uint32) (gpuPct, memPct uint32, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, herr := r.handleFor(idx)
	if herr != nil {
		err = herr
		return
	}
	var u nvmlUtilization
	if rc := r.nvmlDeviceGetUtilization(h, &u); rc != nvmlSuccess {
		err = eb.Build().Uint32("rc", rc).Errorf("nvmlDeviceGetUtilizationRates failed")
		return
	}
	gpuPct = u.GPU
	memPct = u.Memory
	return
}

func (r *realNVML) DeviceMemory(idx uint32) (total, free, used uint64, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, herr := r.handleFor(idx)
	if herr != nil {
		err = herr
		return
	}
	var m nvmlMemory
	if rc := r.nvmlDeviceGetMemoryInfo(h, &m); rc != nvmlSuccess {
		err = eb.Build().Uint32("rc", rc).Errorf("nvmlDeviceGetMemoryInfo failed")
		return
	}
	total = m.Total
	free = m.Free
	used = m.Used
	return
}

func (r *realNVML) DevicePowerMilliWatts(idx uint32) (mw uint32, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, herr := r.handleFor(idx)
	if herr != nil {
		err = herr
		return
	}
	if rc := r.nvmlDeviceGetPowerUsage(h, &mw); rc != nvmlSuccess {
		err = eb.Build().Uint32("rc", rc).Errorf("nvmlDeviceGetPowerUsage failed")
		return
	}
	return
}

func (r *realNVML) DeviceTempC(idx uint32) (c uint32, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, herr := r.handleFor(idx)
	if herr != nil {
		err = herr
		return
	}
	if rc := r.nvmlDeviceGetTemperature(h, nvmlTemperatureGPU, &c); rc != nvmlSuccess {
		err = eb.Build().Uint32("rc", rc).Errorf("nvmlDeviceGetTemperature failed")
		return
	}
	return
}

func (r *realNVML) DeviceGraphicsClockMHz(idx uint32) (mhz uint32, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, herr := r.handleFor(idx)
	if herr != nil {
		err = herr
		return
	}
	if rc := r.nvmlDeviceGetClockInfo(h, nvmlClockGraphics, &mhz); rc != nvmlSuccess {
		err = eb.Build().Uint32("rc", rc).Errorf("nvmlDeviceGetClockInfo failed")
		return
	}
	return
}

// Close calls nvmlShutdown and dlcloses the library. Idempotent.
func (r *realNVML) Close() (err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	var errs []error
	if r.nvmlShutdown != nil {
		if rc := r.nvmlShutdown(); rc != nvmlSuccess {
			errs = append(errs, eb.Build().Uint32("rc", rc).Errorf("nvmlShutdown failed"))
		}
	}
	if r.handle != 0 {
		if cerr := purego.Dlclose(r.handle); cerr != nil {
			errs = append(errs, eh.Errorf("dlclose: %w", cerr))
		}
		r.handle = 0
	}
	if len(errs) > 0 {
		err = errors.Join(errs...)
	}
	return
}
