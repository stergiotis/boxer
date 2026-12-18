//go:build linux && gpu_intel

package sysmetrics

import (
	"github.com/stergiotis/boxer/public/observability/sysmetrics/gpu"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/gpu/intel"
)

func init() {
	registerGPUFactory("intel", func() (gpu.SamplerI, error) {
		return intel.NewGenericSampler(intel.Options{})
	})
}
