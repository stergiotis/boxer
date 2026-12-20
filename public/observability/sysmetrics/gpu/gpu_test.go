package gpu

import (
	"context"
	"errors"
	"testing"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	"github.com/stretchr/testify/require"
)

type stubSampler struct {
	snap     sysmsnap.GPUSnapshot
	err      error
	closeErr error
	closed   bool
}

func (s *stubSampler) Sample(ctx context.Context) (sysmsnap.GPUSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return sysmsnap.GPUSnapshot{}, err
	}
	return s.snap, s.err
}

func (s *stubSampler) Close() error {
	s.closed = true
	return s.closeErr
}

func TestMultiSampler_CombinesAndCloses(t *testing.T) {
	require.Nil(t, NewMultiSampler(nil, nil))

	s1 := &stubSampler{snap: sysmsnap.GPUSnapshot{
		SampledAtUnixMs: 100,
		Devices:         []sysmsnap.GPUDevice{{Vendor: "intel", Index: 0}},
	}}
	require.Same(t, s1, NewMultiSampler(nil, s1))

	s2 := &stubSampler{snap: sysmsnap.GPUSnapshot{
		SampledAtUnixMs: 200,
		Devices:         []sysmsnap.GPUDevice{{Vendor: "nvidia", Index: 0}},
	}, closeErr: errors.New("close failed")}

	multi := NewMultiSampler(s1, s2)
	snap, err := multi.Sample(context.Background())
	require.NoError(t, err)
	require.Equal(t, int64(200), snap.SampledAtUnixMs)
	require.Len(t, snap.Devices, 2)

	// Partial failure still returns devices from the healthy sampler.
	s2.err = errors.New("nvml transient")
	snap, err = multi.Sample(context.Background())
	require.NoError(t, err)
	require.Len(t, snap.Devices, 1)

	// All failing returns joined error.
	s1.err = errors.New("intel transient")
	_, err = multi.Sample(context.Background())
	require.Error(t, err)

	// Close closes all inner samplers and returns joined close errors.
	err = multi.Close()
	require.Error(t, err)
	require.True(t, s1.closed)
	require.True(t, s2.closed)
}
