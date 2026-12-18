package gpu

import (
	"context"
	"errors"
	"io"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

// SamplerI is the vendor-agnostic surface that [sysmetrics.Bundle]
// wires. Vendor packages implement adapters (e.g. intel.GenericSampler)
// that convert their richer Snapshot into the unified
// [sysmsnap.GPUSnapshot].
//
// Adapters embed [io.Closer] so the Bundle can release per-vendor
// resources (perf-event fds, NVML handles) at shutdown.
type SamplerI interface {
	Sample(ctx context.Context) (snap sysmsnap.GPUSnapshot, err error)
	io.Closer
}

// MultiSampler combines multiple vendor [SamplerI] adapters into a single
// sampler for hybrid hosts (for example, an integrated Intel GPU alongside a
// discrete NVIDIA or AMD GPU).
type MultiSampler struct {
	samplers []SamplerI
}

// NewMultiSampler combines non-nil samplers into a single [SamplerI]. Returns
// nil when none are provided, returns the sole sampler directly when only one
// is non-nil, and wraps multiple samplers in a [*MultiSampler].
func NewMultiSampler(samplers ...SamplerI) SamplerI {
	var active []SamplerI
	for _, s := range samplers {
		if s != nil {
			active = append(active, s)
		}
	}
	switch len(active) {
	case 0:
		return nil
	case 1:
		return active[0]
	default:
		return &MultiSampler{samplers: active}
	}
}

// Sample queries each underlying sampler in order and concatenates their
// devices. Context cancellation aborts immediately. Non-context errors are
// joined and returned only if every underlying sampler fails; partial success
// returns the devices collected from the healthy samplers.
func (inst *MultiSampler) Sample(ctx context.Context) (snap sysmsnap.GPUSnapshot, err error) {
	var errs []error
	succeeded := 0
	for _, s := range inst.samplers {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return sysmsnap.GPUSnapshot{}, ctxErr
		}
		sub, serr := s.Sample(ctx)
		if serr != nil {
			if errors.Is(serr, context.Canceled) || errors.Is(serr, context.DeadlineExceeded) {
				return sysmsnap.GPUSnapshot{}, serr
			}
			errs = append(errs, serr)
			continue
		}
		succeeded++
		if sub.SampledAtUnixMs > snap.SampledAtUnixMs {
			snap.SampledAtUnixMs = sub.SampledAtUnixMs
		}
		snap.Devices = append(snap.Devices, sub.Devices...)
	}
	if succeeded == 0 && len(errs) > 0 {
		return sysmsnap.GPUSnapshot{}, errors.Join(errs...)
	}
	return snap, nil
}

// Close closes every underlying sampler and joins any errors.
func (inst *MultiSampler) Close() (err error) {
	var errs []error
	for _, s := range inst.samplers {
		if cerr := s.Close(); cerr != nil {
			errs = append(errs, cerr)
		}
	}
	return errors.Join(errs...)
}

var _ SamplerI = (*MultiSampler)(nil)
