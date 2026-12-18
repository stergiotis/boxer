package sysmsnap

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBatteryStateStrings(t *testing.T) {
	seen := map[string]bool{}
	for _, st := range []StateE{StateUnknown, StateCharging, StateDischarging, StateFull, StateNotCharging} {
		s := st.String()
		require.NotEmpty(t, s)
		require.False(t, seen[s], "duplicate state string %q", s)
		seen[s] = true
	}
	require.Equal(t, "unknown", StateE(99).String())
}

func TestContainerEngineStrings(t *testing.T) {
	seen := map[string]bool{}
	for _, eng := range AllEngines {
		s := eng.String()
		require.NotEmpty(t, s)
		require.False(t, seen[s], "duplicate engine string %q", s)
		seen[s] = true
	}
	require.Equal(t, "none", EngineE(99).String())
}

func TestGPUVendorStrings(t *testing.T) {
	seen := map[string]bool{}
	for _, v := range []VendorE{VendorUnknown, VendorIntel, VendorAMD, VendorNVIDIA} {
		s := v.String()
		require.NotEmpty(t, s)
		require.False(t, seen[s], "duplicate vendor string %q", s)
		seen[s] = true
	}
	require.Equal(t, "unknown", VendorE(99).String())
}

func TestBundleSnapshotTimestampUniformity(t *testing.T) {
	// Verify every timestamped snapshot struct exposes SampledAtUnixMs.
	const ts int64 = 1_700_000_000_000
	b := BundleSnapshot{
		SampledAtUnixMs: ts,
		CPU:             &CPUSnapshot{SampledAtUnixMs: ts},
		Mem:             &MemSnapshot{SampledAtUnixMs: ts},
		Disk:            &DiskSnapshot{SampledAtUnixMs: ts},
		Net:             &NetSnapshot{SampledAtUnixMs: ts},
		Battery:         &BatterySnapshot{SampledAtUnixMs: ts},
		GPU:             &GPUSnapshot{SampledAtUnixMs: ts},
		PSI:             &PSISnapshot{SampledAtUnixMs: ts},
		Sockets:         &SocketsSnapshot{SampledAtUnixMs: ts},
	}
	require.Equal(t, ts, b.Sockets.SampledAtUnixMs)
}
