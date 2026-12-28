package sysmsnap

// VendorE classifies the GPU manufacturer. The string form is used in
// [GPUDevice.Vendor] for forward-compatibility (third-party adapters can
// stamp arbitrary vendor strings without recompiling).
type VendorE uint8

const (
	VendorUnknown VendorE = iota
	VendorIntel
	VendorNVIDIA
	VendorAMD
)

func (v VendorE) String() (out string) {
	switch v {
	case VendorIntel:
		return "intel"
	case VendorNVIDIA:
		return "nvidia"
	case VendorAMD:
		return "amd"
	default:
		return "unknown"
	}
}

// AllVendors lists every defined [VendorE] value.
var AllVendors = []VendorE{VendorUnknown, VendorIntel, VendorNVIDIA, VendorAMD}

// GPUDevice is the unified per-GPU sample. Only fields meaningful across
// every vendor live here; per-vendor richness (per-engine busy %, encoder
// utilization, etc.) belongs in the vendor-specific snapshot.
type GPUDevice struct {
	// Vendor is the canonical vendor string ("intel", "nvidia", "amd")
	// or any other label a third-party adapter chooses. See [VendorE].
	Vendor string

	// Index is the 0-based device index within the vendor.
	Index int32

	// Name is the human-readable device codename (e.g. "Tiger Lake-H GT2",
	// "GeForce RTX 4090").
	Name string

	// PCIID is the lowercase hex device id, e.g. "0x9a49".
	PCIID string

	// BusyPercent is the overall device utilization, vendor-defined.
	// Intel: max across exposed engines. NVIDIA: nvmlUtilizationRates.gpu.
	// AMD: gpu_busy_percent. 0..100.
	BusyPercent uint8

	// MemoryUsedBytes / MemoryTotalBytes are in absolute bytes. 0 when
	// the vendor doesn't expose memory accounting (current Intel
	// adapter via PMU does not).
	MemoryUsedBytes  uint64
	MemoryTotalBytes uint64

	// PowerWatts is instantaneous device power. 0 when not exposed.
	PowerWatts float32

	// TempC is the hottest junction temperature in Celsius. 0 when not
	// exposed.
	TempC float32

	// FreqMHz is the graphics-engine clock. 0 when not exposed.
	FreqMHz uint32

	// LimitedBy is what the driver says held the clocks down since the
	// sample before. GPULimitNone also stands for a driver that does not
	// say, and for a limit the driver does not count.
	LimitedBy GPULimitE
}

// GPULimitE is a reason a GPU runs below the clock it could reach.
type GPULimitE uint8

const (
	GPULimitNone GPULimitE = iota
	GPULimitPower
	GPULimitHeat
)

// String names the limit; empty for none.
func (inst GPULimitE) String() string {
	switch inst {
	case GPULimitPower:
		return "power"
	case GPULimitHeat:
		return "heat"
	}
	return ""
}

// GPUSnapshot is a single sample of every visible GPU across vendors.
type GPUSnapshot struct {
	SampledAtUnixMs int64
	Devices         []GPUDevice
}
