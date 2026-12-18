//go:build linux && gpu_nvml

package sysmetrics

import (
	"github.com/stergiotis/boxer/public/observability/sysmetrics/gpu"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/gpu/nvml"
)

func init() {
	registerGPUFactory("nvml", func() (gpu.SamplerI, error) {
		return nvml.NewGenericSampler(nvml.Options{})
	})
}
