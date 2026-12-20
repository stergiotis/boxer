//go:build linux && gpu_rocm

package sysmetrics

import (
	"github.com/stergiotis/boxer/public/observability/sysmetrics/gpu"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/gpu/rocm"
)

func init() {
	registerGPUFactory("rocm", func() (gpu.SamplerI, error) {
		return rocm.NewGenericSampler(rocm.Options{})
	})
}
