//go:build linux && gpu_nvml

package nvml

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFormatPCIDevice(t *testing.T) {
	// RTX 3080: device ID 0x2206 in upper 16 bits, NVIDIA vendor ID 0x10de in lower 16 bits.
	require.Equal(t, "0x2206", formatPCIDevice(0x220610de))
	// Leading zero preserved.
	require.Equal(t, "0x00ab", formatPCIDevice(0x00ab10de))
}
